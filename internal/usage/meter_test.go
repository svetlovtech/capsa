package usage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// model and host are names a log line must not carry.
const (
	model = "the-model-name"
	hostA = "the-host:1234"
)

// sink keeps the batches it was given and may refuse them.
type sink struct {
	mu      sync.Mutex
	batches [][]Delta
	fail    int // how many batches still to refuse
	got     chan struct{}
}

func (s *sink) Grow(_ context.Context, deltas []Delta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail > 0 {
		s.fail--
		if s.got != nil {
			s.got <- struct{}{}
		}
		return errors.New("refused")
	}
	s.batches = append(s.batches, deltas)
	if s.got != nil {
		s.got <- struct{}{}
	}
	return nil
}

func (s *sink) sent() [][]Delta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]Delta(nil), s.batches...)
}

func call(kind Kind, failed bool, tokens int64) Call {
	return Call{Role: RoleEmbeddings, Kind: kind, Model: model, Host: hostA, Texts: 3, Failed: failed, Tokens: tokens, NoUsage: tokens == 0}
}

// A meter holds what its clients report, by the row it belongs to, and a flush by hand sends the sums in one batch.
func TestMeterHoldsAndFlushesByHand(t *testing.T) {
	s := &sink{}
	m := NewMeter(nil, nil, withClock(func() time.Time { return time.Date(2026, 12, 9, 23, 30, 0, 0, time.UTC) }))
	defer func() { _ = m.Close(context.Background()) }()
	rows, _ := m.Held()
	assert.Zero(t, rows)
	m.Report(call(KindDocument, false, 7))
	m.Report(call(KindDocument, true, 0))
	m.Report(call(KindQuery, false, 2))
	rows, calls := m.Held()
	assert.Equal(t, int64(2), rows)
	assert.Equal(t, int64(3), calls)

	// No sink: nothing is sent and nothing is lost.
	require.NoError(t, m.Flush(t.Context()))
	rows, _ = m.Held()
	assert.Equal(t, int64(2), rows)

	m.Bind(s)
	m.Report(call(KindQuery, false, 5))
	require.NoError(t, m.Flush(t.Context()))
	sent := s.sent()
	require.Len(t, sent, 1)
	require.Len(t, sent[0], 2)
	assert.ElementsMatch(t, []Delta{
		{Day: "2026-12-09", Role: "embeddings", Kind: "document", Model: model, Host: hostA, Calls: 2, Errors: 1, Texts: 6, Tokens: 7, NoUsage: 1},
		{Day: "2026-12-09", Role: "embeddings", Kind: "query", Model: model, Host: hostA, Calls: 2, Texts: 6, Tokens: 7},
	}, sent[0])
	rows, _ = m.Held()
	assert.Zero(t, rows)
}

// A flush the meter starts itself comes Interval after the last: the test waits for the batch, never for a clock.
func TestMeterFlushesWhatItHoldsOnItsInterval(t *testing.T) {
	s := &sink{got: make(chan struct{}, 4)}
	m := NewMeter(s, nil, withInterval(5*time.Millisecond), withTimeout(time.Second))
	defer func() { _ = m.Close(context.Background()) }()
	m.Report(call(KindQuery, false, 1))
	select {
	case <-s.got:
	case <-time.After(10 * time.Second):
		t.Fatal("the meter did not flush what it held")
	}
	require.Len(t, s.sent(), 1)
	rows, _ := m.Held()
	assert.Zero(t, rows)
}

// A failed flush leaves its deltas held — beside what came in the meantime — under one log line of counts, and the
// next flush sends them. The line names neither a model nor a host.
func TestAFailedFlushLeavesItsDeltasHeld(t *testing.T) {
	var lines bytes.Buffer
	s := &sink{fail: 1}
	m := NewMeter(s, slog.New(slog.NewTextHandler(&lines, nil)))
	defer func() { _ = m.Close(context.Background()) }()
	m.Report(call(KindQuery, false, 4))
	m.Report(call(KindSearch, false, 0))

	require.Error(t, m.Flush(t.Context()))
	rows, calls := m.Held()
	assert.Equal(t, int64(2), rows, "what was not written is held")
	assert.Equal(t, int64(2), calls)
	assert.Empty(t, s.sent())
	assert.Contains(t, lines.String(), "rows=2")
	assert.NotContains(t, lines.String(), model)
	assert.NotContains(t, lines.String(), hostA)
	assert.Len(t, bytes.Split(bytes.TrimSpace(lines.Bytes()), []byte("\n")), 1, "one flush, one line")

	m.Report(call(KindQuery, false, 1))
	require.NoError(t, m.Flush(t.Context()))
	sent := s.sent()
	require.Len(t, sent, 1)
	require.Len(t, sent[0], 2)
	for _, d := range sent[0] {
		if d.Kind == "query" {
			assert.Equal(t, int64(2), d.Calls)
			assert.Equal(t, int64(5), d.Tokens)
		}
	}
}

