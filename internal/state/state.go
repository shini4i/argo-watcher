package state

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/models"
)

// ErrTaskNotFound is returned by TaskRepository.GetTask and SetTaskStatus when no
// task exists for the requested id. Callers use errors.Is to distinguish a genuine "not found"
// (HTTP 404) from a backend failure (HTTP 500), so a database outage is not
// silently reported as a missing task.
var ErrTaskNotFound = errors.New("task not found")

// ErrTaskNotOwned is returned by SetTaskStatus when the claim has moved on since
// the caller checked it — taken by another instance, or released by this one at
// shutdown. Either way the task is somebody else's to finish, and writing here
// would land on the outcome they reach. Only the shared backend reports it.
var ErrTaskNotOwned = errors.New("task is not this instance's to finish")

// ErrTaskEnded is returned by SetTaskStatus when the task already holds a terminal
// status — cancelled by a newer deployment, or given up by the staleness sweep — while
// this caller was still deciding. Whatever wrote it got there first and its outcome is
// the one that stands, so the caller must report that rather than its own.
var ErrTaskEnded = errors.New("task already reached a terminal status")

// maySupersede reports whether a deployment may cancel an in-flight task, by
// comparing the credential each one presented. Only the uncredentialed-cancels-
// credentialed direction is refused.
func maySupersede(newTaskValidated, inFlightValidated bool) bool {
	return newTaskValidated || !inFlightValidated
}

// imageNamesOverlap reports whether the two image slices share at least one
// image name (the repository, ignoring the tag). It is used to decide whether a
// new deployment supersedes an in-progress one for the same app.
func imageNamesOverlap(a, b []models.Image) bool {
	names := make(map[string]struct{}, len(a))
	for _, img := range a {
		names[img.Image] = struct{}{}
	}
	for _, img := range b {
		if _, ok := names[img.Image]; ok {
			return true
		}
	}
	return false
}

// TaskRepository defines the contract for task persistence.
type TaskRepository interface {
	Connect(serverConfig *config.ServerConfig) error
	// AddTask stores the task and returns it with the server-owned fields filled
	// in: id, in-progress status, and Created/Updated as Unix seconds.
	AddTask(task models.Task) (*models.Task, error)
	// GetTasks returns the page the filter selects and the total matching it,
	// newest first. A backend failure is returned rather than rendered as an empty
	// page: a caller cannot otherwise tell "no deployments" from "cannot read".
	GetTasks(filter models.TaskFilter) ([]models.Task, int64, error)
	// GetAppSummaries aggregates the filter's time window per application. Only
	// StartTime and EndTime are honoured — the summary is a census of the
	// window, so narrowing it by app or status would defeat its purpose.
	GetAppSummaries(filter models.TaskFilter) ([]models.AppSummary, error)
	// GetTask and SetTaskStatus return ErrTaskNotFound when no task matches id, and
	// SetTaskStatus returns ErrTaskEnded — from either backend — when the task already
	// reached a terminal status.
	GetTask(id string) (*models.Task, error)
	SetTaskStatus(id, status, reason string) error
	// SupersedeAndAdd cancels the in-progress tasks the new one supersedes and stores
	// it atomically, returning it with the number cancelled. It supersedes a task of
	// the same app sharing an image name (tags ignored) that is no more credentialed
	// than itself (issue #353); the atomicity stops racing submissions both surviving.
	SupersedeAndAdd(task models.Task, reason string) (*models.Task, int64, error)
	Check() bool
	// SweepObsoleteTasks makes one pass over the stored tasks: it drops expired
	// app-not-found tasks and aborts in-progress tasks nobody is monitoring any more.
	SweepObsoleteTasks() error

	// ClaimTask records this instance as the one monitoring the task, for as long
	// as it keeps renewing the claim.
	ClaimTask(id string) error
	// RenewLease extends this instance's claim and reports whether it still holds
	// it. A false return means another replica took the task over, and the caller
	// must stop without writing a status.
	RenewLease(id string) (bool, error)
	// ReleaseOwnedLeases expires every claim this instance holds, so the tasks it
	// was monitoring are taken over immediately instead of after the lease lapses,
	// and reports how many were given up.
	ReleaseOwnedLeases() (int64, error)
	// ClaimExpiredTasks takes over up to limit in-progress tasks whose lease has
	// lapsed, and returns them ready to be monitored again. The returned tasks
	// carry the authority and overrides the rollout acts on, which the API-facing
	// tasks deliberately do not.
	ClaimExpiredTasks(limit int) ([]models.Task, error)
	// RecordConfirmedApp marks that ArgoCD answered for the task's app, which lets the task
	// lookup use the name as a metric label, and records the application's images hash from
	// before this deployment so a resumed task can still judge Degraded. The first hash wins.
	RecordConfirmedApp(id string, hash []byte) error
}

// NewState returns a task repository for the configured StateType, already connected.
func NewState(serverConfig *config.ServerConfig) (TaskRepository, error) {
	slog.Debug("Initializing argo-watcher state...")
	var state TaskRepository
	switch name := serverConfig.StateType; name {
	case "postgres":
		slog.Debug("Created postgres state..")
		state = &PostgresState{}
	case "in-memory":
		slog.Debug("Created in-memory state..")
		state = &InMemoryState{}
	default:
		return nil, fmt.Errorf("unexpected state type received: %s", name)
	}

	err := state.Connect(serverConfig)
	if err != nil {
		return nil, err
	}

	return state, nil
}

// RunObsoleteTaskSweep sweeps the repository's obsolete tasks now and then every interval
// (ObsoleteTaskCheckInterval in production), for as long as the process lives. A failed
// pass is logged and retried at the next interval. Run it in its own goroutine.
func RunObsoleteTaskSweep(repo TaskRepository, interval time.Duration) {
	slog.Debug("Starting watching for obsolete tasks...")
	for {
		if err := repo.SweepObsoleteTasks(); err != nil {
			slog.Error("Couldn't process obsolete tasks", "error", err)
		}
		time.Sleep(interval)
	}
}
