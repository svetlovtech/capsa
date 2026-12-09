package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// A password's hash as the service makes it: a string the store holds and
// never reads.
const (
	hashOfAda  = "pbkdf2-sha256$600000$c2FsdA$ZGVyaXZlZC1rZXk"
	hashOfBob  = "pbkdf2-sha256$600000$c2FsdGI$ZGVyaXZlZC1rZXk"
	sessionTTL = 12 * time.Hour
)

// sessionHash stands for a session's hash — what a cookie's token would
// leave under SHA-256: sixty-four hex characters, another one per n.
func sessionHash(n int) string { return fmt.Sprintf("%064x", n) }

func mustUser(t *testing.T, r *Repo, login, hash string) *User {
	t.Helper()
	u, err := r.CreateUser(t.Context(), login, hash, nil)
	require.NoError(t, err)
	return u
}

func mustSession(t *testing.T, r *Repo, user *User, n int, ttl time.Duration) *Session {
	t.Helper()
	s, err := r.CreateSession(t.Context(), user.ID, sessionHash(n), ttl, nil)
	require.NoError(t, err)
	return s
}

// Six creators of one login: one lands, the others answer ErrLoginTaken —
// from the read before the write, from the refused lane, or from the unique
// index when two of them raced between the two.
func TestSixCreatorsOfOneLoginLeaveOneUser(t *testing.T) {
	r := newRepo(t)
	const creators = 6
	start := make(chan struct{})
	results := make(chan error, creators)
	var wg sync.WaitGroup
	for range creators {
		wg.Go(func() {
			<-start
			_, err := r.CreateUser(t.Context(), "ada", hashOfAda, nil)
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	made, taken := 0, 0
	for err := range results {
		switch {
		case err == nil:
			made++
		case errors.Is(err, ErrLoginTaken):
			taken++
		default:
			t.Errorf("a creator answered %v", err)
		}
	}
	assert.Equal(t, 1, made, "one user is made")
	assert.Equal(t, creators-1, taken, "the others are refused")
	assert.Equal(t, int64(1), countNodes(t.Context(), t, r, helixdb.LabelUser), "nothing of the refused stays")
	_, err := r.CreateUser(t.Context(), "ada", hashOfAda, nil)
	assert.ErrorIs(t, err, ErrLoginTaken, "the read alone refuses the next one")
}

// The violation of the login's index is answered as ErrLoginTaken: the
// error the server gives a second node under a unique index, mapped.
func TestATakenLoginIsAnsweredFromTheViolation(t *testing.T) {
	r := newRepo(t)
	mustUser(t, r, "ada", hashOfAda)
	// An unguarded create of the same login: what two racing creators
	// look like to the index.
	w := newWrite("unguarded_user")
	w.Bind("u", helix.G().AddN(helixdb.LabelUser, helix.Props{
		helix.Prop("id", w.Str("_id", newUUID())), helix.Prop("login", w.Str("_login", "ada")),
		helix.Prop("password_hash", w.Str("_hash", hashOfBob)), helix.Prop("created_at", now()),
	}))
	_, err := r.Send(t.Context(), w)
	require.Error(t, err)
	var violated *UniqueViolationError
	require.ErrorAs(t, err, &violated)
	assert.Equal(t, helixdb.IdxUserLogin, violated.Index, "the index by its name")
	require.ErrorIs(t, takenFrom(err), ErrLoginTaken)

	// A violation of another index is not a taken login: it passes.
	other := &UniqueViolationError{Index: helixdb.IdxSessionHash}
	assert.Same(t, other, takenFrom(other))
}

// A user is read the same way by id and by login, with its hash in Go
// and never in JSON; a password is replaced without being read; the disabled
// state is set once and cleared once, and its rows name the user by its id.
func TestUserIsReadByEveryDoor(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	ada := mustUser(t, r, "ada", hashOfAda)
	bob := mustUser(t, r, "bob", hashOfBob)
	assert.True(t, isUUID(ada.ID))
	assert.Nil(t, ada.DisabledAt)
	assert.WithinDuration(t, time.Now(), ada.CreatedAt, time.Minute, "the server's clock")

	for name, get := range map[string]func() (*User, error){
		caseByID:   func() (*User, error) { return r.GetUser(ctx, ada.ID) },
		"by login": func() (*User, error) { return r.GetUserByLogin(ctx, "ada") },
	} {
		got, err := get()
		require.NoError(t, err, name)
		assert.Equal(t, ada, got, name)
	}
	users, err := r.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, users, 2)
	assert.Equal(t, "ada", users[0].Login, "in login order")
	assert.Equal(t, "bob", users[1].Login)
	assert.Equal(t, *bob, users[1], "bob as he was made")
	assert.Equal(t, hashOfBob, users[1].PasswordHash, "held as it was given")

	for name, get := range map[string]func() (*User, error){
		"an unknown id":    func() (*User, error) { return r.GetUser(ctx, "00000000-0000-0000-0000-000000000000") },
		"an unknown login": func() (*User, error) { return r.GetUserByLogin(ctx, "nobody") },
	} {
		_, err := get()
		require.ErrorIs(t, err, ErrNotFound, name)
	}
	raw, err := json.Marshal(ada)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), hashOfAda, "the hash is never JSON")
	assert.NotContains(t, string(raw), "password_hash")
	assert.JSONEq(t, `{"id":"`+ada.ID+`","login":"ada","created_at":"`+ada.CreatedAt.Format(time.RFC3339Nano)+`"}`, string(raw))

	// A password is replaced.
	require.NoError(t, r.SetUserPassword(ctx, ada.ID, hashOfBob, nil))
	got, err := r.GetUserByLogin(ctx, "ada")
	require.NoError(t, err)
	assert.Equal(t, hashOfBob, got.PasswordHash)
	assert.Equal(t, ada.CreatedAt, got.CreatedAt, "nothing else moved")
	require.ErrorIs(t, r.SetUserPassword(ctx, "nobody", hashOfAda, nil), ErrNotFound)

	// Disabled once: the time is the server's; a second call moves nothing
	// and writes no row; enabled, the property is gone.
	before := time.Now()
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, nil))
	got, err = r.GetUser(ctx, ada.ID)
	require.NoError(t, err)
	require.NotNil(t, got.DisabledAt, "a disabled user is returned, with its time")
	assert.False(t, got.DisabledAt.Before(before.Add(-time.Minute)), "the server's clock")
	first := *got.DisabledAt
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, nil))
	got, err = r.GetUserByLogin(ctx, "ada")
	require.NoError(t, err)
	require.NotNil(t, got.DisabledAt)
	assert.True(t, first.Equal(*got.DisabledAt), "the first time stays")
	enabled, err := r.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, enabled, 2, "a disabled user is listed")
	assert.Nil(t, enabled[1].DisabledAt, "bob is not disabled")
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, false, nil))
	got, err = r.GetUser(ctx, ada.ID)
	require.NoError(t, err)
	assert.Nil(t, got.DisabledAt)
	require.ErrorIs(t, r.SetUserDisabled(ctx, "nobody", true, nil), ErrNotFound)

	// The rows name the user by its id, and carry no hash.
	row := &AuditRow{Actor: harnessCLI, Action: "user.password"}
	require.NoError(t, r.SetUserPassword(ctx, ada.ID, hashOfAda, row))
	row.Action = "user.disable"
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, row))
	entries, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, entries, 2, "no row for a state the user was in already")
	for _, e := range entries {
		assert.Equal(t, ada.ID, e.Path)
		assert.Equal(t, harnessCLI, e.Actor)
		assert.NotContains(t, string(e.Detail), hashOfAda)
	}
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, false, nil))
}

