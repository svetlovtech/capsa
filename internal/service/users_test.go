package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

const testPassword = "correct horse battery staple"

// fakeClock is the throttle's clock in a test: it moves when a test moves
// it, and no test sleeps.
type fakeClock struct{ at time.Time }

func (c *fakeClock) now() time.Time { return c.at }

func throttled(t *testing.T, svc *Service) *fakeClock {
	t.Helper()
	c := &fakeClock{at: time.Unix(1_800_000_000, 0)}
	svc.throttle.now = c.now
	return c
}

func addUser(t *testing.T, svc *Service, login string) *store.User {
	t.Helper()
	u, err := svc.AddUser(context.Background(), "cli:user", login, testPassword)
	require.NoError(t, err)
	return u
}

// recentRows answers the audit log's last rows, newest first.
func recentRows(t *testing.T, repo *store.Repo, n int) []store.AuditEntry {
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
		if row.Action != "session.login" {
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
	require.Equal(t, "600000", parts[1])
	require.Len(t, parts[2], 22) // 16 bytes, base64url
	require.Len(t, parts[3], 43) // 32 bytes, base64url
	require.True(t, verifyPassword(h, testPassword))
	require.False(t, verifyPassword(h, testPassword+"x"))
	require.False(t, verifyPassword("", testPassword), "an empty hash refuses")
	require.False(t, verifyPassword("pbkdf2-sha256$many$salt$key", testPassword), "a count that is not a number refuses")
	require.False(t, verifyPassword("pbkdf2-sha256$600000$!$!", testPassword), "a salt that is not base64url refuses")
	// A user is never JSON with its hash, and a hash of another make
	// refuses: the count is the string's own.
	other, err := pbkdf2Encoded(testPassword, []byte("0123456789abcdef"), 1000, keyBytes)
	require.NoError(t, err)
	require.True(t, verifyPassword(other, testPassword))
	require.False(t, verifyPassword(other, "another password"))
	raw, err := json.Marshal(&store.User{Login: "alice", PasswordHash: h})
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
		for range LoginFailures {
			require.False(t, th.refused(keys...))
			th.fail(keys...)
		}
	}

	t.Run("the fifth inside the window is refused for the rest of it", func(t *testing.T) {
		th, clock := newTh()
		spend(th, "login:alice")
		require.True(t, th.refused("login:alice"))
		clock.at = clock.at.Add(LoginWindow - time.Second)
		require.True(t, th.refused("login:alice"), "trying does not extend the minute: a refusal counts nothing")
		clock.at = clock.at.Add(time.Second)
		require.False(t, th.refused("login:alice"), "the window ended")
	})
	t.Run("a login and a peer count apart", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys("alice", "10.0.0.1")...)
		require.Equal(t, 2, th.size())
		require.True(t, th.refused(loginKeys("alice", "10.0.0.2")...), "per login, from another peer")
		require.True(t, th.refused(loginKeys("bob", "10.0.0.1")...), "per peer, another login")
		require.False(t, th.refused(loginKeys("bob", "10.0.0.2")...), "another login from another peer is not refused")
	})
	t.Run("a login without a peer counts its login alone", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys("alice", "")...)
		require.Equal(t, 1, th.size(), "an empty peer is no key")
		require.True(t, th.refused(loginKeys("alice", "10.0.0.9")...))
	})
	t.Run("a success forgets the count of its keys", func(t *testing.T) {
		th, _ := newTh()
		spend(th, loginKeys("alice", "10.0.0.1")...)
		th.forget(loginKeys("alice", "10.0.0.1")...)
		require.False(t, th.refused("login:alice"))
		require.False(t, th.refused("peer:10.0.0.1"))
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
		require.False(t, th.refused("login:old"), "the window that ended was swept")
	})
	t.Run("a login outside the grammar is one key", func(t *testing.T) {
		th, _ := newTh()
		require.Equal(t, []string{"login:", "peer:10.0.0.1"}, loginKeys("not a login!", "10.0.0.1"))
		spend(th, loginKeys("not a login!", "10.0.0.1")...)
		require.Equal(t, 2, th.size())
		require.True(t, th.refused(loginKeys("also;invalid", "10.0.0.1")...), "every name that cannot sign in shares the count")
		require.False(t, th.refused(loginKey("alice")), "a name that could sign in is a key of its own")
	})
	t.Run("at the cap no new key enters, the keys there still count", func(t *testing.T) {
		th, clock := newTh()
		in := "login:fill-" + time.Duration(7).String()
		for i := range throttleCap {
			th.fail("login:fill-" + time.Duration(i).String())
		}
		require.Equal(t, throttleCap, th.size())
		th.fail("login:beyond")
		require.Equal(t, throttleCap, th.size(), "the map stops at its cap")
		require.False(t, th.refused("login:beyond"), "a key that could not enter counts nothing")
		for range LoginFailures - 1 {
			th.fail(in)
		}
		require.True(t, th.refused(in), "a key that is in still counts")
		clock.at = clock.at.Add(LoginWindow)
		th.fail("login:after")
		require.Equal(t, 1, th.size(), "the windows that ended were swept, and the key went in")
	})
}

