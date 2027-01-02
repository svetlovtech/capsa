package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// bundleLister is the listing of bundles the console reads when it makes the first user: the service's
// ListBundles, with its identity and its counts of own bases. The console asks for that one method.
type bundleLister interface {
	ListBundles(ctx context.Context) ([]BundleInfo, error)
}

// console is the console's login — the users, the sessions and the throttle. It holds what its methods read:
// the users' and the audit's families of the store, the logger, the administrator's login as New normalized
// it, the bundles' lister and the groups' source, and the throttle. Nothing of it is *Service: the two are
// fed to it as one-method interfaces.
type console struct {
	repo     store.Users
	audit    store.AuditLog
	logger   *slog.Logger
	envAdmin string
	bundles  bundleLister
	groups   groupSource
	throttle *loginThrottle
}

// newConsole makes the console's login with its throttle. The groups' source is set after the construction
// by New, because the source is the tokens and the tokens are made after the console.
func newConsole(repo store.Users, audit store.AuditLog, logger *slog.Logger, envAdmin string, bundles bundleLister) *console {
	return &console{repo: repo, audit: audit, logger: logger, envAdmin: envAdmin, bundles: bundles,
		throttle: newLoginThrottle()}
}

// The console's login: users, sessions and the throttle.
//
// A password is stored as PBKDF2-HMAC-SHA256 of itself, and a session as the SHA-256 of a random token.
//
// A login is refused, never explained: an unknown login, a wrong password and a disabled user answer the
// same error at the same cost; the audit log alone tells them apart.

const (
	// envAdminActor is the audit actor of the rows the start's assertion writes: the settings' hand,
	// not a person's and not the command line's.
	envAdminActor = "env:admin"
)

