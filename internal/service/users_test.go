package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/printer"
	gotoken "go/token" // the package has its `token`: a credential of the tests
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

const testPassword = "correct horse battery staple"

// fakeClock is the throttle's clock in a test: it moves when a test moves
// it, and no test sleeps.
type fakeClock struct{ at time.Time }

func (c *fakeClock) now() time.Time { return c.at }

func throttled(t *testing.T, svc *Service) *fakeClock {
	t.Helper()
	c := &fakeClock{at: time.Unix(1_800_000_000, 0)}
	svc.console.throttle.now = c.now
	return c
}

func addUser(t *testing.T, svc *Service, login string) *store.User {
	t.Helper()
	u, err := svc.console.AddUser(context.Background(), "cli:user", login, testPassword)
	require.NoError(t, err)
	return u
}

// recentRows answers the audit log's last rows, newest first.
func recentRows(t *testing.T, repo store.Store, n int) []store.AuditEntry {
	t.Helper()
	rows, err := repo.RecentAudit(context.Background(), n)
	require.NoError(t, err)
	return rows
}

// reasonsOf answers the reasons of the session.login rows, newest first.
func reasonsOf(t *testing.T, rows []store.AuditEntry) []string {
	t.Helper()
	var reasons []string
	for _, row := range rows {
		if row.Action != auditSessionLogin {
			continue
		}
		var detail struct {
			Reason string `json:"reason"`
		}
		require.NoError(t, json.Unmarshal(row.Detail, &detail))
		reasons = append(reasons, detail.Reason)
	}
	return reasons
}

// assertNoPassword fails when a row carries any of the secrets.
func assertNoPassword(t *testing.T, rows []store.AuditEntry, secrets ...string) {
	t.Helper()
	for _, row := range rows {
		text := row.Actor + " " + row.Path + " " + string(row.Detail)
		for _, secret := range secrets {
			require.NotContains(t, text, secret)
		}
	}
}

func TestPasswordHashHoldsTheScheme(t *testing.T) {
	h, err := hashPassword(testPassword)
	require.NoError(t, err)
	parts := strings.Split(h, "$")
	require.Len(t, parts, 4)
	require.Equal(t, "pbkdf2-sha256", parts[0])
	require.Equal(t, strconv.Itoa(passwordIterations), parts[1], "the count the hash was made under")
	require.Len(t, parts[2], 22) // 16 bytes, base64url
	require.Len(t, parts[3], 43) // 32 bytes, base64url
	require.True(t, verifyPassword(h, testPassword))
	require.False(t, verifyPassword(h, testPassword+"x"))
	require.False(t, verifyPassword("", testPassword), "an empty hash refuses")
	require.False(t, verifyPassword("pbkdf2-sha256$many$salt$key", testPassword), "a count that is not a number refuses")
	require.False(t, verifyPassword("pbkdf2-sha256$600000$!$!", testPassword), "a salt that is not base64url refuses")
	// A user is never JSON with its hash, and a hash of another make
	// refuses: the count is the string's own.
	other, err := pbkdf2Encoded(testPassword, []byte("0123456789abcdef"), 1000)
	require.NoError(t, err)
	require.True(t, verifyPassword(other, testPassword))
	require.False(t, verifyPassword(other, "another password"))
	raw, err := json.Marshal(&store.User{Login: fixtureAlice, PasswordHash: h})
	require.NoError(t, err)
	require.NotContains(t, string(raw), h)
}

func TestLoginThrottleCountsPerKey(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	newTh := func() (*loginThrottle, *fakeClock) {
		th := newLoginThrottle()
		clock := &fakeClock{at: start}
		th.now = clock.now
		return th, clock
	}
	spend := func(th *loginThrottle, keys ...string) {
		for range loginFailures {
			require.False(t, spentKeys(th, keys...))
			th.fail(keys...)
		}
	}

	t.Run("the fifth inside the window is refused for the rest of it", func(t *testing.T) {
		th, clock := newTh()
		spend(th, "login:alice")
		require.True(t, spentKeys(th, "login:alice"))
		clock.at = clock.at.Add(loginWindow - time.Second)
		require.True(t, spentKeys(th, "login:alice"), "trying does not extend the minute: a refusal counts nothing")
		clock.at = clock.at.Add(time.Second)
		require.False(t, spentKeys(th, "login:alice"), "the window ended")
	})
	t.Run("a login and a peer count apart", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys(fixtureAlice, "10.0.0.1")...)
		require.Equal(t, 2, th.size())
		require.True(t, spentKeys(th, loginKeys(fixtureAlice, "10.0.0.2")...), "per login, from another peer")
		require.True(t, spentKeys(th, loginKeys("bob", "10.0.0.1")...), "per peer, another login")
		require.False(t, spentKeys(th, loginKeys("bob", "10.0.0.2")...), "another login from another peer is not refused")
	})
	t.Run("a login without a peer counts its login alone", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys(fixtureAlice, "")...)
		require.Equal(t, 1, th.size(), "an empty peer is no key")
		require.True(t, spentKeys(th, loginKeys(fixtureAlice, "10.0.0.9")...))
	})
	t.Run("a success forgets the count of its keys", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys(fixtureAlice, "10.0.0.1")...)
		th.forget(loginAttempt{keys: loginKeys(fixtureAlice, "10.0.0.1")})
		require.False(t, spentKeys(th, "login:alice"))
		require.False(t, spentKeys(th, "peer:10.0.0.1"))
	})
	t.Run("the sweep drops the windows that ended and keeps the live ones", func(t *testing.T) {
		th, clock := newTh()
		th.fail("login:old")
		clock.at = clock.at.Add(10 * time.Minute)
		for i := range throttleSweep - 1 {
			th.fail("login:fill-" + time.Duration(i).String())
		}
		require.Equal(t, throttleSweep, th.size())
		// The map is at its cap: the one window that ended goes, the fill
		// — made at the clock's minute — stays, and the new key goes in.
		th.fail("login:new")
		require.Equal(t, throttleSweep, th.size())
		require.False(t, spentKeys(th, "login:old"), "the window that ended was swept")
	})
	t.Run("a login outside the grammar is one key", func(t *testing.T) {
		th, _ := newTh()
		require.Equal(t, []string{"login:", "peer:10.0.0.1"}, loginKeys("not a login!", "10.0.0.1"))
		spend(th, loginKeys("not a login!", "10.0.0.1")...)
		require.Equal(t, 2, th.size())
		require.True(t, spentKeys(th, loginKeys("also;invalid", "10.0.0.1")...), "every name that cannot sign in shares the count")
		require.False(t, spentKeys(th, loginKey(fixtureAlice)), "a name that could sign in is a key of its own")
	})
	t.Run("at the cap the map takes no new key, and a key outside it is refused", func(t *testing.T) {
		th, clock := newTh()
		in := "login:fill-" + time.Duration(7).String()
		for i := range throttleCap {
			th.fail("login:fill-" + time.Duration(i).String())
		}
		require.Equal(t, throttleCap, th.size())
		th.fail("login:beyond")
		require.Equal(t, throttleCap, th.size(), "the map stops at its cap: the key outside it is counted nowhere")
		require.True(t, spentKeys(th, "login:beyond"), "and is refused while the map is full: not forgotten")
		for range loginFailures - 1 {
			th.fail(in)
		}
		require.True(t, spentKeys(th, in), "a key that is in still counts")
		clock.at = clock.at.Add(loginWindow)
		th.fail("login:after")
		require.Equal(t, 1, th.size(), "the windows that ended were swept, and the key went in")
	})
	t.Run("a name and a peer outside a full map are refused, before they fail and after", func(t *testing.T) {
		th, clock := newTh()
		fillTheCap(th)
		require.Equal(t, throttleCap, th.size())
		in := "login:fill-" + time.Duration(7).String()
		// A caller whose login and whose peer are both outside the map — one that filled it, and turns
		// to a name of the installation — is refused before it has failed once: by the two together, by
		// the login alone, by the peer alone, and by the peer of a login that is in.
		require.True(t, spentKeys(th, "login:beyond", "peer:10.0.0.9"))
		require.True(t, spentKeys(th, "login:beyond"), "by its login alone")
		require.True(t, spentKeys(th, "peer:10.0.0.9"), "by its peer alone")
		require.True(t, spentKeys(th, in, "peer:10.0.0.9"), "a login that is in the map, from a peer that is not")
		require.False(t, spentKeys(th, in), "a key that is in still counts")
		// Its failures change nothing: it is refused after them as before.
		for range loginFailures {
			th.fail("login:beyond", "peer:10.0.0.9")
		}
		require.True(t, spentKeys(th, "login:beyond", "peer:10.0.0.9"), "after its failures")
		// The windows end: the map is full no longer, and the caller is refused no more — the ended
		// windows are swept before the question, or the refusal would outlive the minute.
		clock.at = clock.at.Add(loginWindow)
		require.False(t, spentKeys(th, "login:beyond", "peer:10.0.0.9"), "the windows ended")
	})
}

// spentKeys asks the throttle whether the keys are refused: the first answer alone, for the tests that
// count.
func spentKeys(th *loginThrottle, keys ...string) bool {
	spent, _ := th.refused(keys...)
	return spent
}

// fillTheCap fills the throttle's map to its cap with live keys, in one call: a failure a key at one
// instant, which leaves the map as one-by-one failures leave it.
func fillTheCap(th *loginThrottle) {
	keys := make([]string, 0, throttleCap)
	for i := range throttleCap {
		keys = append(keys, "login:fill-"+time.Duration(i).String())
	}
	th.fail(keys...)
}

