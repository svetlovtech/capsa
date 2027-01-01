package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The users' suite over the PostgreSQL store, and the cases its function does not hold: two connections side by
// side, the two hashes and TouchSession, which the interface does not carry.

// A password's hash and a session's length as the store holds them. The hash is a string the store never reads.
const (
	hashHeld = "held-for-a-user"
	soon     = 1500 * time.Millisecond
)

// sessionHashOf stands for a session's hash: sixty-four hex characters, another one per n.
func sessionHashOf(n int) string { return fmt.Sprintf("%064x", n) }

// TestSuiteUsers is the suite of the users, as storetest writes it.
func TestSuiteUsers(t *testing.T) {
	storetest.Users(t, newEmptyStore)
}

// TestSuiteMemberGrants is the suite of one grant of one user, as storetest writes it.
func TestSuiteMemberGrants(t *testing.T) {
	storetest.MemberGrants(t, newEmptyStore)
}

// TestSuiteUserRoles is the suite of a user's role and grants, as storetest writes it.
func TestSuiteUserRoles(t *testing.T) {
	storetest.UserRoles(t, newEmptyStore)
}

// A user made as the first migration made one — with no column for a role — is an admin after the upgrade:
// the column's default is the absence of the property, and nobody is locked out. The user's sessions are an
// admin's too, and a role outside the two is refused where it is named.
func TestAUserWithNoRoleRecordedIsAnAdmin(t *testing.T) {
	r, pg := usersStore(t)
	ctx := t.Context()
	db := pg.DB(t)
	_, err := db.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at) VALUES ('u1', 'ada', 'held', now())`)
	require.NoError(t, err)

	for name, get := range map[string]func() (*store.User, error){
		"by id":    func() (*store.User, error) { return r.GetUser(ctx, "u1") },
		"by login": func() (*store.User, error) { return r.GetUserByLogin(ctx, "ada") },
	} {
		got, err := get()
		require.NoError(t, err, name)
		assert.Equal(t, store.RoleAdmin, got.Role, name)
		assert.Empty(t, got.Bundles, name)
	}
	users, err := r.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, store.RoleAdmin, users[0].Role)

	made, err := r.CreateSession(ctx, "u1", sessionHashOf(1), time.Hour, nil)
	require.NoError(t, err)
	assert.Equal(t, store.RoleAdmin, made.Role)
	read, err := r.GetSession(ctx, made.Hash)
	require.NoError(t, err)
	assert.Equal(t, store.RoleAdmin, read.Role)
	assert.Empty(t, read.Grants, "no grant: every bundle, as an admin's")

	// The check names the two: nothing else is written, on a make or on a change.
	_, err = db.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at, role) VALUES ('u2', 'bob', 'held', now(), 'owner')`)
	assert.Error(t, err, "a role outside the two is not made")
	_, err = db.ExecContext(ctx, `UPDATE users SET role = 'root' WHERE id = 'u1'`)
	assert.Error(t, err, "and is not set")
}

// A grant made as the ninth migration made one — with no column for a level — is at write after the upgrade:
// the column's default is the absence of the property, and nobody loses what the grant gave. The user's row and
// the user's session answer it with the slug, and a level outside the three is refused where it is named.
func TestAGrantWithNoLevelRecordedIsAtWrite(t *testing.T) {
	r, pg := usersStore(t)
	ctx := t.Context()
	db := pg.DB(t)
	_, err := db.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at, role) VALUES ('u1', 'ada', 'held', now(), 'user')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		VALUES ('b1', 'ops', '{}'::jsonb, now(), now()), ('b2', 'docs', '{}'::jsonb, now(), now())`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO user_bundles (user_id, bundle_id) VALUES ('u1', 'b1')`)
	require.NoError(t, err)

	want := []store.Grant{{ID: "b1", Slug: "ops", Level: store.LevelWrite}}
	got, err := r.GetUser(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, want, got.Bundles, "a grant with no level recorded is at write")
	made, err := r.CreateSession(ctx, "u1", sessionHashOf(31), time.Hour, nil)
	require.NoError(t, err)
	read, err := r.GetSession(ctx, made.Hash)
	require.NoError(t, err)
	assert.Equal(t, want, read.Grants, "the session answers it with the slug and the level")

	// The check names the three: nothing else is written, by a statement or through the store.
	_, err = db.ExecContext(ctx, `INSERT INTO user_bundles (user_id, bundle_id, level) VALUES ('u1', 'b2', 'root')`)
	assert.Error(t, err, "a level outside the three is not made")
	_, err = db.ExecContext(ctx, `UPDATE user_bundles SET level = 'root' WHERE user_id = 'u1'`)
	assert.Error(t, err, "and is not set")
	assert.Error(t, r.SetUserBundles(ctx, "u1", []store.Grant{{ID: "b1", Level: "root"}}, nil))
	_, err = r.CreateUserAs(ctx, "bob", hashHeld, store.RoleUser, []store.Grant{{ID: "b1", Level: "root"}}, nil)
	assert.Error(t, err, "nor made with a user")
}