var (
	// ErrBadLoginName marks a login outside the grammar.
	ErrBadLoginName = errors.New("capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-'")

	// ErrBadLogin is the one refusal of a login: unknown login, wrong password or disabled user — it says which never.
	ErrBadLogin = errors.New("capsa: the login or the password is wrong")

	// ErrBadRole marks a role outside the two, admin and user.
	ErrBadRole = errors.New("capsa: a role is admin or user")
	// ErrEnvAdmin marks a hand's change to the administrator the environment names, while the settings name one:
	// the account is the setting's to change, and the refusal says which setting.
	ErrEnvAdmin = errors.New("capsa: the administrator named by CAPSA_ADMIN_LOGIN is set by the environment: change the setting")
	// ErrBadLevel marks a level outside the three, read, write and owner.
	ErrBadLevel = errors.New("capsa: a level is read, write or owner")
	// ErrBadToolGroup marks a grant's tool group outside the registry's names (TokenGroups).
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
// outside the registry's names is ErrBadToolGroup.
func grantGroups(groups string, named bool) ([]string, error) {
	if !named || strings.TrimSpace(groups) == "" {
		return nil, nil
	}
	names := TokenGroups()
	seen := map[string]bool{}
	for name := range strings.SplitSeq(groups, ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if !slices.Contains(names, name) {
			return nil, fmt.Errorf("%w, not %q", ErrBadToolGroup, name)
		}
		seen[name] = true
	}
	var out []string
	for _, name := range names { // the catalog's order, whatever order the command gave them in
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

// normalizeLogin is the login as it is stored and looked up: case-insensitive.
func normalizeLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }

// ValidLogin tells whether the login is inside the grammar, which okf defines once (okf.ValidLogin): the login is
// read as the accounts are named — trimmed and lower-case — before it is judged.
func ValidLogin(login string) bool {
	login = normalizeLogin(login)
	return login != "" && okf.ValidLogin(login)
}

// refusedLogin answers ErrBadLoginName with how many bytes the login has, and nil for a login inside the grammar.
func refusedLogin(login string) error {
	if ValidLogin(login) {
		return nil
	}
	return fmt.Errorf("%w: %d bytes", ErrBadLoginName, len(login))
}

// refusedMine is the reservation of task_list's alias (LoginMine), asked wherever an account is made: a login that
// reads mine in any case is refused with its reason, and nil for any other. It is asked of a creation alone — an
// account that stands under the name already is not touched.
func refusedMine(login string) error {
	if normalizeLogin(login) != LoginMine {
		return nil
	}
	// The alias of task_list's assignee: an account under it could not be told from the caller's own account.
	return fmt.Errorf("%w: mine is reserved, it names the caller's own account in task_list's assignee", ErrBadLoginName)
}

// Login checks a login and makes its session. It answers the token the cookie carries — raw, once: the
// store holds its hash alone — and the session. The throttle is asked first, and an attempt it admits is
// counted from that moment: a burst of logins begun together runs no more than the rule's number of
// verifications of a password under one name or from one peer, and the rest is refused before the store
// is asked and the password hashed. What an attempt took is its own until it ends: a failure keeps it, a
// success forgets the failures of its keys and gives back its own — the attempts still being verified
// keep theirs — and an attempt that ends as neither — the store's error, or the right password of a user
// who is closed out — gives it back, to the window it took it from and to no other. A refusal is one read
// and one audit row of its own, with its reason:
// `password`, `disabled` or `throttled`; peer is the caller's address ("" for none). The reason
// `throttled` is written once a window for a key refused in it — the first refusal of the window — and
// the refusals after it, inside the window, write none: a caller that keeps trying behind a proxy grows
// the log by no row of them. A login refused because the throttle's count is full — its name or its
// peer outside it — is written once a minute while the count is full.
//
// The refusal does not say which was wrong (ErrBadLogin). A row that cannot be written does not turn
// a refusal into a login.
func (c *console) Login(ctx context.Context, login, password, peer string) (string, *store.Session, error) {
	const op = "login"
	keys := loginKeys(login, peer)
	spent, first, a := c.throttle.begin(keys...)
	if spent {
		if first {
			c.auditRefused(ctx, "", "throttled", peer)
		}
		return "", nil, ErrLoginThrottled
	}
	refused := func(reason string, actor string) error {
		c.throttle.failed(a)
		c.auditRefused(ctx, actor, reason, peer)
		return ErrBadLogin
	}
	// Neither a failure nor a session — the store that failed, or the right password of a user who is
	// closed out: the attempt gives back what it took, as one that never began.
	uncounted := func(err error) error {
		c.throttle.release(a)
		return err
	}
	login = normalizeLogin(login)
	u, err := c.repo.GetUserByLogin(ctx, login)
	if errors.Is(err, store.ErrNotFound) {
		verifyPassword(dummyHash(), password)
		return "", nil, refused("password", "")
	} else if err != nil {
		return "", nil, uncounted(wrap(op, err))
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
		c.auditRefused(ctx, actor, "no_bundle", peer)
		return "", nil, uncounted(fmt.Errorf("%w: an administrator gives one with \"capsa user bundles %s SLUG,…\"", store.ErrUserNoBundle, u.Login))
	}
	token, err := newSessionToken()
	if err != nil {
		return "", nil, uncounted(wrap(op, err))
	}
	sess, err := c.repo.CreateSession(ctx, u.ID, hashToken(token), DefaultSessionTTL,
		&store.AuditRow{Actor: actor, Action: store.ActionSessionLogin})
	if err != nil {
		return "", nil, uncounted(wrap(op, err))
	}
	sess.Hash = "" // the store's key stays the store's
	c.throttle.forget(a)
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
func (c *console) auditRefused(ctx context.Context, actor, reason, peer string) {
	detail := map[string]any{auditKeyReason: reason}
	if peer != "" {
		detail["peer"] = peer
	}
	raw, _ := json.Marshal(detail) //nolint:errchkjson // a reason and a peer
	if err := c.audit.Audit(ctx, "", actor, store.ActionSessionLogin, "", "", raw); err != nil {
		c.logger.Warn("capsa: the audit row of a refused login", "error", err, "reason", reason)
	}
}

// userActor names a user in the audit log: its login, an identifier.
func userActor(u *store.User) string { return "user:" + u.Login }

// isEnvAdmin says whether login is the administrator the environment names, while the settings name one:
// CAPSA_ADMIN_PASSWORD set and the login theirs. It is read from the configuration at the call — a mark is
// stored nowhere — so with the password unset again the account is an ordinary administrator.
func (c *console) isEnvAdmin(login string) bool {
	return c.envAdmin != "" && normalizeLogin(login) == c.envAdmin
}

// AddUser is a seam the tests read: AddUserAs with the role admin and no base.
func (c *console) AddUser(ctx context.Context, actor, login, password string) (*store.User, error) {
	return c.AddUserAs(ctx, actor, login, password, RoleAdmin, nil)
}

// AddUserAs makes a user with a role and the bases it is given — each a slug, or `slug:level`; a bare slug is
// at write. The login is stored in lowercase; one that is taken is store.ErrLoginTaken. A role outside the two
// is ErrBadRole, a level outside the three is ErrBadLevel, a tool group outside the five is ErrBadToolGroup, a
// slug that is no bundle is ErrNoBundle, and a user of role user with no bundle is store.ErrUserNoBundle — each
// before anything is written. The audit row is `user.add`, with the role and the bases, each with its level and
// the groups it names. The login the environment names the first administrator by, while CAPSA_ADMIN_PASSWORD is
// set, is refused with ErrEnvAdmin: the start's assertion makes that account, and no hand makes it again.
func (c *console) AddUserAs(ctx context.Context, actor, login, password, role string, slugs []string) (*store.User, error) {
	if c.isEnvAdmin(login) {
		return nil, ErrEnvAdmin
	}
	if err := refusedLogin(login); err != nil {
		return nil, err
	}
	if err := refusedMine(login); err != nil {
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
	ids, err := c.grantsBySlug(ctx, role, grants)
	if err != nil {
		return nil, err
	}
	h, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	u, err := c.repo.CreateUserAs(ctx, normalizeLogin(login), h, role, ids, &store.AuditRow{Actor: actor, Action: store.ActionUserAdd,
		Extra: map[string]any{auditKeyLogin: normalizeLogin(login), auditKeyRole: role, auditKeyBundles: grantNames(grants)}})
	if err != nil {
		return nil, wrap("add user", err)
	}
	return withoutHash(u), nil
}

// SetUserRole sets a user's role, admin or user; the audit row `user.role` rides the request, with the login
// and the role. A user given no bundle is not made a user (store.ErrUserNoBundle) and the last admin who can
// sign in is never demoted (store.ErrLastAdmin). A role already the user's writes nothing and no row. The
// administrator the environment names is refused in both directions, its role being the setting's (ErrEnvAdmin).
func (c *console) SetUserRole(ctx context.Context, actor, login, role string) error {
	if c.isEnvAdmin(login) {
		return ErrEnvAdmin
	}
	if !ValidRole(role) {
		return ErrBadRole
	}
	u, err := c.userByLogin(ctx, login)
	if err != nil {
		return err
	}
	if role == store.RoleUser && len(u.Bundles) == 0 {
		return store.ErrUserNoBundle
	}
	return wrap("set user role", c.repo.SetUserRole(ctx, u.ID, role, &store.AuditRow{Actor: actor, Action: store.ActionUserRole,
		Extra: map[string]any{auditKeyLogin: u.Login, auditKeyRole: role}}))
}

// SetUserBundles replaces the bases a user is given — each a slug, `slug:level` or `slug:level:groups`; a bare
// slug is at write; the audit row `user.bundles` rides the request, with the login and the bases, each with its
// level and the groups it names. The same list with the same levels and the same groups again moves nothing and
// writes no row. A slug that is no bundle is ErrNoBundle, a level outside the three is ErrBadLevel and a tool
// group outside the five is ErrBadToolGroup, before anything is written. A user of role user keeps at least
// one: an empty list is store.ErrUserNoBundle. An admin's list may be emptied. A grant is read at the next
// request of a live session: nobody signs in again.
func (c *console) SetUserBundles(ctx context.Context, actor, login string, slugs []string) error {
	grants, err := parseGrants(slugs)
	if err != nil {
		return err
	}
	u, err := c.userByLogin(ctx, login)
	if err != nil {
		return err
	}
	ids, err := c.grantsBySlug(ctx, u.Role, grants)
	if err != nil {
		return err
	}
	return wrap("set user bundles", c.repo.SetUserBundles(ctx, u.ID, ids, &store.AuditRow{Actor: actor, Action: store.ActionUserBundles,
		Extra: map[string]any{auditKeyLogin: u.Login, auditKeyBundles: grantNames(grants)}}))
}

// UserGrants answers the bases a user is given with the level and the tool groups on each, in slug order: what
// `capsa user bundles LOGIN` lists.
func (c *console) UserGrants(ctx context.Context, login string) ([]Grant, error) {
	u, err := c.userByLogin(ctx, login)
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
func (c *console) grantsBySlug(ctx context.Context, role string, grants []Grant) ([]store.Grant, error) {
	if len(grants) == 0 {
		if role == store.RoleUser {
			return nil, store.ErrUserNoBundle
		}
		return nil, nil
	}
	bundles, err := c.bundles.ListBundles(ctx)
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
func (c *console) ListUsers(ctx context.Context) ([]store.User, error) {
	users, err := c.repo.ListUsers(ctx)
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
func (c *console) SetUserPassword(ctx context.Context, actor, login, password string, keepSessions bool) (int, error) {
	if c.isEnvAdmin(login) {
		return 0, ErrEnvAdmin
	}
	if !ValidPassword(password) {
		return 0, ErrBadPassword
	}
	u, err := c.userByLogin(ctx, login)
	if err != nil {
		return 0, err
	}
	h, err := hashPassword(password)
	if err != nil {
		return 0, err
	}
	n, err := c.repo.SetUserPassword(ctx, u.ID, h, keepSessions, &store.AuditRow{Actor: actor, Action: store.ActionUserPasswd})
	return n, wrap("set user password", err)
}

// SetUserDisabled disables a user or enables it again; a disabled user's sessions are deleted in the
// same call, each with a row of its own. It answers how many sessions went. The last admin who can
// sign in is never disabled (store.ErrLastAdmin): nothing is written and the sessions stand — the
// count is the store's, under the admins' rows. Disabling the administrator the environment names
// is refused with ErrEnvAdmin; enabling it is a no-op success — the start's assertion keeps the
// account enabled, and a hand's enable has nothing to do.
func (c *console) SetUserDisabled(ctx context.Context, actor, login string, disabled bool) (int, error) {
	if c.isEnvAdmin(login) {
		if !disabled {
			return 0, nil
		}
		return 0, ErrEnvAdmin
	}
	u, err := c.userByLogin(ctx, login)
	if err != nil {
		return 0, err
	}
	action := store.ActionUserEnable
	if disabled {
		action = store.ActionUserDisable
	}
	if err := c.repo.SetUserDisabled(ctx, u.ID, disabled, &store.AuditRow{Actor: actor, Action: action}); err != nil {
		return 0, wrap("set user disabled", err)
	}
	if !disabled {
		return 0, nil
	}
	n, err := c.repo.DeleteUserSessions(ctx, u.ID, &store.AuditRow{Actor: actor, Action: store.ActionSessionDelete})
	return n, wrap("delete user sessions", err)
}

// AssertEnvAdmin asserts the administrator the environment names, at a start: the account of that login
// exists, is an enabled admin, and its stored hash verifies against the password. A missing account is
// made, a user is made an admin, a disabled one is enabled, and a password that does not verify is
// replaced — the PBKDF2 computed only then. A missing account under the alias of task_list's assignee
// (LoginMine) is refused with ErrBadLoginName, as capsa user add refuses it, and nothing is written; one
// that stands under the name already is asserted as any account. The rows carry the actor env:admin; an
// account already as the settings say writes no row. A store that refuses one of these fails the start
// with its error: the operator asked for the account by the setting.
func (c *console) AssertEnvAdmin(ctx context.Context, login, password string) error {
	const op = "assert the administrator of the environment"
	if err := refusedLogin(login); err != nil {
		return err
	}
	if !ValidPassword(password) {
		return ErrBadPassword
	}
	login = normalizeLogin(login)
	u, err := c.repo.GetUserByLogin(ctx, login)
	if errors.Is(err, store.ErrNotFound) {
		// Made here as capsa user add makes one, under the same reservation: the alias of task_list's assignee names
		// no account. The check is of the creation alone — an account that stands under the name is not refused.
		if err := refusedMine(login); err != nil {
			return err
		}
		h, err := hashPassword(password)
		if err != nil {
			return wrap(op, err)
		}
		if _, err := c.repo.CreateUserAs(ctx, login, h, RoleAdmin, nil, &store.AuditRow{Actor: envAdminActor,
			Action: store.ActionUserAdd, Extra: map[string]any{auditKeyLogin: login, auditKeyRole: RoleAdmin, auditKeyBundles: grantNames(nil)}}); err != nil {
			return wrap(op, err)
		}
		return nil
	}
	if err != nil {
		return wrap(op, err)
	}
	if u.Role != RoleAdmin {
		if err := c.repo.SetUserRole(ctx, u.ID, RoleAdmin, &store.AuditRow{Actor: envAdminActor, Action: store.ActionUserRole,
			Extra: map[string]any{auditKeyLogin: u.Login, auditKeyRole: RoleAdmin}}); err != nil {
			return wrap(op, err)
		}
	}
	if u.DisabledAt != nil {
		if err := c.repo.SetUserDisabled(ctx, u.ID, false, &store.AuditRow{Actor: envAdminActor, Action: store.ActionUserEnable}); err != nil {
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
		if _, err := c.repo.SetUserPassword(ctx, u.ID, h, false, &store.AuditRow{Actor: envAdminActor, Action: store.ActionUserPasswd}); err != nil {
			return wrap(op, err)
		}
	}
	return nil
}

// ExpireSessions is the janitor's pass: the sessions whose end has passed are removed, at most a page of them.
func (c *console) ExpireSessions(ctx context.Context) (int, error) {
	n, err := c.repo.ExpireSessions(ctx, sessionJanitor)
	return n, wrap("expire sessions", err)
}

func (c *console) userByLogin(ctx context.Context, login string) (*store.User, error) {
	if err := refusedLogin(login); err != nil {
		return nil, err
	}
	u, err := c.repo.GetUserByLogin(ctx, normalizeLogin(login))
	if err != nil {
		return nil, wrap("get user by login", err)
	}
	return u, nil
}

// publicUser answers the user by id, without its hash.
func (c *console) publicUser(ctx context.Context, id string) (*store.User, error) {
	u, err := c.repo.GetUser(ctx, id)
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