// The first refusal of a window: the login writes its audit row of the reason throttled on it alone.
func TestLoginThrottleAnswersTheFirstRefusalOfAWindow(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	newTh := func() (*loginThrottle, *fakeClock) {
		th := newLoginThrottle()
		clock := &fakeClock{at: start}
		th.now = clock.now
		return th, clock
	}
	spend := func(th *loginThrottle, keys ...string) {
		for range loginFailures {
			spent, first := th.refused(keys...)
			require.False(t, spent)
			require.False(t, first, "a key that is not spent refuses nobody: no window's first refusal")
			th.fail(keys...)
		}
	}
	t.Run("the first refusal of a window is answered once, until a new window begins", func(t *testing.T) {
		th, clock := newTh()
		spend(th, "login:alice")
		spent, first := th.refused("login:alice")
		require.True(t, spent)
		require.True(t, first, "the key has just spent its failures: the window's first refusal")
		for range 5 {
			spent, first = th.refused("login:alice")
			require.True(t, spent)
			require.False(t, first, "a refusal after the first writes no row")
		}
		clock.at = clock.at.Add(loginWindow - time.Second)
		spent, first = th.refused("login:alice")
		require.True(t, spent)
		require.False(t, first, "trying does not extend the minute, and writes nothing more")
		clock.at = clock.at.Add(time.Second)
		spent, _ = th.refused("login:alice")
		require.False(t, spent, "the window ended")
		spend(th, "login:alice")
		spent, first = th.refused("login:alice")
		require.True(t, spent)
		require.True(t, first, "a new window begins: its first refusal is answered again")
	})
	t.Run("a login and a peer are first apart", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys(fixtureAlice, "10.0.0.1")...)
		spent, first := th.refused(loginKeys(fixtureAlice, "10.0.0.2")...)
		require.True(t, spent)
		require.True(t, first, "the login's key: its first refusal")
		spent, first = th.refused(loginKeys("bob", "10.0.0.1")...)
		require.True(t, spent)
		require.True(t, first, "the peer's key: its first refusal, apart from the login's")
		spent, first = th.refused(loginKeys(fixtureAlice, "10.0.0.2")...)
		require.True(t, spent)
		require.False(t, first, "the login's key was refused in its window already")
	})
	t.Run("where the login and the peer are both spent, the call is first once", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys(fixtureAlice, "10.0.0.1")...)
		spent, first := th.refused(loginKeys(fixtureAlice, "10.0.0.1")...)
		require.True(t, spent)
		require.True(t, first)
		for range 3 {
			spent, first = th.refused(loginKeys(fixtureAlice, "10.0.0.1")...)
			require.True(t, spent)
			require.False(t, first, "both keys were refused in that call: the row is written once")
		}
		// The peer's key alone, through another login, had its refusal in that call too.
		spent, first = th.refused(loginKeys("bob", "10.0.0.1")...)
		require.True(t, spent)
		require.False(t, first)
		spent, first = th.refused(loginKeys(fixtureAlice, "10.0.0.2")...)
		require.True(t, spent)
		require.False(t, first)
	})
	t.Run("a success forgets the refusal with the count", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys(fixtureAlice, "10.0.0.1")...)
		_, first := th.refused(loginKeys(fixtureAlice, "10.0.0.1")...)
		require.True(t, first)
		th.forget(loginAttempt{keys: loginKeys(fixtureAlice, "10.0.0.1")})
		spent, _ := th.refused(loginKeys(fixtureAlice, "10.0.0.1")...)
		require.False(t, spent)
		spend(th, loginKeys(fixtureAlice, "10.0.0.1")...)
		_, first = th.refused(loginKeys(fixtureAlice, "10.0.0.1")...)
		require.True(t, first, "the count began again, and so did the window")
	})
	t.Run("the sweep takes a window that ended, its refusal with it", func(t *testing.T) {
		th, clock := newTh()
		spend(th, "login:old")
		_, first := th.refused("login:old")
		require.True(t, first)
		clock.at = clock.at.Add(10 * time.Minute)
		require.Equal(t, 1, th.size())
		spent, _ := th.refused("login:old")
		require.False(t, spent)
		spend(th, "login:old")
		_, first = th.refused("login:old")
		require.True(t, first, "the window that began after the sweep is a new one")
	})
	t.Run("a refusal by the full map is one row a minute, by no key of its own", func(t *testing.T) {
		th, clock := newTh()
		fillTheCap(th)
		spent, first := th.refused("login:beyond", "peer:10.0.0.9")
		require.True(t, spent)
		require.True(t, first, "the first refusal while the map is full writes its row")
		for _, keys := range [][]string{{"login:beyond", "peer:10.0.0.9"}, {"login:another", "peer:10.0.0.10"}, {"peer:10.0.0.9"}, {"login:beyond"}} {
			spent, first = th.refused(keys...)
			require.True(t, spent, "%v is refused", keys)
			require.False(t, first, "%v inside the minute: the row was written, and it is no key's own", keys)
		}
		// A minute on, the map full again: the refusal writes its row again.
		clock.at = clock.at.Add(loginWindow)
		fillTheCap(th)
		require.Equal(t, throttleCap, th.size())
		spent, first = th.refused("login:beyond", "peer:10.0.0.9")
		require.True(t, spent)
		require.True(t, first, "a new minute writes its row")
	})
}

// What an attempt took is its own until it ends: its end touches the window it was counted in and no
// other, a failure is never lost for ending late, and a success beside attempts still being verified
// does not open the rule for them.
func TestAnAttemptGivesBackOnlyWhatItTook(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	newTh := func() (*loginThrottle, *fakeClock) {
		th := newLoginThrottle()
		clock := &fakeClock{at: start}
		th.now = clock.now
		return th, clock
	}
	admit := func(t *testing.T, th *loginThrottle, keys ...string) loginAttempt {
		t.Helper()
		spent, _, a := th.begin(keys...)
		require.False(t, spent)
		return a
	}
	t.Run("an attempt that outlived its window takes nothing from the next one", func(t *testing.T) {
		th, clock := newTh()
		keys := loginKeys(fixtureAlice, "10.0.0.1")
		late := admit(t, th, keys...) // begun in the first window, still waiting for the store
		clock.at = clock.at.Add(loginWindow)
		burst := make([]loginAttempt, 0, loginFailures)
		for range loginFailures {
			burst = append(burst, admit(t, th, keys...))
		}
		spent, _, _ := th.begin(keys...)
		require.True(t, spent, "the next window is spent by its own four")
		th.release(late)
		spent, _, _ = th.begin(keys...)
		require.True(t, spent, "the late attempt gives back to its window, which ended: the next one keeps its four")
		th.release(burst[0])
		admit(t, th, keys...) // a place the burst gave back is a place
	})
	t.Run("a failure that ends after its window ended is counted where it happens", func(t *testing.T) {
		th, clock := newTh()
		late := admit(t, th, "login:alice")
		clock.at = clock.at.Add(loginWindow)
		th.failed(late)
		require.Equal(t, 1, th.size())
		for range loginFailures - 1 {
			admit(t, th, "login:alice")
		}
		require.True(t, spentKeys(th, "login:alice"), "the late failure is not lost")
	})
	t.Run("a late failure is counted in a map full of ended windows", func(t *testing.T) {
		th, clock := newTh()
		late := admit(t, th, "login:alice")
		// The map grows to the sweep's size while the attempt waits, and the windows end.
		for i := range throttleSweep - 1 {
			th.fail("login:fill-" + time.Duration(i).String())
		}
		clock.at = clock.at.Add(loginWindow)
		// A later attempt sweeps the ended windows out — the key of the first among them — and live
		// ones fill the map to its cap again.
		spent, _, _ := th.begin("login:another")
		require.False(t, spent)
		require.Equal(t, 1, th.size(), "the sweep took the ended windows out, the attempt's key with them")
		fillTheCap(th)
		require.Equal(t, throttleCap, th.size())
		// The windows end with no door between them and the failure: the map is full of ended windows.
		clock.at = clock.at.Add(loginWindow)
		th.failed(late)
		require.Equal(t, 1, th.size(), "the ended windows were swept, and the failure went in")
		for range loginFailures - 1 {
			admit(t, th, "login:alice")
		}
		require.True(t, spentKeys(th, "login:alice"), "the late failure is not lost: the window is spent by its four")
	})
	t.Run("a success forgets the failures and its own count, and the attempts in flight keep theirs", func(t *testing.T) {
		th, _ := newTh()
		keys := loginKeys(fixtureAlice, "10.0.0.1")
		inflight := make([]loginAttempt, 0, loginFailures)
		for range loginFailures {
			inflight = append(inflight, admit(t, th, keys...))
		}
		th.forget(inflight[0]) // the right password, answered first
		require.False(t, spentKeys(th, "login:alice"), "the success gives back its own")
		one := admit(t, th, keys...) // the rule's number again: three still verified and this one
		require.True(t, spentKeys(th, "login:alice"), "a fifth beside the three still verified is refused")
		require.True(t, spentKeys(th, "peer:10.0.0.1"), "under the peer too")
		for _, a := range inflight[1:] {
			th.failed(a) // the wrong passwords, answered after the success
		}
		th.release(one)
		require.False(t, spentKeys(th, "login:alice"), "three failures stand: one short of the rule")
		next := admit(t, th, keys...)
		require.True(t, spentKeys(th, "login:alice"), "the fourth beside three failures is the last admitted")
		th.failed(next)
		require.True(t, spentKeys(th, "login:alice"), "and its failure spends the window")
	})
}
func TestTheFifthLoginIsRefusedForTheRestOfTheMinute(t *testing.T) {
	svc, _ := newService(t, nil)
	addUser(t, svc, fixtureAlice)
	clock := throttled(t, svc)
	ctx := context.Background()
	for range loginFailures {
		_, _, err := svc.console.Login(ctx, fixtureAlice, "wrong password", "10.0.0.1")
		require.ErrorIs(t, err, ErrBadLogin)
	}
	clock.at = clock.at.Add(30 * time.Second)
	// The fifth inside the minute is refused with the right password, and
	// by the other login too: the peer spent its failures as the login did.
	_, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.ErrorIs(t, err, ErrLoginThrottled)
	addUser(t, svc, "bob")
	_, _, err = svc.console.Login(ctx, "bob", testPassword, "10.0.0.1")
	require.ErrorIs(t, err, ErrLoginThrottled)
	tokens := make([]string, 0, 5)
	bobToken, _, err := svc.console.Login(ctx, "bob", testPassword, "10.0.0.2")
	require.NoError(t, err, "another login from another peer is not refused")
	tokens = append(tokens, bobToken)
	// The rest of the minute, and no more.
	clock.at = clock.at.Add(31 * time.Second)
	aliceToken, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.NoError(t, err)
	tokens = append(tokens, aliceToken, "never-issued")
	// A refusal leaves no session behind, and counts a row with its reason — the throttle's once a
	// window: the peer's key was refused in the call that refused the login's.
	rows := recentRows(t, svc.repo, 20)
	// Newest first: two logins, one refusal by the throttle, four failures.
	require.Equal(t, []string{"", "", "throttled", fixturePassword, fixturePassword, fixturePassword, fixturePassword}, reasonsOf(t, rows)[:7])
	assertNoPassword(t, rows, append(tokens, testPassword, "wrong password")...)
}

// holdingUsers is the users' family of the store behind a gate, for a burst: every read of a user by its
// login stands at the gate until the test opens it, and the reads that went through are counted. A login
// refused by the throttle never comes to it: it is refused before the store is asked.
type holdingUsers struct {
	store.Users
	once  sync.Once
	gate  chan struct{}
	burst int // the reads that open the gate by themselves: the whole burst, standing in the read
	mu    sync.Mutex
	held  int // the reads that came to the gate
	reads int // the reads that went through it
}

func newHoldingUsers(users store.Users, burst int) *holdingUsers {
	return &holdingUsers{Users: users, gate: make(chan struct{}), burst: burst}
}

// GetUserByLogin stands at the gate before the store is asked: the burst is held in one place until the
// test opens the gate — or until the whole of it stands there, which opens the gate by itself.
func (h *holdingUsers) GetUserByLogin(ctx context.Context, login string) (*store.User, error) {
	h.mu.Lock()
	h.held++
	whole := h.held == h.burst
	h.mu.Unlock()
	if whole {
		h.open()
	}
	<-h.gate
	h.mu.Lock()
	h.reads++
	h.mu.Unlock()
	return h.Users.GetUserByLogin(ctx, login)
}

// open lets the reads at the gate go through; open again, it is open still.
func (h *holdingUsers) open() { h.once.Do(func() { close(h.gate) }) }

// through is how many reads went through the gate to the store.
func (h *holdingUsers) through() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reads
}

