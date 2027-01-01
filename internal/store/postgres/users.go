package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Users and sessions: the console's login. The store holds the hash of a password and the hash of a session's
// token as they are given and compares nothing: PBKDF2 and the comparison are the service's. Neither hash
// reaches a log line, an error or an answer (store.User, store.Session).
//
// Time is the database's clock. A session's two times are written by one statement from one reading of now(),
// and a session is judged where it is read, on the same clock. A user's id and a session's id are uuids the
// database makes, in the form every API hands out.

// idxUserLogin is the unique index of the logins: its violation is a login that is taken. sessions_by_hash, the
// session's, refuses a session made twice under one hash, a caller's bug: its refusal is the index's own.
const idxUserLogin = "users_by_login"

// userColumns is what every read of a user selects, in scanUser's order: the user's row with its role, and the
// bundles it is given — id, slug, the level and the tool groups on each, in slug order — read under the primary
// key of user_bundles. A grant's groups are an array, empty where the grant names none: scanUser reads it as nil,
// which is every group.
const userColumns = `id, login, password_hash, created_at, disabled_at, role, (SELECT COALESCE(json_agg(json_build_object('id', b.id, 'slug', b.slug, 'level', ub.level, 'groups', ub.tool_groups) ORDER BY b.slug), '[]'::json)
		FROM user_bundles ub JOIN bundles b ON b.id = ub.bundle_id WHERE ub.user_id = users.id)`

// sessionColumns is what a stored session answers, in scanSession's order. A session's data holds the login of
// its user as it stood when the session was made, so the one read of a session names its token. The two last
// are the user's grants as they stand where the session is read — the role and the bundles it is given with
// the level and the tool groups on each, and an empty list is none — so a grant given, taken or moved to another
// level is seen at the next request, with no new login. A grant carries the base's slug: a route names its base by it, and the
// session's token is built from the one read. grantsOfInserted is for the RETURNING of the session's own
// insert, grantsOfJoined for the read beside its user.
const (
	grantsOfInserted = `(SELECT usr.role FROM users usr WHERE usr.id = sessions.user_id),
		(SELECT COALESCE(json_agg(json_build_object('id', b.id, 'slug', b.slug, 'level', ub.level, 'groups', ub.tool_groups) ORDER BY b.id), '[]'::json)
			FROM user_bundles ub JOIN bundles b ON b.id = ub.bundle_id WHERE ub.user_id = sessions.user_id)`
	grantsOfJoined = `u.role, (SELECT COALESCE(json_agg(json_build_object('id', b.id, 'slug', b.slug, 'level', ub.level, 'groups', ub.tool_groups) ORDER BY b.id), '[]'::json)
		FROM user_bundles ub JOIN bundles b ON b.id = ub.bundle_id WHERE ub.user_id = u.id)`

	sessionColumns = `id, user_id, data->>'user_login', hash, created_at, expires_at, last_seen_at, ` + grantsOfInserted
)

// getSessionSQL resolves a session in one statement, live on the database's clock, beside its user's state and
// grants. The read goes through the unique index of the hash.
const getSessionSQL = `SELECT s.id, s.user_id, s.data->>'user_login', s.hash, s.created_at, s.expires_at, s.last_seen_at, ` + grantsOfJoined + `,
		u.disabled_at FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.hash = $1 AND s.expires_at > now()`

// expireSQL is the janitor's statement: one page of the sessions that ran out, those that ended first at the
// head, and they go together. The page is read through the index of expires_at, stopped by the limit, and every
// row is deleted by its address: the delete never reads the table, whatever its size. A live session is never
// in the page. A row that moved between the page and the delete is left for the next one.
const expireSQL = `DELETE FROM sessions WHERE ctid = ANY (ARRAY (
		SELECT ctid FROM sessions WHERE expires_at <= now() ORDER BY expires_at, id LIMIT $1))`

// scanUser decodes one row of userColumns: the user as it is stored, its times the database's, in UTC.
func scanUser(scan func(dest ...any) error) (*store.User, error) {
	var (
		u        store.User
		disabled sql.NullTime
	)
	var bundles []byte
	if err := scan(&u.ID, &u.Login, &u.PasswordHash, &u.CreatedAt, &disabled, &u.Role, &bundles); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(bundles, &u.Bundles); err != nil {
		return nil, fmt.Errorf("the bundles of a user: %w", err)
	}
	noEmptyGroups(u.Bundles)
	u.CreatedAt = utc(u.CreatedAt)
	if disabled.Valid {
		at := utc(disabled.Time)
		u.DisabledAt = &at
	}
	return &u, nil
}

