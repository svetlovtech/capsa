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

	// throttleCap is where the map takes no new key: a caller that keeps
	// inventing login names cannot grow the map past it.
	throttleCap = 4096
)

var (
	// ErrLoginThrottled marks a login refused before its password was looked at: the login or its peer has spent its failures in the minute.
	ErrLoginThrottled = errors.New("capsa: too many failed logins; try again in a minute")
)

// loginThrottle counts failed logins per key — a login, a peer — in memory, on an injectable clock. The
// LoginFailures-th failure inside loginWindow refuses until the window ends, and a refusal writes nothing
// to the count. It also says whether a refusal is the first of its key's window: the login writes its
// audit row of the reason throttled on that alone — one row a key a window, however many are refused.
// The state is one process's: replicas throttle apart.
type loginThrottle struct {
	mu    sync.Mutex
	now   func() time.Time
	fails map[string]loginFailure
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
func (t *loginThrottle) refused(keys ...string) (spent, first bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for _, k := range keys {
		if k == "" {
			continue // no peer: not a key
		}
		if f, ok := t.fails[k]; ok && t.live(now, f) && f.n >= loginFailures {
			spent = true
			if !f.refused {
				f.refused = true
				t.fails[k] = f
				first = true
			}
		}
	}
	return spent, first
}

// fail counts one failure for each key.
func (t *loginThrottle) fail(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if len(t.fails) >= throttleSweep {
		for k, f := range t.fails {
			if !t.live(now, f) {
				delete(t.fails, k)
			}
		}
	}
	for _, k := range keys {
		if k == "" {
			continue // no peer: not a key
		}
		if f, ok := t.fails[k]; ok && t.live(now, f) {
			f.n++
			t.fails[k] = f
		} else if _, ok := t.fails[k]; ok || len(t.fails) < throttleCap {
			// At the cap a key that is not in stays out: a new caller is held by its peer's.
			t.fails[k] = loginFailure{since: now, n: 1}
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
