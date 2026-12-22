package server

import (
	"log/slog"
	"net/http"

	"github.com/shini4i/argo-watcher/internal/models"
)

// This handler deliberately does not push the new state to WebSocket clients.
// StartLockdownWatcher is the single notifier — it compares each poll against the
// state it last broadcast, and a push from here would leave that baseline stale
// (see TestDeployLockNotifiedOnlyByWatcher).
//
// SetDeployLock godoc
// @Summary Set deploy lock
// @Description Set deploy lock. Only available when OIDC auth is enabled; requires a valid OIDC session.
// @Tags frontend
// @Success 200 {string} string
// @Failure 401 {object} models.TaskStatus
// @Failure 500 {object} models.TaskStatus
// @Router /api/v1/deploy-lock [post]
func (env *Env) SetDeployLock(w http.ResponseWriter, r *http.Request) {
	if !env.requireOIDCAuth(w, r) {
		return
	}

	if err := env.lockdown.SetLock(); err != nil {
		// The caller must not believe deployments are frozen when they are not.
		slog.Error("failed to set deploy lock", "error", err)
		writeJSON(w, http.StatusInternalServerError, models.TaskStatus{
			Status: "failed to set deploy lock",
			Error:  internalErrorMessage,
		})
		return
	}

	slog.Debug("deploy lock is set")

	writeJSON(w, http.StatusOK, "deploy lock is set")
}

// ReleaseDeployLock godoc
// @Summary Release deploy lock
// @Description Release deploy lock. Only available when OIDC auth is enabled; requires a valid OIDC session.
// @Tags frontend
// @Success 200 {string} string
// @Failure 401 {object} models.TaskStatus
// @Failure 500 {object} models.TaskStatus
// @Router /api/v1/deploy-lock [delete]
func (env *Env) ReleaseDeployLock(w http.ResponseWriter, r *http.Request) {
	if !env.requireOIDCAuth(w, r) {
		return
	}

	if err := env.lockdown.ReleaseLock(); err != nil {
		slog.Error("failed to release deploy lock", "error", err)
		writeJSON(w, http.StatusInternalServerError, models.TaskStatus{
			Status: "failed to release deploy lock",
			Error:  internalErrorMessage,
		})
		return
	}

	slog.Debug("deploy lock is released")

	writeJSON(w, http.StatusOK, "deploy lock is released")
}

// isDeployLockSet godoc
// @Summary Check if deploy lock is set
// @Description Check if deploy lock is set
// @Tags frontend
// @Success 200 {boolean} boolean
// @Failure 401 {object} models.TaskStatus "no credential, or the credential was rejected (only when OIDC auth is enabled)"
// @Failure 503 {object} models.TaskStatus "the lock state or the OIDC provider is unavailable"
// @Router /api/v1/deploy-lock [get]
func (env *Env) isDeployLockSet(w http.ResponseWriter, _ *http.Request) {
	locked, err := env.lockdown.resolve()
	if err != nil {
		slog.Error("failed to read deploy lock state", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, models.TaskStatus{
			Status: "deploy lock state is unavailable",
			Error:  internalErrorMessage,
		})
		return
	}

	writeJSON(w, http.StatusOK, locked)
}
