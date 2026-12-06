package helixdb

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// A pause is derived — from the policy, the seed and the attempt — never
// drawn: the same three give the same wait, two seeds give two sequences,
// and the wait is the doubling pause and at most its quarter more (journal
// 037: a claim's jitter comes from the token's id, not from a generator).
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
	assert.Equal(t, Pause(p, 5, 3), Pause(p, 5, 3))
	assert.Zero(t, Pause(RetryPolicy{}, 1, 1), "no pause: no jitter")
}
