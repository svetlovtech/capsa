package service

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

func kinds(page *ChangePage) []string {
	out := make([]string, len(page.Changes))
	for i, c := range page.Changes {
		out[i] = c.Kind
	}
	return out
}

// A nil cursor is a baseline at the head: no changes, and Next is the head
// of the log, so that a client that starts there hears of what comes next
// and replays nothing of the past. The baseline names a bundle it cannot
// read like an unknown one.
func TestChangesBaseline(t *testing.T) {
	svc, _, _ := sealedService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	for _, slug := range []string{"alpha", "beta"} {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, "notes/a", "---\ntype: Note\n---\n"+slug+"\n")
		require.NoError(t, err)
	}
	head, err := svc.Changes(t.Context(), writer, nil, "", 0)
	require.NoError(t, err)
	assert.Empty(t, head.Changes, "the baseline is not a replay of the log")
	assert.False(t, head.HasMore)
	assert.Positive(t, head.Next)

	_, _, err = svc.PutConcept(t.Context(), writer, "alpha", "notes/next", "---\ntype: Note\n---\nnext\n")
	require.NoError(t, err)
	page, err := svc.Changes(t.Context(), writer, &head.Next, "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1, "only what came after the baseline")
	assert.Equal(t, "notes/next", page.Changes[0].Path)
	assert.Greater(t, page.Changes[0].Cursor, head.Next, "the change comes after the head the baseline stopped at")
	assert.Equal(t, page.Changes[0].Cursor, page.Next, "and nothing else did")

	// A baseline narrowed to a bundle is still the log's head, and names
	// the bundle like every read: a bundle that is not there is not found.
	_, err = svc.Changes(t.Context(), writer, nil, "alpha", 0)
	require.NoError(t, err)
	_, err = svc.Changes(t.Context(), writer, nil, "ghost", 0)
	assert.ErrorIs(t, err, ErrNoBundle)

	// A cursor below zero is the beginning.
	negative := new(int64(-5))
	page, err = svc.Changes(t.Context(), writer, negative, "", 0)
	require.NoError(t, err)
	assert.Len(t, page.Changes, 3)
}

