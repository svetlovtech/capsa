package api

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The tests of this package sign in by the hundred, and at the production count a sign-in is seconds
// under -race. The service's count is not reached from here — a test file of another package compiles
// into that package's test binary alone — and the stored string is the door the house has: the service
// reads the count from it, so a hash that names a thousand verifies at a thousand.

// cheapIterations is the PBKDF2 count the users of these tests are verified at.
const cheapIterations = 1_000

// storesOf lends each service the store it was built over: the fixture keeps the store to itself, and
// cheapUser reaches it through here. adminOver and newFileFix fill it; a fixture that builds its own
// service and then makes a user cheap through add or addAs fills it too (owner_test.go, users_test.go).
var storesOf = map[*service.Service]store.Store{}

// addAs makes a user of the role user with grants through the service, as the console does, then makes
// its stored hash a cheap one.
func addAs(t *testing.T, svc *service.Service, login string, grants []string) {
	t.Helper()
	_, err := svc.Console().AddUserAs(t.Context(), "cli", login, alicePassword, service.RoleUser, grants)
	require.NoError(t, err)
	cheapUser(t, svc, login, alicePassword)
}

// cheapUser writes over the user's stored hash one of the tests' count, through the store as the
// service's passwd does: the same format, the count the string names, the sessions kept.
func cheapUser(t *testing.T, svc *service.Service, login, password string) {
	t.Helper()
	st := storesOf[svc]
	require.NotNil(t, st, "a service the fixture did not register")
	u, err := st.GetUserByLogin(t.Context(), login)
	require.NoError(t, err)
	h, err := cheapHash(password, cheapIterations)
	require.NoError(t, err)
	_, err = st.SetUserPassword(t.Context(), u.ID, h, true, nil)
	require.NoError(t, err)
}

// cheapHash makes a stored string of the service's format — `pbkdf2-sha256$<iterations>$<salt>$<key>`,
// salt and key base64url — under the count given.
func cheapHash(password string, iter int) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, 32)
	if err != nil {
		return "", err
	}
	return "pbkdf2-sha256$" + strconv.Itoa(iter) + "$" +
		base64.RawURLEncoding.EncodeToString(salt) + "$" + base64.RawURLEncoding.EncodeToString(key), nil
}
