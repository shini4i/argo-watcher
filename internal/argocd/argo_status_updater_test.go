package argocd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/avast/retry-go/v5"

	prom "github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/helpers"
	"github.com/shini4i/argo-watcher/internal/lock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.uber.org/mock/gomock"

	"github.com/shini4i/argo-watcher/internal/mocks"
	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/notifications"
	"github.com/shini4i/argo-watcher/internal/prometheus"
	"github.com/shini4i/argo-watcher/internal/state"
)

var (
	mockWebhookConfig = &config.WebhookConfig{
		Enabled: false,
	}
)

type spyLocker struct {
	called bool
	err    error
}

func (s *spyLocker) WithLock(key string, f func() error) error {
	s.called = true
	if s.err != nil {
		return s.err
	}
	return f()
}

type failingStrategy struct {
	err error
}

func (s failingStrategy) Send(models.Task) error {
	return s.err
}

type capturingStrategy struct {
	sent []models.Task
}

func (s *capturingStrategy) Send(task models.Task) error {
	s.sent = append(s.sent, task)
	return nil
}

func zeroDelay(_ uint, _ error, _ retry.DelayContext) time.Duration {
	return 0
}

// neverDraining is the abandon predicate for a test whose subject is not the
// shutdown handover: the replica stays up for the whole rollout.
func neverDraining() bool { return false }

// newArgoApiMock builds an ArgoApi mock pre-loaded with the best-effort defaults every test
// tolerates. The failure-path resource-tree fetch is best-effort, so it defaults to "no tree"
// (rolloutMessage then falls back to the app's top-level resources). Only tests that assert
// on tree-derived diagnostics register their own GetResourceTree expectation (using a raw mock).
//
// Register any future best-effort (optional) ArgoApi call here so adding one never has to touch
// every test setup again — the whole point of routing mock creation through this constructor.
func newArgoApiMock(ctrl *gomock.Controller) *mocks.MockArgoApiInterface {
	api := mocks.NewMockArgoApiInterface(ctrl)
	api.EXPECT().GetResourceTree(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	api.EXPECT().GetManifests(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	return api
}

// notSupersededState returns a TaskRepository mock whose GetTask always reports an
// in-progress task, so the poll loop's supersession check never fires. Use it when
// a test exercises rollout polling but is not about cancellation.
func notSupersededState(ctrl *gomock.Controller) *mocks.MockTaskRepository {
	state := newTaskRepositoryMock(ctrl)
	state.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()
	return state
}

func newUpdaterTestConfig(locker lock.Locker) ArgoStatusUpdaterConfig {
	return ArgoStatusUpdaterConfig{
		RetryAttempts:    1,
		RetryDelay:       ArgoSyncRetryDelay,
		RegistryProxyURL: "test-registry",
		RepoCachePath:    "/tmp",
		AcceptSuspended:  false,
		WebhookConfig:    mockWebhookConfig,
		Locker:           locker,
	}
}

func initTestUpdater(t *testing.T, cfg ArgoStatusUpdaterConfig, argo *Argo) *ArgoStatusUpdater {
	t.Helper()
	updater := &ArgoStatusUpdater{}
	require.NoError(t, updater.Init(*argo, cfg))
	require.Equal(t, cfg.RetryAttempts, updater.monitor.defaultAttempts)
	updater.monitor.retryOptions = []retry.Option{
		retry.DelayType(zeroDelay),
		retry.LastErrorOnly(true),
	}
	updater.monitor.retryDelay = cfg.RetryDelay
	return updater
}

func TestArgoStatusUpdaterCheck(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockLocker := lock.NewInMemoryLocker()

	t.Run("Status Updater - Application deployed", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		cfg := newUpdaterTestConfig(mockLocker)
		cfg.RepoCachePath = "/tmp/"
		updater := initTestUpdater(t, cfg, argo)

		task := models.Task{
			Id:      "test-id",
			App:     "test-app",
			Timeout: 15,
			Images: []models.Image{
				{
					Image: "ghcr.io/shini4i/argo-watcher",
					Tag:   "dev",
				},
			},
		}

		application := models.Application{}
		application.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
		application.Status.Sync.Status = "Synced"
		application.Status.Health.Status = "Healthy"

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).MinTimes(2).MaxTimes(3)
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusDeployedMessage)
		metricsMock.EXPECT().ResetFailedDeployment(task.App)
		metricsMock.EXPECT().ObserveDeploymentDuration(task.App, gomock.Any())
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "")

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("Status Updater - Application deployed with Retry", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		cfg := newUpdaterTestConfig(mockLocker)
		cfg.RetryAttempts = 3
		updater := initTestUpdater(t, cfg, argo)

		task := models.Task{
			Id:      "test-id",
			App:     "test-app",
			Timeout: 15,
			Images: []models.Image{
				{
					Image: "ghcr.io/shini4i/argo-watcher",
					Tag:   "dev",
				},
			},
		}

		unhealthyApp := models.Application{}
		unhealthyApp.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
		unhealthyApp.Status.Sync.Status = "Synced"
		unhealthyApp.Status.Health.Status = "NotHealthy"

		healthyApp := models.Application{}
		healthyApp.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
		healthyApp.Status.Sync.Status = "Synced"
		healthyApp.Status.Health.Status = "Healthy"

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&unhealthyApp, nil).MinTimes(1).MaxTimes(2)
		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&healthyApp, nil).Times(1)
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusDeployedMessage)
		metricsMock.EXPECT().ResetFailedDeployment(task.App)
		metricsMock.EXPECT().ObserveDeploymentDuration(task.App, gomock.Any())
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "")

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("Status Updater - Application deployed with Registry proxy", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

		task := models.Task{
			Id:      "test-id",
			App:     "test-app",
			Timeout: 15,
			Images: []models.Image{
				{
					Image: "ghcr.io/shini4i/argo-watcher",
					Tag:   "dev",
				},
			},
		}

		application := models.Application{}
		application.Status.Summary.Images = []string{"test-registry/ghcr.io/shini4i/argo-watcher:dev"}
		application.Status.Sync.Status = "Synced"
		application.Status.Health.Status = "Healthy"

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).MinTimes(2).MaxTimes(3)
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusDeployedMessage)
		metricsMock.EXPECT().ResetFailedDeployment(task.App)
		metricsMock.EXPECT().ObserveDeploymentDuration(task.App, gomock.Any())
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "")

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("Status Updater - Application deployed without Registry proxy", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		cfg := newUpdaterTestConfig(mockLocker)
		cfg.RegistryProxyURL = ""
		updater := initTestUpdater(t, cfg, argo)

		task := models.Task{
			Id:      "test-id",
			App:     "test-app",
			Timeout: 15,
			Images: []models.Image{
				{
					Image: "ghcr.io/shini4i/argo-watcher",
					Tag:   "dev",
				},
			},
		}

		application := models.Application{}
		application.Status.Summary.Images = []string{"test-registry/ghcr.io/shini4i/argo-watcher:dev"}
		application.Status.Sync.Status = "Synced"
		application.Status.Health.Status = "Healthy"

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).Times(3)
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusFailedMessage)
		metricsMock.EXPECT().AddFailedDeployment(task.App)
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage,
			"Application deployment failed. Rollout status is not available\n\n"+
				"List of current images (last app check):\n"+
				"\ttest-registry/ghcr.io/shini4i/argo-watcher:dev\n\n"+
				"List of expected images:\n"+
				"\tghcr.io/shini4i/argo-watcher:dev")

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("Status Updater - Application not found", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

		// prepare test data. Validated, so the failure is labelled with the app: a
		// credentialed pipeline naming an app that does not exist is a typo worth
		// seeing by name, not an attempt to mint label values.
		task := models.Task{
			Id:        "test-id",
			App:       "test-app",
			Validated: true,
		}

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, fmt.Errorf("applications.argoproj.io \"test-app\" not found"))
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().AddUnconfirmedFailure()
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusAppNotFoundMessage, "ArgoCD API Error: applications.argoproj.io \"test-app\" not found")

		updater.WaitForRollout(task, false, neverDraining)
	})

	// ArgoCD answers "permission denied" for an app that does not exist, so the stored
	// reason must not read as a pure RBAC problem.
	t.Run("Status Updater - Application not found reported as permission denied", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

		task := models.Task{
			Id:        "test-id",
			App:       "test-app",
			Validated: true,
		}

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
			Return(nil, &ArgoAPIError{StatusCode: http.StatusForbidden, Message: "permission denied"})
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().AddUnconfirmedFailure()
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusAppNotFoundMessage,
			"ArgoCD API Error: application \"test-app\" does not exist, or argo-watcher's ArgoCD account "+
				"has no permission to read it (ArgoCD reports both as: permission denied)")

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("Status Updater - ArgoCD unavailable", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

		task := models.Task{
			Id:        "test-id",
			App:       "test-app",
			Validated: true,
		}

		unavailableErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, unavailableErr)
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().AddUnconfirmedFailure()
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusAborted, "ArgoCD API Error: dial tcp: connect: connection refused")

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("Status Updater - Application API error", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

		task := models.Task{
			Id:        "test-id",
			App:       "test-app",
			Validated: true,
		}

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, fmt.Errorf("unexpected failure"))
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().AddUnconfirmedFailure()
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage, "ArgoCD API Error: unexpected failure")

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("Status Updater - Application not available", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

		task := models.Task{
			Id:      "test-id",
			App:     "test-app",
			Timeout: 15,
			Images: []models.Image{
				{
					Image: "ghcr.io/shini4i/argo-watcher",
					Tag:   "dev",
				},
			},
		}

		application := models.Application{}
		application.Status.Summary.Images = []string{"test-image:v0.0.1"}

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).Times(3)
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusFailedMessage)
		metricsMock.EXPECT().AddFailedDeployment(task.App)
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage,
			"Application deployment failed. Rollout status is not available\n\n"+
				"List of current images (last app check):\n"+
				"\ttest-image:v0.0.1\n\n"+
				"List of expected images:\n"+
				"\tghcr.io/shini4i/argo-watcher:dev")

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("Status Updater - Application out of Sync", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

		task := models.Task{
			Id:      "test-id",
			App:     "test-app",
			Timeout: 15,
			Images: []models.Image{
				{
					Image: "ghcr.io/shini4i/argo-watcher",
					Tag:   "dev",
				},
			},
		}

		application := models.Application{}
		application.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
		application.Status.Sync.Status = "Syncing"
		application.Status.Health.Status = "Healthy"
		application.Status.OperationState.Phase = "NotWorking"
		application.Status.OperationState.Message = "Not working test app"

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).Times(3)
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusFailedMessage)
		metricsMock.EXPECT().AddFailedDeployment(task.App)
		metricsMock.EXPECT().RemoveInProgressTask()
		// The headline names ArgoCD's own sync status, and with no revisions, drifted resources or
		// error conditions in the payload the report collapses to the last sync operation. The
		// headline is matched by prefix on purpose: this path measures a real clock, so asserting
		// the whole string would make the test fail on a loaded runner for a timing reason that has
		// nothing to do with what it covers. The duration itself is pinned at the monitor seam, by
		// TestDeploymentMonitorProcessDeploymentResultReportsTimeWaited.
		var capturedReason string
		stateMock.EXPECT().
			SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).
			DoAndReturn(func(_ string, _ string, reason string) error {
				capturedReason = reason
				return nil
			})

		updater.WaitForRollout(task, false, neverDraining)

		assert.True(t, strings.HasPrefix(capturedReason, "Deployment failed: ArgoCD reports sync status Syncing"),
			"unexpected headline: %s", capturedReason)
		assert.Contains(t, capturedReason, "\n\nLast sync operation: NotWorking, message: \"Not working test app\"")
	})

	t.Run("Status Updater - Application not healthy", func(t *testing.T) {
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

		updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

		task := models.Task{
			Id:      "test-id",
			App:     "test-app",
			Timeout: 15,
			Images: []models.Image{
				{
					Image: "ghcr.io/shini4i/argo-watcher",
					Tag:   "dev",
				},
			},
		}

		application := models.Application{}
		application.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
		application.Status.Sync.Status = "Synced"
		application.Status.Health.Status = "NotHealthy"

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).Times(3)
		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusFailedMessage)
		metricsMock.EXPECT().AddFailedDeployment(task.App)
		metricsMock.EXPECT().RemoveInProgressTask()
		// This fixture app declares no resources, so no resource listing is appended: the reason
		// ends at the health line rather than carrying an empty "Resources:" header.
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage,
			"Application deployment failed. Rollout status is not healthy\n\n"+
				"App sync status \"Synced\"\n"+
				"App health status \"NotHealthy\"")

		updater.WaitForRollout(task, false, neverDraining)
	})
}

func TestDeploymentMonitorStoreInitialAppStatusRequiresApplication(t *testing.T) {
	monitor := NewDeploymentMonitor(Argo{}, "", nil, false, time.Millisecond)
	err := monitor.StoreInitialAppStatus(&models.Task{}, nil)
	require.Error(t, err)
	assert.Equal(t, "application is nil", err.Error())
}

// The baseline is the application's images before this deployment changed them, so it is
// persisted for whichever replica resumes the task.
func TestDeploymentMonitorStoreInitialAppStatusPersistsTheBaseline(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	state := mocks.NewMockTaskRepository(ctrl)
	monitor := NewDeploymentMonitor(Argo{State: state}, "", nil, false, time.Millisecond)

	app := &models.Application{}
	app.Status.Summary.Images = []string{"example.com/b:v1", "example.com/a:v1"}
	want := helpers.GenerateHash("example.com/a:v1,example.com/b:v1")

	state.EXPECT().RecordConfirmedApp("task-id", want).Return(nil)

	task := models.Task{Id: "task-id"}
	require.NoError(t, monitor.StoreInitialAppStatus(&task, app))
	assert.Equal(t, want, task.SavedAppStatus.ImagesHash)
}

// The baseline only sharpens failure detection, so losing it must not fail a rollout.
func TestDeploymentMonitorStoreInitialAppStatusToleratesAPersistFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	state := mocks.NewMockTaskRepository(ctrl)
	monitor := NewDeploymentMonitor(Argo{State: state}, "", nil, false, time.Millisecond)

	app := &models.Application{}
	app.Status.Summary.Images = []string{"example.com/a:v1"}

	state.EXPECT().RecordConfirmedApp("task-id", gomock.Any()).Return(errors.New("connection reset"))

	task := models.Task{Id: "task-id"}
	require.NoError(t, monitor.StoreInitialAppStatus(&task, app))
	assert.Equal(t, helpers.GenerateHash("example.com/a:v1"), task.SavedAppStatus.ImagesHash)
}

