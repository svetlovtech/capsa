package service

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The console's login (journal 027, 2–3): users, sessions and the throttle.
// capsa stores plaintext and seals nothing, and a password is not an
// exception in kind: what the store holds is PBKDF2-HMAC-SHA256 of it, slow
// on purpose, and a session is a random token of capsa's own of which the
// store keeps the SHA-256 alone. The service hashes, verifies and decides;
// the store holds the two strings and compares nothing (store/users.go).
//
// A login is refused, never explained: an unknown login, a wrong password and
// a disabled user answer the same error, and each costs the same work. The
// audit log alone tells them apart, by its reason.

const (
	// PasswordIterations is PBKDF2's count: 600,000 for
	// PBKDF2-HMAC-SHA256 — what the OWASP Password Storage Cheat Sheet
	// recommends (read 2026-12-05; a number to look up again, never
	// recalled).
	PasswordIterations = 600_000
	// DefaultSessionTTL is a session's length: twelve hours, absolute — the
	// cookie is not renewed by use (a default taken, P3e).
	DefaultSessionTTL = 12 * time.Hour
	// LoginWindow and LoginFailures are the throttle: the fifth failed
	// login of one login, or of one peer, inside the window is refused for
	// the rest of it.
	LoginWindow    = time.Minute
	LoginFailures  = 4
	sessionJanitor = 256
	// passwordScheme names the format in the stored string: the scheme's
	// name, not a credential.
	passwordScheme   = "pbkdf2-sha256" //nolint:gosec // a format's name
	saltBytes        = 16
	keyBytes         = 32
	minPasswordBytes = 8
	maxPasswordBytes = 1024
	maxLoginBytes    = 64
	// throttleSweep is where the throttle's map is swept of windows that
	// ended: a peer that keeps failing is one entry, a scan is not.
	throttleSweep = 1024
	// throttleCap is where the map takes no new key: the keys it holds
	// still count, and a window that ended is swept — from throttleSweep
	// the sweep runs at every failure. A caller that keeps inventing login
	// names cannot grow the map past it.
	throttleCap = 4096
)

var (
	// ErrBadLoginName marks a login outside the grammar.
	ErrBadLoginName = errors.New("capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-'")
	// ErrBadPassword marks a password outside the bounds.
	ErrBadPassword = errors.New("capsa: a password is 8 to 1024 bytes")
	// ErrBadLogin is the one refusal of a login: the login is unknown, the
	// password is wrong, or the user is disabled. It says which never.
	ErrBadLogin = errors.New("capsa: the login or the password is wrong")
	// ErrLoginThrottled marks a login refused before its password was
	// looked at: the login or its peer has spent its failures in the minute.
	ErrLoginThrottled = errors.New("capsa: too many failed logins; try again in a minute")
)

// hashPassword makes what the store holds for a password:
// `pbkdf2-sha256$<iterations>$<salt>$<key>`, salt and key base64url.
func hashPassword(password string) (string, error) {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password salt: %w", err)
	}
	return pbkdf2Encoded(password, salt, PasswordIterations, keyBytes)
}

func pbkdf2Encoded(password string, salt []byte, iter, length int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, length)
	if err != nil {
		return "", fmt.Errorf("password hash: %w", err)
	}
	return passwordScheme + "$" + strconv.Itoa(iter) + "$" +
		base64.RawURLEncoding.EncodeToString(salt) + "$" + base64.RawURLEncoding.EncodeToString(key), nil
}

// dummyHash is the hash an unknown login is checked against, made once: the
// work of a wrong password is done for a login that does not exist, so the
// time of a refusal tells nothing. Empty when it could not be made — and
// then verifyPassword does the work anyway and refuses.
var dummyHash = sync.OnceValue(func() string {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return ""
	}
	h, _ := pbkdf2Encoded("", salt, PasswordIterations, keyBytes)
	return h
})

