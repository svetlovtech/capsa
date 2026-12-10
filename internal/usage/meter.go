package usage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// Interval is how long a meter holds what it was told before it sends it: a constant, not a setting. A flush
// contends with every other writer of the row it grows, so the fewer there are the better.
const Interval = 10 * time.Second

// FlushTimeout bounds a flush the meter starts itself and its last one, so that a process's end never hangs on
// the database.
const FlushTimeout = 2 * time.Second

// Delta is what flushes add to the row of one day, role, kind, model and host: names and counts, never a text that
// went to a provider.
type Delta struct {
	// Day is a UTC day, `2006-01-02`.
	Day    string
	Role   string
	Kind   string
	Model  string
	Host   string
	Calls  int64
	Errors int64
	// Texts is how many texts the calls carried.
	Texts int64
	// Tokens is what the answers reported; NoUsage the calls whose answer reported none, a failed one among them.
	Tokens  int64
	NoUsage int64
}

// keyOf is the row a delta belongs to: its five names, the counts left out.
func keyOf(d *Delta) Delta {
	return Delta{Day: d.Day, Role: d.Role, Kind: d.Kind, Model: d.Model, Host: d.Host}
}

// add sums another delta's counts into this one.
func (d *Delta) add(o *Delta) {
	d.Calls += o.Calls
	d.Errors += o.Errors
	d.Texts += o.Texts
	d.Tokens += o.Tokens
	d.NoUsage += o.NoUsage
}

// Sink grows the rows of the deltas it is given, all in one request. An error leaves them the caller's.
type Sink interface {
	Grow(ctx context.Context, deltas []Delta) error
}

// ReadSink grows the figures of the concepts a flush holds, all in one request. An error leaves the caller what was
// not written: all of them, or the part an UnwrittenError names. The repository is both sinks; a sink that is no
// ReadSink has its reads held, never dropped.
type ReadSink interface {
	GrowReads(ctx context.Context, reads []Read) error
}

var errNoReadSink = errors.New("the sink grows no reads")

// Meter is a process's Reporter. It holds the calls its clients report and the reads its readers count in the memory
// and, when something is held and Interval has passed since its last flush, grows the rows and the figures, each in
// one request; a request that fails leaves what it did not write for the next call's flush or for Close, and is one
// log line of counts. Close is the last flush, under FlushTimeout;
// a call reported after it is nobody's. A nil Meter counts nothing.
//
// The sink is the repository, bound once it stands (Bind): until then a meter holds what it is told and sends nothing.
type Meter struct {
	sink     Sink
	logger   *slog.Logger
	interval time.Duration
	timeout  time.Duration
	now      func() time.Time

	mu        sync.Mutex
	held      map[Delta]Delta
	heldReads map[int64]Read // by the concept's id, a concept once
	last      time.Time      // the last flush's start: the meter's own at first
	running   bool           // the runner is in its loop
	failed    bool           // the last flush wrote nothing: a call, not the clock, wakes the next one
	closed    bool

	wake chan struct{}
	done chan struct{}
	wg   sync.WaitGroup
}

// A MeterOption is a test's: the interval, the timeout and the clock of a meter.
type MeterOption func(*Meter)

func withInterval(d time.Duration) MeterOption { return func(m *Meter) { m.interval = d } }
func withTimeout(d time.Duration) MeterOption  { return func(m *Meter) { m.timeout = d } }
func withClock(now func() time.Time) MeterOption {
	return func(m *Meter) { m.now = now }
}

// ByHand is a test's meter: the runner never flushes on the interval, so Flush and Close alone send what is held,
// and no flush of the meter's own carries what a test is about to look at.
func ByHand() MeterOption { return withInterval(forever) }

// forever is an interval no clock of a test reaches.
const forever = time.Duration(1 << 62)

// NewMeter is a meter over the sink, which may be nil until Bind.
func NewMeter(sink Sink, logger *slog.Logger, opts ...MeterOption) *Meter {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Meter{sink: sink, logger: logger, interval: Interval, timeout: FlushTimeout, now: time.Now,
		held: map[Delta]Delta{}, heldReads: map[int64]Read{}, wake: make(chan struct{}, 1), done: make(chan struct{})}
	for _, opt := range opts {
		opt(m)
	}
	m.last = m.now()
	m.wg.Add(1)
	go m.run()
	return m
}

// Bind gives the meter its sink: the repository, once it stands. A meter with one already keeps it.
func (m *Meter) Bind(sink Sink) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sink == nil {
		m.sink = sink
		m.signal()
	}
}

// Report adds a call to what the meter holds, under the day it was made (UTC), and wakes the runner.
func (m *Meter) Report(c Call) {
	if m == nil {
		return
	}
	d := Delta{Day: m.now().UTC().Format(time.DateOnly), Role: c.Role.String(), Kind: c.Kind.String(), Model: c.Model, Host: c.Host,
		Calls: 1, Texts: int64(c.Texts), Tokens: c.Tokens}
	if c.Failed {
		d.Errors = 1
	}
	if c.NoUsage {
		d.NoUsage = 1
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.hold(&d)
	m.failed = false
	m.signal()
}

// Read adds a concept's reads to what the meter holds — a concept once, its figures summed — and wakes the runner.
func (m *Meter) Read(r Read) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.heldReads[r.ConceptID] = sumReads(m.heldReads[r.ConceptID], r)
	m.failed = false
	m.signal()
}

// hold adds a delta to what is held, under its row's key. The caller holds the lock.
func (m *Meter) hold(d *Delta) {
	k := keyOf(d)
	held, ok := m.held[k]
	if !ok {
		held = k
	}
	held.add(d)
	m.held[k] = held
}

