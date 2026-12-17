package argocd

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/shini4i/argo-watcher/internal/lock"
	"github.com/shini4i/argo-watcher/internal/mocks"
	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/notifications"
	"github.com/shini4i/argo-watcher/internal/state"
)

var errDatabaseDown = errors.New("connection refused")

func TestRecordStatus(t *testing.T) {
	const status = models.StatusDeployedMessage

	tests := []struct {
		name string
		// writes are the answers to successive writes; the last one repeats.
		writes []error
		// stored is the status a later read finds.
		stored     string
		wantWrites int
		want       bool
	}{
		{"a write that lands is not repeated", []error{nil}, status, 1, true},
		{"a failed write is retried", []error{errDatabaseDown, errDatabaseDown, nil}, status, 3, true},
		{"a write that never lands decides nothing", []error{errDatabaseDown}, models.StatusInProgressMessage, -1, false},
		{"a write that landed without an answer counts", []error{errDatabaseDown, state.ErrTaskEnded}, status, 2, true},
		{"the last write landed without an answer", []error{errDatabaseDown}, status, -1, true},
		{"another outcome won during the retry", []error{errDatabaseDown, state.ErrTaskEnded}, models.StatusCancelledMessage, 2, false},
		{"the claim moved on during the retry", []error{errDatabaseDown, state.ErrTaskNotOwned}, models.StatusInProgressMessage, 2, false},
		{"an outcome already stored is not this replica's", []error{state.ErrTaskEnded}, status, 1, false},
		{"a missing task is not retried", []error{state.ErrTaskNotFound}, "", 1, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := newTaskRepositoryMock(ctrl)
			writes := 0
			repository.EXPECT().SetTaskStatus("task-id", status, "").
				DoAndReturn(func(string, string, string) error {
					writes++
					return tt.writes[min(writes, len(tt.writes))-1]
				}).AnyTimes()
			repository.EXPECT().GetTask("task-id").Return(&models.Task{Status: tt.stored}, nil).AnyTimes()

			monitor := NewDeploymentMonitor(Argo{State: repository}, "", nil, false, time.Millisecond)
			monitor.statusWriteRetryDelay = time.Millisecond
			// Scripted answers end the loop by themselves; only an endless failure needs the limit.
			monitor.statusWriteRetryWindow = time.Minute
			if tt.wantWrites < 0 {
				monitor.statusWriteRetryWindow = 50 * time.Millisecond
			}

			assert.Equal(t, tt.want, monitor.recordStatus(&models.Task{Id: "task-id"}, status, "", claimNeverLost))
			if tt.wantWrites > 0 {
				assert.Equal(t, tt.wantWrites, writes)
			} else {
				assert.Greater(t, writes, 1)
			}
		})
	}
}

// Once the claim is gone the next owner may have reached the same outcome and reported it,
// so neither another write nor an equal stored status may be credited to this replica.
func TestRecordStatusStopsOnceTheClaimIsLost(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := newTaskRepositoryMock(ctrl)
	repository.EXPECT().SetTaskStatus("task-id", models.StatusDeployedMessage, "").Return(errDatabaseDown).Times(2)
	repository.EXPECT().GetTask("task-id").Return(&models.Task{Status: models.StatusDeployedMessage}, nil).AnyTimes()

	monitor := NewDeploymentMonitor(Argo{State: repository}, "", nil, false, time.Millisecond)
	monitor.statusWriteRetryDelay = time.Millisecond
	checks := 0
	claimLost := func() bool { checks++; return checks > 1 }

	assert.False(t, monitor.recordStatus(&models.Task{Id: "task-id"}, models.StatusDeployedMessage, "", claimLost))
}

func TestNewDeploymentMonitorRetriesStatusWritesWithinTheLease(t *testing.T) {
	monitor := NewDeploymentMonitor(Argo{}, "", nil, false, time.Millisecond)

	assert.Positive(t, monitor.statusWriteRetryDelay)
	assert.Positive(t, monitor.statusWriteRetryWindow)
	assert.Less(t, monitor.statusWriteRetryWindow, state.TaskLeaseTTL)
}