// scanSession decodes one row of sessionColumns: the session as it is stored, its times the database's, in UTC.
func scanSession(scan func(dest ...any) error) (*store.Session, error) {
	var (
		s      store.Session
		seen   sql.NullTime
		grants []byte
	)
	if err := scan(&s.ID, &s.UserID, &s.UserLogin, &s.Hash, &s.CreatedAt, &s.ExpiresAt, &seen, &s.Role, &grants); err != nil {
		return nil, err
	}
	if s.Role == "" {
		s.Role = store.RoleAdmin // the absence of the property is the admin's
	}
	if len(grants) > 0 {
		var given []store.Grant
		if err := json.Unmarshal(grants, &given); err != nil {
			return nil, fmt.Errorf("the grants of a session's user: %w", err)
		}
		if len(given) > 0 {
			s.Grants = given // none is nil, never an empty list: an empty list is every bundle
		}
		noEmptyGroups(s.Grants)
	}
	s.CreatedAt, s.ExpiresAt = utc(s.CreatedAt), utc(s.ExpiresAt)
	if seen.Valid {
		at := utc(seen.Time)
		s.LastSeenAt = &at
	}
	return &s, nil
}

// noEmptyGroups reads a grant's groups as the store's contract has them: a grant that names none carries nil,
// never an empty list — the absence of the property is every group of the installation.
func noEmptyGroups(grants []store.Grant) {
	for i := range grants {
		if len(grants[i].Groups) == 0 {
			grants[i].Groups = nil
		}
	}
}

// loginTaken answers ErrLoginTaken for a violation of the login's unique index. Anything else passes as it is:
// already the store's own error.
func loginTaken(err error) error {
	var violated *store.UniqueViolationError
	if errors.As(err, &violated) && violated.Index == idxUserLogin {
		return store.ErrLoginTaken
	}
	return err
}

// CreateUser stores a user as an admin, given no bundle — the way every user was made before roles were
// recorded (CreateUserAs is the way with a role and bundles).
func (s *Store) CreateUser(ctx context.Context, login, passwordHash string, audit *store.AuditRow) (*store.User, error) {
	return s.CreateUserAs(ctx, login, passwordHash, store.RoleAdmin, nil, audit)
}

