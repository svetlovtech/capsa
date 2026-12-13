package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// One grant of one user: an owner's hand over the members of their base writes a grant at a time — a give, a
// change, a take-off — never the user's whole list, which is the administrator's write (SetUserBundles). The
// guards stand in the transaction: the user's row is locked first, so two hands taking two bases of one user at
// once leave the last one, and whether a grant stands at owner is asked where it is written.

// lockedUserSQL locks one user's row: the writes of one grant read nothing else under it, and the take-off counts
// the user's grants under its own lock (memberStateSQL). No row: the user is not there.
const lockedUserSQL = `SELECT id FROM users WHERE id = $1 FOR UPDATE`

// setGrantSQL moves the grant that stands to the level and the groups, and brings in the one that does not stand:
// one statement, one snapshot — a row moves only where it stands, and comes in only where it is missing. An owner's
// hand leaves a grant at owner where it stands, asked in the statement itself: a grant made owner between the
// service's read and this write is not moved.
const setGrantSQL = `WITH given AS (SELECT * FROM ` + grantsGiven + `),
	moved AS (
		UPDATE user_bundles ub SET level = g.level, tool_groups = g.groups FROM given g
		WHERE ub.user_id = $1 AND ub.bundle_id = g.id AND ($3::boolean OR ub.level <> 'owner')
			AND (ub.level <> g.level OR ub.tool_groups <> g.groups) RETURNING 1),
	added AS (
		INSERT INTO user_bundles (user_id, bundle_id, level, tool_groups)
		SELECT $1, b.id, g.level, g.groups FROM given g JOIN bundles b ON b.id = g.id
		ON CONFLICT DO NOTHING RETURNING 1)
	SELECT (SELECT count(*) FROM moved) + (SELECT count(*) FROM added)`

// grantStateSQL reads the grant that stands once nothing moved: whether it is the one asked for, and whether it is
// at owner. No row: the base is not stored.
const grantStateSQL = `SELECT ub.level = g.level AND ub.tool_groups = g.groups, ub.level = 'owner'
	FROM user_bundles ub, (SELECT * FROM ` + grantsGiven + `) g WHERE ub.user_id = $1 AND ub.bundle_id = g.id`

// memberStateSQL reads what a take-off asks of one user under the lock: the level of the grant on the base — NULL
// where the user is not given it —, the role, and how many bases the user is given.
const memberStateSQL = `SELECT ub.level, u.role, (SELECT count(*) FROM user_bundles x WHERE x.user_id = u.id)
	FROM users u LEFT JOIN user_bundles ub ON ub.user_id = u.id AND ub.bundle_id = $2
	WHERE u.id = $1 FOR UPDATE OF u`

// removeGrantSQL takes one grant off one user; an owner's hand leaves a grant at owner where it stands.
const removeGrantSQL = `DELETE FROM user_bundles
	WHERE user_id = $1 AND bundle_id = $2 AND ($3::boolean OR level <> 'owner') RETURNING 1`

// oneGrant writes one grant of one user and, when audit is given, its row: one transaction whether audit is given or
// not, because the guards read under the lock the write takes. A change that found nothing to write is no error and
// writes no row; an unknown user gets no row.
func (s *Store) oneGrant(ctx context.Context, op string, audit *store.AuditRow, id string, write func(querier) (bool, error)) error {
	var changed bool
	err := s.transact(ctx, func(tx *sql.Tx) error {
		var err error
		if changed, err = write(tx); err != nil {
			return err
		}
		if !changed || audit == nil {
			return nil
		}
		return auditRow(ctx, tx, *audit, nil, id, audit.Extra)
	})
	if err != nil {
		return userErr(op, err)
	}
	if changed {
		s.wakeFeed()
	}
	return nil
}

