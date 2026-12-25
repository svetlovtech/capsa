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
// keeps the ت for the noun's Step 2b. A divergence on any other word is a defect of the port
// (TestStemARMatchesTheReference), never a rule.
var arDepartures = map[string][2]string{ // the word → the reference's stem, capsa's stem
	"قرارات":  {"قرارا", "قرار"},
	"مقابلات": {"مقابلا", "مقابل"},
	"مكتبات":  {"مكتبا", "مكتب"},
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

// TestStemARMatchesTheReference: the port equals the reference implementation of the definition — the stemmer
// Snowball 3.2.1 generates from its source — on the vocabulary of testdata/ar_oracle.tsv, row for row, but the closed
// table of departures. The vocabulary is random words under one seed, vocalised, shaped, with digits, with the
// prefixes and the endings of the definition; the words the rule touches are kept apart (TestStemARTheRule).
func TestStemARMatchesTheReference(t *testing.T) {
	rows := readARRows(t, "testdata/ar_oracle.tsv")
	require.Greater(t, len(rows), 3000)
	var apart []string
	apartTotal := 0
	for _, r := range rows {
		got := stemAR(r[0])
		if d, ok := arDepartures[r[0]]; ok {
			require.Equal(t, d[0], r[1], "the reference's stem of %q", r[0])
			require.Equal(t, d[1], got, "capsa's stem of %q", r[0])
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
	// The broken plurals, as the stemmer finds them. البلدان meets بلد: its ن goes by the noun's Step1b and the ا
	// by Step2a, the article by the prefixes. The other five meet their singulars by no rule of endings — the
	// stemmer's limit, named in the README.
	for _, p := range [][2]string{{"الخيول", "حصان"}, {"الأبحاث", "بحث"}, {"أيام", "يوم"}, {"المدارس", "مدرسة"}, {"الكتب", "كتاب"}} {
		require.NotEqual(t, stemAR(p[1]), stemAR(p[0]), "a broken plural meets its singular: %q and %q", p[0], p[1])
	}
	require.Equal(t, stemAR("بلد"), stemAR("البلدان"))
}
