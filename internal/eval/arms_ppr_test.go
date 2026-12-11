package eval

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The rule of the terms, as docs/design.md §3 writes it of the engine's
// tokeniser: the features the rule names, one to a row.
func TestTermsOfCutsAsTheTokeniserDoes(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"backend_runet_ip", "backend runet ip"},
		{"runet-ip", "runet ip"},
		{"ansible'ом", "ansible ом"},
		{"camelCase deployWithAnsible", "camelcase deploywithansible"},
		{"CAFÉ", "café"},
		{"版本 版本", "版本"},            // a run of Han is one term; twice, once
		{"カタカナ ひらがな", "カタカナ ひらがな"}, // kana runs
		{"v2, 3.14 and 2026", "v2 3 14 and 2026"},
		{"", ""},
		{"… —", ""},
	} {
		if c.want == "" {
			assert.Empty(t, termsOf(c.text), "%q", c.text)
			continue
		}
		assert.Equal(t, strings.Fields(c.want), termsOf(c.text), "%q", c.text)
	}
}

// hitsOf makes a leg's answer: a chunk a line of text, scored as given.
func hitsOf(texts []string, scores ...float32) []service.Hit {
	out := make([]service.Hit, 0, len(texts))
	for i, text := range texts {
		s := float32(len(texts)-i) / 10
		if i < len(scores) {
			s = scores[i]
		}
		out = append(out, service.Hit{Path: string(rune('a' + i)), Text: text, Score: s})
	}
	return out
}

func pathsOf(hits []service.Hit) []string {
	out := make([]string, 0, len(hits))
	for i := range hits {
		out = append(out, hits[i].Path)
	}
	return out
}

// Every chunk is seeded with its own score, the terms only receive: a chunk
// seeded with nothing (d) passes one seeded a little (c) by the term it
// shares with the best chunk (a) — the second step, chunk → term → chunk.
// The figures are the fixed point of p = 0,5·seed + 0,5·Aᵀp by hand: d's
// 1/420 is a's 13/420 over 13, b's 1/45 its seed's 1/30 over 3/4, c's 1/540
// its seed's 1/360 over 3/4.
func TestPassageSeedsTheChunksAndTheTermsOnlyReceive(t *testing.T) {
	// min–max inside the candidates, 0 to 0,9: a 0,9 → 1; b 0,6 → 2/3;
	// c 0,05 → 1/18; d 0,0 → 0.
	hits := hitsOf([]string{"x r", "y", "z", "r w"}, 0.9, 0.6, 0.05, 0.0)
	out := Passage(hits)
	require.Equal(t, []string{"a", "b", "d", "c"}, pathsOf(out))
	assert.InDelta(t, 0.030952, out[0].Score, 1e-6, "a: its seed, less what x and r take to the terms")
	assert.InDelta(t, 0.022222, out[1].Score, 1e-6, "b: its seed, kept: 0,5·1/30 over 1 − 0,25")
	assert.InDelta(t, 0.002381, out[2].Score, 1e-6, "d: a share of a's seed through r, seeded with nothing")
	assert.InDelta(t, 0.001852, out[3].Score, 1e-6, "c: its seed kept and nothing more — under d")
	assert.Equal(t, "x r", out[0].Text, "the hit is the leg's own")
	// A leg of one score seeds every chunk as its best: the structure alone
	// ranks. A term that comes back whole leaves its chunk at 1/30 (c); a
	// chunk of two terms sharing one with a chunk of a single term keeps
	// more (b, 8/225) and that single-term chunk less (a, 7/225) — the term
	// gives each of them half of what the two pay into it.
	even := hitsOf([]string{"r", "r y", "z w"}, 0.5, 0.5, 0.5)
	got := Passage(even)
	assert.Equal(t, []string{"b", "c", "a"}, pathsOf(got))
	assert.InDelta(t, 0.035556, got[0].Score, 1e-6)
	assert.InDelta(t, 0.033333, got[1].Score, 1e-6)
	assert.InDelta(t, 0.031111, got[2].Score, 1e-6)
	// Nothing in, nothing out.
	assert.Empty(t, Passage(nil))
}

