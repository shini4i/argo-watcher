package updater

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/shini4i/argo-watcher/internal/lock"
)

// ErrActiveTasks is returned by Purge while a deployment with a valid credential runs.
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

// Purge deletes every cached clone under the root and returns how many it removed.
// It refuses with ErrPurgeInProgress, ErrActiveTasks or the error of hasActiveTasks.
// It waits for write-backs holding the cache, then holds it alone from the check to the
// last deletion, so a write-back starting meanwhile waits for it instead of failing.
func (g *RepoCacheGate) Purge(hasActiveTasks func() (bool, error)) (int, error) {
	if !g.purging.CompareAndSwap(false, true) {
		return 0, ErrPurgeInProgress
	}
	defer g.purging.Store(false)

	g.mu.Lock()
	defer g.mu.Unlock()

	active, err := hasActiveTasks()
	if err != nil {
		return 0, fmt.Errorf("failed to check for active deployments: %w", err)
	}
	if active {
		return 0, ErrActiveTasks
	}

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

// RepoCacheUsage describes the volume holding the cache and how many clones it holds.
// The byte counts cover the whole filesystem under the root, which on a dedicated
// volume is the cache itself.
type RepoCacheUsage struct {
	TotalBytes     uint64 `json:"total_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
	Repos          int    `json:"repos"`
}

// Usage reports the size of the filesystem holding the cache and the number of cached
// clones. AvailableBytes is what an unprivileged process can still write, so it leaves
// out the blocks the filesystem reserves for root. It reads one statfs and the top-level
// directory names only, so it costs the same whatever the clones hold.
func (g *RepoCacheGate) Usage() (RepoCacheUsage, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(g.root, &stat); err != nil {
		return RepoCacheUsage{}, fmt.Errorf("failed to read the repository cache volume: %w", err)
	}

	entries, err := os.ReadDir(g.root)
	if err != nil {
		return RepoCacheUsage{}, fmt.Errorf("failed to list the repository cache: %w", err)
	}
	repos := 0
	for _, entry := range entries {
		if entry.IsDir() && cacheDirName.MatchString(entry.Name()) {
			repos++
		}
	}

	usage, err := volumeUsage(stat)
	if err != nil {
		return RepoCacheUsage{}, err
	}
	usage.Repos = repos
	return usage, nil
}

// volumeUsage converts a statfs result to bytes. The block counts are in fragment-size
// units (statfs(2)); a filesystem that leaves the fragment size unset uses the block size.
func volumeUsage(stat syscall.Statfs_t) (RepoCacheUsage, error) {
	size := stat.Frsize
	if size == 0 {
		size = stat.Bsize
	}
	if size <= 0 {
		return RepoCacheUsage{}, fmt.Errorf("the repository cache volume reports an invalid block size: %d", size)
	}
	blockSize := uint64(size)
	return RepoCacheUsage{
		TotalBytes:     stat.Blocks * blockSize,
		UsedBytes:      (stat.Blocks - stat.Bfree) * blockSize,
		AvailableBytes: stat.Bavail * blockSize,
	}, nil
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
