package service

// The throttle of the console's login: the attempts at a login counted per key — from the moment each
// begins — in one process's memory, on an injectable clock.

import (
	"errors"
	"sync"
	"time"
)

const (
	// loginWindow and loginFailures are the throttle: the fifth attempt of one login, or of one peer,
	// inside the window is refused for the rest of it while four of the window stand — failed, or still
	// having their password verified.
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
	// ErrLoginThrottled marks a login refused before its password was looked at: the login or its peer
	// has four attempts in the minute, failed or still being verified.
	ErrLoginThrottled = errors.New("capsa: too many failed logins; try again in a minute")
)

// loginThrottle counts the attempts at a login per key — a login, a peer — in memory, on an injectable
// clock. An attempt is counted at its start, by begin: the ones in flight count, so a burst of logins
// begun together runs no more verifications of a password than the rule admits. The loginFailures-th
// attempt inside loginWindow is admitted and the ones after it are refused until the window ends; a
// refusal writes nothing to the count. A failure leaves what it took, a success forgets the count of its
// keys, and an attempt that ends as neither gives it back (release). The throttle also says whether a
// refusal is the first of its key's window: the login writes its audit row of the reason throttled on
// that alone — one row a key a window, however many are refused. A key outside a full map is refused
// while the map is full, and that refusal is one row a minute. The state is one process's: replicas
// throttle apart.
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

// begin is an attempt's start under the keys: the question refused asks and, when no key is spent, one
// counted for each key — in one hold of the lock, so an attempt is admitted only on a count that holds
// every attempt admitted before it. A spent answer counts nothing. Login calls it before the store is
// asked for the user and the password is hashed: of a burst begun together, no more than loginFailures
// attempts under a key reach the hash, and the rest are refused.
func (t *loginThrottle) begin(keys ...string) (spent, first bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.sweep(now)
	spent, first = t.ask(now, keys)
	if !spent {
		t.count(now, keys)
	}
	return spent, first
}

// release gives each key back what begin counted for it: the attempt ended neither as a failure nor as a
// session — the store failed, or the password was right and the user is closed out. A key left with
// nothing leaves the map, as a window that ended does; one that was forgotten already, or whose window
// ended, has nothing of the attempt standing.
func (t *loginThrottle) release(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for _, k := range keys {
		if k == "" {
			continue // no peer: not a key
		}
		f, ok := t.fails[k]
		if !ok || !t.live(now, f) {
			continue
		}
		if f.n > 1 {
			f.n--
			t.fails[k] = f
			continue
		}
		delete(t.fails, k)
	}
}

// refused is the question of the count alone — begin asks it under its own lock — and answers whether
// that is the first refusal answered inside the window of a key that has spent its attempts: true once a
// window for a key (the row of the throttled login is written on it alone) and false for every refusal
// after, until the window ends and a new one spends its attempts. Every key spent in the call is refused
// in this call: where the login and the peer are both spent, the call answers first once, and answers it
// to none that follow.
func (t *loginThrottle) refused(keys ...string) (spent, first bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.sweep(now)
	return t.ask(now, keys)
}

// ask is the question under the lock: whether any of the keys has spent its attempts, and whether that
// is the first refusal of its window.
//
// A key with no live window is refused while the map is full: count cannot enter it there, and a caller
// that filled the map would otherwise fail under a name and from a peer neither of which is counted —
// and guess at a name of the installation for as long as the map stays full. The map is swept first, as
// begin sweeps it: a window that ended frees its place, and the refusals end with the fullness. That
// refusal is one row a minute, while the map is full.
func (t *loginThrottle) ask(now time.Time, keys []string) (spent, first bool) {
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

// fail counts one failure for each key: what an attempt that began and ended as a failure leaves — the
// login's path is begin, and the tests build a count by this door. A key that cannot enter at the cap is
// not counted: refused answers spent for it while the map is full, which is what its count would say.
func (t *loginThrottle) fail(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.sweep(now)
	t.count(now, keys)
}

// count is one failure for each key, under the lock.
func (t *loginThrottle) count(now time.Time, keys []string) {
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
// so its size says whether it is at its cap. Every door that asks or counts calls it first, under the lock.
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