// verifyPassword tells whether password is the one the stored string was
// made of. A stored string that is not the scheme's costs the same work and
// refuses. The count is read from the string and bounded: a corrupted one
// cannot make the process wait.
func verifyPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != passwordScheme {
		_, _ = pbkdf2.Key(sha256.New, password, []byte("capsa: no such hash"), PasswordIterations, keyBytes)
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		_, _ = pbkdf2.Key(sha256.New, password, []byte("capsa: no such hash"), PasswordIterations, keyBytes)
		return false
	}
	salt, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(key, want) == 1
}

// normalizeLogin is the login as it is stored and looked up: case-insensitive
// (a default taken, P3e — one user per name, however it is typed).
func normalizeLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }

// ValidLogin tells whether the login is inside the grammar.
func ValidLogin(login string) bool {
	login = normalizeLogin(login)
	if login == "" || len(login) > maxLoginBytes {
		return false
	}
	for _, r := range login {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789._@-", r) {
			return false
		}
	}
	return true
}

// ValidPassword tells whether the password is inside the bounds.
func ValidPassword(password string) bool {
	return len(password) >= minPasswordBytes && len(password) <= maxPasswordBytes
}

// ---------------------------------------------------------------------------
// The throttle
// ---------------------------------------------------------------------------

// loginThrottle counts failed logins per key — a login, a peer — in memory,
// on an injectable clock: no test sleeps. A key's window opens at its first
// failure and lasts LoginWindow; the LoginFailures-th failure in it closes
// the door until the window ends, and a refusal writes nothing to the count
// (the rest of the minute is not extended by trying). The state is one
// process's: replicas throttle apart, each as strictly.
type loginThrottle struct {
	mu    sync.Mutex
	now   func() time.Time
	fails map[string]loginFailure
}

type loginFailure struct {
	since time.Time
	n     int
}

func newLoginThrottle() *loginThrottle {
	return &loginThrottle{now: time.Now, fails: make(map[string]loginFailure)}
}

func (t *loginThrottle) live(now time.Time, f loginFailure) bool {
	return now.Sub(f.since) < LoginWindow
}

// refused tells whether any of the keys has spent its failures.
func (t *loginThrottle) refused(keys ...string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for _, k := range keys {
		if k == "" {
			continue // no peer: not a key
		}
		if f, ok := t.fails[k]; ok && t.live(now, f) && f.n >= LoginFailures {
			return true
		}
	}
	return false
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
			// At the cap a key that is not in stays out: the keys there
			// still count, and a new caller is held by its peer's.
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

// size is what the tests read: a seam for the tests alone, for
// TestLoginThrottleCountsPerKey. The map's bound shows in no answer — a key
// that could not enter and one that entered count alike under four failures
// — so only the size says that the cap and the sweep hold.
func (t *loginThrottle) size() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.fails)
}

// loginKey is the throttle's key of a login. A login outside the grammar
// is not a key of its own: every one of them shares a single key, so a
// caller that keeps inventing names that can never sign in does not grow
// the map.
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

// loginKeys are the two keys a login is throttled by; an empty one (no peer)
// is skipped by every method.
func loginKeys(login, peer string) []string {
	return []string{loginKey(login), peerKey(peer)}
}

// ---------------------------------------------------------------------------
// The login and the logout
// ---------------------------------------------------------------------------

