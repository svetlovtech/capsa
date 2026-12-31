package service

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// rivalOnWrite is the store as a second request left it: before a write of one path reaches the store, a rival's
// concept stands there — made in the window between the first writer's read of the path and its write. The rival is
// another request's own, through a service over the store beneath.
type rivalOnWrite struct {
	store.Store
	svc        *Service
	slug, path string
	content    string
	rival      *store.Token
	made       bool
	passes     int
}

func (s *rivalOnWrite) makeRival(ctx context.Context) error {
	if s.made {
		return nil
	}
	s.made = true
	_, _, err := s.svc.PutConcept(ctx, s.rival, s.slug, s.path, s.content)
	return err
}

//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *rivalOnWrite) UpsertConceptIn(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions) (store.UpsertConceptResult, error) {
	if c.Path == s.path {
		s.passes++
		if err := s.makeRival(ctx); err != nil {
			return store.UpsertConceptResult{}, err
		}
	}
	return s.Store.UpsertConceptIn(ctx, c, b, actor, o)
}

func (s *rivalOnWrite) UpsertConceptsIn(ctx context.Context, ws []store.ConceptWrite, b *store.Bundle, actor string) ([]store.UpsertConceptResult, int, error) {
	for i := range ws {
		if ws[i].Concept.Path == s.path {
			s.passes++
			if err := s.makeRival(ctx); err != nil {
				return nil, 0, err
			}
		}
	}
	return s.Store.UpsertConceptsIn(ctx, ws, b, actor)
}

// A write whose read saw the path free is a creation, and the store's refusal of a creation — a concept stands
// there now — is its answer: the refusal is not read again and decided again, which would find the rival and write
// over it. So on every door that creates a path, checked or not; a write over a concept the read met is decided
// again as it always was (TestAnUncheckedWriteThatMetAnotherIsDecidedAgain).
func TestACreateNeverWritesOverAPathMadeMeanwhile(t *testing.T) {
	const path = "notes/meanwhile"
	const rivalNote = "---\ntype: Note\ntitle: the rival's\n---\nthe rival's text\n"
	const note = "---\ntype: Note\ntitle: mine\n---\nmy text\n"
	cases := []struct {
		name  string
		write func(ctx context.Context, svc *Service, writer *store.Token, slug string) error
	}{
		{name: "task_create", write: func(ctx context.Context, svc *Service, writer *store.Token, slug string) error {
			_, err := svc.TaskCreate(ctx, writer, slug, TaskInput{Title: "Meanwhile", Path: path})
			return err
		}},
		{name: "a put that checks nothing", write: func(ctx context.Context, svc *Service, writer *store.Token, slug string) error {
			_, _, err := svc.PutConcept(ctx, writer, slug, path, note)
			return err
		}},
		{name: "a list whose item checks nothing", write: func(ctx context.Context, svc *Service, writer *store.Token, slug string) error {
			_, err := svc.PutConcepts(ctx, writer, slug, []ConceptWrite{{Path: path, Content: note}})
			return err
		}},
		{name: "a put with expected_version 0", write: func(ctx context.Context, svc *Service, writer *store.Token, slug string) error {
			_, _, err := svc.PutConcept(ctx, writer, slug, path, note, ExpectVersion(0))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceFixture(t)
			asLeft := &rivalOnWrite{Store: f.repo, svc: f.svc, slug: f.slug, path: path, content: rivalNote,
				rival: &store.Token{Name: "rival", Scopes: []string{store.ScopeRead, store.ScopeWrite}}}
			svc := New(asLeft, nil, slog.New(slog.DiscardHandler), Config{})
			writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
			_, err := svc.CreateBundle(t.Context(), "person", f.slug, "kb", "")
			require.NoError(t, err)

			err = tc.write(t.Context(), svc, writer, f.slug)

			// Every fact is said at once: what the write answered, how many passes it made, and what stands.
			stored, expected, ok := StoredVersion(err)
			got := mustGet(t, f.svc, &store.Token{Scopes: []string{store.ScopeRead}}, f.slug, path)
			assert.ErrorIs(t, err, ErrVersionConflict, "the creation was refused: the path is taken now")
			assert.True(t, ok)
			assert.Equal(t, 1, stored, "the version the path is at")
			assert.Equal(t, 0, expected, "a creation asks for no version")
			if err != nil {
				assert.Contains(t, err.Error(), path+" exists, at version 1; it was to be created new")
			}
			assert.Equal(t, 1, asLeft.passes, "one pass: the refusal was not read again")
			assert.Equal(t, rivalNote, got.Content, "the rival's content stands")
			assert.Equal(t, 1, got.Version, "the rival's version stands")
			assert.Len(t, f.versions(t, path), 1, "nothing was written over the rival")
		})
	}
}

