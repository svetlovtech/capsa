package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// watchNoInterval makes the interval no wake-up at all: a pass of a watch that runs with it is the
// events' alone, and a stepped clock never steps an hour.
const watchNoInterval = time.Hour

// watchLong is how long a test waits for the watch. No timer of the watch fires by the wall, so the wait
// ends when the watch does its part; this is the end of a test that lost it, never a pass's condition.
const watchLong = 30 * time.Second

// watchLog is what a running watch printed, read while it goes on printing.
type watchLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *watchLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *watchLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// stepClock is the watch's clock as a test steps it: a timer fires when the test steps past it, never by
// the wall's passing. The interval is never stepped — a timer made with it stays armed — so a pass is
// taken when the test says so, and how long a write takes is nobody's.
type stepClock struct {
	mu       sync.Mutex
	interval time.Duration
	timers   []*stepTimer
	// armed says a timer other than the interval's was armed: one signal stands for any.
	armed chan struct{}
}

// timer is the clock's own timer.
func (c *stepClock) timer(d time.Duration) watchTimer {
	t := &stepTimer{clock: c, c: make(chan time.Time, 1), long: d, live: true}
	c.mu.Lock()
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	c.sayArmed(d)
	return t
}

// sayArmed stands for an arming the test may step past.
func (c *stepClock) sayArmed(d time.Duration) {
	if d == c.interval {
		return
	}
	select {
	case c.armed <- struct{}{}:
	default:
	}
}

// fire ends the wait the watch stands in — the quiet window or a backoff, never the interval: false when
// nothing of theirs is armed, and the caller waits for the watch to arm one.
func (c *stepClock) fire() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.timers {
		if t.live && t.long != c.interval {
			t.live = false
			t.c <- time.Now()
			return true
		}
	}
	return false
}

// stepTimer is one timer of a stepClock.
type stepTimer struct {
	clock *stepClock
	c     chan time.Time
	long  time.Duration
	live  bool
}

func (t *stepTimer) C() <-chan time.Time { return t.c }

// Stop says whether the timer was armed, and disarms it — as the clock's does.
func (t *stepTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	live := t.live
	t.live = false
	return live
}

// Reset arms the timer again, whatever the clock said of it: it fires when the test steps, then.
func (t *stepTimer) Reset(d time.Duration) bool {
	t.clock.mu.Lock()
	was := t.live
	t.live = true
	t.clock.mu.Unlock()
	t.clock.sayArmed(d)
	return was
}

// running is a watch's loop started against the stand's door, its clock stepped by the test; stop ends it
// and is the test's cleanup.
type running struct {
	w      *watch
	out    *watchLog
	clock  *stepClock
	passed chan struct{}
	stop   func()
}

// runWatch starts the watch's loop with nothing but the events to wake a pass, and the clock in the
// test's hand.
func (st *watchStand) runWatch(t *testing.T, interval time.Duration, prune bool) *running {
	t.Helper()
	w, err := newWatch(st.dir, "kb", &remote{base: st.srv.URL, token: watchToken}, prune, interval, "")
	require.NoError(t, err)
	r := &running{w: w, out: &watchLog{}, clock: &stepClock{interval: interval, armed: make(chan struct{}, 1)}, passed: make(chan struct{}, 1)}
	w.timer, w.passed = r.clock.timer, r.passed
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.run(ctx, r.out)
	}()
	var once sync.Once
	r.stop = func() { once.Do(func() { cancel(); <-done }) }
	t.Cleanup(r.stop)
	return r
}

// waitPass ends when a pass of the watch ends, whatever it found.
func (r *running) waitPass(t *testing.T) {
	t.Helper()
	select {
	case <-r.passed:
	case <-time.After(watchLong):
		t.Fatal("the watch ended no pass")
	}
}

// step is the clock's passing: the wait the watch stands in ends, and the pass it wakes ends too. One
// step, one pass. A change of the folder is made before its step, so the pass sees it whole — a burst is
// one pass whatever the machine — and no pass is taken between two steps.
func (r *running) step(t *testing.T) {
	t.Helper()
	deadline := time.After(watchLong)
	for {
		select {
		case <-deadline:
			t.Fatal("the watch stands in no wait: a change of the folder woke none")
		case <-r.clock.armed:
			r.clock.fire()
		case <-r.passed:
			return
		}
	}
}