// A grant made as the tenth migration made one — with no column for the groups — has every group after the
// upgrade: the column's default is the absence of the property, and nobody loses what the grant gave. The user's
// row and the user's session answer it with nil groups, and a name outside the five is refused where it is named.
// The store carries the groups of a grant: written by a user's making and by the list that replaces it.
func TestAGrantWithNoGroupsRecordedHasEveryGroup(t *testing.T) {
	r, pg := usersStore(t)
	ctx := t.Context()
	db := pg.DB(t)
	_, err := db.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at, role) VALUES ('u1', 'ada', 'held', now(), 'user')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		VALUES ('b1', 'ops', '{}'::jsonb, now(), now()), ('b2', 'docs', '{}'::jsonb, now(), now())`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO user_bundles (user_id, bundle_id, level) VALUES ('u1', 'b1', 'read')`) // as 0010 made one
	require.NoError(t, err)

	want := []store.Grant{{ID: "b1", Slug: "ops", Level: store.LevelRead}}
	got, err := r.GetUser(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, want, got.Bundles, "a grant with no group recorded has every group")
	made, err := r.CreateSession(ctx, "u1", sessionHashOf(41), time.Hour, nil)
	require.NoError(t, err)
	read, err := r.GetSession(ctx, made.Hash)
	require.NoError(t, err)
	assert.Equal(t, want, read.Grants, "the session answers it with the slug, the level and no group")

	// The check names the five: nothing else is written, by a statement or through the store.
	_, err = db.ExecContext(ctx, `INSERT INTO user_bundles (user_id, bundle_id, level, tool_groups) VALUES ('u1', 'b2', 'read', '{skills}')`)
	assert.Error(t, err, "a name outside the five is not made")
	_, err = db.ExecContext(ctx, `UPDATE user_bundles SET tool_groups = '{skills}' WHERE user_id = 'u1'`)
	assert.Error(t, err, "and is not set")

	named := []store.Grant{{ID: "b1", Level: store.LevelWrite, Groups: []string{"tasks", "lint"}}}
	_, err = r.CreateUserAs(ctx, "bob", hashHeld, store.RoleUser, named, nil)
	require.NoError(t, err)
	bob, err := r.GetUserByLogin(ctx, "bob")
	require.NoError(t, err)
	assert.Equal(t, []store.Grant{{ID: "b1", Slug: "ops", Level: store.LevelWrite, Groups: []string{"tasks", "lint"}}}, bob.Bundles)
	require.NoError(t, r.SetUserBundles(ctx, "u1", []store.Grant{{ID: "b1", Level: store.LevelRead, Groups: []string{"lint"}}}, nil))
	got, err = r.GetUser(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, []store.Grant{{ID: "b1", Slug: "ops", Level: store.LevelRead, Groups: []string{"lint"}}}, got.Bundles, "a list that names groups writes them")
}

// usersStore is the store on an empty database, and the database: a test that holds a connection of its own
// beside the store's asks for both.
func usersStore(t *testing.T) (store.Store, *testdb.PG) {
	t.Helper()
	pg := testdb.NewPG(t)
	db := pg.DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	s, err := postgres.New(t.Context(), db)
	require.NoError(t, err)
	return s, pg
}

// mustUserOf makes a user with no audit row.
func mustUserOf(t *testing.T, r store.Store, login string) *store.User {
	t.Helper()
	u, err := r.CreateUser(t.Context(), login, hashHeld, nil)
	require.NoError(t, err)
	return u
}

