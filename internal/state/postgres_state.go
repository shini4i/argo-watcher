package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"gorm.io/datatypes"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/lock"
	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/state/state_models"
)

const whereStatusEquals = "status = ?"

// whereStatusAppNotFound is a literal rather than a bound parameter, so even a generic
// plan can match the predicate of the partial index idx_tasks_app_not_found.
const whereStatusAppNotFound = "status = 'app not found'"

// supersedeSavepoint names the savepoint SupersedeAndAdd rolls back to when the
// supersede fails, so the insert it shares a transaction with can still proceed.
const supersedeSavepoint = "supersede"

// retentionDeleteBatchSize is how many expired tasks one DELETE removes. It
// keeps each statement short enough not to hold locks or grow a transaction for
// long, while still draining a large backlog in few enough round trips.
const retentionDeleteBatchSize = 1000

type PostgresState struct {
	orm *gorm.DB
	// ownerId identifies this process as the holder of task leases. It is unique
	// per process, so a restarted pod never inherits its predecessor's claims.
	ownerId string
	// retentionEnabled and retentionDays configure the removal of finished tasks
	// older than the window, performed by the obsolete-task sweep.
	retentionEnabled bool
	retentionDays    int
	// submissions holds one slot per submission that has a pooled connection.
	submissions chan struct{}
	// longQueryTimeout bounds a task listing, and a submission once it has its slot.
	longQueryTimeout time.Duration
}

var _ TaskRepository = (*PostgresState)(nil)

// Connect establishes a connection to the PostgreSQL database using the provided server configuration.
// It emits an INFO log before dialing (the first line at the default log level, so a stalled
// connection is diagnosable) and relies on the DSN's connect_timeout to fail fast when Postgres is
// unreachable rather than blocking on the OS TCP timeout.
func (state *PostgresState) Connect(serverConfig *config.ServerConfig) error {
	slog.Info("Connecting to PostgreSQL database...")
	if orm, err := gorm.Open(postgres.Open(serverConfig.Db.DSN)); err != nil {
		return err
	} else {
		state.orm = orm
	}

	sqlDB, err := state.orm.DB()
	if err != nil {
		return fmt.Errorf("could not reach the underlying connection pool: %w", err)
	}
	configurePool(sqlDB)

	ownerId, err := newOwnerId()
	if err != nil {
		return err
	}
	state.ownerId = ownerId
	slog.Debug("Task lease owner id assigned", "owner_id", ownerId)

	state.submissions = make(chan struct{}, maxConcurrentSubmissions)
	state.longQueryTimeout = longQueryTimeout

	state.retentionEnabled = serverConfig.TaskRetentionEnabled
	state.retentionDays = serverConfig.TaskRetentionDays
	if state.retentionEnabled {
		slog.Info("Task retention is enabled", "retention_days", state.retentionDays)
	}

	return nil
}

// Connection-pool bounds. database/sql defaults to an unlimited pool, so a burst of
// concurrent deployments could open a connection each and exhaust the server's
// max_connections — taking down every other client of that database with it.
const (
	maxOpenConns    = 20
	maxIdleConns    = 10
	connMaxLifetime = 30 * time.Minute
	connMaxIdleTime = 5 * time.Minute
)

// maxConcurrentSubmissions keeps submissions from taking the whole pool while they wait
// for their application lock. An app name can be crafted to collide with a repository
// lock, whose holder queries this pool and would otherwise deadlock with its own waiters.
const maxConcurrentSubmissions = maxOpenConns / 2

// longQueryTimeout is longer than taskQueryTimeout because a submission waits by design for
// the others of its application, and a listing may scan a long history. It matches the web UI's
// request timeout and stays below the CI client's 60s.
const longQueryTimeout = 30 * time.Second

// configurePool bounds the pool. Queries queue in Go once the cap is reached, which
// is safe only because nothing holds a connection from this pool across work that
// queries it again — the advisory locker holds its own pool for exactly that reason
// (lock.NewPostgresLockerPool).
func configurePool(sqlDB *sql.DB) {
	sqlDB.SetMaxOpenConns(maxOpenConns)
	sqlDB.SetMaxIdleConns(maxIdleConns)
	sqlDB.SetConnMaxLifetime(connMaxLifetime)
	sqlDB.SetConnMaxIdleTime(connMaxIdleTime)
}

