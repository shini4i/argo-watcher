package argocd

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/shini4i/argo-watcher/internal/helpers"
	"github.com/shini4i/argo-watcher/internal/lock"
	"github.com/shini4i/argo-watcher/internal/mocks"
	"github.com/shini4i/argo-watcher/internal/models"
)

var errArgoRestarting = &ArgoAPIError{StatusCode: http.StatusServiceUnavailable, Message: "upstream unavailable"}

func outageTask() models.Task {
	return models.Task{Id: "test-id", App: "demo", Images: []models.Image{{Image: "app", Tag: "v1"}}}
}

// newOutageUpdater builds an updater that polls up to three times without waiting.
func newOutageUpdater(t *testing.T, api *mocks.MockArgoApiInterface, metrics *mocks.MockMetricsInterface, repository *mocks.MockTaskRepository) *ArgoStatusUpdater {
	t.Helper()
	argo := &Argo{}
	argo.Init(repository, api, metrics)
	cfg := newUpdaterTestConfig(lock.NewInMemoryLocker())
	cfg.RetryAttempts = 3
	return initTestUpdater(t, cfg, argo)
}

// A deployment accepted just as ArgoCD restarts must survive the outage the way one
// already being polled does.
func TestWaitForRollout_FirstFetchRidesOutAnOutage(t *testing.T) {
	outages := map[string]error{
		"server error":       errArgoRestarting,
		"connection refused": &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")},
		"truncated response": io.ErrUnexpectedEOF,
	}

	for name, outage := range outages {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			api, metrics, repository := newArgoApiMock(ctrl), mocks.NewMockMetricsInterface(ctrl), notSupersededState(ctrl)
			task := outageTask()

			app := &models.Application{}
			app.Status.Summary.Images = []string{"app:v1"}
			app.Status.Sync.Status = "Synced"
			app.Status.Health.Status = "Healthy"

			gomock.InOrder(
				api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, outage),
				api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(app, nil).Times(2),
			)
			metrics.EXPECT().AddInProgressTask()
			metrics.EXPECT().InitDeploymentOutcomes(task.App)
			metrics.EXPECT().BeginAppRollout(task.App)
			metrics.EXPECT().EndAppRollout(task.App)
			metrics.EXPECT().ResetFailedDeployment(task.App)
			metrics.EXPECT().AddDeploymentOutcome(task.App, models.StatusDeployedMessage)
			metrics.EXPECT().ObserveDeploymentDuration(task.App, gomock.Any())
			metrics.EXPECT().RemoveInProgressTask()
			repository.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "").Return(nil)

			newOutageUpdater(t, api, metrics, repository).WaitForRollout(task, false, neverDraining)
		})
	}
}

// An outage that lasts the whole window still ends as aborted, naming what ArgoCD answered.
func TestWaitForRollout_FirstFetchOutageOutlastingTheWindowAborts(t *testing.T) {
	ctrl := gomock.NewController(t)
	api, metrics, repository := newArgoApiMock(ctrl), mocks.NewMockMetricsInterface(ctrl), notSupersededState(ctrl)
	task := outageTask()

	api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, errArgoRestarting).Times(3)
	metrics.EXPECT().AddInProgressTask()
	metrics.EXPECT().AddUnconfirmedFailure()
	metrics.EXPECT().RemoveInProgressTask()
	repository.EXPECT().SetTaskStatus(task.Id, models.StatusAborted, "ArgoCD API Error: upstream unavailable").Return(nil)

	newOutageUpdater(t, api, metrics, repository).WaitForRollout(task, false, neverDraining)
}

// Waiting cannot cure these, so they must fail on the first answer.
func TestWaitForRollout_FirstFetchDoesNotRetryAPermanentRefusal(t *testing.T) {
	cases := map[string]struct {
		err    error
		status string
	}{
		"application not found": {&ArgoAPIError{StatusCode: http.StatusNotFound, Message: models.AppNotFoundMessage("demo")}, models.StatusAppNotFoundMessage},
		"rejected token":        {&ArgoAPIError{StatusCode: http.StatusUnauthorized, Message: "invalid session"}, models.StatusFailedMessage},
		"insecure redirect":     {&net.OpError{Op: "Get", Err: helpers.ErrInsecureRedirect}, models.StatusAborted},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			api, metrics, repository := newArgoApiMock(ctrl), mocks.NewMockMetricsInterface(ctrl), notSupersededState(ctrl)
			task := outageTask()

			api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, tc.err).Times(1)
			metrics.EXPECT().AddInProgressTask()
			metrics.EXPECT().AddUnconfirmedFailure()
			metrics.EXPECT().RemoveInProgressTask()
			repository.EXPECT().SetTaskStatus(task.Id, tc.status, gomock.Any()).Return(nil)

			newOutageUpdater(t, api, metrics, repository).WaitForRollout(task, false, neverDraining)
		})
	}
}