// Login checks a login and makes its session. It answers the token the
// cookie carries — raw, once: the store holds its hash alone — and the
// session. Two requests when it succeeds (the user, the session with its
// audit row `session.login`); a refusal is one read and one audit row of
// its own, with its reason: `password`, `disabled` or `throttled`. peer is
// the caller's address as the transport names it ("" for none): failures
// are counted per login and per peer.
//
// The refusal does not say which was wrong (ErrBadLogin); a disabled user
// and a throttled one are told apart by the error only for the log's sake
// and answer the same in HTTP. A row that cannot be written does not turn a
// refusal into a login: it is logged, by identifiers.
func (s *Service) Login(ctx context.Context, login, password, peer string) (string, *store.Session, error) {
	const op = "login"
	keys := loginKeys(login, peer)
	refused := func(reason string, actor string) error {
		s.throttle.fail(keys...)
		s.auditRefused(ctx, actor, reason, peer)
		return ErrBadLogin
	}
	if s.throttle.refused(keys...) {
		s.auditRefused(ctx, "", "throttled", peer)
		return "", nil, ErrLoginThrottled
	}
	login = normalizeLogin(login)
	u, err := s.repo.GetUserByLogin(ctx, login)
	if errors.Is(err, store.ErrNotFound) {
		verifyPassword(dummyHash(), password)
		return "", nil, refused("password", "")
	} else if err != nil {
		return "", nil, wrap(op, err)
	}
	actor := userActor(u)
	if !verifyPassword(u.PasswordHash, password) {
		return "", nil, refused("password", actor)
	}
	if u.DisabledAt != nil {
		return "", nil, refused("disabled", actor)
	}
	token, err := newSessionToken()
	if err != nil {
		return "", nil, wrap(op, err)
	}
	sess, err := s.repo.CreateSession(ctx, u.ID, hashToken(token), DefaultSessionTTL,
		&store.AuditRow{Actor: actor, Action: "session.login"})
	if err != nil {
		return "", nil, wrap(op, err)
	}
	sess.Hash = "" // the store's key stays the store's
	s.throttle.forget(keys...)
	return token, sess, nil
}

// auditRefused records a refused login: an audit row of its own — the
// reason and the peer, the user by its actor when the login exists. A login
// that does not exist is not named in the row: a password typed into the
// login's field would otherwise reach the log (a default taken, P3e).
func (s *Service) auditRefused(ctx context.Context, actor, reason, peer string) {
	detail := map[string]any{"reason": reason}
	if peer != "" {
		detail["peer"] = peer
	}
	raw, _ := json.Marshal(detail) //nolint:errchkjson // a reason and a peer
	if err := s.repo.Audit(ctx, "", actor, "session.login", "", "", raw); err != nil {
		s.logger.Warn("capsa: the audit row of a refused login", "error", err, "reason", reason)
	}
}

// userActor names a user in the audit log: its login, an identifier.
func userActor(u *store.User) string { return "user:" + u.Login }

// newSessionToken makes what the cookie carries: 32 random bytes, base64url.
func newSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SessionToken resolves what a cookie carries into the token the admin API
// admits: ONE read, on the server's clock — a session that ran out, or one
// of a disabled user, is ErrNotFound and ErrUserDisabled as the store
// answers, and an unknown token is ErrNotFound. The token carries the admin
// scope alone and no bundle restriction (a default taken, P3e): `skills` is
// not implied, as it is not for a token. Its id is the session's: a task a
// session claims is held by that session.
func (s *Service) SessionToken(ctx context.Context, token string) (*store.Token, error) {
	const op = "session"
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, store.ErrNotFound
	}
	sess, err := s.repo.GetSession(ctx, hashToken(token))
	if err != nil {
		return nil, wrap(op, err)
	}
	return &store.Token{
		ID: sess.ID, Name: "user:" + sess.UserID, Prefix: "session",
		Scopes: []string{store.ScopeAdmin}, AllBundles: true, CreatedAt: sess.CreatedAt,
	}, nil
}

// UserOfSession answers the user a session's token belongs to, for
// `GET /api/admin/me`: one read more.
func (s *Service) UserOfSession(ctx context.Context, token string) (*store.User, error) {
	sess, err := s.repo.GetSession(ctx, hashToken(strings.TrimSpace(token)))
	if err != nil {
		return nil, wrap("session", err)
	}
	return s.publicUser(ctx, sess.UserID)
}

// Logout ends the session a token carries, with its audit row
// `session.logout` in the request that deletes it — three requests: the
// session, its user (the row names the login, as the login's row does),
// the delete. A token that is unknown is ErrNotFound; one whose session
// ran out is removed as the janitor would remove it, with no row.
func (s *Service) Logout(ctx context.Context, token string) error {
	const op = "logout"
	hash := hashToken(strings.TrimSpace(token))
	sess, err := s.repo.GetSession(ctx, hash)
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrUserDisabled):
		return wrap(op, s.repo.DeleteSession(ctx, hash, nil))
	case err != nil:
		return wrap(op, err)
	}
	// The row names the user as the login's row does — by its login.
	u, err := s.repo.GetUser(ctx, sess.UserID)
	if err != nil {
		return wrap(op, err)
	}
	return wrap(op, s.repo.DeleteSession(ctx, hash, &store.AuditRow{Actor: userActor(u), Action: "session.logout"}))
}