// AddTask returns the task with the DB-generated id and timestamps, in Unix seconds.
func (state *PostgresState) AddTask(task models.Task) (*models.Task, error) {
	return insertTask(state.orm, task)
}

// insertTask writes the task row and returns the task with its server-owned
// fields filled in. It takes the handle so it can run inside a transaction.
func insertTask(tx *gorm.DB, task models.Task) (*models.Task, error) {
	ormTask := state_models.TaskModel{
		Images:           datatypes.NewJSONSlice(task.Images),
		Status:           models.StatusInProgressMessage,
		ApplicationName:  sql.NullString{String: task.App, Valid: true},
		Author:           sql.NullString{String: task.Author, Valid: true},
		Project:          sql.NullString{String: task.Project, Valid: true},
		IsRollback:       task.IsRollback,
		RollbackTargetId: task.RollbackTargetId,
		Validated:        task.Validated,
		Timeout:          task.Timeout,
		Refresh:          nullBoolFromPointer(task.Refresh),
	}

	if err := tx.Create(&ormTask).Error; err != nil {
		slog.Error("Failed to create task database record", "error", err)
		return nil, fmt.Errorf("failed to create task in database")
	}

	task.Id = ormTask.Id.String()
	task.Created = float64(ormTask.Created.Unix())
	task.Updated = float64(ormTask.Updated.Unix())
	task.Status = models.StatusInProgressMessage

	return &task, nil
}

// escapeLikePattern neutralises the LIKE wildcards in a user-supplied search
// term so it matches literally. It pairs with `ESCAPE '\'` in the query.
func escapeLikePattern(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

// appSummaryAggregate is one row of the per-app aggregate query.
type appSummaryAggregate struct {
	App                   string
	Total                 int64
	Failed                int64
	Running               int64
	Deployed              int64
	MedianDurationSeconds float64
}

// appSummaryRecent is one of the newest rows of an app, ordered by recency.
type appSummaryRecent struct {
	App          string
	Project      string
	Status       string
	StatusReason string
	Created      time.Time
}

// The counters are exact for the window: Postgres groups every matching row,
// where the browser could only group one page of them.
const appSummaryAggregateSQL = `
SELECT
    app,
    count(*) AS total,
    count(*) FILTER (WHERE status IN (?)) AS failed,
    count(*) FILTER (WHERE status = ?) AS running,
    count(*) FILTER (WHERE status = ?) AS deployed,
    coalesce(
        percentile_cont(0.5) WITHIN GROUP (
            ORDER BY extract(epoch FROM (updated - created))
        ) FILTER (WHERE status <> ? AND updated >= created),
        0
    ) AS median_duration_seconds
FROM tasks
WHERE created > ? AND created <= ?
GROUP BY app
ORDER BY app`

// Recency is computed over the same window, so the strip and the counters can
// never disagree about which tasks the window contains.
const appSummaryRecentSQL = `
SELECT app, project, status, coalesce(status_reason, '') AS status_reason, created
FROM (
    SELECT app, project, status, status_reason, created, id,
           row_number() OVER (PARTITION BY app ORDER BY created DESC, id DESC) AS recency
    FROM tasks
    WHERE created > ? AND created <= ?
) ranked
WHERE recency <= ?
ORDER BY app, created DESC, id DESC`

// GetAppSummaries aggregates the window per application in two queries: the
// counters and median, then the newest rows per app for the outcome strip. Both
// run in one REPEATABLE READ transaction, so a task inserted or swept between
// them cannot leave an app counted here and unreported there.
func (state *PostgresState) GetAppSummaries(filter models.TaskFilter) ([]models.AppSummary, error) {
	startTimeUTC := time.Unix(int64(filter.StartTime), 0).UTC()
	endTimeUTC := time.Unix(int64(filter.EndTime), 0).UTC()

	var aggregates []appSummaryAggregate
	var recent []appSummaryRecent

	// Read-only, so the commit error gorm returns here carries no lost work.
	err := state.orm.Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(
			appSummaryAggregateSQL,
			models.FailedTaskStatuses(),
			models.StatusInProgressMessage,
			models.StatusDeployedMessage,
			models.StatusInProgressMessage,
			startTimeUTC,
			endTimeUTC,
		).Scan(&aggregates).Error; err != nil {
			return fmt.Errorf("failed to aggregate app summaries: %w", err)
		}

		if err := tx.Raw(
			appSummaryRecentSQL, startTimeUTC, endTimeUTC, models.RecentOutcomeLimit,
		).Scan(&recent).Error; err != nil {
			return fmt.Errorf("failed to query recent app outcomes: %w", err)
		}

		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		slog.Error("Failed to read app summaries", "error", err)
		return nil, err
	}

	byApp := make(map[string][]appSummaryRecent, len(aggregates))
	for _, row := range recent {
		byApp[row.App] = append(byApp[row.App], row)
	}

	summaries := make([]models.AppSummary, 0, len(aggregates))
	for _, aggregate := range aggregates {
		summary := models.AppSummary{
			App:                   aggregate.App,
			Total:                 aggregate.Total,
			Failed:                aggregate.Failed,
			Running:               aggregate.Running,
			Deployed:              aggregate.Deployed,
			MedianDurationSeconds: aggregate.MedianDurationSeconds,
			RecentStatuses:        []string{},
		}

		rows := byApp[aggregate.App]
		for _, row := range rows {
			summary.RecentStatuses = append(summary.RecentStatuses, row.Status)
		}
		if len(rows) > 0 {
			newest := rows[0]
			summary.Project = newest.Project
			summary.LastStatus = newest.Status
			summary.LastStatusReason = newest.StatusReason
			summary.LastCreated = float64(newest.Created.Unix())
		}

		summaries = append(summaries, summary)
	}

	return summaries, nil
}

