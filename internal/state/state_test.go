package state

import (
	"errors"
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

// sweepRecorder reports each sweep on calls; every other method is left to the nil
// embedded interface, so any other call panics.
type sweepRecorder struct {
	TaskRepository
	calls chan struct{}
}

func (r sweepRecorder) SweepObsoleteTasks() error {
	r.calls <- struct{}{}
	return errors.New("database unavailable")
}

// The first sweep runs at once, not after an interval, and a failed sweep does not stop
// the loop. The loop goroutine outlives the test, asleep until the next interval.
func TestRunObsoleteTaskSweep_SweepsAtOnce(t *testing.T) {
	recorder := sweepRecorder{calls: make(chan struct{}, 1)}

	go RunObsoleteTaskSweep(recorder)

	select {
	case <-recorder.calls:
	case <-time.After(5 * time.Second):
		t.Fatal("the first sweep did not run at once")
	}
}