// A session's two times are the server's, set in one request on one clock:
// their difference is the ttl, to the millisecond — as a lease's are.
func TestSessionTimesAreTheServers(t *testing.T) {
	r := newRepo(t)
	ada := mustUser(t, r, "ada", hashOfAda)
	var ranOut []string
	for _, tc := range []struct {
		name string
		ttl  time.Duration
	}{
		{"twelve hours", sessionTTL},
		{"a minute and a half", 90 * time.Second},
		{"ran out from its creation", -time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mustSession(t, r, ada, len(ranOut)+1, tc.ttl)
			ranOut = append(ranOut, s.ID)
			assert.True(t, isUUID(s.ID))
			assert.Equal(t, ada.ID, s.UserID)
			assert.Contains(t, []string{sessionHash(1), sessionHash(2), sessionHash(3)}, s.Hash)
			assert.Nil(t, s.LastSeenAt)
			assert.Equal(t, tc.ttl, s.ExpiresAt.Sub(s.CreatedAt), "the length asked, not a clock's rounding")
			assert.WithinDuration(t, time.Now(), s.CreatedAt, time.Minute, "and not this process's clock by hours")
			raw, err := json.Marshal(s)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), s.Hash, "the hash is never JSON")
			assert.NotContains(t, string(raw), "password")
		})
	}
	_, err := r.CreateSession(t.Context(), "00000000-0000-0000-0000-000000000000", sessionHash(9), sessionTTL, nil)
	require.ErrorIs(t, err, ErrNotFound, "an unknown user gets no session")
	assert.Equal(t, int64(3), countNodes(t.Context(), t, r, helixdb.LabelSession))
	assert.Equal(t, int64(3), countEdges(t.Context(), t, r, helixdb.EdgeHasSession), "each behind its user")
}