// The feed shows what changed the knowledge, in order, with the version
// after each change: two writes of one concept are two rows with two
// versions. It does not show what is not a change of knowledge — a token, an
// episode, an empty bundle's creation, a lint run's summary (its concepts
// are puts), a write that changed nothing.
func TestChangesShowsWhatChanged(t *testing.T) {
	svc, _, pool := sealedService(t, embed.NewFake(1024))
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeSkills)
	page, err := svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	assert.Empty(t, page.Changes, "nothing happened yet")
	assert.Positive(t, page.Next, "Next is the head of the log — the token's own row is there, and is not a change")
	assert.False(t, page.HasMore)

	// Both lint-clean, so that the linter's fix below touches the bare
	// note only.
	const note = "---\ntype: Note\ntitle: N\ndescription: d\n---\n# N\n\nfirst\n"
	v, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/a", note)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/a", note)
	require.NoError(t, err, "the same file again: nothing changed")
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/a", strings.Replace(note, "first", "second", 1), ExpectVersion(v.Version))
	require.NoError(t, err)
	_, _, err = svc.EditConcept(t.Context(), writer, "kb", "notes/a", &Edit{Section: "N", Content: "third"})
	require.NoError(t, err)
	_, err = svc.DeprecateConcept(t.Context(), writer, "kb", "notes/a", "")
	require.NoError(t, err)
	_, _, err = svc.PutSkill(t.Context(), writer, "kb", "s", "d", "body", 0)
	require.NoError(t, err)
	task, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "t"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), writer, "kb", task.Path, "")
	require.NoError(t, err)
	_, err = svc.CompleteTask(t.Context(), writer, "kb", task.Path, "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/bare", "---\ntype: Note\n---\n# Bare\n\ntext\n")
	require.NoError(t, err)
	_, _, err = svc.FixBundle(t.Context(), writer, "kb", true)
	require.NoError(t, err)
	// Not changes: a token, an episode, an empty bundle.
	_, _, err = svc.CreateToken(t.Context(), "admin", "other", nil, nil)
	require.NoError(t, err)
	_, err = svc.Remember(t.Context(), writer, "kb", "a note nobody searches")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "empty", "", "")
	require.NoError(t, err)

	page, err = svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 10)
	assert.Equal(t, []string{"concept.put", "concept.put", "concept.edit", "concept.deprecate", "skill.put",
		"task.create", "task.claim", "task.complete", "concept.put", "concept.put"}, kinds(page))
	var versions []int
	cursors := make([]int64, 0, len(page.Changes))
	for _, c := range page.Changes {
		if c.Path == "notes/a" {
			versions = append(versions, c.Version)
		}
		assert.Equal(t, "kb", c.Bundle, c.Kind)
		cursors = append(cursors, c.Cursor)
	}
	assert.Equal(t, []int{1, 2, 3, 4}, versions, "the version after each change; the no-op put is not there")
	assert.True(t, isSorted(cursors), "oldest first")
	assert.False(t, page.HasMore, "one page holds them all")
	// A page that is not full ends at the head of the log — past the rows
	// after the last change, which are not the feed's — so a client that
	// resumes from Next has nothing to see again.
	assert.GreaterOrEqual(t, page.Next, cursors[len(cursors)-1])
	resumed, err := svc.Changes(t.Context(), writer, new(page.Next), "", 0)
	require.NoError(t, err)
	assert.Empty(t, resumed.Changes)
	assert.Equal(t, "notes/bare", page.Changes[9].Path, "the lint fix's concept is a put")
	assert.Equal(t, 2, page.Changes[9].Version, "after the fix")
	assert.Equal(t, 1, page.Changes[8].Version, "the bare note's first put")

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

	// A cursor past the head is an empty page with the head as Next.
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
	assertNoPlaintext(t, pool, "SEALED-")
}

func isSorted(xs []int64) bool {
	for i := 1; i < len(xs); i++ {
		if xs[i] <= xs[i-1] {
			return false
		}
	}
	return len(xs) > 1
}