// Six creators reach a login while another connection holds it uncommitted. Each read finds nothing, each write
// waits for the holder, and the login's unique index refuses every one of them: the same ErrLoginTaken a read
// answers once the row stands.
func TestSixCreatorsHeldOnOneLoginAreRefusedByTheIndex(t *testing.T) {
	r, pg := usersStore(t)
	ctx := t.Context()
	db := pg.DB(t)

	holder, err := db.Conn(ctx)
	require.NoError(t, err)
	defer holder.Close()
	_, err = holder.ExecContext(ctx, `BEGIN`)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = holder.ExecContext(ctx, `ROLLBACK`) })
	_, err = holder.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at)
		VALUES ('00000000-0000-4000-8000-000000000001', 'racer', $1, now())`, hashHeld)
	require.NoError(t, err)

	const creators = 6
	start := make(chan struct{})
	results := make(chan error, creators)
	for range creators {
		go func() {
			<-start
			_, err := r.CreateUser(ctx, "racer", hashHeld, nil)
			results <- err
		}()
	}
	close(start)

	// Every creator is held once its write waits on the holder's transaction.
	var holderPID int
	require.NoError(t, holder.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID))
	deadline := time.Now().Add(30 * time.Second)
	for waiting := 0; waiting < creators; {
		require.True(t, time.Now().Before(deadline), "not every creator reached the index")
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(DISTINCT l.pid) FROM pg_locks l
			JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE NOT l.granted AND a.datname = current_database() AND l.pid <> $1`, holderPID).Scan(&waiting))
		if waiting < creators {
			time.Sleep(10 * time.Millisecond)
		}
	}
	_, err = holder.ExecContext(ctx, `COMMIT`)
	require.NoError(t, err)

	for range creators {
		err := <-results
		require.ErrorIs(t, err, store.ErrLoginTaken, "refused by the index")
		var violated *store.UniqueViolationError
		require.False(t, errors.As(err, &violated), "the index's name stays the store's")
	}
	_, err = r.CreateUser(ctx, "racer", hashHeld, nil)
	require.ErrorIs(t, err, store.ErrLoginTaken, "refused by the read")
	users, err := r.ListUsers(ctx)
	require.NoError(t, err)
	require.Len(t, users, 1, "one user is left")
	assert.Equal(t, hashHeld, users[0].PasswordHash, "the holder's")
}

// The count behind the guard of the last admin who can sign in is of the rows as they stand under the lock,
// never of the snapshot the statement began with. A connection of its own holds one able admin's row
// uncommitted — changed by the other door, which no other transaction sees — while the store is asked to take the
// other able admin away. The write waits on the held row, whichever comes first in id order. The holder
// committing, the row fails the count's condition again and is not counted: the write is refused. The holder
// taking its change back, the write lands. Counted from the snapshot alone, the first would land, and nobody
// able to sign in would stand.
func TestTheLastAbleAdminIsCountedUnderTheRowLock(t *testing.T) {
	const first, second = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	for _, w := range []struct {
		name     string
		demoting bool
	}{
		{"a disabling", false},
		{"a demotion", true},
	} {
		for _, heldFirst := range []bool{true, false} {
			order := "the held row comes first in id order"
			if !heldFirst {
				order = "the held row comes second in id order"
			}
			for _, c := range []struct {
				name, end string
				lands     bool
			}{
				{"the holder commits: the write is refused", "COMMIT", false},
				{"the holder takes its change back: the write lands", "ROLLBACK", true},
			} {
				t.Run(w.name+"/"+order+"/"+c.name, func(t *testing.T) {
					r, pg := usersStore(t)
					ctx := t.Context()
					db := pg.DB(t)
					heldID, ownID := first, second
					if !heldFirst {
						heldID, ownID = second, first
					}
					_, err := db.ExecContext(ctx, `INSERT INTO users (id, login, password_hash, created_at)
						VALUES ($1, 'ada', $3, now()), ($2, 'bob', $3, now())`, ownID, heldID, hashHeld)
					require.NoError(t, err)
					// The write's own row holds a base, so a demotion is refused by the count and never by an empty grant.
					ops, err := r.UpsertBundle(ctx, "ops", "ops", "", "0.3", json.RawMessage(`{}`))
					require.NoError(t, err)
					require.NoError(t, r.SetUserBundles(ctx, ownID, []store.Grant{{ID: ops.ID, Level: store.LevelWrite}}, nil))

					holder, err := db.Conn(ctx)
					require.NoError(t, err)
					defer holder.Close()
					_, err = holder.ExecContext(ctx, `BEGIN`)
					require.NoError(t, err)
					t.Cleanup(func() { _, _ = holder.ExecContext(context.Background(), `ROLLBACK`) })
					// The held row's change is the other door's.
					held := `UPDATE users SET disabled_at = now() WHERE id = $1`
					if w.demoting {
						held = `UPDATE users SET role = 'user' WHERE id = $1`
					}
					_, err = holder.ExecContext(ctx, held, heldID)
					require.NoError(t, err)

					done := make(chan error, 1)
					go func() {
						if w.demoting {
							done <- r.SetUserRole(ctx, ownID, store.RoleUser, nil)
							return
						}
						done <- r.SetUserDisabled(ctx, ownID, true, nil)
					}()

					// The write is held once it waits for the holder's row; one that ends without waiting has no lock to
					// count under.
					var holderPID int
					require.NoError(t, holder.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID))
					deadline := time.Now().Add(30 * time.Second)
					for waiting := 0; waiting == 0; {
						select {
						case err := <-done:
							t.Fatalf("the write ended without waiting for the held row: %v", err)
						default:
						}
						require.True(t, time.Now().Before(deadline), "the write never waited for the held row")
						require.NoError(t, db.QueryRowContext(ctx, `SELECT count(DISTINCT l.pid) FROM pg_locks l
							JOIN pg_stat_activity a ON a.pid = l.pid
							WHERE NOT l.granted AND a.datname = current_database() AND l.pid <> $1`, holderPID).Scan(&waiting))
						if waiting == 0 {
							time.Sleep(10 * time.Millisecond)
						}
					}
					_, err = holder.ExecContext(ctx, c.end)
					require.NoError(t, err)
					err = <-done

					state := func(id string) (role string, disabled bool) {
						require.NoError(t, db.QueryRowContext(ctx, `SELECT role, disabled_at IS NOT NULL FROM users WHERE id = $1`, id).Scan(&role, &disabled))
						return role, disabled
					}
					if c.lands {
						require.NoError(t, err)
						role, disabled := state(ownID)
						if w.demoting {
							assert.Equal(t, store.RoleUser, role, "demoted as asked")
							assert.False(t, disabled)
						} else {
							assert.Equal(t, store.RoleAdmin, role)
							assert.True(t, disabled, "disabled as asked")
						}
						role, disabled = state(heldID)
						assert.Equal(t, store.RoleAdmin, role, "the held row is as it was")
						assert.False(t, disabled)
						return
					}
					require.ErrorIs(t, err, store.ErrLastAdmin)
					role, disabled := state(ownID)
					assert.Equal(t, store.RoleAdmin, role, "the write's own row stands able to sign in")
					assert.False(t, disabled)
					role, disabled = state(heldID)
					if w.demoting {
						assert.Equal(t, store.RoleUser, role, "the holder's change stands")
						assert.False(t, disabled)
					} else {
						assert.Equal(t, store.RoleAdmin, role)
						assert.True(t, disabled, "the holder's change stands")
					}
				})
			}
		}
	}
}