func TestTheFifthLoginIsRefusedForTheRestOfTheMinute(t *testing.T) {
	svc, _ := newService(t, nil)
	addUser(t, svc, "alice")
	clock := throttled(t, svc)
	ctx := context.Background()
	for range LoginFailures {
		_, _, err := svc.Login(ctx, "alice", "wrong password", "10.0.0.1")
		require.ErrorIs(t, err, ErrBadLogin)
	}
	clock.at = clock.at.Add(30 * time.Second)
	// The fifth inside the minute is refused with the right password, and
	// by the other login too: the peer spent its failures as the login did.
	_, _, err := svc.Login(ctx, "alice", testPassword, "10.0.0.1")
	require.ErrorIs(t, err, ErrLoginThrottled)
	addUser(t, svc, "bob")
	_, _, err = svc.Login(ctx, "bob", testPassword, "10.0.0.1")
	require.ErrorIs(t, err, ErrLoginThrottled)
	tokens := make([]string, 0, 5)
	bobToken, _, err := svc.Login(ctx, "bob", testPassword, "10.0.0.2")
	require.NoError(t, err, "another login from another peer is not refused")
	tokens = append(tokens, bobToken)
	// The rest of the minute, and no more.
	clock.at = clock.at.Add(31 * time.Second)
	aliceToken, _, err := svc.Login(ctx, "alice", testPassword, "10.0.0.1")
	require.NoError(t, err)
	tokens = append(tokens, aliceToken, "never-issued")
	// A refusal leaves no session behind, and counts a row with its reason.
	rows := recentRows(t, svc.repo, 20)
	// Newest first: two logins, two refusals, four failures.
	require.Equal(t, []string{"", "", "throttled", "throttled", "password", "password", "password", "password"}, reasonsOf(t, rows)[:8])
	assertNoPassword(t, rows, append(tokens, testPassword, "wrong password")...)
}

