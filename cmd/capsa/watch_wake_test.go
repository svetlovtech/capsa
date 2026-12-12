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
// events' alone.
const watchNoInterval = time.Hour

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

// running is a watch's loop started against the stand's door; stop ends it and is the test's cleanup.
type running struct {
	w    *watch
	out  *watchLog
	stop func()
}

// runWatch starts the watch's loop with nothing but the events to wake a pass.
func (st *watchStand) runWatch(t *testing.T, interval time.Duration, prune bool) *running {
	t.Helper()
	w, err := newWatch(st.dir, "kb", &remote{base: st.srv.URL, token: watchToken}, prune, interval, "")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{w: w, out: &watchLog{}}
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

// settles waits until the door's last archive is the folder as the test wrote it — every path once, with
// the bytes last written.
func (st *watchStand) settles(t *testing.T, want map[string]string) {
	t.Helper()
	require.Eventually(t, func() bool {
		held := st.door.lastHeld()
		if len(held) != len(want) {
			return false
		}
		for name, data := range want {
			if held[name] != data {
				return false
			}
		}
		return true
	}, 20*time.Second, 25*time.Millisecond, "the door does not hold the folder as written")
}

// admit makes the door take what comes again.
func (d *watchDoor) admit() { d.refuse(0, "") }

// The events are a wake-up and nothing more. Each of the four kinds of a change — a new file written
// plainly (CREATE, WRITE), a save and a chmod (WRITE, CHMOD), an atomic save (a temporary file renamed
// over: four events), a delete (REMOVE) — and a burst of a thousand files written at once wake a pass
// after the quiet window, and the door takes each file once, as it was written: never a temporary
// file's name, never a byte but the last ones. The interval is no wake-up here: it is an hour.
func TestWatchEventsWakeAPassAndTheDoorHoldsEachFileOnce(t *testing.T) {
	st := watchSetup(t)
	r := st.runWatch(t, watchNoInterval, false)

	// The first pass.
	st.settles(t, map[string]string{"a.md": watchFiles["a.md"], "notes/b.md": watchFiles["notes/b.md"]})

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

	want := map[string]string{"a.md": saved, "notes/c.md": atomic}
	st.settles(t, want)

	// A directory made between two passes is watched at the next. The wait is a floor: a pass that comes
	// after it has watched the directory, and one still to come finds the file by its walk.
	require.NoError(t, os.Mkdir(filepath.Join(st.dir, "late"), 0o700))
	time.Sleep(2 * watchQuiet)
	st.put(t, map[string]string{"late/d.md": "---\ntype: Document\n---\n# D\n\nIn a directory made late.\n"})
	want["late/d.md"] = "---\ntype: Document\n---\n# D\n\nIn a directory made late.\n"
	st.settles(t, want)

	// A burst: a thousand notes of two kilobytes written at once.
	for i := range 1000 {
		want[fmt.Sprintf("burst/n%03d.md", i)] = fmt.Sprintf("---\ntype: Document\n---\n# %03d\n\n%s\n", i, strings.Repeat("x", 2048))
	}
	st.put(t, want)
	st.settles(t, want)

	r.stop()
	st.close()
	hits, archives, _ := st.door.kept()
	t.Logf("the door was asked %d times for five changes", hits)
	for i, names := range archives {
		sorted := slices.Sorted(slices.Values(names))
		assert.Len(t, slices.Compact(sorted), len(names), "archive %d carries a file twice", i)
		assert.NotContains(t, names, "notes/c.new.md", "archive %d carries a temporary file", i)
	}
	assert.Equal(t, want, st.door.lastHeld(), "the last archive is the folder: each file once, as written")
	assert.Less(t, hits, len(want), "a pass sends the folder whole: never a request for a file")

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
	st.settles(t, first)

	st.door.refuse(http.StatusServiceUnavailable, "starting again")
	saved := "---\ntype: Document\n---\n# A\n\nSaved while the server was down.\n"
	st.put(t, map[string]string{"a.md": saved})
	require.Eventually(t, func() bool { return strings.Contains(r.out.String(), "starting again; the pass is taken again in 1s") },
		20*time.Second, 25*time.Millisecond, "the refusal is said, and the wait named")
	// A second save in the wait.
	alsoSaved := "---\ntype: Document\n---\n# B\n\nSaved in the wait.\n"
	st.put(t, map[string]string{"notes/b.md": alsoSaved})
	st.door.admit()

	st.settles(t, map[string]string{"a.md": saved, "notes/b.md": alsoSaved})
	r.stop()
	state, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, map[string]string{"a.md": st.sumOf(t, "a.md"), "notes/b.md": st.sumOf(t, "notes/b.md")}, state.Files)
	assert.NotContains(t, r.out.String(), "Saved while the server was down.", "no content reaches a line")
}