// SetUserBundleGrant gives or changes one grant of one user, and, when audit is given, writes its row in the same
// transaction when something moved. The same level and the same groups again move nothing. An owner's hand is
// refused a grant that stands at owner with ErrOwnerGrant, and nothing is written; an administrator's hand moves it.
// An unknown user is ErrNotFound, and so is a base that is not stored: it gets no row — the service refuses an
// unknown slug before it comes here. A grant with no level is written at write, and one with no group with every
// group.
func (s *Store) SetUserBundleGrant(ctx context.Context, id string, g store.Grant, hand store.Hand, audit *store.AuditRow) error {
	const op = "set a user's grant"
	return s.oneGrant(ctx, op, audit, id, func(q querier) (bool, error) {
		var locked string
		err := q.QueryRowContext(ctx, lockedUserSQL, id).Scan(&locked)
		if errors.Is(err, sql.ErrNoRows) {
			return false, store.ErrNotFound
		}
		if err != nil {
			return false, mapErr(err)
		}
		given, err := grantsJSON([]store.Grant{g})
		if err != nil {
			return false, err
		}
		admin := hand == store.AdministratorsHand
		var moved int
		if err := q.QueryRowContext(ctx, setGrantSQL, id, given, admin).Scan(&moved); err != nil {
			return false, mapErr(err)
		}
		if moved > 0 {
			return true, nil
		}
		// Nothing moved: the grant is the one asked for already, stands at owner, or the base is not stored.
		var same, atOwner bool
		err = q.QueryRowContext(ctx, grantStateSQL, id, given).Scan(&same, &atOwner)
		if errors.Is(err, sql.ErrNoRows) {
			return false, store.ErrNotFound
		}
		if err != nil {
			return false, mapErr(err)
		}
		if atOwner && !same {
			return false, store.ErrOwnerGrant
		}
		return false, nil
	})
}

// RemoveUserBundle takes one base off one user, and nothing when the user is not given the base. A grant at owner
// goes by an administrator's hand alone — ErrOwnerGrant under an owner's —, and a user of role user keeps at least
// one base: the last one is refused with ErrUserNoBundle, before anything is written. An admin's last grant goes.
// An unknown user is ErrNotFound. The audit row rides the transaction when something was taken off.
func (s *Store) RemoveUserBundle(ctx context.Context, id, bundleID string, hand store.Hand, audit *store.AuditRow) error {
	const op = "remove a user's bundle"
	return s.oneGrant(ctx, op, audit, id, func(q querier) (bool, error) {
		var (
			level sql.NullString
			given int
			role  string
		)
		err := q.QueryRowContext(ctx, memberStateSQL, id, bundleID).Scan(&level, &role, &given)
		if errors.Is(err, sql.ErrNoRows) {
			return false, store.ErrNotFound
		}
		if err != nil {
			return false, mapErr(err)
		}
		if !level.Valid {
			return false, nil // not a member of the base: nothing to take off
		}
		if level.String == store.LevelOwner && hand == store.OwnersHand {
			return false, store.ErrOwnerGrant
		}
		if role == store.RoleUser && given <= 1 {
			return false, store.ErrUserNoBundle
		}
		n, err := rowsMoved(q.ExecContext(ctx, removeGrantSQL, id, bundleID, hand == store.AdministratorsHand))
		if err != nil {
			return false, err
		}
		if n == 0 {
			return false, store.ErrOwnerGrant // the grant stands at owner, and the hand is an owner's
		}
		return true, nil
	})
}

// bundleGrantsSQL reads the grants of one base in login order. The groups come as a JSON array: the driver's one
// way with an array column, as the reads of a user's grants take them.
const bundleGrantsSQL = `SELECT u.id, u.login, ub.level, to_json(ub.tool_groups), u.created_at
	FROM user_bundles ub JOIN users u ON u.id = ub.user_id WHERE ub.bundle_id = $1 ORDER BY u.login`

// BundleGrants answers the users given one base, in login order, each with the level and the tool groups of the
// grant — a grant that names none carries nil, which is every group.
func (s *Store) BundleGrants(ctx context.Context, bundleID string) ([]store.Member, error) {
	const op = "list the grants of a bundle"
	rows, err := s.db.QueryContext(ctx, bundleGrantsSQL, bundleID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.Member{}
	for rows.Next() {
		var (
			m      store.Member
			groups []byte
		)
		if err := rows.Scan(&m.UserID, &m.Login, &m.Level, &groups, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		if err := json.Unmarshal(groups, &m.Groups); err != nil {
			return nil, fmt.Errorf("%s: the groups of a grant: %w", op, err)
		}
		if len(m.Groups) == 0 {
			m.Groups = nil
		}
		m.CreatedAt = utc(m.CreatedAt)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return out, nil
}
