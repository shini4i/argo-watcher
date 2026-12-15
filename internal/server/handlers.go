package server

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/shini4i/argo-watcher/internal/argocd"
	"github.com/shini4i/argo-watcher/internal/auth"
	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/state"
)

var version = "local"

// parseFloatQuery reads a numeric query parameter, yielding 0 when it is absent,
// unparseable, or not finite. A present-but-invalid value is logged and then
// treated as absent: the list endpoints clamp their window rather than reject a
// caller.
func parseFloatQuery(query url.Values, name string) float64 {
	raw := query.Get(name)
	value, err := strconv.ParseFloat(raw, 64)
	// ParseFloat accepts "NaN" and "Inf", and every comparison against NaN is false,
	// so such a value slips past the window clamps. A finite one beyond the epoch
	// range does the same to the float-to-int64 conversion the state layer performs,
	// where the Go spec leaves an out-of-range result undefined.
	if err != nil || math.IsNaN(value) || math.Abs(value) > maxEpochSeconds {
		if raw != "" {
			slog.Debug("ignoring an invalid query parameter", "parameter", name, "value", raw)
		}
		return 0
	}
	return value
}

// parseIntQuery is parseFloatQuery for the integer paging parameters.
func parseIntQuery(query url.Values, name string) int {
	raw := query.Get(name)
	value, err := strconv.Atoi(raw)
	if err != nil {
		if raw != "" {
			slog.Debug("ignoring an invalid query parameter", "parameter", name, "value", raw)
		}
		return 0
	}
	return value
}

// maxEpochSeconds bounds the Unix timestamps the list endpoints accept. It is far
// past any real task (the year 33658) and far short of where a float64 stops
// converting to int64, which is what the state layer does with these values.
const maxEpochSeconds = 1e12

// maxTaskListLimit caps the page size accepted by GET /api/v1/tasks. The
// underlying backends treat limit <= 0 as "no LIMIT clause", which would let
// any caller drain the entire task table in a single request. The cap is
// applied at the HTTP boundary so the data layer stays simple.
const maxTaskListLimit = 1000

// maxTaskSearchLength caps the free-text search term accepted by
// GET /api/v1/tasks, so an unbounded pattern cannot be pushed into the
// per-row ILIKE the search compiles to. It mirrors the length limit on the
// app and author fields it matches against.
const maxTaskSearchLength = models.MaxTaskFieldLength

// maxAppSummaryWindow caps the look-back GET /api/v1/apps/summary will group
// over, in seconds. The queries carry no LIMIT and sort the whole window, so an
// unbounded one lets any reader make the database group every task ever stored.
// The Web UI never asks for more than 30 days.
const maxAppSummaryWindow = 90 * 24 * 60 * 60

// maxTaskTimeout caps the rollout window a submission may ask for, in seconds.
// Submission takes no credential, and the timeout decides how long the watcher
// polls ArgoCD for that one request (issue #562). Nothing else bounds it: the
// staleness sweep spares a task a replica is still monitoring.
const maxTaskTimeout = 24 * 60 * 60

// maxRequestBodyBytes caps the request body the API accepts. The submission
// endpoint stores what it is given and serves it back to every reader of the task
// list, so an oversized body is paid for many times over.
const maxRequestBodyBytes = 1 << 20

const (
	unauthorizedMessage = "You are not authorized to perform this action"
	// providerUnavailableMessage is the 503 status for a credential that could not be
	// judged at all, as distinct from one that was rejected.
	providerUnavailableMessage = "authentication provider unavailable"
	// internalErrorMessage is the client-facing text for a failure whose real cause
	// stays in the server log.
	internalErrorMessage = "internal server error"
	// oidcHeader carries the OIDC bearer token for privileged
	// (deploy-lock/rollback) requests.
	oidcHeader = "Oidc-Authorization"
)

// payloadRejectionStatus maps a rejected request body to its status code: a body
// stopped by the size cap is 413, anything else the decoder or the validator
// refused is the 406 clients already handle.
func payloadRejectionStatus(err error) int {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge
	}

	return http.StatusNotAcceptable
}