// CreateUserAs stores a user with a role and the bases it is given, each with its level — one transaction, so
// no user of role user stands without a bundle (ErrUserNoBundle, refused before anything is written) — and,
// when audit is given, records its row in the same transaction: the row names the user by its id. Six creators
// of one login leave one user. The login is read first, and one that is taken is refused with ErrLoginTaken
// before anything is written; between that read and the write another creator may land, and the login's unique
// index refuses the loser the same way. passwordHash is held as it is given. A grant whose bundle is not stored
// gets no row and no error: the service refuses an unknown slug before it comes here. A grant with no level is
// written at write and with every group — the column's defaults.
func (s *Store) CreateUserAs(ctx context.Context, login, passwordHash, role string, grants []store.Grant, audit *store.AuditRow) (*store.User, error) {
	const op = "create user"
	if role == store.RoleUser && len(grants) == 0 {
		return nil, store.ErrUserNoBundle
	}
	if _, err := s.GetUserByLogin(ctx, login); err == nil {
		return nil, store.ErrLoginTaken
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	var made *store.User
	err := s.transact(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, `INSERT INTO users (id, login, password_hash, created_at, role)
			VALUES (gen_random_uuid()::text, $1, $2, now(), $3) RETURNING id`, login, passwordHash, role).Scan(&id)
		if err != nil {
			return loginTaken(mapErr(err))
		}
		if len(grants) > 0 {
			given, err := grantsJSON(grants)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO user_bundles (user_id, bundle_id, level, tool_groups)
				SELECT $1, g.id, g.level, g.groups FROM `+grantsGiven+` ON CONFLICT DO NOTHING`, id, given); err != nil {
				return mapErr(err)
			}
		}
		if audit != nil {
			if err := auditRow(ctx, tx, *audit, nil, id, audit.Extra); err != nil {
				return err
			}
		}
		made, err = scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id).Scan)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrLoginTaken) {
			return nil, store.ErrLoginTaken
		}
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	s.wakeFeed()
	return made, nil
}

// grantsGiven is what a statement reads a list of grants through: json_to_recordset names its columns.
const grantsGiven = `json_to_recordset($2::json) AS g(id text, level text, groups text[])`

// grantJSON is one grant as grantsJSON writes it.
type grantJSON struct {
	ID     string   `json:"id"`
	Level  string   `json:"level"`
	Groups []string `json:"groups"`
}

// grantsJSON is a list of grants as one JSON value a statement reads together — the ids, the levels and the
// groups on each: a repeat of an id is left out (the first stands), write where the grant carries no level and
// an empty list where it carries no group — the column's defaults. An empty list of groups reaches the statement
// as an empty array, never as NULL.
func grantsJSON(grants []store.Grant) ([]byte, error) {
	out := make([]grantJSON, 0, len(grants))
	seen := make(map[string]bool, len(grants))
	for _, g := range grants {
		if seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		level := g.Level
		if level == "" {
			level = store.LevelWrite
		}
		out = append(out, grantJSON{ID: g.ID, Level: level, Groups: append([]string{}, g.Groups...)})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("the grants of a user: %w", err)
	}
	return b, nil
}

// ableAdmins is the check of the last admin who can sign in, and the two writes that can take one away — a
// demotion and a disabling — stand behind it: the admins who can sign in, of the role admin and not disabled,
// are locked in id order and counted where they stand, so two requests that would each take one away leave one.
// A row another request demoted or disabled meanwhile fails the condition again, on the row as that request
// left it, and is not counted. The count is of the rows under the lock, never of the snapshot the statement began
// with. Under READ COMMITTED a waited row is judged again as its holder left it; under a stricter level the wait
// is a serialization failure and nothing is written — never an administrator taken away uncounted.
const ableAdmins = `WITH admins AS (SELECT id FROM users WHERE role = 'admin' AND disabled_at IS NULL ORDER BY id FOR UPDATE)`

// setUserRoleSQL changes the role of one user, under ableAdmins: a demotion moves only where another admin who
// can sign in stands, or where the user is not one — a disabled admin's demotion takes nobody able away — and a
// user is made only where a bundle is given. A row that needs no change (the role is the one asked) moves nothing.
const setUserRoleSQL = ableAdmins + ` UPDATE users SET role = $2 WHERE id = $1 AND role <> $2
	AND ($2 <> 'user' OR users.disabled_at IS NOT NULL OR (SELECT count(*) FROM admins) > 1)
	AND ($2 <> 'user' OR EXISTS (SELECT 1 FROM user_bundles ub WHERE ub.user_id = users.id))`

// SetUserRole sets a user's role and, when audit is given, its row in the same transaction. A user already in
// the role asked for is no error: nothing is written and no row. The last admin who can sign in is never
// demoted — ErrLastAdmin — and role user is given only to a user that holds a bundle: ErrUserNoBundle. An
// unknown id is ErrNotFound.
func (s *Store) SetUserRole(ctx context.Context, id, role string, audit *store.AuditRow) error {
	return s.set(ctx, "set user role", audit, id, func(q querier) (bool, error) {
		n, err := rowsMoved(q.ExecContext(ctx, setUserRoleSQL, id, role))
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
		// Nothing moved: the user is not there, was in that role already, or was refused.
		var current string
		var given bool
		err = q.QueryRowContext(ctx, `SELECT role, EXISTS (SELECT 1 FROM user_bundles ub WHERE ub.user_id = users.id) FROM users WHERE id = $1`, id).
			Scan(&current, &given)
		if errors.Is(err, sql.ErrNoRows) {
			return false, store.ErrNotFound
		}
		if err != nil {
			return false, mapErr(err)
		}
		switch {
		case current == role:
			return false, nil
		case role == store.RoleUser && !given:
			return false, store.ErrUserNoBundle
		default:
			return false, store.ErrLastAdmin
		}
	})
}

// setUserBundlesSQL replaces the grants of one user in one statement: a row outside the list goes, a row of the
// list that stands not comes in, and the answer is how many moved — the same list again moves nothing, so no
// audit row is written for it. Its parts read one snapshot and never meet: a row goes only when it is outside the
// list, moves to another level or to other groups only when it stands inside it, and comes in only when it is
// missing from it. The groups are compared as arrays: the service writes a grant's groups in one order, the
// catalog's.
const setUserBundlesSQL = `WITH given AS (SELECT * FROM ` + grantsGiven + `),
	gone AS (
		DELETE FROM user_bundles WHERE user_id = $1 AND NOT (bundle_id = ANY(ARRAY(SELECT id FROM given))) RETURNING 1),
	moved AS (
		UPDATE user_bundles ub SET level = g.level, tool_groups = g.groups FROM given g
		WHERE ub.user_id = $1 AND ub.bundle_id = g.id AND (ub.level <> g.level OR ub.tool_groups <> g.groups) RETURNING 1),
	added AS (
		INSERT INTO user_bundles (user_id, bundle_id, level, tool_groups)
		SELECT $1, b.id, g.level, g.groups FROM given g JOIN bundles b ON b.id = g.id
		ON CONFLICT DO NOTHING RETURNING 1)
	SELECT (SELECT count(*) FROM gone) + (SELECT count(*) FROM moved) + (SELECT count(*) FROM added)`

// SetUserBundles replaces the bases a user is given, each with its level and its tool groups, and, when audit is
// given, writes its row in the same transaction when something moved; the same list with the same levels and the
// same groups again moves nothing. An unknown id is ErrNotFound, and a grant whose bundle is not stored gets no
// row: the service refuses an unknown slug before it comes here. A grant with no level is written at write, and
// one with no group with every group. A user of role user keeps at least one — an empty list is refused with
// ErrUserNoBundle, before anything is written. An admin's list may be emptied: the grants do nothing under admin.
func (s *Store) SetUserBundles(ctx context.Context, id string, grants []store.Grant, audit *store.AuditRow) error {
	return s.set(ctx, "set user bundles", audit, id, func(q querier) (bool, error) {
		var role string
		err := q.QueryRowContext(ctx, `SELECT role FROM users WHERE id = $1`, id).Scan(&role)
		if errors.Is(err, sql.ErrNoRows) {
			return false, store.ErrNotFound
		}
		if err != nil {
			return false, mapErr(err)
		}
		if role == store.RoleUser && len(grants) == 0 {
			return false, store.ErrUserNoBundle
		}
		given, err := grantsJSON(grants) // an empty list reaches the statement as [], never as NULL
		if err != nil {
			return false, err
		}
		var moved int
		if err := q.QueryRowContext(ctx, setUserBundlesSQL, id, given).Scan(&moved); err != nil {
			return false, mapErr(err)
		}
		return moved > 0, nil
	})
}

// GetUser returns the user by id. A disabled user is returned with DisabledAt set; an unknown one is ErrNotFound.
func (s *Store) GetUser(ctx context.Context, id string) (*store.User, error) {
	return s.user(ctx, "get user", `id`, id)
}

// GetUserByLogin returns the user by its login: the read a login begins with.
func (s *Store) GetUserByLogin(ctx context.Context, login string) (*store.User, error) {
	return s.user(ctx, "get user by login", `login`, login)
}

// user is one user by an indexed column; one that is not there is ErrNotFound.
func (s *Store) user(ctx context.Context, op, by, value string) (*store.User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE `+by+` = $1`, value).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return u, nil
}

// ListUsers returns every user in login order, disabled users among them. The read has no bound: it is the
// listing of the whole table, in the byte order of the login's index.
func (s *Store) ListUsers(ctx context.Context) ([]store.User, error) {
	const op = "list users"
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY login`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	users := make([]store.User, 0, 8)
	for rows.Next() {
		u, err := scanUser(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		users = append(users, *u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return users, nil
}

// set writes one user's change and, when audit is given, its row in the same transaction: the row names the user
// by its id, and a user that is not there gets no row. A change that found nothing to write (changed false) is
// no error and writes no row.
func (s *Store) set(ctx context.Context, op string, audit *store.AuditRow, id string, write func(querier) (changed bool, err error)) error {
	if audit == nil {
		if _, err := write(s.db); err != nil {
			return userErr(op, err)
		}
		return nil
	}
	err := s.transact(ctx, func(tx *sql.Tx) error {
		changed, err := write(tx)
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}
		return auditRow(ctx, tx, *audit, nil, id, audit.Extra)
	})
	if err != nil {
		return userErr(op, err)
	}
	s.wakeFeed()
	return nil
}

// userErr names the operation in an error, and leaves ErrNotFound as it is.
func userErr(op string, err error) error {
	if err == nil || errors.Is(err, store.ErrNotFound) {
		return err
	}
	return fmt.Errorf("%s: %w", op, err)
}

// rowsMoved is how many rows a write moved.
func rowsMoved(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, mapErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, mapErr(err)
	}
	return n, nil
}

// SetUserPassword replaces the hash a user's password is held by and, unless keepSessions is set, ends every
// session of the user: both in one transaction, under one audit row when audit is given, whose detail carries
// how many sessions ended and `keep_sessions`. A row that cannot be written takes the hash and the sessions back
// with it. The old hash is overwritten and never read. An unknown id is ErrNotFound and writes nothing. It
// answers how many sessions ended.
func (s *Store) SetUserPassword(ctx context.Context, id, passwordHash string, keepSessions bool, audit *store.AuditRow) (int, error) {
	const op = "set user password"
	var ended int
	err := s.transact(ctx, func(tx *sql.Tx) error {
		n, err := rowsMoved(tx.ExecContext(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, id, passwordHash))
		if err != nil {
			return err
		}
		if n == 0 {
			return store.ErrNotFound
		}
		if !keepSessions {
			n, err = rowsMoved(tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1`, id))
			if err != nil {
				return err
			}
			ended = int(n)
		}
		if audit == nil {
			return nil
		}
		detail := map[string]any{"sessions_ended": ended, "keep_sessions": keepSessions}
		maps.Copy(detail, audit.Extra)
		return auditRow(ctx, tx, *audit, nil, id, detail)
	})
	if err != nil {
		return 0, userErr(op, err)
	}
	if audit != nil {
		s.wakeFeed()
	}
	return ended, nil
}

