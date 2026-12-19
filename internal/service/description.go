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
// for a body whose first line of prose stands past the head the store carries with the row.
func shownDescription(desc, body string) string {
	if strings.TrimSpace(desc) != "" {
		return desc
	}
	return okf.FirstProseLine(body)
}

// shown is the row of a listing as a read answers it: its description shown, and its head cleared — the head is
// content, and it leaves the service on no answer.
func shown(row store.ConceptSummary) store.ConceptSummary {
	row.Description = shownDescription(row.Description, row.BodyHead)
	row.BodyHead = ""
	return row
}

// showDescriptions does it for every row of a listing, in place.
func showDescriptions(rows []store.ConceptSummary) {
	for i := range rows {
		rows[i] = shown(rows[i])
	}
}
