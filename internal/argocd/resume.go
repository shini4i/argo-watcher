package argocd

import (
	"log/slog"
	"time"

	"github.com/shini4i/argo-watcher/internal/models"
)

// StaleResumedTaskReason is the status reason recorded for a task whose rollout
// window ran out while no replica was monitoring it.
const StaleResumedTaskReason = "Deployment window elapsed while the task was unattended; marked aborted by argo-watcher."

// ResumeRollout takes over a task claimed from a replica that stopped monitoring
// it — one that crashed, was rolled, or released its claim on shutdown — and
// watches the rollout through to its outcome.
//
// The task keeps the deadline it was accepted with rather than starting a fresh
// one, so no number of replicas can restart the clock. The remainder is handed on
// as a whole-second timeout and rounded up to whole poll attempts again, which is
// the one way a handover extends anything: a resumed rollout can end up to one
// poll interval past the window it would have had. That bound does not grow with
// further handovers, since each one measures what is left from the task's
// creation. A task whose window has already elapsed is aborted here instead of
// being resumed, which is the outcome it would reach on the first poll anyway.
//
// draining reports that this replica has begun shutting down. A rollout resumed
// shortly before shutdown is given up as soon as that happens: the claim is
// released in the last shutdown phase, so the next replica to sweep resumes the
// deployment and records its outcome.
func (updater *ArgoStatusUpdater) ResumeRollout(task models.Task, draining func() bool) {
	remaining, resumable := updater.monitor.remainingWindow(task, time.Now())
	if !resumable {
		slog.Info("Not resuming a deployment whose window already elapsed", "id", task.Id, "app", task.App)
		// The replica that accepted this deployment announced it as started, and this
		// is where it ends, so the terminal notification is owed here as much as on
		// any other final status — unless the abort was refused or could not be stored.
		if updater.monitor.abortStaleTask(&task) {
			sendNotification(task, updater.notifier)
		}
		return
	}

	slog.Info("Resuming a deployment abandoned by another replica",
		"id", task.Id, "app", task.App, "remaining", remaining)

	task.Timeout = int(remaining.Seconds())
	updater.WaitForRollout(task, true, draining)
}

// remainingWindow returns how much of the task's rollout window is left at now,
// and whether enough remains to be worth resuming. The window is the span the poll
// loop is given for this task (see rolloutWindow), measured from the task's
// creation, which is the instant the deployment was accepted.
//
// Unlike the lease deadlines, which Postgres computes so replica clock skew
// cannot alter them, this compares the resuming replica's clock against a
// creation timestamp written by whichever replica accepted the task. Hosts kept
// in sync leave that difference far below the granularity that matters here.
func (monitor *DeploymentMonitor) remainingWindow(task models.Task, now time.Time) (time.Duration, bool) {
	window := monitor.rolloutWindow(task)

	elapsed := now.Sub(time.Unix(int64(task.Created), 0))
	remaining := window - elapsed

	// Anything under a second is not worth resuming, and must not be: the rollout
	// deadline is configured in whole seconds, where a sub-second remainder rounds
	// down to zero — which reads as "no per-task timeout" and would hand the task a
	// fresh instance-default window, the very thing this bound exists to prevent.
	return remaining, remaining >= time.Second
}

// claimNeverLost stands in for a lease check where the claim is too fresh to lapse: a sweep has
// just taken the task, and the status retries end well within its lease.
func claimNeverLost() bool { return false }

// abortStaleTask records the terminal status for a task that outlived its
// rollout window while unattended. The outcome is counted without an app label:
// this replica never asked ArgoCD about the application, and whether the replica
// that accepted the deployment got that far cannot be known here, so the name is
// only as trustworthy as the submission that supplied it (issue #552).
func (monitor *DeploymentMonitor) abortStaleTask(task *models.Task) bool {
	recorded := monitor.recordStatus(task, models.StatusAborted, StaleResumedTaskReason, claimNeverLost)
	task.Status = models.StatusAborted
	if recorded {
		monitor.argo.metrics.AddUnconfirmedFailure()
	}

	return recorded
}