// GetTasks retrieves the tasks matching filter. Empty filter values (App, Statuses,
// Author, Search) are wildcards, and the Search clause mirrors models.Task.MatchesSearch.
// It errors once the reads outlast longQueryTimeout.
func (state *PostgresState) GetTasks(filter models.TaskFilter) ([]models.Task, int64, error) {
	startTimeUTC := time.Unix(int64(filter.StartTime), 0).UTC()
	endTimeUTC := time.Unix(int64(filter.EndTime), 0).UTC()

	ctx, cancel := context.WithTimeout(context.Background(), state.longQueryTimeout)
	defer cancel()

	query := state.orm.WithContext(ctx).Model(&state_models.TaskModel{}).Where("created > ?", startTimeUTC).Where("created <= ?", endTimeUTC)
	if filter.App != "" {
		query = query.Where(`"tasks"."app" = ?`, filter.App)
	}
	if len(filter.Statuses) > 0 {
		query = query.Where(`"tasks"."status" IN ?`, filter.Statuses)
	}
	if filter.ValidatedOnly {
		query = query.Where(`"tasks"."validated"`)
	}
	if filter.Author != "" {
		query = query.Where(`lower("tasks"."author") = lower(?)`, filter.Author)
	}
	if filter.Search != "" {
		// A leading-wildcard ILIKE cannot use an index, so this is a filter over
		// the rows the `created` range already selected.
		pattern := "%" + escapeLikePattern(filter.Search) + "%"
		query = query.Where(
			`("tasks"."app" ILIKE ? ESCAPE '\'
			  OR "tasks"."author" ILIKE ? ESCAPE '\'
			  OR EXISTS (
			      SELECT 1 FROM jsonb_array_elements("tasks"."images") AS image
			      WHERE coalesce(image->>'image', '') || ':' || coalesce(image->>'tag', '')
			            ILIKE ? ESCAPE '\'
			  ))`,
			pattern, pattern, pattern)
	}

	countQuery := query.Session(&gorm.Session{})
	var total int64
	if err := countQuery.Count(&total).Error; err != nil {
		slog.Error("Failed to count tasks", "error", err)
		return nil, 0, err
	}

	if filter.Limit > 0 {
		query = query.Limit(filter.Limit)
	}
	if filter.Offset > 0 {
		query = query.Offset(filter.Offset)
	}

	// created is a timestamptz, so a tie needs microsecond-identical rows; id breaks
	// it only to keep the page totally ordered across offsets.
	query = query.Order("created DESC, id DESC")

	var ormTasks []state_models.TaskModel
	if err := query.Find(&ormTasks).Error; err != nil {
		slog.Error("Failed to query tasks", "error", err)
		return nil, 0, err
	}

	tasks := make([]models.Task, len(ormTasks))
	for i, ormTask := range ormTasks {
		tasks[i] = *ormTask.ConvertToExternalTask()
	}

	return tasks, total, nil
}

