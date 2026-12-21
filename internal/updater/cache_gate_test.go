package updater

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/lock"
)

func noActiveTasks() (bool, error) { return false, nil }

func TestRepoCacheGate_PurgeRemovesCacheDirectories(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"1a2b3c4d5e6f7081", "ff"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, name, ".git", "objects"), 0o700))
	}
	// Entries argo-watcher never creates, such as a volume's lost+found, stay.
	require.NoError(t, os.Mkdir(filepath.Join(root, "lost+found"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o600))

	removed, err := NewRepoCacheGate(root).Purge(noActiveTasks)

	require.NoError(t, err)
	assert.Equal(t, 2, removed)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	assert.ElementsMatch(t, []string{"lost+found", "notes.txt"}, names)
}

func TestRepoCacheGate_PurgeReportsAnUnreadableRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(root, []byte("x"), 0o600))

	removed, err := NewRepoCacheGate(root).Purge(noActiveTasks)

	require.ErrorContains(t, err, "failed to list the repository cache")
	assert.Zero(t, removed)
}

// A clone that cannot be deleted must not stop the others, and must be reported.
func TestRepoCacheGate_PurgeReportsAPartialFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permissions this test relies on")
	}
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "aaa"), 0o700))
	stuck := filepath.Join(root, "bbb")
	require.NoError(t, os.MkdirAll(filepath.Join(stuck, "objects"), 0o700))
	require.NoError(t, os.Chmod(stuck, 0o500))
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })

	removed, err := NewRepoCacheGate(root).Purge(noActiveTasks)

	require.Error(t, err)
	assert.Equal(t, 1, removed)
	assert.NoDirExists(t, filepath.Join(root, "aaa"))
	assert.DirExists(t, stuck)
}

func TestRepoCacheGate_PurgeOfMissingRootRemovesNothing(t *testing.T) {
	removed, err := NewRepoCacheGate(filepath.Join(t.TempDir(), "absent")).Purge(noActiveTasks)

	require.NoError(t, err)
	assert.Zero(t, removed)
}

func TestRepoCacheGate_PurgeRefusedWhileTasksAreActive(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "abc"), 0o700))

	gate := NewRepoCacheGate(root)
	_, err := gate.Purge(func() (bool, error) { return true, nil })

	require.ErrorIs(t, err, ErrActiveTasks)
	assert.DirExists(t, filepath.Join(root, "abc"))
	_, err = gate.Purge(noActiveTasks)
	assert.NoError(t, err, "a refused purge must not block the next one")
}

func TestRepoCacheGate_PurgeRefusedWhenTasksCannotBeCounted(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "abc"), 0o700))
	readErr := errors.New("database down")

	gate := NewRepoCacheGate(root)
	_, err := gate.Purge(func() (bool, error) { return false, readErr })

	require.ErrorIs(t, err, readErr)
	assert.DirExists(t, filepath.Join(root, "abc"))
	_, err = gate.Purge(noActiveTasks)
	assert.NoError(t, err, "a refused purge must not block the next one")
}

func TestRepoCacheGate_SecondPurgeIsRefusedWhileOneRuns(t *testing.T) {
	gate := NewRepoCacheGate(t.TempDir())

	_, err := gate.Purge(func() (bool, error) {
		_, innerErr := gate.Purge(noActiveTasks)
		assert.ErrorIs(t, innerErr, ErrPurgeInProgress)
		return false, nil
	})

	require.NoError(t, err)
}

