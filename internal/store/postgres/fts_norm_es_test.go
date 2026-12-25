package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStemES names the cases the algorithm's page names: a plural and its singular give one stem, each step,
// and the steps in their order. The words are as the normaliser hands them over: lower case, a to z, the
// diacritics folded.
func TestStemES(t *testing.T) {
	cases := []struct{ word, stem string }{
		// A plural and its singular.
		{"bibliotecas", "bibliotec"}, {"biblioteca", "bibliotec"},
		{"caballos", "caball"}, {"caballo", "caball"},
		{"trabajos", "trabaj"}, {"trabajo", "trabaj"},
		{"escuelas", "escuel"}, {"escuela", "escuel"},
		{"libros", "libr"}, {"libro", "libr"},
		{"animales", "animal"}, {"animal", "animal"},
		// Accented once, the same without the accents.
		// The algorithm's own: a -ciones goes to the verb's es, a -cion in R2 goes whole.
		{"organizaciones", "organizacion"}, {"organizacion", "organiz"}, //nolint:misspell // Spanish
		{"decisiones", "decision"}, {"decision", "decision"}, //nolint:misspell // Spanish
		{"paises", "pais"}, {"pais", "pais"},
		// The algorithm's own: dias and dia keep their last letter, RV beginning after it.
		{"dias", "dias"}, {"dia", "dia"},
		// The page's own sample; checoslovaquia keeps its i there — ía alone is a verb's suffix in the definition —
		// and loses it here, where ia is taken with ía.
		{"checas", "chec"}, {"checar", "chec"}, {"checoslovaquia", "checoslovaqu"},
		{"total", "total"}, {"totales", "total"}, {"totalidad", "total"}, {"totalizaba", "totaliz"},
		{"totalmente", "total"}, {"trabajador", "trabaj"}, {"trabajadoras", "trabaj"}, {"trabajando", "trabaj"},
		// A step of its own.
		{"logia", "log"}, {"logias", "log"}, {"instituciones", "institu"}, {"independencias", "independente"}, //nolint:misspell // Spanish
		{"ivamente", "iv"}, {"ativamente", "ativ"}, {"mentalmente", "mental"}, {"mental", "mental"},
		{"idades", "idad"}, {"actividades", "activ"}, {"activas", "activ"}, {"activos", "activ"},
		// A pronoun on a verb form, and the forms in y.
		{"haciendola", "haciendo"}, {"haciendo", "hac"}, {"mostrandolo", "mostr"},
		{"construyendo", "construu"}, {"construyeron", "construu"},
		// The u of a gu; an ending short of RV stands.
		{"guen", "guen"}, {"ague", "agu"}, {"guo", "gu"},
		// A word with no vowel, or nothing in RV, stands.
		{"y", "y"}, {"ya", "ya"}, {"pq", "pq"},
	}
	for _, c := range cases {
		require.Equal(t, c.stem, stemES(c.word), "%q", c.word)
	}
}
