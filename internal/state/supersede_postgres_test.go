package state

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/lock"
	"github.com/shini4i/argo-watcher/internal/models"
)

// newImpatientState connects a state whose statements give up waiting on a row
// lock quickly, so a test can make one fail on demand instead of hanging. The
// lock_timeout rides on the DSN as a runtime parameter, the same trick
// newSchemalessState uses for search_path.
func newImpatientState(t *testing.T) *PostgresState {
	t.Helper()

	state := connectTestState(t, func(c *config.ServerConfig) {
		c.Db.DSN += " lock_timeout=200"
	})

	// A DSN that silently dropped the parameter would make the tests below hang
	// instead of exercising the failure they are about.
	var timeout string
	require.NoError(t, state.orm.Raw("SELECT current_setting('lock_timeout')").Scan(&timeout).Error)
	require.Equal(t, "200ms", timeout)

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
	added, cancelled, err := newImpatientState(t).SupersedeAndAdd(newer, "superseded")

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

// Advisory locks are one flat 64-bit namespace shared with the git write-back's
// per-repository keys, so the "app:" prefix is the only thing keeping an
// application from blocking on a repository's lock. Without it this hangs.
func TestPostgresState_AppLockDoesNotCollideWithRepositoryLocks(t *testing.T) {
	env := newPostgresTestEnv(t)

	db, err := env.state.orm.DB()
	require.NoError(t, err)

	// The key the write-back would take for a repository named "app-collision".
	held, err := db.Conn(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Close() })
	_, err = held.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", lock.GenerateLockID("app-collision"))
	require.NoError(t, err)

	_, _, err = newImpatientState(t).SupersedeAndAdd(sampleTask("app-collision"), "superseded")
	require.NoError(t, err, "an application must not wait on the lock of a same-named repository")
}

// The held key stands in for a repository lock that an app name was crafted to match. Its
// holder, a git write-back, reads the task status from this pool before it lets go, so
// submissions waiting on the key must never occupy every connection.
func TestPostgresState_WaitingSubmissionsLeaveConnectionsForTheLockHolder(t *testing.T) {
	holder, err := newPostgresTestEnv(t).state.orm.DB()
	require.NoError(t, err)
	env := newPostgresTestEnv(t)
	db, err := env.state.orm.DB()
	require.NoError(t, err)
	existing := env.addTask(t, sampleTask("app-written-back"))

	held, err := holder.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Rollback() })
	_, err = held.Exec("SELECT pg_advisory_xact_lock($1)", appLockID("app-crafted"))
	require.NoError(t, err)

	var submissions sync.WaitGroup
	errs := make(chan error, maxOpenConns+5)
	for range cap(errs) {
		submissions.Go(func() {
			_, _, err := env.state.SupersedeAndAdd(sampleTask("app-crafted"), "superseded")
			errs <- err
		})
	}
	require.Eventually(t, func() bool { return db.Stats().InUse >= maxConcurrentSubmissions },
		5*time.Second, 10*time.Millisecond)
	// Lets an uncapped backlog take the rest of the pool before it is queried.
	time.Sleep(300 * time.Millisecond)

	read := make(chan error, 1)
	go func() {
		_, err := env.state.GetTask(existing.Id)
		read <- err
	}()
	select {
	case err := <-read:
		assert.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Error("the lock holder could not query the pool its waiters hold")
	}

	require.NoError(t, held.Rollback())
	submissions.Wait()
	close(errs)
	for err := range errs {
		assert.NoError(t, err, "a submission must wait for the lock, not be refused")
	}
}

// Replicas of different versions run side by side during an upgrade and exclude each
// other only while they derive the same key.
func TestAppLockIDIsStableAcrossVersions(t *testing.T) {
	assert.Equal(t, lock.GenerateLockID("app:demo"), appLockID("demo"))
}

// A locked table stands in for a stalled connection: both queries must give up by
// themselves, or the monitor recording an outcome would never get to retry.
func TestPostgresState_SingleTaskQueriesGiveUpWhenStalled(t *testing.T) {
	env := newPostgresTestEnv(t)
	task := env.addTask(t, sampleTask("app-stalled"))

	tx := lockTasksTable(t, env)

	started := time.Now()
	readErr := make(chan error, 1)
	go func() {
		_, err := env.state.GetTask(task.Id)
		readErr <- err
	}()
	writeErr := env.state.SetTaskStatus(task.Id, models.StatusDeployedMessage, "")

	require.Error(t, writeErr)
	err := <-readErr
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrTaskNotFound, "an unreadable task is not a missing one")
	assert.Less(t, time.Since(started), 2*taskQueryTimeout)

	require.NoError(t, tx.Rollback())
	assertStatus(t, env.state, task.Id, models.StatusInProgressMessage)
}

// The reaper and the shutdown handover run each of these on one goroutine, so a statement
// that never returned would stop this replica from taking over any deployment.
func TestPostgresState_LeaseQueriesGiveUpWhenStalled(t *testing.T) {
	env := newPostgresTestEnv(t)
	task := env.addTask(t, sampleTask("app-stalled"))
	lockTasksTable(t, env)

	queries := map[string]func() error{
		"claim expired": func() error { _, err := env.state.ClaimExpiredTasks(1); return err },
		"claim":         func() error { return env.state.ClaimTask(task.Id) },
		"release":       func() error { _, err := env.state.ReleaseOwnedLeases(); return err },
		"confirm":       func() error { return env.state.RecordConfirmedApp(task.Id, []byte{1}) },
	}

	started := time.Now()
	var wg sync.WaitGroup
	for name, query := range queries {
		wg.Go(func() { assert.Error(t, query(), name) })
	}
	wg.Wait()
	assert.Less(t, time.Since(started), 2*taskQueryTimeout)
}

// A stalled submission must free its slot, or ten of them block every later one.
func TestPostgresState_SubmissionGivesUpWhenStalled(t *testing.T) {
	env := newPostgresTestEnv(t)
	env.state.longQueryTimeout = 500 * time.Millisecond
	lockTasksTable(t, env)

	started := time.Now()
	_, _, err := env.state.SupersedeAndAdd(sampleTask("app-stalled"), "superseded")

	require.Error(t, err)
	assert.Less(t, time.Since(started), 5*time.Second)
	assert.Empty(t, env.state.submissions)

	// Read before every submission, to tell a rollback from a deployment.
	_, _, err = env.state.GetTasks(models.TaskFilter{EndTime: float64(time.Now().Unix())})
	require.Error(t, err)
	assert.Less(t, time.Since(started), 5*time.Second)
}

// lockTasksTable stalls every query on the tasks table until the test ends.
func lockTasksTable(t *testing.T, env *postgresTestEnv) *sql.Tx {
	t.Helper()

	db, err := env.state.orm.DB()
	require.NoError(t, err)
	tx, err := db.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	_, err = tx.Exec("LOCK TABLE tasks IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)

	return tx
}
