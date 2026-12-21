package server

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/updater"
)

const repoCacheEndpoint = "/repo-cache"

// RepoCachePurgeResponse reports how many cached repository clones a purge removed.
type RepoCachePurgeResponse struct {
	Removed int `json:"removed"`
}

// purgeRepoCache godoc
// @Summary Purge the repository cache
// @Description Deletes every cached GitOps clone on the replica that serves the request.
// @Description Refused while a deployment with a valid credential is in progress. A
// @Description write-back that starts during the purge waits for it to finish.
// @Description Only available when OIDC auth is enabled; requires a privileged session.
// @Tags frontend
// @Success 200 {object} RepoCachePurgeResponse
// @Failure 401 {object} models.TaskStatus
// @Failure 409 {object} models.TaskStatus "a credentialed deployment or a purge is running"
// @Failure 500 {object} models.TaskStatus
// @Router /api/v1/repo-cache [delete]
func (env *Env) purgeRepoCache(w http.ResponseWriter, r *http.Request) {
	if !env.requireOIDCAuth(w, r) {
		return
	}

	username, _ := env.authenticator.IdentifyRequest(r, oidcHeader)

	removed, err := env.repoCache.Purge(env.hasDeploymentsInProgress)
	switch {
	case errors.Is(err, updater.ErrActiveTasks), errors.Is(err, updater.ErrPurgeInProgress):
		writeJSON(w, http.StatusConflict, models.TaskStatus{
			Status: "purge refused: " + err.Error(),
			Error:  err.Error(),
		})
		return
	case err != nil:
		slog.Error("failed to purge the repository cache", "user", username, "removed", removed, "error", err)
		writeJSON(w, http.StatusInternalServerError, models.TaskStatus{
			Status: "failed to purge the repository cache",
			Error:  internalErrorMessage,
		})
		return
	}

	slog.Info("repository cache purged", "user", username, "removed", removed)
	writeJSON(w, http.StatusOK, RepoCachePurgeResponse{Removed: removed})
}

// getRepoCacheUsage godoc
// @Summary Read the repository cache usage
// @Description Reports the size of the volume holding the GitOps cache and the number of
// @Description cached clones on the replica that serves the request.
// @Description Only available when OIDC auth is enabled; requires a privileged session.
// @Tags frontend
// @Produce json
// @Success 200 {object} updater.RepoCacheUsage
// @Failure 401 {object} models.TaskStatus
// @Failure 500 {object} models.TaskStatus
// @Router /api/v1/repo-cache [get]
func (env *Env) getRepoCacheUsage(w http.ResponseWriter, r *http.Request) {
	if !env.requireOIDCAuth(w, r) {
		return
	}

	usage, err := env.repoCache.Usage()
	if err != nil {
		slog.Error("failed to read the repository cache usage", "error", err)
		writeJSON(w, http.StatusInternalServerError, models.TaskStatus{
			Status: "failed to read the repository cache usage",
			Error:  internalErrorMessage,
		})
		return
	}

	writeJSON(w, http.StatusOK, usage)
}

// hasDeploymentsInProgress reports whether any replica runs a deployment with a valid credential.
// Others never touch the cache, and counting them would let anyone block a purge.
// The window ends a day ahead: a creation time may come from a clock running ahead.
func (env *Env) hasDeploymentsInProgress() (bool, error) {
	_, total, err := env.argo.State.GetTasks(models.TaskFilter{
		EndTime:       float64(time.Now().Add(24 * time.Hour).Unix()),
		Status:        models.StatusInProgressMessage,
		ValidatedOnly: true,
		Limit:         1,
	})
	if err != nil {
		return false, err
	}
	return total > 0, nil
}
