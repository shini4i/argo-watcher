package argocd

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	cryptossh "golang.org/x/crypto/ssh"

	"github.com/shini4i/argo-watcher/internal/mocks"
	"github.com/shini4i/argo-watcher/internal/models"
)

// newBatchReq builds a minimal request for a given repo URL and branch. The app,
// task, and supersede predicate are unused by the fake flush functions in these
// tests, which exercise only the Batcher's coalescing/fan-out logic.
func newBatchReq(repoURL, branch string) *batchWriteRequest {
	return &batchWriteRequest{
		gitopsRepo: &models.GitopsRepo{RepoUrl: repoURL, BranchName: branch},
		resultCh:   make(chan error, 1),
	}
}

// waitForPendingLen blocks until the batcher has exactly want requests queued for
// key, so tests can deterministically enqueue into an in-flight flush without
// relying on sleeps.
func waitForPendingLen(t *testing.T, b *Batcher, key string, want int) {
	t.Helper()
	require.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.pending[key]) == want
	}, 2*time.Second, time.Millisecond, "expected %d pending requests for key", want)
}

// gatedFlush returns a fake flushFn that signals its batch size on started when a
// flush begins, blocks until release is closed, then delivers the given outcome to
// every request. The started signal lets tests guarantee a flush is in flight
// before enqueuing more requests, making coalescing deterministic.
func gatedFlush(started chan<- int, release <-chan struct{}, outcome error) func([]*batchWriteRequest) {
	return func(batch []*batchWriteRequest) {
		started <- len(batch)
		<-release
		for _, req := range batch {
			req.resultCh <- outcome
		}
	}
}

func TestBatcher_IdleKeyFlushesImmediately(t *testing.T) {
	b := NewBatcher(nil, "", 20, nil)

	started := make(chan int, 1)
	release := make(chan struct{})
	close(release)
	b.flushFn = gatedFlush(started, release, nil)

	require.NoError(t, b.Submit(newBatchReq("repo", "main")))
	assert.Equal(t, 1, <-started, "an idle key must flush a single request immediately")
}

func TestBatcher_CoalescesRequestsDuringInFlightFlush(t *testing.T) {
	b := NewBatcher(nil, "", 20, nil)
	key := batchKey(&models.GitopsRepo{RepoUrl: "repo", BranchName: "main"})

	started := make(chan int, 4)
	release := make(chan struct{})
	b.flushFn = gatedFlush(started, release, nil)

	done := make(chan error, 3)
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	assert.Equal(t, 1, <-started, "req1 flushes alone")

	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	waitForPendingLen(t, b, key, 2)

	close(release)
	assert.Equal(t, 2, <-started, "req2+req3 coalesce into a single second flush")
	for i := 0; i < 3; i++ {
		require.NoError(t, <-done)
	}
}

func TestBatcher_SizeCapBoundsFlush(t *testing.T) {
	b := NewBatcher(nil, "", 2, nil) // cap each flush at 2 apps
	key := batchKey(&models.GitopsRepo{RepoUrl: "repo", BranchName: "main"})

	started := make(chan int, 8)
	release := make(chan struct{})
	var mu sync.Mutex
	seen := map[*batchWriteRequest]int{}
	b.flushFn = func(batch []*batchWriteRequest) {
		started <- len(batch)
		<-release
		mu.Lock()
		for _, req := range batch {
			seen[req]++
		}
		mu.Unlock()
		for _, req := range batch {
			req.resultCh <- nil
		}
	}

	r0 := newBatchReq("repo", "main")
	done := make(chan error, 5)
	go func() { done <- b.Submit(r0) }()
	assert.Equal(t, 1, <-started)

	rest := make([]*batchWriteRequest, 4)
	for i := range rest {
		rest[i] = newBatchReq("repo", "main")
		r := rest[i]
		go func() { done <- b.Submit(r) }()
	}
	waitForPendingLen(t, b, key, 4)

	close(release)
	assert.Equal(t, 2, <-started)
	assert.Equal(t, 2, <-started)
	for i := 0; i < 5; i++ {
		require.NoError(t, <-done)
	}

	// Identity invariant: every submitted request is flushed exactly once — the
	// slice hand-off across the size-cap boundary neither drops nor duplicates.
	mu.Lock()
	defer mu.Unlock()
	all := append([]*batchWriteRequest{r0}, rest...)
	require.Len(t, seen, len(all))
	for _, req := range all {
		assert.Equal(t, 1, seen[req], "each request must be flushed exactly once")
	}
}

