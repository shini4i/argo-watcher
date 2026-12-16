package state

import (
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/avast/retry-go/v5"
	"github.com/google/uuid"

	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/models"
)

const (
	TaskStaleThresholdSeconds = 3600
	ObsoleteTaskCheckInterval = 60 * time.Minute
	// StaleTaskAbortReason is the status reason set when an in-progress task is
	// aborted for exceeding the staleness window (distinct from an ArgoCD outage).
	StaleTaskAbortReason = "Deployment did not complete within the staleness window; marked aborted by argo-watcher."
	// AppNotFoundRetention is how long a task rejected for naming an unknown application
	// is spared by the sweep; it is removed on the first pass after that, so the window
	// a client actually sees runs to one ObsoleteTaskCheckInterval beyond it. Both
	// backends use it.
	AppNotFoundRetention = time.Hour
)

// InMemoryState is a thread-safe in-memory implementation of task storage.
type InMemoryState struct {
	mu    sync.RWMutex
	tasks []models.Task
}

var _ TaskRepository = (*InMemoryState)(nil)

// Connect is a no-op that exists only to satisfy the TaskRepository interface.
func (state *InMemoryState) Connect(serverConfig *config.ServerConfig) error {
	slog.Debug("InMemoryState does not connect to anything. Skipping.")
	return nil
}

// AddTask assigns an id, timestamps, and in-progress status, then appends the
// task. The error is always nil; in-memory storage has no persistence failure.
func (state *InMemoryState) AddTask(task models.Task) (*models.Task, error) {
	state.mu.Lock()
	defer state.mu.Unlock()

	return state.appendTask(task, float64(time.Now().Unix())), nil
}

// appendTask stamps the server-owned fields and stores the task. The caller must
// hold the write lock, which is what lets SupersedeAndAdd do both under one.
func (state *InMemoryState) appendTask(task models.Task, now float64) *models.Task {
	task.Id = uuid.New().String()
	task.Created = now
	task.Updated = now
	task.Status = models.StatusInProgressMessage
	state.tasks = append(state.tasks, task)
	return &task
}

// taskMatchesFilters reports whether a task falls within the filter's time
// window and satisfies its optional constraints (empty values are wildcards).
// The lower bound is exclusive and the upper bound is inclusive, to match the Postgres
// query (`created > startTime AND created <= endTime`).
func taskMatchesFilters(task models.Task, filter models.TaskFilter) bool {
	if task.Created <= filter.StartTime || task.Created > filter.EndTime {
		return false
	}
	if filter.App != "" && filter.App != task.App {
		return false
	}
	if filter.Status != "" && filter.Status != task.Status {
		return false
	}
	if filter.ValidatedOnly && !task.Validated {
		return false
	}
	if filter.Author != "" && !strings.EqualFold(filter.Author, task.Author) {
		return false
	}
	return task.MatchesSearch(filter.Search)
}

// sortByRecency orders tasks newest first. The slice must arrive in insertion order:
// Created holds whole seconds here, so ties are ordinary, and reversing before a
// stable sort puts the task stored last within a second first. Ids are random uuids
// and carry no order of their own.
func sortByRecency(tasks []models.Task) {
	slices.Reverse(tasks)
	sort.SliceStable(tasks, func(i, j int) bool {
		return tasks[i].Created > tasks[j].Created
	})
}

// paginate returns the [offset:offset+limit] slice of tasks, clamping to bounds.
// A non-positive limit means "no upper bound" — return everything from offset onward.
func paginate(tasks []models.Task, limit, offset int) []models.Task {
	if offset >= len(tasks) {
		return []models.Task{}
	}
	end := len(tasks)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return tasks[offset:end]
}