// taskQueryTimeout bounds one read, status write or lease statement. The DSN's
// connect_timeout does not cover a statement on an open connection, so a stalled one would
// block the rollout monitor or the reaper indefinitely.
const taskQueryTimeout = 5 * time.Second

// GetTask retrieves a task by id. It returns ErrTaskNotFound when the id is
// malformed or no matching row exists, and a wrapped error for any other
// retrieval failure so callers can distinguish 404 from 500.
func (state *PostgresState) GetTask(id string) (*models.Task, error) {
	// The id column is a uuid, so a malformed id can never match a row. Treat it
	// as not-found instead of letting Postgres raise a syntax error, which would
	// otherwise surface as a client-triggerable HTTP 500 and ERROR-log noise.
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrTaskNotFound
	}

	ctx, cancel := context.WithTimeout(context.Background(), taskQueryTimeout)
	defer cancel()

	var ormTask state_models.TaskModel
	if err := state.orm.WithContext(ctx).Take(&ormTask, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskNotFound
		}
		return nil, fmt.Errorf("error retrieving task with ID %s: %w", id, err)
	}
	return ormTask.ConvertToExternalTask(), nil
}

// SetTaskStatus errors if the id is malformed or the write outlasts taskQueryTimeout. It
// returns ErrTaskNotFound when no task exists, ErrTaskNotOwned when another instance holds
// the claim, and ErrTaskEnded when the task already reached a terminal status.
func (state *PostgresState) SetTaskStatus(id, status, reason string) error {
	uuidv4, err := uuid.Parse(id)
	if err != nil {
		return err
	}
	// gorm omits a zero primary key from the WHERE clause. That once left no
	// condition at all and was caught as a missing where; the fence below would now
	// satisfy that check and rewrite every unowned row instead.
	if uuidv4 == uuid.Nil {
		return ErrTaskNotFound
	}

	// Fenced on ownership — a task claimed elsewhere has that owner monitoring it too, while a
	// row never claimed stays writable (AddTask's claim is best-effort) and is told apart from
	// one released at shutdown by having no lease deadline. Fenced on the status too: whoever
	// ended the task first wins, the same rule supersedeInProgress applies when it cancels.
	ctx, cancel := context.WithTimeout(context.Background(), taskQueryTimeout)
	defer cancel()
	orm := state.orm.WithContext(ctx)

	var ormTask = state_models.TaskModel{Id: uuidv4}
	result := orm.Model(ormTask).
		Where("owner_id = ? OR (owner_id IS NULL AND lease_expires_at IS NULL)", state.ownerId).
		Where(whereStatusEquals, models.StatusInProgressMessage).
		Updates(state_models.TaskModel{Status: status, StatusReason: sql.NullString{String: reason, Valid: true}})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return classifyRefusedWrite(orm, uuidv4)
	}

	return nil
}

// classifyRefusedWrite tells the three reasons SetTaskStatus matched no row apart: an id
// that never existed is a caller bug, a task already in a terminal status was ended by
// something else whose outcome stands, and one held elsewhere is an ordinary handover.
func classifyRefusedWrite(orm *gorm.DB, id uuid.UUID) error {
	var stored state_models.TaskModel
	// Only the status is read: decoding the row's jsonb on an error path would add a failure
	// mode to a function whose whole job is to classify one.
	err := orm.Select("status").Where("id = ?", id).First(&stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrTaskNotFound
	}
	if err != nil {
		return err
	}
	if stored.Status != models.StatusInProgressMessage {
		return ErrTaskEnded
	}

	return ErrTaskNotOwned
}

