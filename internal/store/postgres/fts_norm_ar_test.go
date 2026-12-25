package postgres

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// arDepartures is the closed table of the words where the stemmer stands apart from the published algorithm: each a
// sound plural in ات that the article does not define, where the rule of capsa's own at Suffix_Verb_Step2a (fts_norm_ar.go)
// keeps the ت for the noun's Step 2b. The second class of departures is the second rule — the words with their article,
// stemmed as the same word without it (TestStemARMatchesTheReference: each by its own bare stem, their number pinned).
// A divergence on any other word is a defect of the port, never a rule.
var arDepartures = map[string][2]string{ // the word → the reference's stem, capsa's stem
	"قرارات":  {"قرارا", "قرار"},
	"مقابلات": {"مقابلا", "مقابل"},
	"مكتبات":  {"مكتبا", "مكتب"},
}

// arArticleTaken is the number of the vocabulary's words with their article whose stem the second rule changes against
// the reference implementation: each is stemmed as the word without it (TestStemARTheArticle). The words of the
// vocabulary where the definition refuses the article keep the reference's stem and are not counted.
const arArticleTaken = 105

// arBareOf gives the word without its article where ال stands at its start once its letters are normalised, and says
// whether it does.
func arBareOf(w string) (string, bool) {
	a := arStem{w: []rune(w), noun: true, verb: true}
	a.normalizePre()
	if a.startsWith("ال") {
		return string(a.w[2:]), true
	}
	return "", false
}

// readARRows reads a file of the stemmer's test data: a word and what stands beside it, a tab between, a line each.
func readARRows(t *testing.T, name string) [][2]string {
	t.Helper()
	data, err := os.ReadFile(name)
	require.NoError(t, err)
	rows := make([][2]string, 0, 64)
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		w, rest, ok := strings.Cut(line, "\t")
		require.True(t, ok, "line: %q", line)
		rows = append(rows, [2]string{w, rest})
	}
	return rows
}

// arArticleRows reads testdata/ar_article.tsv: the second rule's set — every word with its article of the vocabulary
// the rule was measured on whose stem the rule changed — in the order of its words, each with its stem under the rule
// and the reference's. The table was made by a script from that measure and is never typed: a word the stemmer takes
// outside it, a stem that moves, or a word of it the stemmer no longer takes, is read against it.
func arArticleRows(t *testing.T) [][3]string {
	t.Helper()
	rows := readARRows(t, "testdata/ar_article.tsv")
	require.Greater(t, len(rows), 2000)
	out := make([][3]string, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		stem, ref, ok := strings.Cut(r[1], "\t")
		require.True(t, ok, "a line of testdata/ar_article.tsv: %q", r[0])
		require.False(t, seen[r[0]], "a word twice in testdata/ar_article.tsv: %q", r[0])
		seen[r[0]] = true
		out = append(out, [3]string{r[0], stem, ref})
	}
	return out
}

// TestStemARMatchesTheReference: the port equals the reference implementation of the definition — the stemmer
// Snowball 3.2.1 generates from its source — on the vocabulary of testdata/ar_oracle.tsv, row for row, but the closed
// table of departures. The vocabulary is random words under one seed, vocalised, shaped, with digits, with the
// prefixes and the endings of the definition; the words the rule touches are kept apart (TestStemARTheRule), and the
// words the second rule takes are the table's (TestStemARTheArticleSet).
func TestStemARMatchesTheReference(t *testing.T) {
	rows := readARRows(t, "testdata/ar_oracle.tsv")
	require.Greater(t, len(rows), 3000)
	table := make(map[string]string)
	for _, r := range arArticleRows(t) {
		table[r[0]] = r[1]
	}
	var apart []string
	apartTotal := 0
	taken := 0
	for _, r := range rows {
		got := stemAR(r[0])
		if d, ok := arDepartures[r[0]]; ok {
			require.Equal(t, d[0], r[1], "the reference's stem of %q", r[0])
			require.Equal(t, d[1], got, "capsa's stem of %q", r[0])
			continue
		}
		if bare, ok := arBareOf(r[0]); ok && got != r[1] {
			// the second rule: the article taken, the word stemmed as the word without it — a word of the table, at its stem
			taken++
			stem, pinned := table[r[0]]
			require.True(t, pinned, "the article taken of a word outside testdata/ar_article.tsv: %q", r[0])
			require.Equal(t, stem, got, "the table's stem of %q", r[0])
			require.Equal(t, stemAR(bare), got, "the article taken: %q is stemmed as %q", r[0], bare)
			continue
		}
		if got != r[1] {
			apartTotal++
			if len(apart) < 40 {
				apart = append(apart, r[0]+": the reference "+r[1]+", the port "+got)
			}
		}
	}
	for w := range arDepartures {
		if _, kept := arKept(rows, w); !kept {
			t.Errorf("a word of the table of departures is in no file: %q", w)
		}
	}
	assert.Empty(t, apart, "%d words where the port stands apart from the reference implementation", apartTotal)
	assert.Equal(t, arArticleTaken, taken, "the words with their article that the second rule stems as the word without it")
}

