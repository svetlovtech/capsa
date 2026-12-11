package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

// userColumns is what every read of a user selects, in scanUser's order.
const userColumns = `id, login, password_hash, created_at, disabled_at`

// sessionColumns is what a stored session answers, in scanSession's order. A session's data holds the login of
// its user as it stood when the session was made, so the one read of a session names its token.
const sessionColumns = `id, user_id, data->>'user_login', hash, created_at, expires_at, last_seen_at`

// getSessionSQL resolves a session in one statement, live on the database's clock, beside its user's state.
// The read goes through the unique index of the hash.
const getSessionSQL = `SELECT s.id, s.user_id, s.data->>'user_login', s.hash, s.created_at, s.expires_at, s.last_seen_at, u.disabled_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.hash = $1 AND s.expires_at > now()`

// expireSQL is the janitor's statement: one page of the sessions that ran out, those that ended first at the
// head, and they go together. The page is read through the index of expires_at, stopped by the limit, and every
// row is deleted by its address: the delete never reads the table, whatever its size. A live session is never
// in the page. A row that moved between the page and the delete is left for the next one.
const expireSQL = `DELETE FROM sessions WHERE ctid = ANY (ARRAY (
		SELECT ctid FROM sessions WHERE expires_at <= now() ORDER BY expires_at, id LIMIT $1))`

// userDB is what the users' statements ask of: the pool, or the transaction of a write that records itself.
type userDB interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// scanUser decodes one row of userColumns: the user as it is stored, its times the database's, in UTC.
func scanUser(scan func(dest ...any) error) (*store.User, error) {
	var (
		u        store.User
		disabled sql.NullTime
	)
	if err := scan(&u.ID, &u.Login, &u.PasswordHash, &u.CreatedAt, &disabled); err != nil {
		return nil, err
	}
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
		s    store.Session
		seen sql.NullTime
	)
	if err := scan(&s.ID, &s.UserID, &s.UserLogin, &s.Hash, &s.CreatedAt, &s.ExpiresAt, &seen); err != nil {
		return nil, err
	}
	s.CreatedAt, s.ExpiresAt = utc(s.CreatedAt), utc(s.ExpiresAt)
	if seen.Valid {
		at := utc(seen.Time)
		s.LastSeenAt = &at
	}
	return &s, nil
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

// CreateUser stores a user and, when audit is given, records its row in the same transaction: the row names
// the user by its id. Six creators of one login leave one user. The login is read first, and one that is taken
// is refused with ErrLoginTaken before anything is written; between that read and the write another creator may
// land, and the login's unique index refuses the loser the same way. passwordHash is held as it is given.
func (s *Store) CreateUser(ctx context.Context, login, passwordHash string, audit *store.AuditRow) (*store.User, error) {
	const op = "create user"
	if _, err := s.GetUserByLogin(ctx, login); err == nil {
		return nil, store.ErrLoginTaken
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	insert := func(q userDB) (*store.User, error) {
		u, err := scanUser(q.QueryRowContext(ctx, `INSERT INTO users (id, login, password_hash, created_at)
			VALUES (gen_random_uuid()::text, $1, $2, now()) RETURNING `+userColumns, login, passwordHash).Scan)
		if err != nil {
			return nil, loginTaken(mapErr(err))
		}
		return u, nil
	}
	if audit == nil {
		u, err := insert(s.db)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		return u, nil
	}
	var made *store.User
	err := s.transact(ctx, func(tx *sql.Tx) error {
		u, err := insert(tx)
		if err != nil {
			return err
		}
		if err := auditRow(ctx, tx, *audit, nil, u.ID, audit.Extra); err != nil {
			return err
		}
		made = u
		return nil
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
			return nil, fmt.Errorf("%s: %w", op, err)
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
func (s *Store) set(ctx context.Context, op string, audit *store.AuditRow, id string, write func(userDB) (changed bool, err error)) error {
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

// SetUserPassword replaces the hash a user's password is held by. The old hash is overwritten and never read.
// An unknown id is ErrNotFound.
func (s *Store) SetUserPassword(ctx context.Context, id, passwordHash string, audit *store.AuditRow) error {
	return s.set(ctx, "set user password", audit, id, func(q userDB) (bool, error) {
		n, err := rowsMoved(q.ExecContext(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, id, passwordHash))
		if err != nil {
			return false, err
		}
		if n == 0 {
			return false, store.ErrNotFound
		}
		return true, nil
	})
}

// SetUserDisabled disables a user, disabled_at being the database's clock, or enables it again. A user already
// in the state asked for is no error: nothing is written, no row, and disabled_at keeps its first time. An
// unknown id is ErrNotFound.
func (s *Store) SetUserDisabled(ctx context.Context, id string, disabled bool, audit *store.AuditRow) error {
	return s.set(ctx, "set user disabled", audit, id, func(q userDB) (bool, error) {
		// The write stands only where the state is the other one.
		n, err := rowsMoved(q.ExecContext(ctx, `UPDATE users SET disabled_at = CASE WHEN $2 THEN now() ELSE NULL END
			WHERE id = $1 AND (disabled_at IS NULL) = $2`, id, disabled))
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
		// Nothing moved: the user is not there, or was in that state already.
		var there int
		err = q.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id = $1`, id).Scan(&there)
		if errors.Is(err, sql.ErrNoRows) {
			return false, store.ErrNotFound
		}
		return false, mapErr(err)
	})
}

// CreateSession stores a session of the user and, when audit is given, records its row in the same transaction:
// the row names the user by its id. One statement writes the session: its two times come from one reading of
// the database's clock, the end being the start plus ttl, and its user's login is copied from the user's row.
// An unknown user is ErrNotFound. The user's state is not judged here.
func (s *Store) CreateSession(ctx context.Context, userID, hash string, ttl time.Duration, audit *store.AuditRow) (*store.Session, error) {
	const op = "create session"
	insert := func(q userDB) (*store.Session, error) {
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
// statement: ErrUserDisabled.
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
	if disabled.Valid {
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
