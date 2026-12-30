package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/replica"
)

const repoCacheEndpoint = "/repo-cache"

// RepoCachePurgeResponse reports how many replicas were asked to purge their cache.
type RepoCachePurgeResponse struct {
	Requested int `json:"requested"`
}

// RepoCacheResponse lists the running replicas with their repository cache.
type RepoCacheResponse struct {
	Replicas []replica.Replica `json:"replicas"`
}

// purgeRepoCache godoc
// @Summary Purge the repository cache
// @Description Asks one running replica, or all of them, to delete every cached GitOps clone.
// @Description Each replica does so within seconds, once its running write-backs finish; the
// @Description outcome appears in the GET response.
// @Description Refused while a deployment with a valid credential is in progress. A
// @Description write-back that starts during the purge waits for it to finish.
// @Description Only available when OIDC auth is enabled; requires a privileged session.
// @Tags frontend
// @Param replica query string false "Replica to purge; all running ones when omitted"
// @Success 202 {object} RepoCachePurgeResponse
// @Failure 401 {object} models.TaskStatus
// @Failure 404 {object} models.TaskStatus "no such replica is running"
// @Failure 409 {object} models.TaskStatus "a credentialed deployment is running"
// @Failure 500 {object} models.TaskStatus
// @Router /api/v1/repo-cache [delete]
func (env *Env) purgeRepoCache(w http.ResponseWriter, r *http.Request) {
	if !env.requireOIDCAuth(w, r) {
		return
	}

	username := env.requestUsername(r)
	target := r.URL.Query().Get("replica")

	active, err := env.hasDeploymentsInProgress()
	if err != nil {
		slog.Error("failed to check for active deployments before a cache purge", "user", username, "error", err)
		writePurgeFailure(w)
		return
	}
	if active {
		const reason = "deployments are in progress"
		writeJSON(w, http.StatusConflict, models.TaskStatus{Status: "purge refused: " + reason, Error: reason})
		return
	}

	requested, err := env.replicas.RequestPurge(target)
	if err != nil {
		slog.Error("failed to request a repository cache purge", "user", username, "replica", target, "error", err)
		writePurgeFailure(w)
		return
	}
	if requested == 0 {
		const reason = "no such replica is running"
		writeJSON(w, http.StatusNotFound, models.TaskStatus{Status: "purge refused: " + reason, Error: reason})
		return
	}

	slog.Info("repository cache purge requested", "user", username, "replica", target, "requested", requested)
	writeJSON(w, http.StatusAccepted, RepoCachePurgeResponse{Requested: requested})
}

// writePurgeFailure answers 500 without the cause, which stays in the log.
func writePurgeFailure(w http.ResponseWriter) {
	writeJSON(w, http.StatusInternalServerError, models.TaskStatus{
		Status: "failed to request the repository cache purge",
		Error:  internalErrorMessage,
	})
}

// listRepoCaches godoc
// @Summary List the repository cache of every running replica
// @Description Reports, per running replica, the size of the volume holding the GitOps cache,
// @Description the number of cached clones, and the state of its last purge.
// @Description Only available when OIDC auth is enabled; requires a privileged session.
// @Tags frontend
// @Produce json
// @Success 200 {object} RepoCacheResponse
// @Failure 401 {object} models.TaskStatus
// @Failure 500 {object} models.TaskStatus
// @Router /api/v1/repo-cache [get]
func (env *Env) listRepoCaches(w http.ResponseWriter, r *http.Request) {
	if !env.requireOIDCAuth(w, r) {
		return
	}

	replicas, err := env.replicas.List()
	if err != nil {
		slog.Error("failed to list the running replicas", "error", err)
		writeJSON(w, http.StatusInternalServerError, models.TaskStatus{
			Status: "failed to read the repository cache usage",
			Error:  internalErrorMessage,
		})
		return
	}

	writeJSON(w, http.StatusOK, RepoCacheResponse{Replicas: replicas})
}

// hasDeploymentsInProgress reports whether any replica runs a deployment with a valid credential.
// Others never touch the cache, and counting them would let anyone block a purge.
// The window ends a day ahead: a creation time may come from a clock running ahead.
func (env *Env) hasDeploymentsInProgress() (bool, error) {
	_, total, err := env.argo.State.GetTasks(models.TaskFilter{
		EndTime:       float64(time.Now().Add(24 * time.Hour).Unix()),
		Statuses:      []string{models.StatusInProgressMessage},
		ValidatedOnly: true,
		Limit:         1,
	})
	if err != nil {
		return false, err
	}
	return total > 0, nil
}
