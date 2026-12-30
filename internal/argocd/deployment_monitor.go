package argocd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/avast/retry-go/v5"

	"github.com/shini4i/argo-watcher/internal/helpers"
	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/state"
)

const (
	// legacyRetryIntervals preserves the historical 15-step retry window (assumes 15s retry delay, totaling ~3m45s).
	legacyRetryIntervals = 15

	// statusWriteRetryDelay is the pause between attempts to store a terminal status.
	statusWriteRetryDelay = time.Second

	// statusWriteRetryWindow bounds those attempts. Half the lease rides out a database
	// restart, and leaves the task to the sweep soon after a longer outage ends.
	statusWriteRetryWindow = state.TaskLeaseTTL / 2
)

// errForceRetry is an internal sentinel used to keep retry-go polling while the rollout has not reached a final state.
// It must never reach the user-visible task status — WaitRollout swallows it so the caller can report the actual rollout state instead.
var errForceRetry = errors.New("force retry")

// errAppDegraded is an internal sentinel returned by the poll loop when the application stayed
// Degraded past the grace period after the task's images landed. Like errForceRetry, WaitRollout
// swallows it: an escaping error is reported as an ArgoCD API failure without diagnostics.
var errAppDegraded = errors.New("application has degraded")

// errTaskSuperseded is an internal sentinel returned by the poll loop when the task
// has been marked cancelled in the shared state by a newer deployment for the same
// app. Unlike errForceRetry it is not swallowed: WaitForRollout uses it to stop
// without overwriting the "cancelled" status the newer deployment already wrote.
var errTaskSuperseded = errors.New("task superseded by a newer deployment")

// errTaskAborted is an internal sentinel returned when the staleness sweep gave up on
// the task while this replica was still polling for it. Like errTaskSuperseded it stops
// the rollout without writing a status: the sweep already wrote one, with its reason.
var errTaskAborted = errors.New("task aborted by the staleness sweep")

// errLeaseLost is an internal sentinel returned when another replica claimed the
// task while this one was monitoring it. Like errTaskSuperseded it stops the
// rollout without writing a status: the new owner records the outcome.
var errLeaseLost = errors.New("task taken over by another replica")

// errReplicaDraining is an internal sentinel returned when this replica gives a
// rollout up to shutdown — whether it accepted or resumed the task, or its
// write-back never ran. It stops the rollout without writing a status, like
// errLeaseLost: the replica that resumes the task records the outcome.
var errReplicaDraining = errors.New("replica is shutting down")

// ImageNotPartOfAppError reports that a task expects an image the application's desired
// state never declares, so waiting for it to appear is pointless (issue #519).
// Image is a repository name without tag or digest, as are DesiredImages.
type ImageNotPartOfAppError struct {
	App           string
	Image         string
	DesiredImages []string
}

func (err *ImageNotPartOfAppError) Error() string {
	return fmt.Sprintf("image %q is not part of application %q", err.Image, err.App)
}

// Reason renders the user-facing task failure reason.
func (err *ImageNotPartOfAppError) Reason() string {
	return fmt.Sprintf(
		"Application deployment failed. Image %q is not part of application %q.\n\n"+
			"List of images defined in the application:\n"+
			"\t%s\n\n"+
			"The application finished rolling out without this image, so waiting for it would only "+
			"end in a timeout. Check the image name in the deployment request.",
		err.Image,
		err.App,
		strings.Join(err.DesiredImages, "\n\t"),
	)
}

// WriteBackError reports that the git write-back did not complete, so the image tag is
// not known to have reached the GitOps repository. It is a type of its own because the
// failure names a different system than an ArgoCD API error does, and because there is
// no rollout to wait on either way.
type WriteBackError struct {
	Err error
}

func (err *WriteBackError) Error() string {
	return err.Err.Error()
}

func (err *WriteBackError) Unwrap() error {
	return err.Err
}

// Reason renders the user-facing task failure reason.
func (err *WriteBackError) Reason() string {
	return fmt.Sprintf(GitWriteBackErrorTemplate, err.Err.Error())
}

