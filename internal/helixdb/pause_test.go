package helixdb

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// A pause is derived from the policy, the seed and the attempt, never drawn: no test
// depends on a generator.
func TestPauseIsDerivedFromTheSeedAndTheAttempt(t *testing.T) {
	p := RetryPolicy{Base: time.Millisecond, Max: 10 * time.Millisecond}
	for attempt := 1; attempt <= 6; attempt++ {
		base := min(time.Millisecond<<uint(attempt-1), p.Max)
		got := Pause(p, 1, attempt)
		assert.GreaterOrEqual(t, got, base, "attempt %d", attempt)
		assert.LessOrEqual(t, got, base+base/4, "attempt %d", attempt)
		assert.Equal(t, got, Pause(p, 1, attempt), "the same each time")
	}
	distinct := map[time.Duration]bool{}
	for seed := range uint64(16) {
		distinct[Pause(p, seed, 4)] = true
	}
	assert.Greater(t, len(distinct), 1, "two seeds do not meet at one instant")
	assert.Zero(t, Pause(RetryPolicy{}, 1, 1), "no pause: no jitter")
}