// getVersion godoc
// @Summary Get the version of the server
// @Description Get the version of the server
// @Tags frontend
// @Success 200 {string} string
// @Failure 401 {object} models.TaskStatus "no credential, or the credential was rejected (only when OIDC auth is enabled)"
// @Failure 503 {object} models.TaskStatus "the OIDC provider could not be consulted; retry"
// @Router /api/v1/version [get]
func (env *Env) getVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, version)
}

// addTask godoc
// @Summary Add a new task
// @Description Add a new task
// @Tags backend
// @Accept json
// @Produce json
// @Param task body models.Task true "Task"
// @Success 202 {object} models.TaskStatus
// @Failure 401 {object} models.TaskStatus
// @Failure 406 {object} models.TaskStatus
// @Failure 413 {object} models.TaskStatus "the request body is larger than the server accepts"
// @Failure 429 {object} models.TaskStatus "MAX_ANONYMOUS_ROLLOUTS anonymous rollouts in progress"
// @Failure 503 {object} models.TaskStatus "credential uncheckable, or cache purge running; retry"
// @Router /api/v1/tasks [post]
func (env *Env) addTask(w http.ResponseWriter, r *http.Request) {
	var task models.Task

	err := bindJSON(r, &task)
	if err != nil {
		slog.Error("failed to parse task payload", "error", err)
		writeJSON(w, payloadRejectionStatus(err), models.TaskStatus{
			Status: "invalid payload",
			Error:  err.Error(),
		})
		return
	}

	// reject deploys while a lockdown (manual or scheduled) is active
	if env.lockdown.IsLocked() {
		slog.Warn("deploy lock is set, rejecting the task")
		writeJSON(w, http.StatusNotAcceptable, models.TaskStatus{
			Status: "rejected",
			Error:  "lockdown is active, deployments are not accepted",
		})
		return
	}

	if env.repoCache.Purging() {
		slog.Warn("repository cache purge is running, rejecting the task", "app", task.App)
		writeJSON(w, http.StatusServiceUnavailable, models.TaskStatus{
			Status: "rejected",
			Error:  "the repository cache is being purged, deployments are not accepted; retry shortly",
		})
		return
	}

	// Scoped to the requested application: an application deploy token, and a JWT
	// carrying allowed_apps or allowed_app_prefixes, authorize only what they cover.
	tokenValid, err := env.authenticator.ValidateForApp(r, task.App)
	if errors.Is(err, auth.ErrProviderUnavailable) {
		// The credential could not be judged at all. Accepting the task as
		// uncredentialed would skip the write-back and fail the rollout blaming the
		// image, so refuse and let the client retry.
		slog.Error("rejecting task: authentication provider unavailable", "app", task.App, "error", err)
		writeJSON(w, http.StatusServiceUnavailable, models.TaskStatus{
			Status: providerUnavailableMessage,
			Error:  err.Error(),
		})
		return
	}
	if err != nil {
		// A non-nil error means the strategy was invoked and rejected the
		// token: a client mistake, not a server failure. Return 401 with
		// the reason so the client can show something actionable.
		slog.Warn("rejecting task", "error", err)
		writeJSON(w, http.StatusUnauthorized, models.TaskStatus{
			Status: unauthorizedMessage,
			Error:  err.Error(),
		})
		return
	}

	task.Validated = tokenValid

	// Resolve the rollout window now, while this replica's configuration is the one
	// that applies. Left at zero it would mean "whatever the default is", and a task
	// resumed by a replica configured differently — during a rollout that changes
	// DEPLOYMENT_TIMEOUT, say — would silently be judged against the new value
	// instead of the one it was accepted under.
	if task.Timeout <= 0 {
		task.Timeout = int(env.config.DeploymentTimeout)
	}
	if task.Timeout > maxTaskTimeout {
		slog.Warn("clamping the requested task timeout", "requested_seconds", task.Timeout, "timeout_seconds", maxTaskTimeout)
		task.Timeout = maxTaskTimeout
	}

	// Submission takes no credential, so without a cap any caller could start an
	// unbounded number of rollout monitors, each polling ArgoCD for up to a day.
	// Credentialed tasks are never refused: a flood of anonymous ones must not lock out
	// pipelines that present a token.
	holdsSlot := false
	if !task.Validated && env.anonymousRollouts != nil {
		select {
		case env.anonymousRollouts <- struct{}{}:
			holdsSlot = true
		default:
			slog.Warn("rejecting task: anonymous rollout cap reached", "app", task.App, "cap", cap(env.anonymousRollouts))
			writeJSON(w, http.StatusTooManyRequests, models.TaskStatus{
				Status: "rejected",
				Error:  "too many deployments without a credential are in progress (MAX_ANONYMOUS_ROLLOUTS); retry later or present a deploy token",
			})
			return
		}
	}
	release := func() {
		if holdsSlot {
			<-env.anonymousRollouts
		}
	}

	newTask, err := env.argo.AddTask(task)
	if err != nil {
		release()
		slog.Error("failed to add task", "error", err)
		// Submission takes no credential, so a backend failure's driver text must not
		// travel with the response. Every other cause here names a client mistake.
		message := err.Error()
		if errors.Is(err, argocd.ErrTaskHistoryUnavailable) {
			message = internalErrorMessage
		}
		writeJSON(w, http.StatusServiceUnavailable, models.TaskStatus{
			Status: "down",
			Error:  message,
		})
		return
	}

	go func() {
		defer release()
		env.updater.WaitForRollout(*newTask, false, env.handsOverOnShutdown)
	}()

	writeJSON(w, http.StatusAccepted, models.TaskStatus{
		Id:     newTask.Id,
		Status: models.StatusAccepted,
	})
}