// DeploymentMonitor encapsulates the logic for tracking ArgoCD application rollouts.
type DeploymentMonitor struct {
	argo             Argo
	registryProxyUrl string
	retryOptions     []retry.Option
	acceptSuspended  bool
	retryDelay       time.Duration
	defaultAttempts  uint
	// degradedGrace is how long a degradation must last before it fails the rollout; zero fails
	// on the first Degraded poll. Rides out outages unrelated to the new version (issue #631).
	degradedGrace time.Duration
	// refreshApp is the instance-wide default for requesting an ArgoCD refresh during status checks.
	// A per-task Refresh override takes precedence (see resolveRefresh).
	refreshApp bool
	// statusWriteRetryDelay and statusWriteRetryWindow are fields so tests need not wait
	// out the real ones.
	statusWriteRetryDelay  time.Duration
	statusWriteRetryWindow time.Duration
}

// NewDeploymentMonitor creates a deployment monitor with the supplied configuration.
func NewDeploymentMonitor(argo Argo, registryProxyUrl string, retryOptions []retry.Option, acceptSuspended bool, retryDelay time.Duration) *DeploymentMonitor {
	return &DeploymentMonitor{
		argo:                   argo,
		registryProxyUrl:       registryProxyUrl,
		retryOptions:           retryOptions,
		acceptSuspended:        acceptSuspended,
		retryDelay:             retryDelay,
		statusWriteRetryDelay:  statusWriteRetryDelay,
		statusWriteRetryWindow: statusWriteRetryWindow,
	}
}

// resolveRefresh reports whether this task's status check should request an ArgoCD
// refresh. A per-task Refresh override wins over the instance-wide default; a nil
// override (field omitted by the client) keeps the default (issue #334).
func (monitor *DeploymentMonitor) resolveRefresh(task models.Task) bool {
	if task.Refresh != nil {
		return *task.Refresh
	}
	return monitor.refreshApp
}

// FetchApplication retrieves the ArgoCD application by name. The context bounds the underlying
// API call so callers polling under a deadline are not blocked past it.
//
// When a refresh is requested, the call is timed and its duration recorded (argocd_refresh_duration_seconds)
// so slow or stuck refreshes are diagnosable. A stuck refresh is avoided operationally, not here: set the
// per-task Refresh override (or ARGO_REFRESH_APP) to false for apps that never settle (issue #334).
//
// The duration is recorded under the app name, so this is for an application ArgoCD has
// already confirmed. A task's first fetch goes through AwaitApplication instead.
func (monitor *DeploymentMonitor) FetchApplication(ctx context.Context, appName string, refresh bool) (*models.Application, error) {
	if !refresh {
		return monitor.argo.api.GetApplication(ctx, appName, false)
	}

	start := time.Now()
	app, err := monitor.argo.api.GetApplication(ctx, appName, true)
	monitor.argo.metrics.ObserveRefreshDuration(appName, time.Since(start).Seconds())
	return app, err
}

// ConfirmApplication makes one attempt at a task's first fetch. A requested refresh is timed
// as in FetchApplication, but recorded only once the call succeeded: submission takes any app
// name without a credential, so recording an unconfirmed one would mint a series per bad
// request (issue #552).
func (monitor *DeploymentMonitor) ConfirmApplication(ctx context.Context, appName string, refresh bool) (*models.Application, error) {
	start := time.Now()

	app, err := monitor.argo.api.GetApplication(ctx, appName, refresh)
	if err != nil {
		return nil, err
	}

	if refresh {
		monitor.argo.metrics.ObserveRefreshDuration(appName, time.Since(start).Seconds())
	}

	return app, nil
}

// AwaitApplication performs a task's first fetch, waiting out an unreachable ArgoCD for as
// long as the task's rollout window; any other failure is returned at once. It gives up early,
// with the sentinel naming why, once the task is no longer this replica's to finish. The
// returned duration is the time lost to the outage, zero when the first attempt succeeded.
func (monitor *DeploymentMonitor) AwaitApplication(task models.Task, abandoned func() bool) (*models.Application, time.Duration, error) {
	refresh := monitor.resolveRefresh(task)
	retryOptions, window := monitor.configureRetryOptions(task)

	ctx, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()

	var (
		app       *models.Application
		outageErr error
		start     = time.Now()
	)
	err := retry.New(append(retryOptions, retry.Context(ctx))...).Do(func() error {
		if ended := monitor.taskEndedElsewhere(task.Id); ended != nil {
			return retry.Unrecoverable(ended)
		}
		if outageErr != nil && abandoned() {
			return retry.Unrecoverable(errLeaseLost)
		}

		fetched, fetchErr := monitor.ConfirmApplication(ctx, task.App, refresh)
		if fetchErr == nil {
			app = fetched
			return nil
		}
		if task.IsAppNotFoundError(fetchErr) || errors.Is(fetchErr, helpers.ErrInsecureRedirect) || !isArgoUnavailable(fetchErr) {
			return retry.Unrecoverable(fetchErr)
		}

		slog.Warn("ArgoCD is unavailable; waiting to start the deployment", "error", fetchErr, "app", task.App, "id", task.Id)
		// The window closing mid-request reports only itself, so the last real cause is kept.
		if outageErr == nil || ctx.Err() == nil {
			outageErr = fetchErr
		}
		return fetchErr
	})

	switch {
	case err == nil && outageErr == nil:
		return app, 0, nil
	case err == nil:
		return app, time.Since(start), nil
	case errors.Is(err, context.DeadlineExceeded) && outageErr != nil:
		return nil, 0, outageErr
	default:
		return nil, 0, err
	}
}