// arKept says whether w is a row of the file read.
func arKept(rows [][2]string, w string) (int, bool) {
	for i, r := range rows {
		if r[0] == w {
			return i, true
		}
	}
	return 0, false
}

// TestStemARTheRule: the rule of capsa's own — a sound plural in ات that the article does not define meets its
// singular at one stem, with the article and without it. The words are testdata/ar_rule.tsv: the plural and the same
// word with ة for ات. The reference implementation leaves the alif of these plurals (arDepartures).
func TestStemARTheRule(t *testing.T) {
	rows := readARRows(t, "testdata/ar_rule.tsv")
	require.Greater(t, len(rows), 300)
	for _, r := range rows {
		pl, sg := r[0], r[1]
		require.Equal(t, sg, strings.TrimSuffix(pl, "ات")+"ة", "the file's row: %q", pl)
		require.Equal(t, stemAR(sg), stemAR(pl), "the plural %q and its singular %q", pl, sg)
		require.Equal(t, stemAR("ال"+sg), stemAR("ال"+pl), "with the article: %q and %q", pl, sg)
	}
	// The set the step was measured on: the four sound plurals and their singulars.
	for _, p := range [][2]string{{"المكتبات", "مكتبة"}, {"المنظمات", "منظمة"}, {"الحيوانات", "حيوان"}, {"" + "قرارات", "قرار"}} {
		require.Equal(t, stemAR(p[1]), stemAR(p[0]), "%q and %q", p[0], p[1])
	}
}

// TestStemAR: the table tests of the stemmer — the article's forms, the endings of the sound plurals, the letters
// normalised, and a word vocalised and unvocalised at one stem.
func TestStemAR(t *testing.T) {
	one := [][2]string{
		// the article, its four forms, and the word without it
		{"المكتب", "مكتب"}, {"بالمكتب", "مكتب"}, {"كالمكتب", "مكتب"}, {"للمكتب", "مكتب"},
		// the sound plurals: ات, and ة of the singular
		{"مكتبات", "مكتبة"}, {"منظمات", "منظمة"}, {"حيوانات", "حيوان"}, {"قرارات", "قرار"},
		// the letters normalised: the variants of alef give one, the last hamza stands on its own
		{"أحمد", "احمد"}, {"آداب", "اداب"}, {"إسلام", "اسلام"},
		// a word vocalised and not: the harakat and the tatweel go
		{"مَكْتَبَة", "مكتبة"}, {"كِتَاب", "كتاب"}, {"مكــتب", "مكتب"},
	}
	for _, p := range one {
		require.Equal(t, stemAR(p[1]), stemAR(p[0]), "%q and %q", p[0], p[1])
	}
	// The broken plurals, as the stemmer finds them. البلدان meets بلد no more (TestStemARTheArticle). The five meet
	// their singulars by no rule of endings — the stemmer's limit, named in the README.
	for _, p := range [][2]string{{"الخيول", "حصان"}, {"الأبحاث", "بحث"}, {"أيام", "يوم"}, {"المدارس", "مدرسة"}, {"الكتب", "كتاب"}} {
		require.NotEqual(t, stemAR(p[1]), stemAR(p[0]), "a broken plural meets its singular: %q and %q", p[0], p[1])
	}
}