// SupersedeAndAdd serialises submissions per app with an advisory lock, then supersedes and
// inserts in one transaction. A savepoint keeps the supersede best-effort: its failure cannot
// poison the insert. It errors once the transaction outlasts longQueryTimeout. See the
// interface for the supersede rules.
func (state *PostgresState) SupersedeAndAdd(task models.Task, reason string) (*models.Task, int64, error) {
	var (
		added     *models.Task
		cancelled int64
	)

	// Waits rather than refuses: a refused newer deployment leaves the older one in place.
	state.submissions <- struct{}{}
	defer func() { <-state.submissions }()

	ctx, cancel := context.WithTimeout(context.Background(), state.longQueryTimeout)
	defer cancel()

	err := state.orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialised per application, so a concurrent submission for the same app
		// waits rather than reading the set of in-progress tasks this one is about
		// to join. Transaction-scoped: the lock is released by the commit below.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", appLockID(task.App)).Error; err != nil {
			return err
		}

		// Best-effort, as it was before it moved in here: refusing a deployment over a
		// failed supersede is the worse outcome. The savepoint is what lets the insert
		// go ahead, since a failed statement would otherwise poison the transaction.
		// Neither savepoint call reports an error — the postgres driver discards it.
		tx.SavePoint(supersedeSavepoint)

		var supersedeErr error
		if cancelled, supersedeErr = supersedeInProgress(tx, task, reason); supersedeErr != nil {
			slog.Warn("Failed to cancel in-progress deployments for the app", "error", supersedeErr, "app", task.App)
			cancelled = 0
			tx.RollbackTo(supersedeSavepoint)
		}

		var insertErr error
		added, insertErr = insertTask(tx, task)
		return insertErr
	})
	if err != nil {
		return nil, 0, err
	}

	return added, cancelled, nil
}

// appLockID derives the advisory-lock key for an application. The prefix keeps it apart
// from the per-repository locks in the same 64-bit namespace. Replicas of every version
// must agree on the key, or an upgrade lets two submissions for one app both survive.
func appLockID(app string) int64 {
	return lock.GenerateLockID("app:" + app)
}

