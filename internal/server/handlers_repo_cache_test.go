package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	"github.com/shini4i/argo-watcher/internal/replica"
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
			assert.Equal(t, []string{models.StatusInProgressMessage}, filter.Statuses)
			assert.True(t, filter.ValidatedOnly,
				"an uncredentialed task never touches the cache, so it must not block a purge")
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
		replicas:      replica.NewInMemoryStore("aw-0"),
		shutdownCh:    make(chan struct{}),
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
	return purgeReplicaRequest(env, "", headers)
}

// purgeReplicaRequest is purgeRequest with a raw query string.
func purgeReplicaRequest(env *Env, query string, headers map[string]string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Delete(repoCachePath, env.purgeRepoCache)
	req := httptest.NewRequest(http.MethodDelete, repoCachePath+query, nil)
	req.Header.Set(oidcHeader, "Bearer token")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// brokenReplicas is a registry whose database is unreachable.
type brokenReplicas struct{ replica.Store }

func (brokenReplicas) List() ([]replica.Replica, error)       { return nil, errors.New("database down") }
func (brokenReplicas) RequestPurge(string) (int, error)       { return 0, errors.New("database down") }
func (brokenReplicas) PurgeRequested() (bool, error)          { return false, errors.New("database down") }
func (brokenReplicas) Heartbeat(*models.RepoCacheUsage) error { return errors.New("database down") }

func TestPurgeRepoCache(t *testing.T) {
	pending := func(t *testing.T, fixture *repoCacheFixture) bool {
		t.Helper()
		requested, err := fixture.env.replicas.PurgeRequested()
		require.NoError(t, err)
		return requested
	}

	for name, query := range map[string]string{"every replica": "", "one replica": "?replica=aw-0"} {
		t.Run("asks "+name+" when no deployment is in progress", func(t *testing.T) {
			fixture := privilegedRepoCacheFixture(t)

			w := purgeReplicaRequest(fixture.env, query, nil)

			assert.Equal(t, http.StatusAccepted, w.Code)
			assert.JSONEq(t, `{"requested":1}`, w.Body.String())
			assert.True(t, pending(t, fixture))
		})
	}

	t.Run("answers 404 for a replica that is not running", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)

		w := purgeReplicaRequest(fixture.env, "?replica=aw-9", nil)

		assert.Equal(t, http.StatusNotFound, w.Code)
		assert.Contains(t, w.Body.String(), "no such replica is running")
		assert.False(t, pending(t, fixture))
	})

	t.Run("refuses with 409 while a deployment is in progress", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		fixture.inFlight = func() (int64, error) { return 1, nil }

		w := purgeRequest(fixture.env, nil)

		assert.Equal(t, http.StatusConflict, w.Code)
		// The Web UI shows the status field, so the reason must be in it.
		assert.JSONEq(t, `{"status":"purge refused: deployments are in progress","error":"deployments are in progress"}`, w.Body.String())
		assert.False(t, pending(t, fixture))
	})

	t.Run("refuses with 500 when the deployments cannot be counted", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		fixture.inFlight = func() (int64, error) { return 0, errors.New("database down") }

		w := purgeRequest(fixture.env, nil)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.NotContains(t, w.Body.String(), "database down", "the cause stays in the log")
		assert.False(t, pending(t, fixture))
	})

	t.Run("answers 500 when the request cannot be stored", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		fixture.env.replicas = brokenReplicas{}

		w := purgeRequest(fixture.env, nil)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.NotContains(t, w.Body.String(), "database down", "the cause stays in the log")
	})
}

// The purge destroys shared state, so only a privileged OIDC session may run it: an
// authenticated user outside the privileged groups, or a CI credential, must not.
// The volume usage is limited to the same sessions.
func TestRepoCacheRequiresPrivilege(t *testing.T) {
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
			assert.False(t, fixture.self(t).PurgePending, "a refused caller must not request a purge")
			assert.Zero(t, fixture.counted, "a refused caller must not reach the purge")
		})

		t.Run(test.name+" reading the usage", func(t *testing.T) {
			fixture := newRepoCacheFixture(t, test.strategies)

			w := usageRequest(fixture.env, test.headers)

			assert.Equal(t, test.status, w.Code)
			assert.NotContains(t, w.Body.String(), "replicas", "a refused caller must not see the volume")
		})
	}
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
	assert.True(t, routeExists(t, newRouter(t, true), http.MethodGet, repoCachePath))
	assert.False(t, routeExists(t, newRouter(t, false), http.MethodGet, repoCachePath),
		"the usage must not be readable without an auth backend")
}

// usageRequest reads the cache usage with an OIDC session and any extra headers.
func usageRequest(env *Env, headers map[string]string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Get(repoCachePath, env.listRepoCaches)
	req := httptest.NewRequest(http.MethodGet, repoCachePath, nil)
	req.Header.Set(oidcHeader, "Bearer token")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestListRepoCaches(t *testing.T) {
	t.Run("lists the instance with its volume and cached repositories", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		fixture.env.sendHeartbeat()

		w := usageRequest(fixture.env, nil)

		require.Equal(t, http.StatusOK, w.Code)
		var response RepoCacheResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		require.Len(t, response.Replicas, 1)
		self := response.Replicas[0]
		assert.Equal(t, "aw-0", self.Name)
		require.NotNil(t, self.Usage)
		assert.Equal(t, 1, self.Usage.Repos)
		assert.Positive(t, self.Usage.TotalBytes)
		assert.Zero(t, fixture.counted, "reading the usage must not query the task state")
	})

	t.Run("lists an instance whose volume cannot be read, without the usage", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		notADirectory := filepath.Join(fixture.root, "file")
		require.NoError(t, os.WriteFile(notADirectory, []byte("x"), 0o600))
		fixture.env.repoCache = updater.NewRepoCacheGate(notADirectory)
		fixture.env.sendHeartbeat()

		w := usageRequest(fixture.env, nil)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t, `{"replicas":[{"name":"aw-0","usage":null,"purge_pending":false,"last_purge":null}]}`, w.Body.String())
	})

	t.Run("hides the cause of a failure", func(t *testing.T) {
		fixture := privilegedRepoCacheFixture(t)
		fixture.env.replicas = brokenReplicas{}

		w := usageRequest(fixture.env, nil)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.NotContains(t, w.Body.String(), "database down")
	})
}

func TestPurgeRepoCacheLogsTheUser(t *testing.T) {
	for name, tc := range map[string]struct {
		strategy auth.AuthStrategy
		want     string
	}{
		"named":   {strategy: privilegedStrategy("alice"), want: "user=alice"},
		"unnamed": {strategy: privilegedStrategy(""), want: "user=" + models.UnknownUser},
	} {
		t.Run(name, func(t *testing.T) {
			logs := &logBuffer{}
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			fixture := newRepoCacheFixture(t, map[string]auth.AuthStrategy{oidcHeader: tc.strategy})

			w := purgeRequest(fixture.env, nil)

			require.Equal(t, http.StatusAccepted, w.Code)
			assert.Contains(t, logs.String(), tc.want)
		})
	}
}
