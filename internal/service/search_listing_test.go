package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The snippet of a chunk about a query: the first line that holds a term of the query, else the head — the
// first line, and the second while the first is short; runs of spaces are one, a line is cut at a word boundary
// before two hundred characters, never inside one.
func TestSnippet(t *testing.T) {
	words := strings.Repeat("слово ", 60) // 420 characters, a space every sixth
	for _, tc := range []struct{ name, text, query, want string }{
		{"a term on the third line", "# Registry\n\nThe first line names nothing of it.\nРеестр порта: the 7 row.\nAfter.\n", "реестр порта",
			"Реестр порта: the 7 row."},
		{"a term at the chunk's start", "Ansible deploys everything.\nNothing else here.\n", "ansible", "Ansible deploys everything."},
		{"a term in either case", "The NEEDLE is here.\n", "needle", "The NEEDLE is here."},
		{"a term is a run of letters and digits: a longer word is not it", "memoryList is one identifier.\nthe list\n", "list", "the list"},
		{"a term past the bound is not in the snippet", words + "needle здесь\n", "needle", strings.Repeat("слово ", 32) + "слово…"},
		{"a multi-byte script is cut by the character", strings.Repeat("ж", 250), "needle", strings.Repeat("ж", 199) + ellipsis},
		{"a cut at a word boundary ends with the ellipsis", strings.Repeat("abcd ", 100), "needle", strings.Repeat("abcd ", 38) + "abcd…"},
		{"runs of spaces are one", "first\n\na   line \t with  runs\n", "runs", "a line with runs"},
		{"a CRLF chunk", "one\r\n\r\ntwo lines\r\n", "two", "two lines"},
		{"a chunk of CR alone", "one\r\r two\r", "two", "two"},
		{"no term: the head, two lines while the first is short", "Short head.\nThe second line.\nThird.\n", "needle", "Short head.\nThe second line."},
		{"no term and a long first line: one line", strings.Repeat("длинный ", 20) + "хвост\nSecond.\n", "needle",
			strings.TrimSpace(strings.Repeat("длинный ", 20)) + " хвост"},
		{"no term and a two-line head over the bound is cut", strings.Repeat("a", 79) + "\n" + strings.Repeat("b", 200) + "\n", "needle",
			strings.Repeat("a", 79) + ellipsis},
		{"an empty chunk gives no key", "  \n\n\t\n", "needle", ""},
		{"no query: the head", "Just a line.\n", "", "Just a line."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Snippet(tc.text, tc.query)
			assert.Equal(t, tc.want, got)
			assert.LessOrEqual(t, utf8.RuneCountInString(got), SnippetMaxRunes, "never over the bound")
			assert.True(t, utf8.ValidString(got), "never a character in two")
		})
	}
}

// listingCounter counts the two reads a search's listing makes of the store; every other method is the store's own.
type listingCounter struct {
	store.Store
	meta, counts int
}

func (c *listingCounter) ConceptMeta(ctx context.Context, keys []string) ([]store.ConceptMeta, error) {
	c.meta++
	return c.Store.ConceptMeta(ctx, keys)
}

func (c *listingCounter) LinkCounts(ctx context.Context, keys []string) ([]store.LinkCount, error) {
	c.counts++
	return c.Store.LinkCounts(ctx, keys)
}

// brokenListing is the store with one of the listing's two reads failing: meta alone, else the counts alone.
type brokenListing struct {
	store.Store
	meta bool
}

func (b *brokenListing) ConceptMeta(ctx context.Context, keys []string) ([]store.ConceptMeta, error) {
	if b.meta {
		return nil, errors.New("the tags cannot be read")
	}
	return b.Store.ConceptMeta(ctx, keys)
}

func (b *brokenListing) LinkCounts(ctx context.Context, keys []string) ([]store.LinkCount, error) {
	if !b.meta {
		return nil, errors.New("the links cannot be counted")
	}
	return b.Store.LinkCounts(ctx, keys)
}

const listingQuery = "реестр порта"

// listingFile is a concept of the listing's fixture: every one names the query's words in its second line.
func listingFile(head, tail string) string {
	return "---\ntype: Note\n---\n# " + head + "\n\n" + listingQuery + tail + "\n"
}

// seedListing writes three concepts of one bundle so that a and b link both ways — a first with no link, b with its
// link to a, then a again with its link to b — and c, which has neither tags nor links. a carries two tags.
func seedListing(t *testing.T, svc *Service) {
	t.Helper()
	writer := token(t, svc, store.ScopeWrite)
	files := map[string]string{
		"notes/a": "---\ntype: Note\ntitle: A\ntags: [second, first]\n---\n# A\n\n" + listingQuery + ": the first line.\n[b](b)\n",
		"notes/b": listingFile("B", ", again.") + "[a](a)\n",
		"notes/c": listingFile("C", ", third."),
	}
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/a", listingFile("A", ": the first line."))
	require.NoError(t, err)
	for _, path := range []string{"notes/b", "notes/a", "notes/c"} {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", path, files[path])
		require.NoError(t, err)
	}
}

func listingService(t *testing.T, repo store.Store) *Service {
	t.Helper()
	return New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), Config{})
}

