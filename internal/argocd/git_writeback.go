package argocd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"time"
	"unicode"

	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/updater"
)

// ErrDeploymentSuperseded is returned by the git write-back when the task is
// superseded by a newer deployment for the same app, so a larger retry budget
// cannot let an older deployment win over a newer one. Callers treat it as
// "cancelled", not a failure.
var ErrDeploymentSuperseded = errors.New("deployment superseded before write-back; aborting to avoid committing a stale image tag")

const (
	managedImagesAnnotation = "argo-watcher/managed-images"
	managedImageTagPattern  = "argo-watcher/%s.helm.image-tag"
)

// generateOverrideFileContent builds the Helm override file for the task's managed
// images. It returns nil (no error) when no task image is managed. It rejects a managed
// image's tag outside the OCI grammar, digest allowed: the value reaches Helm, where
// other characters could set more than the tag. It also rejects an image given two tags.
func generateOverrideFileContent(annotations map[string]string, task *models.Task) (*updater.ArgoOverrideFile, error) {
	updates, err := managedTagUpdates(annotations, task, updater.ValidatePinnedImageTag)
	if err != nil || updates == nil {
		return nil, err
	}

	overrideFileContent := updater.ArgoOverrideFile{}
	for _, update := range updates {
		tagAnnotation := fmt.Sprintf(managedImageTagPattern, update.Alias)
		tagPath, exists := annotations[tagAnnotation]
		if !exists {
			// Without the tag-path annotation we cannot know which Helm value to
			// override. Silently skipping would let the write-back report success
			// while never updating git, so fail loudly instead.
			return nil, fmt.Errorf("managed image %q (alias %q) is missing its %s annotation",
				update.Image, update.Alias, tagAnnotation)
		}
		overrideFileContent.Helm.Parameters = append(overrideFileContent.Helm.Parameters, updater.ArgoParameterOverride{
			Name:        tagPath,
			Value:       update.Tag,
			ForceString: true,
		})
	}

	return &overrideFileContent, nil
}

// generateInlineTagUpdates builds the inline write-back's tag per managed alias. It
// returns nil (no error) when no task image is managed. It rejects, before anything
// is cloned, a tag outside the OCI grammar and an image given two different tags.
func generateInlineTagUpdates(annotations map[string]string, task *models.Task) ([]updater.InlineTagUpdate, error) {
	updates, err := managedTagUpdates(annotations, task, updater.ValidateImageTag)
	if err != nil || updates == nil {
		return nil, err
	}

	inline := make([]updater.InlineTagUpdate, 0, len(updates))
	for _, update := range updates {
		inline = append(inline, updater.InlineTagUpdate{Alias: update.Alias, Tag: update.Tag})
	}
	return inline, nil
}

// managedTagUpdate is the tag the task sets for one managed alias.
type managedTagUpdate struct {
	Alias string
	Image string
	Tag   string
}

// managedTagUpdates matches the task's images against the application's managed
// images, one update per alias in task order. It returns nil (no error) when nothing
// is managed. Each matched tag must pass validate. An image listed twice with the
// same tag collapses into one update; with different tags it is an error.
func managedTagUpdates(annotations map[string]string, task *models.Task, validate func(string) error) ([]managedTagUpdate, error) {
	managedImages, err := extractManagedImages(annotations)
	if err != nil {
		return nil, err
	}

	if len(managedImages) == 0 {
		slog.Warn("annotation not found, skipping image update", "annotation", managedImagesAnnotation)
		return nil, nil
	}

	var updates []managedTagUpdate
	tagByAlias := map[string]string{}
	for _, image := range task.Images {
		for appAlias, appImage := range managedImages {
			if image.Image != appImage {
				continue
			}
			if err := validate(image.Tag); err != nil {
				return nil, err
			}
			if seen, ok := tagByAlias[appAlias]; ok {
				if seen != image.Tag {
					return nil, fmt.Errorf("image %q is given twice with different tags", image.Image)
				}
				continue
			}
			tagByAlias[appAlias] = image.Tag
			updates = append(updates, managedTagUpdate{Alias: appAlias, Image: appImage, Tag: image.Tag})
		}
	}

	// No image the task carries is managed by this application, so there is no tag to
	// write. Going on would clone the repository to write nothing.
	if len(updates) == 0 {
		slog.Warn("no task image matches a managed image, skipping write-back",
			"annotation", managedImagesAnnotation, "id", task.Id)
		return nil, nil
	}
	return updates, nil
}