func TestLoginSessionAndLogout(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	u := addUser(t, svc, "Alice")
	require.Equal(t, "alice", u.Login, "a login is stored in lowercase")
	require.Empty(t, u.PasswordHash)

	token, sess, err := svc.Login(ctx, "ALICE", testPassword, "10.0.0.1")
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

	// A live session is a token with the admin scope alone and no bundle
	// restriction: skills is not implied.
	tok, err := svc.SessionToken(ctx, token)
	require.NoError(t, err)
	require.Equal(t, []string{store.ScopeAdmin}, tok.Scopes)
	require.False(t, tok.HasScope(store.ScopeSkills))
	require.False(t, tok.HasScope(store.ScopeRead))
	require.True(t, tok.AllowsBundle("any-bundle"))
	require.Equal(t, sess.ID, tok.ID)
	require.Equal(t, "user:"+u.ID, tok.Name)
	me, err := svc.UserOfSession(ctx, token)
	require.NoError(t, err)
	require.Equal(t, "alice", me.Login)
	require.Empty(t, me.PasswordHash)
	require.Empty(t, me.DisabledAt)

	// A token nobody issued, an empty one and a padded one are unknown.
	_, err = svc.SessionToken(ctx, strings.Repeat("A", 43))
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.SessionToken(ctx, "")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.SessionToken(ctx, token+"=")
	require.ErrorIs(t, err, store.ErrNotFound)

	// The logout ends it; a second one finds nothing to end.
	require.NoError(t, svc.Logout(ctx, token))
	_, err = svc.SessionToken(ctx, token)
	require.ErrorIs(t, err, store.ErrNotFound)
	require.ErrorIs(t, svc.Logout(ctx, token), store.ErrNotFound)
	require.ErrorIs(t, svc.Logout(ctx, "never-issued"), store.ErrNotFound)

	// The rows: the logout, the login, the user — and the login's name alone.
	rows := recentRows(t, repo, 10)
	actions := make([]string, len(rows))
	for i, row := range rows {
		actions[i] = row.Action
		if row.Action == "user.add" {
			require.Equal(t, "cli:user", row.Actor)
		} else {
			require.Equal(t, "user:alice", row.Actor)
		}
	}
	require.Equal(t, []string{"session.logout", "session.login", "user.add"}, actions)
	assertNoPassword(t, rows, testPassword, token)

	// One user per name, however it is typed.
	_, err = svc.AddUser(ctx, "cli:user", "aLICE", testPassword)
	require.ErrorIs(t, err, store.ErrLoginTaken)
	_, _, err = svc.Login(ctx, "alice", testPassword, "")
	require.NoError(t, err, "a login without a peer counts its login alone")
}

func TestLoginRefusalsAreAlikeAndTheirRows(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := context.Background()
	addUser(t, svc, "alice")
	// An unknown login, a wrong password and a disabled user answer the
	// one error: which one is wrong is not told.
	_, _, err := svc.Login(ctx, "nobody", testPassword, "10.0.0.9")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.Login(ctx, "alice", "wrong password", "10.0.0.9")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.Login(ctx, "alice", testPassword, "10.0.0.9")
	require.NoError(t, err, "three failures are not four")
	_, err = svc.SetUserDisabled(ctx, "cli:user", "alice", true)
	require.NoError(t, err)
	_, _, err = svc.Login(ctx, "alice", testPassword, "10.0.0.9")
	require.ErrorIs(t, err, ErrBadLogin)
	rows := recentRows(t, svc.repo, 20)
	// Newest first: the disabled user, the one that opened, two failures.
	require.Equal(t, []string{"disabled", "", "password", "password"}, reasonsOf(t, rows))
	// A refused row names a peer and its reason; a row of a login that is
	// known names its user, and an unknown login is named nowhere (a
	// password typed into the login's field must not reach the log).
	var unknown string
	for _, row := range rows {
		if row.Action != "session.login" {
			continue
		}
		if !strings.Contains(string(row.Detail), `"reason":"`) {
			require.Equal(t, "user:alice", row.Actor)
			continue
		}
		require.Contains(t, string(row.Detail), `"peer":"10.0.0.9"`)
		if row.Actor == "" {
			unknown = string(row.Detail)
		} else {
			require.Equal(t, "user:alice", row.Actor)
		}
	}
	require.Equal(t, `{"peer":"10.0.0.9","reason":"password"}`, unknown)
	assertNoPassword(t, rows, testPassword, "wrong password", "nobody")
}