// A purge must wait for a write-back already holding the cache.
func TestRepoCacheGate_GuardedLockerExcludesPurge(t *testing.T) {
	root := t.TempDir()
	gate := NewRepoCacheGate(root)
	locker := gate.Guard(lock.NewInMemoryLocker())

	writeBackHolding := make(chan struct{})
	releaseWriteBack := make(chan struct{})
	writeBackDone := make(chan error)
	go func() {
		writeBackDone <- locker.WithLock("repo", func() error {
			close(writeBackHolding)
			<-releaseWriteBack
			return os.Mkdir(filepath.Join(root, "abc"), 0o700)
		})
	}()
	<-writeBackHolding

	purgeDone := make(chan error)
	go func() {
		_, err := gate.Purge(noActiveTasks)
		purgeDone <- err
	}()

	select {
	case err := <-purgeDone:
		t.Fatalf("the purge ran while a write-back held the cache (err: %v)", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(releaseWriteBack)
	require.NoError(t, <-writeBackDone)
	require.NoError(t, <-purgeDone)
	assert.NoDirExists(t, filepath.Join(root, "abc"), "the purge must run once the write-back is done")
}

// A write-back that starts during a purge must wait for it and then run, not fail.
func TestRepoCacheGate_WriteBackStartedDuringPurgeWaits(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "abc"), 0o700))
	gate := NewRepoCacheGate(root)
	locker := gate.Guard(lock.NewInMemoryLocker())

	writeBackDone := make(chan error, 1)
	_, err := gate.Purge(func() (bool, error) {
		go func() {
			writeBackDone <- locker.WithLock("repo", func() error {
				return os.Mkdir(filepath.Join(root, "abc"), 0o700)
			})
		}()
		select {
		case err := <-writeBackDone:
			t.Fatalf("the write-back ran while the purge held the cache (err: %v)", err)
		case <-time.After(100 * time.Millisecond):
		}
		return false, nil
	})
	require.NoError(t, err)

	require.NoError(t, <-writeBackDone, "the write-back must run once the purge is done")
	assert.DirExists(t, filepath.Join(root, "abc"), "the write-back must see the purged cache")
}

func TestRepoCacheGate_GuardedLockerReturnsTheCallbackError(t *testing.T) {
	callbackErr := errors.New("push rejected")
	locker := NewRepoCacheGate(t.TempDir()).Guard(lock.NewInMemoryLocker())

	err := locker.WithLock("repo", func() error { return callbackErr })

	assert.ErrorIs(t, err, callbackErr)
}

func TestRepoCacheGate_UsageCountsOnlyCacheDirectories(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"1a2b3c4d5e6f7081", "ff"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, name, ".git"), 0o700))
	}
	require.NoError(t, os.Mkdir(filepath.Join(root, "lost+found"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "abc"), []byte("x"), 0o600))

	usage, err := NewRepoCacheGate(root).Usage()

	require.NoError(t, err)
	assert.Equal(t, 2, usage.Repos)
	assert.Positive(t, usage.TotalBytes)
	assert.LessOrEqual(t, usage.UsedBytes, usage.TotalBytes)
	assert.LessOrEqual(t, usage.AvailableBytes, usage.TotalBytes)
}

func TestRepoCacheGate_UsageReportsAMissingRoot(t *testing.T) {
	_, err := NewRepoCacheGate(filepath.Join(t.TempDir(), "missing")).Usage()

	require.ErrorContains(t, err, "failed to read the repository cache volume")
}

func TestVolumeUsage(t *testing.T) {
	t.Run("counts blocks in fragment-size units", func(t *testing.T) {
		usage, err := volumeUsage(syscall.Statfs_t{Bsize: 4096, Frsize: 1024, Blocks: 100, Bfree: 40, Bavail: 30})

		require.NoError(t, err)
		assert.Equal(t, RepoCacheUsage{TotalBytes: 102400, UsedBytes: 61440, AvailableBytes: 30720}, usage)
	})

	t.Run("falls back to the block size when the fragment size is unset", func(t *testing.T) {
		usage, err := volumeUsage(syscall.Statfs_t{Bsize: 4096, Blocks: 10, Bfree: 10, Bavail: 10})

		require.NoError(t, err)
		assert.Equal(t, uint64(40960), usage.TotalBytes)
	})

	t.Run("rejects a volume without a positive block size", func(t *testing.T) {
		_, err := volumeUsage(syscall.Statfs_t{Bsize: -1, Blocks: 10})

		require.ErrorContains(t, err, "invalid block size")
	})
}

func TestRepoCacheGate_UsageReportsARootThatIsNotADirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(root, []byte("x"), 0o600))

	_, err := NewRepoCacheGate(root).Usage()

	require.ErrorContains(t, err, "failed to list the repository cache")
}
