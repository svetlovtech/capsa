package storetest

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// hitPaths lists the concepts of the hits, in order.
func hitPaths(hits []store.Hit) []string {
	out := make([]string, len(hits))
	for i := range hits {
		out[i] = hits[i].Path
	}
	return out
}

// hitScores are the hits' scores, as they were answered.
func hitScores(hits []store.Hit) []float32 {
	out := make([]float32, len(hits))
	for i := range hits {
		out[i] = hits[i].Score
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
func Search(t *testing.T, newStore factory) {
	t.Helper()

	// The vector search ranks the chunks whose vector the configured model
	// made, nearest first; a chunk with no vector and another model's vector
	// are not candidates. Equal scores come back as the older concept's
	// first, then in the chunk's place.
	t.Run("the vector search ranks the configured model's chunks", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		ops := seedBundle(t, r, slugOps)
		chat := seedConcept(t, r, kb, &concept{path: "services/chat", typ: typePlaybook, title: chatName, description: "the bridge",
			chunks: []store.ChunkInput{{Heading: chatName, Text: textChatChunk}, {Ord: 1, Heading: chatName, Text: textSecondChunk},
				{Ord: 2, Text: "pending chunk"}}})
		joy := seedConcept(t, r, kb, &concept{path: "services/joy", chunks: []store.ChunkInput{{Text: textJoyChunk}}})
		lab := seedConcept(t, r, ops, &concept{path: "hosts/dev-lab", chunks: []store.ChunkInput{{Text: textLabChunk}}})
		foreign := seedConcept(t, r, kb, &concept{path: "other/model", chunks: []store.ChunkInput{{Text: "other chunk"}}})
		seedVectors(t, r, chat, "m", unitAt(0), unitAt(7))
		seedVectors(t, r, joy, "m", unitAt(7))
		seedVectors(t, r, lab, "m", unitAt(0))
		seedVectors(t, r, foreign, modelOther, unitAt(7))

		q := unitAt(7)
		hits, err := r.SearchVector(ctx, q, &store.Filter{EmbeddingModel: "m"}, 10)
		require.NoError(t, err)
		require.Len(t, hits, 4, "every chunk of the model's; pending and another model's are left out")
		assert.Equal(t, []string{textSecondChunk, textJoyChunk, textChatChunk, textLabChunk}, texts(hits))
		// The whole hit. The seed stores its chunks and no body, so the head the hit carries is empty.
		assert.Equal(t, store.Hit{ConceptID: chat.ID, BundleID: kb.ID, BundleSlug: "kb", Path: "services/chat", Type: typePlaybook, Title: chatName,
			Description: "the bridge", Status: okf.StatusStable, Ord: 1, Heading: chatName, Text: textSecondChunk, Version: 1, Score: 1, EmbeddingModel: "m"}, hits[0])
		assert.InDelta(t, 0.0, hits[2].Score, 1e-6, "orthogonal: a cosine of zero")
		assert.Nil(t, hits[2].StaleAfter)
		assert.Equal(t, "m", hits[0].EmbeddingModel, "a hit names the model that made its vector")

		// The word leg ranks no vector: every chunk is a hit, and each names the
		// model of its vector — none for a chunk without one.
		words, err := r.SearchFTS(ctx, "chunk", &store.Filter{}, 10)
		require.NoError(t, err)
		models := map[string]string{}
		for i := range words {
			models[words[i].Text] = words[i].EmbeddingModel
		}
		assert.Equal(t, map[string]string{
			textChatChunk: "m", textSecondChunk: "m", textJoyChunk: "m", textLabChunk: "m", "other chunk": modelOther,
			"pending chunk": "",
		}, models)

		hits, err = r.SearchVector(ctx, q, &store.Filter{BundleID: ops.ID, EmbeddingModel: "m"}, 10)
		require.NoError(t, err)
		require.Len(t, hits, 1)
		// The whole hit, with no body behind it: its head is empty, as the seed left it.
		assert.Equal(t, store.Hit{ConceptID: lab.ID, BundleID: ops.ID, BundleSlug: slugOps, Path: "hosts/dev-lab", Type: "", Status: okf.StatusStable,
			Text: textLabChunk, Version: 1, EmbeddingModel: "m"}, hits[0], "the one bundle asked for; its uuid is the concept's own property")
		hits, err = r.SearchVector(ctx, q, &store.Filter{EmbeddingModel: "m"}, 2)
		require.NoError(t, err)
		assert.Len(t, hits, 2, "the limit is the candidate pool's width")
		hits, err = r.SearchVector(ctx, q, &store.Filter{EmbeddingModel: "m"}, 0)
		require.NoError(t, err)
		assert.Empty(t, hits)

		for name, bad := range map[string][]float32{"short": {1, 2, 3}} {
			_, err = r.SearchVector(ctx, bad, &store.Filter{EmbeddingModel: "m"}, 10)
			require.ErrorContains(t, err, "dimensions, want", name)
		}
		nanWide := unitAt(0)
		nanWide[0] = float32(math.NaN())
		for name, bad := range map[string][]float32{"NaN": nanWide, "zero": make([]float32, store.VectorDim)} {
			_, err = r.SearchVector(ctx, bad, &store.Filter{EmbeddingModel: "m"}, 10)
			require.ErrorContains(t, err, "unusable", name)
		}
		_, err = r.SearchVector(ctx, q, &store.Filter{}, 10)
		assert.ErrorContains(t, err, "needs the model", "a vector search without the model is refused: another model's chunks would be ranked beside it")
	})

	// Every filter of Filter holds in both modes as a prefilter — the token's
	// bundle restriction with and without a bundle named, the type, the tags,
	// the current statuses — so an excluded concept never consumes the limit.
	t.Run("every filter holds in both modes", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		ops := seedBundle(t, r, slugOps)
		ssh := seedConcept(t, r, kb, &concept{path: pathConventionsDeploy, typ: typePlaybook, tags: []string{"prod"},
			chunks: []store.ChunkInput{{Text: "Прямой SSH запрещён, всё деплоится ansible'ом из репо."}}})
		port := seedConcept(t, r, kb, &concept{path: pathHostsContaboMain, typ: "Host", tags: []string{"dev"},
			chunks: []store.ChunkInput{{Text: "Порт 8115 занят сервисом runet-ip, контейнер backend_runet_ip."}}})
		stale := seedConcept(t, r, kb, &concept{path: "conventions/old", status: okf.StatusDeprecated,
			chunks: []store.ChunkInput{{Text: "сервисом и ansible по-старому"}}})
		far := seedConcept(t, r, ops, &concept{path: pathElsewhere, chunks: []store.ChunkInput{{Text: "сервисом тоже"}}})
		seedVectors(t, r, ssh, "m", unitAt(1))
		seedVectors(t, r, port, "m", unitAt(2))
		seedVectors(t, r, stale, "m", unitAt(3))
		seedVectors(t, r, far, "m", unitAt(4))

		modes := []struct {
			name string
			run  func(f *store.Filter, limit int) ([]store.Hit, error)
		}{
			{modeVector, func(f *store.Filter, limit int) ([]store.Hit, error) {
				f.EmbeddingModel = "m"
				return r.SearchVector(ctx, unitAt(2), f, limit)
			}},
			{"words", func(f *store.Filter, limit int) ([]store.Hit, error) {
				return r.SearchFTS(ctx, "ansible сервисом", f, limit)
			}},
		}
		cases := []struct {
			name   string
			filter store.Filter
			want   []string
		}{
			{"every bundle", store.Filter{}, []string{pathConventionsDeploy, pathElsewhere, pathHostsContaboMain}},
			{"not current on request", store.Filter{IncludeNotCurrent: true}, []string{pathConventionsDeploy, "conventions/old", pathElsewhere, pathHostsContaboMain}},
			{"a type", store.Filter{Type: "Host"}, []string{pathHostsContaboMain}},
			{"a tag", store.Filter{Tags: []string{"prod"}}, []string{pathConventionsDeploy}},
			{"another tag", store.Filter{Tags: []string{"dev"}}, []string{pathHostsContaboMain}},
			{"two tags", store.Filter{Tags: []string{"prod", "dev"}}, []string{pathConventionsDeploy, pathHostsContaboMain}},
			{"the restriction, no bundle named", store.Filter{BundleIDs: []string{kb.ID}}, []string{pathConventionsDeploy, pathHostsContaboMain}},
			{"the other restricted bundle", store.Filter{BundleIDs: []string{ops.ID}}, []string{pathElsewhere}},
			{"a bundle inside the restriction", store.Filter{BundleID: kb.ID, BundleIDs: []string{kb.ID, ops.ID}}, []string{pathConventionsDeploy, pathHostsContaboMain}},
			{"a bundle outside the restriction", store.Filter{BundleID: kb.ID, BundleIDs: []string{ops.ID}}, nil},
			{"a bundle nobody restricted", store.Filter{BundleID: ops.ID}, []string{pathElsewhere}},
			{"a path prefix", store.Filter{PathPrefix: "conventions/"}, []string{pathConventionsDeploy}},
			{"a path prefix with the not-current", store.Filter{PathPrefix: "conventions/", IncludeNotCurrent: true}, []string{pathConventionsDeploy, "conventions/old"}},
			{"a path prefix that is a folder's own name", store.Filter{PathPrefix: "hosts"}, []string{pathHostsContaboMain}},
			{"a path prefix inside the restriction", store.Filter{PathPrefix: "conventions/", BundleIDs: []string{kb.ID, ops.ID}}, []string{pathConventionsDeploy}},
			{"a path prefix nothing is under", store.Filter{PathPrefix: "facts/"}, nil},
		}
		for i := range cases {
			tc := &cases[i]
			for _, mode := range modes {
				hits, err := mode.run(&tc.filter, 50)
				require.NoError(t, err, "%s: %s", mode.name, tc.name)
				assert.Equal(t, tc.want, sortedPaths(hits), "%s: %s", mode.name, tc.name)
				if tc.want != nil {
					narrow, err := mode.run(&tc.filter, 1)
					require.NoError(t, err, "%s: %s", mode.name, tc.name)
					assert.Len(t, narrow, 1, "%s: %s: the limit", mode.name, tc.name)
					assert.Contains(t, tc.want, narrow[0].Path)
				}
			}
		}
	})

	// A path prefix that keeps every concept leaves the answer as it was: in
	// both modes the top scores, in their order, are the search's own, and the
	// top hits with them wherever every hit comes back. The words tie the whole
	// litter at one score, and a limit that cuts the tie leaves the rows to the
	// plan — the planner's on each statement, and not one for the statement with
	// the prefix and the one without.
	// A Task is never a hit, whatever status it stands at: the filter asks the type and not the status
	// alone — a Task stored at stable is an open task to the vocabulary, and the clause of the current
	// statuses let it through. The twin of the Tasks — a concept of another type, with the same words
	// and the same vector — is found, so an answer without a Task is the type's doing. The grep of capsa
	// eval asks the same filter.
	t.Run("a Task is never a hit, whatever its status", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		for _, c := range []*concept{
			{path: "tasks/stable", typ: okf.TaskType, status: okf.StatusStable},
			{path: "tasks/open", typ: okf.TaskType, status: okf.TaskOpen},
		} {
			c.chunks = []store.ChunkInput{{Text: "velmoraquin"}}
			seedVectors(t, r, seedConcept(t, r, kb, c), "m", unitAt(5))
		}
		note := seedConcept(t, r, kb, &concept{path: "notes/twin", typ: typeNote, chunks: []store.ChunkInput{{Text: "velmoraquin"}}})
		seedVectors(t, r, note, "m", unitAt(5))
		modes := []struct {
			name string
			run  func(f *store.Filter, limit int) ([]store.Hit, error)
		}{
			{modeVector, func(f *store.Filter, limit int) ([]store.Hit, error) {
				f.EmbeddingModel = "m"
				return r.SearchVector(ctx, unitAt(5), f, limit)
			}},
			{"words", func(f *store.Filter, limit int) ([]store.Hit, error) {
				return r.SearchFTS(ctx, "velmoraquin", f, limit)
			}},
			{"grep", func(f *store.Filter, limit int) ([]store.Hit, error) {
				return r.SearchGrep(ctx, "velmoraquin", f, limit)
			}},
		}
		cases := []struct {
			name   string
			filter store.Filter
			want   []string
		}{
			{"the default", store.Filter{}, []string{"notes/twin"}},
			{"the not-current", store.Filter{IncludeNotCurrent: true}, []string{"notes/twin"}},
			{"the Task's own type", store.Filter{Type: okf.TaskType}, nil},
			{"the Task's own type, the not-current", store.Filter{Type: okf.TaskType, IncludeNotCurrent: true}, nil},
		}
		for i := range cases {
			tc := &cases[i]
			for _, mode := range modes {
				hits, err := mode.run(&tc.filter, 10)
				require.NoError(t, err, "%s: %s", mode.name, tc.name)
				assert.Equal(t, tc.want, sortedPaths(hits), "%s: %s", mode.name, tc.name)
			}
		}
	})

	t.Run("a prefix that keeps every concept changes no hit", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		const concepts = 12
		for i := range concepts {
			c := seedConcept(t, r, kb, &concept{path: fmt.Sprintf("notes/%02d", i), typ: typeNote,
				chunks: []store.ChunkInput{{Text: fmt.Sprintf("строка номер %d", i)}}})
			// Near the query in proportion to i: no two as far, so the order is the distance's.
			vec := unitAt(0)
			vec[i+1] = float32(concepts-i) / concepts
			seedVectors(t, r, c, "m", vec)
		}
		order := func(hits []store.Hit) []string {
			out := make([]string, 0, len(hits))
			for i := range hits {
				out = append(out, hits[i].Path)
			}
			return out
		}
		modes := []struct {
			name string
			run  func(prefix string, limit int) ([]store.Hit, error)
		}{
			{modeVector, func(prefix string, limit int) ([]store.Hit, error) {
				return r.SearchVector(ctx, unitAt(0), &store.Filter{EmbeddingModel: "m", PathPrefix: prefix}, limit)
			}},
			{"words", func(prefix string, limit int) ([]store.Hit, error) {
				return r.SearchFTS(ctx, "строка номер", &store.Filter{PathPrefix: prefix}, limit)
			}},
		}
		for _, m := range modes {
			for _, limit := range []int{concepts, concepts / 2} {
				plain, err := m.run("", limit)
				require.NoError(t, err, m.name)
				all, err := m.run("notes/", limit)
				require.NoError(t, err, m.name)
				require.Len(t, all, limit, "%s: limit %d", m.name, limit)
				assert.Equal(t, hitScores(plain), hitScores(all), "%s: limit %d: a prefix that keeps every concept", m.name, limit)
				if limit == concepts {
					assert.Equal(t, order(plain), order(all), "%s: every hit: a prefix that keeps every concept", m.name)
				}
			}
			none, err := m.run("facts/", concepts)
			require.NoError(t, err, m.name)
			assert.Empty(t, none, "%s: a prefix nothing is under is an empty answer", m.name)
		}
	})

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

	// A combining mark is measured against the engine, never presumed: the console marks a term where it stands
	// whole — a run of letters and digits — and its rule is the word search's. Measured (2026-12-20): with the words as
	// written, the engine keeps the mark in the term — `कि` and `की` are two words, and `cafe` with its decomposed
	// accent is not `cafe`. Under the normalisation, the default, the terms are the product's own — runs of letters and
	// digits, as the console's are — and the mark separates: `की` and `क` find the chunk of `कि`, and `cafe` the chunk
	// of `cafe` with its accent.
	t.Run("a combining mark against the engine", func(t *testing.T) {
		for _, c := range []struct {
			norm      bool
			query     string
			foundPath string
		}{
			{false, "कि", "hindi"}, {false, "की", ""}, {false, "क", ""},
			{false, "cafe\u0301", "cafe"}, {false, "cafe", ""},
			{true, "कि", "hindi"}, {true, "की", "hindi"}, {true, "क", "hindi"},
			{true, "cafe\u0301", "cafe"}, {true, "cafe", "cafe"},
		} {
			r := newStore(t)
			r.SetNormalisedWords(c.norm)
			ctx := t.Context()
			kb := seedBundle(t, r, "kb")
			seedConcept(t, r, kb, &concept{path: "hindi", chunks: []store.ChunkInput{{Text: "यह कि एक नोट है"}}})
			seedConcept(t, r, kb, &concept{path: "cafe", chunks: []store.ChunkInput{{Text: "le cafe\u0301 est ouvert"}}})
			hits, err := r.SearchFTS(ctx, c.query, &store.Filter{}, 10)
			require.NoError(t, err, c.query)
			if c.foundPath == "" {
				assert.Empty(t, hits, "norm=%v: %q finds no chunk", c.norm, c.query)
				continue
			}
			assert.Equal(t, []string{c.foundPath}, hitPaths(hits), "norm=%v: %q", c.norm, c.query)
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

	t.Run("a hit of every search carries the body's head", func(t *testing.T) { searchesCarryTheBodyHead(t, newStore) })
	t.Run("a hit of every search carries the content's size", func(t *testing.T) { searchesCarryTheContentBytes(t, newStore) })
}