// appWriteBack is the change one application commits: an override file, or in
// inline mode the tags for the marked fields of its manifest.
type appWriteBack struct {
	overrides  *updater.ArgoOverrideFile
	inlineTags []updater.InlineTagUpdate
}

// buildWriteBack returns the app's change for gitopsRepo's mode, or nil when there is
// nothing to write.
func buildWriteBack(app *models.Application, task *models.Task, gitopsRepo *models.GitopsRepo) (*appWriteBack, error) {
	if gitopsRepo.Inline {
		tags, err := generateInlineTagUpdates(app.Metadata.Annotations, task)
		if err != nil || tags == nil {
			return nil, err
		}
		return &appWriteBack{inlineTags: tags}, nil
	}

	overrides, err := generateOverrideFileContent(app.Metadata.Annotations, task)
	if err != nil || overrides == nil {
		return nil, err
	}
	return &appWriteBack{overrides: overrides}, nil
}

// commit applies the change to repo's local clone without pushing and reports
// whether it still needs a push.
func (w *appWriteBack) commit(repo *updater.GitRepo, appName string, gitopsRepo *models.GitopsRepo, task *models.Task) (bool, error) {
	if w.inlineTags != nil {
		return repo.CommitAppInline(appName, gitopsRepo.Path, gitopsRepo.Filename, w.inlineTags, task)
	}
	return repo.CommitAppLocal(appName, gitopsRepo.Path, gitopsRepo.Filename, w.overrides, task)
}

// UpdateGitImageTag writes the new image tag for app into the GitOps repository.
// gitHandler is injected to enable testing; production callers pass updater.GitClient{}.
//
// Cancelling ctx cancels in-flight git operations (e.g. on graceful shutdown).
// Production callers that lack a context chain may pass context.Background()
// until a proper context is wired through the call stack.
//
// isSuperseded is an optional (at most one) predicate re-checked before each
// write-back attempt; when it returns true the loop aborts with
// ErrDeploymentSuperseded instead of committing.
func UpdateGitImageTag(ctx context.Context, app *models.Application, task *models.Task, gitopsRepo *models.GitopsRepo, gitHandler updater.GitHandler, isSuperseded ...func() bool) error {
	if gitopsRepo.Path == "" {
		slog.Warn("No path found for app, unsupported Application configuration", "app", app.Metadata.Name, "id", task.Id)
		return nil
	}

	var supersededCheck func() bool
	if len(isSuperseded) > 0 {
		supersededCheck = isSuperseded[0]
	}

	writeBack, err := buildWriteBack(app, task, gitopsRepo)
	if err != nil {
		return err
	}

	if writeBack == nil {
		slog.Warn("No release overrides found for app", "app", app.Metadata.Name, "id", task.Id)
		return nil
	}

	repo, err := updater.NewGitRepo(gitopsRepo.RepoUrl, gitopsRepo.BranchName, gitopsRepo.RepoCachePath, gitHandler)
	if err != nil {
		slog.Error("Failed to create git repo instance", "url", gitopsRepo.RepoUrl, "error", err, "id", task.Id)
		return err
	}

	return runGitUpdateWithRetry(ctx, repo, app.Metadata.Name, gitopsRepo, writeBack, task, supersededCheck)
}

// Retry backoff bounds for the clone+update sequence. Backoff is capped
// exponential with full jitter (see gitUpdateBackoff): the first retries fire
// fast so the write-back can win a git push race against a competing writer
// before it advances the branch again, while later retries back off for a
// genuinely unavailable remote.
const (
	gitUpdateBaseBackoff = 250 * time.Millisecond
	gitUpdateMaxBackoff  = 2 * time.Second
)

