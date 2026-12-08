package server

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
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

// StartMetricsServer binds METRICS_PORT on the API's host, returning a bind failure as
// the error, and serves CreateMetricsRouter on it in the background. The returned
// server's Addr is the bound address; the caller stops it with Close. The channel
// delivers a later serving failure, and stays silent after a Close.
func (env *Env) StartMetricsServer() (*http.Server, <-chan error, error) {
	listener, err := net.Listen("tcp", fmt.Sprintf("%s:%s", env.config.Host, env.config.MetricsPort))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to bind the metrics port: %w", err)
	}
	slog.Debug("metrics listening", "address", listener.Addr().String())

	srv := &http.Server{
		Addr:              listener.Addr().String(),
		Handler:           env.CreateMetricsRouter(),
		ReadHeaderTimeout: 10 * time.Second, // Prevent Slowloris attacks
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	return srv, serveInBackground(srv, listener), nil
}

// serveInBackground runs srv on listener in a goroutine. The returned channel
// receives the error if Serve fails for any reason other than srv being closed.
func serveInBackground(srv *http.Server, listener net.Listener) <-chan error {
	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("metrics server stopped: %w", err)
		}
	}()
	return serveErr
}
