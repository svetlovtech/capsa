package service

import (
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// shownDescription is the description a read shows for a concept: the frontmatter's when it is not blank — a
// description of spaces is none — else the first line of prose of the body, by the one rule of okf.FirstProseLine.
// The stand-in is shown and never written: the file keeps no description, and the linter's warning stands. Nothing
// is shown for a body with no line of prose (a fence alone, headings alone, a table alone), for an empty body and
// for a body whose first line of prose stands past the body's head. The head bounds every door alike — a read that
// holds the whole body shows what a listing and a hit show.
func shownDescription(desc, body string) string {
	if strings.TrimSpace(desc) != "" {
		return desc
	}
	return okf.FirstProseLine(headOf(body))
}

// headOf is the body's head: its first store.BodyHeadRunes runes, the whole body when it is shorter.
func headOf(body string) string {
	n := 0
	for i := range body {
		if n == store.BodyHeadRunes {
			return body[:i]
		}
		n++
	}
	return body
}

// shownRow is the row after shown.
func shownRow(row *store.ConceptSummary) store.ConceptSummary {
	shown(row)
	return *row
}

// shown is the row of a listing as a read answers it: its description shown, and its head cleared — the head is
// content, and it leaves the service on no answer.
func shown(row *store.ConceptSummary) {
	row.Description = shownDescription(row.Description, row.BodyHead)
	row.BodyHead = ""
}

// showDescriptions does it for every row of a listing, in place.
func showDescriptions(rows []store.ConceptSummary) {
	for i := range rows {
		shown(&rows[i])
	}
}
