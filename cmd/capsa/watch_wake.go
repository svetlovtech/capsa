package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// The events of a watched folder, and a wake-up is all they are: fsnotify, on inotify, watches the folder
// and every directory under it, and an event says only that a pass is due once the folder is quiet. The
// pass walks what is there, so a doubled or a dropped event costs nothing — one interval at most.

// watchQuiet is the window without an event that ends a burst: an atomic save is four events in a
// millisecond, and a thousand notes written at once end theirs in under a second.
const watchQuiet = 400 * time.Millisecond

// watchTimer is what the watch waits on. The clock's own is time.NewTimer's; a test's fires when the test
// steps it, so a pass is taken when the test says so — never by how long a machine took to write.
type watchTimer interface {
	C() <-chan time.Time
	Stop() bool
	Reset(d time.Duration) bool
}

// clockTimer is the clock's own.
type clockTimer struct{ *time.Timer }

func (t clockTimer) C() <-chan time.Time { return t.Timer.C }

// timerOf is what the watch waits on: the one made, or the clock's own when none was given.
func timerOf(made func(time.Duration) watchTimer, d time.Duration) watchTimer {
	if made != nil {
		return made(d)
	}
	return clockTimer{time.NewTimer(d)}
}

// wake is the folder's events. A directory made since the last pass is watched at the next: its creation
// is an event of its parent's, and until then its files are found by the interval's walk.
type wake struct {
	w     *fsnotify.Watcher
	pings chan struct{}
	done  chan struct{}
	// timer makes the interval and the quiet window. Nil is the clock's own.
	timer func(time.Duration) watchTimer
}

// newWake watches the folder: the root first, then every directory under it. A folder that cannot be
// opened is an error, as the walk's is.
func newWake(dir string, timer func(time.Duration) watchTimer) (*wake, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("watching %s: %w", dir, err)
	}
	k := &wake{w: w, pings: make(chan struct{}, 1), done: make(chan struct{}), timer: timer}
	if err := k.watchAll(dir); err != nil {
		_ = w.Close()
		return nil, err
	}
	go k.read()
	return k, nil
}

// close ends the watcher and its reader.
func (k *wake) close() {
	close(k.done)
	_ = k.w.Close()
}

// watchAll adds the folder and every directory under it to the watcher, as the walk reads them: a
// dot-directory is no part of the bundle and its files are no concepts. A directory already watched
// stands; one that vanished under the walk is no error — the pass that follows no longer holds it.
func (k *wake) watchAll(dir string) error {
	return walkDirs(dir, func(p string) error {
		if err := k.w.Add(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s: %w", p, err)
		}
		return nil
	})
}

// walkDirs calls visit for the folder and every directory under it that is no dot-path's.
func walkDirs(dir string, visit func(p string) error) error {
	root := filepath.Clean(dir)
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical // the root may itself be a link: it is the directory the person named
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		if !d.IsDir() {
			return nil
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}
		return visit(p)
	})
	if err != nil {
		return fmt.Errorf("walking %s: %w", root, err)
	}
	return nil
}

// read empties the watcher's channels — inotify's are unbuffered, and nobody reads them while a pass
// runs — and turns each event into one ping: a second event before the ping is taken changes nothing, a
// pass is due already. An overflow is an event too: what the kernel dropped is found by the pass.
func (k *wake) read() {
	for {
		select {
		case <-k.done:
			return
		case _, ok := <-k.w.Events:
			if !ok {
				return
			}
			k.ping()
		case _, ok := <-k.w.Errors:
			if !ok {
				return
			}
			k.ping()
		}
	}
}

// ping says that an event came; one is enough.
func (k *wake) ping() {
	select {
	case k.pings <- struct{}{}:
	default:
	}
}

// due waits for a pass to be due and says whether it is: an event, then the quiet window after the last
// of a burst — or the interval since the wait began, which is what an event the kernel dropped costs.
// False is the context's end.
func (k *wake) due(ctx context.Context, interval time.Duration) bool {
	every := timerOf(k.timer, interval)
	defer every.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-every.C():
		return true
	case <-k.pings:
	}
	return k.quiet(ctx, every)
}

// quiet waits for the folder to be quiet — the window with no event after the last — or for the interval.
func (k *wake) quiet(ctx context.Context, every watchTimer) bool {
	window := timerOf(k.timer, watchQuiet)
	defer window.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-every.C():
			return true
		case <-k.pings:
			if !window.Stop() {
				<-window.C() // it fired while the ping was taken: the pass is not due before the burst's end
			}
			window.Reset(watchQuiet)
		case <-window.C():
			return true
		}
	}
}