// A resumed task arrives with the baseline its first owner recorded. The application already
// runs the new images by then, so recomputing the hash would erase the very change that makes
// a degradation terminal (issue #633).
func TestDeploymentMonitorStoreInitialAppStatusKeepsAResumedBaseline(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	state := mocks.NewMockTaskRepository(ctrl)
	monitor := NewDeploymentMonitor(Argo{State: state}, "", nil, false, time.Millisecond)

	app := &models.Application{}
	app.Status.Summary.Images = []string{"example.com/a:v2"}
	baseline := helpers.GenerateHash("example.com/a:v1")

	// The carried baseline is passed on, never the recomputed one, and the confirmation is
	// still recorded: the replica that stored the baseline may predate the flag.
	state.EXPECT().RecordConfirmedApp("task-id", baseline).Return(nil)

	task := models.Task{Id: "task-id", SavedAppStatus: models.SavedAppStatus{ImagesHash: baseline}}
	require.NoError(t, monitor.StoreInitialAppStatus(&task, app))
	assert.Equal(t, baseline, task.SavedAppStatus.ImagesHash)
}

func TestDeploymentMonitorHandleDeploymentSuccessHandlesStateError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)

	monitor := NewDeploymentMonitor(Argo{
		metrics: metrics,
		State:   state,
	}, "", []retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)

	task := models.Task{Id: "task-id", App: "demo", Validated: true}

	monitor.statusWriteRetryWindow = 0

	state.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "").Return(errors.New("update failed"))
	state.EXPECT().GetTask(task.Id).Return(&models.Task{Status: models.StatusInProgressMessage}, nil)

	assert.False(t, monitor.handleDeploymentSuccess(&task, claimNeverLost))
	assert.Equal(t, models.StatusDeployedMessage, task.Status)
}

func TestDeploymentMonitorHandleDeploymentFailureHandlesStateError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)
	api := newArgoApiMock(ctrl)

	monitor := NewDeploymentMonitor(Argo{
		metrics: metrics,
		State:   state,
		api:     api,
	}, "", []retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)

	task := models.Task{
		Id:  "task-id",
		App: "demo",
		Images: []models.Image{
			{Image: "example.com/app", Tag: "v1"},
		},
	}
	application := &models.Application{}
	application.Status.Summary.Images = []string{"example.com/app:v1"}

	monitor.statusWriteRetryWindow = 0

	state.EXPECT().
		SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).
		Return(errors.New("update failed"))
	state.EXPECT().GetTask(task.Id).Return(&models.Task{Status: models.StatusInProgressMessage}, nil)

	assert.False(t, monitor.handleDeploymentFailure(&task, ArgoRolloutAppNotHealthy, application, 0, claimNeverLost))
	assert.Equal(t, models.StatusFailedMessage, task.Status)
}

// TestDeploymentMonitorHandleDeploymentFailureEnrichesReasonFromResourceTree pins the wiring:
// the failure path fetches the live resource tree and the pod-level cause it carries lands in the
// stored status reason. Uses a raw mock (not newArgoApiMock) so its GetResourceTree return is not
// shadowed by the best-effort nil default.
func TestDeploymentMonitorHandleDeploymentFailureEnrichesReasonFromResourceTree(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)
	api := mocks.NewMockArgoApiInterface(ctrl)

	podNode := models.ApplicationTreeNode{Kind: "Pod", Name: "app-xyz", Namespace: "demo"}
	podNode.Health.Status = "Degraded"
	podNode.Health.Message = `Back-off pulling image "example.com/app:v2": ErrImagePull`
	api.EXPECT().GetResourceTree(gomock.Any(), "demo").Return(&models.ApplicationTree{Nodes: []models.ApplicationTreeNode{podNode}}, nil)

	monitor := NewDeploymentMonitor(Argo{
		metrics: metrics,
		State:   state,
		api:     api,
	}, "", []retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)

	task := models.Task{
		Id:     "task-id",
		App:    "demo",
		Images: []models.Image{{Image: "example.com/app", Tag: "v2"}},
	}
	application := &models.Application{}
	application.Status.Summary.Images = []string{"example.com/app:v1"}

	var capturedReason string
	metrics.EXPECT().AddFailedDeployment(task.App)
	state.EXPECT().
		SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).
		DoAndReturn(func(_ string, _ string, reason string) error {
			capturedReason = reason
			return nil
		})

	monitor.handleDeploymentFailure(&task, ArgoRolloutAppNotAvailable, application, 0, claimNeverLost)

	assert.Contains(t, capturedReason, "Unhealthy resources:")
	assert.Contains(t, capturedReason, `Pod(app-xyz) Degraded with message Back-off pulling image "example.com/app:v2": ErrImagePull`)
}

// TestDeploymentMonitorProcessDeploymentResultReportsTimeWaited pins the duration threading: the
// wall-clock the rollout was polled for reaches the stored reason, which is what tells a user
// whether the deployment ran out its window or failed on the spot. Only this seam is asserted —
// ArgoStatusUpdater.WaitForRollout measures the duration off a real clock, and forcing that past a
// second would buy a slow test rather than a stronger one.
func TestDeploymentMonitorProcessDeploymentResultReportsTimeWaited(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)
	api := newArgoApiMock(ctrl)

	monitor := NewDeploymentMonitor(Argo{
		metrics: metrics,
		State:   state,
		api:     api,
	}, "", []retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)

	task := models.Task{
		Id:     "task-id",
		App:    "demo",
		Images: []models.Image{{Image: "example.com/app", Tag: "v2"}},
	}
	application := &models.Application{}
	application.Status.Summary.Images = []string{"example.com/app:v2"}
	application.Status.Sync.Status = "OutOfSync"
	application.Status.OperationState.Phase = "Succeeded"
	application.Status.OperationState.Message = "successfully synced (all tasks run)"

	var capturedReason string
	metrics.EXPECT().AddFailedDeployment(task.App)
	state.EXPECT().
		SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).
		DoAndReturn(func(_ string, _ string, reason string) error {
			capturedReason = reason
			return nil
		})

	monitor.ProcessDeploymentResult(&task, application, 4*time.Minute, claimNeverLost)

	assert.Equal(t,
		"Deployment failed: ArgoCD reports sync status OutOfSync after waiting 4m0s.\n\n"+
			"Last sync operation: Succeeded, message: \"successfully synced (all tasks run)\"",
		capturedReason)
}

// TestDeploymentMonitorHandleDeploymentFailureResourceTreeErrorIsNonFatal pins the best-effort
// contract: if the resource-tree fetch errors, the deployment is still marked failed and the
// reason falls back to the baseline message (no panic on the nil tree). A regression that made
// the fetch fatal — propagating the error and skipping SetTaskStatus — would fail this test.
func TestDeploymentMonitorHandleDeploymentFailureResourceTreeErrorIsNonFatal(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)
	api := mocks.NewMockArgoApiInterface(ctrl)
	api.EXPECT().GetResourceTree(gomock.Any(), "demo").Return(nil, errors.New("resource-tree unavailable"))

	monitor := NewDeploymentMonitor(Argo{
		metrics: metrics,
		State:   state,
		api:     api,
	}, "", []retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)

	task := models.Task{
		Id:     "task-id",
		App:    "demo",
		Images: []models.Image{{Image: "example.com/app", Tag: "v2"}},
	}
	application := &models.Application{}
	application.Status.Summary.Images = []string{"example.com/app:v1"}

	var capturedReason string
	metrics.EXPECT().AddFailedDeployment(task.App)
	state.EXPECT().
		SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).
		DoAndReturn(func(_ string, _ string, reason string) error {
			capturedReason = reason
			return nil
		})

	monitor.handleDeploymentFailure(&task, ArgoRolloutAppNotAvailable, application, 0, claimNeverLost)

	assert.Equal(t, models.StatusFailedMessage, task.Status)
	assert.Contains(t, capturedReason, "Rollout status is not available")
	assert.Contains(t, capturedReason, "List of expected images:")
}

// TestArgoStatusUpdaterDegradedReportsRolloutDiagnostics pins the user-facing contract for a
// terminally degraded app: the stored reason reports a failed degraded rollout carrying the
// resource-level cause (a failed migration Job here), and never the API-failure message, which
// would blame ArgoCD for an application that went Degraded on its own. Uses a raw mock so the
// resource-tree return is not shadowed by newArgoApiMock's best-effort nil default.
func TestArgoStatusUpdaterDegradedReportsRolloutDiagnostics(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	api := mocks.NewMockArgoApiInterface(ctrl)
	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := notSupersededState(ctrl)

	argo := &Argo{}
	argo.Init(state, api, metrics)
	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)

	task := models.Task{
		Id:      "test-id",
		App:     "test-app",
		Timeout: 15,
		Images:  []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "v2"}},
	}

	// Initial fetch: the expected image has not landed yet, so the saved images hash differs
	// from the degraded app's — that difference is what makes the degradation terminal.
	initial := &models.Application{}
	initial.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:v1"}
	initial.Status.Sync.Status = "Synced"
	initial.Status.Health.Status = "Healthy"

	migrationJob := models.ApplicationResource{Kind: "Job", Name: "app-db-migrations", Namespace: "test-app"}
	migrationJob.Health.Status = "Degraded"
	migrationJob.Health.Message = "Job has reached the specified backoff limit"

	degraded := &models.Application{}
	degraded.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:v2"}
	degraded.Status.Sync.Status = "Synced"
	degraded.Status.Health.Status = "Degraded"
	degraded.Status.Resources = []models.ApplicationResource{migrationJob}

	failedPod := models.ApplicationTreeNode{Kind: "Pod", Name: "app-db-migrations-abcde", Namespace: "test-app"}
	failedPod.Health.Status = "Degraded"
	failedPod.Health.Message = "back-off 5m0s restarting failed container=migrate"

	gomock.InOrder(
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(initial, nil),
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(degraded, nil),
	)
	api.EXPECT().GetResourceTree(gomock.Any(), task.App).
		Return(&models.ApplicationTree{Nodes: []models.ApplicationTreeNode{failedPod}}, nil)
	// Mirrors newArgoApiMock's default for the other best-effort call, which this raw mock
	// bypasses: without it, flipping the instance-wide refresh default would fail this test
	// with an opaque "unexpected call" instead of a behavioural assertion.
	api.EXPECT().GetManifests(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()

	var capturedReason string
	metrics.EXPECT().AddInProgressTask()
	metrics.EXPECT().InitDeploymentOutcomes(task.App)
	metrics.EXPECT().BeginAppRollout(task.App)
	metrics.EXPECT().EndAppRollout(task.App)
	metrics.EXPECT().AddDeploymentOutcome(task.App, models.StatusFailedMessage)
	metrics.EXPECT().AddFailedDeployment(task.App)
	metrics.EXPECT().RemoveInProgressTask()
	state.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).
		DoAndReturn(func(_ string, _ string, reason string) error {
			capturedReason = reason
			return nil
		})

	updater.WaitForRollout(task, false, neverDraining)

	assert.NotContains(t, capturedReason, "ArgoCD API Error")
	assert.Contains(t, capturedReason, "Application deployment failed. Rollout status is degraded")
	assert.Contains(t, capturedReason, "Job(app-db-migrations) Degraded with message Job has reached the specified backoff limit")
	assert.Contains(t, capturedReason, "Unhealthy resources:")
	assert.Contains(t, capturedReason, "Pod(app-db-migrations-abcde) Degraded with message back-off 5m0s restarting failed container=migrate")
}

// TestArgoStatusUpdaterSupersededAfterSuccessfulPollWritesNoStatus fences the one sentinel
// rolloutStateAlreadyObserved must never cover. Unlike TestArgoStatusUpdaterStopsMidPollWhenSuperseded,
// the supersession lands only after a poll has already fetched the application, so WaitRollout holds a
// non-nil application and the predicate — not the nil guard — decides the outcome. Swallowing
// errTaskSuperseded here would make the poller overwrite the "cancelled" status a newer deployment
// already wrote (issue #353), which no other test would catch.
func TestArgoStatusUpdaterSupersededAfterSuccessfulPollWritesNoStatus(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)
	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)
	capture := &capturingStrategy{}
	updater.notifier = notifications.NewNotifier(capture)

	task := models.Task{
		Id:      "old-id",
		App:     "test-app",
		Timeout: 15,
		Images:  []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
	}

	// Not-final app, so the first poll iteration completes without reaching a terminal state.
	application := models.Application{}
	application.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
	application.Status.Sync.Status = "Synced"
	application.Status.Health.Status = "Progressing"
	// Exactly the initial fetch plus the first poll: the second iteration must bail on the
	// supersession check before calling ArgoCD again.
	apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).Times(2)

	// In-progress for the initial check and the first poll iteration; cancelled from the
	// second iteration on, i.e. after a successful fetch has already been recorded.
	gomock.InOrder(
		stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusInProgressMessage}, nil),
		stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusInProgressMessage}, nil),
		stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusCancelledMessage}, nil).AnyTimes(),
	)

	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
	metricsMock.EXPECT().BeginAppRollout(task.App)
	metricsMock.EXPECT().EndAppRollout(task.App)
	metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusCancelledMessage)
	metricsMock.EXPECT().RemoveInProgressTask()
	// No SetTaskStatus and no failed-deployment metric are expected, so gomock fails the test
	// if the superseded task is mistaken for a reportable rollout state.

	updater.WaitForRollout(task, false, neverDraining)

	require.NotEmpty(t, capture.sent)
	assert.Equal(t, models.StatusCancelledMessage, capture.sent[len(capture.sent)-1].Status)
}

