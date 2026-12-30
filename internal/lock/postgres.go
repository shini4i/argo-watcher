package lock

import (
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/shini4i/argo-watcher/internal/helpers"
)

// PostgresLocker is a Locker backed by PostgreSQL advisory locks.
type PostgresLocker struct {
	db *gorm.DB
	// outageWindow is how long probes may keep failing before WithLock gives up.
	outageWindow time.Duration
	// slots holds one entry per probe or holder, so that queueing for a pooled connection
	// does not count against the probe's time limit.
	slots chan struct{}
	// local keeps this process to one holder per key even when a lost connection frees the
	// advisory lock under a running callback.
	local Locker
}

// NewPostgresLocker creates a new instance of PostgresLocker.
func NewPostgresLocker(db *gorm.DB) Locker {
	return &PostgresLocker{
		db:           db,
		outageWindow: lockOutageWindow,
		slots:        make(chan struct{}, lockMaxOpenConns),
		local:        NewInMemoryLocker(),
	}
}

// Poll bounds for a held lock. Capped exponential with full jitter: a short holder
// is picked up almost at once, while many waiters on one key do not re-probe in
// lockstep.
const (
	lockBasePollInterval = 50 * time.Millisecond
	lockMaxPollInterval  = 2 * time.Second
)

const (
	// lockQueryTimeout bounds each statement of this package. The DSN's connect_timeout does
	// not cover an open connection, so one left silent by a failover would block for minutes.
	lockQueryTimeout = 5 * time.Second

	// lockOutageWindow matches the task lease (state.TaskLeaseTTL): once the database has
	// been away that long, another replica may resume the task and take the lock itself.
	lockOutageWindow = 30 * time.Second
)

// WithLock runs f under a transaction-level advisory lock. A held lock is re-probed, as waiting
// inside Postgres would pin a pooled connection; the wait is unordered and unbounded, so callers
// bound their own work. A failing probe is retried, so a database restart does not cost the
// caller its work; its error is returned once probes have failed for the whole outage window.
func (p *PostgresLocker) WithLock(key string, f func() error) error {
	return p.local.WithLock(key, func() error { return p.withDatabaseLock(key, f) })
}

// withDatabaseLock probes the advisory lock until it runs f or the outage window is over.
func (p *PostgresLocker) withDatabaseLock(key string, f func() error) error {
	lockID := GenerateLockID(key)

	var failingSince time.Time
	for attempt := uint(0); ; attempt++ {
		ran, err := p.tryWithLock(lockID, key, f)
		if ran {
			return err
		}

		switch {
		case err == nil:
			failingSince = time.Time{}
		case failingSince.IsZero():
			failingSince = time.Now()
			slog.Warn("Could not probe the advisory lock; retrying", "key", key, "error", err)
		}
		if err != nil && time.Since(failingSince) >= p.outageWindow {
			return fmt.Errorf("the database kept failing for %s while taking the lock: %w", p.outageWindow, err)
		}
		time.Sleep(lockPollDelay(attempt))
	}
}

// tryWithLock probes the lock once and, when it gets it, runs f in the holding transaction. It
// reports whether f ran; if so, the error is f's own, never the COMMIT's, which would tell a
// caller its work never ran. lockQueryTimeout bounds the probe and the COMMIT, but not f.
func (p *PostgresLocker) tryWithLock(lockID int64, key string, f func() error) (bool, error) {
	var (
		acquired bool
		fnErr    error
	)

	p.slots <- struct{}{}
	defer func() { <-p.slots }()

	// A context deadline would also cover f, so a timer that f pauses stands in for one.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	limit := time.AfterFunc(lockQueryTimeout, cancel)
	defer limit.Stop()

	txErr := p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock(?)", lockID).Scan(&locked).Error; err != nil {
			return err
		}
		if !limit.Stop() {
			// The transaction, and the lock with it, is already being rolled back.
			return context.DeadlineExceeded
		}
		defer limit.Reset(lockQueryTimeout)
		if !locked {
			return nil
		}

		acquired = true
		fnErr = f()

		// Reported outside, so f's error is never mistaken for the lock's. There
		// is nothing here a rollback would undo.
		return nil
	})

	if !acquired {
		return false, txErr
	}

	// The transaction holds nothing but the lock, which ending it releases either way.
	if txErr != nil {
		slog.Warn("the advisory-lock transaction did not end cleanly; the lock is released regardless",
			"key", key, "error", txErr)
	}

	return true, fnErr
}

// lockPollDelay returns how long to wait before re-probing a held lock, given the
// 0-based number of probes already refused.
func lockPollDelay(attempt uint) time.Duration {
	return helpers.JitteredBackoff(attempt, lockBasePollInterval, lockMaxPollInterval)
}

// GenerateLockID creates a deterministic 64-bit integer from a string key, using
// FNV-1a. Every caller must derive its key through this: advisory locks share one
// flat namespace, so two hashings of the same resource would not exclude each other.
func GenerateLockID(key string) int64 {
	hasher := fnv.New64a()
	// The Write method on hash.Hash never returns an error.
	_, _ = io.WriteString(hasher, key)
	// gosec flags this as a potential overflow, but PostgreSQL's advisory lock
	// function accepts a signed 64-bit integer (bigint), so negative lock IDs
	// are perfectly valid. The conversion is deterministic and safe in this context.
	return int64(hasher.Sum64()) // #nosec G115
}

// Connection bounds for the dedicated advisory-lock pool. Small, because a holder
// needs one connection for the whole critical section and the number of gitops
// repositories written back at once is what sizes this.
const (
	lockMaxOpenConns    = 10
	lockConnMaxLifetime = 30 * time.Minute
)

// NewPostgresLockerPool opens a pool used only for advisory locks and returns the
// locker over it plus a function that closes it. The pool must be its own: a holder
// keeps its connection for the whole callback, and that callback queries the main
// pool, so one shared bounded pool would let holders starve their own queries.
func NewPostgresLockerPool(dsn string) (Locker, func() error, error) {
	db, err := gorm.Open(postgres.Open(dsn))
	if err != nil {
		return nil, nil, fmt.Errorf("could not open the advisory-lock connection pool: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, fmt.Errorf("could not reach the advisory-lock connection pool: %w", err)
	}
	sqlDB.SetMaxOpenConns(lockMaxOpenConns)
	sqlDB.SetMaxIdleConns(lockMaxOpenConns)
	sqlDB.SetConnMaxLifetime(lockConnMaxLifetime)
	// Otherwise a waiter could spend the whole outage window probing one dead idle
	// connection after another.
	sqlDB.SetConnMaxIdleTime(lockQueryTimeout)

	return NewPostgresLocker(db), sqlDB.Close, nil
}
