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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The console's login: users, sessions and the throttle.
//
// A password is stored as PBKDF2-HMAC-SHA256 of itself, and a session as the SHA-256 of a random token.
//
// A login is refused, never explained: an unknown login, a wrong password and a disabled user answer the
// same error at the same cost; the audit log alone tells them apart.

const (
	// passwordIterations is PBKDF2's count: 600,000 for PBKDF2-HMAC-SHA256 —
	// what the OWASP Password Storage Cheat Sheet recommends (read 2026-12-05).
	passwordIterations = 600_000
	// DefaultSessionTTL is a session's length: twelve hours, absolute — the cookie is not renewed by use.
	DefaultSessionTTL = 12 * time.Hour
	// loginWindow and LoginFailures are the throttle: the fifth failed login of
	// one login, or of one peer, inside the window is refused for the rest of it.
	loginWindow    = time.Minute
	LoginFailures  = 4
	sessionJanitor = 256
	// passwordScheme names the format in the stored string: the scheme's name, not a credential.
	passwordScheme   = "pbkdf2-sha256" //nolint:gosec // a format's name
	saltBytes        = 16
	keyBytes         = 32
	minPasswordBytes = 8
	maxPasswordBytes = 1024
	maxLoginBytes    = 64
	// throttleSweep is where the throttle's map is swept of windows that ended.
	throttleSweep = 1024
	// throttleCap is where the map takes no new key: a caller that keeps
	// inventing login names cannot grow the map past it.
	throttleCap = 4096
	// envAdminActor is the audit actor of the rows the start's assertion writes: the settings' hand,
	// not a person's and not the command line's.
	envAdminActor = "env:admin"
)

var (
	// ErrBadLoginName marks a login outside the grammar.
	ErrBadLoginName = errors.New("capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-'")
	// ErrBadPassword marks a password outside the bounds.
	ErrBadPassword = errors.New("capsa: a password is 8 to 1024 bytes")
	// ErrBadLogin is the one refusal of a login: unknown login, wrong password or disabled user — it says which never.
	ErrBadLogin = errors.New("capsa: the login or the password is wrong")
	// ErrLoginThrottled marks a login refused before its password was looked at: the login or its peer has spent its failures in the minute.
	ErrLoginThrottled = errors.New("capsa: too many failed logins; try again in a minute")
	// ErrBadRole marks a role outside the two, admin and user.
	ErrBadRole = errors.New("capsa: a role is admin or user")
	// ErrEnvAdmin marks a hand's change to the administrator the environment names, while the settings name one:
	// the account is the setting's to change, and the refusal says which setting.
	ErrEnvAdmin = errors.New("capsa: the administrator named by CAPSA_ADMIN_LOGIN is set by the environment: change the setting")
	// ErrBadLevel marks a level outside the three, read, write and owner.
	ErrBadLevel = errors.New("capsa: a level is read, write or owner")
	// ErrBadToolGroup marks a grant's tool group outside the five of TokenGroups.
	ErrBadToolGroup = errors.New("capsa: a tool group is memory, tasks, lint, core or literal")
)

// RoleAdmin and RoleUser name the two roles of a console user: an admin sees the whole installation; a user
// works in the bundles they are given and is refused every route of the whole installation.
const (
	RoleAdmin = store.RoleAdmin
	RoleUser  = store.RoleUser
)

// ValidRole tells whether role is one of the two a user has.
func ValidRole(role string) bool { return role == RoleAdmin || role == RoleUser }

// LevelRead, LevelWrite and LevelOwner name the three levels of a member's grant on a base: at read the base
// is read; at write it is stored in too; at owner it is written and managed.
// LevelRead and LevelWrite are a test's seam: no file of the product reads them — the package names `store`'s —
// and the tests of other packages do, so they stay exported.
const (
	LevelRead  = store.LevelRead
	LevelWrite = store.LevelWrite
	LevelOwner = store.LevelOwner
)

// ValidLevel tells whether level is one of the three a grant has.
func ValidLevel(level string) bool {
	return level == store.LevelRead || level == store.LevelWrite || level == store.LevelOwner
}

