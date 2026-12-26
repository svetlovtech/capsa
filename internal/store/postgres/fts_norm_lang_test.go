package postgres

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// langPairs are the step's sets: a language, the document's form, the question's form, the same typed without
// accents when it has any, and whether a term of the question finds the document through the word search — the
// question's form, then the same without accents.
var langPairs = []struct {
	lang, doc, question, plain string
	term, plainTerm            bool
}{
	{"fr", "châteaux", "château", "", true, true},
	{"fr", "bibliothèques", "bibliothèque", "bibliotheques", true, true},
	{"fr", "organisations", "organisation", "", true, true},
	{"fr", "animaux", "animal", "", false, true},
	{"fr", "travaux", "travail", "", false, true},
	{"fr", "conseils", "conseil", "", true, true},
	{"fr", "décisions", "décision", "decisions", true, true},
	{"fr", "yeux", "œil", "", false, true},
	{"fr", "chevaux", "cheval", "", false, true},
	{"fr", "étudiants", "étudiant", "etudiants", true, true},
	{"es", "bibliotecas", "biblioteca", "", true, true},
	{"es", "caballos", "caballo", "", true, true},
	{"es", "organizaciones", "organización", "", false, true},
	{"es", "animales", "animal", "", true, true},
	{"es", "trabajos", "trabajo", "", true, true},
	{"es", "países", "país", "paises", true, true},
	{"es", "decisiones", "decisión", "", true, true}, //nolint:misspell // Spanish
	{"es", "días", "día", "dias", false, true},
	{"es", "escuelas", "escuela", "", true, true},
	{"es", "libros", "libro", "", true, true},
	{"es", "organización", "organizaciones", "", true, true}, // the plural of -aciones
	{"es", "páginas", "paginas", "", true, true},             // á is Spanish's alone: folded on both sides; the index keeps the English stem of a term of ASCII letters
	{"es", "construyó", "construyo", "", true, true},         // the forms in y meet the verb's u
	{"es", "construyó", "construyendo", "", true, true},
}

func TestLangOf(t *testing.T) {
	for _, c := range []struct {
		term string
		want wordLang
	}{
		{"chateau", wordEN},
		{"", wordNone},
		{"châteaux", wordFR},
		{"œil", wordFR},
		{"français", wordFR},
		{"país", wordES},      // í is Spanish's alone and decides over the é both share
		{"páginas", wordES},   // á is Spanish's alone
		{"paginas", wordEN},   // the same without its accent: a term of ASCII letters alone
		{"payé", wordFR},      // é alone: both languages', the French stemmer's
		{"vergüenza", wordFR}, // ü alone: both languages', the French stemmer's
		{"niño", wordES},
		{"limón", wordES},
		{"москва", wordNone},
		{"bge3", wordNone},
		{"straße", wordNone}, // a letter of neither list
	} {
		require.Equal(t, c.want, langOf(strings.ToLower(c.term)), "term: %q", c.term)
	}
}

func TestFoldAccent(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"château", "chateau"},
		{"bibliothèques", "bibliotheques"},
		{"œil", "oeil"},
		{"français", "francais"},
		{"países", "paises"},
		{"días", "dias"},
		{"vergüenza", "verguenza"},
		{"limón", "limon"},
		{"àâáîïíôóûùúü", "aaaiiioouuuu"},
		{"ÿ", "ÿ"}, // not of the table
	} {
		require.Equal(t, c.want, foldAccent(c.in), "in: %q", c.in)
	}
	require.Equal(t, "plain", foldAccent("plain"))
}

// TestLangAccentsFoldOnTheIndex: a document word with its accents and the same without them give one normalised word.
func TestLangAccentsFoldOnTheIndex(t *testing.T) {
	for _, p := range langPairs {
		if p.plain == "" || strings.ContainsRune(p.plain, ' ') {
			continue
		}
		require.Equal(t, normWordsBy(p.question, NormRuleStemLang), normWordsBy(p.plain, NormRuleStemLang),
			"lang %s: %q and %q", p.lang, p.question, p.plain)
	}
	// Under the rule before the stemmers a word with an accent was left as lowercased: it stands so.
	require.Equal(t, "châteaux", normWordsBy("Châteaux", NormRuleStem))
}

// TestLangEnglishAndRussianUnchanged: from NormRuleStemLang on, an English word and a Russian word are normalised as
// under NormRuleStem — the English stemmer's and the Russian stemmer's.
func TestLangEnglishAndRussianUnchanged(t *testing.T) {
	for _, w := range []string{"decisions", "running", "organized", "memoryList", "bge3", "E4021", "404Error"} {
		require.Equal(t, normWordsBy(w, NormRuleStem), normWordsBy(w, NormRuleStemLang), "word: %q", w)
	}
	for _, w := range []string{"организации", "библиотеки", "Москва", "ёжики"} {
		require.Equal(t, normWordsBy(w, NormRuleStem), normWordsBy(w, NormRuleStemLang), "word: %q", w)
	}
}

func TestNormQueryTerm(t *testing.T) {
	// A term of ASCII letters alone: its English stem first, then the French and the Spanish stems that differ.
	for _, c := range []struct{ term, want string }{
		{"Decision", "decis decision"}, // the French stem is the English one's equal: written once
		{"animal", "anim animal"},      // the French stem is the English one's equal: written once
	} {
		require.Equal(t, c.want, normQueryTerm(c.term, NormRuleStemLang), "term: %q", c.term)
	}
	// Under the rule before: the English stem alone.
	require.Equal(t, "decis", normQueryTerm("Decision", NormRuleStem))
	// A word with an accent: its own stem alone, on the query's side as on the index's.
	for _, p := range langPairs {
		if langOf(p.question) == wordEN {
			continue
		}
		require.Equal(t, normTerm(p.question, NormRuleStemLang), normQueryTerm(p.question, NormRuleStemLang),
			"question: %q", p.question)
	}
	require.Equal(t, normTerm("организация", NormRuleStemLang), normQueryTerm("организация", NormRuleStemLang))
}

