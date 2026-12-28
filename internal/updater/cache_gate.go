package updater

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/shini4i/argo-watcher/internal/lock"
	"github.com/shini4i/argo-watcher/internal/models"
)

// ErrPurgeCancelled is returned by Purge when it was called off before deleting anything.
var ErrPurgeCancelled = errors.New("the cache purge was cancelled")

// cacheDirName matches the directory names getRepoCachePath creates: a 64-bit FNV
// hash in hex. Purge removes nothing else, so a misconfigured REPO_CACHE_PATH
// cannot make it delete files argo-watcher did not create.
var cacheDirName = regexp.MustCompile(`^[0-9a-f]{1,16}$`)

// RepoCacheGate guards the on-disk repository cache under one root directory.
// Write-backs share it through the locker returned by Guard; Purge takes it alone.
type RepoCacheGate struct {
	root string
	mu   sync.RWMutex
}

// NewRepoCacheGate returns a gate for the cache stored under root (REPO_CACHE_PATH).
func NewRepoCacheGate(root string) *RepoCacheGate {
	return &RepoCacheGate{root: root}
}

// Purge deletes every cached clone under the root and returns how many it removed.
// It waits for write-backs holding the cache, then holds it alone until the last deletion,
// so a write-back starting meanwhile waits for it instead of failing. When cancelled reports
// true after that wait, it deletes nothing and returns ErrPurgeCancelled.
func (g *RepoCacheGate) Purge(cancelled func() bool) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if cancelled() {
		return 0, ErrPurgeCancelled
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

// volumeStat holds the statfs fields Usage needs. A fragmentSize of 0 means the platform
// counts blocks in blockSize units.
type volumeStat struct {
	fragmentSize int64
	blockSize    int64
	blocks       uint64
	free         uint64
	available    uint64
}

// Usage reports the size of the filesystem holding the cache and the number of cached
// clones. AvailableBytes leaves out the blocks the filesystem reserves for root. A root
// not created yet holds no clones; its nearest existing parent gives the volume.
// It reads one statfs and the top-level directory names, whatever the clones hold.
func (g *RepoCacheGate) Usage() (models.RepoCacheUsage, error) {
	stat, err := statNearestVolume(g.root)
	if err != nil {
		return models.RepoCacheUsage{}, fmt.Errorf("failed to read the repository cache volume: %w", err)
	}
	usage, err := volumeUsage(stat)
	if err != nil {
		return models.RepoCacheUsage{}, err
	}

	entries, err := os.ReadDir(g.root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return models.RepoCacheUsage{}, fmt.Errorf("failed to list the repository cache: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() && cacheDirName.MatchString(entry.Name()) {
			usage.Repos++
		}
	}
	return usage, nil
}

// statNearestVolume reads the filesystem holding path, or its nearest existing parent
// when path does not exist yet.
func statNearestVolume(path string) (volumeStat, error) {
	for {
		stat, err := statVolume(path)
		parent := filepath.Dir(path)
		if !errors.Is(err, os.ErrNotExist) || parent == path {
			return stat, err
		}
		path = parent
	}
}

// volumeUsage converts a statfs result to bytes. The block counts are in fragment-size
// units (statfs(2)); a filesystem that leaves the fragment size unset uses the block size.
func volumeUsage(stat volumeStat) (models.RepoCacheUsage, error) {
	size := stat.fragmentSize
	if size == 0 {
		size = stat.blockSize
	}
	if size <= 0 {
		return models.RepoCacheUsage{}, fmt.Errorf("the repository cache volume reports an invalid block size: %d", size)
	}
	unit := uint64(size)
	return models.RepoCacheUsage{
		TotalBytes:     stat.blocks * unit,
		UsedBytes:      (stat.blocks - stat.free) * unit,
		AvailableBytes: stat.available * unit,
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
