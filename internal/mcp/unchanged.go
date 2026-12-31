package mcp

import (
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// unchangedMax bounds the ledger: the reads it remembers at once. Past it the oldest is forgotten, whatever
// its window — a ledger is a saving, never a promise.
const unchangedMax = 4096

// unchangedKey is one read the ledger remembers: whose, of which document, at which version.
type unchangedKey struct {
	token   string
	bundle  string
	path    string
	version int
}

// unchangedLedger remembers the whole files each token read, to answer the same token's re-read of the
// same version inside a window with a marker instead of the file (CAPSA_MCP_UNCHANGED_MIN). It lives in
// the memory of one process: a restart empties it, and a replica knows nothing of what another answered.
// It holds identifiers and stamps — never a text — and is bounded by unchangedMax, the oldest forgotten first.
type unchangedLedger struct {
	mu     sync.Mutex
	window time.Duration
	rows   map[unchangedKey]time.Time
	// ring is the keys in the order they were marked, with their stamps: the place a mark takes is the
	// oldest's, which is forgotten there when no newer mark of the same key stands.
	ring []unchangedMark
	next int
}

// unchangedMark is one place of the ring.
type unchangedMark struct {
	key unchangedKey
	at  time.Time
}

// newUnchangedLedger makes the ledger of a window; nil when the window is off.
func newUnchangedLedger(window time.Duration) *unchangedLedger {
	if window <= 0 {
		return nil
	}
	return &unchangedLedger{window: window, rows: make(map[unchangedKey]time.Time, unchangedMax), ring: make([]unchangedMark, unchangedMax)}
}

// seen says whether the token read this version of the document inside the window, and when. A row past
// the window is forgotten as it is met.
func (l *unchangedLedger) seen(k unchangedKey, now time.Time) (time.Time, bool) {
	if l == nil {
		return time.Time{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	at, ok := l.rows[k]
	if !ok {
		return time.Time{}, false
	}
	if now.Sub(at) >= l.window {
		delete(l.rows, k)
		return time.Time{}, false
	}
	return at, true
}

// mark remembers a read of a whole file at its moment.
func (l *unchangedLedger) mark(k unchangedKey, now time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	place := &l.ring[l.next]
	if old, ok := l.rows[place.key]; ok && (place.key == k || !old.After(place.at)) {
		delete(l.rows, place.key)
	}
	*place = unchangedMark{key: k, at: now}
	l.next = (l.next + 1) % len(l.ring)
	l.rows[k] = now
}

// readKey is the ledger's key of a document a token read.
func readKey(tok *store.Token, bundle, path string, version int) unchangedKey {
	return unchangedKey{token: tok.ID, bundle: bundle, path: path, version: version}
}

// wholeFile says whether the call asks for the whole file as it stands — the one read the ledger knows.
// A section, an outline, a window, a projection, the body alone, the neighbours by vectors and a named
// version are other reads: they neither leave a mark nor answer the marker.
func (in *getInput) wholeFile() bool {
	return in.Section == "" && !in.Outline && in.Offset == 0 && in.Limit == 0 && in.Version == 0 && !in.Near &&
		len(in.Keys) == 0 && !in.bodyOnly() && !in.Inspect
}

// unchangedMarker is the answer to a re-read: the file is not sent again. Its keys are keys of every
// answer of the tool, optional there.
type unchangedMarker struct {
	Bundle       string    `json:"bundle"`
	Path         string    `json:"path"`
	Version      int       `json:"version"`
	Unchanged    bool      `json:"unchanged"`
	ReadAt       time.Time `json:"read_at"`
	ContentBytes int       `json:"content_bytes"`
}

// unchangedAnswer is the marker when the token read this version of the file inside the window and did
// not ask for the file again; it counts no opening and leaves no new mark.
func (s *Server) unchangedAnswer(tok *store.Token, in *getInput, d *readDoc) (getOutput, bool) {
	if in.Force || !in.wholeFile() {
		return getOutput{}, false
	}
	at, ok := s.unchanged.seen(readKey(tok, d.view.Bundle, d.view.Path, d.view.Version), s.now())
	if !ok {
		return getOutput{}, false
	}
	marker := conceptOutput{Bundle: d.view.Bundle, Path: d.view.Path, Version: d.view.Version, Unchanged: true, ReadAt: &at,
		ContentBytes: len(d.view.Content)}
	return getOutput{conceptOutput: marker}, true
}

// rememberRead marks the whole file the call read, once its opening is counted.
func (s *Server) rememberRead(tok *store.Token, in *getInput, d *readDoc) {
	if !in.wholeFile() {
		return
	}
	s.unchanged.mark(readKey(tok, d.view.Bundle, d.view.Path, d.view.Version), s.now())
}
