package service

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/internal/usage"
)

// A concept's reads through the service, with the test server: what a search and a direct read count, what
// counts nothing, and what a write leaves alone. The process's meter is bound to the repository from the start
// and flushes by hand alone, when the test asks; a figure is read back through the listing, which counts nothing.

// meteredService is a service over the test server with the process's meter bound to its repository.
func meteredService(t *testing.T, provider embed.Provider) (*Service, *usage.Meter) {
	t.Helper()
	repo := store.New(testdb.New(t))
	meter := usage.NewMeter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), usage.ByHand())
	meter.Bind(repo)
	t.Cleanup(func() { _ = meter.Close(t.Context()) })
	return New(repo, provider, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{Meter: meter}), meter
}

func noteFile(title, body string) string {
	return "---\ntype: Note\ntitle: " + title + "\n---\n## Notes\n\n" + body + "\n"
}

// figures are the bundle's concepts by path with their reads.
func figures(t *testing.T, svc *Service, tok *store.Token) map[string]store.Reads {
	t.Helper()
	rows, err := svc.ListConceptUse(t.Context(), tok, "kb", "", false, UseQuery{})
	require.NoError(t, err)
	out := make(map[string]store.Reads, len(rows))
	for i := range rows {
		out[rows[i].Path] = rows[i].Reads
	}
	return out
}