// supersedeInProgress cancels the in-progress tasks of the app that the new task
// supersedes and reports how many. Selecting the candidates in Go rather than SQL
// keeps the image-overlap and authority rules in one place, shared with the
// in-memory backend.
func supersedeInProgress(tx *gorm.DB, task models.Task, reason string) (int64, error) {
	var candidates []state_models.TaskModel
	if err := tx.Model(&state_models.TaskModel{}).
		Where(`"tasks"."app" = ?`, task.App).
		Where(whereStatusEquals, models.StatusInProgressMessage).
		Find(&candidates).Error; err != nil {
		return 0, err
	}

	var ids []uuid.UUID
	for _, candidate := range candidates {
		if maySupersede(task.Validated, candidate.Validated) && imageNamesOverlap(candidate.Images, task.Images) {
			ids = append(ids, candidate.Id)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}

	result := tx.Model(&state_models.TaskModel{}).
		Where("id IN ?", ids).
		Where(whereStatusEquals, models.StatusInProgressMessage).
		Updates(state_models.TaskModel{
			Status:       models.StatusCancelledMessage,
			StatusReason: sql.NullString{String: reason, Valid: true},
		})
	if result.Error != nil {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

// checkPingTimeout bounds the health probe's ping. The DSN's connect_timeout covers
// dialing only, so without it a database that accepts the connection and then answers
// nothing parks the readiness handler indefinitely. It sits under the chart's 3s
// readinessProbe timeout, so /readyz answers 503 rather than being abandoned mid-ping.
const checkPingTimeout = 2 * time.Second

// Check reports whether the database connection is alive.
func (state *PostgresState) Check() bool {
	connection, err := state.orm.DB()
	if err != nil {
		slog.Error("Failed to retrieve DB connection", "error", err)
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), checkPingTimeout)
	defer cancel()

	if err = connection.PingContext(ctx); err != nil {
		slog.Error("Failed to ping DB", "error", err)
		return false
	}

	return true
}

// SweepObsoleteTasks makes one pass: it deletes expired app-not-found tasks and aborts
// stale in-progress tasks that no replica holds a live lease on.
func (state *PostgresState) SweepObsoleteTasks() error {
	slog.Debug("Removing obsolete tasks...")

	slog.Debug("Removing expired app not found tasks from the database...")
	// The deadline is computed by the database, so a replica whose clock drifts cannot
	// widen or shorten the window the others apply.
	if err := state.orm.Where(whereStatusAppNotFound).
		Where("created < now() - make_interval(secs => ?)", AppNotFoundRetention.Seconds()).
		Delete(&state_models.TaskModel{}).Error; err != nil {
		return err
	}

	// A live lease means a replica is monitoring this rollout, and the monitor stops
	// polling as soon as it reads "aborted" (issue #562). Only tasks nobody is watching
	// are given up on, and only past their own rollout window: until then the reaper can
	// still resume them.
	slog.Debug("Marking unclaimed in progress tasks past their rollout window as aborted...")
	if err := state.orm.Where(whereStatusEquals, models.StatusInProgressMessage).
		Where("created < now() - make_interval(secs => timeout + ?)", TaskStaleThresholdSeconds).
		Where("lease_expires_at IS NULL OR lease_expires_at <= now()").
		Updates(&state_models.TaskModel{
			Status:       models.StatusAborted,
			StatusReason: sql.NullString{String: StaleTaskAbortReason, Valid: true},
		}).Error; err != nil {
		return err
	}

	// Runs last so a task this same pass aborted for staleness is already eligible,
	// which only matters for a retention window short enough to overlap it.
	if err := state.deleteExpiredTasks(); err != nil {
		return err
	}

	return nil
}

// deleteExpiredTasks removes finished tasks created longer ago than the
// retention window, and does nothing when retention is disabled.
//
// Rows are deleted in batches instead of one statement: the first sweep after
// enabling retention can face a table holding every deployment ever made, and a
// single DELETE over it would hold row locks and bloat one transaction for as
// long as it ran. SKIP LOCKED lets replicas sweeping concurrently step over each
// other's batches rather than queue behind them.
//
// Two kinds of row are spared whatever their age: in-progress tasks, which a
// replica may be monitoring and would then write a status for a row that no longer
// exists, and any task under an unexpired lease, because a rollout resumed after an
// outage is old but live. A later sweep collects the row once its lease lapses.
func (state *PostgresState) deleteExpiredTasks() error {
	if !state.retentionEnabled {
		return nil
	}

	slog.Debug("Removing tasks older than the retention window...", "retention_days", state.retentionDays)

	var deleted int64
	for {
		result := state.orm.Exec(`
			DELETE FROM tasks
			WHERE id IN (
				SELECT id FROM tasks
				WHERE created < now() - make_interval(days => ?)
					AND status <> ?
					AND (lease_expires_at IS NULL OR lease_expires_at <= now())
				ORDER BY created
				LIMIT ?
				FOR UPDATE SKIP LOCKED
			)`, state.retentionDays, models.StatusInProgressMessage, retentionDeleteBatchSize)
		if result.Error != nil {
			// Named because the sweep runs three steps and reports their failures
			// through one log line, where a bare driver error says nothing about which
			// step produced it.
			return fmt.Errorf("deleting tasks past the %d day retention window: %w", state.retentionDays, result.Error)
		}

		deleted += result.RowsAffected
		if result.RowsAffected < retentionDeleteBatchSize {
			break
		}
	}

	if deleted > 0 {
		slog.Info("Removed tasks older than the retention window", "count", deleted, "retention_days", state.retentionDays)
	}

	return nil
}

// GetDB exposes the connection pool so other components can share it.
func (state *PostgresState) GetDB() *gorm.DB {
	return state.orm
}

// nullBoolFromPointer maps an optional override onto its nullable column: an
// omitted field stays NULL, which is distinct from an explicit false.
func nullBoolFromPointer(value *bool) sql.NullBool {
	if value == nil {
		return sql.NullBool{}
	}

	return sql.NullBool{Bool: *value, Valid: true}
}