// holds is the door after a pass ended: asked the many times in all — a pass with nothing changed asks
// nothing — and its last archive the folder as the test wrote it, every path once with the bytes last
// written. It is read once: the pass ended before it, so nothing here is waited for.
func (st *watchStand) holds(t *testing.T, asked int, want map[string]string) {
	t.Helper()
	hits, archives, _ := st.door.kept()
	require.Equal(t, asked, hits, "the door is asked once by a pass that had something to send, and never else")
	require.NotEmpty(t, archives)
	held := st.door.lastHeld()
	require.Len(t, held, len(want))
	assert.Equal(t, want, held, "the last archive is the folder: each file once, as written")
}

// admit makes the door take what comes again.
func (d *watchDoor) admit() { d.refuse(0, "") }

// The events are a wake-up and nothing more. Each of the four kinds of a change — a new file written
// plainly (CREATE, WRITE), a save and a chmod (WRITE, CHMOD), an atomic save (a temporary file renamed
// over: four events), a delete (REMOVE) — and a burst of a thousand files written at once wake one pass
// after the quiet window, and the door takes each file once, as it was written: never a temporary file's
// name, never a byte but the last ones. The clock is the test's: a pass is taken when the test ends the
// quiet window, after the change is whole — how long the writes took is not in what is counted.
func TestWatchEventsWakeAPassAndTheDoorHoldsEachFileOnce(t *testing.T) {
	st := watchSetup(t)
	r := st.runWatch(t, watchNoInterval, false)

	// The first pass.
	want := map[string]string{"a.md": watchFiles["a.md"], "notes/b.md": watchFiles["notes/b.md"]}
	r.waitPass(t)
	st.holds(t, 1, want)

	// A new file, written plainly.
	st.put(t, map[string]string{"notes/c.md": "---\ntype: Document\n---\n# C\n\nWritten plainly.\n"})
	// A save, then a chmod.
	saved := "---\ntype: Document\n---\n# A\n\nThe first note, saved and chmodded.\n"
	st.put(t, map[string]string{"a.md": saved})
	require.NoError(t, os.Chmod(filepath.Join(st.dir, "a.md"), 0o400))
	require.NoError(t, os.Chmod(filepath.Join(st.dir, "a.md"), 0o600))
	// An atomic save: a file the watch would take is written beside, then renamed over.
	atomic := "---\ntype: Document\n---\n# C\n\nSaved atomically.\n"
	st.put(t, map[string]string{"notes/c.new.md": atomic})
	require.NoError(t, os.Rename(filepath.Join(st.dir, "notes", "c.new.md"), filepath.Join(st.dir, "notes", "c.md")))
	// A delete.
	st.put(t, map[string]string{"notes/b.md": ""})

	want = map[string]string{"a.md": saved, "notes/c.md": atomic}
	r.step(t)
	st.holds(t, 2, want)

	// A directory made between two passes is watched at the next. That pass ended: a file written in
	// the directory is its own event now, and wakes one.
	late := "---\ntype: Document\n---\n# D\n\nIn a directory made late.\n"
	require.NoError(t, os.Mkdir(filepath.Join(st.dir, "late"), 0o700))
	r.step(t)
	st.holds(t, 2, want) // nothing changed for the store: the directory alone is no request
	st.put(t, map[string]string{"late/d.md": late})
	want["late/d.md"] = late
	r.step(t)
	st.holds(t, 3, want)

	// A burst: a thousand notes of two kilobytes written at once.
	for i := range 1000 {
		want[fmt.Sprintf("burst/n%03d.md", i)] = fmt.Sprintf("---\ntype: Document\n---\n# %03d\n\n%s\n", i, strings.Repeat("x", 2048))
	}
	st.put(t, want)
	r.step(t)
	st.holds(t, 4, want)

	r.stop()
	st.close()
	hits, archives, _ := st.door.kept()
	for i, names := range archives {
		sorted := slices.Sorted(slices.Values(names))
		assert.Len(t, slices.Compact(sorted), len(names), "archive %d carries a file twice", i)
		assert.NotContains(t, names, "notes/c.new.md", "archive %d carries a temporary file", i)
	}
	assert.Equal(t, want, st.door.lastHeld(), "the last archive is the folder: each file once, as written")
	assert.Equal(t, 4, hits, "four passes sent; the burst is one request")

	state, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, watchKeys(want), watchKeys(state.Files), "the state is the folder")
	for name := range want {
		assert.Equal(t, st.sumOf(t, name), state.Files[name], name)
	}

	out := r.out.String()
	assert.Contains(t, out, "watch kb: 2 Markdown files under ", "the start line counts the folder at the start")
	assert.Contains(t, out, "watch kb: 2 sent, 0 unchanged, 0 failed, 1 gone, ", "the four kinds are one pass; a file removed is counted, and deprecates nothing without --prune")
	assert.Contains(t, out, "watch kb: 1 sent, 2 unchanged, 0 failed, ", "a file in a directory made late is one pass")
	assert.Contains(t, out, "watch kb: 1000 sent, 3 unchanged, 0 failed, ", "the burst is one pass")
	assert.NotContains(t, out, "walked at the interval", "every directory is watched")
	for _, text := range []string{"Saved atomically.", "Written plainly.", "In a directory made late.", strings.Repeat("x", 64)} {
		assert.NotContains(t, out, text, "no content reaches a line")
	}
}

