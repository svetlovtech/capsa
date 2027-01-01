package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

func kinds(page *ChangePage) []string {
	out := make([]string, len(page.Changes))
	for i, c := range page.Changes { //nolint:gocritic // rangeValCopy: a page's rows read by value, 136 bytes a row; the loop writes through none
		out[i] = c.Kind
	}
	return out
}

// A nil cursor is a baseline at the head: no changes, and next is the head of the log, so that
// a client that starts there hears of what comes next and replays nothing of the past. The
// baseline names a bundle it cannot read like an unknown one.
func TestChangesBaseline(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	for _, slug := range []string{fixtureAlpha, fixtureBeta} {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, notePathA, "---\ntype: Note\n---\n"+slug+"\n")
		require.NoError(t, err)
	}
	head, err := svc.Changes(t.Context(), writer, nil, "", 0)
	require.NoError(t, err)
	assert.Empty(t, head.Changes, "the baseline is not a replay of the log")
	assert.False(t, head.HasMore)
	assert.Positive(t, head.Next)

	_, _, err = svc.PutConcept(t.Context(), writer, fixtureAlpha, "notes/next", "---\ntype: Note\n---\nnext\n")
	require.NoError(t, err)
	page, err := svc.Changes(t.Context(), writer, &head.Next, "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1, "only what came after the baseline")
	assert.Equal(t, "notes/next", page.Changes[0].Path)
	assert.Greater(t, page.Changes[0].Cursor, head.Next, "the change comes after the head the baseline stopped at")
	assert.Equal(t, page.Changes[0].Cursor, page.Next, "and nothing else did")

	// A baseline narrowed to a bundle is still the log's head, and names
	// the bundle like every read: a bundle that is not there is not found.
	_, err = svc.Changes(t.Context(), writer, nil, fixtureAlpha, 0)
	require.NoError(t, err)
	_, err = svc.Changes(t.Context(), writer, nil, "ghost", 0)
	require.ErrorIs(t, err, ErrNoBundle)

	// A cursor below zero is the beginning.
	negative := new(int64(-5))
	page, err = svc.Changes(t.Context(), writer, negative, "", 0)
	require.NoError(t, err)
	assert.Len(t, page.Changes, 3)
}

// The console's first page is the bundles' own newest, newest first: a bundle's last change is
// shown although other bundles wrote after it — a page read forward from a cursor of the whole log
// would pass it by. next is the head of the whole log, where a poll resumes; has_more when older rows wait.
func TestRecentChangesIsTheBundlesOwnWindow(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, fixtureAlpha, notePathA, "---\ntype: Note\n---\nalpha\n")
	require.NoError(t, err)
	for _, path := range []string{"notes/1", notePath2, notePath3} {
		_, _, err := svc.PutConcept(t.Context(), writer, fixtureBeta, path, "---\ntype: Note\n---\n"+path+"\n")
		require.NoError(t, err)
	}
	paths := func(page *ChangePage) []string {
		out := make([]string, len(page.Changes))
		for i, c := range page.Changes {
			out[i] = c.Path
		}
		return out
	}

	page, err := svc.recentChanges(t.Context(), writer, fixtureAlpha, 10)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1, "the bundle's newest, although three changes of another bundle came after it")
	assert.Equal(t, []string{notePathA}, paths(page))
	assert.False(t, page.HasMore)
	base, err := svc.Changes(t.Context(), writer, nil, "", 0)
	require.NoError(t, err)
	assert.Equal(t, base.Next, page.Next, "the head of the whole log")

	page, err = svc.recentChanges(t.Context(), writer, "", 2)
	require.NoError(t, err)
	require.Len(t, page.Changes, 2)
	assert.Equal(t, []string{notePath3, notePath2}, paths(page), "newest first")
	assert.True(t, page.HasMore, "older changes wait")
	assert.Equal(t, base.Next, page.Next)

	page, err = svc.recentChanges(t.Context(), writer, fixtureBeta, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{notePath3, notePath2, "notes/1"}, paths(page))
	assert.False(t, page.HasMore)

	_, err = svc.recentChanges(t.Context(), writer, "ghost", 0)
	require.ErrorIs(t, err, ErrNoBundle, "a bundle that is not there is not found, as on the feed")

	_, _, err = svc.PutConcept(t.Context(), writer, fixtureAlpha, notePathB, "---\ntype: Note\n---\nb\n")
	require.NoError(t, err)
	next, err := svc.Changes(t.Context(), writer, &page.Next, fixtureAlpha, 10)
	require.NoError(t, err)
	require.Len(t, next.Changes, 1, "a poll from the newest page's cursor hears of what came after it, and of nothing shown")
	assert.Equal(t, notePathB, next.Changes[0].Path)
}