// Grant is a member's grant on a base as a command gives it: the base by its slug, the level on it and the tool
// groups they may use there — Groups, empty when the grant names none, which is every group of the installation.
type Grant struct {
	Slug   string   `json:"slug"`
	Level  string   `json:"level"`
	Groups []string `json:"groups,omitempty"`
}

// String is a grant as a command takes it and prints it: `slug:level` when it names every group, and
// `slug:level:<groups>` — apart by commas, in the order of the catalog — when it names some.
func (g Grant) String() string {
	out := g.Slug + ":" + g.Level
	if len(g.Groups) > 0 {
		out += ":" + strings.Join(g.Groups, ",")
	}
	return out
}

// parseGrants reads the bases a user is given as a command gives them: each a slug, a bare one at write — the
// default —, `slug:level` or `slug:level:groups`, the groups apart by commas; trimmed, without a repeat and
// without the empty ones, in their order. A grant's groups are in the order of the catalog. A level outside the
// three is ErrBadLevel, and a tool group outside the five is ErrBadToolGroup.
func parseGrants(list []string) ([]Grant, error) {
	out := make([]Grant, 0, len(list))
	for _, item := range list {
		slug, rest, _ := strings.Cut(strings.TrimSpace(item), ":")
		if slug == "" {
			continue
		}
		level, groups, named := strings.Cut(rest, ":")
		if level == "" {
			level = store.LevelWrite
		}
		if !ValidLevel(level) {
			return nil, fmt.Errorf("%w, not %q", ErrBadLevel, level)
		}
		if !slices.ContainsFunc(out, func(g Grant) bool { return g.Slug == slug }) {
			own, err := grantGroups(groups, named)
			if err != nil {
				return nil, err
			}
			out = append(out, Grant{Slug: slug, Level: level, Groups: own})
		}
	}
	return out, nil
}

// grantGroups reads the groups of a grant as a command gives them: apart by commas, trimmed, the empty names
// dropped, without a repeat and in the order of the catalog; nil — every group — where none is named. A name
// outside the five is ErrBadToolGroup.
func grantGroups(groups string, named bool) ([]string, error) {
	if !named || strings.TrimSpace(groups) == "" {
		return nil, nil
	}
	seen := map[string]bool{}
	for name := range strings.SplitSeq(groups, ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if !slices.Contains(TokenGroups, name) {
			return nil, fmt.Errorf("%w, not %q", ErrBadToolGroup, name)
		}
		seen[name] = true
	}
	var out []string
	for _, name := range TokenGroups { // the catalog's order, whatever order the command gave them in
		if seen[name] {
			out = append(out, name)
		}
	}
	return out, nil
}

// grantNames is a list of grants in the form a command prints them, in slug order: the same bases given in
// another order read the same in an audit row.
func grantNames(grants []Grant) []string {
	sorted := slices.Clone(grants)
	slices.SortFunc(sorted, func(a, b Grant) int { return strings.Compare(a.Slug, b.Slug) })
	out := make([]string, 0, len(sorted))
	for _, g := range sorted {
		out = append(out, g.String())
	}
	return out
}

// hashPassword makes what the store holds for a password:
// `pbkdf2-sha256$<iterations>$<salt>$<key>`, salt and key base64url.
func hashPassword(password string) (string, error) {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password salt: %w", err)
	}
	return pbkdf2Encoded(password, salt, passwordIterations)
}

func pbkdf2Encoded(password string, salt []byte, iter int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, keyBytes)
	if err != nil {
		return "", fmt.Errorf("password hash: %w", err)
	}
	return passwordScheme + "$" + strconv.Itoa(iter) + "$" +
		base64.RawURLEncoding.EncodeToString(salt) + "$" + base64.RawURLEncoding.EncodeToString(key), nil
}

// dummyHash is the hash an unknown login is checked against: the work of a wrong password is done for
// a login that does not exist, so the time of a refusal tells nothing. Empty when it could not be made.
var dummyHash = sync.OnceValue(func() string {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return ""
	}
	h, _ := pbkdf2Encoded("", salt, passwordIterations)
	return h
})

