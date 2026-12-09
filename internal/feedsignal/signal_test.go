package feedsignal

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// pending says whether a wake waits on the channel, without blocking.
func pending(wakes <-chan struct{}) bool {
	select {
	case <-wakes:
		return true
	default:
		return false
	}
}

// take counts the wakes a reader finds now, to the bound: a Signal holds one,
// and the bound keeps a failure from hanging the test.
func take(s *Signal, bound int) int {
	n := 0
	for n < bound && pending(s.Wake()) {
		n++
	}
	return n
}

func TestASignalHoldsOneWake(t *testing.T) {
	tests := []struct {
		name  string
		pings int
	}{
		{name: "no ping", pings: 0},
		{name: "one ping, taken when the reader waits", pings: 1},
		{name: "pings while one waits are one wake", pings: 64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sig := New()
			for range tt.pings {
				sig.Ping()
			}
			wakes := 0
			if tt.pings > 0 {
				wakes = 1
			}
			require.Equal(t, wakes, take(sig, 4))
		})
	}
}

func TestAPingWhileTheReaderReadsIsKept(t *testing.T) {
	sig := New()
	sig.Ping()
	require.Equal(t, 1, take(sig, 4), "the first wake is taken")
	sig.Ping()
	require.Equal(t, 1, take(sig, 4), "the ping after the take is a wake of its own, not lost in the one taken")
	require.Equal(t, 0, take(sig, 4), "and it is taken once")
}

func TestPingsFromManyWritersAreOneWake(t *testing.T) {
	sig := New()
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sig.Ping()
		}()
	}
	wg.Wait()
	require.Equal(t, 1, take(sig, 4))
}

func TestANilSignalIsNobodys(t *testing.T) {
	var sig *Signal
	require.NotPanics(t, func() { sig.Ping() })
	require.Nil(t, sig.Wake())
	require.False(t, pending(sig.Wake()), "a nil channel never yields: the tick alone wakes that reader")
}