// withoutOutage returns task with the time AwaitApplication lost to an outage taken off its
// rollout window, so the wait and the polling share one window, give or take a poll interval.
func (monitor *DeploymentMonitor) withoutOutage(task models.Task, outage time.Duration) models.Task {
	if outage <= 0 {
		return task
	}

	// At least one second: a zero timeout reads as "use the instance default".
	task.Timeout = max(1, int((monitor.rolloutWindow(task) - outage).Seconds()))
	return task
}

// StoreInitialAppStatus caches the initial rollout status for comparison during monitoring.
// A resumed task keeps the baseline images hash it carries (issue #633); otherwise the hash
// is taken from application. Either way it is persisted, best-effort, with the app's
// confirmation, so a task resumed from a replica that never recorded one is still labelled.
func (monitor *DeploymentMonitor) StoreInitialAppStatus(task *models.Task, application *models.Application) error {
	if application == nil {
		return errors.New("application is nil")
	}

	task.SavedAppStatus.Status = rolloutStatus(application, task.ListImages(), monitor.registryProxyUrl, monitor.acceptSuspended)
	if task.SavedAppStatus.ImagesHash == nil {
		task.SavedAppStatus.ImagesHash = appImagesHash(application)
	}

	if err := monitor.argo.State.RecordConfirmedApp(task.Id, task.SavedAppStatus.ImagesHash); err != nil {
		slog.Warn("Could not record the confirmed app; its baseline images hash or read labels may not persist",
			"error", err, "id", task.Id)
	}

	return nil
}

// WaitRollout polls the application status until it reaches a final state or times out.
//
// The timeout is enforced as a wall-clock deadline, not merely as a fixed number of poll
// attempts: a context deadline bounds the whole loop (and, through FetchApplication, each
// individual API call). This prevents the deployment from running far past its configured
// timeout when ArgoCD responds slowly — the failure mode reported in issue #304.
//
// Before each poll it re-reads the task status from the shared state: a task marked
// "cancelled" by a newer deployment (issue #353) or "aborted" by the staleness sweep
// (issue #562) stops the loop at once. Reading it from the shared state is what makes
// this work in HA, where either status may have been written by another replica.
// The returned duration is how long the polling loop ran, which a failure report states as the
// time the deployment waited. It covers this loop alone: the initial fetch, the status write and
// the git write-back all precede it, and counting them would report a rollout that failed on the
// first poll as one that waited out a slow write-back.
func (monitor *DeploymentMonitor) WaitRollout(task models.Task, abandoned func() bool) (*models.Application, time.Duration, error) {
	// application holds the most recent successfully-fetched state. It is deliberately assigned only
	// inside the success branch so that a fetch aborted by the deadline (which returns a nil application)
	// cannot clobber the last-known-good status we want to report on timeout.
	var application *models.Application

	// outageErr is the failure of the latest completed poll when ArgoCD was unreachable, nil
	// once it answers again. While set, application is a snapshot from before the outage.
	var outageErr error

	start := time.Now()
	refresh := monitor.resolveRefresh(task)
	retryOptions, deadline := monitor.configureRetryOptions(task)

	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	retryOptions = append(retryOptions, retry.Context(ctx))

	slog.Debug("Waiting for rollout", "id", task.Id, "deadline", deadline)

	// The desired-state image check runs at most once per task, on the first poll where
	// the app has settled without the expected image. It requires refresh: without one
	// the app status and the desired state both come from ArgoCD's last reconciliation,
	// which may predate the commit that introduces the image.
	imagesValidated := false

	// degradedSince is when the current unbroken run of Degraded polls began; zero while the
	// app is not Degraded.
	var degradedSince time.Time

	err := retry.New(retryOptions...).Do(func() error {
		// Stop before hitting ArgoCD if the task already ended in the shared state. A
		// status that lands mid-iteration is caught on the next poll, and if this
		// iteration reaches a final state first, its terminal status wins — a
		// last-writer race accepted (issue #353) to avoid a status-conditional write.
		if ended := monitor.taskEndedElsewhere(task.Id); ended != nil {
			return retry.Unrecoverable(ended)
		}

		// Checked alongside supersession so a rollout this replica gave up — taken over,
		// or left behind by a shutdown — stops polling within one iteration instead of at
		// the deadline, leaving only its next owner watching.
		if abandoned() {
			return retry.Unrecoverable(errLeaseLost)
		}

		app, fetchErr := monitor.FetchApplication(ctx, task.App, refresh)
		outageErr = currentOutage(ctx, outageErr, fetchErr)
		if fetchErr != nil {
			return handleApplicationFetchError(task, fetchErr)
		}
		application = app

		if app.IsFireAndForgetModeActive() {
			slog.Debug("Fire and forget mode is active, skipping checks...", "id", task.Id)
			return nil
		}

		status := rolloutStatus(app, task.ListImages(), monitor.registryProxyUrl, monitor.acceptSuspended)

		if !imagesValidated && refresh && shouldValidateDesiredImages(app, status) {
			imagesValidated = true
			if imageErr := monitor.validateDesiredImages(ctx, task, app); imageErr != nil {
				return retry.Unrecoverable(imageErr)
			}
		}

		statusErr := checkRolloutStatus(task, app, status)
		if !errors.Is(statusErr, errAppDegraded) {
			degradedSince = time.Time{}
			return statusErr
		}
		if degradedSince.IsZero() {
			degradedSince = time.Now()
		}
		if time.Since(degradedSince) < monitor.degradedGrace {
			slog.Debug("Application is degraded, waiting for the grace period", "id", task.Id, "since", degradedSince)
			return errForceRetry
		}
		return statusErr
	})

	return application, time.Since(start), rolloutLoopError(application, outageErr, err)
}