// TestStemARTheArticle: the second rule of capsa's own — a word with its article is stemmed as the same word without it.
// By the published algorithm alone the article's two letters counted in every length: الحيوان, seven with them, lost
// its ن and its ا where حيوان, five, kept both.
func TestStemARTheArticle(t *testing.T) {
	for _, p := range [][2]string{
		{"الحيوان", "حيوان"}, {"الحيوانات", "حيوانات"}, {"الحيوان", "الحيوانات"},
		{"العنوان", "عنوان"}, {"البزكن", "بزكن"}, {"المؤمن", "مؤمن"}, {"البلدان", "بلدان"},
		{"المكتبة", "مكتبة"}, {"المكتبات", "مكتبات"},
	} {
		require.Equal(t, stemAR(p[1]), stemAR(p[0]), "%q and %q", p[0], p[1])
	}
	require.Equal(t, "حيوان", stemAR("الحيوان"))
	require.Equal(t, "حيوان", stemAR("الحيوانات"))
	require.Equal(t, "عنوان", stemAR("العنوان"))
	require.Equal(t, "بزك", stemAR("البزكن"))
	// البلدان meets بلدان and بلد no more: that meet was the article's letters counted in Step 1b. The bare word's ب goes
	// by the verb's step — the published quirk, not this rule's.
	require.NotEqual(t, stemAR("بلد"), stemAR("البلدان"))
	// Where the definition refuses the article — four letters or fewer stand where its prefixes' step reads — and for
	// لل, بال and كال, the stem is the definition's.
	for _, p := range [][2]string{{"الذي", "الذ"}, {"اللغة", "اللغ"}, {"للكتاب", "كتاب"}, {"بالمكتب", "مكتب"}, {"كالمكتب", "مكتب"}} {
		require.Equal(t, p[1], stemAR(p[0]), p[0])
	}
	// A word without its article is not moved: the published algorithm's stems.
	for _, p := range [][2]string{{"حيوان", "حيوان"}, {"عنوان", "عنوان"}, {"بزكن", "بزك"}, {"مؤمن", "موم"}, {"بلدان", "لدان"}, {"لرة", "لرة"}} {
		require.Equal(t, p[1], stemAR(p[0]), p[0])
	}
}

// TestStemARTheArticleIsBounded: the second rule takes the article at most arArticleDepth times in one word — a result
// pinned, never a time. Four articles before a word are taken, and the word stands as it does alone. Past the bound the
// remainder is the definition's alone, which takes one article more and keeps the others: forty articles leave
// thirty-five before the word, four hundred leave three hundred and ninety-five. Without the bound both would be
// stemmed down to the word.
func TestStemARTheArticleIsBounded(t *testing.T) {
	const ar = "ال"
	for _, n := range []int{1, 2, 3, 4} {
		require.Equal(t, "مكتب", stemAR(strings.Repeat(ar, n)+"مكتب"), "%d articles before the word", n)
	}
	require.Equal(t, strings.Repeat(ar, 35)+"مكتب", stemAR(strings.Repeat(ar, 40)+"مكتب"))
	require.Equal(t, strings.Repeat(ar, 395)+"مكتب", stemAR(strings.Repeat(ar, 400)+"مكتب"))
}

// TestStemARTheArticleSet: the second rule's set is the table's and no other. The count of the words taken alone let a
// change of membership through — a word taken that the definition refused, another refused that it took — because each
// was checked against the stemmer's own stem of the bare word. Every word of testdata/ar_article.tsv has its article,
// is taken — its stem stands apart from the reference's — and is stemmed as its line says, which is the stem of the
// word without it.
func TestStemARTheArticleSet(t *testing.T) {
	for _, r := range arArticleRows(t) {
		w, stem, ref := r[0], r[1], r[2]
		bare, ok := arBareOf(w)
		require.True(t, ok, "a word of the table without its article: %q", w)
		got := stemAR(w)
		require.NotEqual(t, ref, got, "a word of the table the stemmer no longer takes: %q", w)
		require.Equal(t, stem, got, "the table's stem of %q", w)
		require.Equal(t, stemAR(bare), got, "the article taken: %q is stemmed as %q", w, bare)
	}
}

// TestTheArticleGoesUnderTheStoresRule: the join is made by the normaliser under the store's rule, on the index and on
// the query alike — the term of a word with its article is the term of the same word without it. The Han characters,
// beside the Arabic word, are cut as before: the rule raised changes the Arabic word alone.
func TestTheArticleGoesUnderTheStoresRule(t *testing.T) {
	for _, r := range []NormRule{NormRuleStemArabic, NormRuleHanPairs, NormRuleArArticle} {
		assert.Equal(t, normWordsBy("الحيوان", r), normWordsBy("حيوان", r), "index, rule %d", r)
		assert.Equal(t, normWordsQuery("الحيوان", r), normWordsQuery("حيوان", r), "query, rule %d", r)
	}
	assert.Equal(t, "حيوان", normWordsBy("الحيوان", NormRuleArArticle))
	assert.Equal(t, "عنوان", normWordsQuery("العنوان", NormRuleArArticle))
	assert.Equal(t, normWordsQuery("الحيوان 图书馆", NormRuleArArticle), normWordsQuery("حيوان 图书馆", NormRuleArArticle))
}
