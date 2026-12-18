package state

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/argo-watcher/internal/config"
)

func TestNewState_success(t *testing.T) {
	cfg := &config.ServerConfig{
		StateType: "in-memory",
	}

	state, err := NewState(cfg)

	assert.NotNil(t, state)

	assert.Nil(t, err)
}

func TestNewState_fail(t *testing.T) {
	cfg := &config.ServerConfig{
		StateType: "non-existing-state",
	}

	state, err := NewState(cfg)

	assert.Nil(t, state)

	assert.NotNil(t, err)
}

// sweepRecorder fails its first sweep and reports each one on calls. Every other method
// is left to the nil embedded interface, so any other call panics.
type sweepRecorder struct {
	TaskRepository
	calls chan struct{}
	count *atomic.Int32
}

func (r sweepRecorder) SweepObsoleteTasks() error {
	r.calls <- struct{}{}
	if r.count.Add(1) == 1 {
		return errors.New("database unavailable")
	}
	return nil
}

// The first sweep runs at once, and the loop keeps sweeping after a failed sweep and
// after a successful one. The loop goroutine outlives the test.
func TestRunObsoleteTaskSweep(t *testing.T) {
	recorder := sweepRecorder{calls: make(chan struct{}), count: &atomic.Int32{}}

	go RunObsoleteTaskSweep(recorder, time.Millisecond)

	for sweep := 1; sweep <= 3; sweep++ {
		select {
		case <-recorder.calls:
		case <-time.After(5 * time.Second):
			t.Fatalf("sweep %d did not run", sweep)
		}
	}
}