// TestArgoStatusUpdaterAbortsWhenArgoBecomesUnreachableMidPoll pins that a transport failure is
// still classified as aborted once a poll has already fetched the application. The existing
// unreachable-ArgoCD tests all leave WaitRollout's application nil, so they exit through the nil
// guard and say nothing about rolloutStateAlreadyObserved; only this case proves a transport error
// is not mistaken for an observed rollout state and reported as an application failure.
func TestArgoStatusUpdaterAbortsWhenArgoBecomesUnreachableMidPoll(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)
	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := notSupersededState(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)

	task := models.Task{
		Id:        "test-id",
		App:       "test-app",
		Timeout:   15,
		Images:    []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
		Validated: true,
	}

	application := models.Application{}
	application.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
	application.Status.Sync.Status = "Synced"
	application.Status.Health.Status = "Progressing"

	gomock.InOrder(
		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).Times(2),
		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
			Return(nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}).
			MinTimes(1),
	)

	var capturedReason string
	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
	metricsMock.EXPECT().BeginAppRollout(task.App)
	metricsMock.EXPECT().EndAppRollout(task.App)
	metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusAborted)
	metricsMock.EXPECT().AddFailedDeployment(task.App)
	metricsMock.EXPECT().RemoveInProgressTask()
	stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusAborted, gomock.Any()).
		DoAndReturn(func(_ string, _ string, reason string) error {
			capturedReason = reason
			return nil
		})

	updater.WaitForRollout(task, false, neverDraining)

	assert.Contains(t, capturedReason, "connection refused")
}

func TestDeploymentMonitorHandleArgoAPIFailureHandlesStateError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)

	monitor := NewDeploymentMonitor(Argo{
		metrics: metrics,
		State:   state,
	}, "", []retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)

	task := models.Task{Id: "task-id", App: "demo", Validated: true}

	monitor.statusWriteRetryWindow = 0

	state.EXPECT().
		SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).
		Return(errors.New("persist failed"))
	state.EXPECT().GetTask(task.Id).Return(&models.Task{Status: models.StatusInProgressMessage}, nil)

	assert.False(t, monitor.HandleArgoAPIFailure(&task, fmt.Errorf("boom"), true, claimNeverLost))
}

// TestDeploymentMonitorHandleArgoAPIFailureAbortCountsAsFailure verifies that an
// unreachable-ArgoCD error is stored as aborted and still counted in the failure
// metric, so the failed deployment stays visible regardless of cause.
func TestDeploymentMonitorHandleArgoAPIFailureAbortCountsAsFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)

	monitor := NewDeploymentMonitor(Argo{
		metrics: metrics,
		State:   state,
	}, "", []retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)

	task := models.Task{Id: "task-id", App: "demo", Validated: true}

	metrics.EXPECT().AddFailedDeployment(task.App)
	state.EXPECT().SetTaskStatus(task.Id, models.StatusAborted, gomock.Any())

	monitor.HandleArgoAPIFailure(&task, context.DeadlineExceeded, true, claimNeverLost)
	assert.Equal(t, models.StatusAborted, task.Status)
}

// A failed write-back is the deployment's own outcome, not Argo CD's: nothing was asked
// of Argo CD, so naming its API would send an operator to read the wrong logs.
func TestWaitForRolloutWriteBackFailure(t *testing.T) {
	// Every case fails the write-back and must end the same way: "failed", blaming git.
	// The network error matters most: the shared unavailability check cannot tell a git
	// remote from the Argo CD API, so reaching it at all would classify this "aborted".
	cases := []struct {
		name      string
		lockerErr error
		reason    string
	}{
		{
			name:      "a plain write-back failure names git",
			lockerErr: errors.New("lock failed"),
			reason:    "Git write-back error: lock failed",
		},
		{
			name:      "an unreachable git remote is a failure, not an abort",
			lockerErr: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")},
			reason:    "Git write-back error: dial tcp: connect: connection refused",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			apiMock := newArgoApiMock(ctrl)
			metricsMock := mocks.NewMockMetricsInterface(ctrl)
			stateMock := notSupersededState(ctrl)

			argo := &Argo{}
			argo.Init(stateMock, apiMock, metricsMock)

			updater := initTestUpdater(t, newUpdaterTestConfig(&spyLocker{err: tc.lockerErr}), argo)

			task := models.Task{
				Id:        "test-id",
				App:       "test-app",
				Validated: true,
				Images:    []models.Image{{Image: "example.com/app", Tag: "v1"}},
			}

			apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(managedApp(), nil)
			metricsMock.EXPECT().AddInProgressTask()
			metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
			metricsMock.EXPECT().BeginAppRollout(task.App)
			metricsMock.EXPECT().EndAppRollout(task.App)
			metricsMock.EXPECT().AddFailedDeployment(task.App)
			metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusFailedMessage)
			metricsMock.EXPECT().RemoveInProgressTask()
			stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage, tc.reason)

			updater.WaitForRollout(task, false, neverDraining)
		})
	}
}

func TestGitUpdaterUpdateIfNeeded(t *testing.T) {
	makeApp := func(managed bool) *models.Application {
		app := &models.Application{}
		if managed {
			app.Metadata.Annotations = map[string]string{"argo-watcher/managed": "true"}
		}
		app.Spec.Source.RepoURL = "git@example.com/repo.git"
		app.Spec.Source.TargetRevision = "main"
		app.Spec.Source.Path = "path"
		return app
	}

	validTask := models.Task{
		Id:        "task-id",
		App:       "demo",
		Validated: true,
		Images: []models.Image{
			{Image: "example.com/app", Tag: "v1"},
		},
	}

	t.Run("skipsWhenAppNotManaged", func(t *testing.T) {
		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", nil, nil)
		err := updater.UpdateIfNeeded(makeApp(false), validTask)
		assert.NoError(t, err)
		assert.False(t, locker.called)
	})

	t.Run("skipsWhenTaskNotValidated", func(t *testing.T) {
		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", nil, nil)
		task := validTask
		task.Validated = false
		err := updater.UpdateIfNeeded(makeApp(true), task)
		assert.NoError(t, err)
		assert.False(t, locker.called)
	})

	// The warn level and the message text are asserted, not just the counter:
	// docs/operations/troubleshooting.md tells operators to search the server log for this
	// wording, so a regression back to debug would leave that instruction wrong.
	t.Run("warnsAndCountsSkippedWritebackWhenManagedAppTaskNotValidated", func(t *testing.T) {
		// Registered before the controller so the LIFO cleanup restores the logger last.
		logs := captureDebugLogs(t)

		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		metrics := mocks.NewMockMetricsInterface(ctrl)
		metrics.EXPECT().AddSkippedWriteback(validTask.App).Times(1)

		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", metrics, nil)
		task := validTask
		task.Validated = false

		err := updater.UpdateIfNeeded(makeApp(true), task)
		assert.NoError(t, err)
		assert.False(t, locker.called)

		output := logs.String()
		assert.Contains(t, output, "managed by the watcher but the task presented no valid credential")
		assert.Contains(t, output, `"level":"WARN"`)
		// Both attributes are needed to act on it: the app to go fix, the id to correlate.
		assert.Contains(t, output, `"app":"demo"`)
		assert.Contains(t, output, `"id":"task-id"`)
	})

	// An app that is not managed by the watcher never wanted write-back, so skipping it
	// is routine: debug only, no counter. Otherwise every deployment of every app that
	// does not use the feature would warn and inflate the metric.
	t.Run("staysQuietAndDoesNotCountWhenAppNotManaged", func(t *testing.T) {
		logs := captureDebugLogs(t)

		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		metrics := mocks.NewMockMetricsInterface(ctrl)

		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", metrics, nil)
		task := validTask
		task.Validated = false

		err := updater.UpdateIfNeeded(makeApp(false), task)
		assert.NoError(t, err)
		assert.False(t, locker.called)

		output := logs.String()
		assert.Contains(t, output, "not managed by the watcher")
		assert.NotContains(t, output, `"level":"WARN"`)
	})

	t.Run("failsWhenRepoInvalid", func(t *testing.T) {
		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", nil, nil)
		app := makeApp(true)
		app.Spec.Source.RepoURL = ""

		err := updater.UpdateIfNeeded(app, validTask)
		assert.Error(t, err)
		assert.False(t, locker.called)
	})

	t.Run("returnsLockerError", func(t *testing.T) {
		locker := &spyLocker{err: errors.New("lock failed")}
		updater := NewGitUpdater(locker, "/tmp/cache", nil, nil)

		err := updater.UpdateIfNeeded(makeApp(true), validTask)
		assert.EqualError(t, err, "lock failed")
		assert.True(t, locker.called)
	})

	t.Run("propagatesUpdateError", func(t *testing.T) {
		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", nil, nil)
		app := makeApp(true)
		app.Metadata.Annotations["argo-watcher/managed-images"] = "broken"

		err := updater.UpdateIfNeeded(app, validTask)
		assert.Error(t, err)
		assert.True(t, locker.called)
	})

	t.Run("succeedsWhenNoUpdateNeeded", func(t *testing.T) {
		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", nil, nil)

		err := updater.UpdateIfNeeded(makeApp(true), validTask)
		assert.NoError(t, err)
		assert.True(t, locker.called)
	})

	t.Run("observesLockWaitAndWritebackDurations", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		metrics := mocks.NewMockMetricsInterface(ctrl)
		metrics.EXPECT().ObserveGitLockWaitDuration(validTask.App, gomock.Any()).Times(1)
		metrics.EXPECT().ObserveGitWritebackDuration(validTask.App, gomock.Any()).Times(1)

		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", metrics, nil)

		err := updater.UpdateIfNeeded(makeApp(true), validTask)
		assert.NoError(t, err)
		assert.True(t, locker.called)
	})

	t.Run("skipsMetricsWhenLockNeverAcquired", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		// Lock acquisition fails before the closure runs, so neither duration is recorded.
		metrics := mocks.NewMockMetricsInterface(ctrl)

		locker := &spyLocker{err: errors.New("lock failed")}
		updater := NewGitUpdater(locker, "/tmp/cache", metrics, nil)

		err := updater.UpdateIfNeeded(makeApp(true), validTask)
		assert.EqualError(t, err, "lock failed")
	})

	t.Run("observesDurationsEvenWhenWritebackFails", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		// The write-back timer is deferred so a failed (and typically slow, retried)
		// write-back — the tail-latency case the histogram exists to surface — is still
		// measured once the lock is acquired.
		metrics := mocks.NewMockMetricsInterface(ctrl)
		metrics.EXPECT().ObserveGitLockWaitDuration(validTask.App, gomock.Any()).Times(1)
		metrics.EXPECT().ObserveGitWritebackDuration(validTask.App, gomock.Any()).Times(1)

		locker := &spyLocker{}
		updater := NewGitUpdater(locker, "/tmp/cache", metrics, nil)
		app := makeApp(true)
		app.Metadata.Annotations["argo-watcher/managed-images"] = "broken"

		err := updater.UpdateIfNeeded(app, validTask)
		assert.Error(t, err)
		assert.True(t, locker.called)
	})

	t.Run("routesThroughBatcherWhenEnabled", func(t *testing.T) {
		// With a batcher configured, UpdateIfNeeded must enqueue the request and
		// return that app's individual outcome — not take the per-repo lock itself.
		locker := &spyLocker{}
		batcher := NewBatcher(locker, "/tmp/cache", 20, nil)

		var captured *batchWriteRequest
		wantErr := errors.New("batched write-back failed")
		batcher.flushFn = func(batch []*batchWriteRequest) {
			for _, req := range batch {
				captured = req
				req.resultCh <- wantErr
			}
		}

		updater := NewGitUpdater(locker, "/tmp/cache", nil, batcher)
		err := updater.UpdateIfNeeded(makeApp(true), validTask)

		assert.ErrorIs(t, err, wantErr, "batch outcome must propagate to the caller")
		require.NotNil(t, captured, "request must reach the batcher")
		assert.Equal(t, validTask.Id, captured.task.Id)
		assert.False(t, locker.called, "batch mode must not take the per-repo lock directly")
	})

	t.Run("batcherSuccessReturnsNil", func(t *testing.T) {
		locker := &spyLocker{}
		batcher := NewBatcher(locker, "/tmp/cache", 20, nil)
		batcher.flushFn = func(batch []*batchWriteRequest) {
			for _, req := range batch {
				req.resultCh <- nil
			}
		}

		updater := NewGitUpdater(locker, "/tmp/cache", nil, batcher)
		assert.NoError(t, updater.UpdateIfNeeded(makeApp(true), validTask))
	})
}

func TestGitUpdaterUpdateGitRepo(t *testing.T) {
	task := models.Task{
		Id: "task-id",
		Images: []models.Image{
			{Image: "example.com/app", Tag: "v1"},
		},
	}
	repo := &models.GitopsRepo{Path: "some/path"}

	t.Run("returnsNilWhenNoOverrides", func(t *testing.T) {
		updater := NewGitUpdater(lock.NewInMemoryLocker(), "/tmp/cache", nil, nil)
		app := &models.Application{}
		app.Metadata.Annotations = map[string]string{"argo-watcher/managed": "true"}

		err := updater.updateGitRepo(app, &task, repo)
		assert.NoError(t, err)
	})

	t.Run("propagatesOverrideError", func(t *testing.T) {
		updater := NewGitUpdater(lock.NewInMemoryLocker(), "/tmp/cache", nil, nil)
		app := &models.Application{}
		app.Metadata.Annotations = map[string]string{
			"argo-watcher/managed":        "true",
			"argo-watcher/managed-images": "invalid",
		}

		err := updater.updateGitRepo(app, &task, repo)
		assert.Error(t, err)
	})
}

