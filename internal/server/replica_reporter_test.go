package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/lock"
	"github.com/shini4i/argo-watcher/internal/replica"
)

// self returns the only replica the fixture's registry lists.
func (fixture *repoCacheFixture) self(t *testing.T) replica.Replica {
	t.Helper()
	replicas, err := fixture.env.replicas.List()
	require.NoError(t, err)
	require.Len(t, replicas, 1)
	return replicas[0]
}

func TestPurgeIfRequested(t *testing.T) {
	t.Run("leaves the cache alone without a request", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)

		fixture.env.purgeIfRequested()

		assert.DirExists(t, filepath.Join(fixture.root, "abc123"))
		assert.Nil(t, fixture.self(t).LastPurge)
	})

	t.Run("purges once and reports the outcome with fresh usage", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		_, err := fixture.env.replicas.RequestPurge("")
		require.NoError(t, err)

		fixture.env.purgeIfRequested()
		fixture.env.purgeIfRequested()

		assert.NoDirExists(t, filepath.Join(fixture.root, "abc123"))
		self := fixture.self(t)
		assert.False(t, self.PurgePending)
		require.NotNil(t, self.LastPurge)
		assert.Equal(t, 1, self.LastPurge.Removed, "a second run would report 0")
		assert.False(t, self.LastPurge.Failed)
		require.NotNil(t, self.Usage)
		assert.Zero(t, self.Usage.Repos)
	})

	t.Run("reports a failed purge", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores the directory permissions this test relies on")
		}
		fixture := privilegedRepoCacheFixture(t)
		stuck := filepath.Join(fixture.root, "abc123")
		require.NoError(t, os.Chmod(stuck, 0o500))
		t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
		_, err := fixture.env.replicas.RequestPurge("")
		require.NoError(t, err)

		fixture.env.purgeIfRequested()

		self := fixture.self(t)
		assert.False(t, self.PurgePending)
		require.NotNil(t, self.LastPurge)
		assert.True(t, self.LastPurge.Failed)
	})

	t.Run("runs again when the outcome could not be recorded", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		_, err := fixture.env.replicas.RequestPurge("")
		require.NoError(t, err)
		fixture.env.replicas = &flakyFinish{Store: fixture.env.replicas}

		fixture.env.purgeIfRequested()
		assert.NoDirExists(t, filepath.Join(fixture.root, "abc123"))
		assert.True(t, fixture.self(t).PurgePending)

		fixture.env.purgeIfRequested()
		self := fixture.self(t)
		assert.False(t, self.PurgePending)
		require.NotNil(t, self.LastPurge)
		assert.False(t, self.LastPurge.Failed)
	})

	t.Run("deletes nothing while the registry is unreachable", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		fixture.env.replicas = brokenReplicas{}

		fixture.env.purgeIfRequested()

		assert.DirExists(t, filepath.Join(fixture.root, "abc123"))
	})
}

// flakyFinish fails the first attempt to record a purge outcome.
type flakyFinish struct {
	replica.Store
	failedOnce bool
}

func (s *flakyFinish) FinishPurge(removed int, failed bool) error {
	if !s.failedOnce {
		s.failedOnce = true
		return errors.New("database down")
	}
	return s.Store.FinishPurge(removed, failed)
}

// signalRequested announces that the purge loop has seen its request.
type signalRequested struct {
	replica.Store
	once sync.Once
	seen chan struct{}
}

func (s *signalRequested) PurgeRequested() (bool, error) {
	defer s.once.Do(func() { close(s.seen) })
	return s.Store.PurgeRequested()
}

// The phase after Shutdown drains the write-backs a waiting purge waits for, so the purge
// must not use up its time.
func TestStartReplicaReporter_WaitingPurgeDoesNotHoldUpShutdown(t *testing.T) {
	fixture := privilegedRepoCacheFixture(t)
	_, err := fixture.env.replicas.RequestPurge("")
	require.NoError(t, err)
	store := &signalRequested{Store: fixture.env.replicas, seen: make(chan struct{})}
	fixture.env.replicas = store

	require.NoError(t, fixture.env.repoCache.Guard(lock.NewInMemoryLocker()).WithLock("repo", func() error {
		fixture.env.StartReplicaReporter()
		<-store.seen
		fixture.env.beginDraining()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		fixture.env.Shutdown(ctx)
		assert.NoError(t, ctx.Err(), "shutdown waited for the purge")
		return nil
	}))

	assert.True(t, fixture.self(t).PurgePending)
}