// getState godoc
// @Summary Get state content
// @Description Get all tasks that match the provided parameters
// @Tags backend, frontend
// @Param app query string false "App name"
// @Param status query string false "Task status (e.g. 'in progress', 'failed', 'deployed', 'cancelled')"
// @Param search query string false "Substring of app, author or image:tag"
// @Param author query string false "Exact author, case-insensitive"
// @Param from_timestamp query int true "From timestamp" default(1648390029)
// @Param to_timestamp query int false "To timestamp"
// @Param limit query int false "Maximum number of tasks to return (1-1000, defaults to 1000)"
// @Param offset query int false "Number of tasks to skip before returning results"
// @Success 200 {object} models.TasksResponse "tasks, or an error field when unreadable"
// @Failure 401 {object} models.TaskStatus "no credential, or the credential was rejected (only when OIDC auth is enabled)"
// @Failure 503 {object} models.TaskStatus "the OIDC provider could not be consulted; retry"
// @Router /api/v1/tasks [get]
func (env *Env) getState(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	startTime := parseFloatQuery(query, "from_timestamp")
	endTime := parseFloatQuery(query, "to_timestamp")
	if endTime == 0 {
		endTime = float64(time.Now().Unix())
	}
	app := query.Get("app")
	status := query.Get("status")
	if status != "" && !models.IsAllowedTaskStatus(status) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported status filter"})
		return
	}

	search := strings.TrimSpace(query.Get("search"))
	if utf8.RuneCountInString(search) > maxTaskSearchLength {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "search term too long"})
		return
	}

	author := strings.TrimSpace(query.Get("author"))
	if utf8.RuneCountInString(author) > models.MaxTaskFieldLength {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "author too long"})
		return
	}

	limit := parseIntQuery(query, "limit")
	offset := parseIntQuery(query, "offset")
	if limit <= 0 || limit > maxTaskListLimit {
		limit = maxTaskListLimit
	}
	if offset < 0 {
		offset = 0
	}

	writeJSON(w, http.StatusOK, env.argo.GetTasks(models.TaskFilter{
		StartTime: startTime,
		EndTime:   endTime,
		App:       app,
		Status:    status,
		Search:    search,
		Author:    author,
		Limit:     limit,
		Offset:    offset,
	}))
}

