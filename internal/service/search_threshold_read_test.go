package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/svetlovtech/capsa/internal/store"
)

// historyStore answers the read of the bases' history as a test sets it, and counts and dates the asks.
type historyStore struct {
	store.Store
	mu     sync.Mutex
	scores map[string][]float32
	err    error
	asks   int
	since  time.Time
	mode   string
}

func (h *historyStore) BestScores(_ context.Context, since time.Time, mode string) (map[string][]float32, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asks, h.since, h.mode = h.asks+1, since, mode
	return h.scores, h.err
}

func (h *historyStore) set(scores map[string][]float32, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.scores, h.err = scores, err
}

func (h *historyStore) asked() (int, time.Time, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asks, h.since, h.mode
}

// ramp is a history of n best scores, one apart from 1.
func ramp(n int) []float32 {
	out := make([]float32, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, float32(i))
	}
	return out
}

// The bases' lines are read from the log once in a span: a base with a history has one, a base under the
// minimum and one the log never named have none, a search inside the span asks the store nothing, and a read
// that fails keeps no line and is one log line.
func TestTheBasesLinesAreReadOnceASpan(t *testing.T) {
	repo := &historyStore{scores: map[string][]float32{"one": ramp(100), "two": ramp(wordThresholdMinAsks - 1)}}
	clock := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	var lines bytes.Buffer
	s := &search{repo: repo, logger: slog.New(slog.NewTextHandler(&lines, nil)), now: func() time.Time { return clock }}
	ctx := t.Context()

	assert.Equal(t, float32(5), s.baseThreshold(ctx, "one"), "the fifth of a hundred scores one apart")
	assert.Zero(t, s.baseThreshold(ctx, "two"), "a history under the minimum is no line")
	assert.Zero(t, s.baseThreshold(ctx, ""), "a base the log never named has none")
	asks, since, mode := repo.asked()
	assert.Equal(t, 1, asks, "three searches inside the span, one read")
	assert.Equal(t, clock.Add(-wordThresholdDays*24*time.Hour), since, "the read is of the window")
	assert.Equal(t, modeFTS, mode, "of the word mode's rows alone")

	clock = clock.Add(wordThresholdSpan - time.Second)
	assert.Equal(t, float32(5), s.baseThreshold(ctx, "one"), "inside the span the line stands as read")
	asks, _, _ = repo.asked()
	assert.Equal(t, 1, asks)

	clock = clock.Add(time.Second)
	repo.set(map[string][]float32{"one": append(ramp(100), 1, 2, 3, 4, 5)}, nil)
	assert.InDelta(t, 3, s.baseThreshold(ctx, "one"), 0.0001, "the span's end reads the history again: 5 of 105 by the nearest rank")
	asks, _, _ = repo.asked()
	assert.Equal(t, 2, asks)

	repo.set(nil, errors.New("the store is away"))
	clock = clock.Add(wordThresholdSpan)
	assert.Zero(t, s.baseThreshold(ctx, "one"), "a read that failed names no doubt")
	assert.Zero(t, s.baseThreshold(ctx, "one"))
	asks, _, _ = repo.asked()
	assert.Equal(t, 3, asks, "a store that fails is asked once a span, not by every search")
	assert.Equal(t, 1, bytes.Count(lines.Bytes(), []byte("the bases' word thresholds were not read")), "one log line")

	clock = clock.Add(wordThresholdSpan)
	repo.set(map[string][]float32{"one": ramp(100)}, nil)
	assert.Equal(t, float32(5), s.baseThreshold(ctx, "one"), "a read that lands names the doubt again")
	assert.Equal(t, 1, bytes.Count(lines.Bytes(), []byte("the bases' word thresholds were not read")), "and the log is not written to")
}

// Searches that find the lines stale at one time read together and every one is answered the line that
// landed: nothing is held across the store's call, and the map is read by none while it is written.
func TestSearchesThatFindTheLinesStaleReadTogether(t *testing.T) {
	repo := &historyStore{scores: map[string][]float32{"one": ramp(100)}}
	clock := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	s := &search{repo: repo, logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), now: func() time.Time { return clock }}
	ctx := t.Context()
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.Equal(t, float32(5), s.baseThreshold(ctx, "one"))
		}()
	}
	wg.Wait()
	asks, _, _ := repo.asked()
	assert.GreaterOrEqual(t, asks, 1)
	clock = clock.Add(wordThresholdSpan)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.Equal(t, float32(5), s.baseThreshold(ctx, "one"))
		}()
	}
	wg.Wait()
}
