package postgres

import "testing"

// TestStemFRPairs holds the French pairs of the step's sets: the document's form and the question's form give one
// stem. The words are a to z: the fold runs before the stemmer.
func TestStemFRPairs(t *testing.T) {
	pairs := [][2]string{
		{"chateaux", "chateau"},
		{"bibliotheques", "bibliotheque"},
		{"decisions", "decision"},
		{"etudiants", "etudiant"},
	}
	for _, p := range pairs {
		a, b := stemFR(p[0]), stemFR(p[1])
		t.Logf("%s -> %s; %s -> %s", p[0], a, p[1], b)
		if a != b {
			t.Errorf("%s and %s give %s and %s", p[0], p[1], a, b)
		}
	}
	for _, w := range []string{"animaux", "animal", "yeux", "oeil", "pays", "pere", "peres", "jour", "jours"} {
		t.Logf("%s -> %s", w, stemFR(w))
	}
}