// An unchecked write over a concept the read met, moved on by another writer since, is read again and decided
// again: that is the race the retry is for, and it stays.
func TestAnUncheckedWriteThatMetAnotherIsDecidedAgain(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	const note = "---\ntype: Note\n---\nfirst\n"
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note)
	require.NoError(t, err)

	// The read of the write meets version 1; another writer's put lands before the store judges.
	asMoved := &movedOnWrite{Store: f.repo, svc: f.svc, slug: f.slug, path: "notes/a", content: note + "the rival's\n",
		rival: &store.Token{Name: "rival", Scopes: []string{store.ScopeRead, store.ScopeWrite}}}
	svc = New(asMoved, nil, slog.New(slog.DiscardHandler), Config{})
	_, created, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", note+"mine\n")
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 2, asMoved.passes, "read again, decided again")
	got := mustGet(t, svc, &store.Token{Scopes: []string{store.ScopeRead}}, f.slug, "notes/a")
	assert.Equal(t, 3, got.Version, "the last write stands, over the version it met")
	assert.Equal(t, note+"mine\n", got.Content)
}

// movedOnWrite is the store as a second writer left it: before the write of one path reaches the store, another
// writer's version of the concept the read met has landed.
type movedOnWrite struct {
	store.Store
	svc        *Service
	slug, path string
	content    string
	rival      *store.Token
	made       bool
	passes     int
}

//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *movedOnWrite) UpsertConceptIn(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions) (store.UpsertConceptResult, error) {
	if c.Path == s.path && !s.made {
		s.made = true
		if _, _, err := s.svc.PutConcept(ctx, s.rival, s.slug, s.path, s.content); err != nil {
			return store.UpsertConceptResult{}, err
		}
	}
	s.passes++
	return s.Store.UpsertConceptIn(ctx, c, b, actor, o)
}

// movedWithRival answers a write of one path with ErrMoved, after moving the base into a database of its own and
// making a rival's concept stand at the path there: the base moved between the caller's read of the path and the
// write, and the path is taken in the database the registry names now.
type movedWithRival struct {
	store.Store
	svc                      *Service
	open                     store.OpenDatabase
	dsn, slug, path, content string
	rival                    *store.Token
	moved                    bool
	passes                   int
}

//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *movedWithRival) UpsertConceptIn(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions) (store.UpsertConceptResult, error) {
	if c.Path != s.path || s.moved {
		return s.Store.UpsertConceptIn(ctx, c, b, actor, o)
	}
	s.moved, s.passes = true, s.passes+1
	if _, err := s.MigrateBase(ctx, b, s.dsn, s.open, store.AuditRow{Actor: "cli:migrate-bases", Action: store.ActionBundleMigrate}); err != nil {
		return store.UpsertConceptResult{}, err
	}
	// The rival's write goes where the registry names the base now: the base's own database.
	if _, _, err := s.svc.PutConcept(ctx, s.rival, s.slug, s.path, s.content); err != nil {
		return store.UpsertConceptResult{}, err
	}
	return store.UpsertConceptResult{}, store.ErrMoved
}

// A creation is one wherever the write is sent. The base moved between task_create's read of the path and its
// write, and a concept stands at the path in the database the registry names now: the task is refused there, with
// the words it is refused at home, and is not read again and written over the concept.
func TestACreateIsRefusedWhereverTheWriteIsSent(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.DiscardHandler)
	older := New(home, nil, logger, Config{})
	b, err := older.CreateBundle(t.Context(), "agent", "older", "", "")
	require.NoError(t, err)
	teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))

	const path, rivalNote = "notes/meanwhile", "---\ntype: Note\ntitle: the rival's\n---\nthe rival's text\n"
	asMoved := &movedWithRival{Store: home, dsn: dsn, slug: "older", path: path, content: rivalNote,
		open: store.OpenDatabase(teststore.BaseOpener(t, dsn)), rival: &store.Token{Name: "rival", Scopes: []string{store.ScopeRead, store.ScopeWrite}}}
	svc := New(asMoved, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	asMoved.svc = svc
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}

	_, err = svc.TaskCreate(t.Context(), writer, "older", TaskInput{Title: "Meanwhile", Path: path})

	require.True(t, asMoved.moved, "the write met the move")
	assert.ErrorIs(t, err, ErrVersionConflict, "the creation was refused in the base's database")
	if err != nil {
		assert.Contains(t, err.Error(), path+" exists, at version 1; it was to be created new")
	}
	got := mustGet(t, svc, &store.Token{Scopes: []string{store.ScopeRead}}, "older", path)
	assert.Equal(t, rivalNote, got.Content, "the rival's content stands")
	assert.Equal(t, 1, got.Version, "the rival's version stands")
}
