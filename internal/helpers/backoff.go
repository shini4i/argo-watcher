package helpers

import (
	"math/rand/v2"
	"time"
)

// JitteredBackoff returns a random wait between zero and base doubled once per retry
// already made, capped at limit. The randomness keeps several waiters from retrying in
// lockstep.
func JitteredBackoff(retries uint, base, limit time.Duration) time.Duration {
	ceiling := base << retries
	// A large shift overflows to zero or below.
	if ceiling <= 0 || ceiling > limit {
		ceiling = limit
	}
	// It guards no secret and gates no security decision, so a non-crypto RNG is correct.
	// #nosec G404
	return rand.N(ceiling + 1) // NOSONAR: pseudorandom is safe here (retry jitter, not a security context)
}