func (state *InMemoryState) GetTasks(filter models.TaskFilter) ([]models.Task, int64, error) {
	state.mu.RLock()
	defer state.mu.RUnlock()

	if state.tasks == nil {
		return []models.Task{}, 0, nil
	}

	limit := filter.Limit
	if limit < 0 {
		limit = 0
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	var tasks []models.Task
	for _, task := range state.tasks {
		if taskMatchesFilters(task, filter) {
			tasks = append(tasks, task)
		}
	}

	if len(tasks) == 0 {
		return []models.Task{}, 0, nil
	}

	sortByRecency(tasks)

	return paginate(tasks, limit, offset), int64(len(tasks)), nil
}

// GetTask returns ErrTaskNotFound when no task matches.
func (state *InMemoryState) GetTask(id string) (*models.Task, error) {
	state.mu.RLock()
	defer state.mu.RUnlock()

	for _, task := range state.tasks {
		if task.Id == id {
			return &task, nil
		}
	}
	return nil, ErrTaskNotFound
}

// SetTaskStatus returns ErrTaskNotFound when no task matches, and ErrTaskEnded when the task
// already reached a terminal status.
func (state *InMemoryState) SetTaskStatus(id, status, reason string) error {
	state.mu.Lock()
	defer state.mu.Unlock()

	for idx, task := range state.tasks {
		if task.Id == id {
			// Only a task still running may be given an outcome: a newer deployment may
			// have cancelled it, or the sweep given up on it, while this caller decided.
			if task.Status != models.StatusInProgressMessage {
				return ErrTaskEnded
			}

			state.tasks[idx].Status = status
			state.tasks[idx].StatusReason = reason
			state.tasks[idx].Updated = float64(time.Now().Unix())
			return nil
		}
	}
	return ErrTaskNotFound
}

// SupersedeAndAdd cancels the in-progress tasks the new one supersedes and stores
// it, holding the store's lock across both so a concurrent submission cannot read
// the in-progress set this one is about to join. See the interface for the rules.
func (state *InMemoryState) SupersedeAndAdd(task models.Task, reason string) (*models.Task, int64, error) {
	state.mu.Lock()
	defer state.mu.Unlock()

	var count int64
	now := float64(time.Now().Unix())
	for idx := range state.tasks {
		if state.tasks[idx].App == task.App &&
			state.tasks[idx].Status == models.StatusInProgressMessage &&
			maySupersede(task.Validated, state.tasks[idx].Validated) &&
			imageNamesOverlap(state.tasks[idx].Images, task.Images) {
			state.tasks[idx].Status = models.StatusCancelledMessage
			state.tasks[idx].StatusReason = reason
			state.tasks[idx].Updated = now
			count++
		}
	}

	return state.appendTask(task, now), count, nil
}

// Check always returns true; in-memory storage is always available.
func (state *InMemoryState) Check() bool {
	return true
}

// ProcessObsoleteTasks runs processInMemoryObsoleteTasks every
// ObsoleteTaskCheckInterval. retryTimes bounds the number of runs; 0 means run
// forever (the production case). It is meant to run in its own goroutine.
func (state *InMemoryState) ProcessObsoleteTasks(retryTimes uint) {
	slog.Debug("Starting watching for obsolete tasks...")
	err := retry.New(
		retry.DelayType(retry.FixedDelay),
		retry.Delay(ObsoleteTaskCheckInterval),
		retry.Attempts(retryTimes),
	).Do(
		func() error {
			state.mu.Lock()
			defer state.mu.Unlock()
			state.tasks = processInMemoryObsoleteTasks(state.tasks)
			return errDesiredRetry
		},
	)
	if err != nil {
		slog.Error("Couldn't process obsolete tasks", "error", err)
	}
}

// staleAfterSeconds returns how long an in-progress task may go without an update
// before the sweep gives up on it. The threshold clears the task's own rollout
// window, because a monitor still inside it would be stopped by the abort it reads
// (issue #562); the fetch and git write-back that precede polling are the headroom.
func staleAfterSeconds(task models.Task) float64 {
	if task.Timeout > 0 {
		return float64(task.Timeout) + TaskStaleThresholdSeconds
	}

	return TaskStaleThresholdSeconds
}

func processInMemoryObsoleteTasks(tasks []models.Task) []models.Task {
	var updatedTasks []models.Task
	for _, task := range tasks {
		// Kept for the grace period so the client that submitted it can still read why
		// it failed; both backends use the same window.
		if task.Status == models.StatusAppNotFoundMessage &&
			task.Created+AppNotFoundRetention.Seconds() < float64(time.Now().Unix()) {
			continue
		}
		if task.Status == models.StatusInProgressMessage && task.Updated+staleAfterSeconds(task) < float64(time.Now().Unix()) {
			task.Status = models.StatusAborted
			task.StatusReason = StaleTaskAbortReason
		}
		updatedTasks = append(updatedTasks, task)
	}
	return updatedTasks
}

// median returns the middle value of an already-sorted slice, averaging the two
// middle values for an even count. An empty slice yields 0.
func median(sorted []float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

// GetAppSummaries groups the window per application. The error is always nil;
// in-memory storage has no query failure.
func (state *InMemoryState) GetAppSummaries(filter models.TaskFilter) ([]models.AppSummary, error) {
	state.mu.RLock()
	defer state.mu.RUnlock()

	// Only the window applies, so an app/status/search value is ignored here.
	window := models.TaskFilter{StartTime: filter.StartTime, EndTime: filter.EndTime}

	grouped := make(map[string][]models.Task)
	for _, task := range state.tasks {
		if taskMatchesFilters(task, window) {
			grouped[task.App] = append(grouped[task.App], task)
		}
	}

	apps := make([]string, 0, len(grouped))
	for app := range grouped {
		apps = append(apps, app)
	}
	sort.Strings(apps)

	summaries := make([]models.AppSummary, 0, len(apps))
	for _, app := range apps {
		summaries = append(summaries, summariseApp(app, grouped[app]))
	}

	return summaries, nil
}

// summariseApp reduces one application's in-window tasks to its overview row:
// the status counters, the median settled duration, the newest outcomes, and the
// newest task's own details. It requires at least one task.
func summariseApp(app string, tasks []models.Task) models.AppSummary {
	sortByRecency(tasks)

	summary := models.AppSummary{
		App:            app,
		Total:          int64(len(tasks)),
		RecentStatuses: []string{},
	}

	durations := make([]float64, 0, len(tasks))
	for _, task := range tasks {
		countTaskStatus(&summary, task.Status)
		if task.Status != models.StatusInProgressMessage && task.Updated >= task.Created {
			durations = append(durations, task.Updated-task.Created)
		}
		if len(summary.RecentStatuses) < models.RecentOutcomeLimit {
			summary.RecentStatuses = append(summary.RecentStatuses, task.Status)
		}
	}

	sort.Float64s(durations)
	summary.MedianDurationSeconds = median(durations)

	newest := tasks[0]
	summary.Project = newest.Project
	summary.LastStatus = newest.Status
	summary.LastStatusReason = newest.StatusReason
	summary.LastCreated = newest.Created

	return summary
}

// countTaskStatus advances the counter the status belongs to. A status in none
// of the three buckets (accepted, say) counts only towards Total.
func countTaskStatus(summary *models.AppSummary, status string) {
	switch {
	case models.IsFailedTaskStatus(status):
		summary.Failed++
	case status == models.StatusInProgressMessage:
		summary.Running++
	case status == models.StatusDeployedMessage:
		summary.Deployed++
	}
}