// ---------------------------------------------------------------------------
// Users — the command line's
// ---------------------------------------------------------------------------

// AddUser makes a user. The login is stored in lowercase; one that is
// taken is store.ErrLoginTaken. The audit row `user.add` rides the request.
func (s *Service) AddUser(ctx context.Context, actor, login, password string) (*store.User, error) {
	if !ValidLogin(login) {
		return nil, fmt.Errorf("%w: %d bytes", ErrBadLoginName, len(login))
	}
	if !ValidPassword(password) {
		return nil, ErrBadPassword
	}
	h, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	u, err := s.repo.CreateUser(ctx, normalizeLogin(login), h, &store.AuditRow{Actor: actor, Action: "user.add"})
	if err != nil {
		return nil, wrap("add user", err)
	}
	u.PasswordHash = ""
	return u, nil
}

// ListUsers answers every user, in login order, without a hash.
func (s *Service) ListUsers(ctx context.Context) ([]store.User, error) {
	users, err := s.repo.ListUsers(ctx)
	if err != nil {
		return nil, wrap("list users", err)
	}
	for i := range users {
		users[i].PasswordHash = ""
	}
	return users, nil
}

// SetUserPassword replaces a user's password; the audit row `user.passwd`
// rides the request. The user's sessions live on (a default taken, P3e:
// `capsa user disable` is what ends them).
func (s *Service) SetUserPassword(ctx context.Context, actor, login, password string) error {
	if !ValidPassword(password) {
		return ErrBadPassword
	}
	u, err := s.userByLogin(ctx, login)
	if err != nil {
		return err
	}
	h, err := hashPassword(password)
	if err != nil {
		return err
	}
	return wrap("set user password", s.repo.SetUserPassword(ctx, u.ID, h, &store.AuditRow{Actor: actor, Action: "user.passwd"}))
}

// SetUserDisabled disables a user or enables it again — `user.disable` or
// `user.enable` in the request that changes it — and a disabled user's
// sessions are deleted in the same call, each with a row of its own when
// there were any (`session.delete`). It answers how many sessions went. An
// unknown login is store.ErrNotFound.
func (s *Service) SetUserDisabled(ctx context.Context, actor, login string, disabled bool) (int, error) {
	u, err := s.userByLogin(ctx, login)
	if err != nil {
		return 0, err
	}
	action := "user.enable"
	if disabled {
		action = "user.disable"
	}
	if err := s.repo.SetUserDisabled(ctx, u.ID, disabled, &store.AuditRow{Actor: actor, Action: action}); err != nil {
		return 0, wrap("set user disabled", err)
	}
	if !disabled {
		return 0, nil
	}
	n, err := s.repo.DeleteUserSessions(ctx, u.ID, &store.AuditRow{Actor: actor, Action: "session.delete"})
	return n, wrap("delete user sessions", err)
}

// ExpireSessions is the janitor's pass: the sessions whose end has passed
// are removed, at most a page of them; it answers how many went.
func (s *Service) ExpireSessions(ctx context.Context) (int, error) {
	n, err := s.repo.ExpireSessions(ctx, sessionJanitor)
	return n, wrap("expire sessions", err)
}

func (s *Service) userByLogin(ctx context.Context, login string) (*store.User, error) {
	if !ValidLogin(login) {
		return nil, fmt.Errorf("%w: %d bytes", ErrBadLoginName, len(login))
	}
	u, err := s.repo.GetUserByLogin(ctx, normalizeLogin(login))
	if err != nil {
		return nil, wrap("get user by login", err)
	}
	return u, nil
}

// publicUser answers the user by id, without its hash.
func (s *Service) publicUser(ctx context.Context, id string) (*store.User, error) {
	u, err := s.repo.GetUser(ctx, id)
	if err != nil {
		return nil, wrap("get user", err)
	}
	u.PasswordHash = ""
	return u, nil
}