// readSink keeps the reads it grew and may refuse them: whole, or naming the part it left.
type readSink struct {
	sink
	accepted []Read
	fail     int
	left     []Read
}

func (s *readSink) GrowReads(_ context.Context, reads []Read) error {
	if s.fail > 0 {
		s.fail--
		if s.left != nil {
			return &UnwrittenError{Err: errors.New("refused"), Reads: s.left}
		}
		return errors.New("refused")
	}
	s.accepted = append(s.accepted, reads...)
	return nil
}

// A flush whose rows are refused and whose figures grew holds the rows again and the reads no more: a figure sent
// again would be counted twice.
func TestReadsGrownAreNotHeldAgainWhenTheRowsAreNot(t *testing.T) {
	s := &readSink{sink: sink{fail: 1}}
	m := NewMeter(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer func() { _ = m.Close(context.Background()) }()
	m.Report(call(KindQuery, false, 4))
	m.Read(Read{ConceptID: 7, Direct: 1})

	require.Error(t, m.Flush(t.Context()))
	rows, calls := m.Held()
	assert.Equal(t, int64(1), rows, "the row is held")
	assert.Equal(t, int64(1), calls)
	concepts, reads := m.HeldReads()
	assert.Zero(t, concepts, "the figure grew: it is the store's")
	assert.Zero(t, reads)
	require.Len(t, s.accepted, 1)

	require.NoError(t, m.Flush(t.Context()))
	assert.Len(t, s.accepted, 1, "the figure is not sent again")
	rows, _ = m.Held()
	assert.Zero(t, rows)
}

// A flush that grew a part of its figures and was refused the rest holds the part it left and no more: the next
// flush sends that alone, beside what came in the meantime.
func TestAPartLeftUnwrittenIsHeldAgainAndNoMore(t *testing.T) {
	s := &readSink{fail: 1, left: []Read{{ConceptID: 3, Vector: 1}}}
	m := NewMeter(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer func() { _ = m.Close(context.Background()) }()
	for id := int64(1); id <= 3; id++ {
		m.Read(Read{ConceptID: id, Vector: 1})
	}

	require.Error(t, m.Flush(t.Context()))
	concepts, reads := m.HeldReads()
	assert.Equal(t, int64(1), concepts, "the read no request grew")
	assert.Equal(t, int64(1), reads)

	m.Read(Read{ConceptID: 3, Direct: 1})
	require.NoError(t, m.Flush(t.Context()))
	require.Len(t, s.accepted, 1)
	assert.Equal(t, Read{ConceptID: 3, Vector: 1, Direct: 1}, s.accepted[0])
}

// A flush refused every read names them all as left, when its sink says no part: the whole is held again.
func TestAReadSinkThatIsNoneLeavesAllTheReadsHeld(t *testing.T) {
	s := &sink{}
	m := NewMeter(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer func() { _ = m.Close(context.Background()) }()
	m.Read(Read{ConceptID: 5, Words: 2})

	require.Error(t, m.Flush(t.Context()))
	concepts, reads := m.HeldReads()
	assert.Equal(t, int64(1), concepts)
	assert.Equal(t, int64(2), reads)
}

// A meter by hand flushes when asked and only then: the runner is woken by what is held and still sends nothing,
// and a flush by hand sends it.
func TestAMeterByHandSendsWhenAskedAlone(t *testing.T) {
	s := &sink{}
	m := NewMeter(s, nil, ByHand())
	defer func() { _ = m.Close(context.Background()) }()
	m.Report(call(KindQuery, false, 4))
	rows, _ := m.Held()
	assert.Equal(t, int64(1), rows, "held: the interval is no clock's")
	require.Empty(t, s.sent())
	require.NoError(t, m.Flush(t.Context()))
	require.Len(t, s.sent(), 1)
}

// Close is the last flush, under the timeout: what is held is sent, and a call after it is nobody's.
func TestCloseIsTheLastFlush(t *testing.T) {
	s := &sink{}
	m := NewMeter(s, nil, withInterval(time.Hour))
	m.Report(call(KindQuery, false, 4))
	require.NoError(t, m.Close(t.Context()))
	require.Len(t, s.sent(), 1)
	m.Report(call(KindQuery, false, 4))
	rows, calls := m.Held()
	assert.Zero(t, rows)
	assert.Zero(t, calls)
	require.NoError(t, m.Close(t.Context()), "twice closed is nothing")
}

func TestANilMeterCountsNothing(t *testing.T) {
	var m *Meter
	assert.NotPanics(t, func() { m.Report(call(KindQuery, false, 4)) })
	assert.NotPanics(t, func() { m.Bind(nil) })
	rows, calls := m.Held()
	assert.Zero(t, rows)
	assert.Zero(t, calls)
}