// A burst is bounded by the rule. The count of an attempt is taken when the attempt starts, not when its
// refusal is decided: twenty logins begun together put no more than the rule's number of verifications of a
// password in flight — under one name, or from one peer — and the rest of the burst is refused by the
// throttle before the store is asked for the user and the password is hashed. The gate holds every read of
// the store until the burst stands whole in it, so what reached the hash is not the scheduler's.
func TestTheThrottleBoundsTheVerificationsInFlight(t *testing.T) {
	const attempts, peer = 20, "10.0.0.1"
	nobody := make([]string, attempts)
	for i := range nobody {
		nobody[i] = "nobody-" + strconv.Itoa(i+1)
	}
	for _, tc := range []struct {
		name   string
		logins []string
	}{
		{"one name, from one peer", slices.Repeat([]string{fixtureAlice}, attempts)},
		{"names the installation has not, from one peer", nobody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newService(t, nil)
			addUser(t, svc, fixtureAlice)
			clock := throttled(t, svc)
			ctx := t.Context()
			users := newHoldingUsers(svc.console.repo, len(tc.logins))
			svc.console.repo = users

			// The burst: every attempt begun together, behind one start.
			errs := make(chan error, attempts)
			start := make(chan struct{})
			for _, login := range tc.logins {
				go func() {
					<-start
					_, _, err := svc.console.Login(ctx, login, "wrong password", peer)
					errs <- err
				}()
			}
			close(start)
			var refused, failed int
			for range attempts {
				var err error
				select {
				case err = <-errs:
				case <-time.After(10 * time.Second):
					t.Fatal("the burst did not answer: a read of the store stands at the gate")
				}
				switch {
				case errors.Is(err, ErrLoginThrottled):
					refused++
					// A refusal by the throttle asks no store and answers first: once the rest of the burst is
					// refused, the gate opens for the rule's number that stand in the read.
					if refused == attempts-loginFailures {
						users.open()
					}
				case errors.Is(err, ErrBadLogin):
					failed++
				default:
					t.Fatalf("the answer of an attempt of the burst is neither a refusal nor a throttling: %v", err)
				}
			}
			require.Equal(t, loginFailures, users.through(), "the reads of the store: the rule's number, not the burst's")
			require.Equal(t, loginFailures, failed, "the failures: the rule's number")
			require.Equal(t, attempts-loginFailures, refused, "the rest of the burst is refused by the throttle")

			// What the burst spent holds the window: the right password is refused while the window lives and
			// signs in when the clock has left it; and inside the rule it signs in, one failure old.
			_, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, peer)
			require.ErrorIs(t, err, ErrLoginThrottled, "the window holds what the burst spent")
			clock.at = clock.at.Add(loginWindow)
			_, _, err = svc.console.Login(ctx, fixtureAlice, testPassword, peer)
			require.NoError(t, err, "the clock's injection releases the window, as before")
			_, _, err = svc.console.Login(ctx, fixtureAlice, "wrong password", peer)
			require.ErrorIs(t, err, ErrBadLogin)
			_, _, err = svc.console.Login(ctx, fixtureAlice, testPassword, peer)
			require.NoError(t, err, "a correct login inside the rule signs in, as before")
		})
	}
}

// A login refused by the throttle writes one audit row a window: the first refusal of a key's window,
// and none of the refusals after it — until the window ends and a new one spends its failures. A peer
// spends its failures apart, and its first refusal is a row of its own.
func TestAThrottledLoginWritesOneAuditRowAWindow(t *testing.T) {
	svc, _ := newService(t, nil)
	addUser(t, svc, fixtureAlice)
	addUser(t, svc, "bob")
	clock := throttled(t, svc)
	ctx := context.Background()
	throttledPeers := func() (peers []string) {
		t.Helper()
		for _, row := range recentRows(t, svc.repo, 50) {
			var d struct {
				Reason string `json:"reason"`
				Peer   string `json:"peer"`
			}
			require.NoError(t, json.Unmarshal(row.Detail, &d))
			if d.Reason == "throttled" {
				peers = append(peers, d.Peer)
			}
		}
		return peers // newest first
	}
	wrong := func(login, peer string) {
		_, _, err := svc.console.Login(ctx, login, "wrong password", peer)
		require.ErrorIs(t, err, ErrBadLogin)
	}
	refused := func(login, peer string) {
		_, _, err := svc.console.Login(ctx, login, testPassword, peer)
		require.ErrorIs(t, err, ErrLoginThrottled)
	}
	for range loginFailures {
		wrong(fixtureAlice, "10.0.0.1")
	}
	for range 5 {
		refused(fixtureAlice, "10.0.0.1")
	}
	require.Equal(t, []string{"10.0.0.1"}, throttledPeers(), "five refusals inside the minute: one row")
	// Another peer, spent by failures of its own: its first refusal is its own row.
	for range loginFailures {
		wrong("bob", "10.0.0.2")
	}
	refused("bob", "10.0.0.2")
	require.Equal(t, []string{"10.0.0.2", "10.0.0.1"}, throttledPeers())
	refused(fixtureAlice, "10.0.0.2")
	refused("bob", "10.0.0.1")
	require.Len(t, throttledPeers(), 2, "a refusal by keys refused in their windows already writes none")
	// The windows end: a key that spends its failures again is refused in a new window, and its first
	// refusal is a row again.
	clock.at = clock.at.Add(loginWindow)
	for range loginFailures {
		wrong(fixtureAlice, "10.0.0.1")
	}
	refused(fixtureAlice, "10.0.0.1")
	require.Equal(t, []string{"10.0.0.1", "10.0.0.2", "10.0.0.1"}, throttledPeers(), "the first refusal of a new window writes again")
}

// A login whose name or whose peer is outside a full count is refused with the right password, and its
// refusals are one audit row a minute while the count is full: the row of the reason `throttled`, with the
// peer, as a key's first refusal writes it. The windows end and the login goes through.
func TestALoginOutsideAFullCountIsRefusedAndWritesOneRowAMinute(t *testing.T) {
	svc, _ := newService(t, nil)
	addUser(t, svc, fixtureAlice)
	clock := throttled(t, svc)
	ctx := context.Background()
	throttledPeers := func() (peers []string) {
		t.Helper()
		for _, row := range recentRows(t, svc.repo, 20) {
			var d struct {
				Reason string `json:"reason"`
				Peer   string `json:"peer"`
			}
			require.NoError(t, json.Unmarshal(row.Detail, &d))
			if d.Reason == "throttled" {
				peers = append(peers, d.Peer)
			}
		}
		return peers // newest first
	}
	fillTheCap(svc.console.throttle)
	_, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.ErrorIs(t, err, ErrLoginThrottled, "the right password, a name and a peer outside the count: refused")
	require.Equal(t, []string{"10.0.0.1"}, throttledPeers(), "the refusal writes its row")
	for _, call := range []struct{ login, password string }{{fixtureAlice, testPassword}, {"bob", "wrong password"}, {fixtureAlice, "wrong password"}} {
		_, _, err := svc.console.Login(ctx, call.login, call.password, "10.0.0.2")
		require.ErrorIs(t, err, ErrLoginThrottled, "%s from another peer outside the count", call.login)
	}
	require.Equal(t, []string{"10.0.0.1"}, throttledPeers(), "one row a minute while the count is full, whoever is refused")
	// The windows end: the count is full no longer, and the login goes through.
	clock.at = clock.at.Add(loginWindow)
	token, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.NoError(t, err)
	rows := recentRows(t, svc.repo, 20)
	assertNoPassword(t, rows, token, testPassword, "wrong password")
}

// SECURITY.md counts the throttle's keys as the code holds them, and says of a full count what the
// throttle's tests hold. Files alone: no server.
func TestSecurityPageCountsTheThrottle(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "SECURITY.md"))
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(raw), "- **The sign-in is throttled.** ")
	require.True(t, found, "SECURITY.md: the bullet of the sign-in's throttle")
	bullet, _, _ := strings.Cut(rest, "\n- ")
	bullet = strings.Join(strings.Fields(bullet), " ")
	_, after, found := strings.Cut(bullet, "The count holds ")
	require.True(t, found, "SECURITY.md: the count of the throttle's keys")
	said, _, _ := strings.Cut(after, " names and peers at most")
	counted, err := strconv.Atoi(strings.ReplaceAll(said, ",", ""))
	require.NoError(t, err, "SECURITY.md counts the throttle's keys with a number, not %q", said)
	require.Equal(t, throttleCap, counted, "SECURITY.md counts the throttle's keys as the code holds them")
	require.Contains(t, bullet, "it fails closed", "SECURITY.md says of the count that it fails closed")
}

func TestLoginSessionAndLogout(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	u := addUser(t, svc, "Alice")
	require.Equal(t, fixtureAlice, u.Login, "a login is stored in lowercase")
	require.Empty(t, u.PasswordHash)

	token, sess, err := svc.console.Login(ctx, "ALICE", testPassword, "10.0.0.1")
	require.NoError(t, err)
	require.Len(t, token, 43, "32 bytes, base64url")
	require.Equal(t, u.ID, sess.UserID)
	require.Equal(t, DefaultSessionTTL, sess.ExpiresAt.Sub(sess.CreatedAt).Round(time.Millisecond))
	require.Empty(t, sess.Hash)
	// The store holds the hash alone, and it is not what the cookie carries.
	stored, err := repo.GetSession(ctx, hashToken(token))
	require.NoError(t, err)
	require.Equal(t, sess.ID, stored.ID)
	require.NotEqual(t, token, stored.Hash)
	require.Len(t, stored.Hash, 64)

	// A live session is a token with the admin scope alone and no bundle restriction.
	tok, err := svc.console.SessionToken(ctx, token)
	require.NoError(t, err)
	require.Equal(t, []string{store.ScopeAdmin}, tok.Scopes)
	require.False(t, tok.HasScope(store.ScopeRead))
	require.True(t, tok.AllowsBundle("any-bundle"))
	require.Equal(t, sess.ID, tok.ID)
	require.Equal(t, "user:"+u.Login, tok.Name, "named by the login, in the one read of the session")
	me, err := svc.console.UserOfSession(ctx, token)
	require.NoError(t, err)
	require.Equal(t, fixtureAlice, me.Login)
	require.Empty(t, me.PasswordHash)
	require.Empty(t, me.DisabledAt)

	// A token nobody issued, an empty one and a padded one are unknown.
	_, err = svc.console.SessionToken(ctx, strings.Repeat("A", 43))
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.console.SessionToken(ctx, "")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.console.SessionToken(ctx, token+"=")
	require.ErrorIs(t, err, store.ErrNotFound)

	// The logout ends it; a second one finds nothing to end.
	require.NoError(t, svc.console.Logout(ctx, token))
	_, err = svc.console.SessionToken(ctx, token)
	require.ErrorIs(t, err, store.ErrNotFound)
	require.ErrorIs(t, svc.console.Logout(ctx, token), store.ErrNotFound)
	require.ErrorIs(t, svc.console.Logout(ctx, "never-issued"), store.ErrNotFound)

	// The rows: the logout, the login, the user — and the login's name alone.
	rows := recentRows(t, repo, 10)
	actions := make([]string, len(rows))
	for i, row := range rows {
		actions[i] = row.Action
		if row.Action == auditUserAdd {
			require.Equal(t, "cli:user", row.Actor)
		} else {
			require.Equal(t, "user:alice", row.Actor)
		}
	}
	require.Equal(t, []string{"session.logout", auditSessionLogin, auditUserAdd}, actions)
	assertNoPassword(t, rows, testPassword, token)

	// One user per name, however it is typed.
	_, err = svc.console.AddUser(ctx, "cli:user", "aLICE", testPassword)
	require.ErrorIs(t, err, store.ErrLoginTaken)
	_, _, err = svc.console.Login(ctx, fixtureAlice, testPassword, "")
	require.NoError(t, err, "a login without a peer counts its login alone")
}

// A session's token is named by the login of its user when the session carries
// one, and by the user's id when it does not: the absence of the property is
// the default.
func TestASessionsTokenIsNamedByTheLogin(t *testing.T) {
	made := &store.Session{ID: "s-1", UserID: "u-1", UserLogin: "alice", CreatedAt: time.Unix(1_800_000_000, 0)}
	before := &store.Session{ID: "s-2", UserID: "u-2"}
	for _, tc := range []struct {
		name string
		sess *store.Session
		want string
	}{
		{"a session that carries the login", made, "user:alice"},
		{"a session of before", before, "user:u-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tok := sessionToken(tc.sess)
			assert.Equal(t, tc.want, tok.Name)
			assert.Equal(t, []string{store.ScopeAdmin}, tok.Scopes, "the admin scope alone")
			assert.True(t, tok.AllowsBundle("kb"), "no bundle restriction")
			assert.Equal(t, tc.sess.ID, tok.ID, "held by the session")
		})
	}
}

