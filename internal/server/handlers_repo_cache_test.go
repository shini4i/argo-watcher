package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/shini4i/argo-watcher/internal/argocd"
	"github.com/shini4i/argo-watcher/internal/auth"
	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/lock"
	"github.com/shini4i/argo-watcher/internal/mocks"
	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/updater"
)

const repoCachePath = "/api/v1" + repoCacheEndpoint

// deployTokenHeader is the header production registers the deploy token strategy under.
const deployTokenHeader = "ARGO_WATCHER_DEPLOY_TOKEN"

// repoCacheFixture is an Env with OIDC enabled, a cache root holding one cached clone,
// and a state whose in-progress count comes from inFlight.
type repoCacheFixture struct {
	env      *Env
	root     string
	counted  int
	inFlight func() (int64, error)
}

func newRepoCacheFixture(t *testing.T, strategies map[string]auth.AuthStrategy) *repoCacheFixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	fixture := &repoCacheFixture{inFlight: func() (int64, error) { return 0, nil }}

	repo := mocks.NewMockTaskRepository(ctrl)
	repo.EXPECT().GetTasks(gomock.Any()).
		DoAndReturn(func(filter models.TaskFilter) ([]models.Task, int64, error) {
			fixture.counted++
			assert.Equal(t, models.StatusInProgressMessage, filter.Status)
			// Created is sub-second and may come from a replica whose clock runs ahead.
			assert.Greater(t, filter.EndTime, float64(time.Now().Unix()+60),
				"the window must not cut off a task created this second")
			total, err := fixture.inFlight()
			return nil, total, err
		}).AnyTimes()
	argo := &argocd.Argo{}
	argo.Init(repo, newArgoAPI(ctrl), newMetrics(ctrl))

	fixture.root = t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(fixture.root, "abc123", ".git"), 0o700))

	lockdown, err := NewLockdown("", lock.NewInMemoryDeployLockStore())
	require.NoError(t, err)

	fixture.env = &Env{
		config:        &config.ServerConfig{OIDC: config.OIDCConfig{Enabled: true}},
		argo:          argo,
		lockdown:      lockdown,
		strategies:    strategies,
		authenticator: auth.NewAuthenticator(strategies),
		repoCache:     updater.NewRepoCacheGate(fixture.root),
	}
	return fixture
}

// privilegedRepoCacheFixture is a fixture whose caller holds a privileged OIDC session.
func privilegedRepoCacheFixture(t *testing.T) *repoCacheFixture {
	t.Helper()
	return newRepoCacheFixture(t, map[string]auth.AuthStrategy{
		oidcHeader: oidcLikeStrategy{authenticated: true, privileged: true},
	})
}

// purgeRequest sends the purge with an OIDC session and any extra headers.
func purgeRequest(env *Env, headers map[string]string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Delete(repoCachePath, env.purgeRepoCache)
	req := httptest.NewRequest(http.MethodDelete, repoCachePath, nil)
	req.Header.Set(oidcHeader, "Bearer token")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestPurgeRepoCache(t *testing.T) {
	t.Run("removes the cache when no deployment is in progress", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)

		w := purgeRequest(fixture.env, nil)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t, `{"removed":1}`, w.Body.String())
		assert.NoDirExists(t, filepath.Join(fixture.root, "abc123"))
	})

	t.Run("refuses with 409 while a deployment is in progress", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		fixture.inFlight = func() (int64, error) { return 1, nil }

		w := purgeRequest(fixture.env, nil)

		assert.Equal(t, http.StatusConflict, w.Code)
		assert.Contains(t, w.Body.String(), "deployments are in progress")
		assert.DirExists(t, filepath.Join(fixture.root, "abc123"))
	})

	t.Run("refuses with 409 while another purge runs", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		var concurrent *httptest.ResponseRecorder
		fixture.inFlight = func() (int64, error) {
			concurrent = purgeRequest(fixture.env, nil)
			return 0, nil
		}

		w := purgeRequest(fixture.env, nil)

		assert.Equal(t, http.StatusOK, w.Code)
		require.NotNil(t, concurrent)
		assert.Equal(t, http.StatusConflict, concurrent.Code)
		assert.Contains(t, concurrent.Body.String(), "a cache purge is already running")
	})

	t.Run("refuses with 500 when the deployments cannot be counted", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		fixture.inFlight = func() (int64, error) { return 0, errors.New("database down") }

		w := purgeRequest(fixture.env, nil)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.NotContains(t, w.Body.String(), "database down", "the cause stays in the log")
		assert.DirExists(t, filepath.Join(fixture.root, "abc123"))
	})
}

