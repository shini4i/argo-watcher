package argocd

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/avast/retry-go/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/shini4i/argo-watcher/internal/models"
)

// Once ArgoCD stops answering, the snapshot from before the outage says nothing about how
// the rollout ended, so the outage itself must be what the loop reports.
func TestWaitRollout_OutageAtTheEndOfTheWindow(t *testing.T) {
	refused := &url.Error{Op: "Get", URL: "http://argocd", Err: errors.New("connect: connection refused")}
	// The HTTP client's own timeout also matches context.DeadlineExceeded.
	clientTimeout := &url.Error{Op: "Get", URL: "http://argocd", Err: context.DeadlineExceeded}

	type poll struct {
		takes time.Duration
		err   error
	}
	hang := poll{takes: time.Hour}

	cases := map[string]struct {
		// polls follow a first successful one; the last entry repeats.
		polls   []poll
		wantErr error
	}{
		"slow connection failures":              {[]poll{{3 * time.Second, refused}}, refused},
		"client timeouts":                       {[]poll{{3 * time.Second, clientTimeout}}, clientTimeout},
		"failures, then a poll the window cuts": {[]poll{{3 * time.Second, refused}, hang}, refused},
		"only the poll the window cuts":         {[]poll{hang}, nil},
		"recovered before the window closed":    {[]poll{{3 * time.Second, refused}, {}, hang}, nil},
		"answered with a refusal after it": {[]poll{
			{3 * time.Second, refused},
			{0, &ArgoAPIError{StatusCode: http.StatusForbidden, Message: "forbidden"}},
			hang,
		}, nil},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				api := newArgoApiMock(ctrl)
				monitor := NewDeploymentMonitor(
					Argo{api: api, State: notSupersededState(ctrl)},
					"",
					[]retry.Option{retry.DelayType(retry.FixedDelay), retry.LastErrorOnly(true)},
					false,
					ArgoSyncRetryDelay,
				)
				task := models.Task{Id: "test-id", App: "demo", Timeout: 300}

				progressing := &models.Application{}
				progressing.Status.Sync.Status = "Synced"
				progressing.Status.Health.Status = "Progressing"

				polled := 0
				api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).DoAndReturn(
					func(ctx context.Context, _ string, _ bool) (*models.Application, error) {
						polled++
						if polled == 1 {
							return progressing, nil
						}
						next := tc.polls[min(polled-2, len(tc.polls)-1)]
						select {
						case <-time.After(next.takes):
						case <-ctx.Done():
							return nil, &url.Error{Op: "Get", URL: "http://argocd", Err: ctx.Err()}
						}
						if next.err != nil {
							return nil, next.err
						}
						return progressing, nil
					}).AnyTimes()

				app, _, err := monitor.WaitRollout(task, neverLost)

				if tc.wantErr == nil {
					require.NoError(t, err)
					assert.Equal(t, progressing, app)
					return
				}
				require.ErrorIs(t, err, tc.wantErr)
				assert.Equal(t, models.StatusAborted, determineFailureStatus(task, err))
			})
		})
	}
}

// A task that stops being this replica's during an outage must not be reported as aborted.
func TestWaitRollout_TaskEndedElsewhereDuringAnOutage(t *testing.T) {
	refused := &url.Error{Op: "Get", URL: "http://argocd", Err: errors.New("connect: connection refused")}

	cases := map[string]struct {
		status    string
		abandoned bool
		wantErr   error
	}{
		"superseded": {models.StatusCancelledMessage, false, errTaskSuperseded},
		"lease lost": {models.StatusInProgressMessage, true, errLeaseLost},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				api, repository := newArgoApiMock(ctrl), newTaskRepositoryMock(ctrl)
				monitor := NewDeploymentMonitor(
					Argo{api: api, State: repository},
					"",
					[]retry.Option{retry.DelayType(retry.FixedDelay), retry.LastErrorOnly(true)},
					false,
					ArgoSyncRetryDelay,
				)
				task := models.Task{Id: "test-id", App: "demo", Timeout: 300}

				polled := 0
				ended := func() bool { return polled >= 2 }
				repository.EXPECT().GetTask(task.Id).DoAndReturn(func(string) (*models.Task, error) {
					if ended() {
						return &models.Task{Status: tc.status}, nil
					}
					return &models.Task{Status: models.StatusInProgressMessage}, nil
				}).AnyTimes()
				api.EXPECT().GetApplication(gomock.Any(), task.App, gomock.Any()).DoAndReturn(
					func(context.Context, string, bool) (*models.Application, error) {
						polled++
						if polled == 1 {
							return &models.Application{}, nil
						}
						return nil, refused
					}).Times(2)

				_, _, err := monitor.WaitRollout(task, func() bool { return tc.abandoned && ended() })

				require.ErrorIs(t, err, tc.wantErr)
				assert.NotErrorIs(t, err, refused)
			})
		})
	}
}
