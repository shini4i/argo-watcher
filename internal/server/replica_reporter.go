package server

import (
	"errors"
	"log/slog"
	"time"

	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/replica"
	"github.com/shini4i/argo-watcher/internal/updater"
)

// StartReplicaReporter launches one loop that lists this instance with its cache usage and
// another that purges its cache on request, as a purge may wait minutes for write-backs.
// Only the first is tracked by connWg: a waiting purge must not hold up the shutdown phase
// that drains write-backs, and one cut off by the exit stays requested.
func (env *Env) StartReplicaReporter() {
	env.connWg.Add(1)
	go func() {
		defer env.connWg.Done()
		env.reportReplica(replica.HeartbeatInterval)
	}()
	go env.servePurgeRequests(replica.PurgePollInterval)
}

// reportReplica sends a heartbeat at once and then on every interval. When the shutdown
// channel closes it takes this instance off the list and returns.
func (env *Env) reportReplica(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		env.sendHeartbeat()
		select {
		case <-env.shutdownCh:
			if err := env.replicas.Leave(); err != nil {
				slog.Warn("failed to take this replica off the list; it drops off by itself", "error", err)
			}
			return
		case <-ticker.C:
		}
	}
}

// sendHeartbeat reports this instance as running. An unreadable cache volume is reported
// as unknown usage: the instance still runs and can still be asked to purge.
func (env *Env) sendHeartbeat() {
	var reported *models.RepoCacheUsage
	usage, err := env.repoCache.Usage()
	if err != nil {
		slog.Error("failed to read the repository cache usage", "error", err)
	} else {
		reported = &usage
	}

	if err := env.replicas.Heartbeat(reported); err != nil {
		slog.Error("failed to report this replica as running", "error", err)
	}
}

// servePurgeRequests looks for a purge requested of this instance at once and then on
// every interval, until the instance starts shutting down.
func (env *Env) servePurgeRequests(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for !env.isDraining() {
		env.purgeIfRequested()
		select {
		case <-env.shutdownCh:
			return
		case <-ticker.C:
		}
	}
}

// purgeIfRequested carries out a pending purge and records its outcome. The heartbeat in
// between makes the usage already current when the purge shows as finished.
func (env *Env) purgeIfRequested() {
	requested, err := env.replicas.PurgeRequested()
	if err != nil {
		slog.Error("failed to look for a requested repository cache purge", "error", err)
		return
	}
	if !requested {
		return
	}

	removed, purgeErr := env.repoCache.Purge(env.isDraining)
	if errors.Is(purgeErr, updater.ErrPurgeCancelled) {
		slog.Info("repository cache purge left for the next start: this replica is shutting down")
		return
	}
	if purgeErr != nil {
		slog.Error("failed to purge the repository cache", "removed", removed, "error", purgeErr)
	} else {
		slog.Info("repository cache purged", "removed", removed)
	}

	// Once the shutdown took this replica off the list, a heartbeat would list it again.
	if !env.isDraining() {
		env.sendHeartbeat()
	}
	if err := env.replicas.FinishPurge(removed, purgeErr != nil); err != nil {
		slog.Error("failed to record the repository cache purge; it will run again", "error", err)
	}
}