func TestArgoStatusUpdaterInitWebhook(t *testing.T) {
	locker := lock.NewInMemoryLocker()

	t.Run("handlesNilConfig", func(t *testing.T) {
		updater := &ArgoStatusUpdater{}
		require.NoError(t, updater.Init(Argo{}, ArgoStatusUpdaterConfig{
			RetryAttempts: 1,
			RetryDelay:    time.Second,
			Locker:        locker,
		}))
	})

	t.Run("returnsErrorOnWebhookSetupFailure", func(t *testing.T) {
		updater := &ArgoStatusUpdater{}
		cfg := &config.WebhookConfig{
			Enabled: true,
			Url:     "http://example.com",
		}

		err := updater.Init(Argo{}, ArgoStatusUpdaterConfig{
			RetryAttempts: 1,
			RetryDelay:    time.Second,
			WebhookConfig: cfg,
			Locker:        locker,
		})
		assert.Error(t, err)
	})

	t.Run("deliversWithTheNotificationClient", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.Handle("/old", http.RedirectHandler("/new", http.StatusFound))
		mux.HandleFunc("/new", func(http.ResponseWriter, *http.Request) {
			t.Error("the redirect was followed without the notification")
		})
		server := httptest.NewServer(mux)
		defer server.Close()
		updater := &ArgoStatusUpdater{}
		require.NoError(t, updater.Init(Argo{}, ArgoStatusUpdaterConfig{
			WebhookConfig: &config.WebhookConfig{
				Enabled:              true,
				Url:                  server.URL + "/old",
				ContentType:          "application/json",
				AllowedResponseCodes: []int{http.StatusOK},
				Format:               `{"app":"{{.App}}"}`,
			},
			Locker: locker,
		}))

		assert.ErrorContains(t, updater.notifier.Send(models.Task{App: "app"}), "302")
	})

	t.Run("configuresNotifierWhenWebhookEnabled", func(t *testing.T) {
		updater := &ArgoStatusUpdater{}
		cfg := &config.WebhookConfig{
			Enabled:              true,
			Url:                  "http://example.com",
			ContentType:          "application/json",
			AuthorizationHeader:  "Authorization",
			Token:                "token",
			AllowedResponseCodes: []int{http.StatusOK},
			Format:               `{"app":"{{.App}}"}`,
		}

		err := updater.Init(Argo{}, ArgoStatusUpdaterConfig{
			RetryAttempts: 1,
			RetryDelay:    time.Second,
			WebhookConfig: cfg,
			Locker:        locker,
		})
		require.NoError(t, err)
		require.NotNil(t, updater.notifier)
	})

	t.Run("configuresNotifierWhenMattermostEnabled", func(t *testing.T) {
		updater := &ArgoStatusUpdater{}
		cfg := &config.MattermostConfig{
			Enabled:   true,
			Url:       "http://mattermost.example.com",
			Token:     "token",
			ChannelId: "channel123",
			Format:    `{{.App}}: {{.Status}}`,
		}

		err := updater.Init(Argo{}, ArgoStatusUpdaterConfig{
			RetryAttempts:    1,
			RetryDelay:       time.Second,
			MattermostConfig: cfg,
			Locker:           locker,
		})
		require.NoError(t, err)
		require.NotNil(t, updater.notifier)
	})

	t.Run("returnsErrorOnMattermostSetupFailure", func(t *testing.T) {
		updater := &ArgoStatusUpdater{}
		cfg := &config.MattermostConfig{
			Enabled: true,
			Url:     "http://mattermost.example.com",
		}

		err := updater.Init(Argo{}, ArgoStatusUpdaterConfig{
			RetryAttempts:    1,
			RetryDelay:       time.Second,
			MattermostConfig: cfg,
			Locker:           locker,
		})
		assert.Error(t, err)
	})

	t.Run("returnsErrorWhenLockerMissing", func(t *testing.T) {
		updater := &ArgoStatusUpdater{}
		err := updater.Init(Argo{}, ArgoStatusUpdaterConfig{
			RetryAttempts: 1,
			RetryDelay:    time.Second,
		})
		assert.EqualError(t, err, "locker cannot be nil")
	})
}

func TestArgoStatusUpdaterWaitForApplicationDeploymentErrors(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	api := newArgoApiMock(ctrl)

	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)
	locker := lock.NewInMemoryLocker()

	argo := &Argo{}
	argo.Init(state, api, metrics)
	state.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

	cfg := newUpdaterTestConfig(locker)
	cfg.RegistryProxyURL = ""
	cfg.RepoCachePath = "/tmp/cache"
	cfg.WebhookConfig = nil
	updater := initTestUpdater(t, cfg, argo)

	task := models.Task{App: "demo", Validated: true}

	t.Run("failsWhenFetchFails", func(t *testing.T) {
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, errors.New("network")).Times(1)
		_, _, confirmed, err := updater.waitForApplicationDeployment(task, neverLost)
		assert.Error(t, err)
		assert.False(t, confirmed)
	})

	t.Run("failsWhenApplicationNil", func(t *testing.T) {
		metrics.EXPECT().InitDeploymentOutcomes(task.App).Times(1)
		metrics.EXPECT().BeginAppRollout(task.App).Times(1)
		metrics.EXPECT().EndAppRollout(task.App).Times(1)
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, nil).Times(1)
		_, _, confirmed, err := updater.waitForApplicationDeployment(task, neverLost)
		assert.Error(t, err)
		assert.True(t, confirmed)
	})

	t.Run("failsWhenGitUpdateFails", func(t *testing.T) {
		app := &models.Application{}
		app.Metadata.Annotations = map[string]string{"argo-watcher/managed": "true"}
		app.Spec.Source.RepoURL = ""
		metrics.EXPECT().InitDeploymentOutcomes(task.App).Times(1)
		metrics.EXPECT().BeginAppRollout(task.App).Times(1)
		metrics.EXPECT().EndAppRollout(task.App).Times(1)
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(app, nil).Times(1)

		_, _, confirmed, err := updater.waitForApplicationDeployment(task, neverLost)
		assert.Error(t, err)
		assert.True(t, confirmed)
	})
}

// TestArgoStatusUpdaterFailureDurationExcludesSetup pins what "after waiting ..." means: the time
// the rollout was polled, not the time the deployment took. The initial fetch, the status write and
// the git write-back all precede the polling loop, so counting them would tell a user a rollout
// that failed on its first poll had waited out a slow write-back instead.
func TestArgoStatusUpdaterFailureDurationExcludesSetup(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	api := newArgoApiMock(ctrl)
	metrics := mocks.NewMockMetricsInterface(ctrl)
	state := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(state, api, metrics)
	state.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

	cfg := newUpdaterTestConfig(lock.NewInMemoryLocker())
	cfg.WebhookConfig = nil
	updater := initTestUpdater(t, cfg, argo)

	task := models.Task{Id: "task-id", App: "demo", Images: []models.Image{{Image: "example.com/app", Tag: "v2"}}}

	application := &models.Application{}
	application.Status.Summary.Images = []string{"test-registry/example.com/app:v2"}
	application.Status.Sync.Status = "OutOfSync"
	application.Status.OperationState.Phase = "Succeeded"
	application.Status.OperationState.Message = "successfully synced (all tasks run)"

	// The pre-loop fetch is the one slow step; every poll after it returns at once, so a duration
	// that counts the setup crosses a second while the polling itself does not.
	setupDelay := 1200 * time.Millisecond
	firstFetch := api.EXPECT().
		GetApplication(gomock.Any(), task.App, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ bool) (*models.Application, error) {
			time.Sleep(setupDelay)
			return application, nil
		})
	api.EXPECT().
		GetApplication(gomock.Any(), task.App, gomock.Any()).
		Return(application, nil).
		AnyTimes().
		After(firstFetch)

	var capturedReason string
	metrics.EXPECT().AddInProgressTask()
	metrics.EXPECT().InitDeploymentOutcomes(task.App)
	metrics.EXPECT().BeginAppRollout(task.App)
	metrics.EXPECT().EndAppRollout(task.App)
	metrics.EXPECT().AddDeploymentOutcome(task.App, models.StatusFailedMessage)
	metrics.EXPECT().RemoveInProgressTask()
	metrics.EXPECT().AddFailedDeployment(task.App)
	state.EXPECT().
		SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).
		DoAndReturn(func(_ string, _ string, reason string) error {
			capturedReason = reason
			return nil
		})

	updater.WaitForRollout(task, false, neverDraining)

	assert.Equal(t,
		"Deployment failed: ArgoCD reports sync status OutOfSync.\n\n"+
			"Last sync operation: Succeeded, message: \"successfully synced (all tasks run)\"",
		capturedReason,
		"the reported wait must exclude the %s spent before the polling loop", setupDelay)
}

func TestDeploymentMonitorWaitRollout(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	api := newArgoApiMock(ctrl)

	monitor := NewDeploymentMonitor(
		Argo{api: api, State: notSupersededState(ctrl)},
		"",
		[]retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)},
		false,
		time.Millisecond,
	)
	task := models.Task{App: "demo"}

	t.Run("handlesFireAndForget", func(t *testing.T) {
		app := &models.Application{}
		app.Metadata.Annotations = map[string]string{"argo-watcher/fire-and-forget": "true"}
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(app, nil).Times(1)

		received, _, err := monitor.WaitRollout(task, neverLost)
		require.NoError(t, err)
		assert.Equal(t, app, received)
	})

	t.Run("wrapsApplicationFetchErrors", func(t *testing.T) {
		errNotFound := fmt.Errorf("applications.argoproj.io %q not found", task.App)
		api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, errNotFound).Times(1)

		_, _, err := monitor.WaitRollout(task, neverLost)
		require.Error(t, err)
		assert.Contains(t, err.Error(), errNotFound.Error())
	})
}

// TestDeploymentMonitorWaitRolloutRespectsDeadline verifies that WaitRollout stops at its
// wall-clock deadline instead of exhausting the full attempt budget when the ArgoCD API
// responds slowly. This is the regression guard for issue #304: with the attempt budget alone,
// slow polls would let a rollout run far past its configured timeout.
func TestDeploymentMonitorWaitRolloutRespectsDeadline(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	api := newArgoApiMock(ctrl)

	monitor := NewDeploymentMonitor(
		Argo{api: api, State: notSupersededState(ctrl)},
		"",
		[]retry.Option{retry.DelayType(retry.FixedDelay), retry.LastErrorOnly(true)},
		false,
		time.Millisecond,
	)

	// Timeout 20 with a ~1s-rounded step yields 21 attempts and a 21ms deadline. Each poll sleeps
	// far longer than the deadline, so the loop must abort after the first poll, not after 21.
	task := models.Task{Id: "test-id", App: "demo", Timeout: 20}

	// A perpetually non-final application keeps checkRolloutStatus returning the force-retry sentinel.
	app := &models.Application{}
	app.Status.Sync.Status = "OutOfSync"
	app.Status.Health.Status = "Progressing"

	api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ bool) (*models.Application, error) {
			time.Sleep(40 * time.Millisecond)
			return app, nil
		}).MinTimes(1).MaxTimes(3)

	start := time.Now()
	received, _, err := monitor.WaitRollout(task, neverLost)
	elapsed := time.Since(start)

	require.NoError(t, err, "deadline expiry while polling must be swallowed so the caller reports the real status")
	assert.Equal(t, app, received)
	assert.Less(t, elapsed, 300*time.Millisecond, "loop must honor the wall-clock deadline, not run all 21 attempts")
}

// TestDeploymentMonitorWaitRolloutReportsLastGoodStatusOnDeadline verifies that when the deadline
// fires while a poll is in flight (the realistic slow-ArgoCD case for issue #304), WaitRollout still
// returns the last successfully-fetched application — so ProcessDeploymentResult reports the real
// rollout status rather than a raw "context deadline exceeded" error.
func TestDeploymentMonitorWaitRolloutReportsLastGoodStatusOnDeadline(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	api := newArgoApiMock(ctrl)

	monitor := NewDeploymentMonitor(
		Argo{api: api, State: notSupersededState(ctrl)},
		"",
		[]retry.Option{retry.DelayType(retry.FixedDelay), retry.LastErrorOnly(true)},
		false,
		time.Millisecond,
	)
	task := models.Task{Id: "test-id", App: "demo", Timeout: 1}

	goodApp := &models.Application{}
	goodApp.Status.Sync.Status = "OutOfSync"
	goodApp.Status.Health.Status = "Progressing"

	firstDone := false
	api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).DoAndReturn(
		func(ctx context.Context, _ string, _ bool) (*models.Application, error) {
			if !firstDone {
				firstDone = true
				return goodApp, nil
			}
			// Subsequent poll is still in flight when the deadline fires: it is cancelled and
			// returns a nil application, exactly as the real HTTP layer would.
			<-ctx.Done()
			return nil, ctx.Err()
		}).MinTimes(2).MaxTimes(3)

	received, _, err := monitor.WaitRollout(task, neverLost)
	require.NoError(t, err)
	assert.Equal(t, goodApp, received, "should report the last successfully-fetched application, not nil")
}

// TestDeploymentMonitorWaitRolloutSurfacesErrorWhenNoFetchSucceeds verifies that when ArgoCD is
// unreachable for the entire window, WaitRollout surfaces the underlying fetch error (not a swallowed
// nil) so the caller can classify it — e.g. "connect: connection refused" -> aborted.
func TestDeploymentMonitorWaitRolloutSurfacesErrorWhenNoFetchSucceeds(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	api := newArgoApiMock(ctrl)

	monitor := NewDeploymentMonitor(
		Argo{api: api, State: notSupersededState(ctrl)},
		"",
		[]retry.Option{retry.DelayType(retry.FixedDelay), retry.LastErrorOnly(true)},
		false,
		time.Millisecond,
	)
	task := models.Task{Id: "test-id", App: "demo", Timeout: 1}

	unavailableErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
	api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
		Return(nil, unavailableErr).MinTimes(1)

	received, _, err := monitor.WaitRollout(task, neverLost)
	require.Error(t, err)
	assert.Nil(t, received)
	assert.ErrorIs(t, err, unavailableErr,
		"the underlying cause must survive so determineFailureStatus can classify it")
}

// TestDeploymentMonitorWaitRolloutSurfacesArgoAPIError verifies that a 5xx
// *ArgoAPIError survives WaitRollout's error wrapping intact, so errors.As can
// still recover the status code downstream and classify the outage as aborted.
func TestDeploymentMonitorWaitRolloutSurfacesArgoAPIError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	api := newArgoApiMock(ctrl)

	monitor := NewDeploymentMonitor(
		Argo{api: api, State: notSupersededState(ctrl)},
		"",
		[]retry.Option{retry.DelayType(retry.FixedDelay), retry.LastErrorOnly(true)},
		false,
		time.Millisecond,
	)
	task := models.Task{Id: "test-id", App: "demo", Timeout: 1}

	apiErr := &ArgoAPIError{StatusCode: http.StatusServiceUnavailable, Message: "upstream unavailable"}
	api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
		Return(nil, apiErr).MinTimes(1)

	received, _, err := monitor.WaitRollout(task, neverLost)
	require.Error(t, err)
	assert.Nil(t, received)

	var got *ArgoAPIError
	require.ErrorAs(t, err, &got, "the *ArgoAPIError must survive wrapping for downstream classification")
	assert.Equal(t, http.StatusServiceUnavailable, got.StatusCode)
	assert.Equal(t, models.StatusAborted, determineFailureStatus(task, err))
}