// A write made under a session's token reads by the person in the three places
// a token's name goes: the audit row's actor, the holder of a claim that names
// none, and the `generated` stamp's `by`.
func TestAWriteFromTheConsoleReadsByTheLogin(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	addUser(t, svc, fixtureAlice)
	cookie, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.NoError(t, err)
	tok, err := svc.console.SessionToken(ctx, cookie)
	require.NoError(t, err)
	require.Equal(t, "user:alice", tok.Name, "the token of a session is named by the login of its user")

	// The audit row of a write: the token's name. The door — `admin:` — is
	// written before it by the admin API's handler, not here.
	const reviewed = "---\ntype: Note\ntitle: Reviewed\ndescription: d\ngenerated: { at: 2026-01-01T00:00:00Z }\nverified:\n  - { by: human:bob, at: 2026-02-01T00:00:00Z }\n---\n# Reviewed\n\nOld text.\n"
	_, _, err = svc.PutConcept(ctx, tok, "kb", "notes/reviewed", reviewed)
	require.NoError(t, err)
	var actors []string
	for _, row := range recentRows(t, repo, 10) {
		if row.Action == "concept.put" {
			actors = append(actors, row.Actor)
		}
	}
	assert.Equal(t, []string{"user:alice"}, actors, "a write from the console is audited as the token's name")

	// The holder of a claim that names none.
	task, err := svc.TaskCreate(ctx, tok, "kb", TaskInput{Title: "From the console"})
	require.NoError(t, err)
	claimed, err := svc.ClaimTask(ctx, tok, "kb", task.Path, "")
	require.NoError(t, err)
	assert.Equal(t, "user:alice", claimed.Holder, "held by the token's name")

	// The `generated` stamp of a generation capsa authors: the file names no
	// author of its own, so the stamp takes the token's name.
	v, _, err := svc.PutConcept(ctx, tok, "kb", "notes/reviewed", strings.Replace(reviewed, "Old text.", "New text.", 1))
	require.NoError(t, err)
	c, err := okf.ParseConcept("notes/reviewed", "", []byte(v.Content))
	require.NoError(t, err)
	require.NotNil(t, c.Generated)
	assert.Equal(t, "capsa/user:alice", c.Generated.By, "stamped by the token's name")
}

func TestLoginRefusalsAreAlikeAndTheirRows(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := context.Background()
	addUser(t, svc, fixtureAlice)
	addUser(t, svc, "bob") // a second admin: the last one who can sign in is never disabled
	// An unknown login, a wrong password and a disabled user answer the one error: which one is wrong is not told.
	_, _, err := svc.console.Login(ctx, "nobody", testPassword, "10.0.0.9")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.console.Login(ctx, fixtureAlice, "wrong password", "10.0.0.9")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.9")
	require.NoError(t, err, "three failures are not four")
	_, err = svc.console.SetUserDisabled(ctx, "cli:user", fixtureAlice, true)
	require.NoError(t, err)
	_, _, err = svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.9")
	require.ErrorIs(t, err, ErrBadLogin)
	rows := recentRows(t, svc.repo, 20)
	// Newest first: the disabled user, the one that opened, two failures.
	require.Equal(t, []string{"disabled", "", fixturePassword, fixturePassword}, reasonsOf(t, rows))
	// A refused row names a peer and its reason; a row of a login that is
	// known names its user, and an unknown login is named nowhere (a
	// password typed into the login's field must not reach the log). The
	// detail is jsonb: its text form is the server's, so the keys are asked
	// of the decoded row.
	var unknown string
	for _, row := range rows {
		if row.Action != auditSessionLogin {
			continue
		}
		var detail map[string]any
		require.NoError(t, json.Unmarshal(row.Detail, &detail))
		if _, refused := detail["reason"]; !refused {
			require.Equal(t, "user:alice", row.Actor)
			continue
		}
		require.Equal(t, "10.0.0.9", detail["peer"])
		if row.Actor == "" {
			unknown = string(row.Detail)
		} else {
			require.Equal(t, "user:alice", row.Actor)
		}
	}
	require.JSONEq(t, `{"peer":"10.0.0.9","reason":"password"}`, unknown)
	assertNoPassword(t, rows, testPassword, "wrong password", "nobody")
}

// newEnvAdminService is a service whose settings name login the first administrator: the account
// every hand's change is refused on.
func newEnvAdminService(t *testing.T, login string) *Service {
	t.Helper()
	repo := teststore.Store(t)
	svc := New(repo, nil, slog.New(slog.DiscardHandler), Config{EnvAdmin: login})
	return svc
}

// The start's assertion: the account the environment names is made, promoted, enabled, given the
// setting's password — and an account already as the settings say writes no row. The refusals write
// no row either.
func TestTheStartAssertsTheAdministratorTheEnvironmentNames(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()

	// A missing account is made: an admin with no bundle, its login stored in lowercase.
	require.NoError(t, svc.console.AssertEnvAdmin(ctx, " Root ", testPassword))
	users, err := svc.console.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, users, 1)
	require.Equal(t, "root", users[0].Login)
	require.Equal(t, RoleAdmin, users[0].Role)
	require.Empty(t, users[0].Bundles)
	rows := recentRows(t, repo, 10)
	require.Len(t, rows, 1)
	require.Equal(t, "user.add", rows[0].Action)
	require.Equal(t, envAdminActor, rows[0].Actor)
	assertNoPassword(t, rows, testPassword)

	// Asserted again, the unchanged account writes no row.
	n := len(recentRows(t, repo, 10))
	require.NoError(t, svc.console.AssertEnvAdmin(ctx, "root", testPassword))
	require.Len(t, recentRows(t, repo, 10), n, "an unchanged account writes no row")

	// The start also fixes a demoted, disabled account with a password of its own: three rows, in the
	// order the contract names them — the role, the enabling, the password. A second admin first, so
	// the last-admin rule keeps its hands off the demotion, and the demoted user holds a bundle.
	_, err = svc.CreateBundle(ctx, "cli:user", "ops", "", "")
	require.NoError(t, err)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "carol", "carol's own password", RoleUser, []string{"ops"})
	require.NoError(t, err)
	require.NoError(t, svc.console.SetUserRole(ctx, "cli:user", "carol", RoleAdmin))
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "root", []string{"ops"}))
	require.NoError(t, svc.console.SetUserRole(ctx, "cli:user", "root", RoleUser))
	_, err = svc.console.SetUserDisabled(ctx, "cli:user", "root", true)
	require.NoError(t, err)
	require.NoError(t, func() error {
		_, err := svc.console.SetUserPassword(ctx, "cli:user", "root", "carol's own password", false)
		return err
	}())
	n = len(recentRows(t, repo, 30))
	require.NoError(t, svc.console.AssertEnvAdmin(ctx, "root", testPassword))
	rows = recentRows(t, repo, 30)
	require.Len(t, rows, n+3)
	actions := make([]string, 0, 3)
	for _, row := range rows[:3] {
		actions = append(actions, row.Action)
		require.Equal(t, envAdminActor, row.Actor)
	}
	require.Equal(t, []string{"user.passwd", "user.enable", "user.role"}, actions, "newest first")
	assertNoPassword(t, rows, testPassword, "carol's own password")

	// The account is an enabled admin whose password is the setting's; carol stands beside it.
	_, _, err = svc.console.Login(ctx, "root", "carol's own password", "10.0.0.1")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.console.Login(ctx, "root", testPassword, "10.0.0.1")
	require.NoError(t, err)
	users, err = svc.console.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, users, 2)
	for _, u := range users {
		if u.Login == "root" {
			require.Equal(t, RoleAdmin, u.Role)
			require.Nil(t, u.DisabledAt)
		}
	}
}

// mine is reserved where an account is made, and the start's assertion makes one: CAPSA_ADMIN_LOGIN naming the
// alias, in any case, is refused with the reason capsa user add gives, and nothing is written. An account that
// stands under the name from before the reservation is the start's as any account is: not refused, not renamed.
func TestTheStartAssertsNoAccountUnderTheAlias(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()

	for _, login := range []string{"mine", " Mine ", "MINE"} {
		err := svc.console.AssertEnvAdmin(ctx, login, testPassword)
		require.ErrorIs(t, err, ErrBadLoginName, login)
		assert.Contains(t, err.Error(), "reserved", login)
		users, err := svc.console.ListUsers(ctx)
		require.NoError(t, err)
		assert.Empty(t, users, login, "no account is made")
		assert.Empty(t, recentRows(t, repo, 10), login, "nothing is written")
	}

	// An account that stands under the name already, as the settings say: the assertion writes no row, as for
	// any account, and the same row logs in.
	h, err := hashPassword(testPassword)
	require.NoError(t, err)
	made, err := repo.CreateUserAs(ctx, LoginMine, h, RoleAdmin, nil, nil)
	require.NoError(t, err)
	require.NoError(t, svc.console.AssertEnvAdmin(ctx, " Mine ", testPassword))
	assert.Empty(t, recentRows(t, repo, 10), "an account already as the settings say writes no row")
	_, _, err = svc.console.Login(ctx, "mine", testPassword, "10.0.0.1")
	require.NoError(t, err)
	u, err := repo.GetUserByLogin(ctx, LoginMine)
	require.NoError(t, err)
	assert.Equal(t, made.ID, u.ID, "the same row: not renamed, not made again")
}

// While the settings name the account, every hand's change is refused with ErrEnvAdmin and no row;
// the same calls succeed once the password is unset again.
func TestTheAdministratorTheEnvironmentNamesIsProtected(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	require.NoError(t, svc.console.AssertEnvAdmin(ctx, "root", testPassword))
	// A second admin stands beside it: the protection is not the last admin's rule.
	addUser(t, svc, "alice")

	protected := newEnvAdminService(t, "root")
	require.ErrorIs(t, func() error {
		_, err := protected.console.SetUserPassword(ctx, "cli:user", "ROOT", testPassword, false)
		return err
	}(), ErrEnvAdmin)
	require.ErrorIs(t, protected.console.SetUserRole(ctx, "cli:user", "root", RoleUser), ErrEnvAdmin)
	require.ErrorIs(t, protected.console.SetUserRole(ctx, "cli:user", "root", RoleAdmin), ErrEnvAdmin, "both directions")
	n, err := protected.console.SetUserDisabled(ctx, "cli:user", "root", true)
	require.ErrorIs(t, err, ErrEnvAdmin)
	require.Zero(t, n)
	n, err = protected.console.SetUserDisabled(ctx, "cli:user", "root", false)
	require.NoError(t, err, "enable is a no-op success")
	require.Zero(t, n)
	_, err = protected.console.AddUserAs(ctx, "cli:user", "root", testPassword, RoleAdmin, nil)
	require.ErrorIs(t, err, ErrEnvAdmin, "the login the settings name is not made again")
	require.ErrorIs(t, func() error {
		_, err := protected.console.SetUserPassword(ctx, "cli:user", "root", "another long password", false)
		return err
	}(), ErrEnvAdmin)
	// An unknown login is refused as it always was: the protection is read from the settings.
	require.ErrorIs(t, func() error {
		_, err := protected.console.SetUserPassword(ctx, "cli:user", "nobody", testPassword, false)
		return err
	}(), store.ErrNotFound)

	rows := recentRows(t, repo, 30)
	require.Len(t, rows, 2, "a refusal writes no row: the account's and the second admin's")
	assertNoPassword(t, rows, testPassword)

	// The same calls on an ordinary account stand beside the protected one: the refusal is the
	// login's, not the service's — alice is made and changed while the settings name root.
	addUser(t, protected, "alice")
	require.NoError(t, func() error {
		_, err := protected.console.SetUserPassword(ctx, "cli:user", "alice", "another long password", false)
		return err
	}())

	// With the password unset again, the account is an ordinary administrator: the password and the
	// role are the hand's again. A user of role user holds a bundle, so root is given one first.
	_, err = svc.CreateBundle(ctx, "cli:user", "ops", "", "")
	require.NoError(t, err)
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "root", []string{"ops"}))
	require.NoError(t, func() error {
		_, err := svc.console.SetUserPassword(ctx, "cli:user", "root", "another long password", false)
		return err
	}())
	require.NoError(t, svc.console.SetUserRole(ctx, "cli:user", "root", RoleUser))
}