// A search counts every concept of its answer once, under the mode that answered: the vectors, or the words when
// they answered — asked for, or as the fallback. Two searches before one flush leave their sum, the time of the
// last read is written with them, and a search the server made on its own counts nothing.
func TestASearchCountsEachConceptOfItsAnswerOnce(t *testing.T) {
	fake := embed.NewFake(testdb.DefaultDim)
	svc, meter := meteredService(t, fake)
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", "kb", "", "")
	require.NoError(t, err)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	files := map[string]string{
		"notes/deploy":   noteFile("deploy", "Деплой идёт через ansible."),
		"notes/returned": noteFile("returned", "Аренда квартир и docker."),
		"notes/idle":     noteFile("idle", "Тишина."),
	}
	for p, content := range files {
		_, _, err := svc.PutConcept(ctx, writer, "kb", p, content)
		require.NoError(t, err)
	}
	reader := token(t, svc, store.ScopeRead)
	flush := func() {
		require.NoError(t, meter.Flush(ctx))
	}

	// The vectors: the two concepts of a two-hit answer, once each.
	byVectors, err := svc.Search(ctx, reader, &Query{Text: "ansible", Bundle: "kb", Limit: 2})
	require.NoError(t, err)
	require.Equal(t, ModeVector, byVectors.Mode)
	require.Len(t, byVectors.Hits, 2)
	assert.Equal(t, int64(2), held(t, meter), "two concepts are held, one read each")

	// The words as the fallback of a failing provider, and the words asked for: the same figure grows.
	fake.Err = errors.New("the provider is down")
	fallback, err := svc.Search(ctx, reader, &Query{Text: "ansible", Bundle: "kb"})
	require.NoError(t, err)
	require.Equal(t, modeFTS, fallback.Mode)
	fake.Err = nil
	byWords, err := svc.Search(ctx, reader, &Query{Text: "ansible", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	require.Equal(t, modeFTS, byWords.Mode)
	require.Len(t, byWords.Hits, 1)
	require.Equal(t, "notes/deploy", byWords.Hits[0].Path)

	// A search of a bundle the token may not read is refused before it is made: nothing is held for it.
	other, err := svc.CreateBundle(ctx, "admin", "other", "", "")
	require.NoError(t, err)
	restricted := &store.Token{Name: "restricted", Scopes: []string{store.ScopeRead}, BundleIDs: []string{other.ID}}
	_, err = svc.Search(ctx, restricted, &Query{Text: "ansible", Bundle: "kb"})
	require.Error(t, err)
	assert.Equal(t, int64(4), held(t, meter), "the refused search holds nothing: the two of the vectors and two of the words")
	_, err = svc.ReadConcept(ctx, restricted, "kb", "notes/deploy")
	require.Error(t, err)
	assert.Equal(t, int64(4), held(t, meter), "the refused read holds nothing")

	// A search the server made on its own logs nothing and counts nothing.
	_, err = svc.Search(ctx, reader, &Query{Text: "ansible", Bundle: "kb", Limit: 3, Unlogged: true})
	require.NoError(t, err)
	assert.Equal(t, int64(4), held(t, meter), "an unlogged search counts nothing")

	// A benchmark's search is logged like any search, and counts nothing: a bundle's never-returned
	// concepts stay never-returned under capsa eval run.
	_, err = svc.Search(ctx, reader, &Query{Text: "ansible", Bundle: "kb", Limit: 3, Uncounted: true})
	require.NoError(t, err)
	assert.Equal(t, int64(4), held(t, meter), "an uncounted search counts nothing")

	flush()
	got := figures(t, svc, reader)
	require.Len(t, got, 3)
	for _, p := range []string{byVectors.Hits[0].Path, byVectors.Hits[1].Path} {
		assert.Equal(t, int64(1), got[p].Vector, "%s stood once in the answer of the vectors", p)
	}
	assert.Equal(t, int64(2), got["notes/deploy"].Words)
	assert.Equal(t, int64(0), got["notes/returned"].Words)
	assert.Equal(t, int64(0), got["notes/idle"].Words)
	for p, r := range got {
		assert.Equal(t, int64(0), r.Direct, "%s", p)
		if r.Vector+r.Words > 0 {
			require.NotNil(t, r.LastAt, "%s: the time of its first read", p)
		} else {
			assert.Nil(t, r.LastAt, "%s: never in an answer, no time", p)
		}
	}

	// Two searches before one flush leave their sum.
	_, err = svc.Search(ctx, reader, &Query{Text: "ansible", Bundle: "kb", Limit: 3})
	require.NoError(t, err)
	_, err = svc.Search(ctx, reader, &Query{Text: "ansible", Bundle: "kb", Limit: 3})
	require.NoError(t, err)
	flush()
	var sum int64
	for p, r := range figures(t, svc, reader) {
		sum += r.Vector
		assert.Equal(t, got[p].Words, r.Words, "%s: the words are the same", p)
	}
	assert.Equal(t, int64(2+3+3), sum, "every search's concepts once, summed over the flushes: two hits, then three, then three")
}

// held is how many reads the meter holds now.
func held(t *testing.T, meter *usage.Meter) int64 {
	t.Helper()
	_, reads := meter.HeldReads()
	return reads
}

// A direct read grows the third figure — the file, a section of it, one of its versions — and a read that is
// refused grows nothing. A get that is no read of a person or an agent — the one before a write — counts nothing.
func TestADirectReadGrowsItsFigureAndARefusedOneCountsNothing(t *testing.T) {
	svc, meter := meteredService(t, nil)
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", "kb", "", "")
	require.NoError(t, err)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err = svc.PutConcept(ctx, writer, "kb", "notes/deploy", noteFile("deploy", "Деплой идёт через ansible."))
	require.NoError(t, err)
	reader := token(t, svc, store.ScopeRead)

	_, err = svc.ReadConcept(ctx, reader, "kb", "notes/none")
	require.ErrorIs(t, err, store.ErrNotFound)
	concepts, reads := meter.HeldReads()
	assert.Equal(t, int64(0), concepts+reads, "a concept that is not there holds nothing")

	_, err = svc.ReadConcept(ctx, reader, "kb", "notes/deploy")
	require.NoError(t, err)
	v, sec, err := svc.ReadFile(ctx, reader, "kb", "notes/deploy", "Notes", 0)
	require.NoError(t, err)
	require.True(t, sec.Found)
	svc.CountRead(v)
	_, err = svc.ConceptVersion(ctx, reader, "kb", "notes/deploy", 1)
	require.NoError(t, err)
	_, err = svc.ConceptVersion(ctx, reader, "kb", "notes/deploy", 9)
	require.Error(t, err, "a version the concept never had")
	_, err = svc.GetConcept(ctx, reader, "kb", "notes/deploy")
	require.NoError(t, err)
	concepts, reads = meter.HeldReads()
	assert.Equal(t, int64(1), concepts)
	assert.Equal(t, int64(3), reads, "the file, its section and its version; not the get, not the version that is not there")

	require.NoError(t, meter.Flush(ctx))
	got := figures(t, svc, reader)["notes/deploy"]
	assert.Equal(t, store.Reads{Vector: 0, Words: 0, Direct: 3, LastAt: got.LastAt}, got)
	require.NotNil(t, got.LastAt)
	_, reads = meter.HeldReads()
	assert.Equal(t, int64(0), reads, "the listing that read the figures back counts nothing")
}

// An import, an edit and a relink leave the figures as they stood; an export writes none of them and counts
// nothing; the statistics name the never-returned and the returned-never-opened.
func TestAnImportAnEditAndARelinkLeaveTheReadsAndAnExportCarriesNone(t *testing.T) {
	svc, meter := meteredService(t, nil)
	ctx := t.Context()
	dir := writeFiles(t, map[string]string{
		"notes/deploy.md":   noteFile("deploy", "Деплой идёт через ansible."),
		"notes/returned.md": noteFile("returned", "Аренда квартир и docker."),
		"notes/idle.md":     noteFile("idle", "Тишина."),
	})
	st, err := svc.ImportBundle(ctx, "cli:import", dir, "kb", false, false)
	require.NoError(t, err)
	require.Equal(t, 3, st.Created)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	reader := token(t, svc, store.ScopeRead)
	_, err = svc.Search(ctx, reader, &Query{Text: "ansible docker", Bundle: "kb"})
	require.NoError(t, err)
	_, err = svc.ReadConcept(ctx, reader, "kb", "notes/deploy")
	require.NoError(t, err)
	require.NoError(t, meter.Flush(ctx))
	stood := figures(t, svc, reader)
	require.Equal(t, int64(1), stood["notes/deploy"].Words)
	require.Equal(t, int64(1), stood["notes/deploy"].Direct)
	require.Equal(t, int64(1), stood["notes/returned"].Words)
	require.Equal(t, store.Reads{}, stood["notes/idle"], "never in an answer, never opened")

	same := func(when string) {
		t.Helper()
		assert.Equal(t, stood, figures(t, svc, reader), when)
	}

	// An import over the bundle: the file it changes is stored, the figures stay.
	changed := noteFile("deploy", "Деплой идёт через ansible и docker.")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes", "deploy.md"), []byte(changed), 0o644))
	st, err = svc.ImportBundle(ctx, "cli:import", dir, "kb", false, false)
	require.NoError(t, err)
	require.Equal(t, 1, st.Updated, "the changed file alone is stored")
	require.Equal(t, 2, st.Unchanged)
	same("an import leaves the figures as they stood")

	// An edit: a new version of the file, the figures the same.
	_, _, err = svc.EditConcept(ctx, writer, "kb", "notes/deploy", &Edit{Section: "Notes", Content: "One more line.", Append: true})
	require.NoError(t, err)
	same("an edit leaves the figures as they stood")

	// A relink pass over the stored files.
	_, _, err = svc.RelinkAll(ctx)
	require.NoError(t, err)
	same("a relink leaves the figures as they stood")
	v, err := svc.GetConcept(ctx, reader, "kb", "notes/deploy")
	require.NoError(t, err)

	// An export writes the file alone.
	out := filepath.Join(t.TempDir(), "kb")
	n, err := svc.ExportBundle(ctx, "kb", out, false)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, 3)
	b, err := os.ReadFile(filepath.Join(out, "notes", "deploy.md"))
	require.NoError(t, err)
	assert.Equal(t, v.Content, string(b), "an export carries no figure")
	same("an export counts nothing")
	_, reads := meter.HeldReads()
	assert.Equal(t, int64(0), reads)

	// The two counts of the bundle.
	counts, err := svc.BundleReadsOf(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, &BundleReadCounts{Slug: "kb", NeverReturned: 1, ReturnedNeverOpened: 1}, counts)
	_, err = svc.BundleReadsOf(ctx, "none")
	require.ErrorIs(t, err, ErrNoBundle)
	stats, err := svc.StatsOf(ctx, "kb")
	require.NoError(t, err)
	require.NotNil(t, stats.Reads)
	assert.Equal(t, counts, stats.Reads)
	plain, err := svc.Stats(ctx)
	require.NoError(t, err)
	assert.Nil(t, plain.Reads, "the installation's dashboard names no bundle's counts")
}

// The listing through the service: in path order with each row's reads, or every concept ordered by the figure
// asked for; the two filters; a prefix narrows both; a query that makes no sense is refused by name.
func TestTheListingByUseThroughTheService(t *testing.T) {
	svc, meter := meteredService(t, nil)
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", "kb", "", "")
	require.NoError(t, err)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	for p, content := range map[string]string{
		"notes/deploy":   noteFile("deploy", "Деплой идёт через ansible."),
		"notes/returned": noteFile("returned", "Аренда квартир и ansible и docker."),
		"notes/idle":     noteFile("idle", "Тишина."),
		"ops/idle":       noteFile("ops idle", "Тишина."),
	} {
		_, _, err = svc.PutConcept(ctx, writer, "kb", p, content)
		require.NoError(t, err)
	}
	reader := token(t, svc, store.ScopeRead)
	for range 2 {
		_, err = svc.Search(ctx, reader, &Query{Text: "ansible", Bundle: "kb"})
		require.NoError(t, err)
	}
	_, err = svc.ReadConcept(ctx, reader, "kb", "notes/deploy")
	require.NoError(t, err)
	require.NoError(t, meter.Flush(ctx))

	paths := func(rows []store.ConceptUse) string {
		var out strings.Builder
		for i := range rows {
			out.WriteString(rows[i].Path)
			out.WriteByte(' ')
		}
		return out.String()
	}
	plain, err := svc.ListConceptUse(ctx, reader, "kb", "", false, UseQuery{})
	require.NoError(t, err)
	assert.Equal(t, "notes/deploy notes/idle notes/returned ops/idle ", paths(plain), "path order, no sort")
	assert.Equal(t, int64(2), plain[0].Reads.Words)
	assert.Equal(t, int64(1), plain[0].Reads.Direct)
	assert.Equal(t, store.Reads{}, plain[1].Reads)

	for _, tc := range []struct {
		name   string
		q      UseQuery
		prefix string
		want   string
	}{
		{"reads, the most first", UseQuery{Sort: "reads"}, "", "notes/deploy notes/returned notes/idle ops/idle "},
		{"opened, the most first", UseQuery{Sort: "opened"}, "", "notes/deploy notes/idle notes/returned ops/idle "},
		{"opened, the least first", UseQuery{Sort: "opened", Order: "asc"}, "", "notes/idle notes/returned ops/idle notes/deploy "},
		{"an order alone is by reads", UseQuery{Order: "asc"}, "", "notes/idle ops/idle notes/deploy notes/returned "},
		{"unread", UseQuery{Unread: true}, "", "notes/idle ops/idle "},
		{"unopened", UseQuery{Unopened: true}, "", "notes/returned "},
		{"unread under a prefix", UseQuery{Unread: true}, "ops", "ops/idle "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := svc.ListConceptUse(ctx, reader, "kb", tc.prefix, false, tc.q)
			require.NoError(t, err)
			assert.Equal(t, tc.want, paths(rows))
		})
	}

	for _, tc := range []struct {
		q    UseQuery
		want error
	}{
		{UseQuery{Sort: "sum"}, ErrInvalidSort},
		{UseQuery{Sort: "reads", Order: "sideways"}, ErrInvalidOrder},
		{UseQuery{Unread: true, Unopened: true}, ErrInvalidUseFilter},
	} {
		_, err := svc.ListConceptUse(ctx, reader, "kb", "", false, tc.q)
		require.ErrorIs(t, err, tc.want)
	}
	_, err = svc.ListConceptUse(ctx, reader, "none", "", false, UseQuery{Sort: "reads"})
	require.ErrorIs(t, err, ErrNoBundle)
}