// The purge destroys shared state, so only a privileged OIDC session may run it: an
// authenticated user outside the privileged groups, or a CI credential, must not.
func TestPurgeRepoCacheRequiresPrivilege(t *testing.T) {
	tests := []struct {
		name       string
		strategies map[string]auth.AuthStrategy
		headers    map[string]string
		status     int
	}{
		{
			name:       "an unauthenticated request",
			strategies: map[string]auth.AuthStrategy{oidcHeader: oidcLikeStrategy{}},
			status:     http.StatusUnauthorized,
		},
		{
			name:       "an authenticated but unprivileged user",
			strategies: map[string]auth.AuthStrategy{oidcHeader: oidcLikeStrategy{authenticated: true}},
			status:     http.StatusUnauthorized,
		},
		{
			name:       "a provider that cannot be consulted",
			strategies: map[string]auth.AuthStrategy{oidcHeader: oidcLikeStrategy{unavailable: true}},
			status:     http.StatusServiceUnavailable,
		},
		{
			name: "a valid deploy token alongside an unprivileged session",
			strategies: map[string]auth.AuthStrategy{
				oidcHeader:        oidcLikeStrategy{authenticated: true},
				deployTokenHeader: newAuthStrategy(t, true, nil),
			},
			headers: map[string]string{deployTokenHeader: "deploy-token"},
			status:  http.StatusUnauthorized,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRepoCacheFixture(t, test.strategies)

			w := purgeRequest(fixture.env, test.headers)

			assert.Equal(t, test.status, w.Code)
			assert.DirExists(t, filepath.Join(fixture.root, "abc123"))
			assert.Zero(t, fixture.counted, "a refused caller must not reach the purge")
		})
	}
}

func TestAddTaskRejectedWhileRepoCachePurges(t *testing.T) {
	fixture := privilegedRepoCacheFixture(t)
	router := chi.NewRouter()
	router.Post("/api/v1/tasks", fixture.env.addTask)

	var w *httptest.ResponseRecorder
	_, err := fixture.env.repoCache.Purge(func() (bool, error) {
		taskJSON := `{"app": "test-app", "author": "a", "project": "p", "images": [{"image": "test", "tag": "v1"}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", strings.NewReader(taskJSON))
		req.Header.Set("Content-Type", "application/json")
		w = httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return false, nil
	})
	require.NoError(t, err)

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "repository cache is being purged")
}

func TestRepoCacheEndpointRegistration(t *testing.T) {
	newRouter := func(t *testing.T, oidcEnabled bool) *chi.Mux {
		t.Helper()
		env := &Env{
			config: &config.ServerConfig{
				StaticFilePath: t.TempDir(),
				OIDC:           config.OIDCConfig{Enabled: oidcEnabled},
			},
			repoCache: updater.NewRepoCacheGate(t.TempDir()),
		}
		var err error
		env.lockdown, err = NewLockdown("", lock.NewInMemoryDeployLockStore())
		require.NoError(t, err)
		return env.CreateRouter()
	}

	assert.True(t, routeExists(t, newRouter(t, true), http.MethodDelete, repoCachePath))
	assert.False(t, routeExists(t, newRouter(t, false), http.MethodDelete, repoCachePath),
		"the purge must not be registered without an auth backend")
}