func TestUsersFromTheCommandLine(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := context.Background()
	_, err := svc.console.AddUser(ctx, "cli:user", "al", "short")
	require.ErrorIs(t, err, ErrBadPassword)
	_, err = svc.console.AddUser(ctx, "cli:user", "bad login!", testPassword)
	require.ErrorIs(t, err, ErrBadLoginName)
	_, err = svc.console.AddUser(ctx, "cli:user", "", testPassword)
	require.ErrorIs(t, err, ErrBadLoginName)
	// mine is task_list's alias for the caller's own account: no account is made under it, in any case.
	for _, login := range []string{"mine", "Mine", "MINE"} {
		_, err = svc.console.AddUser(ctx, "cli:user", login, testPassword)
		require.ErrorIs(t, err, ErrBadLoginName, login)
		assert.Contains(t, err.Error(), "reserved", login)
	}
	addUser(t, svc, fixtureAlice)
	addUser(t, svc, "bob")
	users, err := svc.console.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, users, 2)
	require.Equal(t, fixtureAlice, users[0].Login)
	require.Equal(t, "bob", users[1].Login)
	for _, u := range users {
		require.Empty(t, u.PasswordHash)
	}

	// A new password: the old one is refused, the new one opens — and the session the old
	// one opened is ended with it.
	bobToken, _, err := svc.console.Login(ctx, "bob", testPassword, "10.0.0.1")
	require.NoError(t, err)
	_, err = svc.console.SetUserPassword(ctx, "cli:user", "bob", "short", false)
	require.ErrorIs(t, err, ErrBadPassword)
	n, err := svc.console.SetUserPassword(ctx, "cli:user", "bob", "another long password", false)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the session the old password opened")
	_, _, err = svc.console.Login(ctx, "bob", testPassword, "10.0.0.1")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.console.Login(ctx, "bob", "another long password", "10.0.0.1")
	require.NoError(t, err)
	_, err = svc.console.SessionToken(ctx, bobToken)
	require.ErrorIs(t, err, store.ErrNotFound, "a password changed ends the sessions it opened")

	// A disabled user: the sessions go in the same call, the login is
	// refused; enabled again, the new password opens.
	n, err = svc.console.SetUserDisabled(ctx, "cli:user", "bob", true)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the password change took the first")
	_, err = svc.console.SessionToken(ctx, bobToken)
	require.ErrorIs(t, err, store.ErrNotFound)
	_, _, err = svc.console.Login(ctx, "bob", "another long password", "10.0.0.1")
	require.ErrorIs(t, err, ErrBadLogin)
	n, err = svc.console.SetUserDisabled(ctx, "cli:user", "bob", true)
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = svc.console.SetUserDisabled(ctx, "cli:user", "bob", false)
	require.NoError(t, err)
	require.Zero(t, n)
	_, _, err = svc.console.Login(ctx, "bob", "another long password", "10.0.0.1")
	require.NoError(t, err)

	// An unknown login is not an error of the database.
	_, err = svc.console.SetUserPassword(ctx, "cli:user", "nobody", testPassword, false)
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.console.SetUserDisabled(ctx, "cli:user", "nobody", true)
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.console.SetUserPassword(ctx, "cli:user", "bad login!", testPassword, false)
	require.ErrorIs(t, err, ErrBadLoginName)

	rows := recentRows(t, svc.repo, 30)
	actions := make([]string, 0, len(rows))
	for _, row := range rows {
		actions = append(actions, row.Action)
		if row.Action != auditSessionLogin {
			require.Equal(t, "cli:user", row.Actor)
		}
	}
	// Newest first.
	require.Equal(t, []string{
		auditSessionLogin, "user.enable", auditSessionLogin,
		"session.delete", "user.disable", auditSessionLogin,
		auditSessionLogin, "user.passwd", auditSessionLogin,
		auditUserAdd, auditUserAdd,
	}, actions)
	assertNoPassword(t, rows, testPassword, "another long password", bobToken)
}

// A user's disabling refuses the last admin who can sign in: the store's refusal reaches the door as
// store.ErrLastAdmin, writes no row and leaves the sessions standing — the count is the store's, not the
// service's. A disabled admin does not count: with one enabled and one disabled, the enabled one is refused; with
// two enabled, the first may go and her sessions go with her.
func TestAUsersDisablingRefusesTheLastAdminWhoCanSignIn(t *testing.T) {
	for _, c := range []struct {
		name    string
		enabled []string // the admins whose door is open
		closed  []string // the admins whose door is closed already
		login   string   // the door the call asks to close
		refused bool
		able    []string // the admins who can sign in at the end, in login order
	}{
		{
			name: "the only admin is not disabled", enabled: []string{fixtureAlice}, login: fixtureAlice,
			refused: true, able: []string{fixtureAlice},
		},
		{
			name: "a disabled admin does not count: the enabled one is not disabled", enabled: []string{fixtureAlice}, closed: []string{"bob"},
			login: fixtureAlice, refused: true, able: []string{fixtureAlice},
		},
		{
			name: "two enabled: the first may go", enabled: []string{fixtureAlice, "bob"}, login: fixtureAlice,
			able: []string{"bob"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc, _ := newService(t, nil)
			ctx := context.Background()
			for _, login := range c.enabled {
				addUser(t, svc, login)
			}
			for _, login := range c.closed {
				addUser(t, svc, login)
				_, err := svc.console.SetUserDisabled(ctx, "cli:user", login, true)
				require.NoError(t, err)
			}
			token, _, err := svc.console.Login(ctx, c.login, testPassword, "10.0.0.1")
			require.NoError(t, err)
			before := len(recentRows(t, svc.repo, 50))

			n, refused := svc.console.SetUserDisabled(ctx, "cli:user", c.login, true)
			_, admitted := svc.console.SessionToken(ctx, token)
			users, err := svc.console.ListUsers(ctx)
			require.NoError(t, err)
			able := []string{}
			for _, u := range users {
				if u.Role == store.RoleAdmin && u.DisabledAt == nil {
					able = append(able, u.Login)
				}
			}
			assert.Equal(t, c.able, able, "the admins who can sign in at the end")

			if !c.refused {
				require.NoError(t, refused)
				assert.Equal(t, 1, n, "her one session went")
				assert.ErrorIs(t, admitted, store.ErrNotFound, "the session ended")
				return
			}
			assert.ErrorIs(t, refused, store.ErrLastAdmin)
			assert.Zero(t, n, "no session went")
			assert.NoError(t, admitted, "a refused disabling ends no session")
			assert.Equal(t, before, len(recentRows(t, svc.repo, 50)), "a refused write writes no row")
		})
	}
}

// A password changed ends every session of the user — two of theirs, and the session of another user
// stands — unless it is kept, as `--keep-sessions` keeps it for a rotation by a script. A change that is
// refused ends none, and the one row of a change carries the count and the flag: never a password.
func TestAPasswordChangedEndsTheUsersSessions(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	alice := addUser(t, svc, fixtureAlice)
	addUser(t, svc, "bob")
	signIn := func(login string) string {
		token, _, err := svc.console.Login(ctx, login, testPassword, "10.0.0.1")
		require.NoError(t, err)
		return token
	}
	admitted := func(token string) bool {
		_, err := svc.console.SessionToken(ctx, token)
		return err == nil
	}
	one, two, bobs := signIn(fixtureAlice), signIn(fixtureAlice), signIn("bob")
	const second, third = "a second long password", "a third long password"

	// A refused change ends none: the bounds, a login outside the grammar, an unknown login.
	for _, refused := range []struct{ login, password string }{
		{fixtureAlice, "short"}, {"bad login!", testPassword}, {"nobody", testPassword},
	} {
		_, err := svc.console.SetUserPassword(ctx, "cli:user", refused.login, refused.password, false)
		require.Error(t, err)
	}
	rows := recentRows(t, repo, 10)
	changes := rowsOfAction(rows, "user.passwd")
	require.Empty(t, changes, "a refused change writes no row")

	// Kept: every session stands, and the count is zero.
	n, err := svc.console.SetUserPassword(ctx, "cli:user", fixtureAlice, second, true)
	require.NoError(t, err)
	require.Zero(t, n)
	for _, token := range []string{one, two, bobs} {
		require.True(t, admitted(token), "a kept session is admitted")
	}

	// The default: the user's two sessions go, another user's stands, and the password changed.
	n, err = svc.console.SetUserPassword(ctx, "cli:user", fixtureAlice, third, false)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	assert.False(t, admitted(one))
	assert.False(t, admitted(two))
	assert.True(t, admitted(bobs), "another user's session stands")
	_, _, err = svc.console.Login(ctx, fixtureAlice, second, "10.0.0.1")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.console.Login(ctx, fixtureAlice, third, "10.0.0.1")
	require.NoError(t, err)

	// The two rows, newest first: the actor, the user by its id, the count and the flag.
	rows = recentRows(t, repo, 10)
	changes = rowsOfAction(rows, "user.passwd")
	require.Len(t, changes, 2)
	assert.JSONEq(t, `{"keep_sessions":false,"sessions_ended":2}`, string(changes[0].Detail))
	assert.JSONEq(t, `{"keep_sessions":true,"sessions_ended":0}`, string(changes[1].Detail))
	for _, row := range changes {
		assert.Equal(t, "cli:user", row.Actor)
		assert.Equal(t, alice.ID, row.Path)
	}
	assertNoPassword(t, rows, testPassword, second, third, one, two, bobs)
}

// rowsOfAction keeps the rows of one action, in their order.
func rowsOfAction(rows []store.AuditEntry, action string) []store.AuditEntry {
	kept := make([]store.AuditEntry, 0, len(rows))
	for _, row := range rows {
		if row.Action == action {
			kept = append(kept, row)
		}
	}
	return kept
}

func TestExpireSessionsByTheJanitor(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	u := addUser(t, svc, fixtureAlice)
	token, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "")
	require.NoError(t, err)
	// A session that ended before it was made: on the server's clock, it
	// has run out the moment the next request reads it — no sleep.
	_, err = repo.CreateSession(ctx, u.ID, hashToken("ran-out"), -time.Second, nil)
	require.NoError(t, err)
	n, err := svc.console.ExpireSessions(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = svc.console.ExpireSessions(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
	// The live one stands.
	_, err = svc.console.SessionToken(ctx, token)
	require.NoError(t, err)
}

// The console's sign-in against SECURITY.md: every claim of its paragraph with the test that
// proves it. A property of the code's shape is pinned on the syntax tree; no timing is measured.

// traced is a node of a function's syntax tree with its ancestors, the node's
// parent last.
type traced struct {
	node ast.Node
	line []ast.Node
}

// ancestry walks a function and records every node under it with its line.
type ancestry struct {
	nodes []traced
	line  []ast.Node
}

func (a *ancestry) Visit(n ast.Node) ast.Visitor {
	if n == nil {
		a.line = a.line[:len(a.line)-1]
		return nil
	}
	a.nodes = append(a.nodes, traced{n, append(a.line[:0:0], a.line...)})
	a.line = append(a.line, n)
	return a
}

// tracedFunc parses file — a non-test file of this package — and answers its
// function name with every node under it.
func tracedFunc(t *testing.T, file, name string) []traced {
	t.Helper()
	parsed, err := parser.ParseFile(gotoken.NewFileSet(), file, nil, 0)
	require.NoError(t, err)
	var fn *ast.FuncDecl
	for _, d := range parsed.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == name {
			fn = f
		}
	}
	require.NotNil(t, fn, "%s has no function %s", file, name)
	a := &ancestry{}
	ast.Walk(a, fn)
	return a.nodes
}

