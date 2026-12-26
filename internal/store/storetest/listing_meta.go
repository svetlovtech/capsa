package storetest

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// metaBy keys a page of ConceptMeta by the concept's key.
func metaBy(t *testing.T, r store.Store, keys ...string) map[string]store.ConceptMeta {
	t.Helper()
	meta, err := r.ConceptMeta(t.Context(), keys)
	require.NoError(t, err)
	byKey := make(map[string]store.ConceptMeta, len(meta))
	for _, m := range meta {
		byKey[m.Key] = m
	}
	return byKey
}

// ListingMeta is the suite of the two reads a search's listing makes for its page: the tags and the time of the
// last change of the concepts by their keys, and their counts of links — each in one request, whatever the page's size.
func ListingMeta(t *testing.T, newStore Factory) {
	t.Helper()

	// The tags are as the file names them — in their order, a name twice kept twice: what a read of the concept
	// answers — and the time of the last change is the concept's own, and follows a write.
	t.Run("the tags in their order and the time of the last change", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "lm")
		seedConcept(t, r, b, &concept{path: "a", typ: typeNote, tags: []string{"второй", "first", "второй"}, content: "a\n"})
		seedConcept(t, r, b, &concept{path: "b", typ: typeNote, content: "b\n"})
		meta := metaBy(t, r, "lm/a", "lm/b", "lm/nowhere")
		require.Len(t, meta, 2, "a key that is not there answers no row")
		read, err := r.GetConcept(t.Context(), b.ID, "a")
		require.NoError(t, err)
		assert.Equal(t, read.Tags, meta["lm/a"].Tags, "the listing's tags are the read's")
		assert.Equal(t, []string{"второй", "first", "второй"}, meta["lm/a"].Tags)
		assert.Nil(t, meta["lm/b"].Tags, "a concept without tags answers none")
		assert.Equal(t, read.UpdatedAt, meta["lm/a"].UpdatedAt, "the time of the last change is the concept's own")
		assert.False(t, meta["lm/b"].UpdatedAt.IsZero())

		// The file is written again: a new version, and the time of the last change is the new version's.
		seedConcept(t, r, b, &concept{path: "a", typ: typeNote, tags: []string{"first"}, content: "a, written again\n"})
		again, err := r.GetConcept(t.Context(), b.ID, "a")
		require.NoError(t, err)
		after := metaBy(t, r, "lm/a")["lm/a"]
		assert.Equal(t, again.UpdatedAt, after.UpdatedAt, "the time follows the write")
		assert.False(t, after.UpdatedAt.Before(meta["lm/a"].UpdatedAt), "the last change is never earlier")
		assert.Equal(t, []string{"first"}, after.Tags, "the tags are the last version's")

		empty, err := r.ConceptMeta(t.Context(), nil)
		require.NoError(t, err)
		assert.Empty(t, empty, "no keys is no statement")
	})

	// A concept's links are counted both ways: an edge that leaves it and one that reaches it. A concept without
	// links is a row of zero; a key that is not there answers no row.
	t.Run("the links are counted both ways", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "lc")
		seedConcept(t, r, b, &concept{path: "c", typ: typeNote, content: "c\n"})
		seedConcept(t, r, b, &concept{path: "d", typ: typeNote, content: "d\n"})
		seedConcept(t, r, b, &concept{path: "e", typ: typeNote, content: "e\n"})
		seedConcept(t, r, b, &concept{path: "a", typ: typeNote, content: "---\ntype: Note\n---\n[c](c) [d](d)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: "c"}, {Kind: kindSource, Path: "d"}}})
		// The file of c is written again, with a link back to a: it leaves one and is reached by two.
		seedConcept(t, r, b, &concept{path: "c", typ: typeNote, content: "---\ntype: Note\n---\n[a](a)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: "a"}}})
		counts, err := r.LinkCounts(t.Context(), []string{"lc/a", "lc/c", "lc/d", "lc/e", "lc/nowhere"})
		require.NoError(t, err)
		byKey := map[string]int{}
		for _, c := range counts {
			byKey[c.Key] = c.N
		}
		require.Len(t, counts, 4, "a key that is not there answers no row")
		assert.Equal(t, 3, byKey["lc/a"], "two that leave it and one that reaches it")
		assert.Equal(t, 2, byKey["lc/c"], "one that leaves it and one that reaches it")
		assert.Equal(t, 1, byKey["lc/d"], "one that reaches it")
		assert.Equal(t, 0, byKey["lc/e"], "a concept without links is a row of zero")

		empty, err := r.LinkCounts(t.Context(), nil)
		require.NoError(t, err)
		assert.Empty(t, empty, "no keys is no statement")
	})

	// A page is read in one request, whatever its size: fifty paths, fifty rows.
	t.Run("fifty paths in one request", func(t *testing.T) {
		r := newStore(t)
		b := seedBundle(t, r, "lp")
		keys := make([]string, 0, 50)
		for i := range 50 {
			path := fmt.Sprintf("notes/p-%02d", i)
			seedConcept(t, r, b, &concept{path: path, typ: typeNote, tags: []string{"t" + strconv.Itoa(i%7)}, content: path + "\n",
				links: []store.LinkInput{{Kind: kindLink, Path: "notes/p-00"}}})
			keys = append(keys, "lp/"+path)
		}
		meta, err := r.ConceptMeta(t.Context(), keys)
		require.NoError(t, err)
		assert.Len(t, meta, 50)
		counts, err := r.LinkCounts(t.Context(), keys)
		require.NoError(t, err)
		assert.Len(t, counts, 50)
	})
}