// getAppSummaries godoc
// @Summary Per-application summary of a time window
// @Description Aggregates the window by application: counts, median duration, recent outcomes.
// @Tags frontend
// @Param from_timestamp query int true "From timestamp" default(1648390029)
// @Param to_timestamp query int false "To timestamp"
// @Success 200 {object} models.AppSummariesResponse
// @Failure 401 {object} models.TaskStatus "no credential, or it was rejected (OIDC only)"
// @Failure 503 {object} models.TaskStatus "the OIDC provider could not be consulted; retry"
// @Router /api/v1/apps/summary [get]
func (env *Env) getAppSummaries(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	startTime := parseFloatQuery(query, "from_timestamp")
	endTime := parseFloatQuery(query, "to_timestamp")
	if endTime == 0 {
		endTime = float64(time.Now().Unix())
	}

	// An absent, unparseable or over-long look-back is clamped rather than
	// rejected, so a caller always gets the widest window it may have.
	if earliest := endTime - maxAppSummaryWindow; startTime < earliest {
		startTime = earliest
	}

	writeJSON(w, http.StatusOK, env.argo.GetAppSummaries(models.TaskFilter{
		StartTime: startTime,
		EndTime:   endTime,
	}))
}

// getTaskStatus godoc
// @Summary Get the status of a task
// @Description Get the status of a task
// @Param id path string true "Task id" default(9185fae0-add5-11ec-87f3-56b185c552fa)
// @Tags backend
// @Produce json
// @Success 200 {object} models.TaskStatus
// @Failure 404 {object} models.TaskStatus
// @Failure 500 {object} models.TaskStatus
// @Router /api/v1/tasks/{id} [get]
func (env *Env) getTaskStatus(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	task, err := env.argo.State.GetTask(id)

	if err != nil {
		if errors.Is(err, state.ErrTaskNotFound) {
			writeJSON(w, http.StatusNotFound, models.TaskStatus{
				Id:    id,
				Error: "task not found",
			})
			return
		}
		// Any other error is a backend failure (e.g. the database is
		// unreachable). Return 500 so it surfaces in metrics and alerting
		// instead of masquerading as a missing task, and keep the internal
		// detail out of the client response.
		slog.Error("failed to retrieve task", "id", id, "error", err)
		writeJSON(w, http.StatusInternalServerError, models.TaskStatus{
			Id:    id,
			Error: internalErrorMessage,
		})
	} else {
		setTaskApp(r, task.MetricApp())
		writeJSON(w, http.StatusOK, models.TaskStatus{
			Id:               task.Id,
			Created:          task.Created,
			Updated:          task.Updated,
			App:              task.App,
			Author:           task.Author,
			Project:          task.Project,
			Images:           task.Images,
			Status:           task.Status,
			StatusReason:     task.StatusReason,
			IsRollback:       task.IsRollback,
			RollbackTargetId: task.RollbackTargetId,
		})
	}
}

// Causes reported by the readiness probe. They are the response body only; the
// status code is what an orchestrator acts on.
const (
	reasonDraining         = "shutting down"
	reasonStateUnreachable = "state backend unreachable"
)

// livez godoc
// @Summary Liveness probe
// @Description Report whether the process itself is still serving. It checks no dependency, because a restart — the only remedy a failing liveness probe triggers — cannot fix one.
// @Tags service
// @Produce json
// @Success 200 {object} models.HealthStatus
// @Router /livez [get]
func (env *Env) livez(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, models.HealthStatus{Status: "up"})
}

// readyz godoc
// @Summary Readiness probe
// @Description Report whether this instance should receive traffic: down while shutting down, and down when the state backend is unreachable. ArgoCD reachability is deliberately excluded — the API and Web UI must keep serving task history and the unreachable banner during an ArgoCD outage (see /api/v1/reachability).
// @Tags service
// @Produce json
// @Success 200 {object} models.HealthStatus
// @Failure 503 {object} models.HealthStatus
// @Router /readyz [get]
func (env *Env) readyz(w http.ResponseWriter, _ *http.Request) {
	// Ordered so a drain is reported as a drain: once shutdown starts the state
	// backend is irrelevant, and reporting it would mislabel a planned rollout as an
	// outage.
	if env.isDraining() {
		writeJSON(w, http.StatusServiceUnavailable, models.HealthStatus{Status: "down", Reason: reasonDraining})
		return
	}

	if !env.argo.SimpleHealthCheck() {
		writeJSON(w, http.StatusServiceUnavailable, models.HealthStatus{Status: "down", Reason: reasonStateUnreachable})
		return
	}

	writeJSON(w, http.StatusOK, models.HealthStatus{Status: "up"})
}

