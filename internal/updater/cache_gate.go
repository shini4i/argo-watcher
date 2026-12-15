package updater

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"

	"github.com/shini4i/argo-watcher/internal/lock"
)

// ErrActiveTasks is returned by Purge while any deployment is in progress.
var ErrActiveTasks = errors.New("deployments are in progress")

// ErrPurgeInProgress is returned by Purge when another purge is already running.
var ErrPurgeInProgress = errors.New("a cache purge is already running")

// cacheDirName matches the directory names getRepoCachePath creates: a 64-bit FNV
// hash in hex. Purge removes nothing else, so a misconfigured REPO_CACHE_PATH
// cannot make it delete files argo-watcher did not create.
var cacheDirName = regexp.MustCompile(`^[0-9a-f]{1,16}$`)

// RepoCacheGate guards the on-disk repository cache under one root directory.
// Write-backs share it through the locker returned by Guard; Purge takes it alone.
type RepoCacheGate struct {
	root    string
	mu      sync.RWMutex
	purging atomic.Bool
}

// NewRepoCacheGate returns a gate for the cache stored under root (REPO_CACHE_PATH).
func NewRepoCacheGate(root string) *RepoCacheGate {
	return &RepoCacheGate{root: root}
}

// Purging reports whether a purge is running. A nil gate never purges.
func (g *RepoCacheGate) Purging() bool {
	return g != nil && g.purging.Load()
}

// Purge deletes every cached clone under the root and returns how many it removed.
// It refuses with ErrPurgeInProgress when another purge runs, and with ErrActiveTasks
// or the error of hasActiveTasks when deployments are in progress or cannot be
// counted. It then waits for write-backs already holding the cache to finish.
func (g *RepoCacheGate) Purge(hasActiveTasks func() (bool, error)) (int, error) {
	if !g.purging.CompareAndSwap(false, true) {
		return 0, ErrPurgeInProgress
	}
	defer g.purging.Store(false)

	active, err := hasActiveTasks()
	if err != nil {
		return 0, fmt.Errorf("failed to check for active deployments: %w", err)
	}
	if active {
		return 0, ErrActiveTasks
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	entries, err := os.ReadDir(g.root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("failed to list the repository cache: %w", err)
	}

	removed := 0
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() || !cacheDirName.MatchString(entry.Name()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(g.root, entry.Name())); err != nil {
			errs = append(errs, err)
			continue
		}
		removed++
	}

	return removed, errors.Join(errs...)
}

// Guard wraps inner so that every callback it runs also holds the cache gate shared.
// All git write-backs run inside the per-repository lock, so a purge waits for them
// and a write-back that starts during a purge waits for the purge.
func (g *RepoCacheGate) Guard(inner lock.Locker) lock.Locker {
	return guardedLocker{inner: inner, gate: g}
}

// guardedLocker is the lock.Locker returned by RepoCacheGate.Guard.
type guardedLocker struct {
	inner lock.Locker
	gate  *RepoCacheGate
}

// WithLock takes the inner lock for key, then the cache gate shared, and runs f.
func (l guardedLocker) WithLock(key string, f func() error) error {
	return l.inner.WithLock(key, func() error {
		l.gate.mu.RLock()
		defer l.gate.mu.RUnlock()
		return f()
	})
}