// verifyPassword tells whether password is the one the stored string was made of. A stored string that
// is not the scheme's costs the same work and refuses; the count is read from the string and bounded.
func verifyPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != passwordScheme {
		_, _ = pbkdf2.Key(sha256.New, password, []byte("capsa: no such hash"), passwordIterations, keyBytes)
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		_, _ = pbkdf2.Key(sha256.New, password, []byte("capsa: no such hash"), passwordIterations, keyBytes)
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

// normalizeLogin is the login as it is stored and looked up: case-insensitive.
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

// refusedLogin answers ErrBadLoginName with how many bytes the login has, and nil for a login inside the grammar.
func refusedLogin(login string) error {
	if ValidLogin(login) {
		return nil
	}
	return fmt.Errorf("%w: %d bytes", ErrBadLoginName, len(login))
}

// ValidPassword tells whether the password is inside the bounds.
func ValidPassword(password string) bool {
	return len(password) >= minPasswordBytes && len(password) <= maxPasswordBytes
}

// loginThrottle counts failed logins per key — a login, a peer — in memory, on an injectable clock. The
// LoginFailures-th failure inside loginWindow refuses until the window ends, and a refusal writes nothing
// to the count. The state is one process's: replicas throttle apart.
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
	return now.Sub(f.since) < loginWindow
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

// Login checks a login and makes its session. It answers the token the cookie carries — raw, once: the
// store holds its hash alone — and the session. A refusal is one read and one audit row of its own, with
// its reason: `password`, `disabled` or `throttled`; peer is the caller's address ("" for none).
//
// The refusal does not say which was wrong (ErrBadLogin). A row that cannot be written does not turn
// a refusal into a login.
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
	if u.Role == store.RoleUser && len(u.Bundles) == 0 {
		// A user given no bundle — the cascade took the last one — is closed out, and the refusal says why:
		// the password was right, so the throttle counts nothing.
		s.auditRefused(ctx, actor, "no_bundle", peer)
		return "", nil, fmt.Errorf("%w: an administrator gives one with \"capsa user bundles %s SLUG,…\"", store.ErrUserNoBundle, u.Login)
	}
	token, err := newSessionToken()
	if err != nil {
		return "", nil, wrap(op, err)
	}
	sess, err := s.repo.CreateSession(ctx, u.ID, hashToken(token), DefaultSessionTTL,
		&store.AuditRow{Actor: actor, Action: store.ActionSessionLogin})
	if err != nil {
		return "", nil, wrap(op, err)
	}
	sess.Hash = "" // the store's key stays the store's
	s.throttle.forget(keys...)
	return token, sess, nil
}

// Keys of an audit row's detail that more than one file of the package writes.
const (
	auditKeyBundles = "bundles"
	auditKeyLogin   = "login"
	auditKeyPrefix  = "prefix"
	auditKeyReason  = "reason"
	auditKeyRole    = "role"
	auditKeyScopes  = "scopes"
	auditKeySlug    = "slug"
)