// A session carries its user's login from the request that made it: the
// property is taken from the user the request looks up — no read of its own —
// and the one read of GetSession answers it.
func TestASessionCarriesItsUsersLogin(t *testing.T) {
	r := newRepo(t)
	ada := mustUser(t, r, "ada", hashOfAda)
	bob := mustUser(t, r, "bob.lovelace", hashOfBob)
	for i, user := range []*User{ada, bob} {
		s := mustSession(t, r, user, i+1, sessionTTL)
		assert.Equal(t, user.Login, s.UserLogin, "answered by the request that made it")
		got, err := r.GetSession(t.Context(), s.Hash)
		require.NoError(t, err)
		assert.Equal(t, user.Login, got.UserLogin, "in the session's one read")
		assert.Equal(t, s, got)
		raw, err := json.Marshal(got)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"user_login":"`+user.Login+`"`, "a login is an identifier")
	}
	// Touching a session moves nothing else.
	bobSession, err := r.GetSession(t.Context(), sessionHash(2))
	require.NoError(t, err)
	require.NoError(t, r.TouchSession(t.Context(), bobSession.Hash))
	got, err := r.GetSession(t.Context(), bobSession.Hash)
	require.NoError(t, err)
	assert.Equal(t, "bob.lovelace", got.UserLogin)
}

// A Session node written without a login — the node and its edge, no
// `user_login` — is read without one: the absence is the default, never null.
func TestASessionWithoutALoginAnswersWithoutOne(t *testing.T) {
	r := newRepo(t)
	ada := mustUser(t, r, "ada", hashOfAda)
	w := newWrite("session_without_login")
	owner := w.Str("_user", ada.ID)
	ms := w.I64("_ms", sessionTTL.Milliseconds())
	w.Lookup("_u", helixdb.LabelUser, "id", owner)
	w.When("s", "_u", helix.G().N(helix.NodeVar("_u")).AddN(helixdb.LabelSession, helix.Props{
		helix.Prop("id", w.Str("_id", newUUID())),
		helix.Prop("user_id", owner),
		helix.Prop("hash", w.Str("_hash", sessionHash(1))),
		helix.Prop(propCreatedAt, now()),
		helix.Prop("expires_at", now().Add(ms.Expr())),
	}))
	w.Edge("e", "s", "_u", helixdb.EdgeHasSession, "s", nil)
	if _, err := r.Send(t.Context(), w); err != nil {
		t.Fatalf("a session of before: %v", err)
	}

	got, err := r.GetSession(t.Context(), sessionHash(1))
	require.NoError(t, err)
	assert.Equal(t, ada.ID, got.UserID)
	assert.Empty(t, got.UserLogin, "no login: the token of such a session keeps the user's id")
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "user_login", "an absent property is not there")
}

// GetSession is one read that judges on the server's clock: a live session
// is returned, a ran-out one is not, and a disabled user's is refused.
func TestGetSessionJudgesLiveOnTheServersClock(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	ada := mustUser(t, r, "ada", hashOfAda)
	live := mustSession(t, r, ada, 1, sessionTTL)
	ranOut := mustSession(t, r, ada, 2, -time.Minute)

	got, err := r.GetSession(ctx, live.Hash)
	require.NoError(t, err)
	assert.Equal(t, live, got)

	for name, hash := range map[string]string{
		"a session that ran out": ranOut.Hash,
		"an unknown hash":        sessionHash(3),
	} {
		_, err := r.GetSession(ctx, hash)
		require.ErrorIs(t, err, ErrNotFound, name)
	}

	// A disabled user's session is refused in the same read, and answers
	// again once the user is enabled.
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, nil))
	_, err = r.GetSession(ctx, live.Hash)
	require.ErrorIs(t, err, ErrUserDisabled)
	require.NotErrorIs(t, err, ErrNotFound, "refused is not gone")
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, false, nil))
	got, err = r.GetSession(ctx, live.Hash)
	require.NoError(t, err)
	assert.Equal(t, live, got)
}

// TouchSession moves last_seen_at and nothing else.
func TestTouchSessionMovesOnlyLastSeenAt(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	ada := mustUser(t, r, "ada", hashOfAda)
	s := mustSession(t, r, ada, 1, sessionTTL)
	before, found, err := r.One(ctx, helixdb.LabelSession, "hash", s.Hash, sessionProps...)
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, before.Has("last_seen_at"), "never used: the property is not there")

	require.NoError(t, r.TouchSession(ctx, s.Hash))
	after, found, err := r.One(ctx, helixdb.LabelSession, "hash", s.Hash, sessionProps...)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, after.Has("last_seen_at"), "used: it is there now")
	asSent := func(row *Row, name string) string { raw, _ := row.Raw(name); return string(raw) }
	for _, name := range []string{"id", "user_id", "hash", "created_at", "expires_at"} {
		assert.Equal(t, asSent(before, name), asSent(after, name), "%s did not move", name)
	}
	got, err := r.GetSession(ctx, s.Hash)
	require.NoError(t, err)
	require.NotNil(t, got.LastSeenAt)
	assert.WithinDuration(t, time.Now(), *got.LastSeenAt, time.Minute)

	// An unknown hash is not an error, and writes nothing.
	require.NoError(t, r.TouchSession(ctx, sessionHash(7)))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelSession))
}

// The janitor's page is bounded by limit: each call removes up to limit
// sessions that ran out, the oldest first, and never a live one.
func TestJanitorsPageIsBoundedByLimit(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	ada := mustUser(t, r, "ada", hashOfAda)
	for i := range 7 {
		mustSession(t, r, ada, 10+i, -time.Minute)
	}
	live := mustSession(t, r, ada, 30, sessionTTL)
	assert.Equal(t, 0, mustExpire(t, r, 0), "no limit, no work")
	for want := 7; want > 0; {
		n := mustExpire(t, r, 3)
		require.LessOrEqual(t, n, 3, "bounded by the limit")
		require.Positive(t, n, "work remains, so a page is taken")
		want -= n
		left := int64(want + 1) // the live one stays
		assert.Equal(t, left, countNodes(ctx, t, r, helixdb.LabelSession))
		assert.Equal(t, left, countEdges(ctx, t, r, helixdb.EdgeHasSession), "the edges go with them")
	}
	assert.Equal(t, 0, mustExpire(t, r, 3), "nothing left to expire")
	got, err := r.GetSession(ctx, live.Hash)
	require.NoError(t, err, "the live session was not touched")
	assert.Nil(t, got.LastSeenAt)
}

func mustExpire(t *testing.T, r *Repo, limit int) int {
	t.Helper()
	n, err := r.ExpireSessions(t.Context(), limit)
	require.NoError(t, err)
	return n
}

// DeleteSession removes one session by the hash its holder sent, with its
// edge; DeleteUserSessions removes a user's every session and nobody
// else's. Both answer ErrNotFound or a count, never a hash in a row.
func TestDeleteSessionAndUserSessions(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	ada := mustUser(t, r, "ada", hashOfAda)
	bob := mustUser(t, r, "bob", hashOfBob)
	one := mustSession(t, r, ada, 1, sessionTTL)
	two := mustSession(t, r, ada, 2, sessionTTL)
	ranOut := mustSession(t, r, ada, 3, -time.Minute)
	bobs := mustSession(t, r, bob, 4, sessionTTL)

	require.ErrorIs(t, r.DeleteSession(ctx, sessionHash(9), nil), ErrNotFound)
	require.NoError(t, r.DeleteSession(ctx, one.Hash, nil))
	_, err := r.GetSession(ctx, one.Hash)
	require.ErrorIs(t, err, ErrNotFound)
	assert.Equal(t, int64(3), countEdges(ctx, t, r, helixdb.EdgeHasSession), "the edge went with its node")

	// A user's sessions go together — the ran-out one among them — with
	// one row, naming the user; another user's stay.
	row := &AuditRow{Actor: harnessCLI, Action: "user.sessions.delete"}
	n, err := r.DeleteUserSessions(ctx, ada.ID, row)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelSession))
	for _, hash := range []string{two.Hash, ranOut.Hash} {
		_, err := r.GetSession(ctx, hash)
		require.ErrorIs(t, err, ErrNotFound, "deleted, not merely run out")
	}
	got, err := r.GetSession(ctx, bobs.Hash)
	require.NoError(t, err)
	assert.Equal(t, bob.ID, got.UserID)
	n, err = r.DeleteUserSessions(ctx, ada.ID, row)
	require.NoError(t, err)
	assert.Equal(t, 0, n, "nothing to delete is no error")
	entries, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1, "one row for the drop, none for the empty page")
	assert.Equal(t, ada.ID, entries[0].Path)
	assert.NotContains(t, string(entries[0].Detail), two.Hash, "no hash in a row")
}