func TestBatcher_ZeroSizeCapStillFlushes(t *testing.T) {
	b := NewBatcher(nil, "", 0, nil)
	key := batchKey(&models.GitopsRepo{RepoUrl: "repo", BranchName: "main"})

	started := make(chan int, 3)
	release := make(chan struct{})
	b.flushFn = gatedFlush(started, release, nil)

	done := make(chan error, 3)
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	nextFlushSize := func() int {
		select {
		case size := <-started:
			return size
		case <-time.After(2 * time.Second):
			t.Fatal("a zero cap must not leave requests unflushed")
			return 0
		}
	}
	require.Equal(t, 1, nextFlushSize(), "a zero cap must flush one request at a time")

	// Queue two more behind the held flush, so a cap above 1 would coalesce them.
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	waitForPendingLen(t, b, key, 2)

	close(release)
	assert.Equal(t, 1, nextFlushSize(), "a zero cap must flush one request at a time")
	assert.Equal(t, 1, nextFlushSize(), "a zero cap must flush one request at a time")
	for i := 0; i < 3; i++ {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("a zero cap must deliver every request's outcome")
		}
	}
}

func TestBatcher_FanOutDeliversPerRequestOutcome(t *testing.T) {
	b := NewBatcher(nil, "", 20, nil)
	key := batchKey(&models.GitopsRepo{RepoUrl: "repo", BranchName: "main"})

	errForSecond := &stringError{"boom"}
	started := make(chan int, 4)
	release := make(chan struct{})
	b.flushFn = func(batch []*batchWriteRequest) {
		started <- len(batch)
		<-release
		for i, req := range batch {
			if i == 1 {
				req.resultCh <- errForSecond
			} else {
				req.resultCh <- nil
			}
		}
	}

	go func() { _ = b.Submit(newBatchReq("repo", "main")) }()
	assert.Equal(t, 1, <-started)

	res := make(chan error, 2)
	go func() { res <- b.Submit(newBatchReq("repo", "main")) }()
	go func() { res <- b.Submit(newBatchReq("repo", "main")) }()
	waitForPendingLen(t, b, key, 2)

	close(release)
	got := []error{<-res, <-res}
	assert.Contains(t, got, error(errForSecond), "one request must receive its own error")
	assert.Contains(t, got, nil, "the other must receive success")
}

func TestBatcher_DistinctKeysFlushIndependently(t *testing.T) {
	b := NewBatcher(nil, "", 20, nil)

	var mu sync.Mutex
	inFlight := 0
	maxInFlight := 0
	proceed := make(chan struct{})
	b.flushFn = func(batch []*batchWriteRequest) {
		mu.Lock()
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		mu.Unlock()
		<-proceed
		for _, req := range batch {
			req.resultCh <- nil
		}
	}

	done := make(chan error, 2)
	// Two different branches => two keys => two concurrent flush goroutines.
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	go func() { done <- b.Submit(newBatchReq("repo", "dev")) }()

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return maxInFlight == 2
	}, 2*time.Second, time.Millisecond, "distinct keys must flush concurrently")

	close(proceed)
	require.NoError(t, <-done)
	require.NoError(t, <-done)
}

func TestBatcher_CloseDrainsPendingAndUnblocksWaiters(t *testing.T) {
	b := NewBatcher(nil, "", 20, nil)
	key := batchKey(&models.GitopsRepo{RepoUrl: "repo", BranchName: "main"})

	started := make(chan int, 4)
	release := make(chan struct{})
	b.flushFn = gatedFlush(started, release, nil)

	done := make(chan error, 3)
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	assert.Equal(t, 1, <-started)
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	go func() { done <- b.Submit(newBatchReq("repo", "main")) }()
	waitForPendingLen(t, b, key, 2)

	// Release flushes, then Close must wait for the in-flight loop to drain every
	// queued request before returning (generous deadline: it should not fire).
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b.Close(ctx)

	for i := 0; i < 3; i++ {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("Close returned before all enqueued requests were flushed")
		}
	}
}

func TestBatcher_CloseIsBoundedWhenFlushStuck(t *testing.T) {
	b := NewBatcher(nil, "", 20, nil)

	// A flush that never returns (e.g. stuck on the lock or an unreachable remote).
	stuck := make(chan struct{})
	defer close(stuck) // release the goroutine at test end so it does not leak
	b.flushFn = func(batch []*batchWriteRequest) {
		<-stuck
		for _, req := range batch {
			req.resultCh <- nil
		}
	}

	go func() { _ = b.Submit(newBatchReq("repo", "main")) }()
	// Give the flush a moment to start, then Close with a short deadline: it must
	// return when the deadline expires rather than blocking on the stuck flush.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	returned := make(chan struct{})
	go func() { b.Close(ctx); close(returned) }()
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return despite its context deadline — drain wait is unbounded")
	}
}

