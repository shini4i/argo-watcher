package replica

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/shini4i/argo-watcher/internal/models"
)

// queryTimeout bounds each statement: the DSN sets only connect_timeout, so a stalled
// connection would otherwise block the heartbeat for good.
const queryTimeout = 5 * time.Second

// PostgresStore shares the registry between replicas. Every age is computed by Postgres,
// so clock skew between replicas cannot hide a running one.
type PostgresStore struct {
	db   *gorm.DB
	name string
}

// NewPostgresStore returns a Store for the instance called name. Names must be unique among
// replicas and stable across restarts of one that keeps its cache volume.
func NewPostgresStore(db *gorm.DB, name string) *PostgresStore {
	return &PostgresStore{db: db, name: name}
}

// Heartbeat upserts this instance's row and deletes those of replicas gone for forgetAfter.
func (s *PostgresStore) Heartbeat(usage *models.RepoCacheUsage) error {
	var total, used, available, repos any
	if usage != nil {
		total, used, available, repos = usage.TotalBytes, usage.UsedBytes, usage.AvailableBytes, usage.Repos
	}

	if _, err := s.exec(`
		INSERT INTO replicas (name, last_seen_at, total_bytes, used_bytes, available_bytes, repos)
		VALUES (?, now(), ?, ?, ?, ?)
		ON CONFLICT (name) DO UPDATE
		SET last_seen_at = EXCLUDED.last_seen_at,
		    total_bytes = EXCLUDED.total_bytes,
		    used_bytes = EXCLUDED.used_bytes,
		    available_bytes = EXCLUDED.available_bytes,
		    repos = EXCLUDED.repos`,
		s.name, total, used, available, repos); err != nil {
		return err
	}

	_, err := s.exec("DELETE FROM replicas WHERE last_seen_at < now() - make_interval(secs => ?)", forgetAfter.Seconds())
	return err
}

// Leave ages this instance's row out of the live window instead of deleting it, so a purge
// requested just before a restart is still found afterwards.
func (s *PostgresStore) Leave() error {
	_, err := s.exec("UPDATE replicas SET last_seen_at = now() - make_interval(secs => ?) WHERE name = ?",
		liveWindow.Seconds(), s.name)
	return err
}

// List returns the replicas seen within liveWindow, ordered by name.
func (s *PostgresStore) List() ([]Replica, error) {
	var rows []struct {
		Name             string
		TotalBytes       *uint64
		UsedBytes        *uint64
		AvailableBytes   *uint64
		Repos            *int
		PurgeRequestedAt *time.Time
		PurgeFinishedAt  *time.Time
		PurgeRemoved     int
		PurgeFailed      bool
	}

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	err := s.db.WithContext(ctx).Raw(`
		SELECT name, total_bytes, used_bytes, available_bytes, repos,
		       purge_requested_at, purge_finished_at, purge_removed, purge_failed
		FROM replicas
		WHERE last_seen_at > now() - make_interval(secs => ?)
		ORDER BY name`, liveWindow.Seconds()).Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	replicas := make([]Replica, len(rows))
	for i, row := range rows {
		replicas[i] = Replica{Name: row.Name, PurgePending: row.PurgeRequestedAt != nil}
		if row.TotalBytes != nil && row.UsedBytes != nil && row.AvailableBytes != nil && row.Repos != nil {
			replicas[i].Usage = &models.RepoCacheUsage{
				TotalBytes:     *row.TotalBytes,
				UsedBytes:      *row.UsedBytes,
				AvailableBytes: *row.AvailableBytes,
				Repos:          *row.Repos,
			}
		}
		if row.PurgeFinishedAt != nil {
			replicas[i].LastPurge = &PurgeResult{
				FinishedAt: *row.PurgeFinishedAt,
				Removed:    row.PurgeRemoved,
				Failed:     row.PurgeFailed,
			}
		}
	}
	return replicas, nil
}

// RequestPurge marks the matching running replicas; each finds the mark on its next poll.
func (s *PostgresStore) RequestPurge(name string) (int, error) {
	asked, err := s.exec(`
		UPDATE replicas
		SET purge_requested_at = COALESCE(purge_requested_at, now())
		WHERE last_seen_at > now() - make_interval(secs => ?) AND (? = '' OR name = ?)`,
		liveWindow.Seconds(), name, name)
	return int(asked), err
}

// PurgeRequested reports whether this instance's row carries a purge request.
func (s *PostgresStore) PurgeRequested() (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var requested bool
	err := s.db.WithContext(ctx).Raw(
		"SELECT EXISTS (SELECT 1 FROM replicas WHERE name = ? AND purge_requested_at IS NOT NULL)", s.name).
		Scan(&requested).Error
	return requested, err
}

// FinishPurge clears this instance's request and stores the outcome.
func (s *PostgresStore) FinishPurge(removed int, failed bool) error {
	_, err := s.exec(`
		UPDATE replicas
		SET purge_requested_at = NULL, purge_finished_at = now(), purge_removed = ?, purge_failed = ?
		WHERE name = ?`, removed, failed, s.name)
	return err
}

// exec runs one bounded statement and returns the number of rows it changed.
func (s *PostgresStore) exec(query string, args ...any) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	result := s.db.WithContext(ctx).Exec(query, args...)
	return result.RowsAffected, result.Error
}