// A token restricted to a bundle sees that bundle's changes only; a
// read-only token reads the feed; the page is JSON in snake_case. A named
// bundle narrows the feed and must be one the token may read; every change
// carries the actor, a token's name.
func TestChangesRestrictionAndScope(t *testing.T) {
	svc, _, _ := sealedService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "alpha", "notes/a", "---\ntype: Note\n---\nalpha\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), writer, "beta", "notes/b", "---\ntype: Note\n---\nbeta\n")
	require.NoError(t, err)
	_, restricted, err := svc.CreateToken(t.Context(), "admin", "alpha-only", []string{store.ScopeRead}, []string{"alpha"})
	require.NoError(t, err)
	page, err := svc.Changes(t.Context(), restricted, new(int64(0)), "", 0)
	require.NoError(t, err, "a read-only token reads the feed")
	require.Len(t, page.Changes, 1, "a foreign bundle's change never appears")
	assert.Equal(t, "alpha", page.Changes[0].Bundle)
	assert.Equal(t, "notes/a", page.Changes[0].Path)
	assert.Equal(t, writer.Name, page.Changes[0].Actor, "whose write it was: an identifier")
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"changes":[{"cursor":`)
	assert.Contains(t, string(raw), `"kind":"concept.put"`)
	assert.Contains(t, string(raw), `"actor":"`+writer.Name+`"`)
	assert.Contains(t, string(raw), `"next":`)
	assert.Contains(t, string(raw), `"has_more":false`)

	// The bundle named: the token's own bundle narrows the feed; a bundle
	// it may not read answers like an unknown one.
	page, err = svc.Changes(t.Context(), restricted, new(int64(0)), "alpha", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	assert.Equal(t, "alpha", page.Changes[0].Bundle)
	_, err = svc.Changes(t.Context(), restricted, new(int64(0)), "beta", 0)
	assert.ErrorIs(t, err, ErrNoBundle, "a foreign bundle named is not found")
	_, err = svc.Changes(t.Context(), restricted, new(int64(0)), "ghost", 0)
	assert.ErrorIs(t, err, ErrNoBundle)

	// The unrestricted token narrows to any bundle; and with no bundle
	// named it sees both.
	page, err = svc.Changes(t.Context(), writer, new(int64(0)), "beta", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	assert.Equal(t, "beta", page.Changes[0].Bundle)
	page, err = svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	assert.Len(t, page.Changes, 2)
}

// A pruned concept appears as deleted, with the version it had; the prune
// touches the imported bundle's concepts only — another bundle's concept of
// the same path stands. A bundle's deletion is one change naming the bundle,
// although the bundle row is gone.
func TestChangesDeletes(t *testing.T) {
	svc, _, _ := sealedService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	for _, slug := range []string{"kb", "other"} {
		_, _, err := svc.PutConcept(t.Context(), writer, slug, "notes/kept", "---\ntype: Note\n---\nkept\n")
		require.NoError(t, err)
		_, _, err = svc.PutConcept(t.Context(), writer, slug, "notes/gone", "---\ntype: Note\n---\ngone\n")
		require.NoError(t, err)
	}
	// The feed from the head before the import: the fixture's puts are
	// behind it.
	before, err := svc.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	since := before.Next
	root := writeFiles(t, map[string]string{"notes/kept.md": "---\ntype: Note\n---\nkept\n"})
	_, err = svc.ImportBundle(t.Context(), "import", root, "kb", true, false)
	require.NoError(t, err)
	page, err := svc.Changes(t.Context(), writer, new(since), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 2)
	assert.Equal(t, []string{"concept.delete", "bundle.import"}, kinds(page), "the delete precedes the import's own row: one transaction")
	deleted := page.Changes[0]
	assert.Equal(t, Change{Cursor: deleted.Cursor, At: deleted.At, Kind: "concept.delete", Actor: "import", Bundle: "kb", Path: "notes/gone", Version: 1}, deleted,
		"the version it had, the bundle's slug, and whose import it was")
	_, err = svc.GetConcept(t.Context(), writer, "other", "notes/gone")
	require.NoError(t, err, "the other bundle's concept of the same path stands")

	require.NoError(t, svc.DeleteBundle(t.Context(), "admin", "kb"))
	page, err = svc.Changes(t.Context(), writer, new(page.Next), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	assert.Equal(t, Change{Cursor: page.Changes[0].Cursor, At: page.Changes[0].At, Kind: "bundle.delete", Actor: "admin", Bundle: "kb"}, page.Changes[0],
		"one change for the bundle, its slug read from the row since the bundle is gone")
}

// The feed opens no content: on a sealed instance it reads the same with no
// key at all, and a marker written through a put is in no page.
func TestChangesOpenNothing(t *testing.T) {
	svc, repo, pool := sealedService(t, embed.NewFake(1024))
	writer := token(t, svc, store.ScopeWrite)
	const marker = "SEALED-FEED-91cc-content-never-in-a-page"
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/a", "---\ntype: Note\ntitle: "+marker+"\n---\n"+marker+"\n")
	require.NoError(t, err)
	require.True(t, repo.Enabled())
	// A service with no key over the sealed database: every read of content
	// fails here, and the feed does not read any.
	keyless := New(store.New(pool), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	page, err := keyless.Changes(t.Context(), writer, new(int64(0)), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1)
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), marker)
	assert.NotContains(t, string(raw), "enc1:")
	_, err = keyless.GetConcept(t.Context(), writer, "kb", "notes/a")
	require.Error(t, err, "while a read of content does need the key")
	assertNoPlaintext(t, pool, "SEALED-")
}
