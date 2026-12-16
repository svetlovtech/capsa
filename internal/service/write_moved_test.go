package service

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// A write the store answered ErrMoved is sent again where the registry names — and only into the base it was
// allowed to. Three homes stand in for one whose move is in flight: each answers one method as the move leaves
// it, and everything else is the store's own. The move itself is the store's.

// replacedOnWrite answers a concept's write with ErrMoved after the base was deleted and made again under its slug,
// in a database of its own: the registry read again names the replacement.
type replacedOnWrite struct {
	store.Store
	replace func(ctx context.Context, old *store.Bundle) error
}

//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *replacedOnWrite) UpsertConceptIn(ctx context.Context, _ *store.Concept, b *store.Bundle, _ string, _ store.WriteOptions) (store.UpsertConceptResult, error) {
	return store.UpsertConceptResult{}, errors.Join(s.replace(ctx, b), store.ErrMoved)
}

// A base deleted and made again under its slug between the store's ErrMoved and the registry's second read is
// another base: the write answers as an unknown bundle, for a token that may write every bundle alike, and
// nothing of it reaches the replacement.
func TestAWriteIsNotSentAgainIntoABaseMadeAgainUnderTheSlug(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, err := older.CreateBundle(t.Context(), "agent", "older", "", "")
	require.NoError(t, err)
	const replacement = "b_made_again"
	require.NoError(t, home.CreateDatabase(t.Context(), replacement, store.TemplateDatabase))
	dropDatabases(t, db, replacement)

	asMoved := &replacedOnWrite{Store: home, replace: func(ctx context.Context, old *store.Bundle) error {
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`DELETE FROM bundles WHERE id = $1`, []any{old.ID}},
			{`INSERT INTO bundles (id, slug, data, created_at, updated_at) VALUES ('b2', $1, '{}'::jsonb, now(), now())`, []any{old.Slug}},
			{`UPDATE bundles SET database = $2 WHERE id = 'b2'`, []any{old.Slug, replacement}},
		} {
			if _, err := db.ExecContext(ctx, q.sql, q.args...); err != nil {
				return err
			}
		}
		return nil
	}}
	svc := New(asMoved, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })

	_, _, err = svc.PutConcept(t.Context(), writer, "older", "notes/after", noteOf("older", "after"))
	require.ErrorIs(t, err, ErrNoBundle)
	other, err := svc.storeOf(t.Context(), &store.Bundle{ID: "b2", Slug: "older", Database: replacement})
	require.NoError(t, err)
	contents, err := other.ListConceptContents(t.Context(), "older")
	require.NoError(t, err)
	assert.Empty(t, contents, "nothing of the write reached the replacement")
}

// conflictedThenMoved answers a list's write with a version conflict until the home's attempts are spent; on the
// last of them the base moves and the answer is ErrMoved, as for a move that committed while the list waited at
// the registry's row.
type conflictedThenMoved struct {
	store.Store
	dsn   string
	open  store.OpenDatabase
	calls int
}

func (s *conflictedThenMoved) UpsertConceptsIn(ctx context.Context, _ []store.ConceptWrite, b *store.Bundle, _ string) ([]store.UpsertConceptResult, int, error) {
	s.calls++
	if s.calls < writeAttempts {
		return nil, 0, store.ErrVersionConflict
	}
	if _, err := s.MigrateBase(ctx, b, s.dsn, s.open, store.AuditRow{Actor: "cli:migrate-bases", Action: store.ActionBundleMigrate}); err != nil {
		return nil, 0, err
	}
	return nil, 0, store.ErrMoved
}

// A list sent again into the base's database starts with every attempt of its own: three version conflicts met in
// the home leave the destination its whole budget, and the list is written there.
func TestAListSentAgainIntoTheBasesDatabaseKeepsItsEveryAttempt(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	b, err := older.CreateBundle(t.Context(), "agent", "older", "", "")
	require.NoError(t, err)
	dropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))

	asMoved := &conflictedThenMoved{Store: home, dsn: dsn, open: store.OpenDatabase(baseOpener(t, dsn))}
	svc := New(asMoved, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })

	views, err := svc.PutConcepts(t.Context(), writer, "older", []ConceptWrite{{Path: "notes/after", Content: noteOf("older", "after")}})
	require.NoError(t, err)
	assert.Len(t, views, 1)
	assert.Equal(t, writeAttempts, asMoved.calls, "the home's attempts are spent, and the move answers the last of them")
	repo, err := svc.storeOfSlug(t.Context(), "older")
	require.NoError(t, err)
	contents, err := repo.ListConceptContents(t.Context(), "older")
	require.NoError(t, err)
	assert.Len(t, contents, 1, "the list is written in the base's database")
	assert.Zero(t, homeConcepts(t, asMoved, "older"), "nothing of it landed in the home")
}

