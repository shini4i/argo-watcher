package helpers

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestJitteredBackoff(t *testing.T) {
	const base, limit = 100 * time.Millisecond, time.Second

	for retries, ceiling := range map[uint]time.Duration{
		0:    base,
		1:    2 * base,
		3:    8 * base,
		4:    limit,
		63:   limit, // the shift overflows from here on
		1000: limit,
	} {
		var highest time.Duration
		for range 2000 {
			delay := JitteredBackoff(retries, base, limit)
			assert.GreaterOrEqual(t, delay, time.Duration(0))
			highest = max(highest, delay)
		}
		assert.LessOrEqual(t, highest, ceiling, "retries %d", retries)
		assert.Greater(t, highest, ceiling*9/10, "retries %d", retries)
	}
}
