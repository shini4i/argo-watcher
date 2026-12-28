package replica

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB returns the migrated test database with an empty replicas table. It skips the
// test unless POSTGRES_DSN is set.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_DSN")
	if testing.Short() || dsn == "" {
		t.Skip("POSTGRES_DSN is not set or short mode is on")
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	empty := func() { require.NoError(t, db.Exec("DELETE FROM replicas").Error) }
	empty()
	t.Cleanup(func() {
		empty()
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// lastSeen moves a replica's last heartbeat into the past.
func lastSeen(t *testing.T, db *gorm.DB, name, ago string) {
	t.Helper()
	require.NoError(t, db.Exec("UPDATE replicas SET last_seen_at = now() - ?::interval WHERE name = ?", ago, name).Error)
}

func names(t *testing.T, store Store) []string {
	t.Helper()
	replicas, err := store.List()
	require.NoError(t, err)
	result := make([]string, len(replicas))
	for i, replica := range replicas {
		result[i] = replica.Name
	}
	return result
}

func purgeRequested(t *testing.T, store Store) bool {
	t.Helper()
	requested, err := store.PurgeRequested()
	require.NoError(t, err)
	return requested
}

func TestPostgresStore(t *testing.T) {
	runStoreContract(t, func(t *testing.T) Store { return NewPostgresStore(newTestDB(t), "self") })
}

func TestPostgresStore_SharedAcrossReplicas(t *testing.T) {
	db := newTestDB(t)
	first, second := NewPostgresStore(db, "aw-0"), NewPostgresStore(db, "aw-1")
	require.NoError(t, second.Heartbeat(nil))
	require.NoError(t, first.Heartbeat(&testUsage))

	assert.Equal(t, []string{"aw-0", "aw-1"}, names(t, second))

	asked, err := first.RequestPurge("aw-1")
	require.NoError(t, err)
	assert.Equal(t, 1, asked)
	assert.False(t, purgeRequested(t, first), "a purge of one replica must leave the others alone")
	assert.True(t, purgeRequested(t, second))

	asked, err = second.RequestPurge("")
	require.NoError(t, err)
	assert.Equal(t, 2, asked)
	require.NoError(t, second.FinishPurge(1, false))
	assert.True(t, purgeRequested(t, first), "one replica finishing must not clear another's request")
	assert.False(t, purgeRequested(t, second))
}

func TestPostgresStore_StoppedReplicas(t *testing.T) {
	t.Run("a silent replica drops off the list and is not asked to purge", func(t *testing.T) {
		db := newTestDB(t)
		live, dead := NewPostgresStore(db, "live"), NewPostgresStore(db, "dead")
		require.NoError(t, live.Heartbeat(nil))
		require.NoError(t, dead.Heartbeat(nil))
		lastSeen(t, db, "dead", "31 seconds")

		assert.Equal(t, []string{"live"}, names(t, live))
		asked, err := live.RequestPurge("")
		require.NoError(t, err)
		assert.Equal(t, 1, asked)
		asked, err = live.RequestPurge("dead")
		require.NoError(t, err)
		assert.Zero(t, asked)
	})

	t.Run("a replica that leaves is unlisted at once and finds its purge on return", func(t *testing.T) {
		db := newTestDB(t)
		peer, restarted := NewPostgresStore(db, "aw-0"), NewPostgresStore(db, "aw-1")
		require.NoError(t, peer.Heartbeat(nil))
		require.NoError(t, restarted.Heartbeat(nil))
		_, err := peer.RequestPurge("aw-1")
		require.NoError(t, err)

		require.NoError(t, restarted.Leave())
		assert.Equal(t, []string{"aw-0"}, names(t, peer))
		require.NoError(t, peer.Heartbeat(nil), "a peer's cleanup must keep a recently stopped replica")

		returned := NewPostgresStore(db, "aw-1")
		require.NoError(t, returned.Heartbeat(nil))
		assert.True(t, purgeRequested(t, returned))
	})

	t.Run("a replica gone for a day is deleted by another's heartbeat", func(t *testing.T) {
		db := newTestDB(t)
		live, gone := NewPostgresStore(db, "live"), NewPostgresStore(db, "gone")
		require.NoError(t, gone.Heartbeat(nil))
		lastSeen(t, db, "gone", "25 hours")

		require.NoError(t, live.Heartbeat(nil))

		var rows int64
		require.NoError(t, db.Raw("SELECT count(*) FROM replicas").Scan(&rows).Error)
		assert.Equal(t, int64(1), rows)
	})
}

func TestPostgresStore_SurfacesErrors(t *testing.T) {
	newTestDB(t)
	closed, err := gorm.Open(postgres.Open(os.Getenv("POSTGRES_DSN")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	conn, err := closed.DB()
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	store := NewPostgresStore(closed, "self")

	_, err = store.List()
	assert.Error(t, err)
	_, err = store.PurgeRequested()
	assert.Error(t, err)
	_, err = store.RequestPurge("")
	assert.Error(t, err)
	assert.Error(t, store.Heartbeat(nil))
}