func TestBatcher_SubmitAfterCloseIsRejected(t *testing.T) {
	b := NewBatcher(nil, "", 20, nil)
	b.flushFn = func(batch []*batchWriteRequest) {
		for _, req := range batch {
			req.resultCh <- nil
		}
	}

	b.Close(context.Background())

	err := b.Submit(newBatchReq("repo", "main"))
	require.ErrorIs(t, err, errBatcherClosed)
}

type stringError struct{ s string }

func (e *stringError) Error() string { return e.s }

// TestBatcher_FlushDeliversLockError exercises the real flush path (not an
// injected fake): the batch-size metric is observed, and when the locker fails to
// acquire, that error is fanned out to every submitter rather than leaving them
// blocked on their result channels.
func TestBatcher_FlushDeliversLockError(t *testing.T) {
	// SSH_KEY_PATH only needs to be SET so updater.NewGitRepo can load its config;
	// the key file is never opened here because the spyLocker fails the lock before
	// flush ever reaches Clone/AddSSHKey. A non-existent path is therefore fine and
	// makes explicit that the lock error — not a key-validation error — is asserted.
	t.Setenv("SSH_KEY_PATH", "/nonexistent/key")

	ctrl := gomock.NewController(t)
	metrics := mocks.NewMockMetricsInterface(ctrl)
	metrics.EXPECT().ObserveGitBatchSize(1).Times(1)

	locker := &spyLocker{err: errors.New("lock boom")}
	b := NewBatcher(locker, t.TempDir(), 20, metrics)
	// Note: flushFn is intentionally NOT overridden, so b.flush runs for real.

	req := newBatchReq("git@example.com:test/repo.git", "main")
	req.gitopsRepo.Path = "apps"
	// Populated so this test fails on the assertion rather than on a nil dereference if a
	// duration is ever observed on a path where the lock was never acquired.
	req.app = newAppWithImages("app-a")
	req.task = newImageTask()
	req.task.App = "app-a"

	err := b.Submit(req)

	require.EqualError(t, err, "lock boom", "lock acquisition failure must reach the submitter")
	assert.True(t, locker.called)
}

// TestBatcher_CloseSignalsDrain verifies exactly two things: Close publishes the
// drain signal, and repeated Close calls neither panic nor re-close the channel
// (Run() is not the only caller — tests and future callers may Close twice). It does
// NOT cover the wiring of that signal into the retry loop; that is
// TestBatcher_FlushThreadsDrainIntoRetryLoop.
func TestBatcher_CloseSignalsDrain(t *testing.T) {
	b := NewBatcher(nil, "", 20, nil)

	select {
	case <-b.drainCh:
		t.Fatal("drain must not be signalled before Close")
	default:
	}

	b.Close(context.Background())
	b.Close(context.Background())

	select {
	case <-b.drainCh:
	default:
		t.Fatal("Close must signal the drain so in-flight retry loops stop early")
	}
}

// writeThrowawaySSHKey generates an ed25519 key in a temp dir and returns its path.
// The real flush path loads the key before it can reach Clone, and a MISSING key is
// classified permanent by updater.IsPermanent — which would short-circuit the retry
// loop before any backoff and silently make the drain untestable. A valid key is
// therefore required to exercise the retry boundary at all.
func writeThrowawaySSHKey(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	pemBlock, err := cryptossh.MarshalPrivateKey(priv, "")
	require.NoError(t, err)
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(pemBlock), 0600))
	return keyPath
}

