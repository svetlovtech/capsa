package mcp

import (
	"unicode/utf8"

	"github.com/svetlovtech/capsa/sdk"

	"github.com/svetlovtech/capsa/internal/mcp/hub"
)

// The byte budget: no tool answer is larger than MaxResultBytes once encoded as JSON. What reaches the
// model is not cheap: a host that prints a result into a context pays for every byte. A field that can
// grow is cut to fit and the answer says so, with the way to fetch the rest.
//
// The measure is the encoded size, because encoding grows a text: a newline is two bytes as JSON, a
// quote two, and <, > and & become six.

// jsonBytes is the size of v as the JSON an answer carries — sdk.JSONBytes, the one definition: a value
// that does not encode fits nothing, under every budget a configuration permits.
func jsonBytes(v any) int { return sdk.JSONBytes(v) }

// fits reports whether the answer is within the byte budget. A value that does not encode fits nothing,
// whatever the budget: sdk.FitsBudget refuses it by the encoding, never by a size compared.
func (s *Server) fits(v any) bool { return sdk.FitsBudget(v, s.opts.MaxResultBytes) }

// cut returns the part of text from offset that an answer may hold: at most
// limit bytes (the budget when limit is 0) and at most avail encoded bytes,
// never splitting a character. more says the text continues after it and next
// is the offset to ask for; size is the whole text's length.
type cutResult struct {
	part string
	more bool
	next int
	size int
}

func (s *Server) cut(text string, offset, limit, avail int) cutResult {
	c := cutResult{size: len(text)}
	if limit <= 0 || limit > s.opts.MaxResultBytes {
		limit = s.opts.MaxResultBytes
	}
	// The window begins whole: an offset handed in may stand inside a
	// character, and a part taken there would open with U+FFFD — the split
	// the cut never makes at its end, below. The offset moves back to that
	// character's start; an offset at the text's end takes no step.
	for offset > 0 && offset < len(text) && !utf8.RuneStart(text[offset]) {
		offset--
	}
	rest := text[offset:]
	c.part = rest
	if len(rest) <= limit && jsonBytes(rest) <= avail {
		return c
	}
	// The longest prefix that fits both limits. The encoded length of a
	// prefix only grows with it, so the answer is found by bisection.
	lo, hi := 0, min(len(rest), limit)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if jsonBytes(rest[:mid]) <= avail {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	c.part, c.next = rest[:lo], offset+lo
	for c.part != "" && !utf8.ValidString(c.part) {
		c.part = c.part[:len(c.part)-1]
		c.next--
	}
	c.more = c.next < len(text)
	if !c.more {
		c.next = 0
	}
	return c
}

// fitInto shortens rows to the longest prefix whose answer — the whole
// answer, as build makes it with the rows in place — fits the byte budget,
// and says whether any row went. The figures around them are the caller's:
// they are never cut.
func fitInto[T any](s *Server, build func() any, rows *[]T) bool {
	whole := *rows
	*rows = fitRows(s, whole, func(kept []T) any {
		*rows = kept
		return build()
	})
	return len(*rows) < len(whole)
}

// fitRows returns the longest prefix of rows whose answer — built by build,
// which wraps the rows it is given — fits the byte budget. A page that does
// not fit loses rows from its end, and the caller's cursor sends the client
// after the last row kept.
func fitRows[T any](s *Server, rows []T, build func([]T) any) []T {
	return FitRowsTo(s.opts.MaxResultBytes, rows, build)
}

// FitRowsTo is the fitting of rows under a byte budget given, as internal/mcp/hub declares it: a
// plugin's handler has the budget through the Door and no server.
func FitRowsTo[T any](maxBytes int, rows []T, build func([]T) any) []T {
	return hub.FitRowsTo(maxBytes, rows, build)
}