// setUserDisabledSQL closes a user's door or opens it again, and a door is closed under ableAdmins: only where
// another admin who can sign in stands, or where the user is not one. The write stands only where the state is the
// other one.
const setUserDisabledSQL = ableAdmins + ` UPDATE users SET disabled_at = CASE WHEN $2 THEN now() ELSE NULL END
	WHERE id = $1 AND (disabled_at IS NULL) = $2
	AND (NOT $2 OR users.role <> 'admin' OR (SELECT count(*) FROM admins) > 1)`

// SetUserDisabled disables a user, disabled_at being the database's clock, or enables it again. A user already
// in the state asked for is no error: nothing is written, no row, and disabled_at keeps its first time. The last
// admin who can sign in is never disabled — ErrLastAdmin; a door is never refused on opening. An unknown id is
// ErrNotFound.
func (s *Store) SetUserDisabled(ctx context.Context, id string, disabled bool, audit *store.AuditRow) error {
	return s.set(ctx, "set user disabled", audit, id, func(q querier) (bool, error) {
		n, err := rowsMoved(q.ExecContext(ctx, setUserDisabledSQL, id, disabled))
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
		// Nothing moved: the user is not there, was in that state already, or was refused — an enabled admin
		// whose door was asked closed.
		var isDisabled bool
		err = q.QueryRowContext(ctx, `SELECT disabled_at IS NOT NULL FROM users WHERE id = $1`, id).Scan(&isDisabled)
		if errors.Is(err, sql.ErrNoRows) {
			return false, store.ErrNotFound
		}
		if err != nil {
			return false, mapErr(err)
		}
		if isDisabled == disabled {
			return false, nil
		}
		return false, store.ErrLastAdmin
	})
}