func TestUsersFromTheCommandLine(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := context.Background()
	_, err := svc.AddUser(ctx, "cli:user", "al", "short")
	require.ErrorIs(t, err, ErrBadPassword)
	_, err = svc.AddUser(ctx, "cli:user", "bad login!", testPassword)
	require.ErrorIs(t, err, ErrBadLoginName)
	_, err = svc.AddUser(ctx, "cli:user", "", testPassword)
	require.ErrorIs(t, err, ErrBadLoginName)
	addUser(t, svc, "alice")
	addUser(t, svc, "bob")
	users, err := svc.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, users, 2)
	require.Equal(t, "alice", users[0].Login)
	require.Equal(t, "bob", users[1].Login)
	for _, u := range users {
		require.Empty(t, u.PasswordHash)
	}

	// A new password: the old one is refused, the new one opens.
	bobToken, _, err := svc.Login(ctx, "bob", testPassword, "10.0.0.1")
	require.NoError(t, err)
	require.ErrorIs(t, svc.SetUserPassword(ctx, "cli:user", "bob", "short"), ErrBadPassword)
	require.NoError(t, svc.SetUserPassword(ctx, "cli:user", "bob", "another long password"))
	_, _, err = svc.Login(ctx, "bob", testPassword, "10.0.0.1")
	require.ErrorIs(t, err, ErrBadLogin)
	_, _, err = svc.Login(ctx, "bob", "another long password", "10.0.0.1")
	require.NoError(t, err)
	_, err = svc.SessionToken(ctx, bobToken)
	require.NoError(t, err, "a password change ends no session")

	// A disabled user: the sessions go in the same call, the login is
	// refused; enabled again, the new password opens.
	n, err := svc.SetUserDisabled(ctx, "cli:user", "bob", true)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	_, err = svc.SessionToken(ctx, bobToken)
	require.ErrorIs(t, err, store.ErrNotFound)
	_, _, err = svc.Login(ctx, "bob", "another long password", "10.0.0.1")
	require.ErrorIs(t, err, ErrBadLogin)
	n, err = svc.SetUserDisabled(ctx, "cli:user", "bob", true)
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = svc.SetUserDisabled(ctx, "cli:user", "bob", false)
	require.NoError(t, err)
	require.Zero(t, n)
	_, _, err = svc.Login(ctx, "bob", "another long password", "10.0.0.1")
	require.NoError(t, err)

	// An unknown login is not an error of the database.
	require.ErrorIs(t, svc.SetUserPassword(ctx, "cli:user", "nobody", testPassword), store.ErrNotFound)
	_, err = svc.SetUserDisabled(ctx, "cli:user", "nobody", true)
	require.ErrorIs(t, err, store.ErrNotFound)
	require.ErrorIs(t, svc.SetUserPassword(ctx, "cli:user", "bad login!", testPassword), ErrBadLoginName)

	rows := recentRows(t, svc.repo, 30)
	actions := make([]string, 0, len(rows))
	for _, row := range rows {
		actions = append(actions, row.Action)
		if row.Action != "session.login" {
			require.Equal(t, "cli:user", row.Actor)
		}
	}
	// Newest first.
	require.Equal(t, []string{
		"session.login", "user.enable", "session.login",
		"session.delete", "user.disable", "session.login",
		"session.login", "user.passwd", "session.login",
		"user.add", "user.add",
	}, actions)
	assertNoPassword(t, rows, testPassword, "another long password", bobToken)
}

func TestExpireSessionsByTheJanitor(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := context.Background()
	u := addUser(t, svc, "alice")
	token, _, err := svc.Login(ctx, "alice", testPassword, "")
	require.NoError(t, err)
	// A session that ended before it was made: on the server's clock, it
	// has run out the moment the next request reads it — no sleep.
	_, err = repo.CreateSession(ctx, u.ID, hashToken("ran-out"), -time.Second, nil)
	require.NoError(t, err)
	n, err := svc.ExpireSessions(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = svc.ExpireSessions(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
	// The live one stands.
	_, err = svc.SessionToken(ctx, token)
	require.NoError(t, err)
}
