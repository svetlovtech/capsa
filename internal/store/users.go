package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// Users and sessions: the console's login — in
// the same store. A user is a login, unique by index, and the hash of a
// password; a session is a token of capsa's own, bound to its user, known
// to its holder by the SHA-256 of what it carries and never stored raw.
//
// The hashing is not the store's. The service hashes a password with
// PBKDF2-HMAC-SHA256 and verifies it; the store holds the string it made
// (`pbkdf2-sha256$600000$<salt>$<dk>`) and compares nothing. The same goes
// for a session's token: the service hashes what the cookie carries, and
// the store looks the hash up. Neither hash is ever logged, and neither is
// JSON: a User and a Session answer without them.
//
// A disabled user is returned as it is, with DisabledAt: the service
// refuses, the store does not hide. One exception is made where the store
// judges anyway — GetSession reads a session live on the server's clock,
// and refuses one whose user is disabled in the same read.
//
// Time is the server's (doc.go, rule 6): a user's and a session's instants
// are set in the request, and a session's end is the request's clock plus
// its ttl — `ExprTimestamp().Add(ms)`, as a lease's end is.

// User is one account of the console's login. PasswordHash is what the
// service made of the password; it is held and never read, and never JSON.
type User struct {
	ID           string     `json:"id"`
	Login        string     `json:"login"`
	PasswordHash string     `json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	DisabledAt   *time.Time `json:"disabled_at,omitempty"`
}

// Session is one login of a user. Hash is the SHA-256 hex of the token its
// holder carries, and never JSON. UserLogin is the login of its user as it
// stood when the session was made, copied from the user by the request that
// made it; a Session without it — the absence is the default — has a token
// named by the user's id.
type Session struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	UserLogin  string     `json:"user_login,omitempty"`
	Hash       string     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
}

// ErrLoginTaken marks a user that was not created: the login is another
// user's already — read so before the write, or refused by the unique
// index when two creators raced.
var ErrLoginTaken = errors.New("capsa: the login is taken")

// ErrUserDisabled marks a session that was refused because its user is
// disabled: the session is there and has not run out, and answers nobody.
var ErrUserDisabled = errors.New("capsa: the user is disabled")

// userProps and sessionProps are what a read of the two nodes asks of them.
var (
	userProps    = []string{"id", "login", "password_hash", propCreatedAt, "disabled_at"}
	sessionProps = []string{"id", "user_id", "user_login", "hash", propCreatedAt, "expires_at", "last_seen_at"}
)

func userOf(row *Row) (*User, error) {
	u := &User{
		ID:           row.Str("id"),
		Login:        row.Str("login"),
		PasswordHash: row.Str("password_hash"),
		CreatedAt:    row.Time(propCreatedAt),
		DisabledAt:   row.TimePtr("disabled_at"),
	}
	return u, row.Err()
}

func sessionOf(row *Row) (*Session, error) {
	s := &Session{
		ID:         row.Str("id"),
		UserID:     row.Str("user_id"),
		UserLogin:  row.Str("user_login"),
		Hash:       row.Str("hash"),
		CreatedAt:  row.Time(propCreatedAt),
		ExpiresAt:  row.Time("expires_at"),
		LastSeenAt: row.TimePtr("last_seen_at"),
	}
	return s, row.Err()
}

// user is one user by an indexed property, ErrNotFound when there is none.
func (r *Repo) user(ctx context.Context, prop, value, op string) (*User, error) {
	row, found, err := r.One(ctx, helixdb.LabelUser, prop, value, userProps...)
	if err != nil {
		return nil, opErr(op, err)
	}
	if !found {
		return nil, ErrNotFound
	}
	u, err := userOf(row)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return u, nil
}

// takenFrom says whether a failed create was refused by the login's unique
// index — two creators raced between the read and the write, and the index
// decided — and answers ErrLoginTaken for it. Any other error passes: a
// violation of another index is a caller's bug.
func takenFrom(err error) error {
	var violated *UniqueViolationError
	if errors.As(err, &violated) && violated.Index == helixdb.IdxUserLogin {
		return ErrLoginTaken
	}
	return err
}

// CreateUser stores a user and, when audit is given, records its row in the
// same request — the row names the user by its id, as its path. The login
// is read first: one that is taken is refused with ErrLoginTaken before
// anything is written, and a creator that raced another is refused the
// same way by the login's unique index. passwordHash is held as it is
// given: the store never reads it.
func (r *Repo) CreateUser(ctx context.Context, login, passwordHash string, audit *AuditRow) (*User, error) {
	const op = "create user"
	if _, err := r.GetUserByLogin(ctx, login); err == nil {
		return nil, ErrLoginTaken
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	u := &User{ID: newUUID(), Login: login, PasswordHash: passwordHash}
	w := newWrite("create_user")
	name := w.Str("_login", login)
	w.Lookup("_taken", helixdb.LabelUser, "login", name)
	w.Create("u", "_taken", helixdb.LabelUser, helix.Props{
		helix.Prop("id", w.Str("_id", u.ID)),
		helix.Prop("login", name),
		helix.Prop("password_hash", w.Str("_hash", passwordHash)),
		helix.Prop(propCreatedAt, now()),
	})
	// The server's clock set created_at: read it in the same request.
	w.Project("made", "u", propCreatedAt)
	if audit != nil {
		w.CounterIf("u", helixdb.AuditCounter)
		w.AuditIf("u", *audit, nil, u.ID, audit.Extra)
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, takenFrom(err))
	}
	made, _, err := ans.Row("made")
	if err != nil {
		return nil, fmt.Errorf("%s: the user's creation time did not come back: %w", op, err)
	}
	if made == nil {
		// The lane was refused: the login was taken between the read and
		// the write, and the index had nothing to refuse.
		return nil, ErrLoginTaken
	}
	if err := made.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	u.CreatedAt = made.Time(propCreatedAt)
	return u, nil
}

// GetUser returns the user by id. A disabled user is returned with
// DisabledAt set.
func (r *Repo) GetUser(ctx context.Context, id string) (*User, error) {
	return r.user(ctx, "id", id, "get user")
}

// GetUserByLogin returns the user by its login — the read a login begins
// with. A disabled user is returned with DisabledAt set.
func (r *Repo) GetUserByLogin(ctx context.Context, login string) (*User, error) {
	return r.user(ctx, "login", login, "get user by login")
}

// ListUsers returns every user in login order — a native page on the
// login's range index, one bound from the low end: the login's unique index
// serves an equality alone. Disabled users are included.
func (r *Repo) ListUsers(ctx context.Context) ([]User, error) {
	const op = "list users"
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelUser).After("login", "").Asc("login").Props(userProps...))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	users := make([]User, len(rows))
	for i := range rows {
		u, err := userOf(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		users[i] = *u
	}
	return users, nil
}

// SetUserPassword replaces the hash a user's password is held by and, when
// audit is given, records its row in the same request. The old hash is
// overwritten and never read. An unknown id is ErrNotFound.
func (r *Repo) SetUserPassword(ctx context.Context, id, passwordHash string, audit *AuditRow) error {
	const op = "set user password"
	w := newWrite("set_user_password")
	w.Lookup("_u", helixdb.LabelUser, "id", w.Str("_id", id))
	w.Set("s", "_u", "_u", helix.Props{helix.Prop("password_hash", w.Str("_hash", passwordHash))})
	if audit != nil {
		w.CounterIf("s", helixdb.AuditCounter)
		w.AuditIf("s", *audit, nil, id, audit.Extra)
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if !ans.Has("_u") {
		return ErrNotFound
	}
	return nil
}

// SetUserDisabled disables a user — `disabled_at` is the server's clock —
// or enables it again, and when audit is given records its row in the same
// request. A user already in the state asked for is not an error and
// writes no row: the lane carries the change alone, so `disabled_at` keeps
// the first time. An unknown id is ErrNotFound.
func (r *Repo) SetUserDisabled(ctx context.Context, id string, disabled bool, audit *AuditRow) error {
	const op = "set user disabled"
	w := newWrite("set_user_disabled")
	w.Lookup("_u", helixdb.LabelUser, "id", w.Str("_id", id))
	var lane helix.Predicate
	var sets helix.Props
	var removes []string
	if disabled {
		lane, sets = helix.PredIsNull("disabled_at"), helix.Props{helix.Prop("disabled_at", now())}
	} else {
		lane, removes = helix.PredHasKey("disabled_at"), []string{"disabled_at"}
	}
	w.When("u", "_u", Of("_u", lane))
	w.Set("s", "u", "u", sets, removes...)
	if audit != nil {
		w.CounterIf("s", helixdb.AuditCounter)
		w.AuditIf("s", *audit, nil, id, audit.Extra)
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if !ans.Has("_u") {
		return ErrNotFound
	}
	return nil
}

// CreateSession stores a session of the user and, when audit is given,
// records its row in the same request — the row's path is the user's id.
// `expires_at` is the request's clock plus ttl, set by the server as a
// lease's end is: created and read back in one request, on one clock. The
// session carries its user's login (`user_login`), taken from the user the
// request looks up: it stands in the session's own row, so the token a
// cookie becomes is named by it in the one read of the session. An unknown
// user is ErrNotFound; the user's state is not judged here — the service
// refuses a disabled one, and GetSession refuses its sessions.
func (r *Repo) CreateSession(ctx context.Context, userID, hash string, ttl time.Duration, audit *AuditRow) (*Session, error) {
	const op = "create session"
	s := &Session{ID: newUUID(), UserID: userID, Hash: hash}
	w := newWrite("create_session")
	owner := w.Str("_user", userID)
	ms := w.I64("_ms", ttl.Milliseconds())
	w.Lookup("_u", helixdb.LabelUser, "id", owner)
	w.When("s", "_u", helix.G().N(helix.NodeVar("_u")).AddN(helixdb.LabelSession, helix.Props{
		helix.Prop("id", w.Str("_id", s.ID)),
		helix.Prop("user_id", owner),
		helix.Prop("user_login", helix.ExprProp("login")), // the user looked up above
		helix.Prop("hash", w.Str("_hash", hash)),
		helix.Prop(propCreatedAt, now()),
		helix.Prop("expires_at", now().Add(ms.Expr())),
	}))
	w.Edge("e", "s", "_u", helixdb.EdgeHasSession, "s", nil)
	// The server's clock set the two times: read them, and the login it
	// copied, in the same request.
	w.Project("made", "s", propCreatedAt, "expires_at", "user_login")
	if audit != nil {
		w.CounterIf("s", helixdb.AuditCounter)
		w.AuditIf("s", *audit, nil, userID, audit.Extra)
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	made, _, err := ans.Row("made")
	if err != nil {
		return nil, fmt.Errorf("%s: the session's times did not come back: %w", op, err)
	}
	if made == nil {
		return nil, ErrNotFound
	}
	if err := made.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	s.CreatedAt, s.ExpiresAt = made.Time(propCreatedAt), made.Time("expires_at")
	s.UserLogin = made.Str("user_login")
	return s, nil
}

// GetSession resolves a session by the hash of what its holder sent: the
// read behind every request to the admin API with a cookie. It is ONE read.
// The session is judged live on the server's clock in the request — one
// that has run out is not returned, as a lease is judged — and refused, in
// the same read, when its user is disabled (ErrUserDisabled). An unknown
// hash and a ran-out session are both ErrNotFound: to its holder the
// session is simply gone.
func (r *Repo) GetSession(ctx context.Context, hash string) (*Session, error) {
	const op = "get session"
	q := helix.ReadQuery("get_session")
	h := q.ParamString("hash", hash)
	// A node stream: the projection and the owner's read both start from it.
	q.VarAs("s", helix.G().NWithLabelWhere(helixdb.LabelSession,
		helix.SourceAnd(helix.SourceEq("hash", h), helix.PredGt("expires_at", now()))))
	q.VarAs("view", helix.G().N(helix.NodeVar("s")).ValueMap(sessionProps...))
	q.VarAs("owner", helix.G().N(helix.NodeVar("s")).In(helixdb.EdgeHasSession).ValueMap("id", "disabled_at"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("s", "view", "owner"), &out); err != nil {
		return nil, opErr(op, err)
	}
	rows, err := Rows(out["view"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	owners, err := Rows(out["owner"])
	if err != nil {
		return nil, fmt.Errorf("%s: the user: %w", op, err)
	}
	if len(owners) == 0 {
		return nil, fmt.Errorf("%s: the session has no user", op)
	}
	if owners[0].Has("disabled_at") {
		return nil, ErrUserDisabled
	}
	if err := owners[0].Err(); err != nil {
		return nil, fmt.Errorf("%s: the user: %w", op, err)
	}
	s, err := sessionOf(&rows[0])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return s, nil
}

// TouchSession records a use of the session: `last_seen_at` is the
// server's clock, and nothing else moves. A missing hash is not an error.
func (r *Repo) TouchSession(ctx context.Context, hash string) error {
	w := newWrite("touch_session")
	w.Lookup("_s", helixdb.LabelSession, "hash", w.Str("_hash", hash))
	w.Set("s", "_s", "_s", helix.Props{helix.Prop("last_seen_at", now())})
	if _, err := r.Send(ctx, w); err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// DeleteSession removes a session by the hash of what its holder sent —
// the logout — with its edge, and when audit is given records its row in
// the same request, before the drop: a lane is empty once its nodes are
// dropped (concepts_delete.go). An unknown hash is ErrNotFound. Nothing is
// judged: a session that ran out is deleted like a live one.
func (r *Repo) DeleteSession(ctx context.Context, hash string, audit *AuditRow) error {
	const op = "delete session"
	w := newWrite("delete_session")
	w.Lookup("_s", helixdb.LabelSession, "hash", w.Str("_hash", hash))
	w.Project("was", "_s", "id")
	if audit != nil {
		w.CounterIf("_s", helixdb.AuditCounter)
		w.AuditIf("_s", *audit, nil, "", audit.Extra)
	}
	w.DropNodes("gone", "_s", "_s")
	ans, err := r.Send(ctx, w)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if !ans.Has("was") {
		return ErrNotFound
	}
	return nil
}

// DeleteUserSessions removes every session of the user, with their edges —
// what a disabled user is left with — and when audit is given records one
// row in the same request, before the drop, only when something was
// dropped. It answers how many went. A user without sessions is no error.
func (r *Repo) DeleteUserSessions(ctx context.Context, userID string, audit *AuditRow) (int, error) {
	const op = "delete user sessions"
	w := newWrite("delete_user_sessions")
	w.Lookup("_s", helixdb.LabelSession, "user_id", w.Str("_user", userID))
	w.Project("was", "_s", "id")
	if audit != nil {
		w.CounterIf("_s", helixdb.AuditCounter)
		w.AuditIf("_s", *audit, nil, userID, audit.Extra)
	}
	w.DropNodes("gone", "_s", "_s")
	ans, err := r.Send(ctx, w)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	return ans.Len("was"), nil
}

// ExpireSessions is the janitor's step: up to limit sessions whose
// `expires_at` has passed are removed, the ones that ran out first first,
// and it answers how many went. It is ONE request on one snapshot: the page
// is the limit sessions that end first — read through the range index, by a
// bound that is a parameter, the only bound the engine serves from it (a
// bound of the request's clock is a scan of the label) — and the lane keeps
// of them those that ran out on the server's clock, as a lease is judged. So
// nothing is deleted before its end whatever clock the caller keeps, and a
// live session is never taken: the sessions that ran out sort before every
// live one. No audit row: a session is not content, and its end is not a
// decision.
func (r *Repo) ExpireSessions(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	const op = "expire sessions"
	w := newWrite("expire_sessions")
	// Any session ends before the end of time: the bound excludes nothing,
	// and the limit stops the read.
	w.Bind("old", helix.G().NWithLabelWhere(helixdb.LabelSession,
		helix.SourceLt("expires_at", w.I64("_bound", math.MaxInt64))).
		OrderBy("expires_at", helix.OrderAsc).Limit(w.I64("_limit", int64(limit))))
	w.When("stale", "old", Of("old", helix.PredLte("expires_at", now())))
	w.Project("was", "stale", propID)
	w.DropNodes("gone", "stale", "stale")
	ans, err := r.Send(ctx, w)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	return ans.Len("was"), nil
}
