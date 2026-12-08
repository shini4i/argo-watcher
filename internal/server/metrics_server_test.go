package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/config"
)

func TestMetricsRouter(t *testing.T) {
	env := &Env{config: &config.ServerConfig{}}
	router := env.CreateMetricsRouter()

	t.Run("serves metrics without a credential", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "go_goroutines")
	})

	t.Run("is GET-only", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/metrics", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})

	t.Run("serves nothing else", func(t *testing.T) {
		for _, path := range []string{"/", "/api/v1/tasks", "/livez"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			assert.Equal(t, http.StatusNotFound, w.Code, path)
		}
	})
}

func TestStartMetricsServer(t *testing.T) {
	env := &Env{config: &config.ServerConfig{Host: "127.0.0.1", Port: "8080", MetricsPort: "9101"}}
	router := env.CreateMetricsRouter()

	srv := env.StartMetricsServer(router)

	assert.Equal(t, "127.0.0.1:9101", srv.Addr)
	assert.Equal(t, router, srv.Handler)
	assert.Equal(t, 10*time.Second, srv.ReadHeaderTimeout)
	assert.Equal(t, 30*time.Second, srv.ReadTimeout)
	assert.Equal(t, 30*time.Second, srv.WriteTimeout)
	assert.Equal(t, 120*time.Second, srv.IdleTimeout)
}
