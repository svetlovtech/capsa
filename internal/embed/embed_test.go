package embed

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTimedClient(t *testing.T, timeout time.Duration) *OpenAI {
	t.Helper()
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://stub/v1", Model: "m", Dim: 3, Timeout: timeout})
	require.NoError(t, err)
	return p
}

// TimeoutOf names the time of a request to a provider and to the wrappers over it, and nothing for a provider
// without the door: the client's own, the query cache's and the failover's what they wrap, the failover's both
// its endpoints' — the first's, and the second's after it.
func TestTimeoutOfNamesWhatTheWrappersWrap(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    Provider
		want time.Duration
		ok   bool
	}{
		{"the client", newTimedClient(t, 45*time.Second), 45 * time.Second, true},
		{"the client at its default", newTimedClient(t, 0), DefaultTimeout, true},
		{"the query cache over the client", NewCached(newTimedClient(t, 45*time.Second), 8), 45 * time.Second, true},
		{"a failover of two clients at one time", NewFailover(newTimedClient(t, 45*time.Second), newTimedClient(t, 45*time.Second), "mirror"), 90 * time.Second, true},
		{"a failover of two clients at two times: both", NewFailover(newTimedClient(t, 30*time.Second), newTimedClient(t, 45*time.Second), "mirror"), 75 * time.Second, true},
		{"a failover whose mirror alone names a time", NewFailover(NewFake(3), newTimedClient(t, 45*time.Second), "mirror"), 45 * time.Second, true},
		{"the query cache over a failover, as the service is built", NewCached(NewFailover(newTimedClient(t, 45*time.Second), newTimedClient(t, 30*time.Second), "mirror"), 8), 75 * time.Second, true},
		{"a provider without the door", NewFake(3), 0, false},
		{"the query cache over one without the door", NewCached(NewFake(3), 8), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := TimeoutOf(tc.p)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.ok, ok)
		})
	}
}

// TimedOut reads as a request's own timeout does — the class, down — with the cause in its chain; a cause of
// the caller's cancellation is not turned into the provider's failure by it.
func TestTimedOutReadsAsARequestsOwnTimeout(t *testing.T) {
	cause := fmt.Errorf("embed 0..8 of 8 with m: %w", context.DeadlineExceeded)
	err := TimedOut(cause)
	assert.EqualError(t, err, "embeddings API: timeout")
	assert.Equal(t, ClassTimeout, Classify(err))
	assert.True(t, IsDown(err))
	assert.ErrorIs(t, err, cause)
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	cancelled := fmt.Errorf("embeddings cancelled: %w", context.Canceled)
	assert.False(t, IsDown(TimedOut(cancelled)), "a cancellation stays the caller's")
}