// TestBatcher_FlushThreadsDrainIntoRetryLoop covers the one production link between
// Close and the retry loop: b.flush passing b.drainCh to runBatchWriteBack. Every
// other drain test either overrides flushFn or injects its own channel, so replacing
// that argument with nil would leave them all green while the feature is dead in
// production.
//
// The real flush runs (flushFn is NOT overridden) against a closed local port, which
// yields a retriable dial error, and the drain is signalled before Submit so the
// first backoff observes it. With GIT_MAX_ATTEMPTS=20 the two outcomes are far apart:
// wired, one attempt and "stopped early"; unwired, twenty attempts and a message
// naming the spent budget.
func TestBatcher_FlushThreadsDrainIntoRetryLoop(t *testing.T) {
	t.Setenv("SSH_KEY_PATH", writeThrowawaySSHKey(t))
	t.Setenv("GIT_OP_TIMEOUT", "5s")
	t.Setenv("GIT_MAX_ATTEMPTS", "20")

	locker := &spyLocker{}
	b := NewBatcher(locker, t.TempDir(), 20, nil)

	// Signal the drain directly rather than via Close: Close would also set the
	// closed flag, and Submit rejects requests after that — the request has to be
	// accepted and reach the real flush for this wiring to be observable.
	close(b.drainCh)

	// Port 1 is reserved and never listening, so the clone fails fast with a dial
	// error (retriable), reaching the backoff where the drain is observed.
	req := newBatchReq("ssh://git@127.0.0.1:1/test/repo.git", "main")
	req.gitopsRepo.Path = "apps"
	req.app = newAppWithImages("app-a")
	req.task = newImageTask()

	err := b.Submit(req)

	require.Error(t, err)
	assert.ErrorIs(t, err, errWritebackDraining, "flush must pass its drain channel into the retry loop")
	assert.NotContains(t, err.Error(), "after 20 attempts", "the retry budget must not have been spent")
	assert.True(t, locker.called, "the real flush path must have run")
}

// GIT_BATCH_WRITEBACK must not silently retire the two write-back histograms: both are
// documented in observability.md with no batch caveat and the shipped dashboard queries them.
// The clone fails here; the successful batch is covered by its own test below.
func TestBatcher_FlushObservesDurationsForEveryAppInTheBatch(t *testing.T) {
	// Only needs to be SET so updater.NewGitRepo can load its config; the clone that
	// follows fails, which is deliberate — a failed write-back is the slow, retried one
	// the histograms exist to surface, so it must still be measured.
	t.Setenv("SSH_KEY_PATH", "/nonexistent/key")

	apps := []string{"app-a", "app-b"}

	ctrl := gomock.NewController(t)
	metrics := mocks.NewMockMetricsInterface(ctrl)
	metrics.EXPECT().ObserveGitBatchSize(len(apps)).Times(1)
	// One lock and one clone/commit/push serve the whole batch, so every app it carried
	// waited that long and took that long.
	// The wait is measured from Submit, not from the lock: flushLoop serialises flushes per
	// repo, so timing the lock alone would report near-zero however long an app queued.
	const queued = 40 * time.Millisecond
	for _, app := range apps {
		metrics.EXPECT().ObserveGitLockWaitDuration(app, gomock.Cond(func(v float64) bool {
			return v >= queued.Seconds()
		})).Times(1)
		metrics.EXPECT().ObserveGitWritebackDuration(app, gomock.Any()).Times(1)
	}

	locker := &spyLocker{}
	b := NewBatcher(locker, t.TempDir(), 20, metrics)

	batch := make([]*batchWriteRequest, 0, len(apps))
	for _, app := range apps {
		req := newBatchReq("git@example.com:test/repo.git", "main")
		req.gitopsRepo.Path = "apps"
		req.app = newAppWithImages(app)
		req.task = newImageTask()
		req.task.App = app
		req.enqueuedAt = time.Now().Add(-queued)
		batch = append(batch, req)
	}

	// flush is called directly: the queueing that assembles a batch is covered elsewhere,
	// and a hand-built batch makes the per-app fan-out deterministic.
	b.flush(batch)

	assert.True(t, locker.called, "the real flush path must have run")
}

// The wait is measured from the stamp Submit puts on the request, so that stamp has to be
// covered through the real Submit path: without it every app would report the time since the
// zero Time — about two millennia — and poison the histogram rather than leave it empty.
func TestBatcher_SubmitStampsTheRequestSoLockWaitIsSane(t *testing.T) {
	t.Setenv("SSH_KEY_PATH", "/nonexistent/key")

	var lockWait float64
	ctrl := gomock.NewController(t)
	metrics := mocks.NewMockMetricsInterface(ctrl)
	metrics.EXPECT().ObserveGitBatchSize(1).Times(1)
	metrics.EXPECT().ObserveGitLockWaitDuration("app-a", gomock.Any()).
		Do(func(_ string, seconds float64) { lockWait = seconds }).Times(1)
	metrics.EXPECT().ObserveGitWritebackDuration("app-a", gomock.Any()).Times(1)

	b := NewBatcher(&spyLocker{}, t.TempDir(), 20, metrics)

	req := newBatchReq("git@example.com:test/repo.git", "main")
	req.gitopsRepo.Path = "apps"
	req.app = newAppWithImages("app-a")
	req.task = newImageTask()
	req.task.App = "app-a"

	// The clone fails, which is fine: the durations are recorded either way.
	require.Error(t, b.Submit(req))

	assert.GreaterOrEqual(t, lockWait, 0.0)
	assert.Less(t, lockWait, 60.0, "an unstamped request would report the time since the zero Time")
}