// A hit of a search carries the four keys beside its passage: the snippet of its chunk about the query, the number
// of the concept's links both ways, its tags in their order — absent when it has none — and the time of its last
// change. The page's concepts are read in two requests, whatever the page's size.
func TestSearchHitCarriesTheListingKeys(t *testing.T) {
	counter := &listingCounter{Store: teststore.Store(t)}
	svc := listingService(t, counter)
	seedListing(t, svc)
	counter.meta, counter.counts = 0, 0 // a write whose file has links asks the store for their targets: its reads are not the page's
	reader := token(t, svc, store.ScopeRead)
	res, err := svc.Search(t.Context(), reader, &Query{Text: listingQuery, Bundle: "kb", Mode: ModeVector})
	require.NoError(t, err)
	require.Len(t, res.Hits, 3)
	byPath := map[string]Hit{}
	for _, h := range res.Hits {
		byPath[h.Path] = h
	}
	a, b, c := byPath["notes/a"], byPath["notes/b"], byPath["notes/c"]
	assert.Equal(t, []string{"second", "first"}, a.Tags, "the tags in their order")
	assert.Equal(t, 2, a.Links, "one link out, one in")
	assert.Equal(t, 2, b.Links, "one link out, one in")
	assert.Equal(t, []string{}, c.Tags, "a concept without tags answers an empty list, never nil — the key is an array")
	assert.Equal(t, 0, c.Links, "a concept without links answers zero")
	assert.Equal(t, listingQuery+": the first line.", a.Snippet, "the first line that holds a term of the query")
	assert.Contains(t, c.Snippet, listingQuery+", third.")
	rows, err := svc.ListConcepts(t.Context(), reader, "kb", "", false)
	require.NoError(t, err)
	listed := map[string]store.ConceptSummary{}
	for _, row := range rows {
		listed[row.Path] = row
	}
	for path, h := range byPath {
		assert.Equal(t, listed[path].UpdatedAt.Format(time.RFC3339Nano), h.Updated, "%s: the time of the last change is memory_list's", path)
		_, err := time.Parse(time.RFC3339Nano, h.Updated)
		assert.NoError(t, err, "%s: RFC 3339", path)
		raw, err := json.Marshal(h)
		require.NoError(t, err)
		for _, key := range []string{`"snippet":`, `"links":`, `"updated":`} {
			assert.Contains(t, string(raw), key, "%s: %s is a key of the hit", path, key)
		}
	}
	assert.Equal(t, 1, counter.meta, "the page's tags and times are one request")
	assert.Equal(t, 1, counter.counts, "the page's links are one request")

	// A longer page is still two requests: twenty-five concepts more answer, and each read is asked once more.
	writer := token(t, svc, store.ScopeWrite)
	for i := range 25 {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", fmt.Sprintf("notes/p-%02d", i), listingFile("Port", fmt.Sprintf(", строка %02d.", i)))
		require.NoError(t, err)
	}
	res, err = svc.Search(t.Context(), reader, &Query{Text: listingQuery, Bundle: "kb", Limit: 50, Mode: ModeVector})
	require.NoError(t, err)
	assert.Len(t, res.Hits, 28)
	assert.Equal(t, 2, counter.meta)
	assert.Equal(t, 2, counter.counts)
}

// The query's terms are read once a search, never again for a line of a hit: a page of hits — one of them
// with many lines before the one that holds a term — tokenizes the query once, counted through the seam, and
// every snippet is what Snippet answers under those terms.
func TestASearchReadsItsQuerysTermsOnce(t *testing.T) {
	calls := 0
	read := queryTermsOf
	queryTermsOf = func(q string) map[string]struct{} {
		calls++
		return read(q)
	}
	t.Cleanup(func() { queryTermsOf = read })

	svc := listingService(t, teststore.Store(t))
	seedListing(t, svc)
	lines := make([]string, 0, 61)
	for i := range 60 {
		lines = append(lines, fmt.Sprintf("Nothing of the query here, line %02d.", i))
	}
	lines = append(lines, listingQuery+" at the end.")
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/long", "---\ntype: Note\ntitle: Long\n---\n# Long\n\n"+strings.Join(lines, "\n")+"\n")
	require.NoError(t, err)
	reader := token(t, svc, store.ScopeRead)

	res, err := svc.Search(t.Context(), reader, &Query{Text: listingQuery, Bundle: "kb", Mode: ModeVector})
	require.NoError(t, err)
	require.Len(t, res.Hits, 4)
	assert.Equal(t, 1, calls, "one tokenization of the query serves every hit of the page and every line of a hit")
	for _, h := range res.Hits {
		assert.Equal(t, Snippet(h.Text, listingQuery), h.Snippet, "%s: the snippet is the same as under a terms map of its own", h.Path)
	}
	assert.Equal(t, listingQuery+" at the end.", hitByPath(res.Hits)["notes/long"].Snippet, "the last line of a long chunk is found under the same map")

	_, err = svc.Search(t.Context(), reader, &Query{Text: listingQuery, Bundle: "kb", Mode: ModeVector, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, 2, calls, "once a search")
}

// hitByPath is a page's hits by their path.
func hitByPath(hits []Hit) map[string]Hit {
	out := make(map[string]Hit, len(hits))
	for i := range hits {
		out[hits[i].Path] = hits[i]
	}
	return out
}

// A read of the listing that fails ends the search, as a read of the chunks would: neither read is skipped in
// silence, and no hit is answered without its keys.
func TestSearchFailsWhenItsListingCannotBeRead(t *testing.T) {
	for name, broken := range map[string]*brokenListing{"the tags and the times": {meta: true}, "the links": {}} {
		t.Run(name, func(t *testing.T) {
			broken.Store = teststore.Store(t)
			svc := listingService(t, broken)
			seedListing(t, svc)
			res, err := svc.Search(t.Context(), token(t, svc, store.ScopeRead), &Query{Text: listingQuery, Bundle: "kb", Mode: ModeVector})
			require.Error(t, err, "the search fails")
			assert.Nil(t, res)
			assert.Contains(t, err.Error(), "the listing of a search")
		})
	}
}