// auditRefused records a refused login: an audit row with the reason and the peer, the user by its actor
// when the login exists. A login that does not exist is not named in the row: a password typed into
// the login's field would otherwise reach the log.
func (s *Service) auditRefused(ctx context.Context, actor, reason, peer string) {
	detail := map[string]any{auditKeyReason: reason}
	if peer != "" {
		detail["peer"] = peer
	}
	raw, _ := json.Marshal(detail) //nolint:errchkjson // a reason and a peer
	if err := s.repo.Audit(ctx, "", actor, store.ActionSessionLogin, "", "", raw); err != nil {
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

// SessionToken resolves what a cookie carries into the token the admin API admits: ONE read, on the
// server's clock. The token is named by the session's user as the session carries it — the login. A route
// naming no base, it is the union of the member's grants; SessionOn is the read a route's own base narrows.
// A test's seam: no route reads it — the product's read is SessionOn — and a test of another package does, so
// it stays exported.
func (s *Service) SessionToken(ctx context.Context, token string) (*store.Token, error) {
	tok, _, err := s.SessionOn(ctx, token, "")
	return tok, err
}

// SessionOn resolves what a cookie carries for a request: ONE read, on the server's clock — the token the
// admin API admits and the session it was built from. The token is built with the route's base in view. A
// route naming a base (slug, from its path) gets the member's level on that base: the scopes of the level over
// that base alone, and ErrNoBundle when the member is not given it — as an unknown base is, so the token
// learns no slug it was not given. A route naming none gets the union: read always, write when some grant is
// at write or owner, over the granted bases. The token carries the
// caller's tool groups — the grant's on a route naming a base, what the grants share on one naming none, every
// group for an admin — and HoldsGroup is the door that holds them to a route's. An admin's session is the admin scope over every base, whatever
// the route names. Read at every request, so a level or the groups changed are seen at the next one.
func (s *Service) SessionOn(ctx context.Context, token, slug string) (*store.Token, *store.Session, error) {
	const op = "session"
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil, store.ErrNotFound
	}
	sess, err := s.repo.GetSession(ctx, hashToken(token))
	if err != nil {
		return nil, nil, wrap(op, err)
	}
	if sess.Role == store.RoleUser && len(sess.Grants) == 0 {
		return nil, nil, wrap(op, store.ErrUserDisabled) // closed out: an empty list is every bundle, and is never one
	}
	tok := sessionToken(sess)
	if slug != "" {
		tok, err = tokenOn(tok, sess, slug)
		if err != nil {
			return nil, nil, err
		}
	}
	return tok, sess, nil
}

// tokenOn narrows a session's token to the base a route names: the member's level and the grant's tool groups
// on it, over that base alone. An admin's token stands as it is: every base is theirs, and every group.
func tokenOn(tok *store.Token, sess *store.Session, slug string) (*store.Token, error) {
	if tok.HasScope(store.ScopeAdmin) {
		return tok, nil
	}
	for _, g := range sess.Grants {
		if g.Slug != slug {
			continue
		}
		tok.Scopes, tok.AllBundles, tok.BundleIDs = scopesOfLevel(g.Level), false, []string{g.ID}
		tok.ToolGroups = nil // every group, where the grant names none
		if len(g.Groups) > 0 {
			tok.ToolGroups = g.Groups
		}
		return tok, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrNoBundle, slug)
}

// scopesOfLevel is what a level lets a member do on a base, in the names of the scopes: read at read; read
// and write at write and at owner.
func scopesOfLevel(level string) []string {
	switch level {
	case store.LevelWrite, store.LevelOwner:
		return []string{store.ScopeRead, store.ScopeWrite}
	default:
		return []string{store.ScopeRead}
	}
}

// groupsShared is what the grants of a session share, for a route that names no base: a group every grant
// gives. A grant that names none gives every group on its base, so it limits nothing and takes nothing
// from the answer; where every grant names none, the answer is nil, every group. One grant narrowed is
// enough: a token that reached every group beside it would reach a group that grant withholds. The grants
// are met as holdsGroup reads them, never by their names alone: a list narrowed to core gives no memory,
// so where one grant in view is, the meet names core and gives no memory; where every grant gives memory
// and they share no other name, the answer is memory by name. It is never an empty list: at the HTTP door
// an empty list is none but memory, and in a catalog every group of the installation.
func groupsShared(grants []store.Grant) []string {
	var out []string
	narrowed := false
	for _, g := range grants {
		if len(g.Groups) == 0 {
			continue
		}
		narrowed = narrowed || !holdsGroup(g.Groups, groupMemory)
		if out == nil {
			out = slices.Clone(g.Groups)
			continue
		}
		out = slices.DeleteFunc(out, func(name string) bool { return !slices.Contains(g.Groups, name) })
	}
	if out == nil {
		if len(grants) == 0 {
			return []string{groupMemory}
		}
		return nil
	}
	if len(out) > 0 && (!narrowed || slices.Contains(out, groupCore)) {
		return out // read as it stands: the names every grant gives, and memory where none is narrowed
	}
	if len(out) == 0 && !narrowed {
		return []string{groupMemory}
	}
	return append([]string{groupCore}, out...)
}

// sessionToken is what a session's cookie becomes — the session is a token, read with the user's grants at
// every request. An admin's: the admin scope alone and no bundle restriction, and every group. A user's: the
// read and write scopes over the user's bundles alone, and no admin — every check that holds for a
// bundle-restricted token holds for it — with the tool groups the grants share. Its id is the session's, so a task a session claims is held by that session. It is named
// `user:<login>` when the session carries its user's login and `user:<uuid>` when it does not: the
// absence of the property is the default.
func sessionToken(sess *store.Session) *store.Token {
	name := "user:" + sess.UserID
	if sess.UserLogin != "" {
		name = "user:" + sess.UserLogin
	}
	tok := &store.Token{
		ID: sess.ID, Name: name, Prefix: "session", CreatedAt: sess.CreatedAt,
		Scopes: []string{store.ScopeAdmin}, AllBundles: true,
	}
	if sess.Role == store.RoleUser {
		ids := make([]string, 0, len(sess.Grants))
		scopes := []string{store.ScopeRead}
		for _, g := range sess.Grants {
			ids = append(ids, g.ID)
			if g.Level != store.LevelRead {
				scopes = []string{store.ScopeRead, store.ScopeWrite}
			}
		}
		tok.Scopes, tok.AllBundles, tok.BundleIDs, tok.ToolGroups = scopes, false, ids, groupsShared(sess.Grants)
	}
	return tok
}

// HoldsGroup is the door of the tool groups on the HTTP API — the one for a bearer token and for a session:
// whether the caller may use a route of the group. memory is never refused: a caller that holds a base reads
// it. Another group is held when the installation's groups and the caller's own — a token's ToolGroups, the
// groups of a session's grant — both name it: a grant may name a group CAPSA_TOOLS leaves out, and at the door
// it is as a token's, which is shown no tool of a group the installation has off. A caller's own list that is
// empty is every group of the installation. A route of no group — the console's own — refuses nobody.
func (s *Service) HoldsGroup(tok *store.Token, group string) bool {
	if group == "" || group == groupMemory {
		return true
	}
	if !holdsGroup(s.ToolGroups(), group) {
		return false
	}
	if tok == nil || tok.ToolGroups == nil {
		return true
	}
	return holdsGroup(tok.ToolGroups, group)
}

// holdsGroup says whether a list of groups names group: a list that holds memory holds core, and memory is in
// every list but the one narrowed to core.
func holdsGroup(list []string, group string) bool {
	memory := slices.Contains(list, groupMemory) || !slices.Contains(list, groupCore)
	switch group {
	case groupMemory:
		return memory
	case groupCore:
		return memory || slices.Contains(list, groupCore)
	}
	return slices.Contains(list, group)
}

// UserOfSession answers the user a session's token belongs to, for `GET /api/admin/me`.
func (s *Service) UserOfSession(ctx context.Context, token string) (*store.User, error) {
	sess, err := s.repo.GetSession(ctx, hashToken(strings.TrimSpace(token)))
	if err != nil {
		return nil, wrap("session", err)
	}
	return s.publicUser(ctx, sess.UserID)
}

// Logout ends the session a token carries, with its audit row `session.logout` in the request that
// deletes it. A token that is unknown is ErrNotFound; one whose session ran out is removed, with no row.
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
	return wrap(op, s.repo.DeleteSession(ctx, hash, &store.AuditRow{Actor: userActor(u), Action: store.ActionSessionLogout}))
}

