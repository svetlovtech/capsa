package store

import (
	"encoding/json"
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

// Nothing of a refused creator stays: one user node after six creators.
func TestSixCreatorsLeaveOneUserNode(t *testing.T) {
	r := newRepo(t)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() { _, _ = r.CreateUser(t.Context(), "ada", hashOfAda, nil) })
	}
	wg.Wait()
	assert.Equal(t, int64(1), countNodes(t.Context(), t, r, helixdb.LabelUser), "nothing of the refused stays")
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

// Each session stands behind its user: as many edges as nodes.
func TestSessionEdgesFollowTheirNodes(t *testing.T) {
	r := newRepo(t)
	ada := mustUser(t, r, "ada", hashOfAda)
	for i := range 3 {
		mustSession(t, r, ada, i+1, sessionTTL)
	}
	_, err := r.CreateSession(t.Context(), "00000000-0000-0000-0000-000000000000", sessionHash(9), sessionTTL, nil)
	require.ErrorIs(t, err, ErrNotFound, "an unknown user gets no session")
	assert.Equal(t, int64(3), countNodes(t.Context(), t, r, helixdb.LabelSession))
	assert.Equal(t, int64(3), countEdges(t.Context(), t, r, helixdb.EdgeHasSession), "each behind its user")
}

// Touching a session moves nothing else: the login is read as it was.
func TestATouchedSessionKeepsItsUsersLogin(t *testing.T) {
	r := newRepo(t)
	bob := mustUser(t, r, "bob.lovelace", hashOfBob)
	session := mustSession(t, r, bob, 1, sessionTTL)
	require.NoError(t, r.TouchSession(t.Context(), session.Hash))
	got, err := r.GetSession(t.Context(), session.Hash)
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

// The janitor's page takes the sessions' nodes and their edges together.
func TestJanitorsPageRemovesNodesAndEdges(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	ada := mustUser(t, r, "ada", hashOfAda)
	for i := range 7 {
		mustSession(t, r, ada, 10+i, -time.Minute)
	}
	live := mustSession(t, r, ada, 30, sessionTTL)
	for want := 7; want > 0; {
		n := mustExpire(t, r, 3)
		require.LessOrEqual(t, n, 3, "bounded by the limit")
		require.Positive(t, n, "work remains, so a page is taken")
		want -= n
		left := int64(want + 1) // the live one stays
		assert.Equal(t, left, countNodes(ctx, t, r, helixdb.LabelSession))
		assert.Equal(t, left, countEdges(ctx, t, r, helixdb.EdgeHasSession), "the edges go with them")
	}
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelSession), "the live one stays")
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

// A deleted session takes its edge with it.
func TestADeletedSessionTakesItsEdge(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	ada := mustUser(t, r, "ada", hashOfAda)
	bob := mustUser(t, r, "bob", hashOfBob)
	one := mustSession(t, r, ada, 1, sessionTTL)
	mustSession(t, r, ada, 2, sessionTTL)
	mustSession(t, r, ada, 3, -time.Minute)
	bobs := mustSession(t, r, bob, 4, sessionTTL)
	require.NoError(t, r.DeleteSession(ctx, one.Hash, nil))
	assert.Equal(t, int64(3), countEdges(ctx, t, r, helixdb.EdgeHasSession), "the edge went with its node")

	n, err := r.DeleteUserSessions(ctx, ada.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelSession), "another user's session stays")
	got, err := r.GetSession(ctx, bobs.Hash)
	require.NoError(t, err)
	assert.Equal(t, bob.ID, got.UserID)
}
