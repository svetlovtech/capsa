package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A password's hash as the service makes it: a string the store holds and
// never reads.
const (
	hashOfAda  = "pbkdf2-sha256$600000$c2FsdA$ZGVyaXZlZC1rZXk"
	hashOfBob  = "pbkdf2-sha256$600000$c2FsdGI$ZGVyaXZlZC1rZXk"
	sessionTTL = 12 * time.Hour
)

// sessionHash stands for a session's hash: sixty-four hex characters,
// another one per n.
func sessionHash(n int) string { return fmt.Sprintf("%064x", n) }

// mustUser makes a user with no audit row.
func mustUser(t *testing.T, r store.Store, login, hash string) *store.User {
	t.Helper()
	u, err := r.CreateUser(t.Context(), login, hash, nil)
	require.NoError(t, err)
	return u
}

// mustSession makes a session of the user, with no audit row.
func mustSession(t *testing.T, r store.Store, user *store.User, n int, ttl time.Duration) *store.Session {
	t.Helper()
	s, err := r.CreateSession(t.Context(), user.ID, sessionHash(n), ttl, nil)
	require.NoError(t, err)
	return s
}

// mustExpire runs the janitor's page and answers how many sessions it removed.
func mustExpire(t *testing.T, r store.Store, limit int) int {
	t.Helper()
	n, err := r.ExpireSessions(t.Context(), limit)
	require.NoError(t, err)
	return n
}