// isEnvAdmin says whether login is the administrator the environment names, while the settings name one:
// CAPSA_ADMIN_PASSWORD set and the login theirs. It is read from the configuration at the call — a mark is
// stored nowhere — so with the password unset again the account is an ordinary administrator.
func (s *Service) isEnvAdmin(login string) bool {
	return s.cfg.EnvAdmin != "" && normalizeLogin(login) == s.cfg.EnvAdmin
}

// AddUser is a seam the tests read: AddUserAs with the role admin and no base.
func (s *Service) AddUser(ctx context.Context, actor, login, password string) (*store.User, error) {
	return s.AddUserAs(ctx, actor, login, password, RoleAdmin, nil)
}

// AddUserAs makes a user with a role and the bases it is given — each a slug, or `slug:level`; a bare slug is
// at write. The login is stored in lowercase; one that is taken is store.ErrLoginTaken. A role outside the two
// is ErrBadRole, a level outside the three is ErrBadLevel, a tool group outside the five is ErrBadToolGroup, a
// slug that is no bundle is ErrNoBundle, and a user of role user with no bundle is store.ErrUserNoBundle — each
// before anything is written. The audit row is `user.add`, with the role and the bases, each with its level and
// the groups it names. The login the environment names the first administrator by, while CAPSA_ADMIN_PASSWORD is
// set, is refused with ErrEnvAdmin: the start's assertion makes that account, and no hand makes it again.
func (s *Service) AddUserAs(ctx context.Context, actor, login, password, role string, slugs []string) (*store.User, error) {
	if s.isEnvAdmin(login) {
		return nil, ErrEnvAdmin
	}
	if err := refusedLogin(login); err != nil {
		return nil, err
	}
	if !ValidPassword(password) {
		return nil, ErrBadPassword
	}
	if !ValidRole(role) {
		return nil, ErrBadRole
	}
	grants, err := parseGrants(slugs)
	if err != nil {
		return nil, err
	}
	ids, err := s.grantsBySlug(ctx, role, grants)
	if err != nil {
		return nil, err
	}
	h, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	u, err := s.repo.CreateUserAs(ctx, normalizeLogin(login), h, role, ids, &store.AuditRow{Actor: actor, Action: store.ActionUserAdd,
		Extra: map[string]any{auditKeyLogin: normalizeLogin(login), auditKeyRole: role, auditKeyBundles: grantNames(grants)}})
	if err != nil {
		return nil, wrap("add user", err)
	}
	return withoutHash(u), nil
}