// currentOutage returns the ArgoCD outage a poll that ended with fetchErr leaves in place, nil
// when ArgoCD answered it. A poll cut off by the window closing says nothing new.
func currentOutage(ctx context.Context, previous, fetchErr error) error {
	if ctx.Err() != nil {
		return previous
	}
	if isArgoUnavailable(fetchErr) {
		return fetchErr
	}
	return nil
}

// rolloutLoopError returns what the poll loop reports for err: the outage when the window closed
// during one, nil when application already holds the state to judge, err otherwise. Without an
// application no fetch ever succeeded, so the caller classifies err itself.
func rolloutLoopError(application *models.Application, outageErr, err error) error {
	switch {
	case outageErr != nil && errors.Is(err, context.DeadlineExceeded):
		return outageErr
	case application != nil && rolloutStateAlreadyObserved(err):
		return nil
	default:
		return err
	}
}

// rolloutStateAlreadyObserved reports whether err means the poll loop ended with the application's
// real rollout state already fetched, so the caller must report that state (with its diagnostics)
// rather than the error itself: the force-retry and degraded sentinels, plus the deadline and
// cancellation errors that end a loop still waiting for a final state. errTaskSuperseded and
// errTaskAborted are deliberately absent — a task something else already ended must have no
// status written at all (issue #353).
func rolloutStateAlreadyObserved(err error) bool {
	return errors.Is(err, errForceRetry) ||
		errors.Is(err, errAppDegraded) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, context.Canceled)
}

// configureRetryOptions returns the wall-clock deadline for the whole polling loop,
// computed as attempts*delay. The attempt count still caps the number of polls, while the
// deadline caps the elapsed time so that slow API responses cannot stretch the loop past the
// intended timeout (see WaitRollout).
func (monitor *DeploymentMonitor) configureRetryOptions(task models.Task) ([]retry.Option, time.Duration) {
	retryOptions := slices.Clone(monitor.retryOptions)

	delay := monitor.resolvedDelay()

	retryOptions = append(retryOptions, retry.Delay(delay))

	delaySeconds := ceilDivDuration(delay, time.Second)

	defaultAttempts := monitor.resolvedDefaultAttempts(delay)

	if task.Timeout <= 0 {
		// A zero timeout is the norm: the field is omitted whenever a client leaves
		// TASK_TIMEOUT unset, so it stays at debug. A negative one can only come from a
		// malformed request.
		if task.Timeout < 0 {
			slog.Warn("Ignoring negative task timeout, falling back to the instance default",
				"timeout_seconds", task.Timeout, "attempts", defaultAttempts, "id", task.Id)
		} else {
			slog.Debug("No per-task timeout override, using the instance default",
				"attempts", defaultAttempts, "id", task.Id)
		}
		return append(retryOptions, retry.Attempts(defaultAttempts)), mulDurationSaturating(defaultAttempts, delay)
	}

	attempts := monitor.rolloutAttempts(task, delay)

	slog.Debug("Overriding task timeout", "timeout_seconds", task.Timeout, "retry_delay", delay, "delay_step_seconds", delaySeconds, "attempts", attempts, "id", task.Id)

	return append(retryOptions, retry.Attempts(attempts)), mulDurationSaturating(attempts, delay)
}

