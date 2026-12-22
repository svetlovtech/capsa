package mcp

import (
	"unicode/utf8"

	"github.com/svetlovtech/capsa/sdk"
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

// FitRowsTo is fitRows under a byte budget given — the hub's is not a Server's, and a plugin's handler has the
// budget through the Door and no server. Nothing else is read of the budget: a caller with one and no server
// fits its rows here. The rows are fitted, never the envelope: an answer whose empty build is over maxBytes
// is returned empty, and the caller refuses that case before it fits — naming the budget.
func FitRowsTo[T any](maxBytes int, rows []T, build func([]T) any) []T {
	fits := func(v any) bool { return sdk.FitsBudget(v, maxBytes) }
	if fits(build(rows)) {
		return rows
	}
	lo, hi := 0, len(rows) // the answer only grows with the row count
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fits(build(rows[:mid])) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return rows[:lo]
}
