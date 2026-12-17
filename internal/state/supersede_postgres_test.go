package state

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/models"
)

// newImpatientState returns a second replica whose submissions give up waiting on a lock
// quickly, so a test can make one fail on demand instead of waiting out the real limit.
func (env *postgresTestEnv) newImpatientState(t *testing.T) *PostgresState {
	t.Helper()

	state := env.secondReplica(t)
	state.lockTimeout = 200 * time.Millisecond

	return state
}

// holdRowLock takes an exclusive lock on one task row from its own connection and
// keeps it until the test ends, so any UPDATE of that row elsewhere times out.
func holdRowLock(t *testing.T, env *postgresTestEnv, id string) {
	t.Helper()

	db, err := env.state.orm.DB()
	require.NoError(t, err)

	tx, err := db.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })

	_, err = tx.Exec("SELECT id FROM tasks WHERE id = $1 FOR UPDATE", id)
	require.NoError(t, err)
}

// The savepoint is the only reason the supersede keeps its best-effort contract
// now that it shares a transaction with the insert: without it the failed UPDATE
// poisons the transaction and the deployment is refused, which is exactly the
// outcome best-effort exists to avoid.
func TestPostgresState_SupersedeFailureStillStoresTheTask(t *testing.T) {
	env := newPostgresTestEnv(t)

	blocked := env.addTask(t, sampleTask("app-savepoint"))
	holdRowLock(t, env, blocked.Id)

	newer := sampleTask("app-savepoint")
	added, cancelled, err := env.newImpatientState(t).SupersedeAndAdd(newer, "superseded")

	require.NoError(t, err, "a supersede that timed out must not refuse the deployment")
	require.NotNil(t, added)
	assert.Equal(t, models.StatusInProgressMessage, added.Status)
	assert.Equal(t, int64(0), cancelled, "nothing was superseded, and the count must say so")

	assertStatus(t, env.state, blocked.Id, models.StatusInProgressMessage)
}

// The failure direction of the atomicity: the old two-step code committed the
// cancellation and then failed the insert, leaving the app with a cancelled
// rollout and no replacement. One transaction is what makes that impossible.
func TestPostgresState_RejectedInsertRollsBackTheSupersede(t *testing.T) {
	env := newPostgresTestEnv(t)

	existing := env.addTask(t, sampleTask("app-rollback"))

	// app.author is varchar(255), so this insert is rejected after the supersede
	// has already updated the row.
	newer := sampleTask("app-rollback")
	newer.Author = strings.Repeat("a", 300)

	added, cancelled, err := env.state.SupersedeAndAdd(newer, "superseded")

	require.Error(t, err, "an insert the schema rejects must fail the whole submission")
	assert.Nil(t, added)
	assert.Equal(t, int64(0), cancelled)

	assertStatus(t, env.state, existing.Id, models.StatusInProgressMessage)
	got, err := env.state.GetTask(existing.Id)
	require.NoError(t, err)
	assert.Empty(t, got.StatusReason, "the rolled-back supersede must leave no reason behind")

	stored, _, _ := env.state.GetTasks(models.TaskFilter{EndTime: float64(time.Now().Add(time.Hour).Unix()), App: "app-rollback"})
	assert.Len(t, stored, 1, "the rejected task must not be stored")
}

// An anonymous caller chooses the app name, and an FNV-1a collision with a repository URL
// is computable. App keys therefore live in a key space the write-back's locks are not in,
// which this shows with the strongest collision there is: the same 64 bits.
func TestPostgresState_AppLockCannotReachRepositoryLocks(t *testing.T) {
	env := newPostgresTestEnv(t)

	app := "app-collision"
	repositoryKey := int64(appLockClass)<<32 | int64(uint32(appLockID(app)))
	env.holdAdvisoryLock(t, "SELECT pg_advisory_lock($1)", repositoryKey)

	_, _, err := env.newImpatientState(t).SupersedeAndAdd(sampleTask(app), "superseded")
	require.NoError(t, err, "a submission must never wait on a repository's lock")
}

// Without a limit, submissions queued behind a stuck one would hold every pooled
// connection for as long as it lives.
func TestPostgresState_SubmissionGivesUpOnAHeldAppLock(t *testing.T) {
	env := newPostgresTestEnv(t)

	app := "app-held"
	env.holdAdvisoryLock(t, "SELECT pg_advisory_lock($1, $2)", appLockClass, appLockID(app))

	_, _, err := env.newImpatientState(t).SupersedeAndAdd(sampleTask(app), "superseded")
	require.ErrorContains(t, err, "lock timeout")

	_, _, err = env.newImpatientState(t).SupersedeAndAdd(sampleTask("app-other"), "superseded")
	require.NoError(t, err, "another application must not queue behind it")

	var timeout string
	require.NoError(t, env.state.orm.Raw("SELECT current_setting('lock_timeout')").Scan(&timeout).Error)
	assert.Equal(t, "0", timeout, "the limit must not leak to the next user of the connection")
}

func TestPostgresState_ConnectBoundsSubmissionLocks(t *testing.T) {
	assert.Equal(t, submissionLockTimeout, newPostgresTestEnv(t).state.lockTimeout)
}

// holdAdvisoryLock takes an advisory lock on its own connection until the test ends.
func (env *postgresTestEnv) holdAdvisoryLock(t *testing.T, query string, keys ...any) {
	t.Helper()

	db, err := env.state.orm.DB()
	require.NoError(t, err)
	held, err := db.Conn(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = held.ExecContext(context.Background(), "SELECT pg_advisory_unlock_all()")
		_ = held.Close()
	})

	_, err = held.ExecContext(context.Background(), query, keys...)
	require.NoError(t, err)
}
