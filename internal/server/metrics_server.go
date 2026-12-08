package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// CreateMetricsRouter returns the handler for the metrics port. It serves only
// GET /metrics, which stays unauthenticated because Prometheus cannot perform an
// OIDC flow; keeping it off the API port is what keeps it out of the ingress.
func (env *Env) CreateMetricsRouter() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	return mux
}

// StartMetricsServer creates and returns an HTTP server for the metrics port,
// bound to the same host as the API. The caller starts and stops it.
func (env *Env) StartMetricsServer(handler http.Handler) *http.Server {
	bind := fmt.Sprintf("%s:%s", env.config.Host, env.config.MetricsPort)
	slog.Debug("metrics listening", "address", bind)
	return &http.Server{
		Addr:              bind,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second, // Prevent Slowloris attacks
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}