// SetUserRole sets a user's role, admin or user; the audit row `user.role` rides the request, with the login
// and the role. A user given no bundle is not made a user (store.ErrUserNoBundle) and the last admin is never
// demoted (store.ErrLastAdmin). A role already the user's writes nothing and no row. The administrator the
// environment names is refused in both directions, its role being the setting's (ErrEnvAdmin).
func (s *Service) SetUserRole(ctx context.Context, actor, login, role string) error {
	if s.isEnvAdmin(login) {
		return ErrEnvAdmin
	}
	if !ValidRole(role) {
		return ErrBadRole
	}
	u, err := s.userByLogin(ctx, login)
	if err != nil {
		return err
	}
	if role == store.RoleUser && len(u.Bundles) == 0 {
		return store.ErrUserNoBundle
	}
	return wrap("set user role", s.repo.SetUserRole(ctx, u.ID, role, &store.AuditRow{Actor: actor, Action: store.ActionUserRole,
		Extra: map[string]any{auditKeyLogin: u.Login, auditKeyRole: role}}))
}

// SetUserBundles replaces the bases a user is given — each a slug, `slug:level` or `slug:level:groups`; a bare
// slug is at write; the audit row `user.bundles` rides the request, with the login and the bases, each with its
// level and the groups it names. The same list with the same levels and the same groups again moves nothing and
// writes no row. A slug that is no bundle is ErrNoBundle, a level outside the three is ErrBadLevel and a tool
// group outside the five is ErrBadToolGroup, before anything is written. A user of role user keeps at least
// one: an empty list is store.ErrUserNoBundle. An admin's list may be emptied. A grant is read at the next
// request of a live session: nobody signs in again.
func (s *Service) SetUserBundles(ctx context.Context, actor, login string, slugs []string) error {
	grants, err := parseGrants(slugs)
	if err != nil {
		return err
	}
	u, err := s.userByLogin(ctx, login)
	if err != nil {
		return err
	}
	ids, err := s.grantsBySlug(ctx, u.Role, grants)
	if err != nil {
		return err
	}
	return wrap("set user bundles", s.repo.SetUserBundles(ctx, u.ID, ids, &store.AuditRow{Actor: actor, Action: store.ActionUserBundles,
		Extra: map[string]any{auditKeyLogin: u.Login, auditKeyBundles: grantNames(grants)}}))
}