// gitUpdateBackoff returns the delay before the next retry, given the 1-based
// number of the attempt that just failed. The full jitter it applies also
// de-synchronises multiple argo-watcher instances contending on one repo.
func gitUpdateBackoff(attempt uint) time.Duration {
	ceiling := gitUpdateBaseBackoff << (attempt - 1)
	// Guard the shift: a large attempt count overflows to <= 0; saturate at cap.
	if ceiling <= 0 || ceiling > gitUpdateMaxBackoff {
		ceiling = gitUpdateMaxBackoff
	}
	// math/rand is deliberate: this jitter only de-synchronises retries
	// (anti-thundering-herd). It guards no secret and gates no security
	// decision, so a non-crypto RNG is correct.
	// #nosec G404
	return time.Duration(rand.Int63n(int64(ceiling) + 1)) // NOSONAR: pseudorandom is safe here (retry jitter, not a security context)
}

// runGitUpdateWithRetry runs the clone+update sequence with per-attempt bounded
// contexts and a retry loop. The final attempt always invalidates the on-disk cache,
// so a poisoned cache (partial commit, stale ref, half-written file) self-heals.
//
// One stuck attempt cannot consume the budget of subsequent attempts. If parentCtx
// is already cancelled, the loop exits early without sleeping. The total worst-case
// wall clock is GitOpTimeout * GitMaxAttempts plus the sum of the inter-attempt
// backoffs, each bounded by gitUpdateMaxBackoff.
//
// Permanent errors (see updater.IsPermanent) short-circuit the loop — a bad SSH key
// or auth failure fails the same way on every attempt.
func runGitUpdateWithRetry(parentCtx context.Context, repo *updater.GitRepo, appName string, gitopsRepo *models.GitopsRepo, writeBack *appWriteBack, task *models.Task, isSuperseded func() bool) error {
	maxAttempts := repo.GitMaxAttempts()
	opTimeout := repo.GitOpTimeout()

	var lastErr error
	for attempt := uint(1); attempt <= maxAttempts; attempt++ {
		if isSuperseded != nil && isSuperseded() {
			slog.Info("Git update aborted: the task was superseded, taken over, or this replica is shutting down", "attempt", attempt, "max_attempts", maxAttempts, "id", task.Id)
			return ErrDeploymentSuperseded
		}

		invalidateCacheOnFinalAttempt(repo, attempt, maxAttempts, "id", task.Id)

		err := runGitUpdateAttempt(parentCtx, repo, opTimeout, appName, gitopsRepo, writeBack, task)
		if err == nil {
			if attempt > 1 {
				slog.Info("Git update succeeded", "attempt", attempt, "max_attempts", maxAttempts, "id", task.Id)
			}
			return nil
		}
		lastErr = err

		if updater.IsPermanent(err) {
			slog.Error("Git update failed with permanent error; not retrying", "attempt", attempt, "max_attempts", maxAttempts, "error", err, "id", task.Id)
			return err
		}

		if waitErr := backoffBeforeGitRetry(parentCtx, attempt, maxAttempts, nil, "error", err, "id", task.Id); waitErr != nil {
			return waitErr
		}
	}

	return fmt.Errorf("git update failed after %d attempts: %w", maxAttempts, lastErr)
}

// invalidateCacheOnFinalAttempt drops the on-disk clone before the last attempt, so
// a poisoned cache (partial commit, stale ref, half-written file) self-heals with a
// fresh clone. logArgs identify the task or the batch in the log lines.
func invalidateCacheOnFinalAttempt(repo *updater.GitRepo, attempt, maxAttempts uint, logArgs ...any) {
	if attempt != maxAttempts {
		return
	}
	slog.Warn("Final git update attempt: invalidating cache and performing fresh clone",
		append([]any{"attempt", attempt, "max_attempts", maxAttempts}, logArgs...)...)
	if invErr := repo.InvalidateCache(); invErr != nil {
		slog.Warn("Failed to invalidate cache before the final attempt; proceeding anyway",
			append([]any{"error", invErr}, logArgs...)...)
	}
}

