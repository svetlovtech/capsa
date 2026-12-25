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
		// The algorithm's own: -aciones and -acion go in R2, a -cion in R2 goes whole.
		{"organizaciones", "organiz"}, {"organizacion", "organiz"}, //nolint:misspell // Spanish
		{"acciones", "accion"},                               // no -aciones here: the verb's es goes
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
		{"logia", "log"}, {"logias", "log"}, {"instituciones", "institu"}, {"independencias", "independent"},
		{"ivamente", "iv"}, {"ativamente", "ativ"}, {"mentalmente", "mental"}, {"mental", "mental"},
		{"idades", "idad"}, {"actividades", "activ"}, {"activas", "activ"}, {"activos", "activ"},
		// A pronoun on a verb form, and the forms in y.
		{"haciendola", "hac"}, {"haciendo", "hac"}, {"mostrandolo", "mostr"},
		// The forms in y: the suffix goes where a u stands before it, nothing in its place; a y with no u before
		// it stays, and the verb's suffix goes.
		{"construyendo", "constru"}, {"construyeron", "constru"}, {"construyendolo", "constru"}, {"construyo", "constru"},
		{"construir", "constru"}, {"huyamos", "huy"},
		{"bueyes", "buey"}, {"buey", "buey"}, {"reyes", "rey"}, {"bueyendolo", "bueyendol"},
		// An ending short of RV stands: guen, guo.
		{"guen", "guen"}, {"ague", "agu"}, {"guo", "guo"},
		// A word with no vowel, or nothing in RV, stands.
		{"y", "y"}, {"ya", "ya"}, {"pq", "pq"},
	}
	for _, c := range cases {
		require.Equal(t, c.stem, stemES(c.word), "%q", c.word)
	}
}