// A session is read through connections of its own while the database's clock passes its end: answered until
// then, ErrNotFound from then on. The test asks nothing of this process's clock: it waits for the database's
// answer to change and counts what was answered before. A session refused at its first read is made again, three
// times at most: a slow machine may let its end pass between the write and the read, and the database says
// whether it did.
func TestASessionIsReadLiveUntilTheDatabaseClockPassesItsEnd(t *testing.T) {
	r, pg := usersStore(t)
	ctx := t.Context()
	reader, err := postgres.New(ctx, pg.DB(t))
	require.NoError(t, err)
	ada := mustUserOf(t, r, "ada")

	var (
		live     *store.Session
		answered int
	)
	for n := 1; ; n++ {
		live, err = r.CreateSession(ctx, ada.ID, sessionHashOf(n), soon, nil)
		require.NoError(t, err)
		for {
			got, err := reader.GetSession(ctx, live.Hash)
			if err != nil {
				require.ErrorIs(t, err, store.ErrNotFound)
				break
			}
			answered++
			assert.Equal(t, live.ID, got.ID)
			// The bound ends a loop whose session is never refused. It holds this process's clock against an end
			// the database's clock wrote, and a server's clock may lag behind this process's: the thirty seconds
			// are its room.
			require.True(t, time.Now().Before(live.ExpiresAt.Add(30*time.Second)), "the session was never refused")
			time.Sleep(5 * time.Millisecond)
		}
		if answered > 0 {
			break
		}
		var ranOut bool
		require.NoError(t, pg.DB(t).QueryRowContext(ctx, `SELECT expires_at <= now() FROM sessions WHERE hash = $1`, live.Hash).Scan(&ranOut))
		require.True(t, ranOut, "a session whose end the database's clock has not passed is refused")
		require.Less(t, n, 3, "three sessions in a row ran out between the write and their first read")
	}
	require.Positive(t, answered, "a live session is answered at least once")
	t.Logf("the session was answered live %d times before the database refused it", answered)
	for range 3 {
		_, err := reader.GetSession(ctx, live.Hash)
		require.ErrorIs(t, err, store.ErrNotFound, "a session that ran out stays refused")
	}
}

