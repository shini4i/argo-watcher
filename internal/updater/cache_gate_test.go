package updater

import (
	"errors"
	"os"
	"path/filepath"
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
	assert.False(t, gate.Purging(), "a refused purge must not keep rejecting deployments")
	assert.DirExists(t, filepath.Join(root, "abc"))
}

func TestRepoCacheGate_PurgeRefusedWhenTasksCannotBeCounted(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "abc"), 0o700))
	readErr := errors.New("database down")

	gate := NewRepoCacheGate(root)
	_, err := gate.Purge(func() (bool, error) { return false, readErr })

	require.ErrorIs(t, err, readErr)
	assert.False(t, gate.Purging(), "a refused purge must not keep rejecting deployments")
	assert.DirExists(t, filepath.Join(root, "abc"))
}

func TestRepoCacheGate_PurgingIsReportedOnlyDuringAPurge(t *testing.T) {
	gate := NewRepoCacheGate(t.TempDir())
	assert.False(t, gate.Purging())

	_, err := gate.Purge(func() (bool, error) {
		assert.True(t, gate.Purging(), "a purge must be visible while it decides")
		return false, nil
	})

	require.NoError(t, err)
	assert.False(t, gate.Purging())

	var nilGate *RepoCacheGate
	assert.False(t, nilGate.Purging(), "a nil gate never purges")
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

func TestRepoCacheGate_GuardedLockerReturnsTheCallbackError(t *testing.T) {
	callbackErr := errors.New("push rejected")
	locker := NewRepoCacheGate(t.TempDir()).Guard(lock.NewInMemoryLocker())

	err := locker.WithLock("repo", func() error { return callbackErr })

	assert.ErrorIs(t, err, callbackErr)
}