// A newer deployment, or a shutdown, must end the wait for ArgoCD without a status.
func TestWaitForRollout_FirstFetchOutageStopsWhenTheTaskIsNoLongerOurs(t *testing.T) {
	t.Run("superseded", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		api, metrics, repository := newArgoApiMock(ctrl), mocks.NewMockMetricsInterface(ctrl), newTaskRepositoryMock(ctrl)
		task := outageTask()

		gomock.InOrder(
			repository.EXPECT().GetTask(task.Id).Return(&models.Task{Status: models.StatusInProgressMessage}, nil),
			repository.EXPECT().GetTask(task.Id).Return(&models.Task{Status: models.StatusCancelledMessage}, nil),
		)
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, errArgoRestarting).Times(1)
		metrics.EXPECT().AddInProgressTask()
		metrics.EXPECT().RemoveInProgressTask()

		newOutageUpdater(t, api, metrics, repository).WaitForRollout(task, false, neverDraining)
	})

	t.Run("draining", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		api, metrics, repository := newArgoApiMock(ctrl), mocks.NewMockMetricsInterface(ctrl), notSupersededState(ctrl)
		task := outageTask()

		draining := false
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
			DoAndReturn(func(any, string, bool) (*models.Application, error) {
				draining = true
				return nil, errArgoRestarting
			}).Times(1)
		metrics.EXPECT().AddInProgressTask()
		metrics.EXPECT().RemoveInProgressTask()

		newOutageUpdater(t, api, metrics, repository).WaitForRollout(task, false, func() bool { return draining })
	})
}

// The wait for ArgoCD and the polling that follows share one window.
func TestWaitForRollout_OutageIsTakenOffThePollingWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		api, metrics, repository := newArgoApiMock(ctrl), mocks.NewMockMetricsInterface(ctrl), notSupersededState(ctrl)
		task := outageTask()
		task.Timeout = 900
		accepted := time.Now()

		app := &models.Application{}
		app.Status.Summary.Images = []string{"app:v1"}
		app.Status.Sync.Status = "Synced"
		app.Status.Health.Status = "Healthy"

		var pollDeadline time.Time
		gomock.InOrder(
			api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
				DoAndReturn(func(context.Context, string, bool) (*models.Application, error) {
					time.Sleep(5 * time.Minute)
					return nil, errArgoRestarting
				}),
			api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(app, nil),
			api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
				DoAndReturn(func(ctx context.Context, _ string, _ bool) (*models.Application, error) {
					pollDeadline, _ = ctx.Deadline()
					return app, nil
				}),
		)
		metrics.EXPECT().AddInProgressTask()
		metrics.EXPECT().InitDeploymentOutcomes(task.App)
		metrics.EXPECT().BeginAppRollout(task.App)
		metrics.EXPECT().EndAppRollout(task.App)
		metrics.EXPECT().ResetFailedDeployment(task.App)
		metrics.EXPECT().AddDeploymentOutcome(task.App, models.StatusDeployedMessage)
		metrics.EXPECT().ObserveDeploymentDuration(task.App, gomock.Any())
		metrics.EXPECT().RemoveInProgressTask()
		repository.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "").Return(nil)

		updater := newOutageUpdater(t, api, metrics, repository)
		window := updater.monitor.rolloutWindow(task)
		updater.WaitForRollout(task, false, neverDraining)

		assert.WithinRange(t, pollDeadline, accepted.Add(window), accepted.Add(window+ArgoSyncRetryDelay))
	})
}

// A hanging ArgoCD ends the wait on the window's deadline. The status must still name what
// ArgoCD last answered, not the deadline.
func TestWaitForRollout_FirstFetchDeadlineKeepsTheOutageCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		api, metrics, repository := newArgoApiMock(ctrl), mocks.NewMockMetricsInterface(ctrl), notSupersededState(ctrl)
		task := outageTask()

		gomock.InOrder(
			api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, errArgoRestarting),
			api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
				DoAndReturn(func(ctx context.Context, _ string, _ bool) (*models.Application, error) {
					<-ctx.Done()
					return nil, &url.Error{Op: "Get", URL: "https://argocd.example", Err: ctx.Err()}
				}).MinTimes(1),
		)
		metrics.EXPECT().AddInProgressTask()
		metrics.EXPECT().AddUnconfirmedFailure()
		metrics.EXPECT().RemoveInProgressTask()
		repository.EXPECT().SetTaskStatus(task.Id, models.StatusAborted, "ArgoCD API Error: upstream unavailable").Return(nil)

		newOutageUpdater(t, api, metrics, repository).WaitForRollout(task, false, neverDraining)
	})
}

func TestDeploymentMonitor_WithoutOutage(t *testing.T) {
	monitor := &DeploymentMonitor{retryDelay: 15 * time.Second, defaultAttempts: 61}

	assert.Equal(t, 900, monitor.withoutOutage(models.Task{Timeout: 900}, 0).Timeout, "no outage keeps the accepted window")
	assert.Equal(t, 615, monitor.withoutOutage(models.Task{}, 5*time.Minute).Timeout, "the instance default shrinks too")
	assert.Equal(t, 1, monitor.withoutOutage(models.Task{Timeout: 900}, time.Hour).Timeout,
		"zero would read as no timeout and restart the window")
}
