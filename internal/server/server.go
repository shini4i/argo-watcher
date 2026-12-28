package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/shini4i/argo-watcher/internal/apptoken"
	"github.com/shini4i/argo-watcher/internal/argocd"
	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/lock"
	prom "github.com/shini4i/argo-watcher/internal/prometheus"
	"github.com/shini4i/argo-watcher/internal/replica"
	"github.com/shini4i/argo-watcher/internal/state"
	"github.com/shini4i/argo-watcher/internal/updater"
)

const (
	// shutdownBudget is the total wall-clock allowance for the whole shutdown
	// sequence. It must stay below the pod's terminationGracePeriodSeconds
	// (Kubernetes defaults to 30s) so every phase — including the batch write-back
	// drain that runs last — gets to finish before the kubelet sends SIGKILL.
	shutdownBudget = 25 * time.Second
	// readinessDrainDelay is how long the process keeps serving after its readiness
	// probe starts answering 503, before the listener closes. Removing a pod from a
	// Service is asynchronous — kube-proxy and ingress controllers keep sending
	// traffic for a short while after the endpoint is marked not-ready — so closing
	// the listener immediately drops that traffic. It is charged to shutdownBudget
	// rather than added on top, so the sequence still fits the pod grace period.
	readinessDrainDelay = 5 * time.Second
	// httpDrainBudget caps the HTTP-request drain so the phases after it are not
	// starved. argo-watcher's handlers are short (task list, add task) and finish
	// well inside it; long-lived WebSocket connections are hijacked and drained
	// separately.
	httpDrainBudget = 5 * time.Second
)

type Server struct {
	router      http.Handler
	updater     *argocd.ArgoStatusUpdater
	env         *Env
	probeCancel context.CancelFunc
	// closeLockPool releases the advisory-lock connection pool. Nil with in-memory state.
	closeLockPool func() error
	// drainDelay is how long shutdown waits after failing readiness before closing
	// the listener. NewServer sets it to readinessDrainDelay; tests shorten it.
	drainDelay time.Duration
}