// rolloutAttempts is how many polls a task is given: its timeout in whole delay steps
// plus the poll that lands on the deadline itself, or this instance's default when the
// task carries no timeout of its own.
func (monitor *DeploymentMonitor) rolloutAttempts(task models.Task, delay time.Duration) uint {
	if task.Timeout <= 0 {
		return monitor.resolvedDefaultAttempts(delay)
	}

	return safeIntToUint(int64(task.Timeout)/ceilDivDuration(delay, time.Second) + 1)
}

// rolloutWindow is the wall-clock span the poll loop is given for task, which is the
// attempts it is configured with times the delay between them — a whole number of
// polls, so it is the task's timeout rounded up rather than the timeout itself.
//
// remainingWindow measures a handover against this, so a resumed rollout is judged by
// the same budget the replica that accepted it was polling under; measuring against
// the raw timeout would abort a handover that lands in the final poll interval.
func (monitor *DeploymentMonitor) rolloutWindow(task models.Task) time.Duration {
	delay := monitor.resolvedDelay()

	return mulDurationSaturating(monitor.rolloutAttempts(task, delay), delay)
}

// ProcessDeploymentResult determines if the deployment was successful and updates the appropriate
// status and metrics. waited is how long the rollout was polled, reported in the failure message so
// the user can tell a rollout that ran out its window from one that failed immediately.
func (monitor *DeploymentMonitor) ProcessDeploymentResult(task *models.Task, application *models.Application, waited time.Duration, claimLost func() bool) bool {
	status := rolloutStatus(application, task.ListImages(), monitor.registryProxyUrl, monitor.acceptSuspended)
	if application.IsFireAndForgetModeActive() {
		status = ArgoRolloutAppSuccess
	}

	if status == ArgoRolloutAppSuccess {
		return monitor.handleDeploymentSuccess(task, claimLost)
	}

	return monitor.handleDeploymentFailure(task, status, application, waited, claimLost)
}

// storedTask returns the task as the shared state holds it, or an empty one when it cannot
// be read. A read error reads as "keep going" so a transient state hiccup does not end an
// otherwise healthy rollout; the check runs again on the next poll.
func (monitor *DeploymentMonitor) storedTask(id string) models.Task {
	current, err := monitor.argo.State.GetTask(id)
	if err != nil {
		slog.Warn("Could not read the stored task status", "error", err, "id", id)
		return models.Task{}
	}
	return *current
}

// storedTaskStatus returns the status of storedTask, empty when it cannot be read.
func (monitor *DeploymentMonitor) storedTaskStatus(id string) string {
	return monitor.storedTask(id).Status
}

// taskSuperseded reports whether a newer deployment for the same app has marked the
// task cancelled in the shared state.
func (monitor *DeploymentMonitor) taskSuperseded(id string) bool {
	return monitor.storedTaskStatus(id) == models.StatusCancelledMessage
}

// taskEndedElsewhere returns the sentinel for a task something else already brought to a
// terminal state — superseded by a newer deployment, or aborted by the staleness sweep —
// and nil while the task is still this rollout's to finish. Both mean stop polling: the
// status is written and nobody is waiting for this loop any more.
func (monitor *DeploymentMonitor) taskEndedElsewhere(id string) error {
	switch monitor.storedTaskStatus(id) {
	case models.StatusCancelledMessage:
		return errTaskSuperseded
	case models.StatusAborted:
		return errTaskAborted
	default:
		return nil
	}
}

