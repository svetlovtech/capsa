package filetext

import (
	"strings"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/okf"
)

// cut keeps the sections of a text from its top while they end within
// okf.GiantBodyBytes. What is left out is counted in sections; a rune is never
// cut. The cut stands at a heading whenever one starts within the bound; when
// none does, the first section runs past the bound by itself and is cut at the
// end of a line.
func cut(text string) (kept string, omitted int, atHeading bool) {
	if len(text) <= okf.GiantBodyBytes {
		return text, 0, false
	}
	o := okf.SplitSections(text)
	n := o.Len()
	k := 0
	for k+1 < n && o.At(k+1).Start <= okf.GiantBodyBytes {
		k++
	}
	if k > 0 {
		return text[:o.At(k).Start], n - k, true
	}
	end := lineEnd(text)
	if end == 0 {
		end = okf.GiantBodyBytes
		for !utf8.RuneStart(text[end]) {
			end--
		}
	}
	return text[:end], n, false
}

// lineEnd is the offset just after the last line break that ends within the
// bound; 0 when no line of the text ends there.
func lineEnd(text string) int {
	if i := strings.LastIndexByte(text[:okf.GiantBodyBytes], '\n'); i >= 0 {
		return i + 1
	}
	return 0
}