// The shortcut before the lock: no lock was requested, so no wait and no work happened,
// and reporting either would invent a measurement.
func TestBatcher_FlushWithoutAGitRepoDeliversTheErrorAndObservesNoDurations(t *testing.T) {
	t.Setenv("SSH_KEY_PATH", "/nonexistent/key")
	// Rejected by NewGitConfig, so updater.NewGitRepo fails before flush reaches the lock.
	t.Setenv("GIT_OP_TIMEOUT", "0s")

	ctrl := gomock.NewController(t)
	metrics := mocks.NewMockMetricsInterface(ctrl)
	// Only the batch size is declared: any duration observation fails as an unexpected call.
	metrics.EXPECT().ObserveGitBatchSize(1).Times(1)

	locker := &spyLocker{}
	b := NewBatcher(locker, t.TempDir(), 20, metrics)

	req := newBatchReq("git@example.com:test/repo.git", "main")
	req.gitopsRepo.Path = "apps"
	req.app = newAppWithImages("app-a")
	req.task = newImageTask()
	req.task.App = "app-a"

	require.Error(t, b.Submit(req))
	assert.False(t, locker.called, "the batch must short-circuit before the lock")
}

// seedLocalRemote builds a bare git repository on disk, seeded with the apps/ directory the
// write-back commits into. A filesystem remote needs no network and no host key, which is what
// makes a SUCCESSFUL batch reachable here at all.
func seedLocalRemote(t *testing.T) string {
	t.Helper()

	seed := t.TempDir()
	repo, err := gogit.PlainInit(seed, false)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(seed, "apps"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(seed, "apps", ".gitkeep"), nil, 0o600))

	wt, err := repo.Worktree()
	require.NoError(t, err)
	_, err = wt.Add("apps/.gitkeep")
	require.NoError(t, err)
	_, err = wt.Commit("seed", &gogit.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()},
	})
	require.NoError(t, err)

	bare := filepath.Join(t.TempDir(), "origin.git")
	_, err = gogit.PlainClone(bare, true, &gogit.CloneOptions{URL: seed})
	require.NoError(t, err)

	return bare
}

// The failing-batch test above proves the observation is not skipped; this one proves it is
// not confined to an error path. Without it, moving the defer into a failure branch would
// leave the whole suite green.
func TestBatcher_FlushObservesDurationsOnASuccessfulBatch(t *testing.T) {
	t.Setenv("SSH_KEY_PATH", writeThrowawaySSHKey(t))
	t.Setenv("GIT_OP_TIMEOUT", "60s")
	t.Setenv("GIT_MAX_ATTEMPTS", "3")

	remote := seedLocalRemote(t)
	apps := []string{"app-a", "app-b"}

	ctrl := gomock.NewController(t)
	metrics := mocks.NewMockMetricsInterface(ctrl)
	metrics.EXPECT().ObserveGitBatchSize(len(apps)).Times(1)
	for _, app := range apps {
		metrics.EXPECT().ObserveGitLockWaitDuration(app, gomock.Any()).Times(1)
		metrics.EXPECT().ObserveGitWritebackDuration(app, gomock.Any()).Times(1)
	}

	b := NewBatcher(&spyLocker{}, t.TempDir(), 20, metrics)

	batch := make([]*batchWriteRequest, 0, len(apps))
	for _, app := range apps {
		req := newBatchReq(remote, "master")
		req.gitopsRepo.Path = "apps"
		req.app = newAppWithImages(app)
		req.task = newImageTask()
		req.task.App = app
		req.enqueuedAt = time.Now()
		batch = append(batch, req)
	}

	b.flush(batch)

	// The observation only means anything if the batch actually landed.
	for _, req := range batch {
		assert.NoError(t, <-req.resultCh, "app %s must succeed", req.task.App)
	}
	assert.Equal(t, 2, countRemoteCommitsBeyondSeed(t, remote), "one commit per app")
}

// countRemoteCommitsBeyondSeed reports how many commits the write-back added on top of the
// single seed commit.
func countRemoteCommitsBeyondSeed(t *testing.T, remote string) int {
	t.Helper()

	dir := t.TempDir()
	repo, err := gogit.PlainClone(dir, false, &gogit.CloneOptions{URL: remote})
	require.NoError(t, err)

	iter, err := repo.Log(&gogit.LogOptions{})
	require.NoError(t, err)

	total := 0
	require.NoError(t, iter.ForEach(func(*object.Commit) error {
		total++
		return nil
	}))

	return total - 1
}