// NewServer creates a new server instance with the given configuration and prometheus registerer.
func NewServer(serverConfig *config.ServerConfig, reg prometheus.Registerer) (*Server, error) {
	metrics := prom.NewMetrics(reg)

	api := argocd.NewArgoApi()
	if err := api.Init(serverConfig); err != nil {
		return nil, err
	}

	s, err := state.NewState(serverConfig)
	if err != nil {
		return nil, err
	}
	go state.RunObsoleteTaskSweep(s, state.ObsoleteTaskCheckInterval)

	argo := &argocd.Argo{}
	argo.Init(s, api, metrics)

	// The distributed Postgres locker and the shared deploy lock both require the
	// Postgres state; otherwise fall back to in-memory equivalents, which are
	// correct for a single replica only.
	var locker lock.Locker
	var closeLockPool func() error
	// The returned Server takes the pool over; until it does, every error return
	// below would leak it, and a caller that retries startup accumulates connections.
	handedOver := false
	defer func() {
		if closeLockPool != nil && !handedOver {
			_ = closeLockPool()
		}
	}()
	var deployLockStore lock.DeployLockStore
	var replicas replica.Store
	hostname, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("could not determine the hostname that names this replica: %w", err)
	}
	// Nil unless the state is Postgres, which turns application deploy tokens off:
	// they must survive a restart and be visible to every replica.
	var appTokenStore apptoken.Store
	if serverConfig.StateType == "postgres" {
		pgState, ok := s.(*state.PostgresState)
		if !ok {
			return nil, fmt.Errorf("state type is postgres but state object is not a PostgresState instance (got %T)", s)
		}
		db := pgState.GetDB()
		if db == nil {
			return nil, fmt.Errorf("could not get a valid DB connection from the postgres state")
		}
		// The locker gets its own pool on purpose: a lock holder keeps its
		// connection for the whole write-back, and that write-back queries this
		// state, so sharing one bounded pool would let holders starve themselves.
		locker, closeLockPool, err = lock.NewPostgresLockerPool(serverConfig.Db.DSN)
		if err != nil {
			return nil, err
		}
		deployLockStore = lock.NewPostgresDeployLockStore(db)
		appTokenStore = apptoken.NewPostgresStore(db)
		replicas = replica.NewPostgresStore(db, hostname)
		slog.Info("Using Postgres advisory locks for distributed locking and a shared deploy lock.")
	} else {
		locker = lock.NewInMemoryLocker()
		deployLockStore = lock.NewInMemoryDeployLockStore()
		replicas = replica.NewInMemoryStore(hostname)
		slog.Warn("Using in-memory lock and deploy lock. This is not suitable for HA setups.")
	}

	// Batch write-back settings are parsed independently of the full git config so
	// servers that do not use git write-back (no SSH_KEY_PATH) still start.
	batchConfig, err := updater.NewBatchConfig()
	if err != nil {
		return nil, err
	}

	// Every write-back runs inside the locker, so wrapping it lets a purge wait for them.
	repoCache := updater.NewRepoCacheGate(serverConfig.RepoCachePath)
	locker = repoCache.Guard(locker)

	statusUpdater := &argocd.ArgoStatusUpdater{}
	err = statusUpdater.Init(*argo, argocd.ArgoStatusUpdaterConfig{
		RetryAttempts:       serverConfig.GetRetryAttempts(),
		RetryDelay:          argocd.ArgoSyncRetryDelay,
		RegistryProxyURL:    serverConfig.RegistryProxyUrl,
		RepoCachePath:       serverConfig.RepoCachePath,
		AcceptSuspended:     serverConfig.AcceptSuspendedApp,
		RefreshApp:          serverConfig.ArgoRefreshApp,
		DegradedGracePeriod: time.Duration(serverConfig.DegradedGracePeriod) * time.Second,
		WebhookConfig:       &serverConfig.Webhook,
		MattermostConfig:    &serverConfig.Mattermost,
		Locker:              locker,
		BatchWriteBack:      batchConfig.Enabled,
		BatchMaxSize:        batchConfig.MaxSize,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to initialize the argo updater: %w", err)
	}

	env, err := NewEnv(serverConfig, argo, metrics, statusUpdater, deployLockStore, appTokenStore)
	if err != nil {
		return nil, err
	}
	env.repoCache = repoCache
	env.replicas = replicas

	router := env.CreateRouter()

	// Keep the argocd_unavailable metric fresh via a background probe. The task
	// list read path no longer performs an ArgoCD check (so it can't hang on an
	// outage), so this is the only ambient refresher of that gauge. Tie it to a
	// cancellable context so graceful shutdown (and test teardown) can stop the
	// goroutine instead of leaking it. Launched last, past every early-return
	// error path, so the cancel is always owned by the returned Server.
	probeCtx, probeCancel := context.WithCancel(context.Background())
	go argo.StartLivenessProbe(probeCtx, argocd.ArgoLivenessProbeInterval)

	// Stops exporting the series of applications that went idle, such as review
	// environments that never deploy again. Shares the probe's lifetime.
	if serverConfig.MetricsAppIdleTTL > 0 {
		go metrics.RunAppExpiry(probeCtx, serverConfig.MetricsAppExpiryInterval, serverConfig.MetricsAppIdleTTL)
	}

	handedOver = true

	return &Server{
		router:        router,
		updater:       statusUpdater,
		env:           env,
		probeCancel:   probeCancel,
		closeLockPool: closeLockPool,
		drainDelay:    readinessDrainDelay,
	}, nil
}

// Run starts the API and metrics HTTP servers, shuts down gracefully on
// SIGINT/SIGTERM, and exits with status 1 when serve reports a failure.
func (s *Server) Run() {
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	if code := s.serve(quit); code != 0 {
		os.Exit(code)
	}
}

// serve runs both HTTP servers until stop delivers a signal or the metrics server
// fails, then runs the shutdown sequence. It returns the process exit code: 0 after
// a signal, 1 when the metrics port cannot be bound or the metrics server dies.
func (s *Server) serve(stop <-chan os.Signal) int {
	slog.Info("Starting web server")

	// Bound first: a taken port then fails startup before anything else is running.
	metricsSrv, metricsErr, err := s.env.StartMetricsServer()
	if err != nil {
		slog.Error("failed to start metrics server", "error", err)
		if s.probeCancel != nil {
			s.probeCancel()
		}
		if s.closeLockPool != nil {
			if err := s.closeLockPool(); err != nil {
				slog.Error("failed to close the advisory-lock connection pool", "error", err)
			}
		}
		return 1
	}

	srv := s.env.StartRouter(s.router)

	// The only notifier of deploy-lock changes to Web UI clients — manual locks
	// (including ones set through another replica), schedule boundaries and override
	// expiry alike. Must always run; see StartLockdownWatcher.
	s.env.StartLockdownWatcher()

	// Notify clients when ArgoCD reachability changes so the frontend can show
	// or hide the "ArgoCD unreachable" banner (issue #498).
	s.env.StartArgoWatcher()

	// Take over deployments whose replica stopped monitoring them, so losing a pod
	// mid-rollout costs a few seconds of unattended time rather than the whole
	// deployment (issue #152).
	s.env.StartTaskReaper()

	// List this instance with its cache usage, and carry out the purges asked of it.
	s.env.StartReplicaReporter()

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("failed to start server", "error", err)
			os.Exit(1)
		}
	}()

	// A dead metrics listener drains like a SIGTERM, then exits non-zero so the
	// pod restarts instead of running unobserved.
	exitCode := 0
	select {
	case <-stop:
	case err := <-metricsErr:
		slog.Error("stopping because the metrics server failed", "error", err)
		exitCode = 1
	}

	slog.Info("shutting down server...")

	if s.probeCancel != nil {
		s.probeCancel()
	}

	s.shutdown(srv)

	// Closed last so the drain phases stay observable. A scrape cut off here is
	// harmless; Prometheus retries on its next interval.
	if err := metricsSrv.Close(); err != nil {
		slog.Error("failed to close the metrics server", "error", err)
	}

	slog.Info("server exited")

	return exitCode
}