// TestArgoStatusUpdaterStopsWhenSuperseded verifies that once a newer deployment
// has marked the task "cancelled" in the shared state, the poll loop stops before
// making any ArgoCD call and does not overwrite the cancelled status. Because the
// signal travels through the shared state, this is exactly how cross-replica
// supersession works in an HA setup.
func TestArgoStatusUpdaterStopsWhenSuperseded(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)

	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)
	capture := &capturingStrategy{}
	updater.notifier = notifications.NewNotifier(capture)

	task := models.Task{
		Id:      "old-id",
		App:     "test-app",
		Timeout: 15,
		Images:  []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
	}

	// The task is already cancelled in the shared state (a newer deployment, maybe
	// on another replica, set it). The poller must observe this and stop.
	stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusCancelledMessage}, nil).AnyTimes()

	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().RemoveInProgressTask()
	// No ArgoCD call and no status write: the poller bails immediately, leaving the
	// "cancelled" status the newer deployment already wrote untouched. Any
	// GetApplication or SetTaskStatus call would be unexpected and fail the test.

	updater.WaitForRollout(task, false, neverDraining)

	require.NotEmpty(t, capture.sent)
	assert.Equal(t, models.StatusCancelledMessage, capture.sent[len(capture.sent)-1].Status)
}

// TestArgoStatusUpdaterStopsMidPollWhenSuperseded verifies that a task cancelled
// while a rollout is already polling is detected on the next poll iteration: the
// loop stops and the terminal status is not overwritten.
func TestArgoStatusUpdaterStopsMidPollWhenSuperseded(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)

	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)

	task := models.Task{
		Id:      "old-id",
		App:     "test-app",
		Timeout: 15,
		Images:  []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
	}

	// Not-final app so the loop would keep polling if not cancelled.
	application := models.Application{}
	application.Status.Summary.Images = []string{"test-registry/ghcr.io/shini4i/argo-watcher:dev"}
	application.Status.Sync.Status = "OutOfSync"
	application.Status.Health.Status = "Progressing"
	apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).AnyTimes()

	// First status read (initial supersession check) reports in-progress; the next
	// read — at the top of the first poll iteration — reports cancelled.
	gomock.InOrder(
		stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusInProgressMessage}, nil),
		stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusCancelledMessage}, nil).AnyTimes(),
	)

	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
	metricsMock.EXPECT().BeginAppRollout(task.App)
	metricsMock.EXPECT().EndAppRollout(task.App)
	metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusCancelledMessage)
	metricsMock.EXPECT().RemoveInProgressTask()
	// No SetTaskStatus and no failed-deployment metric: a superseded rollout is not
	// a failure and its status must not be overwritten.

	updater.WaitForRollout(task, false, neverDraining)
}

// TestArgoStatusUpdaterAppDisappearsMidRollout is the regression guard for issue #387:
// the application exists at the initial check, then disappears (is deleted from ArgoCD)
// while the rollout is still being polled. The rollout must not crash the process — it
// runs in a goroutine, so a panic here would take down the whole server — and must abort
// the task with a terminal "app not found" status instead of retrying indefinitely.
func TestArgoStatusUpdaterAppDisappearsMidRollout(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)

	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)
	stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)

	task := models.Task{
		Id:        "test-id",
		App:       "test-app",
		Timeout:   15,
		Images:    []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
		Validated: true,
	}

	// Not-final app so the loop keeps polling past the initial check.
	inProgress := models.Application{}
	inProgress.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
	inProgress.Status.Sync.Status = "Synced"
	inProgress.Status.Health.Status = "Progressing"

	notFound := fmt.Errorf("applications.argoproj.io %q not found", task.App)

	gomock.InOrder(
		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&inProgress, nil).Times(2),
		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(nil, notFound).MinTimes(1),
	)

	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
	metricsMock.EXPECT().BeginAppRollout(task.App)
	metricsMock.EXPECT().EndAppRollout(task.App)
	metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusAppNotFoundMessage)
	metricsMock.EXPECT().RemoveInProgressTask()
	metricsMock.EXPECT().AddFailedDeployment(task.App)
	stateMock.EXPECT().SetTaskStatus(
		task.Id,
		models.StatusAppNotFoundMessage,
		fmt.Sprintf(ArgoAPIErrorTemplate, notFound.Error()),
	)

	updater.WaitForRollout(task, false, neverDraining)
}

// TestArgoStatusUpdaterProceedsWhenStatusReadFails verifies that a transient
// failure to read the task status (the supersession check) does not abort an
// otherwise healthy rollout: taskSuperseded returns false on a read error, so the
// deployment proceeds to its normal terminal result.
func TestArgoStatusUpdaterProceedsWhenStatusReadFails(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)

	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)

	task := models.Task{
		Id:        "test-id",
		App:       "test-app",
		Timeout:   15,
		Images:    []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
		Validated: true,
	}

	application := models.Application{}
	application.Status.Summary.Images = []string{"test-registry/ghcr.io/shini4i/argo-watcher:dev"}
	application.Status.Sync.Status = "Synced"
	application.Status.Health.Status = "Healthy"

	stateMock.EXPECT().GetTask(task.Id).Return(nil, errors.New("db unavailable")).AnyTimes()
	apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).MinTimes(1)
	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
	metricsMock.EXPECT().BeginAppRollout(task.App)
	metricsMock.EXPECT().EndAppRollout(task.App)
	metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusDeployedMessage)
	metricsMock.EXPECT().ResetFailedDeployment(task.App)
	metricsMock.EXPECT().ObserveDeploymentDuration(task.App, gomock.Any())
	metricsMock.EXPECT().RemoveInProgressTask()
	stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "")

	updater.WaitForRollout(task, false, neverDraining)
}

func TestHandleApplicationFetchError(t *testing.T) {
	task := models.Task{App: "demo"}
	t.Run("returnsUnrecoverableForNotFound", func(t *testing.T) {
		err := handleApplicationFetchError(task, fmt.Errorf("applications.argoproj.io %q not found", task.App))
		assert.False(t, retry.IsRecoverable(err))
	})

	t.Run("returnsUnrecoverableForSchemeDowngrade", func(t *testing.T) {
		redirectErr := &url.Error{Op: "Get", URL: "https://argocd.example", Err: fmt.Errorf("%w: test", helpers.ErrInsecureRedirect)}
		err := handleApplicationFetchError(task, redirectErr)
		assert.False(t, retry.IsRecoverable(err))
		assert.ErrorIs(t, err, helpers.ErrInsecureRedirect)
	})

	t.Run("returnsOriginalErrorForOthers", func(t *testing.T) {
		errOrig := errors.New("boom")
		err := handleApplicationFetchError(task, errOrig)
		assert.True(t, retry.IsRecoverable(err))
	})
}

func TestCheckRolloutStatus(t *testing.T) {
	task := models.Task{
		Id: "task-id",
		Images: []models.Image{
			{Image: "example.com/app", Tag: "v1"},
		},
		SavedAppStatus: models.SavedAppStatus{
			ImagesHash: []byte("hash"),
		},
	}

	app := &models.Application{}
	app.Status.Summary.Images = []string{"example.com/app:v1"}
	app.Status.Sync.Status = "Synced"
	app.Status.Health.Status = "Healthy"

	t.Run("returnsNilOnSuccess", func(t *testing.T) {
		err := checkRolloutStatus(task, app, rolloutStatus(app, task.ListImages(), "", false))
		assert.NoError(t, err)
	})

	t.Run("returnsForceRetryOnPending", func(t *testing.T) {
		pending := *app
		pending.Status.Health.Status = "Progressing"
		err := checkRolloutStatus(task, &pending, rolloutStatus(&pending, task.ListImages(), "", false))
		require.Error(t, err)
		assert.True(t, retry.IsRecoverable(err))
	})

	t.Run("returnsUnrecoverableWhenDegradedWithDifferentHash", func(t *testing.T) {
		degraded := *app
		degraded.Status.Health.Status = "Degraded"
		degraded.Status.Sync.Status = "Synced"
		degraded.Status.Summary.Images = []string{"example.com/app:v1", "example.com/app:v2"}
		taskCopy := task
		taskCopy.SavedAppStatus.ImagesHash = helpers.GenerateHash("example.com/app:v1")

		err := checkRolloutStatus(taskCopy, &degraded, rolloutStatus(&degraded, taskCopy.ListImages(), "", false))
		require.Error(t, err)
		assert.False(t, retry.IsRecoverable(err))
		// The sentinel identity is load-bearing: WaitRollout keys on it to report the degraded
		// rollout with full diagnostics instead of routing it through the API-failure path.
		assert.ErrorIs(t, err, errAppDegraded)
	})

	t.Run("returnsForceRetryWhenDegradedWithSameHash", func(t *testing.T) {
		degraded := *app
		degraded.Status.Health.Status = "Degraded"
		degraded.Status.Sync.Status = "Synced"
		degraded.Status.Summary.Images = []string{"example.com/app:v1", "example.com/app:v2"}
		hash := helpers.GenerateHash(strings.Join(degraded.Status.Summary.Images, ","))
		taskCopy := task
		taskCopy.SavedAppStatus.ImagesHash = hash

		err := checkRolloutStatus(taskCopy, &degraded, rolloutStatus(&degraded, taskCopy.ListImages(), "", false))
		require.Error(t, err)
		assert.True(t, retry.IsRecoverable(err))
	})
}

func TestSendNotification(t *testing.T) {
	task := models.Task{Id: "task-id"}

	t.Run("returnsImmediatelyWhenNotifierNil", func(t *testing.T) {
		sendNotification(task, nil)
	})

	t.Run("logsErrorsWhenStrategyFails", func(t *testing.T) {
		notifier := notifications.NewNotifier(failingStrategy{err: errors.New("boom")})
		sendNotification(task, notifier)
	})
}

func TestArgoStatusUpdater_processDeploymentResult(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)

	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)
	mockLocker := lock.NewInMemoryLocker()

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)
	stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

	updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

	t.Run("processDeploymentResult - success", func(t *testing.T) {
		task := models.Task{
			Id:  "test-id",
			App: "test-app",
			Images: []models.Image{
				{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"},
			},
		}
		app := &models.Application{}
		app.Status.Summary.Images = []string{"test-registry/ghcr.io/shini4i/argo-watcher:dev"}
		app.Status.Sync.Status = "Synced"
		app.Status.Health.Status = "Healthy"

		metricsMock.EXPECT().ResetFailedDeployment(task.App)
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "")

		updater.monitor.ProcessDeploymentResult(&task, app, 0, claimNeverLost)
		assert.Equal(t, models.StatusDeployedMessage, task.Status)
	})

	t.Run("processDeploymentResult - fire and forget", func(t *testing.T) {
		task := models.Task{Id: "test-id", App: "test-app"}
		app := &models.Application{}
		app.Metadata.Annotations = map[string]string{"argo-watcher/fire-and-forget": "true"}
		app.Status.Sync.Status = "Synced"
		app.Status.Health.Status = "Healthy"

		metricsMock.EXPECT().ResetFailedDeployment(task.App)
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "")

		updater.monitor.ProcessDeploymentResult(&task, app, 0, claimNeverLost)
		assert.Equal(t, models.StatusDeployedMessage, task.Status)
	})

	t.Run("processDeploymentResult - fire and forget overrides failure", func(t *testing.T) {
		task := models.Task{
			Id:  "test-id",
			App: "test-app",
			Images: []models.Image{
				{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"},
			},
		}
		app := &models.Application{}
		app.Metadata.Annotations = map[string]string{"argo-watcher/fire-and-forget": "true"}
		app.Status.Summary.Images = []string{"another-registry/image:v1"}

		metricsMock.EXPECT().ResetFailedDeployment(task.App)
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "")

		updater.monitor.ProcessDeploymentResult(&task, app, 0, claimNeverLost)
		assert.Equal(t, models.StatusDeployedMessage, task.Status)
	})

	t.Run("processDeploymentResult - failure", func(t *testing.T) {
		task := models.Task{Id: "test-id", App: "test-app"}
		app := &models.Application{}
		// forcing failure by ignoring 'test-registry' mismatch or any condition
		app.Status.Summary.Images = []string{"another-registry/ghcr.io/shini4i/argo-watcher:dev"}

		metricsMock.EXPECT().AddFailedDeployment(task.App)
		stateMock.EXPECT().SetTaskStatus(gomock.Any(), models.StatusFailedMessage, gomock.Any())

		updater.monitor.ProcessDeploymentResult(&task, app, 0, claimNeverLost)
		assert.Equal(t, models.StatusFailedMessage, task.Status)
	})
}

func TestArgoStatusUpdater_handleArgoAPIFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)

	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)
	mockLocker := lock.NewInMemoryLocker()

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)
	stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

	updater := initTestUpdater(t, newUpdaterTestConfig(mockLocker), argo)

	t.Run("handleArgoAPIFailure - generic error", func(t *testing.T) {
		task := models.Task{Id: "test-id", App: "test-app", Validated: true}
		err := fmt.Errorf("some generic error")

		metricsMock.EXPECT().AddFailedDeployment(task.App)
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any())

		updater.monitor.HandleArgoAPIFailure(&task, err, true, claimNeverLost)

		// The resolved terminal status must be reflected back onto the task so the
		// result notification does not report a stale "in progress" for a failure.
		assert.Equal(t, models.StatusFailedMessage, task.Status)
	})

	t.Run("handleArgoAPIFailure - an unconfirmed application does not name the app", func(t *testing.T) {
		// This path runs before ArgoCD confirms the app exists, and is the one an
		// app name that never existed reaches. Labelling it would let an
		// uncredentialed caller mint a permanent series per submission.
		task := models.Task{Id: "test-id", App: "attacker-controlled-name"}
		err := fmt.Errorf("applications.argoproj.io \"attacker-controlled-name\" not found")

		metricsMock.EXPECT().AddUnconfirmedFailure()
		stateMock.EXPECT().SetTaskStatus(task.Id, gomock.Any(), gomock.Any())

		updater.monitor.HandleArgoAPIFailure(&task, err, false, claimNeverLost)
	})
}

