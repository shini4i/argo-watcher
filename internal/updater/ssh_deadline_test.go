package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	cryptossh "golang.org/x/crypto/ssh"
	"golang.org/x/net/proxy"
)

// newSilentServer accepts connections and never answers, like a git host that hangs.
func newSilentServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		var conns []net.Conn
		for {
			conn, err := listener.Accept()
			if err != nil {
				break
			}
			conns = append(conns, conn)
		}
		for _, conn := range conns {
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-stopped
	})

	return listener.Addr().String()
}

// writeSSHKey generates a throwaway private key and points go-git at an empty known_hosts.
func writeSSHKey(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	block, err := cryptossh.MarshalPrivateKey(key, "")
	require.NoError(t, err)
	keyPath := filepath.Join(dir, "key")
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(block), 0600))

	knownHosts := filepath.Join(dir, "known_hosts")
	require.NoError(t, os.WriteFile(knownHosts, nil, 0600))
	t.Setenv("SSH_KNOWN_HOSTS", knownHosts)

	return keyPath
}

// A host that accepts the connection and says nothing must cost one attempt's budget,
// not hold the repository lock until the process restarts.
func TestGitOperations_SilentSSHHostIsBoundedByTheContext(t *testing.T) {
	openCached := func(t *testing.T, repo *GitRepo) {
		local, err := git.PlainInit(repo.getRepoCachePath(), false)
		require.NoError(t, err)
		_, err = local.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{repo.RepoURL}})
		require.NoError(t, err)
		repo.localRepo = local
	}

	cases := map[string]struct {
		prepare func(*testing.T, *GitRepo)
		run     func(*GitRepo, context.Context) error
	}{
		"fresh clone":               {func(*testing.T, *GitRepo) {}, (*GitRepo).Clone},
		"fetch into a cached clone": {openCached, (*GitRepo).Clone},
		"push":                      {openCached, (*GitRepo).Push},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			keyPath := writeSSHKey(t)
			repo := newTestRepo(t, GitClient{})
			repo.RepoURL = fmt.Sprintf("ssh://git@%s/repo.git", newSilentServer(t))
			auth, err := GitClient{}.AddSSHKey("git", keyPath, "")
			require.NoError(t, err)
			repo.sshAuth = auth
			tc.prepare(t, repo)

			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()

			done := make(chan error, 1)
			go func() { done <- tc.run(repo, ctx) }()

			select {
			case err := <-done:
				require.ErrorContains(t, err, "i/o timeout")
				assert.False(t, IsPermanent(err), "a hung host may recover, so the attempt must be retried")
			case <-time.After(5 * time.Second):
				t.Fatal("the operation outlived its context")
			}
		})
	}
}

func TestSSHDeadlineProxy(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	for _, repoURL := range []string{"git@example.com:team/repo.git", "ssh://git@example.com:2222/team/repo.git"} {
		assert.NotEmpty(t, sshDeadlineProxy(ctx, repoURL).URL, repoURL)
	}
	for _, repoURL := range []string{"https://example.com/repo.git", "/srv/repo", "file:///srv/repo"} {
		assert.Empty(t, sshDeadlineProxy(ctx, repoURL).URL, "only the SSH transport takes the dialer: %s", repoURL)
	}
	assert.Empty(t, sshDeadlineProxy(t.Context(), "git@example.com:team/repo.git").URL,
		"a context without a deadline leaves nothing to enforce")
}

func TestDeadlineDialer(t *testing.T) {
	t.Run("a deadline that already passed refuses to connect", func(t *testing.T) {
		dialer := deadlineDialer{deadline: time.Now().Add(-time.Second)}
		_, err := dialer.Dial("tcp", newSilentServer(t))
		require.ErrorContains(t, err, "i/o timeout")
	})

	t.Run("a malformed deadline is refused", func(t *testing.T) {
		_, err := proxy.FromURL(&url.URL{Scheme: sshDeadlineScheme, Host: "soon"}, proxy.Direct)
		require.Error(t, err)
	})
}
