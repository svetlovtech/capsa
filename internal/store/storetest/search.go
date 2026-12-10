package storetest

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// hitPaths lists the concepts of the hits, in order.
func hitPaths(hits []store.Hit) []string {
	out := make([]string, len(hits))
	for i := range hits {
		out[i] = hits[i].Path
	}
	return out
}

// sortedPaths are the hits' concepts, as a set: the two modes rank differently.
func sortedPaths(hits []store.Hit) []string {
	if len(hits) == 0 {
		return nil
	}
	out := hitPaths(hits)
	slices.Sort(out)
	return out
}

// Search is the suite of the two searches and of the literal lookup, through
// the store.
func Search(t *testing.T, newStore Factory) {
	t.Helper()

	// The word search names no language: the index's tokeniser splits every
	// script the same way. A run of Han characters is one term — so Chinese and
	// Japanese are not searchable by word — and `_` and `-` split an identifier.
	t.Run("the word search names no language", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		for path, chunk := range map[string]store.ChunkInput{
			pathNotesLatin:   {Heading: "Before the upgrade", Text: "Take a backup of the database first."},
			"notes/cyrillic": {Heading: "Оновлення", Text: "Перед оновленням зробіть резервну копію бази даних."},
			"notes/unspaced": {Heading: "升级", Text: wordStopBackup},
			"notes/rtl":      {Heading: "الترقية", Text: "أنشئ نسخة احتياقية قبل الترقية"},
		} {
			seedConcept(t, r, kb, &concept{path: path, chunks: []store.ChunkInput{chunk}})
		}
		for query, want := range map[string]string{
			"backup":       pathNotesLatin,
			"BACKUP":       pathNotesLatin,
			"копію":        "notes/cyrillic",
			"الترقية":      "notes/rtl",
			"database":     pathNotesLatin,
			wordStopBackup: "notes/unspaced", // the whole run is one term
			"备份":           "",               // …and a part of it is no term
			"份":            "",
		} {
			hits, err := r.SearchFTS(ctx, query, &store.Filter{}, 10)
			require.NoError(t, err, query)
			if want == "" {
				assert.Empty(t, hits, "%q", query)
				continue
			}
			require.Len(t, hits, 1, "%q finds exactly its concept", query)
			assert.Equal(t, want, hits[0].Path, query)
			assert.Greater(t, hits[0].Score, float32(0), query)
		}
		for _, nothing := range []string{"trmlpqx", "методика", "مرحبا", "", "  ", "——", "!!!"} {
			hits, err := r.SearchFTS(ctx, nothing, &store.Filter{}, 10)
			require.NoError(t, err)
			assert.Empty(t, hits, "%q", nothing)
		}
	})

	// A word is matched whole, as the index tokenises it: no prefix, no
	// stemming; the heading is not matched; camelCase is not split; `_`, `-` and
	// an apostrophe separate terms.
	t.Run("a word is matched whole, as the index tokenises it", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		seedConcept(t, r, kb, &concept{path: "hosts/main",
			chunks: []store.ChunkInput{{Heading: "Hosts", Text: "Порт 8115 занят сервисом runet-ip, контейнер backend_runet_ip."}}})
		seedConcept(t, r, kb, &concept{path: pathConventionsDeploy,
			chunks: []store.ChunkInput{{Heading: "Recovery", Text: "Restoring the service: deployWithAnsible, всё деплоится ansible'ом."}}})

		// An identifier splits at `_` and at `-`: `backend_runet_ip` is three
		// terms.
		for query, want := range map[string]int{
			termBackendRunetIP: 1, queryBackend: 1, "runet": 1, "runet-ip": 1, "ip": 1, "8115": 1,
			"backen": 0, "por": 0, // whole words: no prefix
		} {
			hits, err := r.SearchFTS(ctx, query, &store.Filter{}, 10)
			require.NoError(t, err, query)
			assert.Len(t, hits, want, "%q", query)
		}
		for query, want := range map[string]string{
			"restoring": pathConventionsDeploy, "restore": "", "restor": "", // no stemming either
			"recovery":          "", // the heading alone is not matched
			"deployWithAnsible": pathConventionsDeploy,
			"deploy":            "", // …so its parts are no terms
			"WithAnsible":       "",
			"ansible":           pathConventionsDeploy, "ом": pathConventionsDeploy,
		} {
			hits, err := r.SearchFTS(ctx, query, &store.Filter{}, 10)
			require.NoError(t, err, query)
			if want == "" {
				assert.Empty(t, hits, "%q", query)
				continue
			}
			assert.Equal(t, []string{want}, hitPaths(hits), query)
		}
	})

	// The ranking is BM25: a chunk carrying a query's word twice outranks one
	// carrying it once, and a chunk carrying both of the query's words outranks
	// one carrying one of them. The match is a disjunction. The limit is the
	// best rows of the unlimited answer.
	t.Run("the word search ranks by BM25", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		for path, text := range map[string]string{
			"a": "ansible ansible deploy", //nolint:dupword // the term twice in the chunk is the fixture's point
			"b": "ansible backup",
			"c": "deploy deploy deploy", //nolint:dupword // three times
		} {
			seedConcept(t, r, kb, &concept{path: path, chunks: []store.ChunkInput{{Heading: "H", Text: text}}})
		}
		hits, err := r.SearchFTS(ctx, "ansible", &store.Filter{}, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"a", "b"}, hitPaths(hits))
		assert.Greater(t, hits[0].Score, hits[1].Score, "twice in a chunk of three words outranks once in one of two")
		hits, err = r.SearchFTS(ctx, "ansible backup", &store.Filter{}, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"b", "a"}, hitPaths(hits), "both words of the query rank above one of them twice")

		// The statistics are the installation's — every bundle's words weigh a
		// bundle's hits: a known property, not a bug of this store.
		full, err := r.SearchFTS(ctx, "ansible deploy", &store.Filter{}, 10)
		require.NoError(t, err)
		require.Len(t, full, 3)
		assert.Equal(t, "a", full[0].Path, "both words")
		for i := 1; i < len(full); i++ {
			assert.GreaterOrEqual(t, full[i-1].Score, full[i].Score, "hit %d before hit %d: the best first", i-1, i)
		}
		for _, limit := range []int{1, 2} {
			hits, err := r.SearchFTS(ctx, "ansible deploy", &store.Filter{}, limit)
			require.NoError(t, err)
			assert.Equal(t, hitPaths(full[:limit]), hitPaths(hits), "limit %d: the best rows of the unlimited answer", limit)
		}
	})

	// Equal scores come back in one order — the path, the concept, the chunk's
	// place — so the answer does not depend on the index's tie.
	t.Run("the word search orders ties in one order", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		for _, path := range []string{"c", "a", "b"} {
			seedConcept(t, r, kb, &concept{path: path, chunks: []store.ChunkInput{{Heading: "H", Text: "ansible"}}})
		}
		for range 3 {
			hits, err := r.SearchFTS(ctx, "ansible", &store.Filter{}, 10)
			require.NoError(t, err)
			assert.Equal(t, []string{"a", "b", "c"}, hitPaths(hits), "the same order every time")
		}
		for _, limit := range []int{1, 2} {
			hits, err := r.SearchFTS(ctx, "ansible", &store.Filter{}, limit)
			require.NoError(t, err)
			require.Len(t, hits, limit)
			assert.True(t, slices.IsSorted(hitPaths(hits)), "the rows the engine kept are in path order; which tied rows it keeps at its cut is the index's")
		}
	})

	// A literal match is read as the text carries it: a part of an identifier,
	// another case, a run the tokeniser keeps whole — where the word search
	// finds the whole form alone. The restriction holds as on every read, and a
	// bound cuts the answer.
	t.Run("a literal match is read as the text carries it", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		for path, chunk := range map[string]store.ChunkInput{
			pathNotesChanges: {Heading: "The queue", Text: "The worker calls memoryChanges before the mark."},
			"notes/setting":  {Heading: "Settings", Text: "CAPSA_FTS_NORM=1 normalises the words."},
			"notes/other":    {Heading: "Other", Text: "Nothing of an identifier here."},
		} {
			seedConcept(t, r, kb, &concept{path: path, chunks: []store.ChunkInput{chunk}})
		}
		require.NoError(t, r.EnsureSubstring(ctx))
		for needle, want := range map[string][]string{
			"memoryChanges": {pathNotesChanges},
			"MEMORYCHANGES": {pathNotesChanges},
			"Changes":       {pathNotesChanges},
			"CAPSA_FTS_":    {"notes/setting"}, // the tokeniser cuts at `_`; the text keeps it
			"trmlpqx":       nil,
		} {
			hits, err := r.SearchGrep(ctx, needle, &store.Filter{}, 10)
			require.NoError(t, err)
			assert.Equal(t, want, sortedPaths(hits), "%q", needle)
		}
		hits, err := r.SearchGrep(ctx, "CAPSA", &store.Filter{}, 1)
		require.NoError(t, err)
		require.Len(t, hits, 1, "the bound cuts the answer")

		// A bundle outside the restriction answers nothing and sends no request;
		// a needle of nothing asks nothing.
		other := seedBundle(t, r, slugOther)
		hits, err = r.SearchGrep(ctx, "memoryChanges", &store.Filter{BundleIDs: []string{other.ID}}, 10)
		require.NoError(t, err)
		assert.Empty(t, hits, "the restriction holds on the literal lookup")
		hits, err = r.SearchGrep(ctx, "", &store.Filter{}, 10)
		require.NoError(t, err)
		assert.Empty(t, hits)
	})
}