func TestDeploymentMonitor_configureRetryOptions(t *testing.T) {
	countAttempts := func(options []retry.Option) int {
		attempts := 0
		options = append(options, retry.Delay(0))
		_ = retry.New(options...).Do(func() error {
			attempts++
			return fmt.Errorf("retry")
		})
		return attempts
	}

	testCases := []struct {
		name             string
		timeout          int
		retryDelay       time.Duration
		expectedAttempts int
	}{
		{
			name:             "nonPositiveTimeoutUsesMinimumAttempts",
			timeout:          0,
			retryDelay:       ArgoSyncRetryDelay,
			expectedAttempts: 15,
		},
		{
			name:             "negativeTimeoutUsesMinimumAttempts",
			timeout:          -5,
			retryDelay:       ArgoSyncRetryDelay,
			expectedAttempts: 15,
		},
		{
			name:             "positiveTimeoutLessThanWindow",
			timeout:          10,
			retryDelay:       ArgoSyncRetryDelay,
			expectedAttempts: 1,
		},
		{
			name:             "positiveTimeoutExactMultiple",
			timeout:          30,
			retryDelay:       ArgoSyncRetryDelay,
			expectedAttempts: 3,
		},
		{
			name:             "positiveTimeoutWithRemainderRoundsUp",
			timeout:          46,
			retryDelay:       ArgoSyncRetryDelay,
			expectedAttempts: 4,
		},
		{
			name:             "positiveTimeoutCustomRetryDelay",
			timeout:          25,
			retryDelay:       5 * time.Second,
			expectedAttempts: 6,
		},
		{
			name:             "zeroRetryDelayFallsBackToDefaultWindow",
			timeout:          30,
			retryDelay:       0,
			expectedAttempts: 3,
		},
		{
			name:             "negativeRetryDelayFallsBackToDefaultWindow",
			timeout:          30,
			retryDelay:       -1 * time.Second,
			expectedAttempts: 3,
		},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			monitor := NewDeploymentMonitor(
				Argo{},
				"",
				[]retry.Option{
					retry.DelayType(retry.FixedDelay),
					retry.Delay(0),
				},
				false,
				tc.retryDelay,
			)
			options, deadline := monitor.configureRetryOptions(models.Task{Id: "test-id", Timeout: tc.timeout})
			attempts := countAttempts(options)
			assert.Equal(t, tc.expectedAttempts, attempts)

			// The deadline must match attempts*delay so the wall-clock cap and the attempt cap
			// describe the same budget (delay falls back to ArgoSyncRetryDelay when non-positive).
			delay := tc.retryDelay
			if delay <= 0 {
				delay = ArgoSyncRetryDelay
			}
			assert.Equal(t, time.Duration(tc.expectedAttempts)*delay, deadline)
		})
	}

	t.Run("usesDefaultAttemptsWhenSet", func(t *testing.T) {
		monitor := NewDeploymentMonitor(
			Argo{},
			"",
			[]retry.Option{
				retry.DelayType(retry.FixedDelay),
				retry.Delay(0),
			},
			false,
			ArgoSyncRetryDelay,
		)
		monitor.defaultAttempts = 5

		options, deadline := monitor.configureRetryOptions(models.Task{Id: "test-id", Timeout: 0})
		attempts := countAttempts(options)
		assert.Equal(t, 5, attempts, "Should use the configured defaultAttempts when timeout is zero")
		assert.Equal(t, 5*ArgoSyncRetryDelay, deadline, "Default-attempts deadline should be attempts*delay")
	})
}

// TestDeploymentMonitor_configureRetryOptionsLogging pins the log severity for a missing
// versus a malformed per-task timeout. Omitting "timeout" is the common case for clients
// that never set TASK_TIMEOUT, so it must stay at debug; a negative value is a bad request
// and has to be visible at warn level.
func TestDeploymentMonitor_configureRetryOptionsLogging(t *testing.T) {
	newMonitor := func() *DeploymentMonitor {
		monitor := NewDeploymentMonitor(
			Argo{},
			"",
			[]retry.Option{retry.DelayType(retry.FixedDelay), retry.Delay(0)},
			false,
			ArgoSyncRetryDelay,
		)
		monitor.defaultAttempts = 61
		return monitor
	}

	t.Run("missingTimeoutLogsAtDebug", func(t *testing.T) {
		logs := captureDebugLogs(t)

		newMonitor().configureRetryOptions(models.Task{Id: "test-id", Timeout: 0})

		record := findLogRecord(t, logs, "No per-task timeout override, using the instance default")
		assert.Equal(t, "DEBUG", record["level"])
		assert.Equal(t, float64(61), record["attempts"], "the substituted budget must be visible")
		assert.Equal(t, "test-id", record["id"])
		assert.NotContains(t, logs.String(), "Ignoring negative task timeout")
	})

	t.Run("negativeTimeoutLogsAtWarn", func(t *testing.T) {
		logs := captureDebugLogs(t)

		newMonitor().configureRetryOptions(models.Task{Id: "test-id", Timeout: -5})

		record := findLogRecord(t, logs, "Ignoring negative task timeout, falling back to the instance default")
		assert.Equal(t, "WARN", record["level"])
		assert.Equal(t, float64(-5), record["timeout_seconds"], "the rejected value must be named")
		assert.Equal(t, float64(61), record["attempts"])
		assert.Equal(t, "test-id", record["id"], "the warning is only actionable with the task id")
	})

	// A timeout that is set must keep taking the override path at debug: mis-scoping the
	// new condition would warn on every normal deployment while leaving the attempt math
	// — and therefore every other test here — untouched.
	t.Run("positiveTimeoutLogsOverrideAtDebug", func(t *testing.T) {
		logs := captureDebugLogs(t)

		newMonitor().configureRetryOptions(models.Task{Id: "test-id", Timeout: 30})

		record := findLogRecord(t, logs, "Overriding task timeout")
		assert.Equal(t, "DEBUG", record["level"])
		assert.Equal(t, float64(30), record["timeout_seconds"])
		assert.NotContains(t, logs.String(), "Ignoring negative task timeout")
		assert.NotContains(t, logs.String(), "No per-task timeout override")
	})
}

// findLogRecord returns the captured JSON log record whose "msg" equals want, failing the
// test when none matches. Matching per record keeps a level assertion tied to the message
// it describes, rather than to whatever else shared the global logger during the test.
func findLogRecord(t *testing.T, logs *logBuffer, want string) map[string]any {
	t.Helper()

	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record), "captured log line is not JSON: %s", line)
		if record["msg"] == want {
			return record
		}
	}

	require.FailNowf(t, "log record not found", "no record with msg %q in:\n%s", want, logs.String())
	return nil
}

// captureDebugLogs redirects the default logger into a buffer at debug level for the
// duration of the test, verifying the capture is live before returning so an assertion
// on the buffer cannot pass vacuously.
//
// Not safe under t.Parallel: it swaps the process-global default logger, so anything
// else running concurrently in this binary logs into the same buffer. Assert on the
// specific message, not on a bare level. Call it after registering any cleanup that
// logs: t.Cleanup runs LIFO, so registering the capture last restores the real logger
// before that cleanup logging runs.
func captureDebugLogs(t *testing.T) *logBuffer {
	t.Helper()

	logs := &logBuffer{}
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

	slog.Debug("capture-live")
	require.Contains(t, logs.String(), "capture-live", "debug log capture is not working")
	logs.reset()

	return logs
}

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *logBuffer) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func boolPtr(b bool) *bool { return &b }

// TestDeploymentMonitorResolveRefresh verifies the per-task refresh override precedence (issue #334):
// an explicit Refresh wins over the instance default, and a nil override (old clients) keeps the default.
func TestDeploymentMonitorResolveRefresh(t *testing.T) {
	tests := []struct {
		name            string
		instanceDefault bool
		taskRefresh     *bool
		want            bool
	}{
		{name: "nil override keeps instance default (true)", instanceDefault: true, taskRefresh: nil, want: true},
		{name: "nil override keeps instance default (false)", instanceDefault: false, taskRefresh: nil, want: false},
		{name: "explicit false overrides default true", instanceDefault: true, taskRefresh: boolPtr(false), want: false},
		{name: "explicit true overrides default false", instanceDefault: false, taskRefresh: boolPtr(true), want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			monitor := &DeploymentMonitor{refreshApp: tc.instanceDefault}
			got := monitor.resolveRefresh(models.Task{Refresh: tc.taskRefresh})
			assert.Equal(t, tc.want, got)
		})
	}
}

func newFetchTestMonitor(t *testing.T) (*DeploymentMonitor, *mocks.MockArgoApiInterface, *mocks.MockMetricsInterface) {
	t.Helper()
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)

	api := newArgoApiMock(ctrl)

	metrics := mocks.NewMockMetricsInterface(ctrl)
	monitor := NewDeploymentMonitor(
		Argo{api: api, metrics: metrics},
		"",
		[]retry.Option{retry.DelayType(retry.FixedDelay), retry.LastErrorOnly(true)},
		false,
		time.Millisecond,
	)
	return monitor, api, metrics
}

// TestDeploymentMonitorFetchApplicationRefreshRecordsDuration verifies that a refresh request is
// forwarded with refresh=true and its duration recorded (argocd_refresh_duration_seconds), so slow or
// stuck refreshes are diagnosable (issue #334). The API error is surfaced unchanged.
func TestDeploymentMonitorFetchApplicationRefreshRecordsDuration(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		monitor, api, metrics := newFetchTestMonitor(t)
		wantApp := &models.Application{}
		api.EXPECT().GetApplication(gomock.Any(), "demo", true).Return(wantApp, nil)
		metrics.EXPECT().ObserveRefreshDuration("demo", gomock.Any())

		app, err := monitor.FetchApplication(context.Background(), "demo", true)
		require.NoError(t, err)
		assert.Same(t, wantApp, app)
	})

	t.Run("error is surfaced, duration still recorded", func(t *testing.T) {
		monitor, api, metrics := newFetchTestMonitor(t)
		api.EXPECT().GetApplication(gomock.Any(), "demo", true).Return(nil, errors.New("connection refused"))
		metrics.EXPECT().ObserveRefreshDuration("demo", gomock.Any())

		app, err := monitor.FetchApplication(context.Background(), "demo", true)
		require.Error(t, err)
		assert.Nil(t, app)
		assert.Contains(t, err.Error(), "connection refused")
	})
}

func TestDeploymentMonitorFetchApplicationNoRefresh(t *testing.T) {
	monitor, api, _ := newFetchTestMonitor(t)
	wantApp := &models.Application{}
	// No ObserveRefreshDuration expectation: the mock controller fails the test if it is called.
	api.EXPECT().GetApplication(gomock.Any(), "demo", false).Return(wantApp, nil)

	app, err := monitor.FetchApplication(context.Background(), "demo", false)
	require.NoError(t, err)
	assert.Same(t, wantApp, app)
}

func TestDetermineFailureStatus(t *testing.T) {
	task := models.Task{App: "demo"}

	// *net.OpError is the type net returns for a refused dial; constructing it keeps
	// the table hermetic and fast.
	connRefused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"app not found", &ArgoAPIError{StatusCode: http.StatusNotFound, Message: `applications.argoproj.io "demo" not found`}, models.StatusAppNotFoundMessage},
		{"permission denied", &ArgoAPIError{StatusCode: http.StatusForbidden, Message: "permission denied"}, models.StatusAppNotFoundMessage},
		{"client timeout", context.DeadlineExceeded, models.StatusAborted},
		{"context canceled", context.Canceled, models.StatusAborted},
		{"connection refused", connRefused, models.StatusAborted},
		{"dns failure", &net.DNSError{Err: "no such host", Name: "argocd.invalid", IsNotFound: true}, models.StatusAborted},
		{"url.Error wrapping deadline", &url.Error{Op: "Get", URL: "https://argocd", Err: context.DeadlineExceeded}, models.StatusAborted},
		{"argocd 503", &ArgoAPIError{StatusCode: http.StatusServiceUnavailable, Message: "upstream unavailable"}, models.StatusAborted},
		{"argocd 500", &ArgoAPIError{StatusCode: http.StatusInternalServerError, Message: "internal error"}, models.StatusAborted},
		{"wrapped argocd 503", fmt.Errorf("waiting for rollout: %w", &ArgoAPIError{StatusCode: http.StatusServiceUnavailable, Message: "upstream unavailable"}), models.StatusAborted},
		{"argocd 400", &ArgoAPIError{StatusCode: http.StatusBadRequest, Message: "bad request"}, models.StatusFailedMessage},
		{"generic error", errors.New("something else"), models.StatusFailedMessage},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, determineFailureStatus(task, tt.err))
		})
	}
}

// TestArgoStatusUpdaterLostLeaseWritesNoStatus fences the property the whole
// multi-replica design rests on: once another replica owns the task, this one
// must record nothing. A status written here would clobber the outcome the new
// owner is about to write, and a notification would announce a result this
// replica no longer decides.
//
// The two cases cover the two independent guards. "while polling" exercises the
// check inside the poll loop; "while the initial fetch fails" takes a path that
// never consults the lease at all and would otherwise write "aborted", which is
// what the re-check after the rollout returns exists to stop.
func TestArgoStatusUpdaterLostLeaseWritesNoStatus(t *testing.T) {
	tests := []struct {
		name       string
		fetchFails bool
	}{
		{name: "taken over while polling the rollout"},
		{name: "taken over while the initial fetch was failing", fetchFails: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			apiMock := newArgoApiMock(ctrl)
			metricsMock := mocks.NewMockMetricsInterface(ctrl)
			stateMock := mocks.NewMockTaskRepository(ctrl)

			argo := &Argo{}
			argo.Init(stateMock, apiMock, metricsMock)

			// Never superseded: the lease, not the supersession check, must stop this.
			stateMock.EXPECT().GetTask(gomock.Any()).
				Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()

			// Closed by the renewal that reports the claim lost, so the rollout below can
			// wait for the takeover instead of racing it.
			takenOver := make(chan struct{})
			var once sync.Once
			stateMock.EXPECT().RenewLease(gomock.Any()).DoAndReturn(func(string) (bool, error) {
				once.Do(func() { close(takenOver) })
				return false, nil
			}).AnyTimes()
			stateMock.EXPECT().RecordConfirmedApp(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			application := models.Application{}
			application.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
			application.Status.Sync.Status = "Synced"
			application.Status.Health.Status = "Progressing"

			apiMock.EXPECT().GetApplication(gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(context.Context, string, bool) (*models.Application, error) {
					<-takenOver
					// The signal is sent from inside the renewal, a few instructions before the
					// guard records the loss. Yielding here lets it land, so the rollout below
					// observes a lost claim rather than racing the goroutine that sets it.
					time.Sleep(20 * time.Millisecond)
					if tt.fetchFails {
						return nil, errors.New("argocd unreachable")
					}
					return &application, nil
				}).AnyTimes()

			// Only the in-flight gauge may move. No SetTaskStatus and no deployment metric
			// are declared, so gomock fails the test if this replica reports on a task it
			// lost — the outcome belongs to the replica that took the claim.
			metricsMock.EXPECT().AddInProgressTask()
			metricsMock.EXPECT().RemoveInProgressTask()
			// Allowed because it reports nothing: it creates the outcome series at zero on
			// confirmation, which happens before the claim is checked.
			metricsMock.EXPECT().InitDeploymentOutcomes("test-app").AnyTimes()
			metricsMock.EXPECT().BeginAppRollout("test-app").AnyTimes()
			metricsMock.EXPECT().EndAppRollout("test-app").AnyTimes()

			updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)
			updater.leaseRenewInterval = time.Millisecond
			updater.leaseTTL = time.Hour
			capture := &capturingStrategy{}
			updater.notifier = notifications.NewNotifier(capture)

			// Status as AddTask returns it, so a terminal status in the capture below can
			// only have come from this replica reporting on a task it no longer owns.
			task := models.Task{
				Id:      "leased-id",
				App:     "test-app",
				Status:  models.StatusInProgressMessage,
				Timeout: 15,
				Images:  []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
			}

			updater.WaitForRollout(task, false, neverDraining)

			for _, sent := range capture.sent {
				assert.Equal(t, models.StatusInProgressMessage, sent.Status,
					"only the start notification may be sent; the new owner announces the result")
			}
		})
	}
}

