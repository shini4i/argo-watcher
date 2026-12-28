package replica

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/models"
)

var testUsage = models.RepoCacheUsage{TotalBytes: 100 << 40, UsedBytes: 40, AvailableBytes: 50, Repos: 2}

// runStoreContract exercises what every Store must provide to a lone instance called "self".
func runStoreContract(t *testing.T, newStore func(t *testing.T) Store) {
	t.Helper()

	// only returns the single replica the store lists.
	only := func(t *testing.T, store Store) Replica {
		t.Helper()
		replicas, err := store.List()
		require.NoError(t, err)
		require.Len(t, replicas, 1)
		return replicas[0]
	}

	t.Run("lists the instance with its usage", func(t *testing.T) {
		store := newStore(t)
		require.NoError(t, store.Heartbeat(&testUsage))

		assert.Equal(t, Replica{Name: "self", Usage: &testUsage}, only(t, store))
	})

	t.Run("a later heartbeat replaces the usage, unknown included", func(t *testing.T) {
		store := newStore(t)
		require.NoError(t, store.Heartbeat(&testUsage))
		require.NoError(t, store.Heartbeat(nil))

		assert.Nil(t, only(t, store).Usage)
	})

	for name, target := range map[string]string{"all replicas": "", "the instance by name": "self"} {
		t.Run("a purge of "+name+" stays pending until finished", func(t *testing.T) {
			store := newStore(t)
			require.NoError(t, store.Heartbeat(&testUsage))
			requested, err := store.PurgeRequested()
			require.NoError(t, err)
			require.False(t, requested)

			asked, err := store.RequestPurge(target)
			require.NoError(t, err)
			assert.Equal(t, 1, asked)

			require.NoError(t, store.Heartbeat(&testUsage), "a heartbeat must not drop the request")
			requested, err = store.PurgeRequested()
			require.NoError(t, err)
			assert.True(t, requested)
			assert.True(t, only(t, store).PurgePending)

			require.NoError(t, store.FinishPurge(3, true))
			requested, err = store.PurgeRequested()
			require.NoError(t, err)
			assert.False(t, requested)
			self := only(t, store)
			assert.False(t, self.PurgePending)
			require.NotNil(t, self.LastPurge)
			assert.Equal(t, 3, self.LastPurge.Removed)
			assert.True(t, self.LastPurge.Failed)
			assert.WithinDuration(t, time.Now(), self.LastPurge.FinishedAt, time.Minute)
		})
	}

	t.Run("a purge of an unknown replica asks nobody", func(t *testing.T) {
		store := newStore(t)
		require.NoError(t, store.Heartbeat(&testUsage))

		asked, err := store.RequestPurge("other")

		require.NoError(t, err)
		assert.Zero(t, asked)
		assert.False(t, only(t, store).PurgePending)
	})
}

func TestInMemoryStore(t *testing.T) {
	runStoreContract(t, func(*testing.T) Store { return NewInMemoryStore("self") })

	t.Run("lists the instance before its first heartbeat", func(t *testing.T) {
		replicas, err := NewInMemoryStore("self").List()
		require.NoError(t, err)
		assert.Equal(t, []Replica{{Name: "self"}}, replicas)
	})
}