// recordStatus stores the task's terminal status, retrying a write the store could not
// take until claimLost, and reports whether this replica decided the outcome. On false the
// caller must not count or announce one: something else ended the task, or will resume it.
func (monitor *DeploymentMonitor) recordStatus(task *models.Task, status, reason string, claimLost func() bool) bool {
	deadline := time.Now().Add(monitor.statusWriteRetryWindow)
	err := monitor.argo.State.SetTaskStatus(task.Id, status, reason)
	firstWriteFailed := isRetryableStatusWrite(err)
	for isRetryableStatusWrite(err) && time.Now().Before(deadline) && !claimLost() {
		slog.Warn("Could not store the task status; retrying", "error", err, "id", task.Id)
		time.Sleep(monitor.statusWriteRetryDelay)
		err = monitor.argo.State.SetTaskStatus(task.Id, status, reason)
	}

	// A failed write may still have landed, with only its answer lost. Once the claim is
	// gone, an equal status may just as well be the next owner's.
	if err != nil && firstWriteFailed && !claimLost() && monitor.storedTaskStatus(task.Id) == status {
		return true
	}

	switch {
	case err == nil:
		return true
	case errors.Is(err, state.ErrTaskNotOwned):
		slog.Info("Left the outcome to whichever replica resumes this deployment.", "id", task.Id)
		return false
	case errors.Is(err, state.ErrTaskEnded):
		// A newer deployment cancelled it, or the sweep gave up on it, while this replica
		// was deciding. That outcome is stored and is what the client polling the task
		// reads; announcing or counting one of our own here would contradict it.
		slog.Info("Deployment was already ended by something else; leaving its outcome alone.", "id", task.Id)
		return false
	case errors.Is(err, state.ErrTaskNotFound):
		// No row is left for a sweep to resume, so the outcome is reported here or nowhere.
		slog.Error("Failed to change task status", "error", err, "id", task.Id)
		return true
	default:
		slog.Error("Could not store the task status; leaving the deployment to be resumed",
			"status", status, "reason", reason, "error", err, "id", task.Id)
		return false
	}
}

// isRetryableStatusWrite reports whether a status write failed without the store judging
// it. The store's own refusals are final.
func isRetryableStatusWrite(err error) bool {
	return err != nil &&
		!errors.Is(err, state.ErrTaskNotOwned) &&
		!errors.Is(err, state.ErrTaskEnded) &&
		!errors.Is(err, state.ErrTaskNotFound)
}

// HandleArgoAPIFailure processes API errors and updates task status accordingly.
// task is taken by pointer so the resolved terminal status is reflected back to
// the caller, keeping the outgoing failure notification in sync with the stored
// status (mirroring handleDeploymentSuccess/handleDeploymentFailure).
//
// confirmed reports whether ArgoCD had answered for the application before the failure.
// Only then may the app name label a metric: without a confirmation the name is only as
// trustworthy as the submission that supplied it, so the failure is counted under no app
// at all (issue #552).
func (monitor *DeploymentMonitor) HandleArgoAPIFailure(task *models.Task, err error, confirmed bool, claimLost func() bool) bool {
	finalStatus := determineFailureStatus(*task, err)
	reason := argoFailureReason(*task, err)
	slog.Warn("Deployment not completed", "status", finalStatus, "reason", reason, "id", task.Id)

	recorded := monitor.recordStatus(task, finalStatus, reason, claimLost)
	task.Status = finalStatus

	// Counted only for an outcome this replica decided: on a handover the owner
	// counts the same deployment, and two increments would trip a threshold early.
	if recorded {
		if confirmed {
			monitor.argo.metrics.AddFailedDeployment(task.App)
		} else {
			monitor.argo.metrics.AddUnconfirmedFailure()
		}
	}

	return recorded
}

// argoFailureReason returns the status reason stored for an ArgoCD API failure. ArgoCD
// answers "permission denied" both for an app that does not exist and for one its RBAC
// hides (argoproj/argo-cd#13000), so that answer is spelled out as either cause.
func argoFailureReason(task models.Task, err error) string {
	if strings.Contains(err.Error(), models.ArgoPermissionDeniedMessage) {
		return fmt.Sprintf(ArgoAPIErrorTemplate, fmt.Sprintf(appNotFoundOrForbiddenTemplate, task.App, err.Error()))
	}
	return fmt.Sprintf(ArgoAPIErrorTemplate, err.Error())
}