// A purge waits for running write-backs, for minutes at worst. The heartbeat must go on
// meanwhile, or a busy replica would drop off the list.
func TestReplicaReporter_HeartbeatContinuesWhileAPurgeWaits(t *testing.T) {
	fixture := privilegedRepoCacheFixture(t)
	_, err := fixture.env.replicas.RequestPurge("")
	require.NoError(t, err)

	release, holding := make(chan struct{}), make(chan struct{})
	go func() {
		_ = fixture.env.repoCache.Guard(lock.NewInMemoryLocker()).WithLock("repo", func() error {
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding

	reporterDone := make(chan struct{})
	go func() {
		fixture.env.reportReplica(time.Millisecond)
		close(reporterDone)
	}()
	go fixture.env.servePurgeRequests(time.Millisecond)

	require.NoError(t, os.Mkdir(filepath.Join(fixture.root, "def456"), 0o700))
	require.Eventually(t, func() bool {
		usage := fixture.self(t).Usage
		return usage != nil && usage.Repos == 2
	}, 5*time.Second, time.Millisecond, "the usage must keep updating while the purge waits")
	assert.True(t, fixture.self(t).PurgePending)

	close(release)
	require.Eventually(t, func() bool { return !fixture.self(t).PurgePending }, 5*time.Second, time.Millisecond)

	close(fixture.env.shutdownCh)
	select {
	case <-reporterDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the reporter must stop with the shutdown channel")
	}
}

// leaveRecorder notes that the instance left the registry.
type leaveRecorder struct {
	replica.Store
	left bool
}

func (r *leaveRecorder) Leave() error {
	r.left = true
	return nil
}

func TestReplicaReporter_LeavesOnShutdown(t *testing.T) {
	fixture := privilegedRepoCacheFixture(t)
	recorder := &leaveRecorder{Store: fixture.env.replicas}
	fixture.env.replicas = recorder
	close(fixture.env.shutdownCh)

	fixture.env.reportReplica(time.Hour)

	assert.True(t, recorder.left)
}

func TestServePurgeRequests_StartsNoPurgeWhileDraining(t *testing.T) {
	fixture := privilegedRepoCacheFixture(t)
	_, err := fixture.env.replicas.RequestPurge("")
	require.NoError(t, err)
	fixture.env.beginDraining()

	fixture.env.servePurgeRequests(time.Hour)

	assert.DirExists(t, filepath.Join(fixture.root, "abc123"))
	assert.True(t, fixture.self(t).PurgePending, "the request must survive for the next start")
}

// Purging once the shutdown began would make the queued write-backs clone again, within
// what is left of the shutdown budget.
func TestPurgeIfRequested_GivesUpWhenShutdownBeginsWhileItWaits(t *testing.T) {
	fixture := privilegedRepoCacheFixture(t)
	_, err := fixture.env.replicas.RequestPurge("")
	require.NoError(t, err)

	purgeDone := make(chan struct{})
	require.NoError(t, fixture.env.repoCache.Guard(lock.NewInMemoryLocker()).WithLock("repo", func() error {
		go func() {
			fixture.env.purgeIfRequested()
			close(purgeDone)
		}()
		time.Sleep(50 * time.Millisecond) // lets the purge reach the gate
		fixture.env.beginDraining()
		return nil
	}))
	<-purgeDone

	assert.DirExists(t, filepath.Join(fixture.root, "abc123"))
	self := fixture.self(t)
	assert.True(t, self.PurgePending, "the request must survive for the next start")
	assert.Nil(t, self.Usage, "a stopping replica must not send another heartbeat")
}
