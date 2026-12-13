package postgres

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/store"
)

// A base made in a database of its own starts its log above the home's head: its own row and the audit row of its
// making stand in its database from one commit, and that row stands in both logs under ONE number — the home's
// next at the making, whatever stands at the home's head. The base's next write takes one past it, and the home's
// next write takes the home's own next: the base's rows move no number of the home's.
func TestABaseMadeInItsOwnDatabaseStartsItsLogAboveTheHomesHead(t *testing.T) {
	for _, tc := range []struct {
		name string
		// rows stand in the home's log before the making.
		rows []string
		// head is the home's greatest number before the making.
		head int64
	}{
		{name: "the home's log is empty", head: 0},
		{name: "a row of no base holds the home's head", head: 7, rows: []string{
			`INSERT INTO audit_log (seq, action, path, data) VALUES (7, 'token.create', 'agent', '{}'::jsonb)`}},
		{name: "a base's row holds the home's head", head: 7, rows: []string{
			`INSERT INTO bundles (id, slug, data, created_at, updated_at) VALUES ('b2', 'two', '{}'::jsonb, now(), now())`,
			`INSERT INTO audit_log (seq, action, bundle_id, path, data) VALUES (7, 'bundle.create', 'b2', 'two', '{}'::jsonb)`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, dsn := openedURL(t)
			ctx := t.Context()
			pg := emptyWithExtensions(t)
			templateAtHead(t, pg, home(pg), store.TemplateDatabase)
			t.Cleanup(func() {
				_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.TemplateDatabase+`" WITH (FORCE)`)
			})
			for _, q := range tc.rows {
				_, err := db.ExecContext(ctx, q)
				require.NoError(t, err)
			}

			// The making's way before its last write: the registry's row in the home, naming the database, and the
			// database, a copy of the template.
			name := store.DatabaseName("b3", "three")
			t.Cleanup(func() {
				_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			})
			b := &store.Bundle{ID: "b3", Slug: "three", OKFVersion: "0.3", Database: name}
			_, err := s.StoreBundle(ctx, b, nil)
			require.NoError(t, err)
			require.NoError(t, s.CreateDatabase(ctx, name, store.TemplateDatabase))
			ddb, err := Open(mustInDatabase(t, dsn, name))
			require.NoError(t, err)
			t.Cleanup(func() { _ = ddb.Close() })
			own, err := New(ctx, ddb)
			require.NoError(t, err)
			t.Cleanup(func() { _ = own.Close() })

			require.NoError(t, s.StartOwnBase(ctx, own, b, store.AuditRow{Actor: "agent", Action: "bundle.create"},
				map[string]any{"slug": "three", "database": name}))

			// The base's row stands in its database, naming none; the making's row is the same in both logs, under the
			// home's next.
			stored, err := own.GetBundle(ctx, "three")
			require.NoError(t, err, "the base's row stands in its own database")
			assert.Equal(t, "b3", stored.ID)
			assert.Empty(t, stored.Database, "the row in the base's database names no database")
			here, there := auditRowsOf(t, db, "b3"), auditRowsOf(t, ddb, "b3")
			require.Len(t, here, 1, "the home holds of the base's log the making's row alone")
			assert.Equal(t, here, there, "the making's row is the same in both logs, under one number")
			assert.Equal(t, tc.head+1, here[0].seq, "the home's next at the making, one past its head")
			assert.Equal(t, "bundle.create", here[0].action)
			assert.Equal(t, "three", here[0].path)
			assert.True(t, here[0].changed)
			assert.Contains(t, here[0].data, `"database": `+strconv.Quote(name), "the row names the database")

			// The next write into the base stands one past the making's row. The home's next write takes the home's
			// own next, not one past the base's.
			require.NoError(t, own.Audit(ctx, "", "agent", "concept.put", "b3", "three/x", json.RawMessage(`{}`)))
			there = auditRowsOf(t, ddb, "b3")
			require.Len(t, there, 2)
			assert.Equal(t, tc.head+2, there[1].seq, "the base's next number is one past the making's row")
			require.NoError(t, s.Audit(ctx, "", "cli:x", "token.create", "", "", json.RawMessage(`{}`)))
			var head int64
			require.NoError(t, db.QueryRowContext(ctx, `SELECT max(seq) FROM audit_log`).Scan(&head))
			assert.Equal(t, tc.head+2, head, "the home's next, not the base's")
			assert.Len(t, auditRowsOf(t, ddb, "b3"), 2, "the home's row is not the base's")
		})
	}
}