// HandleWriteBackFailure fails the task with the git write-back as its reason. The status
// is always "failed", never the "aborted" reserved for an unreachable ArgoCD: the write-back
// did not complete, so this replica has no rollout to report at all. The app was confirmed
// before the write-back ran, so its name may label the metric (issue #552).
func (monitor *DeploymentMonitor) HandleWriteBackFailure(task *models.Task, writeBackErr *WriteBackError, claimLost func() bool) bool {
	slog.Warn("App deployment failed: the image tag could not be written back to git.",
		"app", task.App, "error", writeBackErr.Err, "id", task.Id)

	recorded := monitor.recordStatus(task, models.StatusFailedMessage, writeBackErr.Reason(), claimLost)
	task.Status = models.StatusFailedMessage
	if recorded {
		monitor.argo.metrics.AddFailedDeployment(task.App)
	}

	return recorded
}

// HandleImageNotPartOfApp fails the task immediately instead of letting it run out its
// timeout waiting for an image the application will never have.
func (monitor *DeploymentMonitor) HandleImageNotPartOfApp(task *models.Task, imageErr *ImageNotPartOfAppError, claimLost func() bool) bool {
	slog.Warn("App deployment failed: expected image is not part of the application.",
		"image", imageErr.Image, "app", imageErr.App, "id", task.Id)

	recorded := monitor.recordStatus(task, models.StatusFailedMessage, imageErr.Reason(), claimLost)
	task.Status = models.StatusFailedMessage
	if recorded {
		monitor.argo.metrics.AddFailedDeployment(task.App)
	}

	return recorded
}

func (monitor *DeploymentMonitor) handleDeploymentSuccess(task *models.Task, claimLost func() bool) bool {
	slog.Info("App is running on the expected version.", "id", task.Id)

	recorded := monitor.recordStatus(task, models.StatusDeployedMessage, "", claimLost)
	task.Status = models.StatusDeployedMessage
	// Clearing the gauge for a rollout the owner decided would erase its failures.
	if recorded {
		monitor.argo.metrics.ResetFailedDeployment(task.App)
	}

	return recorded
}

func (monitor *DeploymentMonitor) handleDeploymentFailure(task *models.Task, status string, application *models.Application, waited time.Duration, claimLost func() bool) bool {
	slog.Warn("App deployment failed.", "id", task.Id)
	tree := monitor.fetchResourceTree(task)
	reason := fmt.Sprintf(
		"%s\n\n%s",
		rolloutFailureHeadline(application, status, waited),
		rolloutMessage(application, status, task.ListImages(), tree),
	)
	recorded := monitor.recordStatus(task, models.StatusFailedMessage, reason, claimLost)
	task.Status = models.StatusFailedMessage
	// The resource-tree fetch above widens the window between the lease check and
	// the write, so this is the most likely place for the claim to have moved on.
	if recorded {
		monitor.argo.metrics.AddFailedDeployment(task.App)
	}

	return recorded
}

// resourceTreeTimeout bounds the best-effort resource-tree fetch on the failure path so
// enriching the failure reason can never block terminal status reporting for long.
const resourceTreeTimeout = 10 * time.Second

// fetchResourceTree best-effort fetches the application's live resource tree to enrich the
// failure reason with pod-level causes (ImagePullBackOff, CrashLoopBackOff). It is deliberately
// non-fatal: any error yields a nil tree and rolloutMessage falls back to the app's top-level
// resources, so a resource-tree hiccup never prevents the deployment from being marked failed.
func (monitor *DeploymentMonitor) fetchResourceTree(task *models.Task) *models.ApplicationTree {
	ctx, cancel := context.WithTimeout(context.Background(), resourceTreeTimeout)
	defer cancel()

	tree, err := monitor.argo.api.GetResourceTree(ctx, task.App)
	if err != nil {
		slog.Debug("Could not fetch resource tree for failure diagnostics", "error", err, "id", task.Id)
		return nil
	}
	return tree
}

// handleApplicationFetchError decides whether the rollout loop may retry a failed application
// fetch. A missing application and a refused https-to-http redirect are terminal; anything else
// is returned as-is for the loop to retry.
func handleApplicationFetchError(task models.Task, err error) error {
	if task.IsAppNotFoundError(err) || errors.Is(err, helpers.ErrInsecureRedirect) {
		return retry.Unrecoverable(err)
	}
	slog.Debug("Failed fetching application status", "error", err, "id", task.Id)
	return err
}

// shouldValidateDesiredImages reports whether the app has finished rolling out yet still
// lacks an expected image. Only then is the image's absence worth investigating: while the
// app is unsynced or unhealthy the image may still be on its way.
func shouldValidateDesiredImages(app *models.Application, status string) bool {
	return status == ArgoRolloutAppNotAvailable &&
		app.Status.Sync.Status == "Synced" &&
		app.Status.Health.Status == "Healthy"
}

