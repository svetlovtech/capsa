package service

// The throttle of the console's login: failed logins counted per key, in one
// process's memory, on an injectable clock.

import (
	"errors"
	"sync"
	"time"
)

const (
	// loginWindow and loginFailures are the throttle: the fifth failed login of
	// one login, or of one peer, inside the window is refused for the rest of it.
	loginWindow   = time.Minute
	loginFailures = 4

	// throttleSweep is where the throttle's map is swept of windows that ended.
	throttleSweep = 1024

	// throttleCap is the most keys the map holds: a caller that keeps inventing login names cannot grow
	// it past this. A key that cannot enter at the cap is counted nowhere; that no caller may fail
	// outside the count, refused answers spent for it while the map is full: the throttle fails closed.
	throttleCap = 4096
)

var (
	// ErrLoginThrottled marks a login refused before its password was looked at: the login or its peer has spent its failures in the minute.
	ErrLoginThrottled = errors.New("capsa: too many failed logins; try again in a minute")
)

// loginThrottle counts failed logins per key — a login, a peer — in memory, on an injectable clock. The
// LoginFailures-th failure inside loginWindow refuses until the window ends, and a refusal writes nothing
// to the count. It also says whether a refusal is the first of its key's window: the login writes its
// audit row of the reason throttled on that alone — one row a key a window, however many are refused. A
// key outside a full map is refused while the map is full, and that refusal is one row a minute. The
// state is one process's: replicas throttle apart.
type loginThrottle struct {
	mu    sync.Mutex
	now   func() time.Time
	fails map[string]loginFailure
	// fullRow is when the row of a refusal by the full map was written last: a key outside the map has
	// no window of its own to mark, and the row is the throttle's — one a minute while the map is full.
	fullRow time.Time
}

type loginFailure struct {
	since time.Time
	n     int
	// refused is set by the first refusal answered inside the window; a window that ended is not
	// this one — the next failure of the key starts a window with it clear.
	refused bool
}

func newLoginThrottle() *loginThrottle {
	return &loginThrottle{now: time.Now, fails: make(map[string]loginFailure)}
}

func (t *loginThrottle) live(now time.Time, f loginFailure) bool {
	return now.Sub(f.since) < loginWindow
}

// refused tells whether any of the keys has spent its failures, and whether that is the first refusal
// answered inside the window of a key that has: true once a window for a key — the row of the throttled
// login is written on it alone — and false for every refusal after, until the window ends and a new one
// spends its failures. Every key spent in the call is refused in this call: where the login and the peer
// are both spent, the call answers first once, and answers it to none that follow.
//
// A key with no live window is refused while the map is full: fail cannot count it there, and a caller
// that filled the map would otherwise fail under a name and from a peer neither of which is counted —
// and guess at a name of the installation for as long as the map stays full. The map is swept first, as
// fail sweeps it: a window that ended frees its place, and the refusals end with the fullness. That
// refusal is one row a minute, while the map is full.
func (t *loginThrottle) refused(keys ...string) (spent, first bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.sweep(now)
	for _, k := range keys {
		if k == "" {
			continue // no peer: not a key
		}
		if f, ok := t.fails[k]; ok && t.live(now, f) {
			if f.n >= loginFailures {
				spent = true
				if !f.refused {
					f.refused = true
					t.fails[k] = f
					first = true
				}
			}
			continue
		}
		if len(t.fails) >= throttleCap {
			spent = true
			if now.Sub(t.fullRow) >= loginWindow {
				t.fullRow = now
				first = true
			}
		}
	}
	return spent, first
}

// fail counts one failure for each key. A key that cannot enter at the cap is not counted: refused
// answers spent for it while the map is full, which is what its count would say.
func (t *loginThrottle) fail(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.sweep(now)
	for _, k := range keys {
		if k == "" {
			continue // no peer: not a key
		}
		if f, ok := t.fails[k]; ok && t.live(now, f) {
			f.n++
			t.fails[k] = f
		} else if _, ok := t.fails[k]; ok || len(t.fails) < throttleCap {
			t.fails[k] = loginFailure{since: now, n: 1}
		}
	}
}

// sweep drops the windows that ended once the map has grown to throttleSweep: what stands in it is live,
// so its size says whether it is at its cap. Both doors call it first, under the lock.
func (t *loginThrottle) sweep(now time.Time) {
	if len(t.fails) < throttleSweep {
		return
	}
	for k, f := range t.fails {
		if !t.live(now, f) {
			delete(t.fails, k)
		}
	}
}

// forget ends the count of each key: a login that succeeded.
func (t *loginThrottle) forget(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, k := range keys {
		delete(t.fails, k) // an empty key is no key: deleting it is nothing
	}
}

// size is what the tests read: the map's bound shows in no answer, so only the size says that the cap
// and the sweep hold.
func (t *loginThrottle) size() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.fails)
}

// loginKey is the throttle's key of a login. A login outside the grammar shares one single key, so a
// caller that keeps inventing names does not grow the map.
func loginKey(login string) string {
	login = normalizeLogin(login)
	if !ValidLogin(login) {
		return "login:"
	}
	return "login:" + login
}

func peerKey(peer string) string {
	if peer == "" {
		return ""
	}
	return "peer:" + peer
}

// loginKeys are the two keys a login is throttled by; an empty one (no peer) is skipped.
func loginKeys(login, peer string) []string {
	return []string{loginKey(login), peerKey(peer)}
}