// wrappedStore stands over a store and answers it by Unwrap. self makes it answer itself: a wrapper that never
// reaches the store it wraps.
type wrappedStore struct {
	store.Store
	self bool
}

func (w *wrappedStore) Unwrap() store.Store {
	if w.self {
		return w
	}
	return w.Store
}

// plainStore stands over a store and answers nothing of it: no Unwrapper.
type plainStore struct {
	store.Store
}

// The store of a base's database reaches the making as the opener answered it: the store on PostgreSQL, or a wrapper
// over it (store.Unwrapper) — followed, one over another. A wrapper that does not answer the store, and one that
// answers itself, is refused as a store that is not the store on PostgreSQL, as one without Unwrap is, and nothing
// is written in either log.
func TestTheStoreOfABaseSDatabaseIsFollowedThroughItsWrappers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wrap   func(own *Store) store.Store
		follow bool
	}{
		{name: "a wrapper over the store", follow: true, wrap: func(own *Store) store.Store {
			return &wrappedStore{Store: own}
		}},
		{name: "two wrappers, one over the other", follow: true, wrap: func(own *Store) store.Store {
			return &wrappedStore{Store: &wrappedStore{Store: own}}
		}},
		{name: "a wrapper that answers itself", wrap: func(own *Store) store.Store {
			return &wrappedStore{Store: own, self: true}
		}},
		{name: "a wrapper that answers no store", wrap: func(*Store) store.Store {
			return &wrappedStore{}
		}},
		{name: "a wrapper without Unwrap", wrap: func(own *Store) store.Store {
			return &plainStore{Store: own}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, dsn := openedURL(t)
			ctx := t.Context()
			pg := emptyWithExtensions(t)
			templateAtHead(t, pg, home(pg), store.TemplateDatabase)
			t.Cleanup(func() {
				_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.TemplateDatabase+`" WITH (FORCE)`)
			})
			// The making's way before its last write: the registry's row in the home, and the database, a copy of the
			// template.
			name := store.DatabaseName("b3", "three")
			t.Cleanup(func() {
				_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			})
			b := &store.Bundle{ID: "b3", Slug: "three", OKFVersion: "0.3", Database: name}
			_, err := s.StoreBundle(ctx, b, nil)
			require.NoError(t, err)
			require.NoError(t, s.CreateDatabase(ctx, name, store.TemplateDatabase))
			ddb, err := Open(mustInDatabase(t, dsn, name))
			require.NoError(t, err)
			t.Cleanup(func() { _ = ddb.Close() })
			own, err := New(ctx, ddb)
			require.NoError(t, err)
			t.Cleanup(func() { _ = own.Close() })

			err = s.StartOwnBase(ctx, tc.wrap(own), b, store.AuditRow{Actor: "agent", Action: "bundle.create"},
				map[string]any{"slug": "three", "database": name})
			here, there := auditRowsOf(t, db, "b3"), auditRowsOf(t, ddb, "b3")
			if !tc.follow {
				assert.ErrorContains(t, err, "the database's store is not the store on PostgreSQL")
				assert.Empty(t, here, "the home's log holds no row of the making")
				assert.Empty(t, there, "and the base's neither")
				_, err = own.GetBundle(ctx, "three")
				assert.ErrorIs(t, err, store.ErrNotFound, "the base's row does not stand in its database")
				return
			}
			require.NoError(t, err)
			require.Len(t, here, 1)
			assert.Equal(t, here, there, "the making's row is the same in both logs, under one number")
			assert.Equal(t, int64(1), here[0].seq, "the home's next: its log was empty")
			require.NoError(t, own.Audit(ctx, "", "agent", "concept.put", "b3", "three/x", json.RawMessage(`{}`)))
			there = auditRowsOf(t, ddb, "b3")
			require.Len(t, there, 2)
			assert.Equal(t, int64(2), there[1].seq, "the base's next number is one past the making's row")
		})
	}
}