// TestWaitForApplicationDeploymentStopPredicates pins how the two stop reasons
// are told apart. Both end the rollout without writing a status, so a regression
// that collapsed one into the other would look identical in outcome — but a
// deployment cancelled by a newer one and a deployment handed to another replica
// are different events, and only the supersession arm may report the task as
// cancelled.
func TestWaitForApplicationDeploymentStopPredicates(t *testing.T) {
	tests := []struct {
		name       string
		superseded bool
		leaseLost  bool
		wantErr    error
	}{
		{name: "a newer deployment superseded it", superseded: true, wantErr: errTaskSuperseded},
		{name: "another replica took it over", leaseLost: true, wantErr: errLeaseLost},
		{
			// Supersession is checked before the rollout starts and wins here. The
			// takeover still has the final say: WaitForRollout re-checks the lease after
			// this returns, and neither arm writes a status, so the ordering only decides
			// which one is logged.
			name:       "both at once report the supersession checked first",
			superseded: true,
			leaseLost:  true,
			wantErr:    errTaskSuperseded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			apiMock := newArgoApiMock(ctrl)
			metricsMock := mocks.NewMockMetricsInterface(ctrl)
			stateMock := newTaskRepositoryMock(ctrl)

			argo := &Argo{}
			argo.Init(stateMock, apiMock, metricsMock)

			status := models.StatusInProgressMessage
			if tt.superseded {
				status = models.StatusCancelledMessage
			}
			stateMock.EXPECT().GetTask(gomock.Any()).
				Return(&models.Task{Status: status}, nil).AnyTimes()

			// Not managed by the watcher, so the write-back is skipped and the rollout
			// reaches the poll loop, where the lease is checked once per iteration.
			app := &models.Application{}
			app.Status.Summary.Images = []string{"demo:v1"}
			app.Status.Sync.Status = "Synced"
			app.Status.Health.Status = "Progressing"
			apiMock.EXPECT().GetApplication(gomock.Any(), gomock.Any(), gomock.Any()).Return(app, nil).AnyTimes()
			// Reports nothing: the outcome series are created at zero on confirmation,
			// before either stop predicate is consulted.
			metricsMock.EXPECT().InitDeploymentOutcomes("demo").AnyTimes()
			metricsMock.EXPECT().BeginAppRollout("demo").AnyTimes()
			metricsMock.EXPECT().EndAppRollout("demo").AnyTimes()

			cfg := newUpdaterTestConfig(lock.NewInMemoryLocker())
			cfg.WebhookConfig = nil
			updater := initTestUpdater(t, cfg, argo)

			task := models.Task{
				Id:      "task-id",
				App:     "demo",
				Timeout: 15,
				Images:  []models.Image{{Image: "demo", Tag: "v1"}},
			}
			_, _, _, err := updater.waitForApplicationDeployment(task, func() bool { return tt.leaseLost })

			assert.ErrorIs(t, err, tt.wantErr)
		})
	}
}

// A supersession that lands after the claim was taken over is the new owner's to
// announce: it monitors the same rollout and hits the same check, so announcing it
// here as well reports one deployment twice. Only a replica that is shutting down
// still owes that announcement — a cancelled task is never re-claimed, so nobody
// else would ever make it.
func TestWaitForRollout_LeavesASupersessionItLostToTheNewOwner(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)
	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := mocks.NewMockTaskRepository(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	// Closed by the renewal that reports the claim lost, so the supersession below is
	// observed after the takeover rather than racing it.
	takenOver := make(chan struct{})
	var once sync.Once
	stateMock.EXPECT().RenewLease(gomock.Any()).DoAndReturn(func(string) (bool, error) {
		once.Do(func() { close(takenOver) })
		return false, nil
	}).AnyTimes()
	stateMock.EXPECT().RecordConfirmedApp(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	stateMock.EXPECT().GetTask(gomock.Any()).
		DoAndReturn(func(string) (*models.Task, error) {
			<-takenOver
			// The signal is sent from inside the renewal, a few instructions before the
			// guard records the loss; yielding lets it land.
			time.Sleep(20 * time.Millisecond)
			return &models.Task{Status: models.StatusCancelledMessage}, nil
		}).AnyTimes()

	// Only the in-flight gauge may move: no SetTaskStatus is declared, so gomock fails
	// the test if this replica records anything for a task it no longer owns.
	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().RemoveInProgressTask()

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)
	updater.leaseRenewInterval = time.Millisecond
	updater.leaseTTL = time.Hour
	capture := &capturingStrategy{}
	updater.notifier = notifications.NewNotifier(capture)

	task := models.Task{
		Id:      "lost-and-superseded",
		App:     "test-app",
		Status:  models.StatusInProgressMessage,
		Timeout: 15,
		Images:  []models.Image{{Image: "demo", Tag: "v1"}},
	}

	updater.WaitForRollout(task, false, neverDraining)

	for _, sent := range capture.sent {
		assert.Equal(t, models.StatusInProgressMessage, sent.Status,
			"only the start notification may be sent; the new owner announces the cancellation")
	}
}

// The write-back reports both of its stop conditions as one error, so the cause has
// to be recovered from the shared state. Guessing it from the predicate loses a
// cancellation whenever both conditions hold at once, and a cancelled task is never
// re-claimed, so nothing else would announce it.
func TestAbortedWriteBackCause(t *testing.T) {
	tests := []struct {
		name      string
		cancelled bool
		abandoned bool
		want      error
	}{
		{name: "cancelled by a newer deployment", cancelled: true, want: errTaskSuperseded},
		{name: "given up by this replica", abandoned: true, want: errLeaseLost},
		{name: "cancelled and given up at once reports the cancellation", cancelled: true, abandoned: true, want: errTaskSuperseded},
		{name: "neither, so the abort was the supersede check racing itself", want: errTaskSuperseded},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			stateMock := newTaskRepositoryMock(ctrl)
			status := models.StatusInProgressMessage
			if tt.cancelled {
				status = models.StatusCancelledMessage
			}
			stateMock.EXPECT().GetTask(gomock.Any()).
				Return(&models.Task{Status: status}, nil).AnyTimes()

			argo := &Argo{}
			argo.Init(stateMock, newArgoApiMock(ctrl), mocks.NewMockMetricsInterface(ctrl))
			updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)

			assert.ErrorIs(t, updater.abortedWriteBackCause("task-id", tt.abandoned), tt.want)
		})
	}
}

// TestWaitForRollout_PerAppSeriesWaitForArgoConfirmation pins where the app name is
// allowed to become a Prometheus label (issue #552): only once ArgoCD has answered for
// the application. Until then the deployment is counted by the labelless counters, since
// task submission takes an arbitrary app name without a credential.
func TestWaitForRollout_PerAppSeriesWaitForArgoConfirmation(t *testing.T) {
	// confirmations is how often the app may be recorded as confirmed: the flag lets the task
	// lookup label reads by app, so it must never be written for a name ArgoCD did not answer for.
	newUpdater := func(t *testing.T, confirmations int) (*ArgoStatusUpdater, *mocks.MockArgoApiInterface, *mocks.MockMetricsInterface) {
		t.Helper()
		ctrl := gomock.NewController(t)
		apiMock := newArgoApiMock(ctrl)
		metricsMock := mocks.NewMockMetricsInterface(ctrl)
		stateMock := mocks.NewMockTaskRepository(ctrl)
		stateMock.EXPECT().ClaimTask(gomock.Any()).Return(nil).AnyTimes()
		stateMock.EXPECT().RenewLease(gomock.Any()).Return(true, nil).AnyTimes()
		stateMock.EXPECT().GetTask(gomock.Any()).Return(&models.Task{Status: models.StatusInProgressMessage}, nil).AnyTimes()
		stateMock.EXPECT().RecordConfirmedApp("test-id", gomock.Any()).Return(nil).Times(confirmations)

		argo := &Argo{}
		argo.Init(stateMock, apiMock, metricsMock)

		metricsMock.EXPECT().AddInProgressTask()
		metricsMock.EXPECT().RemoveInProgressTask()
		stateMock.EXPECT().SetTaskStatus(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

		return initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo), apiMock, metricsMock
	}

	// An unvalidated task carries a caller-chosen name, yet after this point it is the
	// name ArgoCD answered for, so the real app is labelled rather than "unknown".
	task := models.Task{
		Id:     "test-id",
		App:    "test-app",
		Images: []models.Image{{Image: "app", Tag: "v1"}},
	}

	deployedApp := func() *models.Application {
		application := &models.Application{}
		application.Status.Summary.Images = []string{"app:v1"}
		application.Status.Sync.Status = "Synced"
		application.Status.Health.Status = "Healthy"
		return application
	}

	t.Run("confirmed application is counted under its own name", func(t *testing.T) {
		updater, apiMock, metricsMock := newUpdater(t, 1)

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(deployedApp(), nil).AnyTimes()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusDeployedMessage)
		metricsMock.EXPECT().ResetFailedDeployment(task.App)
		metricsMock.EXPECT().ObserveDeploymentDuration(task.App, gomock.Any())

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("an application ArgoCD never confirmed is counted without a label", func(t *testing.T) {
		updater, apiMock, metricsMock := newUpdater(t, 0)

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
			Return(nil, fmt.Errorf("applications.argoproj.io %q not found", task.App))
		// Neither AddDeploymentOutcome nor AddFailedDeployment is expected: the
		// controller fails the test if the unconfirmed name reaches either.
		metricsMock.EXPECT().AddUnconfirmedFailure()

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("a failure after confirmation names the app", func(t *testing.T) {
		updater, apiMock, metricsMock := newUpdater(t, 1)

		gomock.InOrder(
			apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(deployedApp(), nil),
			apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
				Return(nil, fmt.Errorf("applications.argoproj.io %q not found", task.App)),
		)
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusAppNotFoundMessage)
		metricsMock.EXPECT().AddFailedDeployment(task.App)

		updater.WaitForRollout(task, false, neverDraining)
	})

	t.Run("a resumed deployment is counted by the replica that finishes it", func(t *testing.T) {
		updater, apiMock, metricsMock := newUpdater(t, 1)

		apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(deployedApp(), nil).AnyTimes()
		metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
		metricsMock.EXPECT().BeginAppRollout(task.App)
		metricsMock.EXPECT().EndAppRollout(task.App)
		metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusDeployedMessage)
		metricsMock.EXPECT().ResetFailedDeployment(task.App)
		metricsMock.EXPECT().ObserveDeploymentDuration(task.App, gomock.Any())

		updater.WaitForRollout(task, true, neverDraining)
	})
}

// TestDeploymentMonitorConfirmApplicationRefreshDuration pins that a task's first fetch
// records the refresh duration only once ArgoCD answered for the application: a failed
// confirmation would otherwise mint an argocd_refresh_duration_seconds series under a name
// nothing has vouched for (issue #552).
func TestDeploymentMonitorConfirmApplicationRefreshDuration(t *testing.T) {
	t.Run("recorded once the application is confirmed", func(t *testing.T) {
		monitor, api, metrics := newFetchTestMonitor(t)
		wantApp := &models.Application{}
		api.EXPECT().GetApplication(gomock.Any(), "demo", true).Return(wantApp, nil)
		metrics.EXPECT().ObserveRefreshDuration("demo", gomock.Any())

		app, err := monitor.ConfirmApplication(context.Background(), "demo", true)
		require.NoError(t, err)
		assert.Same(t, wantApp, app)
	})

	t.Run("not recorded when the application is not confirmed", func(t *testing.T) {
		monitor, api, _ := newFetchTestMonitor(t)
		// No ObserveRefreshDuration expectation: the mock controller fails the test if it is called.
		api.EXPECT().GetApplication(gomock.Any(), "demo", true).Return(nil, errors.New("not found"))

		app, err := monitor.ConfirmApplication(context.Background(), "demo", true)
		require.Error(t, err)
		assert.Nil(t, app)
	})

	t.Run("not recorded when no refresh was asked for", func(t *testing.T) {
		monitor, api, _ := newFetchTestMonitor(t)
		wantApp := &models.Application{}
		// No ObserveRefreshDuration expectation: the histogram covers refreshes only.
		api.EXPECT().GetApplication(gomock.Any(), "demo", false).Return(wantApp, nil)

		app, err := monitor.ConfirmApplication(context.Background(), "demo", false)
		require.NoError(t, err)
		assert.Same(t, wantApp, app)
	})
}

// TestArgoStatusUpdaterStopsWhenTheStaleSweepAborted pins the second way a task can end
// underneath its own poller: the hourly sweep marks an in-progress task aborted once
// it is far past its window, and nothing else stops the loop that keeps calling ArgoCD for it
// (issue #562).
func TestArgoStatusUpdaterStopsWhenTheStaleSweepAborted(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)
	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)
	capture := &capturingStrategy{}
	updater.notifier = notifications.NewNotifier(capture)

	task := models.Task{
		Id:      "stale-id",
		App:     "test-app",
		Timeout: 15,
		Images:  []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
	}

	application := models.Application{}
	application.Status.Summary.Images = []string{"ghcr.io/shini4i/argo-watcher:dev"}
	application.Status.Sync.Status = "Synced"
	application.Status.Health.Status = "Progressing"
	// The initial fetch plus one poll: the next iteration must stop before calling ArgoCD again.
	apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(&application, nil).Times(2)

	gomock.InOrder(
		stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusInProgressMessage}, nil),
		stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusInProgressMessage}, nil),
		stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusAborted}, nil).AnyTimes(),
	)

	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
	metricsMock.EXPECT().BeginAppRollout(task.App)
	metricsMock.EXPECT().EndAppRollout(task.App)
	metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusAborted)
	metricsMock.EXPECT().RemoveInProgressTask()
	// No SetTaskStatus: the sweep already wrote the terminal status, with its own reason.

	updater.WaitForRollout(task, false, neverDraining)

	// Exactly the start and the result: announcing one deployment twice is the
	// failure the no-status-written branches exist to avoid.
	require.Len(t, capture.sent, 2)
	assert.Empty(t, capture.sent[0].Status, "the first is the start notification")
	assert.Equal(t, models.StatusAborted, capture.sent[1].Status)
}