// httpShutdowner is the one method of *http.Server the shutdown sequence needs.
// Narrowing it to an interface is what lets the phase budgeting be tested without
// binding a listener or waiting out a real drain.
type httpShutdowner interface {
	Shutdown(ctx context.Context) error
}

// shutdown runs the ordered drain phases: fail readiness so no new traffic is
// routed here, then outstanding HTTP requests, then WebSocket goroutines, then
// queued git write-backs.
//
// Failing readiness before touching the listener is what keeps a rolling update
// from resetting connections: the endpoint removal it triggers is asynchronous, so
// the process must stay up long enough for that removal to propagate.
//
// Stop accepting new connections next and let outstanding HTTP requests drain,
// then shut down the WebSocket goroutines. Closing the listener before env.Shutdown
// means new handshakes can no longer arrive, which is what keeps a WebSocket handler
// from calling connWg.Add(1) after env.Shutdown has begun waiting on connWg (a
// WaitGroup misuse that could panic during shutdown). The handler registers before it
// upgrades, while net/http still counts the request as active, so srv.Shutdown waits
// for handshakes that are in flight. The one remaining way to overlap the two is a
// handshake still running when httpDrainBudget expires, since srv.Shutdown then
// returns with that handler outstanding. Hijacked WebSocket connections are not
// waited on by srv.Shutdown; they are drained by env.Shutdown.
//
// The phases run in sequence and share one deadline, so their total cannot exceed
// shutdownBudget. It must stay inside terminationGracePeriodSeconds: a SIGKILL partway
// through defeats the phase that matters most (draining queued git write-backs, last
// in line).
//
// No phase failure short-circuits the sequence: a forced HTTP shutdown is logged and
// the later phases still get their share, because dropping a queued commit over an
// unrelated stuck HTTP request would be the worse outcome.
func (s *Server) shutdown(srv httpShutdowner) {
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownBudget)
	defer cancelShutdown()

	// Phase 0: report not-ready and give the orchestrator time to stop routing new
	// requests here. The process keeps serving normally throughout — this window is
	// spent staying up, not winding down.
	s.env.beginDraining()
	if s.drainDelay > 0 {
		slog.Info("readiness reported down, waiting for traffic to be routed away", "delay", s.drainDelay)
		select {
		case <-time.After(s.drainDelay):
		case <-shutdownCtx.Done():
		}
	}

	httpCtx, cancelHTTP := context.WithTimeout(shutdownCtx, httpDrainBudget)
	err := srv.Shutdown(httpCtx)
	cancelHTTP()
	if err != nil {
		slog.Error("server forced to shutdown", "error", err)
	}

	wsCtx, cancelWS := context.WithTimeout(shutdownCtx, shutdownTimeout)
	s.env.Shutdown(wsCtx)
	cancelWS()

	// Phase 3: wait for in-flight git write-backs so a commit is not abandoned midway.
	// Gets whatever the earlier phases left of the budget. In batch mode Close also stops
	// retry loops at their next boundary, which does not bound one attempt or the number
	// of queued batches (see Batcher.Close).
	if s.updater != nil {
		s.updater.Close(shutdownCtx)
	}

	// Phase 4: hand the rollouts this replica was watching to the others. The
	// monitoring goroutines are about to die with the process, and without this
	// their tasks would sit unattended until their leases lapse. Last, so a
	// surviving replica does not resume a write-back the drain above is still
	// flushing. No-op with in-memory state, where nothing else can pick them up.
	s.env.releaseTaskLeases()

	// Last of all. A holder still in flight keeps its checked-out connection through
	// COMMIT — Close does not interrupt one — and a waiter whose next probe fails is
	// absorbed by WaitForRollout's draining arm, which writes no status. Safe only
	// because the process exits straight after this.
	if s.closeLockPool != nil {
		if err := s.closeLockPool(); err != nil {
			slog.Error("failed to close the advisory-lock connection pool", "error", err)
		}
	}
}