// validateDesiredImages returns an *ImageNotPartOfAppError when an expected image is
// provably absent from the application's desired state. Every uncertainty returns nil so
// the rollout keeps polling; only positive proof of absence fails the task.
func (monitor *DeploymentMonitor) validateDesiredImages(ctx context.Context, task models.Task, app *models.Application) error {
	if app.IsImageValidationSkipped() {
		return nil
	}

	rendered, err := monitor.argo.api.GetManifests(ctx, task.App)
	if err != nil {
		slog.Warn("Could not fetch rendered manifests to validate images", "error", err, "id", task.Id)
		return nil
	}

	desired, err := desiredImageNames(rendered)
	if err != nil {
		slog.Warn("Could not read the application's desired state to validate images", "error", err, "id", task.Id)
		return nil
	}

	if len(desired) == 0 {
		slog.Debug("Application desired state declares no images; skipping validation", "id", task.Id)
		return nil
	}

	for index := range task.Images {
		name := imageName(task.Images[index].Image)
		if imagesContains(desired, name, monitor.registryProxyUrl) {
			continue
		}
		return &ImageNotPartOfAppError{App: task.App, Image: name, DesiredImages: desired}
	}

	return nil
}

// appImagesHash hashes the images the application runs. The saved baseline and every later
// check must hash the same way, or a degraded rollout reads as one the task caused. Images
// are sorted first because ArgoCD may list them in a different order between calls.
func appImagesHash(application *models.Application) []byte {
	return helpers.GenerateHash(strings.Join(normalizeImages(application.Status.Summary.Images), ","))
}

// checkRolloutStatus returns nil when the rollout succeeded, errForceRetry while it is
// not yet final, and errAppDegraded when it settled Degraded with the task's images
// already applied — i.e. the image hash moved off the saved initial one.
func checkRolloutStatus(task models.Task, application *models.Application, status string) error {
	switch status {
	case ArgoRolloutAppDegraded:
		slog.Debug("Application is degraded", "id", task.Id)
		if !bytes.Equal(task.SavedAppStatus.ImagesHash, appImagesHash(application)) {
			return retry.Unrecoverable(errAppDegraded)
		}
	case ArgoRolloutAppSuccess:
		slog.Debug("Application rollout finished", "id", task.Id)
		return nil
	default:
		slog.Debug("Application status is not final", "status", status, "id", task.Id)
	}
	return errForceRetry
}

// determineFailureStatus classifies an error raised while talking to ArgoCD. Only such
// errors may reach it: isArgoUnavailable treats any transport failure as ArgoCD being
// unreachable, so an error from another system — a git write-back, say — would be blamed
// on ArgoCD and aborted rather than failed.
func determineFailureStatus(task models.Task, err error) string {
	if task.IsAppNotFoundError(err) {
		return models.StatusAppNotFoundMessage
	}
	if isArgoUnavailable(err) {
		return models.StatusAborted
	}
	return models.StatusFailedMessage
}

// isArgoUnavailable reports whether err means ArgoCD (or a proxy in front of it)
// was unreachable, so the rollout is aborted rather than blamed on the app.
func isArgoUnavailable(err error) bool {
	// Transport failure (timeout, connection refused, DNS, TLS, reset): the HTTP
	// client returns these as *url.Error, which implements net.Error.
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	// Context cancellation surfaced bare by the retry loop, not wrapped in url.Error.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	// The connection was cut while the response body was being read.
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	// ArgoCD responded with a server error: the app state is unknown.
	var apiErr *ArgoAPIError
	return errors.As(err, &apiErr) && apiErr.StatusCode >= 500
}

// resolvedDelay is the interval between rollout polls, falling back to the
// package default when the instance was configured without one.
func (monitor *DeploymentMonitor) resolvedDelay() time.Duration {
	if monitor.retryDelay <= 0 {
		return ArgoSyncRetryDelay
	}

	return monitor.retryDelay
}

// resolvedDefaultAttempts is how many polls a task without its own timeout is
// given, falling back to whatever reproduces the historical retry window at the
// supplied delay.
func (monitor *DeploymentMonitor) resolvedDefaultAttempts(delay time.Duration) uint {
	if monitor.defaultAttempts != 0 {
		return monitor.defaultAttempts
	}

	fallbackWindow := time.Duration(legacyRetryIntervals) * ArgoSyncRetryDelay

	return safeIntToUint(ceilDivDuration(fallbackWindow, delay))
}