// The feed shows what changed the knowledge, in order, with the version after each change: two
// writes of one concept are two rows with two versions. It does not show what is not a change of
// knowledge — a token, an empty bundle's creation, a lint run's summary, a no-op write.
func TestChangesShowsWhatChanged(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFake(store.VectorDim))
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	page, err := svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	assert.Empty(t, page.Changes, "nothing happened yet")
	assert.Positive(t, page.Next, "Next is the head of the log — the token's own row is there, and is not a change")
	assert.False(t, page.HasMore)

	// Both lint-clean, so that the linter's fix below touches the bare note only.
	const note = "---\ntype: Note\ntitle: N\ndescription: d\n---\n# N\n\nfirst\n"
	v, _, err := svc.PutConcept(t.Context(), writer, "kb", notePathA, note)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", notePathA, note)
	require.NoError(t, err, "the same file again: nothing changed")
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", notePathA, strings.Replace(note, "first", "second", 1), ExpectVersion(v.Version))
	require.NoError(t, err)
	_, _, err = svc.EditConcept(t.Context(), writer, "kb", notePathA, &Edit{Section: "N", Content: "third"})
	require.NoError(t, err)
	_, err = svc.DeprecateConcept(t.Context(), writer, "kb", notePathA, "")
	require.NoError(t, err)
	task, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "t"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), writer, "kb", task.Path, "")
	require.NoError(t, err)
	_, err = svc.CompleteTask(t.Context(), writer, "kb", task.Path)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/bare", "---\ntype: Note\n---\n# Bare\n\ntext\n")
	require.NoError(t, err)
	_, _, err = svc.FixBundle(t.Context(), writer, "kb", true)
	require.NoError(t, err)
	// Not changes: a token, an empty bundle.
	_, _, err = svc.tokens.CreateToken(t.Context(), fixtureAdmin, fixtureOther, nil, nil)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), fixtureAdmin, "empty", "", "")
	require.NoError(t, err)

	page, err = svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 9)
	assert.Equal(t, []string{auditConceptPut, auditConceptPut, auditConceptEdit, "concept.deprecate",
		auditTaskCreate, auditTaskClaim, auditTaskComplete, auditConceptPut, auditConceptPut}, kinds(page))
	var versions []int
	cursors := make([]int64, 0, len(page.Changes))
	for _, c := range page.Changes {
		if c.Path == notePathA {
			versions = append(versions, c.Version)
		}
		assert.Equal(t, "kb", c.Bundle, c.Kind)
		cursors = append(cursors, c.Cursor)
	}
	assert.Equal(t, []int{1, 2, 3, 4}, versions, "the version after each change; the no-op put is not there")
	assert.True(t, isSorted(cursors), "oldest first")
	assert.False(t, page.HasMore, "one page holds them all")
	// A page that is not full ends at the head of the log — past the rows after the last change,
	// which are not the feed's — so a client that resumes from next has nothing to see again.
	assert.GreaterOrEqual(t, page.Next, cursors[len(cursors)-1])
	resumed, err := svc.Changes(t.Context(), writer, new(page.Next), "", 0)
	require.NoError(t, err)
	assert.Empty(t, resumed.Changes)
	assert.Equal(t, "notes/bare", page.Changes[8].Path, "the lint fix's concept is a put")
	assert.Equal(t, 2, page.Changes[8].Version, "after the fix")
	assert.Equal(t, 1, page.Changes[7].Version, "the bare note's first put")

	// Every change once, oldest first, across pages of two.
	var all []int64
	since := int64(0)
	for range 10 {
		p, err := svc.Changes(t.Context(), writer, &since, "", 2)
		require.NoError(t, err)
		require.LessOrEqual(t, len(p.Changes), 2)
		for _, c := range p.Changes {
			all = append(all, c.Cursor)
		}
		since = p.Next
		if !p.HasMore {
			break
		}
	}
	assert.Equal(t, cursors, all, "the same cursors, in the same order, no repeat")

	// A cursor past the head is an empty page with the head as next.
	past, err := svc.Changes(t.Context(), writer, new(page.Next+1000), "", 10)
	require.NoError(t, err)
	assert.Empty(t, past.Changes)
	assert.Equal(t, page.Next, past.Next, "the head, not the cursor asked for")
	assert.False(t, past.HasMore)

	// The limit: 0 is a hundred, one is one and says more follow.
	one, err := svc.Changes(t.Context(), writer, new(int64(0)), "", 1)
	require.NoError(t, err)
	require.Len(t, one.Changes, 1)
	assert.True(t, one.HasMore)
	assert.Equal(t, cursors[0], one.Next, "the last change of a full page")
}