// Neither hash reaches an error or an audit row. The server's own message of a refused unique index quotes the
// value it refused; the store's error does not.
func TestNeitherHashReachesAnErrorOrAnAuditRow(t *testing.T) {
	r, pg := usersStore(t)
	ctx := t.Context()
	session := sessionHashOf(11)
	ada, err := r.CreateUser(ctx, "ada", hashHeld, &store.AuditRow{Actor: "cli", Action: "user.add"})
	require.NoError(t, err)
	mustUserOf(t, r, "bob") // a second admin: the last one who can sign in is never disabled
	_, err = r.CreateSession(ctx, ada.ID, session, time.Hour, &store.AuditRow{Actor: "user:ada", Action: "session.login"})
	require.NoError(t, err)

	_, err = r.CreateSession(ctx, ada.ID, session, time.Hour, nil)
	var violated *store.UniqueViolationError
	require.ErrorAs(t, err, &violated)
	assert.Equal(t, "sessions_by_hash", violated.Index)

	// The index's refusal and the six reads beside it.
	texts := make([]string, 0, 7)
	texts = append(texts, err.Error())
	for _, err := range []error{
		func() error { _, err := r.GetUserByLogin(ctx, "nobody"); return err }(),
		func() error { _, err := r.GetSession(ctx, sessionHashOf(12)); return err }(),
		func() error { return r.DeleteSession(ctx, sessionHashOf(12), nil) }(),
		func() error { _, err := r.SetUserPassword(ctx, "nobody", hashHeld, false, nil); return err }(),
		func() error { return r.SetUserDisabled(ctx, "nobody", true, nil) }(),
		func() error { _, err := r.CreateSession(ctx, "nobody", sessionHashOf(13), time.Hour, nil); return err }(),
	} {
		require.Error(t, err)
		texts = append(texts, err.Error())
	}
	text := strings.Join(texts, "\n")
	assert.NotContains(t, text, session)
	assert.NotContains(t, text, hashHeld)

	// The sessions are kept: the one made above is logged out below.
	_, err = r.SetUserPassword(ctx, ada.ID, hashHeld, true, &store.AuditRow{Actor: "cli", Action: "user.password"})
	require.NoError(t, err)
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, nil))
	require.NoError(t, r.SetUserDisabled(ctx, ada.ID, false, nil))
	require.NoError(t, r.DeleteSession(ctx, session, &store.AuditRow{Actor: "user:ada", Action: "session.logout"}))
	var rows string
	require.NoError(t, pg.DB(t).QueryRowContext(ctx, `SELECT string_agg(action || ' ' || path || ' ' || data::text, ' | ') FROM audit_log`).Scan(&rows))
	for _, action := range []string{"user.add", "session.login", "user.password", "session.logout"} {
		assert.Contains(t, rows, action)
	}
	assert.NotContains(t, rows, session)
	assert.NotContains(t, rows, hashHeld)
}

// TouchSession moves last_seen_at alone. Nothing is judged: a session that ran out is touched too, and a hash
// that is not there is no error.
func TestTouchSessionMovesOnlyLastSeenAt(t *testing.T) {
	r, pg := usersStore(t)
	ctx := t.Context()
	ps, ok := r.(*postgres.Store)
	require.True(t, ok)
	ada := mustUserOf(t, r, "ada")
	live, err := r.CreateSession(ctx, ada.ID, sessionHashOf(21), time.Hour, nil)
	require.NoError(t, err)
	ranOut, err := r.CreateSession(ctx, ada.ID, sessionHashOf(22), -time.Minute, nil)
	require.NoError(t, err)

	require.NoError(t, ps.TouchSession(ctx, live.Hash))
	got, err := r.GetSession(ctx, live.Hash)
	require.NoError(t, err)
	require.NotNil(t, got.LastSeenAt, "touched")
	assert.WithinDuration(t, time.Now(), *got.LastSeenAt, time.Minute)
	touched := *got
	touched.LastSeenAt = nil
	assert.Equal(t, *live, touched, "nothing else moved")
	var seen bool
	require.NoError(t, pg.DB(t).QueryRowContext(ctx, `SELECT last_seen_at IS NOT NULL FROM sessions WHERE hash = $1`, ranOut.Hash).Scan(&seen))
	assert.False(t, seen, "another session is not touched")

	require.NoError(t, ps.TouchSession(ctx, ranOut.Hash))
	require.NoError(t, pg.DB(t).QueryRowContext(ctx, `SELECT last_seen_at IS NOT NULL FROM sessions WHERE hash = $1`, ranOut.Hash).Scan(&seen))
	assert.True(t, seen, "a session that ran out is touched")
	require.NoError(t, ps.TouchSession(ctx, sessionHashOf(23)))
}