// movedOnRead moves the base at the first read of one of its concepts and answers what the home holds then:
// nothing.
type movedOnRead struct {
	store.Store
	dsn   string
	open  store.OpenDatabase
	moved bool
}

func (s *movedOnRead) GetConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	return s.atRead(ctx, b)
}

// StoredConceptOf is a write's pre-read: the move happens there, as at the read it stands beside.
func (s *movedOnRead) StoredConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	return s.atRead(ctx, b)
}

func (s *movedOnRead) atRead(ctx context.Context, b *store.Bundle) (*store.Concept, error) {
	if s.moved {
		return nil, store.ErrNotFound
	}
	if _, err := s.MigrateBase(ctx, b, s.dsn, s.open, store.AuditRow{Actor: "cli:migrate-bases", Action: store.ActionBundleMigrate}); err != nil {
		return nil, err
	}
	s.moved = true
	return nil, store.ErrNotFound
}

// A write whose read met nothing — the base moved between the store the service chose and the read — is read and
// decided again in the base's database, and is not refused for what the home no longer holds: a writer without
// `admin` that changes a concept carrying a `verified` event it leaves as it was is admitted there, as it is when
// the base never moved. A single write's and a list's.
func TestAWriteWhoseReadMetNothingBecauseTheBaseMovedIsDecidedAgainThere(t *testing.T) {
	const front = "---\ntype: Note\ntitle: older\nverified: { by: human:reviewer, at: 2026-11-10T00:00:00Z }\n---\n# older\n\n"
	cases := []struct {
		name  string
		write func(ctx context.Context, svc *Service, tok *store.Token) error
	}{
		{name: "a single write", write: func(ctx context.Context, svc *Service, tok *store.Token) error {
			_, _, err := svc.PutConcept(ctx, tok, "older", "notes/one", front+"Changed after the move.\n")
			return err
		}},
		{name: "a list", write: func(ctx context.Context, svc *Service, tok *store.Token) error {
			_, err := svc.PutConcepts(ctx, tok, "older", []ConceptWrite{{Path: "notes/one", Content: front + "Changed after the move.\n"}})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, db, dsn := teststore.StoreOnDB(t)
			standTemplate(t, db, dsn)
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			older := New(home, nil, logger, Config{})
			admin := &store.Token{Name: "person", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
			writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
			b, err := older.CreateBundle(t.Context(), "person", "older", "", "")
			require.NoError(t, err)
			_, _, err = older.PutConcept(t.Context(), admin, "older", "notes/one", front+"A note of the home.\n")
			require.NoError(t, err)
			dropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))

			asMoved := &movedOnRead{Store: home, dsn: dsn, open: store.OpenDatabase(baseOpener(t, dsn))}
			svc := New(asMoved, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn), HomeURL: dsn})
			t.Cleanup(func() { _ = svc.CloseBaseStores() })

			require.NoError(t, tc.write(t.Context(), svc, writer))
			read, err := svc.GetConcept(t.Context(), &store.Token{Scopes: []string{store.ScopeRead}}, "older", "notes/one")
			require.NoError(t, err)
			assert.Contains(t, read.Content, "Changed after the move.", "the write landed in the base's database")
			assert.Contains(t, read.Content, "verified: { by: human:reviewer, at: 2026-11-10T00:00:00Z }", "the event stands as it was")
			assert.Zero(t, homeConcepts(t, asMoved, "older"), "nothing of it landed in the home")
		})
	}
}

// dropDatabases drops the named databases of the home's server when the test ends: with a context of its own,
// bounded, and its error checked — the test's context is cancelled before its cleanups run.
func dropDatabases(t *testing.T, db *sql.DB, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, err := db.ExecContext(ctx, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			assert.NoError(t, err)
		})
	}
}