// CreateSession stores a session of the user and, when audit is given, records its row in the same transaction:
// the row names the user by its id. One statement writes the session: its two times come from one reading of
// the database's clock, the end being the start plus ttl, and its user's login is copied from the user's row.
// An unknown user is ErrNotFound. The user's state is not judged here.
func (s *Store) CreateSession(ctx context.Context, userID, hash string, ttl time.Duration, audit *store.AuditRow) (*store.Session, error) {
	const op = "create session"
	insert := func(q querier) (*store.Session, error) {
		sess, err := scanSession(q.QueryRowContext(ctx, `INSERT INTO sessions (id, user_id, hash, created_at, expires_at, data)
			SELECT gen_random_uuid()::text, u.id, $1, now(), now() + $2::bigint * interval '1 microsecond', jsonb_build_object('user_login', u.login)
			FROM users u WHERE u.id = $3
			RETURNING `+sessionColumns, hash, ttl.Microseconds(), userID).Scan)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		if err != nil {
			return nil, mapErr(err)
		}
		return sess, nil
	}
	if audit == nil {
		sess, err := insert(s.db)
		if err != nil {
			return nil, userErr(op, err)
		}
		return sess, nil
	}
	var made *store.Session
	err := s.transact(ctx, func(tx *sql.Tx) error {
		sess, err := insert(tx)
		if err != nil {
			return err
		}
		if err := auditRow(ctx, tx, *audit, nil, userID, audit.Extra); err != nil {
			return err
		}
		made = sess
		return nil
	})
	if err != nil {
		return nil, userErr(op, err)
	}
	s.wakeFeed()
	return made, nil
}

