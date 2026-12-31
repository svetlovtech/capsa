package service

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// openedStore stands for a store a read counts in: it counts what is asked of the counts — the growth of
// them and the read of them back — and answers nothing else.
type openedStore struct {
	store.Store
	grown atomic.Int64
	read  atomic.Int64
}

func (s *openedStore) GrowReads(context.Context, []store.ReadDelta, time.Time, ...store.SendOption) error {
	s.grown.Add(1)
	return nil
}

func (s *openedStore) ConceptReads(context.Context, []int64) (map[int64]store.Reads, error) {
	s.read.Add(1)
	return map[int64]store.Reads{}, nil
}

// CountOpened counts the opening alone: the counts are not read back, and the view's reads stand as they
// were. Opened counts the same opening and reads the counts for the answer it gives.
func TestCountOpenedCountsTheOpeningAndAsksNoReadOfTheCounts(t *testing.T) {
	st := &openedStore{}
	svc := New(st, nil, slog.New(slog.DiscardHandler), Config{})
	v := &ConceptView{id: 7, base: st}
	svc.CountOpened(t.Context(), v)
	assert.EqualValues(t, 1, st.grown.Load(), "the opening is counted")
	assert.Zero(t, st.read.Load(), "the counts are not read back")
	assert.Nil(t, v.Reads, "the view's reads stand as they were")

	svc.Opened(t.Context(), v)
	assert.EqualValues(t, 2, st.grown.Load(), "Opened counts the opening")
	assert.EqualValues(t, 1, st.read.Load(), "and reads the counts for its answer")
	require.NotNil(t, v.Reads)
}