// TestArgoStatusUpdaterStopsBeforeStartingAnAbortedTask covers the same status found on the
// pre-flight check rather than mid-poll, which is what a replica resuming a claimed task sees.
func TestArgoStatusUpdaterStopsBeforeStartingAnAbortedTask(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)
	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	updater := initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo)
	capture := &capturingStrategy{}
	updater.notifier = notifications.NewNotifier(capture)

	task := models.Task{
		Id:     "stale-id",
		App:    "test-app",
		Images: []models.Image{{Image: "ghcr.io/shini4i/argo-watcher", Tag: "dev"}},
	}

	stateMock.EXPECT().GetTask(task.Id).Return(&models.Task{Id: task.Id, Status: models.StatusAborted}, nil).AnyTimes()
	// ArgoCD is never called: gomock fails the test if the poller starts anyway.
	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().RemoveInProgressTask()

	updater.WaitForRollout(task, false, neverDraining)

	require.Len(t, capture.sent, 2)
	assert.Empty(t, capture.sent[0].Status, "the first is the start notification")
	assert.Equal(t, models.StatusAborted, capture.sent[1].Status)
}

// TestWaitForRollout_EveryTerminalOutcomeIsPreCreated wires the real collectors in, so the
// assertion is on the series Prometheus would actually scrape rather than on a mock call.
// Exactly five series must exist per application whatever the outcome: a sixth means a
// terminal status reached AddDeploymentOutcome without a matching terminalResults entry,
// which is the counter-born-at-1 bug returning for that outcome alone.
func TestWaitForRollout_EveryTerminalOutcomeIsPreCreated(t *testing.T) {
	deployedApp := func() *models.Application {
		application := &models.Application{}
		application.Status.Summary.Images = []string{"app:v1"}
		application.Status.Sync.Status = "Synced"
		application.Status.Health.Status = "Healthy"
		return application
	}

	tests := []struct {
		name    string
		arrange func(*mocks.MockArgoApiInterface, models.Task)
		want    string
	}{
		{
			name: "deployed",
			arrange: func(api *mocks.MockArgoApiInterface, task models.Task) {
				api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(deployedApp(), nil).AnyTimes()
			},
			want: models.StatusDeployedMessage,
		},
		{
			name: "app not found after confirmation",
			arrange: func(api *mocks.MockArgoApiInterface, task models.Task) {
				gomock.InOrder(
					api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(deployedApp(), nil),
					api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).
						Return(nil, fmt.Errorf("applications.argoproj.io %q not found", task.App)),
				)
			},
			want: models.StatusAppNotFoundMessage,
		},
		{
			name: "failed",
			arrange: func(api *mocks.MockArgoApiInterface, task models.Task) {
				degraded := deployedApp()
				degraded.Status.Health.Status = "Degraded"
				api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(degraded, nil).AnyTimes()
				api.EXPECT().GetResourceTree(gomock.Any(), task.App).Return(nil, errors.New("no tree")).AnyTimes()
			},
			want: models.StatusFailedMessage,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			apiMock := newArgoApiMock(ctrl)
			stateMock := notSupersededState(ctrl)
			stateMock.EXPECT().SetTaskStatus(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

			reg := prom.NewRegistry()
			argo := &Argo{}
			argo.Init(stateMock, apiMock, prometheus.NewMetrics(reg))

			task := models.Task{Id: "test-id", App: "test-app", Images: []models.Image{{Image: "app", Tag: "v1"}}}
			tt.arrange(apiMock, task)

			initTestUpdater(t, newUpdaterTestConfig(lock.NewInMemoryLocker()), argo).WaitForRollout(task, false, neverDraining)

			var expected strings.Builder
			expected.WriteString("# HELP deployments_total Deployments that reached a terminal state for an application ArgoCD confirmed, by outcome.\n")
			expected.WriteString("# TYPE deployments_total counter\n")
			for _, result := range []string{"aborted", "app not found", "cancelled", "deployed", "failed"} {
				count := 0
				if result == tt.want {
					count = 1
				}
				fmt.Fprintf(&expected, "deployments_total{app=%q,result=%q} %d\n", task.App, result, count)
			}

			assert.NoError(t, testutil.CollectAndCompare(reg, strings.NewReader(expected.String()), "deployments_total"))
		})
	}
}

// The gauge operators alert on must not move for an outcome this replica did not
// decide: the owner counts the same deployment, so a second increment trips a
// threshold of N consecutive failures after N-1 real ones. The mirror case is a
// loser's success clearing a gauge that holds the owner's failures.
func TestDeploymentMonitorRefusedWriteLeavesTheGaugesAlone(t *testing.T) {
	newMonitor := func(t *testing.T) (*DeploymentMonitor, *mocks.MockTaskRepository, models.Task) {
		t.Helper()
		ctrl := gomock.NewController(t)
		metrics := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)
		// No metrics expectation is declared anywhere below: gomock fails the test if
		// any gauge is touched for a write the backend refused.
		monitor := NewDeploymentMonitor(Argo{metrics: metrics, State: stateMock}, "",
			[]retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)
		return monitor, stateMock, models.Task{Id: "refused-id", App: "demo", Validated: true}
	}

	t.Run("a confirmed API failure does not count one", func(t *testing.T) {
		monitor, stateMock, task := newMonitor(t)
		stateMock.EXPECT().SetTaskStatus(task.Id, gomock.Any(), gomock.Any()).Return(state.ErrTaskNotOwned)

		assert.False(t, monitor.HandleArgoAPIFailure(&task, fmt.Errorf("boom"), true, claimNeverLost))
	})

	t.Run("an unconfirmed API failure does not count one", func(t *testing.T) {
		monitor, stateMock, task := newMonitor(t)
		stateMock.EXPECT().SetTaskStatus(task.Id, gomock.Any(), gomock.Any()).Return(state.ErrTaskNotOwned)

		assert.False(t, monitor.HandleArgoAPIFailure(&task, fmt.Errorf("boom"), false, claimNeverLost))
	})

	t.Run("a missing image does not count one", func(t *testing.T) {
		monitor, stateMock, task := newMonitor(t)
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).Return(state.ErrTaskNotOwned)

		imageErr := &ImageNotPartOfAppError{App: task.App, Image: "app", DesiredImages: []string{"other"}}
		assert.False(t, monitor.HandleImageNotPartOfApp(&task, imageErr, claimNeverLost))
	})

	t.Run("a write-back failure does not count one", func(t *testing.T) {
		monitor, stateMock, task := newMonitor(t)
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).Return(state.ErrTaskNotOwned)

		assert.False(t, monitor.HandleWriteBackFailure(&task, &WriteBackError{Err: errors.New("push rejected")}, claimNeverLost))
	})

	t.Run("a success does not clear the app's failures", func(t *testing.T) {
		monitor, stateMock, task := newMonitor(t)
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusDeployedMessage, "").Return(state.ErrTaskNotOwned)

		app := &models.Application{}
		app.Status.Summary.Images = []string{"app:v1"}
		app.Status.Sync.Status = "Synced"
		app.Status.Health.Status = "Healthy"
		task.Images = []models.Image{{Image: "app", Tag: "v1"}}

		assert.False(t, monitor.ProcessDeploymentResult(&task, app, time.Second, claimNeverLost))
	})

	// The path that opened the window the store's fence closes: it fetches the
	// resource tree before writing, so it is the likeliest of the five to be refused.
	t.Run("a failure does not count one", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		metrics := mocks.NewMockMetricsInterface(ctrl)
		stateMock := newTaskRepositoryMock(ctrl)
		// The helper stubs the resource-tree fetch this path makes before writing.
		api := newArgoApiMock(ctrl)

		monitor := NewDeploymentMonitor(Argo{metrics: metrics, State: stateMock, api: api}, "",
			[]retry.Option{retry.DelayType(zeroDelay), retry.LastErrorOnly(true)}, false, time.Millisecond)
		task := models.Task{Id: "refused-id", App: "demo", Validated: true,
			Images: []models.Image{{Image: "app", Tag: "v1"}}}
		stateMock.EXPECT().SetTaskStatus(task.Id, models.StatusFailedMessage, gomock.Any()).Return(state.ErrTaskNotOwned)

		app := &models.Application{}
		app.Status.Summary.Images = []string{"app:v1"}
		app.Status.Sync.Status = "Synced"
		app.Status.Health.Status = "Degraded"

		assert.False(t, monitor.ProcessDeploymentResult(&task, app, time.Second, claimNeverLost))
	})
}

// Error() must stay bare: it is what the slog line and any wrapping print, and
// Reason() is the only place the user-facing prefix is added. A prefix in both
// would render it twice in the log.
func TestWriteBackErrorKeepsThePrefixToTheReason(t *testing.T) {
	cause := errors.New("push rejected")
	err := &WriteBackError{Err: cause}

	assert.Equal(t, "push rejected", err.Error())
	assert.Equal(t, "Git write-back error: push rejected", err.Reason())
	assert.ErrorIs(t, err, cause)
}

// A deployment something else already ended must keep that outcome. There is no successor to
// announce it either — a sweep only re-claims a task still in progress — so this replica
// reports the stored result rather than its own, and never writes one of its own on top.
func TestWaitForRolloutReportsTheOutcomeThatEndedItFirst(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)
	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	// In progress until the terminal write is refused: the race this closes is the store
	// learning of the cancellation only when that write lands, not during the poll.
	var endedElsewhere atomic.Bool
	stateMock.EXPECT().GetTask(gomock.Any()).
		DoAndReturn(func(string) (*models.Task, error) {
			if endedElsewhere.Load() {
				return &models.Task{Status: models.StatusCancelledMessage}, nil
			}
			return &models.Task{Status: models.StatusInProgressMessage}, nil
		}).AnyTimes()
	stateMock.EXPECT().SetTaskStatus(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(string, string, string) error {
			endedElsewhere.Store(true)
			return state.ErrTaskEnded
		})

	updater := initTestUpdater(t, newUpdaterTestConfig(&spyLocker{err: errors.New("boom")}), argo)

	task := models.Task{Id: "test-id", App: "test-app", Validated: true,
		Status: models.StatusInProgressMessage,
		Images: []models.Image{{Image: "app", Tag: "v1"}}}

	apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(managedApp(), nil)
	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
	metricsMock.EXPECT().BeginAppRollout(task.App)
	metricsMock.EXPECT().EndAppRollout(task.App)
	metricsMock.EXPECT().RemoveInProgressTask()
	// The outcome counted is the one that won, not the failure this replica had computed.
	metricsMock.EXPECT().AddDeploymentOutcome(task.App, models.StatusCancelledMessage)

	capture := &capturingStrategy{}
	updater.notifier = notifications.NewNotifier(capture)

	updater.WaitForRollout(task, false, neverDraining)

	require.Len(t, capture.sent, 2, "the cancellation still has to be announced by someone")
	assert.Equal(t, models.StatusCancelledMessage, capture.sent[1].Status)
}

// The compound case: the write is refused AND the follow-up read fails. The winning status is
// then unknown, so nothing is announced or counted — reporting a guess would be worse than
// reporting nothing, and the stored outcome is still correct for the client that polls it.
func TestWaitForRolloutStaysSilentWhenTheWinningOutcomeCannotBeRead(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	apiMock := newArgoApiMock(ctrl)
	metricsMock := mocks.NewMockMetricsInterface(ctrl)
	stateMock := newTaskRepositoryMock(ctrl)

	argo := &Argo{}
	argo.Init(stateMock, apiMock, metricsMock)

	var writeRefused atomic.Bool
	stateMock.EXPECT().GetTask(gomock.Any()).
		DoAndReturn(func(string) (*models.Task, error) {
			if writeRefused.Load() {
				return nil, errors.New("database is unreachable")
			}
			return &models.Task{Status: models.StatusInProgressMessage}, nil
		}).AnyTimes()
	stateMock.EXPECT().SetTaskStatus(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(string, string, string) error {
			writeRefused.Store(true)
			return state.ErrTaskEnded
		})

	updater := initTestUpdater(t, newUpdaterTestConfig(&spyLocker{err: errors.New("boom")}), argo)

	task := models.Task{Id: "test-id", App: "test-app", Validated: true,
		Status: models.StatusInProgressMessage,
		Images: []models.Image{{Image: "app", Tag: "v1"}}}

	apiMock.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).Return(managedApp(), nil)
	metricsMock.EXPECT().AddInProgressTask()
	metricsMock.EXPECT().InitDeploymentOutcomes(task.App)
	metricsMock.EXPECT().BeginAppRollout(task.App)
	metricsMock.EXPECT().EndAppRollout(task.App)
	metricsMock.EXPECT().RemoveInProgressTask()
	// No outcome and no failure gauge are declared: gomock fails the test if one is recorded
	// for a deployment whose real result could not be read.

	capture := &capturingStrategy{}
	updater.notifier = notifications.NewNotifier(capture)

	updater.WaitForRollout(task, false, neverDraining)

	require.Len(t, capture.sent, 1, "only the start notification: the outcome is unknown")
}
