package server

import (
	"io"
	"net"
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
	t.Run("serves metrics on the bound port until closed", func(t *testing.T) {
		env := &Env{config: &config.ServerConfig{Host: "127.0.0.1", MetricsPort: "0"}}

		srv, err := env.StartMetricsServer()
		require.NoError(t, err)

		assert.Equal(t, 10*time.Second, srv.ReadHeaderTimeout)
		assert.Equal(t, 30*time.Second, srv.ReadTimeout)
		assert.Equal(t, 30*time.Second, srv.WriteTimeout)
		assert.Equal(t, 120*time.Second, srv.IdleTimeout)

		url := "http://" + srv.Addr + "/metrics"
		resp, err := http.Get(url) // #nosec G107 -- loopback address of the server under test
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Contains(t, string(body), "go_goroutines")

		require.NoError(t, srv.Close())

		_, err = http.Get(url) // #nosec G107 -- loopback address of the server under test
		assert.Error(t, err, "the listener must be gone after Close")
	})

	t.Run("reports a port already in use", func(t *testing.T) {
		taken, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = taken.Close() })

		_, port, err := net.SplitHostPort(taken.Addr().String())
		require.NoError(t, err)
		env := &Env{config: &config.ServerConfig{Host: "127.0.0.1", MetricsPort: port}}

		srv, err := env.StartMetricsServer()

		assert.Nil(t, srv)
		assert.ErrorContains(t, err, "address already in use")
	})
}