// backoffBeforeGitRetry waits out the jittered backoff before the next attempt,
// unless this was the final one. It returns non-nil when the wait must not finish:
// parentCtx cancelled, or drainCh closed. A nil drainCh never fires: the single-app path has
// no batcher, and its supersede predicate reports a shutdown only with Postgres state.
func backoffBeforeGitRetry(parentCtx context.Context, attempt, maxAttempts uint, drainCh <-chan struct{}, logArgs ...any) error {
	if attempt >= maxAttempts {
		return nil
	}
	backoff := gitUpdateBackoff(attempt)
	slog.Warn("Git update attempt left work unresolved; retrying",
		append([]any{"attempt", attempt, "max_attempts", maxAttempts, "backoff", backoff}, logArgs...)...)

	// The drain is observed here, between attempts, never by cancelling the attempt's
	// own context: aborting mid-push would report a task failed while its commit is
	// already live in git. The cost is one more in-flight attempt before it completes.
	select {
	case <-parentCtx.Done():
		return fmt.Errorf("git update cancelled during backoff: %w", parentCtx.Err())
	case <-drainCh:
		slog.Warn("Git update stopped retrying: the batcher is draining for shutdown",
			append([]any{"attempt", attempt, "max_attempts", maxAttempts}, logArgs...)...)
		return errWritebackDraining
	case <-time.After(backoff):
		return nil
	}
}

// runGitUpdateAttempt performs one clone+update cycle, bounded by opTimeout.
func runGitUpdateAttempt(parentCtx context.Context, repo *updater.GitRepo, opTimeout time.Duration, appName string, gitopsRepo *models.GitopsRepo, writeBack *appWriteBack, task *models.Task) error {
	ctx, cancel := context.WithTimeout(parentCtx, opTimeout)
	defer cancel()

	if err := repo.Clone(ctx); err != nil {
		return fmt.Errorf("clone failed: %w", err)
	}

	committed, err := writeBack.commit(repo, appName, gitopsRepo, task)
	if err != nil {
		return fmt.Errorf("update failed: %w", err)
	}
	if !committed {
		return nil
	}

	if err := repo.Push(ctx); err != nil {
		return fmt.Errorf("update failed: %w", err)
	}
	return nil
}

// extractManagedImages maps each application alias from the annotations to its
// image name. Both halves of an "alias=image" entry are trimmed: a space left on
// either one makes the alias miss its tag annotation and the image miss the
// task's, which skips the write-back and leaves the rollout blaming the image.
func extractManagedImages(annotations map[string]string) (map[string]string, error) {
	managedImages := map[string]string{}

	value, declared := annotations[managedImagesAnnotation]
	if !declared {
		return managedImages, nil
	}

	for _, entry := range strings.Split(value, ",") {
		alias, image, err := parseManagedImage(entry)
		if err != nil {
			return nil, err
		}
		// Two images cannot share an alias: the loser would be declared managed,
		// match nothing, and let the write-back report success having written
		// neither. Two aliases sharing one image is a different, supported thing.
		if _, repeated := managedImages[alias]; repeated {
			return nil, fmt.Errorf("duplicate alias %q in %s annotation", alias, managedImagesAnnotation)
		}
		managedImages[alias] = image
	}

	return managedImages, nil
}

// parseManagedImage splits one "alias=image" entry, rejecting anything that could
// only fail later: a missing separator, an empty half, or a half still carrying a
// character it cannot hold. Salvaging a prefix instead would write back an image
// nobody asked for, or skip the write-back and leave the rollout blaming the image.
func parseManagedImage(entry string) (string, string, error) {
	alias, image, found := strings.Cut(entry, "=")
	alias, image = strings.TrimSpace(alias), strings.TrimSpace(image)

	if !found || unusableManagedImageHalf(alias) || unusableManagedImageHalf(image) {
		return "", "", fmt.Errorf("invalid format for %s annotation: %q is not alias=image", managedImagesAnnotation, strings.TrimSpace(entry))
	}

	return alias, image, nil
}

// unusableManagedImageHalf reports whether a trimmed half can never be matched.
// The alias becomes part of an annotation key and the image is a registry
// reference, so interior whitespace is impossible in either, and only the first
// "=" of an entry separates them.
func unusableManagedImageHalf(half string) bool {
	return half == "" || strings.ContainsFunc(half, unicode.IsSpace) || strings.Contains(half, "=")
}
