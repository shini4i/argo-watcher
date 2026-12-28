// Package replica tracks the running server instances, so that any of them can report the
// repository cache of all of them and ask each one to purge its own.
package replica

import (
	"sync"
	"time"

	"github.com/shini4i/argo-watcher/internal/models"
)

const (
	// HeartbeatInterval is how often a replica reports itself and its cache usage.
	HeartbeatInterval = 5 * time.Second

	// PurgePollInterval is how often a replica looks for a purge requested of it.
	PurgePollInterval = 2 * time.Second

	// liveWindow is how long after its last heartbeat a replica still counts as running.
	// Several heartbeats fit in it, so a database blip does not hide a live replica.
	liveWindow = 30 * time.Second

	// forgetAfter is how long the row of a stopped replica is kept. Until then a replica
	// returning under the same name still finds the purge it was asked for.
	forgetAfter = 24 * time.Hour
)

// Replica is one running server instance.
type Replica struct {
	Name string `json:"name"`
	// Usage is nil when the replica could not read its cache volume.
	Usage *models.RepoCacheUsage `json:"usage"`
	// PurgePending is true from the purge request until the replica has carried it out.
	PurgePending bool `json:"purge_pending"`
	// LastPurge is nil while the replica has not finished a purge.
	LastPurge *PurgeResult `json:"last_purge"`
}

// PurgeResult is the outcome of a finished purge. A failed one may still have removed clones.
type PurgeResult struct {
	FinishedAt time.Time `json:"finished_at"`
	Removed    int       `json:"removed"`
	Failed     bool      `json:"failed"`
}

// Store is the registry of running replicas as one of them, the calling instance, sees it.
type Store interface {
	// Heartbeat records that this instance runs and what its cache uses; nil means unknown.
	Heartbeat(usage *models.RepoCacheUsage) error
	// Leave takes this instance off the list. A purge requested of it stays pending.
	Leave() error
	// List returns the running replicas ordered by name.
	List() ([]Replica, error)
	// RequestPurge asks the named running replica, or all of them when name is empty, to
	// purge its cache. It returns how many were asked. A pending purge is not repeated.
	RequestPurge(name string) (int, error)
	// PurgeRequested reports whether this instance has a purge to carry out.
	PurgeRequested() (bool, error)
	// FinishPurge records the outcome of the purge requested of this instance.
	FinishPurge(removed int, failed bool) error
}

// InMemoryStore is the registry of a single instance: it only ever holds itself.
type InMemoryStore struct {
	mu   sync.Mutex
	self Replica
}

// NewInMemoryStore returns a Store holding only the instance called name.
func NewInMemoryStore(name string) *InMemoryStore {
	return &InMemoryStore{self: Replica{Name: name}}
}

// Heartbeat records the cache usage. The error is always nil, as for every method here.
func (s *InMemoryStore) Heartbeat(usage *models.RepoCacheUsage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.self.Usage = usage
	return nil
}

// Leave does nothing: the registry ends with the process.
func (s *InMemoryStore) Leave() error {
	return nil
}

// List returns this instance, which runs by definition when it is asked.
func (s *InMemoryStore) List() ([]Replica, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []Replica{s.self}, nil
}

// RequestPurge marks this instance when name is empty or its own.
func (s *InMemoryStore) RequestPurge(name string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name != "" && name != s.self.Name {
		return 0, nil
	}
	s.self.PurgePending = true
	return 1, nil
}

// PurgeRequested reports whether a purge is pending.
func (s *InMemoryStore) PurgeRequested() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.self.PurgePending, nil
}

// FinishPurge clears the pending purge and keeps its outcome.
func (s *InMemoryStore) FinishPurge(removed int, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.self.PurgePending = false
	s.self.LastPurge = &PurgeResult{FinishedAt: time.Now(), Removed: removed, Failed: failed}
	return nil
}