// parent answers the node's parent.
func (tr traced) parent() ast.Node { return tr.line[len(tr.line)-1] }

// exprText is an expression as it was written.
func exprText(e ast.Node) string {
	var b bytes.Buffer
	_ = printer.Fprint(&b, gotoken.NewFileSet(), e)
	return b.String()
}

// The known answers of PBKDF2-HMAC-SHA-256 are RFC 7914's, section 11 (read 2026-12-06), made by
// another implementation: c = 1 checks the PRF and the padding, c = 80,000 the chain of the iterations.
// The parameters are what `capsa user add` stores: OWASP's count for PBKDF2-HMAC-SHA-256, 600,000 (its
// Password Storage Cheat Sheet, read 2026-12-06), a random salt of 16 bytes and a key of 32.
func TestThePasswordHashIsPBKDF2HMACSHA256(t *testing.T) {
	known := []struct {
		password string
		salt     []byte
		iter     int
		block1   string // the vector's first block: a key of 32 bytes is that alone
	}{
		{"passwd", []byte("salt"), 1, "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc"},
		{"Password", []byte("NaCl"), 80_000, "4ddcd8f60b98be21830cee5ef22701f9641a4418d04c0414aeff08876b34ab56"},
	}
	for _, k := range known {
		block, err := hex.DecodeString(k.block1)
		require.NoError(t, err)
		want := "pbkdf2-sha256$" + strconv.Itoa(k.iter) + "$" +
			base64.RawURLEncoding.EncodeToString(k.salt) + "$" + base64.RawURLEncoding.EncodeToString(block)
		stored, err := pbkdf2Encoded(k.password, k.salt, k.iter)
		require.NoError(t, err)
		require.Equal(t, want, stored, "RFC 7914, section 11: %q", k.password)
		require.True(t, verifyPassword(stored, k.password), "verified by the same function")
		require.False(t, verifyPassword(stored, k.password+"x"))
	}

	// The salt is random: one password never makes one string twice, and
	// neither carries the password.
	first, err := hashPassword(testPassword)
	require.NoError(t, err)
	second, err := hashPassword(testPassword)
	require.NoError(t, err)
	for _, h := range []string{first, second} {
		parts := strings.Split(h, "$")
		require.Equal(t, []string{"pbkdf2-sha256", strconv.Itoa(passwordIterations)}, parts[:2],
			"the count the tests run under; the production one is TestThePasswordCountIsTheProductionOne's")
		salt, err := base64.RawURLEncoding.DecodeString(parts[2])
		require.NoError(t, err)
		key, err := base64.RawURLEncoding.DecodeString(parts[3])
		require.NoError(t, err)
		require.Len(t, salt, saltBytes)
		require.Len(t, key, keyBytes)
		require.True(t, verifyPassword(h, testPassword))
		require.NotContains(t, h, testPassword)
	}
	require.NotEqual(t, first, second)
	require.NotEqual(t, strings.Split(first, "$")[2], strings.Split(second, "$")[2])
}

// The key derived from the password and the key that was stored are touched by nothing but
// crypto/subtle.ConstantTimeCompare — no `==` of Go's, no bytes.Equal, no return, no log call — and
// the count read from the stored string is bounded. This pins that it is the one comparison.
func TestThePasswordsKeyIsComparedInConstantTime(t *testing.T) {
	const compare = "subtle.ConstantTimeCompare"
	nodes := tracedFunc(t, "password.go", "verifyPassword")
	comparisons := 0
	for _, tr := range nodes {
		ident, ok := tr.node.(*ast.Ident)
		if !ok || (ident.Name != fixtureKey && ident.Name != "want") {
			continue
		}
		switch p := tr.parent().(type) {
		case *ast.AssignStmt: // its own declaration
			require.Equal(t, gotoken.DEFINE, p.Tok, "%s", ident.Name)
		case *ast.CallExpr:
			switch exprText(p.Fun) {
			case "len": // how long what was stored is: no byte of it
			case compare:
				comparisons++
			default:
				t.Fatalf("%s reaches %s", ident.Name, exprText(p))
			}
		default:
			t.Fatalf("%s is used by %s", ident.Name, exprText(tr.parent()))
		}
	}
	require.Equal(t, 2, comparisons, "the derived key and the stored one, in one comparison")
	for _, tr := range nodes {
		call, ok := tr.node.(*ast.CallExpr)
		if !ok || exprText(call.Fun) != compare {
			continue
		}
		cmp := tr.parent()
		require.Len(t, call.Args, 2)
		expr, ok := cmp.(*ast.BinaryExpr)
		require.True(t, ok, "compared: %s", exprText(cmp))
		require.Equal(t, gotoken.EQL, expr.Op, "ConstantTimeCompare answers 1 for equal")
		_, lit := expr.Y.(*ast.BasicLit)
		require.True(t, lit && expr.X == call, "%s", exprText(expr))
	}
}

// hashOf is what `capsa user add` stores for a password.
func hashOf(t *testing.T, password string) string {
	t.Helper()
	h, err := hashPassword(password)
	require.NoError(t, err)
	return h
}

// A password is verified against the user's hash or against the dummy's, and against nothing else.
// The dummy is a hash of the same scheme, count and lengths as a real one, so a login that does not
// exist costs the same work as a wrong password — by construction, since no timing is measured.
func TestAnUnknownLoginCostsTheSameWork(t *testing.T) {
	dummy, made := dummyHash(), hashOf(t, testPassword)
	d, m := strings.Split(dummy, "$"), strings.Split(made, "$")
	require.Equal(t, m[:2], d[:2], "the scheme and the count")
	require.Equal(t, []int{22, 43}, []int{len(d[2]), len(d[3])}, "a salt of 16 bytes and a key of 32")
	require.NotEqual(t, m[2], d[2], "another salt")
	require.True(t, verifyPassword(dummy, ""), "a well-formed hash of the scheme: the work is done, not skipped")

	var against []string
	for _, tr := range tracedFunc(t, "users.go", "Login") {
		if call, ok := tr.node.(*ast.CallExpr); ok && exprText(call.Fun) == "verifyPassword" {
			against = append(against, exprText(call.Args[0]))
		}
	}
	require.Equal(t, []string{"dummyHash()", "u.PasswordHash"}, against)
}

// No log call of the login's files takes a password, a hash or a token: not
// as an argument, not as the attribute of one.
func TestNoLogCallNamesThePasswordOrAToken(t *testing.T) {
	parsed := make([]*ast.File, 0, 4)
	for _, file := range []string{"users.go", "password.go", "login_throttle.go", "session.go"} {
		f, err := parser.ParseFile(gotoken.NewFileSet(), file, nil, 0)
		require.NoError(t, err)
		parsed = append(parsed, f)
	}
	var logs int
	for _, f := range parsed {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch fn.Sel.Name {
			case "Warn", "Info", "Error", "Debug": // a logger's
			default:
				return true
			}
			logs++
			for _, arg := range call.Args {
				text := exprText(arg)
				for _, word := range []string{"assword", "oken", "ash"} {
					if strings.Contains(text, word) {
						t.Errorf("a log call takes %q: %s", text, exprText(call))
					}
				}
			}
			return true
		})
	}
	require.Positive(t, logs, "the capture met the calls: %d", logs)
}

// A session is absolute: no use moves its end, and `last_seen_at` is written by nothing. Its key in
// the store is the SHA-256 of what the cookie carries (the vector of FIPS 180-2, made by another
// implementation too on 2026-12-06), and two sign-ins are two sessions: no token is issued twice.
func TestASessionIsAbsoluteAndItsHashIsSHA256(t *testing.T) {
	require.Equal(t, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", hashToken("abc"),
		"the vector of FIPS 180-2 for abc")
	svc, repo := newService(t, nil)
	ctx := context.Background()
	addUser(t, svc, fixtureAlice)
	token, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.NoError(t, err)
	before, err := repo.GetSession(ctx, hashToken(token))
	require.NoError(t, err)
	require.Equal(t, hashToken(token), before.Hash, "the store holds the SHA-256 of the token")
	require.Len(t, before.Hash, 64)
	for range 3 {
		_, err = svc.console.SessionToken(ctx, token)
		require.NoError(t, err)
		_, err = svc.console.UserOfSession(ctx, token)
		require.NoError(t, err)
	}
	after, err := repo.GetSession(ctx, hashToken(token))
	require.NoError(t, err)
	require.Equal(t, before.ExpiresAt, after.ExpiresAt, "not renewed by use")
	require.Equal(t, DefaultSessionTTL, after.ExpiresAt.Sub(after.CreatedAt).Round(time.Millisecond))
	require.Nil(t, after.LastSeenAt)

	other, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.NoError(t, err)
	require.NotEqual(t, token, other, "another sign-in, another token")
	require.NoError(t, svc.console.Logout(ctx, token))
	_, err = svc.console.SessionToken(ctx, other)
	require.NoError(t, err, "one session ends alone")
}

// The throttle's count is in the memory of the one process: two processes on one database count
// apart, each as strictly — a deployment of replicas has no shared count. And a login that does
// not exist is a key of its own: its failures refuse it from every peer, as a real one's do.
func TestTheThrottleIsOneProcessesState(t *testing.T) {
	ctx := context.Background()
	repo := teststore.Store(t)
	quiet := slog.New(slog.DiscardHandler)
	a, b := New(repo, nil, quiet, Config{}), New(repo, nil, quiet, Config{})
	addUser(t, a, fixtureAlice)
	for range loginFailures {
		_, _, err := a.console.Login(ctx, "nobody", "wrong password", "10.0.0.1")
		require.ErrorIs(t, err, ErrBadLogin)
	}
	_, _, err := a.console.Login(ctx, "nobody", "wrong password", "10.0.0.2")
	require.ErrorIs(t, err, ErrLoginThrottled, "its own key, from another peer")
	_, _, err = a.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.2")
	require.NoError(t, err, "another login, another peer: not refused")
	for range loginFailures {
		_, _, err = a.console.Login(ctx, fixtureAlice, "wrong password", "10.0.0.3")
		require.ErrorIs(t, err, ErrBadLogin)
	}
	_, _, err = a.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.4")
	require.ErrorIs(t, err, ErrLoginThrottled, "its key: from another peer, with the right password")
	_, _, err = b.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.4")
	require.NoError(t, err, "the other process counts from zero")
}

// closedStore is the store of a database that is closed: every question fails.
func closedStore(t *testing.T) store.Store {
	t.Helper()
	st, db, _ := teststore.StoreOnDB(t)
	require.NoError(t, db.Close())
	return st
}

