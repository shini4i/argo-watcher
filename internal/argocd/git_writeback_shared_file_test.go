package argocd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/shini4i/argo-watcher/internal/updater"
)

// localGitClient is the production git client without the SSH key, for a file-path remote.
type localGitClient struct{ updater.GitClient }

func (localGitClient) AddSSHKey(string, string, string) (*ssh.PublicKeys, error) { return nil, nil }

// newLocalRemote creates a bare remote whose main branch holds apps/.gitkeep.
func newLocalRemote(t *testing.T) string {
	t.Helper()

	source := t.TempDir()
	repo, err := git.PlainInitWithOptions(source, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	})
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(filepath.Join(source, "apps"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(source, "apps", ".gitkeep"), nil, 0o600))
	worktree, err := repo.Worktree()
	require.NoError(t, err)
	_, err = worktree.Add("apps/.gitkeep")
	require.NoError(t, err)
	_, err = worktree.Commit("seed", &git.CommitOptions{
		Author: &object.Signature{Name: "Seed", Email: "seed@example.com", When: time.Now()},
	})
	require.NoError(t, err)

	remote := filepath.Join(t.TempDir(), "remote.git")
	_, err = git.PlainClone(remote, true, &git.CloneOptions{URL: source})
	require.NoError(t, err)
	return remote
}

// refusePushes makes the bare remote reject every update, as a protected branch does.
func refusePushes(t *testing.T, remote string) {
	t.Helper()
	hooks := filepath.Join(remote, "hooks")
	require.NoError(t, os.MkdirAll(hooks, 0o750))
	// #nosec G306 -- git runs a hook only when it is executable
	require.NoError(t, os.WriteFile(filepath.Join(hooks, "pre-receive"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
}

// Two apps may name one shared file. The second then finds its tag already written, but
// only in the local clone, so its outcome must be that of the push.
func TestRunBatchWriteBack_SharedFileFollowsThePush(t *testing.T) {
	t.Setenv("SSH_KEY_PATH", "/nonexistent/key")
	t.Setenv("GIT_OP_TIMEOUT", "30s")
	t.Setenv("GIT_MAX_ATTEMPTS", "1")

	run := func(t *testing.T, remote string, batch ...*batchWriteRequest) map[*batchWriteRequest]error {
		t.Helper()
		repo, err := updater.NewGitRepo(remote, "main", t.TempDir(), localGitClient{})
		require.NoError(t, err)
		return runBatchWriteBack(context.Background(), repo, batch, nil)
	}
	sharing := func(name string) *batchWriteRequest {
		req := batchReqFor(newAppWithImages(name), "apps", nil)
		req.gitopsRepo = &models.GitopsRepo{BranchName: "main", Path: "apps", Filename: "shared.yaml"}
		return req
	}

	t.Run("a refused push fails both", func(t *testing.T) {
		remote := newLocalRemote(t)
		refusePushes(t, remote)
		first, second := sharing("app-a"), sharing("app-b")

		outcomes := run(t, remote, first, second)

		assert.ErrorContains(t, outcomes[first], "push failed")
		assert.ErrorContains(t, outcomes[second], "push failed")
	})

	t.Run("an accepted push succeeds for both", func(t *testing.T) {
		first, second := sharing("app-a"), sharing("app-b")

		outcomes := run(t, newLocalRemote(t), first, second)

		require.Len(t, outcomes, 2)
		assert.NoError(t, outcomes[first])
		assert.NoError(t, outcomes[second])
	})

	t.Run("a tag already on the remote does not depend on the push", func(t *testing.T) {
		remote := newLocalRemote(t)
		settled := batchReqFor(newAppWithImages("app-settled"), "apps", nil)
		require.NoError(t, run(t, remote, settled)[settled])
		refusePushes(t, remote)
		changed := batchReqFor(newAppWithImages("app-new"), "apps", nil)

		outcomes := run(t, remote, changed, settled)

		assert.ErrorContains(t, outcomes[changed], "push failed")
		assert.NoError(t, outcomes[settled])
	})

	t.Run("nor does one in a file another app changed", func(t *testing.T) {
		remote := newLocalRemote(t)
		settled := sharing("app-settled")
		require.NoError(t, run(t, remote, settled)[settled])
		refusePushes(t, remote)
		changed := sharing("app-new")
		changed.app.Metadata.Annotations["argo-watcher/app.helm.image-tag"] = "other.tag"

		outcomes := run(t, remote, changed, settled)

		assert.ErrorContains(t, outcomes[changed], "push failed")
		assert.NoError(t, outcomes[settled])
	})
}

// A retry must judge the remote afresh: a push whose result was lost may have landed, and
// pushing again would then fail as already up to date.
func TestGitRepo_CloneForgetsUnpushedFiles(t *testing.T) {
	t.Setenv("SSH_KEY_PATH", "/nonexistent/key")
	ctx := context.Background()
	remote := newLocalRemote(t)

	commit := func(t *testing.T, repo *updater.GitRepo) bool {
		t.Helper()
		require.NoError(t, repo.Clone(ctx))
		overrides := &updater.ArgoOverrideFile{}
		overrides.Helm.Parameters = []updater.ArgoParameterOverride{{Name: "image.tag", Value: "v1.0.0"}}
		needsPush, err := repo.CommitAppLocal("app-a", "apps", "", overrides, nil)
		require.NoError(t, err)
		return needsPush
	}

	retrying, err := updater.NewGitRepo(remote, "main", t.TempDir(), localGitClient{})
	require.NoError(t, err)
	landed, err := updater.NewGitRepo(remote, "main", t.TempDir(), localGitClient{})
	require.NoError(t, err)

	require.True(t, commit(t, retrying))
	require.True(t, commit(t, landed))
	require.NoError(t, landed.Push(ctx))

	assert.False(t, commit(t, retrying), "the remote already holds this content")
}
