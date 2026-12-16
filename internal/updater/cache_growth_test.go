package updater

import (
	"context"
	"crypto/rand"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/shini4i/argo-watcher/internal/mocks"
)

// dirSize returns the total size in bytes of the regular files under root.
func dirSize(t *testing.T, root string) int64 {
	t.Helper()
	var total int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	require.NoError(t, err)
	return total
}

// commitToRemote commits files into the source repository and pushes them to its
// "origin", standing in for a writer other than argo-watcher.
func commitToRemote(t *testing.T, source *git.Repository, sourcePath string, files map[string][]byte) {
	t.Helper()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(sourcePath, name), content, 0o600))
	}
	worktree, err := source.Worktree()
	require.NoError(t, err)
	require.NoError(t, worktree.AddWithOptions(&git.AddOptions{All: true}))
	_, err = worktree.Commit("external change", &git.CommitOptions{
		Author: &object.Signature{Name: "Other", Email: "other@test.com", When: time.Now()},
	})
	require.NoError(t, err)
	require.NoError(t, source.Push(&git.PushOptions{RemoteName: "origin"}))
}

// A warm fetch must download only what changed. A shallow (Depth:1) fetch makes
// go-git receive a full snapshot of the tree as a new packfile every time the
// branch moved, and go-git never repacks, so the cache grows by the repository's
// size on every such write-back.
func TestClone_WarmFetchDoesNotRedownloadTheTree(t *testing.T) {
	sourcePath := t.TempDir()
	source, err := git.PlainInit(sourcePath, false)
	require.NoError(t, err)

	// About 2 MB of incompressible content, so a re-sent snapshot is unmistakable.
	files := make(map[string][]byte)
	for i := range 40 {
		content := make([]byte, 50*1024)
		_, err := rand.Read(content)
		require.NoError(t, err)
		files[fmt.Sprintf("blob-%02d.bin", i)] = content
	}

	remotePath := t.TempDir()
	_, err = git.PlainInit(remotePath, true)
	require.NoError(t, err)
	_, err = source.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{remotePath}})
	require.NoError(t, err)
	commitToRemote(t, source, sourcePath, files)

	handler := mocks.NewMockGitHandler(gomock.NewController(t))
	handler.EXPECT().AddSSHKey(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	handler.EXPECT().PlainOpen(gomock.Any()).DoAndReturn(git.PlainOpen).AnyTimes()
	handler.EXPECT().PlainClone(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(git.PlainCloneContext).AnyTimes()

	t.Setenv("SSH_KEY_PATH", "/dev/null")
	repo, err := NewGitRepo(remotePath, "master", "", "", t.TempDir(), handler)
	require.NoError(t, err)

	require.NoError(t, repo.Clone(context.Background()), "cold clone")
	objectsDir := filepath.Join(repo.localRepoPath, ".git", "objects")
	afterClone := dirSize(t, objectsDir)

	for i := range 5 {
		commitToRemote(t, source, sourcePath, map[string][]byte{"small.txt": []byte(fmt.Sprint("change ", i))})
		require.NoError(t, repo.Clone(context.Background()), "warm fetch %d", i)

		// A fetch that stops advancing the cache would also keep it small.
		remoteHead, err := source.Head()
		require.NoError(t, err)
		cacheHead, err := repo.localRepo.Head()
		require.NoError(t, err)
		require.Equal(t, remoteHead.Hash(), cacheHead.Hash(), "warm fetch %d must reach the new tip", i)
	}

	content, err := os.ReadFile(filepath.Join(repo.localRepoPath, "small.txt"))
	require.NoError(t, err)
	require.Equal(t, "change 4", string(content), "the worktree must hold the latest upstream change")

	afterFetches := dirSize(t, objectsDir)
	require.Less(t, afterFetches, afterClone+afterClone/2,
		"five small upstream changes grew the cache from %d to %d bytes", afterClone, afterFetches)
}