// UserGrants answers the bases a user is given with the level and the tool groups on each, in slug order: what
// `capsa user bundles LOGIN` lists.
func (s *Service) UserGrants(ctx context.Context, login string) ([]Grant, error) {
	u, err := s.userByLogin(ctx, login)
	if err != nil {
		return nil, err
	}
	out := make([]Grant, 0, len(u.Bundles))
	for _, g := range u.Bundles {
		out = append(out, Grant{Slug: g.Slug, Level: g.Level, Groups: g.Groups})
	}
	return out, nil
}

// grantsBySlug resolves the bases of a grant to the bundles' ids, each with its level and its tool groups. A slug that is no
// bundle is ErrNoBundle, and a user of role user given none is store.ErrUserNoBundle — both before anything
// is written. The list is read once, whole: a slug is found by it as a token's is.
func (s *Service) grantsBySlug(ctx context.Context, role string, grants []Grant) ([]store.Grant, error) {
	if len(grants) == 0 {
		if role == store.RoleUser {
			return nil, store.ErrUserNoBundle
		}
		return nil, nil
	}
	bundles, err := s.ListBundles(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolve the bundles of a user: %w", err)
	}
	ids := make([]store.Grant, 0, len(grants))
	for _, g := range grants {
		found := false
		for i := range bundles {
			if bundles[i].Slug == g.Slug {
				ids = append(ids, store.Grant{ID: bundles[i].ID, Level: g.Level, Groups: g.Groups})
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("%w: %s", ErrNoBundle, g.Slug)
		}
	}
	return ids, nil
}

// ListUsers answers every user, in login order, without a hash.
func (s *Service) ListUsers(ctx context.Context) ([]store.User, error) {
	users, err := s.repo.ListUsers(ctx)
	if err != nil {
		return nil, wrap("list users", err)
	}
	for i := range users {
		withoutHash(&users[i])
	}
	return users, nil
}

// SetUserPassword replaces a user's password and ends every session of the user — in the same transaction
// as the hash, so a password changed for fear of a leak closes what the old one opened — unless
// keepSessions is set: a rotation by a script keeps them. The audit row `user.passwd` rides the request and
// carries how many sessions ended and `keep_sessions`: never a password, never a hash. It answers how many
// sessions ended. The password of the administrator the environment names is the setting's, refused with
// ErrEnvAdmin.
func (s *Service) SetUserPassword(ctx context.Context, actor, login, password string, keepSessions bool) (int, error) {
	if s.isEnvAdmin(login) {
		return 0, ErrEnvAdmin
	}
	if !ValidPassword(password) {
		return 0, ErrBadPassword
	}
	u, err := s.userByLogin(ctx, login)
	if err != nil {
		return 0, err
	}
	h, err := hashPassword(password)
	if err != nil {
		return 0, err
	}
	n, err := s.repo.SetUserPassword(ctx, u.ID, h, keepSessions, &store.AuditRow{Actor: actor, Action: store.ActionUserPasswd})
	return n, wrap("set user password", err)
}

// SetUserDisabled disables a user or enables it again; a disabled user's sessions are deleted in the
// same call, each with a row of its own. It answers how many sessions went. Disabling the
// administrator the environment names is refused with ErrEnvAdmin; enabling it is a no-op success —
// the start's assertion keeps the account enabled, and a hand's enable has nothing to do.
func (s *Service) SetUserDisabled(ctx context.Context, actor, login string, disabled bool) (int, error) {
	if s.isEnvAdmin(login) {
		if !disabled {
			return 0, nil
		}
		return 0, ErrEnvAdmin
	}
	u, err := s.userByLogin(ctx, login)
	if err != nil {
		return 0, err
	}
	action := store.ActionUserEnable
	if disabled {
		action = store.ActionUserDisable
	}
	if err := s.repo.SetUserDisabled(ctx, u.ID, disabled, &store.AuditRow{Actor: actor, Action: action}); err != nil {
		return 0, wrap("set user disabled", err)
	}
	if !disabled {
		return 0, nil
	}
	n, err := s.repo.DeleteUserSessions(ctx, u.ID, &store.AuditRow{Actor: actor, Action: store.ActionSessionDelete})
	return n, wrap("delete user sessions", err)
}

// AssertEnvAdmin asserts the administrator the environment names, at a start: the account of that login
// exists, is an enabled admin, and its stored hash verifies against the password. A missing account is
// made, a user is made an admin, a disabled one is enabled, and a password that does not verify is
// replaced — the PBKDF2 computed only then. The rows carry the actor env:admin; an account already as
// the settings say writes no row. A store that refuses one of these fails the start with its error:
// the operator asked for the account by the setting.
func (s *Service) AssertEnvAdmin(ctx context.Context, login, password string) error {
	const op = "assert the administrator of the environment"
	if err := refusedLogin(login); err != nil {
		return err
	}
	if !ValidPassword(password) {
		return ErrBadPassword
	}
	login = normalizeLogin(login)
	u, err := s.repo.GetUserByLogin(ctx, login)
	if errors.Is(err, store.ErrNotFound) {
		h, err := hashPassword(password)
		if err != nil {
			return wrap(op, err)
		}
		if _, err := s.repo.CreateUserAs(ctx, login, h, RoleAdmin, nil, &store.AuditRow{Actor: envAdminActor,
			Action: store.ActionUserAdd, Extra: map[string]any{auditKeyLogin: login, auditKeyRole: RoleAdmin, auditKeyBundles: grantNames(nil)}}); err != nil {
			return wrap(op, err)
		}
		return nil
	}
	if err != nil {
		return wrap(op, err)
	}
	if u.Role != RoleAdmin {
		if err := s.repo.SetUserRole(ctx, u.ID, RoleAdmin, &store.AuditRow{Actor: envAdminActor, Action: store.ActionUserRole,
			Extra: map[string]any{auditKeyLogin: u.Login, auditKeyRole: RoleAdmin}}); err != nil {
			return wrap(op, err)
		}
	}
	if u.DisabledAt != nil {
		if err := s.repo.SetUserDisabled(ctx, u.ID, false, &store.AuditRow{Actor: envAdminActor, Action: store.ActionUserEnable}); err != nil {
			return wrap(op, err)
		}
	}
	// The verification is one PBKDF2 of its own; the hash for the store is made only where it refused.
	if !verifyPassword(u.PasswordHash, password) {
		h, err := hashPassword(password)
		if err != nil {
			return wrap(op, err)
		}
		// The sessions of that account end with the password, as a password changed by a hand ends them.
		if _, err := s.repo.SetUserPassword(ctx, u.ID, h, false, &store.AuditRow{Actor: envAdminActor, Action: store.ActionUserPasswd}); err != nil {
			return wrap(op, err)
		}
	}
	return nil
}

// ExpireSessions is the janitor's pass: the sessions whose end has passed are removed, at most a page of them.
func (s *Service) ExpireSessions(ctx context.Context) (int, error) {
	n, err := s.repo.ExpireSessions(ctx, sessionJanitor)
	return n, wrap("expire sessions", err)
}

func (s *Service) userByLogin(ctx context.Context, login string) (*store.User, error) {
	if err := refusedLogin(login); err != nil {
		return nil, err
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
	return withoutHash(u), nil
}

// withoutHash is a user as it is answered: without the hash the store holds for its password.
func withoutHash(u *store.User) *store.User {
	u.PasswordHash = ""
	return u
}