func isSorted(xs []int64) bool {
	for i := 1; i < len(xs); i++ {
		if xs[i] <= xs[i-1] {
			return false
		}
	}
	return len(xs) > 1
}

// A token restricted to a bundle sees that bundle's changes only; a read-only token reads the
// feed; the page is JSON in snake_case. A named bundle narrows the feed and must be one the token
// may read; every change carries the actor, a token's name.
func TestChangesRestrictionAndScope(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, fixtureAlpha, notePathA, "---\ntype: Note\n---\nalpha\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, fixtureBeta, notePathB, "---\ntype: Note\n---\nbeta\n")
	require.NoError(t, err)
	_, restricted, err := svc.tokens.CreateToken(t.Context(), fixtureAdmin, "alpha-only", []string{store.ScopeRead}, []string{fixtureAlpha})
	require.NoError(t, err)
	page, err := svc.Changes(t.Context(), restricted, new(int64(0)), "", 0)
	require.NoError(t, err, "a read-only token reads the feed")
	require.Len(t, page.Changes, 1, "a foreign bundle's change never appears")
	assert.Equal(t, fixtureAlpha, page.Changes[0].Bundle)
	assert.Equal(t, notePathA, page.Changes[0].Path)
	assert.Equal(t, writer.Name, page.Changes[0].Actor, "whose write it was: an identifier")
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"changes":[{"cursor":`)
	assert.Contains(t, string(raw), `"kind":"concept.put"`)
	assert.Contains(t, string(raw), `"actor":"`+writer.Name+`"`)
	assert.Contains(t, string(raw), `"next":`)
	assert.Contains(t, string(raw), `"has_more":false`)

	// The bundle named: the token's own bundle narrows the feed; one it may not read answers like an unknown one.
	page, err = svc.Changes(t.Context(), restricted, new(int64(0)), fixtureAlpha, 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	assert.Equal(t, fixtureAlpha, page.Changes[0].Bundle)
	_, err = svc.Changes(t.Context(), restricted, new(int64(0)), fixtureBeta, 0)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle named is not found")
	_, err = svc.Changes(t.Context(), restricted, new(int64(0)), "ghost", 0)
	require.ErrorIs(t, err, ErrNoBundle)

	// The unrestricted token narrows to any bundle; with no bundle named it sees both.
	page, err = svc.Changes(t.Context(), writer, new(int64(0)), fixtureBeta, 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	assert.Equal(t, fixtureBeta, page.Changes[0].Bundle)
	page, err = svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	assert.Len(t, page.Changes, 2)
}

// A pruned concept appears as deleted, with the version it had; the prune touches the imported
// bundle's concepts only — another bundle's concept of the same path stands. A bundle's deletion
// is one change naming the bundle, although the bundle row is gone.
func TestChangesDeletes(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	// kb's concepts are an import's: a prune takes back what an import gave alone.
	seeded := writeFiles(t, map[string]string{
		"notes/kept.md": "---\ntype: Note\n---\nkept\n",
		"notes/gone.md": "---\ntype: Note\n---\ngone\n",
	})
	_, err := svc.ImportBundle(t.Context(), "import", seeded, "kb", false, false)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, fixtureOther, "notes/kept", "---\ntype: Note\n---\nkept\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, fixtureOther, "notes/gone", "---\ntype: Note\n---\ngone\n")
	require.NoError(t, err)
	// The feed from the head before the import: the seeding is behind it.
	before, err := svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	since := before.Next
	root := writeFiles(t, map[string]string{"notes/kept.md": "---\ntype: Note\n---\nkept\n"})
	_, err = svc.ImportBundle(t.Context(), "import", root, "kb", true, false)
	require.NoError(t, err)
	page, err := svc.Changes(t.Context(), writer, new(since), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 2)
	assert.Equal(t, []string{"concept.delete", auditBundleImport}, kinds(page), "the delete precedes the import's own row: one transaction")
	deleted := page.Changes[0]
	assert.Equal(t, Change{Cursor: deleted.Cursor, At: deleted.At, Kind: "concept.delete", Actor: "import", Bundle: "kb", Path: "notes/gone", Version: 1}, deleted,
		"the version it had, the bundle's slug, and whose import it was")
	_, err = svc.GetConcept(t.Context(), writer, fixtureOther, "notes/gone")
	require.NoError(t, err, "the other bundle's concept of the same path stands")

	require.NoError(t, svc.DeleteBundle(t.Context(), fixtureAdmin, "kb"))
	page, err = svc.Changes(t.Context(), writer, new(page.Next), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	assert.Equal(t, Change{Cursor: page.Changes[0].Cursor, At: page.Changes[0].At, Kind: "bundle.delete", Actor: fixtureAdmin, Bundle: "kb"}, page.Changes[0],
		"one change for the bundle, its slug read from the row since the bundle is gone")
}

// The feed reads no content: a marker written through a put — its title and
// its body — is in the database, and in no page. Identifiers and versions
// only, whatever was written.
func TestChangesOpenNothing(t *testing.T) {
	svc, _ := newService(t, embedtest.NewFake(store.VectorDim))
	writer := token(t, svc, store.ScopeWrite)
	const marker = "FEED-91cc-content-never-in-a-page"
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", notePathA, "---\ntype: Note\ntitle: "+marker+"\n---\n"+marker+"\n")
	require.NoError(t, err)
	got, err := svc.GetConcept(t.Context(), writer, "kb", notePathA)
	require.NoError(t, err)
	require.Contains(t, got.Content, marker, "it is stored, all of it")
	page, err := svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	assert.Equal(t, notePathA, page.Changes[0].Path, "the path is an identifier: it is the feed's to show")
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), marker)
}

// The feed opens at a time: the page from the first row at or after it — the rows the cursor before
// that row answers — the beginning before the first row, the baseline's page after the last; the
// token's restriction holds as on every read. The rows' `at` is the server's clock and nothing in the
// service sets it, so the times asked are the rows' own (the seek itself is the store's own test).
func TestChangesAt(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	for _, path := range []string{"notes/a", "notes/b", "notes/c"} {
		_, _, err := svc.PutConcept(t.Context(), writer, fixtureAlpha, path, "---\ntype: Note\n---\n"+path+"\n")
		require.NoError(t, err)
	}
	whole, err := svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(whole.Changes), 3)
	first, last := whole.Changes[0], whole.Changes[len(whole.Changes)-1]

	// Before the first row: the beginning, the page since 0 answers.
	fromStart, err := svc.changesAt(t.Context(), writer, first.At.Add(-time.Hour), "", 0)
	require.NoError(t, err)
	assert.Equal(t, whole, fromStart)

	// A row's own time opens the feed at that row: the page the cursor
	// before it answers. A time after the last row is the baseline's page.
	atFirst, err := svc.changesAt(t.Context(), writer, first.At, "", 0)
	require.NoError(t, err)
	before := first.Cursor - 1
	byCursor, err := svc.Changes(t.Context(), writer, &before, "", 0)
	require.NoError(t, err)
	assert.Equal(t, byCursor, atFirst)
	after, err := svc.changesAt(t.Context(), writer, last.At.Add(24*time.Hour), "", 0)
	require.NoError(t, err)
	assert.Empty(t, after.Changes, "no row is at or after the time: nothing to replay")
	assert.False(t, after.HasMore)
	base, err := svc.Changes(t.Context(), writer, nil, "", 0)
	require.NoError(t, err)
	assert.Equal(t, base.Next, after.Next, "and the cursor is the head, where the baseline's is")

	// A later row's time: from the first row at or after it on. The limit and the cursor are the
	// feed's own: a page cut at the limit resumes after its last row. A bound inside a row's
	// millisecond is after that row: the rows are stamped to the millisecond, and a bound rounded
	// down would take the row of its own millisecond for one at it.
	inside, err := svc.changesAt(t.Context(), writer, first.At.Add(time.Microsecond), "", 0)
	require.NoError(t, err)
	afterFirst, err := svc.Changes(t.Context(), writer, &first.Cursor, "", 0)
	require.NoError(t, err)
	assert.Equal(t, afterFirst.Changes, inside.Changes)

	// The rows are stamped to the millisecond, and two may share one: the seek opens at the first
	// row at or after the time, whichever shares the millisecond with it.
	second := whole.Changes[1]
	for _, c := range whole.Changes {
		if !c.At.Before(second.At) {
			second = c
			break
		}
	}
	cut, err := svc.changesAt(t.Context(), writer, second.At, "", 1)
	require.NoError(t, err)
	require.Len(t, cut.Changes, 1)
	assert.Equal(t, second.Path, cut.Changes[0].Path)
	assert.True(t, cut.HasMore)
	assert.Equal(t, second.Cursor, cut.Next)
	resumed, err := svc.Changes(t.Context(), writer, &cut.Next, "", 0)
	require.NoError(t, err)
	require.NotEmpty(t, resumed.Changes)
	for _, c := range resumed.Changes {
		assert.Greater(t, c.Cursor, second.Cursor)
	}

	// The bundle named narrows, and one the token may not read answers as unknown; a restricted token's page never shows a foreign bundle.
	_, _, err = svc.PutConcept(t.Context(), writer, fixtureBeta, notePathB, "---\ntype: Note\n---\nbeta\n")
	require.NoError(t, err)
	_, restricted, err := svc.tokens.CreateToken(t.Context(), fixtureAdmin, "alpha-only", []string{store.ScopeRead}, []string{fixtureAlpha})
	require.NoError(t, err)
	page, err := svc.changesAt(t.Context(), restricted, first.At.Add(-time.Hour), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 3, "a foreign bundle's change never appears")
	for _, c := range page.Changes {
		assert.Equal(t, fixtureAlpha, c.Bundle)
	}
	_, err = svc.changesAt(t.Context(), restricted, first.At, fixtureBeta, 0)
	assert.ErrorIs(t, err, ErrNoBundle, "a foreign bundle named is not found")
	_, err = svc.changesAt(t.Context(), restricted, first.At, "ghost", 0)
	assert.ErrorIs(t, err, ErrNoBundle)
}

// A path that names no concept — one that normalizes to nothing, as `/`, `.md`, a space and `//` do
// — is refused, never answered with the bundle's whole feed: narrowed to a path, the feed reads one
// concept's rows or none. The same from a time.
func TestChangesOfAPathThatIsNothingReadsNoFeed(t *testing.T) {
	svc, _ := newService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", notePathA, "---\ntype: Note\n---\na\n")
	require.NoError(t, err)
	for _, path := range []string{"/", ".md", " ", "//"} {
		_, err := svc.ChangesOf(t.Context(), writer, new(int64(0)), "kb", path, 10)
		require.ErrorIs(t, err, ErrInvalidPath, "path %q", path)
		_, err = svc.ChangesAtOf(t.Context(), writer, time.Now(), "kb", path, 10)
		require.ErrorIs(t, err, ErrInvalidPath, "path %q", path)
	}

	// The refusal names no value: a path of 40,000 slashes — the schema takes it — is refused in a
	// line, never echoed back.
	long := strings.Repeat("/", 40_000)
	_, err = svc.ChangesOf(t.Context(), writer, new(int64(0)), "kb", long, 10)
	require.ErrorIs(t, err, ErrInvalidPath)
	require.NotContains(t, err.Error(), long, "the refusal echoes no value")
}