// An abort by a replica that resumed the task was announced there; one by the hourly sweep
// was announced by nobody.
func TestWaitForRolloutReportsOnlyAnUnannouncedAbort(t *testing.T) {
	for _, tt := range []struct {
		name, reason  string
		wantAnnounced int
	}{
		{"aborted by the replica that resumed it", StaleResumedTaskReason, 1},
		{"aborted elsewhere over an unreachable ArgoCD", "ArgoCD API Error: connection refused", 1},
		{"aborted by the hourly sweep", state.StaleTaskAbortReason, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			apiMock := newArgoApiMock(ctrl)
			metricsMock := mocks.NewMockMetricsInterface(ctrl)
			stateMock := newTaskRepositoryMock(ctrl)
			stored := &models.Task{Status: models.StatusInProgressMessage}
			stateMock.EXPECT().GetTask("test-id").DoAndReturn(func(string) (*models.Task, error) { return stored, nil }).AnyTimes()
			stateMock.EXPECT().SetTaskStatus("test-id", gomock.Any(), gomock.Any()).
				DoAndReturn(func(string, string, string) error {
					stored = &models.Task{Status: models.StatusAborted, StatusReason: tt.reason}
					return state.ErrTaskEnded
				})

			argo := &Argo{}
			argo.Init(stateMock, apiMock, metricsMock)
			updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)
			capture := &capturingStrategy{}
			updater.notifier = notifications.NewNotifier(capture)

			apiMock.EXPECT().GetApplication(gomock.Any(), "test-app", gomock.Any()).Return(healthyApp(), nil).AnyTimes()
			expectRolloutTracking(metricsMock, "test-app")
			if tt.wantAnnounced == 2 {
				metricsMock.EXPECT().AddDeploymentOutcome("test-app", models.StatusAborted)
			}

			updater.WaitForRollout(inProgressTask(), false, neverDraining)

			assert.Len(t, capture.sent, tt.wantAnnounced)
		})
	}
}

func inProgressTask() models.Task {
	return models.Task{Id: "test-id", App: "test-app", Status: models.StatusInProgressMessage,
		Images: []models.Image{{Image: "app", Tag: "v1"}}}
}

// healthyApp already runs the image inProgressTask deploys.
func healthyApp() *models.Application {
	app := &models.Application{}
	app.Status.Summary.Images = []string{"app:v1"}
	app.Status.Sync.Status = "Synced"
	app.Status.Health.Status = "Healthy"
	return app
}

// expectRolloutTracking declares the metrics every confirmed rollout touches. Outcomes,
// durations and gauges are left out, so gomock fails the test when one is recorded.
func expectRolloutTracking(metricsMock *mocks.MockMetricsInterface, app string) {
	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(app)
	metricsMock.EXPECT().BeginAppRollout(app)
	metricsMock.EXPECT().EndAppRollout(app)
	metricsMock.EXPECT().RemoveInProgressTask()
}

// The task is still in progress, so a sweep resumes it and reports its outcome. Reporting it
// here as well would announce and count one deployment twice.
func TestWaitForRolloutReportsNothingWhenTheOutcomeCannotBeStored(t *testing.T) {
	ctrl := gomock.NewController(t)
	apiMock := newArgoApiMock(ctrl)
	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := notSupersededState(ctrl)
	stateMock.EXPECT().SetTaskStatus(gomock.Any(), gomock.Any(), gomock.Any()).Return(errDatabaseDown).MinTimes(2)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)
	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)
	updater.monitor.statusWriteRetryDelay = time.Millisecond
	updater.monitor.statusWriteRetryWindow = 20 * time.Millisecond
	capture := &capturingStrategy{}
	updater.notifier = notifications.NewNotifier(capture)

	apiMock.EXPECT().GetApplication(gomock.Any(), "test-app", gomock.Any()).Return(healthyApp(), nil).AnyTimes()
	expectRolloutTracking(metricsMock, "test-app")

	updater.WaitForRollout(inProgressTask(), false, neverDraining)

	require.Len(t, capture.sent, 1, "only the start is announced")
	assert.Equal(t, models.StatusInProgressMessage, capture.sent[0].Status)
}