// No log line and no error of the service carries the password, the password typed into the
// login's field or the session's token — on the paths that log and on those that answer an error.
// The capture is proven to see the lines: it must hold the one the audit row's failure writes.
func TestNoLogLineOfTheServiceCarriesASecret(t *testing.T) {
	var logs bytes.Buffer
	svc, _, db := faultService(t)
	svc.console.logger = slog.New(slog.NewTextHandler(&logs, nil))
	ctx := context.Background()
	addUser(t, svc, fixtureAlice)
	// The audit row of a refused login cannot be written: the failure is logged.
	refuseAuditWhen(t, db, `NEW.action = 'session.login' AND NEW.detail->>'reason' IS NOT NULL`)
	_, _, err := svc.console.Login(ctx, fixtureAlice, testPassword+"-typed-wrong", "10.0.0.1")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.console.Login(ctx, "a-password-typed-as-login", "wrong password", "10.0.0.1")
	require.ErrorIs(t, err, ErrBadLogin)
	require.Contains(t, logs.String(), "the audit row of a refused login", "the capture sees the lines")
	allowAudit(t, db)
	for range loginFailures - 2 {
		_, _, err = svc.console.Login(ctx, fixtureAlice, "wrong password", "10.0.0.1")
		require.ErrorIs(t, err, ErrBadLogin)
	}
	_, _, err = svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.ErrorIs(t, err, ErrLoginThrottled)

	// A store that fails: the errors answer, and none of them names a secret.
	dead := New(closedStore(t), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	token, _, err := svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.9")
	require.NoError(t, err)
	_, _, loginErr := dead.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	_, sessionErr := dead.console.SessionToken(ctx, token)
	_, meErr := dead.console.UserOfSession(ctx, token)
	for _, err := range []error{loginErr, sessionErr, meErr, dead.console.Logout(ctx, token)} {
		require.Error(t, err)
		assertClean(t, "error: "+err.Error(), testPassword, token, hashToken(token), "wrong password")
	}
	assertClean(t, logs.String(), testPassword, token, hashToken(token), "wrong password", "a-password-typed-as-login")
}

// assertClean fails when text carries any of the secrets.
func assertClean(t *testing.T, text string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		require.NotContains(t, text, secret)
	}
}

// A console user's role and the bundles they are given, through the service: each refusal is one error and comes
// before anything is written — a role outside the two, a slug that is no bundle, a user left with no bundle,
// the last admin demoted —; the audit rows are `user.add`, `user.role` and `user.bundles`, with identifiers
// alone; the grants are read at each request of a live session; and a user whose last bundle is deleted is
// closed out, the login naming the cause and the throttle counting nothing.
func TestAUsersRoleAndBundlesAreGivenAndRefused(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	ops, err := svc.CreateBundle(ctx, "cli:user", "ops", "", "")
	require.NoError(t, err)
	beta, err := svc.CreateBundle(ctx, "cli:user", "beta", "", "")
	require.NoError(t, err)
	addUser(t, svc, fixtureAlice)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "carol", testPassword, RoleAdmin, []string{"beta"})
	require.NoError(t, err)

	// Refused before anything is written: a role outside the two, a slug that is no bundle, a user
	// given none.
	_, err = svc.console.AddUserAs(ctx, "cli:user", "bob", testPassword, "owner", []string{"ops"})
	require.ErrorIs(t, err, ErrBadRole)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "bob", testPassword, RoleUser, []string{"ops", "ghost"})
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "bob", testPassword, RoleUser, nil)
	require.ErrorIs(t, err, store.ErrUserNoBundle)
	users, err := svc.console.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, users, 2, "nothing was written")

	// Made a user over two bundles: the session is a token with read and write over them, and no admin.
	bob, err := svc.console.AddUserAs(ctx, "cli:user", "bob", testPassword, RoleUser, []string{" beta ", "ops"})
	require.NoError(t, err)
	assert.Equal(t, RoleUser, bob.Role)
	require.Len(t, bob.Bundles, 2)
	assert.Equal(t, []string{"beta", "ops"}, []string{bob.Bundles[0].Slug, bob.Bundles[1].Slug})
	token, _, err := svc.console.Login(ctx, "bob", testPassword, "10.0.0.1")
	require.NoError(t, err)
	tok, err := svc.console.SessionToken(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, []string{store.ScopeRead, store.ScopeWrite}, tok.Scopes)
	assert.False(t, tok.AllBundles)
	assert.ElementsMatch(t, []string{ops.ID, beta.ID}, tok.BundleIDs)
	assert.Equal(t, "user:bob", tok.Name)

	// The same three refusals on a user who stands, and the fourth: the last admin. Alice holds a
	// bundle, so what refuses her is the admin count, not an empty grant.
	rowsOf := func(action string) []store.AuditEntry {
		var out []store.AuditEntry
		for _, row := range recentRows(t, repo, 100) {
			if row.Action == action {
				out = append(out, row)
			}
		}
		return out
	}
	require.ErrorIs(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", nil), store.ErrUserNoBundle)
	require.ErrorIs(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ghost"}), ErrNoBundle)
	require.ErrorIs(t, svc.console.SetUserRole(ctx, "cli:user", "bob", "owner"), ErrBadRole)
	require.ErrorIs(t, svc.console.SetUserRole(ctx, "cli:user", "nobody", RoleUser), store.ErrNotFound)
	require.ErrorIs(t, svc.console.SetUserBundles(ctx, "cli:user", "nobody", nil), store.ErrNotFound)
	require.ErrorIs(t, svc.console.SetUserRole(ctx, "cli:user", "alice", RoleUser), store.ErrUserNoBundle)
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "alice", []string{"ops"}))
	// Carol, an admin holding a bundle, is made a user — she is not the last: one row, with identifiers
	// alone — and a role already the user's writes nothing.
	roleRows := len(rowsOf("user.role"))
	require.NoError(t, svc.console.SetUserRole(ctx, "cli:user", "carol", RoleUser))
	require.NoError(t, svc.console.SetUserRole(ctx, "cli:user", "carol", RoleUser))
	rows := rowsOf("user.role")
	require.Len(t, rows, roleRows+1)
	assert.Equal(t, "cli:user", rows[0].Actor)
	assert.JSONEq(t, `{"login":"carol","role":"user"}`, string(rows[0].Detail))

	// Alice holds a bundle, so what refuses her is the admin count: she is the last, and the refusal
	// writes no row.
	roleRows = len(rowsOf("user.role"))
	require.ErrorIs(t, svc.console.SetUserRole(ctx, "cli:user", "alice", RoleUser), store.ErrLastAdmin)
	require.Equal(t, roleRows, len(rowsOf("user.role")), "a refused write writes no row")

	// The grants are read at each request of the live session: taken, then given again — no new login.
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops"}))
	tok, err = svc.console.SessionToken(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, []string{ops.ID}, tok.BundleIDs)
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"beta"}))
	tok, err = svc.console.SessionToken(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, []string{beta.ID}, tok.BundleIDs)

	// The last bundle deleted: the live session is closed, the login names the cause, and the password
	// was right — five refusals spend none of the throttle's failures.
	require.NoError(t, svc.DeleteBundle(ctx, "cli:user", "beta"))
	_, err = svc.console.SessionToken(ctx, token)
	require.ErrorIs(t, err, store.ErrUserDisabled)
	throttled(t, svc)
	for i := 1; i <= 5; i++ {
		_, _, err = svc.console.Login(ctx, "bob", testPassword, "10.0.0.1")
		require.ErrorIs(t, err, store.ErrUserNoBundle, "refusal %d", i)
	}
	_, _, err = svc.console.Login(ctx, fixtureAlice, testPassword, "10.0.0.1")
	require.NoError(t, err, "the refusals counted nothing")

	// The rows carry identifiers and the grants, never a password.
	added := rowsOf(auditUserAdd)
	require.Len(t, added, 3)
	assert.JSONEq(t, `{"login":"bob","role":"user","bundles":["beta:write","ops:write"]}`, string(added[0].Detail))
	grants := rowsOf("user.bundles")
	require.NotEmpty(t, grants)
	assert.JSONEq(t, `{"login":"bob","bundles":["beta:write"]}`, string(grants[0].Detail))
	for _, row := range append(added, append(grants, rowsOf("user.role")...)...) {
		assert.Equal(t, "cli:user", row.Actor)
	}
	assertNoPassword(t, recentRows(t, repo, 100), testPassword, token)
}

// A member's level is given, moved and audited through the service: a bare slug is at write, a level outside the
// three is ErrBadLevel before the store is asked, the same bases at the same levels write no row, and the row
// of a change names the user by id with the bases and their levels — identifiers alone, never a text.
func TestALevelIsGivenMovedAndAudited(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	for _, slug := range []string{"ops", "docs"} {
		_, err := svc.CreateBundle(ctx, "cli:user", slug, "", "")
		require.NoError(t, err)
	}
	bob, err := svc.console.AddUserAs(ctx, "cli:user", "bob", testPassword, RoleUser, []string{"ops", "docs:read"})
	require.NoError(t, err)
	grants, err := svc.console.UserGrants(ctx, "bob")
	require.NoError(t, err)
	assert.Equal(t, []Grant{{Slug: "docs", Level: LevelRead}, {Slug: "ops", Level: LevelWrite}}, grants, "in slug order; a bare slug is at write")

	const auditBundles = "user.bundles"
	rows := func() int {
		n := 0
		for _, row := range recentRows(t, repo, 100) {
			if row.Action == auditBundles {
				n++
			}
		}
		return n
	}
	// A level outside the three is refused before anything is written — by a change and by a make.
	require.ErrorIs(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"docs", "ops:root"}), ErrBadLevel)
	require.ErrorIs(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops:READ"}), ErrBadLevel, "a level is lowercase")
	_, err = svc.console.AddUserAs(ctx, "cli:user", "carol", testPassword, RoleUser, []string{"ops:root"})
	require.ErrorIs(t, err, ErrBadLevel)
	_, err = parseGrants([]string{"ops:root"})
	require.ErrorIs(t, err, ErrBadLevel)
	before := rows()

	// The same bases at the same levels again: nothing moves, no row.
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops", "docs:read"}))
	assert.Equal(t, before, rows(), "the same list again writes no row")

	// A level moved writes one row: the user by id, the bases with their levels, and no text.
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops:owner", "docs:read"}))
	assert.Equal(t, before+1, rows(), "one row for the level that moved")
	all := recentRows(t, repo, 100) // newest first
	var last *store.AuditEntry
	for i := range all {
		if all[i].Action == auditBundles {
			last = &all[i]
			break
		}
	}
	require.NotNil(t, last)
	assert.Equal(t, "cli:user", last.Actor)
	assert.Equal(t, bob.ID, last.Path, "the row names the user by id")
	assert.JSONEq(t, `{"login":"bob","bundles":["docs:read","ops:owner"]}`, string(last.Detail))
	grants, err = svc.console.UserGrants(ctx, "bob")
	require.NoError(t, err)
	assert.Equal(t, []Grant{{Slug: "docs", Level: LevelRead}, {Slug: "ops", Level: LevelOwner}}, grants)
}