// The query's terms are the seeds, by exact match; a chunk's score is the sum
// of its terms' PPR times 1 / the candidates carrying the term. The figures
// are the fixed point by hand.
func TestTermSeedsTheQueryTerms(t *testing.T) {
	hits := hitsOf([]string{"x s", "y s", "z"})
	out := Term(hits, "x!")
	require.Equal(t, []string{"a", "b", "c"}, pathsOf(out))
	assert.InDelta(t, 0.619048, out[0].Score, 1e-6, "a: p(x)·1 + p(s)·1/2")
	assert.InDelta(t, 0.047619, out[1].Score, 1e-6, "b: p(y)·1 + p(s)·1/2")
	assert.Zero(t, out[2].Score, "c: no term of the query reaches it")
	// A query no candidate carries, and one with no term at all, leave the
	// leg's order.
	for _, q := range []string{"nothing here", "…"} {
		assert.Equal(t, []string{"a", "b", "c"}, pathsOf(Term(hits, q)), "%q", q)
	}
	assert.Empty(t, Term(nil, "x"))
}

// The PPR arms ride `--arm`: parsed like a fusion, named in a run's JSON, and
// the ones over the words alone ask no embeddings endpoint.
func TestParseArmTakesThePPRArms(t *testing.T) {
	for _, name := range PPRArms {
		a, err := ParseArm(name)
		require.NoError(t, err, name)
		assert.Equal(t, name, a.String())
		assert.True(t, IsPPR(a.Fusion))
	}
	_, err := ParseArm("ppr")
	require.ErrorIs(t, err, ErrUnknownArm)
	require.ErrorContains(t, err, "ppr-passage")
	one, err := ParseArm(ArmPPRTerm)
	require.NoError(t, err)
	two, err := ParseArm(ArmPPRPassageFTS)
	require.NoError(t, err)
	assert.True(t, PPRWordsOnly([]Fusion{one, two}))
	assert.False(t, PPRWordsOnly(nil))
	three, err := ParseArm(ArmPPRPassage)
	require.NoError(t, err)
	assert.False(t, PPRWordsOnly([]Fusion{one, three}), "the vector leg is in the list")
	assert.False(t, IsPPR(ArmRRF60), "a fusion is not a PPR arm")
	assert.True(t, slices.Contains(PPRArms, ArmPPRTerm))
}

// The rule against the engine itself: ten made-up chunks are written, and for
// every term the rule cuts out of them the word search's answer — the
// engine's own index — is exactly the chunks the rule says carry the term.
// Both ways: a term the rule finds matches, and one it does not cut out of a
// chunk does not reach it (no prefix, no splitting of camelCase). A number
// with a dot inside names no chunk here: the engine's tokeniser keeps such a
// number whole, and the rule's splitting of it is not a promise. With
// CAPSA_DATABASE_URL the store is the one named; the harness's otherwise.
func TestPPRTheRuleAgainstTheEngineOnTenChunks(t *testing.T) {
	const bundle = "pprlive"
	texts := []string{
		"backend_runet_ip",
		"well-known service",
		"don't stop",
		"camelCase deployWithAnsible",
		"version 31 of 2026",
		"中文记忆",
		"カタカナ",
		"CAFÉ ready",
		"ДОМ x",
		"capsa's a5 a",
	}
	svc := serviceOf(t, false)
	ctx := context.Background()
	writer := &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	reader := &store.Token{Name: nameTest, Scopes: []string{store.ScopeRead}}
	carries := map[string][]string{} // a term → the chunks the rule says carry it
	for i, text := range texts {
		path := "c" + string(rune('0'+i+1))
		_, _, err := svc.PutConcept(ctx, writer, bundle, path, "---\ntype: Note\n---\n# ·\n\n"+text+"\n")
		require.NoError(t, err)
		for _, term := range termsOf(text) {
			carries[term] = append(carries[term], path)
		}
	}
	terms := make([]string, 0, len(carries))
	for term := range carries {
		terms = append(terms, term)
	}
	slices.Sort(terms)
	require.GreaterOrEqual(t, len(terms), 25, "the ten chunks carry enough terms to say something")
	for _, term := range terms {
		res, err := svc.Search(ctx, reader, &service.Query{Text: term, Bundle: bundle, Limit: 50, Mode: service.ModeWord, SkipRerank: true})
		require.NoError(t, err, "a term of the rule")
		got := pathsOf(res.Hits)
		slices.Sort(got)
		want := slices.Clone(carries[term])
		slices.Sort(want)
		assert.Equal(t, want, got, "term %q: the chunks the rule says carry it, and the engine's answer", term)
		assert.Equal(t, "fts", res.Mode)
	}
	// A probe the rule says is no term of any chunk matches none of them.
	for _, probe := range []string{"camel", "ansible", "cafe", "rea", "ervice", "Back-end"} {
		res, err := svc.Search(ctx, reader, &service.Query{Text: probe, Bundle: bundle, Limit: 50, Mode: service.ModeWord, SkipRerank: true})
		require.NoError(t, err)
		assert.Empty(t, res.Hits, "the probe is cut by the rule as the engine cuts it")
	}
}