// The sets through the word search, with a server. A pair's document stands in a base of its own beside a record
// nothing of the sets resembles; the question's form is asked, and the same typed without accents. term says whether
// a term finds the document at the first place — the singular and the plural give one normalised word, or the query's
// French or Spanish stem beside the English one does. The other pairs are the nearest words' — the service's
// fallback, which the store's word search does not run — or nothing's: no row answers.
func TestTheLangSetsThroughTheWordSearch(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	for i, p := range langPairs {
		slug := fmt.Sprintf("kb%d", i)
		b, err := s.UpsertBundle(ctx, slug, p.doc, "", "0.3", json.RawMessage(`{}`))
		require.NoError(t, err)
		writeNorm(t, s, b, "notes/doc", p.doc, "Le document parle de "+p.doc+" ici.")
		writeNorm(t, s, b, "notes/other", "Другое", "Запись первый второй третий")
		var rule int16
		var words sql.NullString
		require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
			WHERE c.key = $1 AND k.ord = 0`, slug+"/notes/doc").Scan(&rule, &words))
		assert.Equal(t, int16(NormRuleFirstTitle), rule, p.doc)
		assert.True(t, strings.HasPrefix(words.String, normWordsBy(p.doc, NormRuleStemLang)), "%s: %q", p.doc, words.String)

		questions := []struct {
			text string
			term bool
		}{{p.question, p.term}}
		if p.plain != "" {
			questions = append(questions, struct {
				text string
				term bool
			}{p.plain, p.plainTerm})
		}
		for _, q := range questions {
			hits, err := s.SearchFTS(ctx, q.text, &store.Filter{BundleID: b.ID}, 10)
			require.NoError(t, err)
			if !q.term {
				assert.Empty(t, hits, "%s, asked %q: by no term", p.doc, q.text)
				continue
			}
			require.NotEmpty(t, hits, "%s, asked %q", p.doc, q.text)
			assert.Equal(t, "notes/doc", hits[0].Path, "%s, asked %q", p.doc, q.text)
		}
	}
}

// TestTheSimilarWordsMeasureTheTermAlone: the nearest words measure a query by the term's own form alone, as the
// index's words are. A term of ASCII letters alone is asked with its French and Spanish stems beside its own in the
// word search (normQueryTerm); here they would be a longer string, not alternatives, and a word typed one letter
// off would score the lower for them and be lost.
func TestTheSimilarWordsMeasureTheTermAlone(t *testing.T) {
	s, _ := wordsStore(t)
	ctx := t.Context()
	s.SetNormalisedWords(true)
	require.Equal(t, "anim animal", normQueryTerm("animal", NormRuleStemLang), "the word search's query gains a stem")
	require.Equal(t, normTerm("animmal", NormRuleStemLang), s.normWordsOfTerm("animmal"))
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	writeNorm(t, s, b, "notes/doc", "animal", "The animal is here.")
	hits, err := s.SearchSimilar(ctx, "animmal", &store.Filter{BundleID: b.ID})
	require.NoError(t, err)
	require.NotEmpty(t, hits, "a word one letter off, by the term's own form")
	assert.Equal(t, "notes/doc", hits[0].Path)
}

// A base made under the rule before the two stemmers — a word with its accents left as written — waits under the
// store's rule and is read through its text; the pass makes it again, the accents folded and the word by its own
// stemmer, and the forms meet.
func TestABaseOfTheRuleBeforeIsMadeAgainWithTheStemmers(t *testing.T) {
	s, db := wordsStore(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	in := &store.Filter{BundleID: b.ID}
	ruleAndWords := func() (rule int16, words sql.NullString) {
		t.Helper()
		require.NoError(t, db.QueryRowContext(ctx, `SELECT k.norm_rule, k.text_norm FROM chunks k JOIN concepts c ON c.id = k.concept_id
			WHERE c.key = $1 AND k.ord = 0`, "kb/notes/one").Scan(&rule, &words))
		return rule, words
	}
	underRule(s, NormRuleStem)
	s.SetNormalisedWords(true)
	writeNorm(t, s, b, "notes/one", "décisions", "Les décisions sont prises.")
	rule, words := ruleAndWords()
	assert.Equal(t, int16(NormRuleStem), rule)
	assert.True(t, strings.HasPrefix(words.String, "décisions"), words.String)

	underRule(s, NormRuleStemArabic)
	assert.True(t, s.normWaiting.Load(), "until a statement says none does, a chunk is taken to wait")
	hits, err := s.SearchFTS(ctx, "decision", in, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "a chunk waits: the text is read, and the word is in it with its accents")
	n, err := s.CountChunksWithoutNorm(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	made, _, more, err := s.FillTextNorm(ctx, "", 100)
	require.NoError(t, err)
	assert.Equal(t, 1, made)
	assert.False(t, more)
	assert.False(t, s.normWaiting.Load())
	rule, words = ruleAndWords()
	assert.Equal(t, int16(NormRuleStemArabic), rule)
	assert.True(t, strings.HasPrefix(words.String, "decis"), words.String)
	for _, q := range []string{"decision", "décision", "decisions"} {
		hits, err = s.SearchFTS(ctx, q, in, 10)
		require.NoError(t, err)
		require.Len(t, hits, 1, q)
		assert.Equal(t, "notes/one", hits[0].Path, q)
	}
}