// GetSession resolves a session by the hash of what its holder sent: ONE statement, the read behind every
// request to the admin API with a cookie. It is judged live on the database's clock where it is read: a
// session that ran out and an unknown hash are both ErrNotFound. Its user disabled, it is refused in the same
// statement: ErrUserDisabled — and a user of role user who holds no bundle (the cascade took the last one) is
// closed out the same way. The session answers its user's role and the user's grants as they stand there, the
// base's slug and the level on each.
func (s *Store) GetSession(ctx context.Context, hash string) (*store.Session, error) {
	const op = "get session"
	var disabled sql.NullTime
	sess, err := scanSession(func(dest ...any) error {
		return s.db.QueryRowContext(ctx, getSessionSQL, hash).Scan(append(dest, &disabled)...)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if disabled.Valid || (sess.Role == store.RoleUser && len(sess.Grants) == 0) {
		return nil, store.ErrUserDisabled
	}
	return sess, nil
}

// TouchSession records a use of the session: last_seen_at is the database's clock, and nothing else moves. A
// hash that is not there is no error.
func (s *Store) TouchSession(ctx context.Context, hash string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = now() WHERE hash = $1`, hash); err != nil {
		return fmt.Errorf("touch session: %w", mapErr(err))
	}
	return nil
}

// DeleteSession removes a session by the hash of what its holder sent, the logout. Nothing is judged: a session
// that ran out is deleted like a live one. When audit is given its row stands in the transaction of the delete.
// An unknown hash is ErrNotFound.
func (s *Store) DeleteSession(ctx context.Context, hash string, audit *store.AuditRow) error {
	const op = "delete session"
	err := s.transact(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, `DELETE FROM sessions WHERE hash = $1 RETURNING id`, hash).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return mapErr(err)
		}
		if audit != nil {
			return auditRow(ctx, tx, *audit, nil, "", audit.Extra)
		}
		return nil
	})
	if err != nil {
		return userErr(op, err)
	}
	if audit != nil {
		s.wakeFeed()
	}
	return nil
}

// DeleteUserSessions removes every session of the user, the ones that ran out among them, and, when audit is
// given and something went, writes one row in the same transaction: it names the user by its id. It answers how
// many went. A user without sessions is no error.
func (s *Store) DeleteUserSessions(ctx context.Context, userID string, audit *store.AuditRow) (int, error) {
	const op = "delete user sessions"
	var gone int
	err := s.transact(ctx, func(tx *sql.Tx) error {
		n, err := rowsMoved(tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID))
		if err != nil {
			return err
		}
		gone = int(n)
		if n == 0 || audit == nil {
			return nil
		}
		return auditRow(ctx, tx, *audit, nil, userID, audit.Extra)
	})
	if err != nil {
		return 0, userErr(op, err)
	}
	if audit != nil {
		s.wakeFeed()
	}
	return gone, nil
}

// ExpireSessions is the janitor's step: up to limit sessions whose end the database's clock has passed are
// removed, the ones that ended first at the head, and it answers how many went. One statement on one snapshot:
// a live session is never taken. No audit row: a session's end is not a decision.
func (s *Store) ExpireSessions(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	const op = "expire sessions"
	n, err := rowsMoved(s.db.ExecContext(ctx, expireSQL, limit))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	return int(n), nil
}
