package argocd

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// heldLocker stands in for a write-back that is under way until release is closed.
type heldLocker struct {
	release chan struct{}
}

func (l heldLocker) WithLock(string, func() error) error {
	<-l.release
	return nil
}

// The process exits right after Close, so a write-back still running then dies mid-push.
func TestGitUpdater_CloseWaitsForASingleWriteBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		locker := heldLocker{release: make(chan struct{})}
		gitUpdater := NewGitUpdater(locker, "/tmp/cache", nil, nil)

		written := make(chan error, 1)
		go func() { written <- gitUpdater.UpdateIfNeeded(managedApp(), shutdownTestTask("running")) }()
		synctest.Wait()

		closed := make(chan struct{})
		go func() {
			gitUpdater.Close(context.Background())
			close(closed)
		}()
		synctest.Wait()

		select {
		case <-closed:
			t.Error("Close returned while a write-back was still running")
		default:
		}

		late := make(chan error, 1)
		go func() { late <- gitUpdater.UpdateIfNeeded(managedApp(), shutdownTestTask("late")) }()
		synctest.Wait()

		close(locker.release)
		<-closed
		require.NoError(t, <-written)
		assert.ErrorIs(t, <-late, errWritebackDraining, "nothing would wait for a write-back started after Close")
	})
}

func TestGitUpdater_CloseGivesUpAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		locker := heldLocker{release: make(chan struct{})}
		defer close(locker.release)
		gitUpdater := NewGitUpdater(locker, "/tmp/cache", nil, nil)

		go func() { _ = gitUpdater.UpdateIfNeeded(managedApp(), shutdownTestTask("stuck")) }()
		synctest.Wait()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		start := time.Now()
		gitUpdater.Close(ctx)
		assert.Equal(t, 10*time.Second, time.Since(start))
	})
}