// A server that is down, or in fault, is asked again: the pass is taken again after the backoff with the
// folder as it stands then — it keeps working meanwhile — and the state is not written before the door
// completed: what was not stored is sent again.
func TestWatchTakesThePassAgainWhileTheServerIsDown(t *testing.T) {
	st := watchSetup(t)
	r := st.runWatch(t, watchNoInterval, false)
	first := map[string]string{"a.md": watchFiles["a.md"], "notes/b.md": watchFiles["notes/b.md"]}
	r.waitPass(t)
	st.holds(t, 1, first)

	// The server in fault: the pass is refused, said, and the state stands.
	st.door.refuse(http.StatusServiceUnavailable, "starting again")
	saved := "---\ntype: Document\n---\n# A\n\nSaved while the server was down.\n"
	st.put(t, map[string]string{"a.md": saved})
	r.step(t)
	st.holds(t, 2, map[string]string{"a.md": saved, "notes/b.md": watchFiles["notes/b.md"]})
	assert.Contains(t, r.out.String(), "starting again; the pass is taken again in 1s", "the refusal is said, and the wait named")
	before, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, map[string]string{"a.md": sumOfBytes([]byte(watchFiles["a.md"])), "notes/b.md": sumOfBytes([]byte(watchFiles["notes/b.md"]))},
		before.Files, "the state is not written before the door completed")

	// A second save in the wait: the next pass sends the folder as it stands then.
	alsoSaved := "---\ntype: Document\n---\n# B\n\nSaved in the wait.\n"
	st.put(t, map[string]string{"notes/b.md": alsoSaved})
	st.door.admit()
	r.step(t)
	st.holds(t, 3, map[string]string{"a.md": saved, "notes/b.md": alsoSaved})
	r.stop()
	state, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, map[string]string{"a.md": st.sumOf(t, "a.md"), "notes/b.md": st.sumOf(t, "notes/b.md")}, state.Files)
	assert.NotContains(t, r.out.String(), "Saved while the server was down.", "no content reaches a line")
}

// Under --prune a running watch holds its send while a file of the folder cannot be read: the pass names the
// file, asks the door nothing, and is taken again after the backoff — the state stands, so nothing is
// pruned for an absence that is not one. Readable again, the next pass carries the folder whole, and the
// door is asked to prune by that archive.
func TestWatchHoldsItsSendUnderPruneWhileAFileCannotBeRead(t *testing.T) {
	st := watchSetup(t)
	r := st.runWatch(t, watchNoInterval, true)
	r.waitPass(t)
	st.holds(t, 1, map[string]string{"a.md": watchFiles["a.md"], "notes/b.md": watchFiles["notes/b.md"]})
	before, ok := stateOf(t, st.statePath())
	require.True(t, ok)

	st.unreadable(t, "a.md")
	saved := "---\ntype: Document\n---\n# B\n\nSaved while a note could not be read.\n"
	st.put(t, map[string]string{"notes/b.md": saved})
	r.step(t)
	hits, _, _ := st.door.kept()
	assert.Equal(t, 1, hits, "nothing was asked of the door while the file could not be read")
	assert.False(t, st.door.prunedFor("a.md"), "the door was asked to take nothing for a file the walk could not read")
	after, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, before, after, "the state stands: the pass is taken again")
	out := r.out.String()
	assert.Contains(t, out, "watch kb: a.md: was not read", "the file is named, with what was held")
	assert.Contains(t, out, "the pass is taken again in 1s", "the pass is taken again after the backoff")
	assert.Equal(t, 1, strings.Count(out, " sent, "), "the held pass is said alone: no counts of a send that did not happen")
	assert.NotContains(t, out, "Saved while a note could not be read.", "no content reaches a line")

	// Readable again: the backoff ends the wait, and the pass sends the folder whole.
	st.readable(t, "a.md")
	r.step(t)
	st.holds(t, 2, map[string]string{"a.md": watchFiles["a.md"], "notes/b.md": saved})
	_, _, queries := st.door.kept()
	assert.Equal(t, []string{"prune=true", "prune=true"}, queries)
	assert.False(t, st.door.prunedFor("a.md"), "the archive carries the file: the door is asked to take nothing for it")
	r.stop()
}