// A grant names the tool groups a member may use on its base. A command gives them as the third field of a
// grant, and they are printed so; the service stores them, the session's token carries them and the door —
// HoldsGroup — holds them to a route's group. A group outside the five is refused before anything is written.
func TestAGrantNamesItsToolGroups(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	for _, slug := range []string{"ops", "docs"} {
		_, err := svc.CreateBundle(ctx, "cli:user", slug, "", "")
		require.NoError(t, err)
	}

	// As a command gives them: a bare slug and slug:level name every group — nil, printed without them;
	// slug:level:groups names some, in the catalog's order whatever order the command gave them in.
	grants, err := parseGrants([]string{"ops", "docs:read:lint,tasks", "art:write:tasks,lint,lint"})
	require.NoError(t, err)
	assert.Equal(t, []Grant{
		{Slug: "ops", Level: LevelWrite},
		{Slug: "docs", Level: LevelRead, Groups: []string{"tasks", "lint"}},
		{Slug: "art", Level: LevelWrite, Groups: []string{"tasks", "lint"}},
	}, grants)
	assert.Equal(t, "ops:write", grants[0].String())
	assert.Equal(t, "docs:read:tasks,lint", grants[1].String())
	_, err = parseGrants([]string{"ops:write:skills"})
	require.ErrorIs(t, err, ErrBadToolGroup)

	// Stored by a make, and by the list that replaces it; refused before anything is written.
	_, err = svc.console.AddUserAs(ctx, "cli:user", "carol", testPassword, RoleUser, []string{"ops:write:skills"})
	require.ErrorIs(t, err, ErrBadToolGroup)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "bob", testPassword, RoleUser, []string{"ops:write:tasks,lint", "docs:read"})
	require.NoError(t, err)
	grants, err = svc.console.UserGrants(ctx, "bob")
	require.NoError(t, err)
	assert.Equal(t, []Grant{{Slug: "docs", Level: LevelRead}, {Slug: "ops", Level: LevelWrite, Groups: []string{"tasks", "lint"}}}, grants)
	require.ErrorIs(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops:write:skills"}), ErrBadToolGroup)

	// The audit row carries them, with the level: identifiers alone, in slug order.
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops:write:tasks", "docs:read:tasks"}))
	all := recentRows(t, repo, 100) // newest first
	var last *store.AuditEntry
	for i := range all {
		if all[i].Action == "user.bundles" {
			last = &all[i]
			break
		}
	}
	require.NotNil(t, last)
	assert.JSONEq(t, `{"login":"bob","bundles":["docs:read:tasks","ops:write:tasks"]}`, string(last.Detail))

	// The session's token carries them: the grant's on a route naming its base; every group where the grant
	// names none; on a route naming none, what the grants share — a grant that names none gives every group
	// and takes nothing from the answer, and where every grant names none, every group.
	token, _, err := svc.console.Login(ctx, "bob", testPassword, "127.0.0.1:4000")
	require.NoError(t, err)
	on, _, err := svc.console.SessionOn(ctx, token, "ops")
	require.NoError(t, err)
	assert.Equal(t, []string{"tasks"}, on.ToolGroups)
	assert.True(t, svc.console.HoldsGroup(on, "tasks"))
	assert.False(t, svc.console.HoldsGroup(on, "lint"), "the grant leaves lint out")
	assert.True(t, svc.console.HoldsGroup(on, "memory"), "memory is never refused")
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops:write:tasks", "docs:read"}))
	on, _, err = svc.console.SessionOn(ctx, token, "docs")
	require.NoError(t, err)
	assert.Nil(t, on.ToolGroups, "a grant that names no group has every group")
	assert.True(t, svc.console.HoldsGroup(on, "lint"))
	anywhere, _, err := svc.console.SessionOn(ctx, token, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"tasks"}, anywhere.ToolGroups, "a grant that names none takes nothing from what the others share")
	assert.False(t, svc.console.HoldsGroup(anywhere, "lint"), "and opens no group a grant in view withholds")
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops:write", "docs:read"}))
	anywhere, _, err = svc.console.SessionOn(ctx, token, "")
	require.NoError(t, err)
	assert.Nil(t, anywhere.ToolGroups, "where every grant names none, every group")
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "bob", []string{"ops:write:tasks,lint", "docs:write:lint,tasks"}))
	anywhere, _, err = svc.console.SessionOn(ctx, token, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"tasks", "lint"}, anywhere.ToolGroups, "what the grants share")

	// The same door for a token's own groups: met with the installation's, and memory never refused.
	lean := &store.Token{ToolGroups: []string{"lint"}}
	assert.False(t, svc.console.HoldsGroup(lean, "tasks"))
	assert.True(t, svc.console.HoldsGroup(lean, "lint"))
	assert.True(t, svc.console.HoldsGroup(lean, "core"), "a list that holds memory holds core")
	narrowed := &store.Token{ToolGroups: []string{"core"}}
	assert.True(t, svc.console.HoldsGroup(narrowed, "memory"), "memory is never refused to a token")
	assert.False(t, svc.console.HoldsGroup(narrowed, "lint"))

	// An administrator's session: every group.
	_, err = svc.console.AddUser(ctx, "cli:user", "root", testPassword)
	require.NoError(t, err)
	admin, _, err := svc.console.Login(ctx, "root", testPassword, "127.0.0.1:4000")
	require.NoError(t, err)
	on, _, err = svc.console.SessionOn(ctx, admin, "ops")
	require.NoError(t, err)
	assert.Nil(t, on.ToolGroups)
}

// What a client reads of a user's refusals, as the service answers them: a request at fault in every way is
// answered by the first fault the door reads, and one fault mended at a time by the next — the texts stand
// here whole. A user is made in this order: the administrator of the environment, the login, the password, the
// role, the bases — each its level, then its tool groups — and the base that is no bundle.
func TestAUsersRefusalsReadAsTheyDo(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)

	_, err = svc.console.AddUserAs(ctx, "cli:user", "bad login!", "short", "boss", []string{"ghost:boss:nope"})
	require.EqualError(t, err, `capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-': 10 bytes`)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "", testPassword, RoleAdmin, nil)
	require.EqualError(t, err, `capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-': 0 bytes`)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "amy", "short", "boss", []string{"ghost:boss:nope"})
	require.EqualError(t, err, `capsa: a password is 8 to 1024 bytes`)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, "boss", []string{"ghost:boss:nope"})
	require.EqualError(t, err, `capsa: a role is admin or user`)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, RoleUser, []string{"ghost:boss:nope"})
	require.EqualError(t, err, `capsa: a level is read, write or owner, not "boss"`)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, RoleUser, []string{"ghost:write:nope"})
	require.EqualError(t, err, `capsa: a tool group is memory, tasks, lint, core or literal, not "nope"`)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, RoleUser, []string{"ghost"})
	require.EqualError(t, err, `capsa: bundle not found: ghost`)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, RoleUser, nil)
	require.EqualError(t, err, `capsa: a user is given at least one bundle`)

	// The administrator of the environment is refused first, whatever else is wrong with the request.
	protected := newEnvAdminService(t, "root")
	_, err = protected.console.AddUserAs(ctx, "cli:user", "ROOT", "short", "boss", nil)
	require.EqualError(t, err, `capsa: the administrator named by CAPSA_ADMIN_LOGIN is set by the environment: change the setting`)
	require.EqualError(t, protected.console.SetUserRole(ctx, "cli:user", "ROOT", RoleUser),
		`capsa: the administrator named by CAPSA_ADMIN_LOGIN is set by the environment: change the setting`)

	// The start's assertion reads the login and the password as a user is made to.
	require.EqualError(t, svc.console.AssertEnvAdmin(ctx, "bad login!", "short"),
		`capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-': 10 bytes`)
	require.EqualError(t, svc.console.AssertEnvAdmin(ctx, "root", "short"), `capsa: a password is 8 to 1024 bytes`)

	_, err = svc.console.AddUserAs(ctx, "cli:user", "ada", testPassword, RoleAdmin, nil)
	require.NoError(t, err)
	_, err = svc.console.AddUserAs(ctx, "cli:user", " ADA ", testPassword, RoleAdmin, nil)
	require.EqualError(t, err, `add user: capsa: the login is taken`)

	// The doors that read a user: a role is read before the login; the grammar of a list of bases before the
	// user, and a base that is no bundle after them.
	require.EqualError(t, svc.console.SetUserRole(ctx, "cli:user", "bad login!", "boss"), `capsa: a role is admin or user`)
	require.EqualError(t, svc.console.SetUserRole(ctx, "cli:user", "bad login!", RoleUser),
		`capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-': 10 bytes`)
	require.EqualError(t, svc.console.SetUserRole(ctx, "cli:user", "nobody", RoleUser), `get user by login: capsa: not found`)
	require.EqualError(t, svc.console.SetUserRole(ctx, "cli:user", "ada", RoleUser), `capsa: a user is given at least one bundle`)
	require.EqualError(t, svc.console.SetUserBundles(ctx, "cli:user", "nobody", []string{"ghost:boss"}),
		`capsa: a level is read, write or owner, not "boss"`)
	require.EqualError(t, svc.console.SetUserBundles(ctx, "cli:user", "nobody", []string{"ops:write:nope"}),
		`capsa: a tool group is memory, tasks, lint, core or literal, not "nope"`)
	require.EqualError(t, svc.console.SetUserBundles(ctx, "cli:user", "ada", []string{"ghost"}), `capsa: bundle not found: ghost`)
	require.EqualError(t, svc.console.SetUserBundles(ctx, "cli:user", "nobody", []string{"ops"}), `get user by login: capsa: not found`)
	_, err = svc.console.UserGrants(ctx, "bad login!")
	require.EqualError(t, err, `capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-': 10 bytes`)
	_, err = svc.console.UserGrants(ctx, "nobody")
	require.EqualError(t, err, `get user by login: capsa: not found`)
	_, err = svc.console.SetUserPassword(ctx, "cli:user", "amy", "short", false)
	require.EqualError(t, err, `capsa: a password is 8 to 1024 bytes`)
	_, err = svc.console.SetUserPassword(ctx, "cli:user", "nobody", testPassword, false)
	require.EqualError(t, err, `get user by login: capsa: not found`)
	_, err = svc.console.SetUserDisabled(ctx, "cli:user", "nobody", true)
	require.EqualError(t, err, `get user by login: capsa: not found`)
}

// The rows of a user, key by key: a user as it was made — the login as it is stored, the role, the bases each
// with its level and its tool groups, in slug order —, a role set, the bases set, and the row the start's
// assertion writes: identifiers alone, never a password or a hash.
func TestAUsersRowsCarryTheirDetailKeyByKey(t *testing.T) {
	lastOf := func(repo store.Store, action string) map[string]any {
		for _, row := range recentRows(t, repo, 50) {
			if row.Action != action {
				continue
			}
			var detail map[string]any
			require.NoError(t, json.Unmarshal(row.Detail, &detail))
			return detail
		}
		require.FailNow(t, "no row of "+action)
		return nil
	}
	svc, repo := newService(t, nil)
	ctx := t.Context()
	for _, slug := range []string{"docs", "ops"} {
		_, err := svc.CreateBundle(ctx, "admin", slug, "", "")
		require.NoError(t, err)
	}
	_, err := svc.console.AddUserAs(ctx, "cli:user", " Amy ", testPassword, RoleUser, []string{"ops:write", "docs:read:tasks"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"login": "amy", "role": "user", "bundles": []any{"docs:read:tasks", "ops:write"}},
		lastOf(repo, store.ActionUserAdd), "a user made")
	require.NoError(t, svc.console.SetUserRole(ctx, "cli:user", "amy", RoleAdmin))
	assert.Equal(t, map[string]any{"login": "amy", "role": "admin"}, lastOf(repo, store.ActionUserRole), "a role set")
	require.NoError(t, svc.console.SetUserBundles(ctx, "cli:user", "amy", []string{"docs"}))
	assert.Equal(t, map[string]any{"login": "amy", "bundles": []any{"docs:write"}}, lastOf(repo, store.ActionUserBundles), "the bases set")

	fresh, freshRepo := newService(t, nil)
	require.NoError(t, fresh.console.AssertEnvAdmin(ctx, "root", testPassword))
	assert.Equal(t, map[string]any{"login": "root", "role": "admin", "bundles": []any{}}, lastOf(freshRepo, store.ActionUserAdd),
		"the administrator the environment names")
}

// A user is answered without its hash at the three doors that answer one: as it is made, in the list, and as
// the document a session reads of itself.
func TestAUserIsAnsweredWithoutItsHash(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := t.Context()
	made, err := svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, RoleAdmin, nil)
	require.NoError(t, err)
	assert.Empty(t, made.PasswordHash, "as it is made")
	users, err := svc.console.ListUsers(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, users)
	for _, u := range users {
		assert.Empty(t, u.PasswordHash, u.Login)
	}
	token, _, err := svc.console.Login(ctx, "amy", testPassword, "10.0.0.1")
	require.NoError(t, err)
	me, err := svc.console.UserOfSession(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, "amy", me.Login)
	assert.Empty(t, me.PasswordHash, "the document a session reads of itself")
}
