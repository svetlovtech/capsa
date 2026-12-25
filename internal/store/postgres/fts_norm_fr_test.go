package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStemFRPairs: the French pairs of the step's sets give one stem. The words are a to z — the fold runs before
// the stemmer.
func TestStemFRPairs(t *testing.T) {
	for _, c := range []struct{ plural, singular, stem string }{
		{"chateaux", "chateau", "chateau"},
		{"bibliotheques", "bibliotheque", "bibliothequ"},
		{"decisions", "decision", "decis"},
		{"etudiants", "etudiant", "etudi"},
		{"jours", "jour", "jour"},
		{"peres", "pere", "per"},
	} {
		assert.Equal(t, c.stem, stemFR(c.plural), "plural: %s", c.plural)
		assert.Equal(t, c.stem, stemFR(c.singular), "singular: %s", c.singular)
	}
	// The remainder of the sets. animaux meets its singular inside the French stemmer (aux → al); on the index's side
	// the word is ASCII letters alone and keeps the English stem, where the two do not meet. A plural in -ux of a stem
	// not in -al, and a suppletive plural, meet by nothing.
	assert.Equal(t, "animal", stemFR("animaux"))
	assert.NotEqual(t, stemFR("travaux"), stemFR("travail"))
	assert.Equal(t, "yeux", stemFR("yeux"))
	assert.Equal(t, "oeil", stemFR("oeil"))
	assert.Equal(t, "pay", stemFR("pays"))
}

// TestNormWordsStemFR: through the normaliser a French word goes to stemFR from NormRuleStemLang on, its accents
// folded first; an English word and a Russian word go to their own stemmers, as under the rule before.
func TestNormWordsStemFR(t *testing.T) {
	assert.Equal(t, "chateau bibliothequ", normWordsBy("Châteaux bibliothèque", NormRuleStemLang))
	for _, w := range []string{"running", "организации", "bge3"} {
		assert.Equal(t, normWordsBy(w, NormRuleStem), normWordsBy(w, NormRuleStemLang), "word: %q", w)
	}
	require.Equal(t, stemFR(foldAccent("décisions")), normWordsBy("décisions", NormRuleStemLang))
}