// signal hands the held deltas to the runner when it is not in its loop and the last flush did not fail. The caller
// holds the lock.
func (m *Meter) signal() {
	if m.running || m.failed || m.closed || m.sink == nil || m.empty() {
		return
	}
	m.running = true
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// run is the one goroutine of a meter: woken, it flushes what is held until nothing is, and it ends when the meter is
// closed. What came in as the loop ended is handed back to it.
func (m *Meter) run() {
	defer m.wg.Done()
	for {
		select {
		case <-m.done:
			return
		case <-m.wake:
			m.settle()
			m.mu.Lock()
			m.running = false
			m.signal()
			m.mu.Unlock()
		}
	}
}

// settle flushes what is held, each flush Interval after the last, until nothing is held or one wrote nothing.
func (m *Meter) settle() {
	for {
		m.mu.Lock()
		if m.closed || m.sink == nil || m.empty() {
			m.mu.Unlock()
			return
		}
		wait := m.interval - m.now().Sub(m.last)
		m.mu.Unlock()
		if !m.sleep(wait) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
		err := m.Flush(ctx)
		cancel()
		if err != nil {
			return
		}
	}
}

// sleep waits for d, or until the meter is closed: false when it was closed.
func (m *Meter) sleep(d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-m.done:
		return false
	case <-t.C:
		return true
	}
}

// Flush sends what the meter holds now, whatever Interval says, in one request: the runner's flush and Close's. An
// error leaves what was not written held and logs one line of counts.
func (m *Meter) Flush(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.empty() || m.sink == nil {
		m.mu.Unlock()
		return nil
	}
	held, heldReads := m.held, m.heldReads
	m.held, m.heldReads = map[Delta]Delta{}, map[int64]Read{}
	sink := m.sink
	m.last = m.now()
	m.mu.Unlock()

	deltas := make([]Delta, 0, len(held))
	for _, d := range held {
		deltas = append(deltas, d)
	}
	// The rows and the figures: one request each, what is held of either.
	errRows, errReads := error(nil), error(nil)
	if len(deltas) > 0 {
		errRows = sink.Grow(ctx, deltas)
	}
	sent := sortedReads(heldReads)
	if len(sent) > 0 {
		if rs, ok := sink.(ReadSink); ok {
			errReads = rs.GrowReads(ctx, sent)
		} else {
			errReads = errNoReadSink
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if errRows == nil && errReads == nil {
		return nil
	}
	// What was not written is held again, beside what came in the meantime, and the clock alone does not retry it.
	// What was written is not: the figures are grown where they stand, and a read sent again would be counted twice.
	rows, calls := 0, int64(0)
	if errRows != nil {
		rows, calls = len(held), callsOf(held)
		for k := range held {
			d := held[k]
			m.hold(&d)
		}
	}
	var left []Read
	if errReads != nil {
		left = sent
		if u, ok := errors.AsType[*UnwrittenError](errReads); ok {
			left = u.Reads
		}
		for _, r := range left {
			m.heldReads[r.ConceptID] = sumReads(m.heldReads[r.ConceptID], r)
		}
	}
	m.failed = true
	m.logger.Warn("usage: a flush did not write all it held; what it did not write is held for the next one", "rows", rows, "calls", calls,
		"concepts", len(left), "reads", readsOfSlice(left))
	return fmt.Errorf("usage: a flush did not write all it held: %w", errors.Join(errRows, errReads))
}

// sumReads adds a read's figures to a concept's held ones.
func sumReads(held, r Read) Read {
	return Read{ConceptID: r.ConceptID, Vector: held.Vector + r.Vector, Words: held.Words + r.Words, Direct: held.Direct + r.Direct}
}

// empty says nothing is held. The caller holds the lock.
func (m *Meter) empty() bool {
	return len(m.held) == 0 && len(m.heldReads) == 0
}

// sortedReads are the held reads by the concept's id: one order, so a request is always the same.
func sortedReads(held map[int64]Read) []Read {
	out := make([]Read, 0, len(held))
	for _, r := range held {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Read) int { return cmp.Compare(a.ConceptID, b.ConceptID) })
	return out
}

// readsOf is how many reads the held figures add up to.
func readsOf(held map[int64]Read) int64 {
	var n int64
	for _, r := range held {
		n += readsIn(r)
	}
	return n
}

// readsOfSlice is readsOf over the reads of one sending.
func readsOfSlice(reads []Read) int64 {
	var n int64
	for _, r := range reads {
		n += readsIn(r)
	}
	return n
}

func readsIn(r Read) int64 { return r.Vector + r.Words + r.Direct }

// HeldReads is what the meter holds of the concepts' reads: the concepts and the reads among them — counts a test reads.
func (m *Meter) HeldReads() (concepts, reads int64) {
	if m == nil {
		return 0, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.heldReads)), readsOf(m.heldReads)
}

// Close is the last flush, under FlushTimeout, after the runner has ended: a command's end, a stdio server's, a
// server's shutdown. What it cannot send is lost, and is the same one log line.
func (m *Meter) Close(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()
	close(m.done)
	m.wg.Wait()
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	return m.Flush(ctx)
}

// Held is what the meter holds now: the rows and the calls among them — counts a test reads.
func (m *Meter) Held() (rows, calls int64) {
	if m == nil {
		return 0, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.held)), callsOf(m.held)
}

func callsOf(held map[Delta]Delta) int64 {
	var n int64
	for _, d := range held {
		n += d.Calls
	}
	return n
}