// getConfig godoc
// @Summary Get the configuration of the server (excluding sensitive data)
// @Description Get the configuration of the server (excluding sensitive data)
// @Tags backend
// @Produce json
// @Success 200 {object} config.ServerConfig
// @Router /api/v1/config [get]
func (env *Env) getConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, env.config)
}

// requireOIDCAuth reports whether the request may perform a privileged action,
// writing the rejection itself when it may not (see writeAuthRejection). It
// demands the OIDC token from the Oidc-Authorization header, which alone carries
// privileged-group membership. With OIDC disabled it always passes.
func (env *Env) requireOIDCAuth(w http.ResponseWriter, r *http.Request) bool {
	if !env.config.OIDC.Enabled {
		return true
	}

	valid, err := env.validateToken(r, oidcHeader)
	if valid {
		return true
	}

	writeAuthRejection(w, r, err, "request", headerCredentialHint)
	return false
}

// requireAuthenticatedRead returns middleware that rejects reads carrying no valid
// credential once OIDC auth is enabled; with OIDC disabled it is a no-op. Any
// configured credential is accepted — an OIDC session, the deploy token or a CI JWT
// — because reads are deliberately not restricted to OIDC_PRIVILEGED_GROUPS.
func (env *Env) requireAuthenticatedRead() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !env.config.OIDC.Enabled {
				next.ServeHTTP(w, r)
				return
			}

			valid, err := env.authenticator.AuthenticateRequest(r)
			if valid {
				next.ServeHTTP(w, r)
				return
			}

			writeAuthRejection(w, r, err, "read", headerCredentialHint)
		})
	}
}

// countUnauthenticatedRead returns middleware that counts reads arriving with no
// credential while OIDC auth is enabled. It never blocks: the route it guards is open
// on purpose, and the count is the migration signal for closing it later.
//
// It tests for presence rather than validity so the guarded endpoint — polled for the
// whole length of every deployment — never waits on the provider, and so an expired
// token cannot inflate the number whose fall to zero licenses that closure.
//
// The count is recorded after the handler, which is what names the application behind
// the read: a fleet-wide total says a migration is unfinished, the app label says
// whose pipeline to go and upgrade.
func (env *Env) countUnauthenticatedRead() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !env.config.OIDC.Enabled || env.hasCredential(r) {
				next.ServeHTTP(w, r)
				return
			}

			labelled, holder := withTaskAppLabel(r)

			next.ServeHTTP(w, labelled)

			app := holder.app
			if app == "" {
				app = models.UnknownApp
			}
			env.metrics.AddUnauthenticatedRead(routePattern(labelled), app)
		})
	}
}

// hasCredential reports whether the request carries a value some configured strategy
// would actually evaluate, saying nothing about whether it is valid. Presence alone
// would count a header nobody reads, letting unauthenticated_reads fall to zero while
// the callers that closing the endpoint would break are still polling.
func (env *Env) hasCredential(request *http.Request) bool {
	for header, strategy := range env.strategies {
		token := auth.ParseAuthToken(request, header)
		if token == "" {
			continue
		}

		if matcher, ok := strategy.(auth.TokenMatcher); ok && !matcher.Handles(token) {
			continue
		}

		return true
	}

	return false
}

// validateToken validates the incoming request using the configured authentication strategies.
// When allowedAuthStrategy is empty, the validation delegates to the default authenticator,
// which returns the last validation error when no strategies succeed. When allowedAuthStrategy
// is provided, validation is restricted to that specific strategy header via the authenticator.
func (env *Env) validateToken(r *http.Request, allowedAuthStrategy string) (bool, error) {
	if allowedAuthStrategy == "" {
		return env.authenticator.Validate(r)
	}

	return env.authenticator.ValidateStrategy(r, allowedAuthStrategy)
}
