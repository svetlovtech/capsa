package postgres

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// langPairs are the step's sets: a language, the document's form, the question's form and the same typed without
// accents when it has any.
var langPairs = []struct{ lang, doc, question, plain string }{
	{"fr", "châteaux", "château", ""},
	{"fr", "bibliothèques", "bibliothèque", "bibliotheques"},
	{"fr", "organisations", "organisation", ""},
	{"fr", "animaux", "animal", ""},
	{"fr", "travaux", "travail", ""},
	{"fr", "conseils", "conseil", ""},
	{"fr", "décisions", "décision", "decisions"},
	{"fr", "yeux", "œil", ""},
	{"fr", "chevaux", "cheval", ""},
	{"fr", "étudiants", "étudiant", "etudiants"},
	{"es", "bibliotecas", "biblioteca", ""},
	{"es", "caballos", "caballo", ""},
	{"es", "organizaciones", "organización", ""},
	{"es", "animales", "animal", ""},
	{"es", "trabajos", "trabajo", ""},
	{"es", "países", "país", "paises"},
	{"es", "decisiones", "decisión", ""},
	{"es", "días", "día", "dias"},
	{"es", "escuelas", "escuela", ""},
	{"es", "libros", "libro", ""},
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
