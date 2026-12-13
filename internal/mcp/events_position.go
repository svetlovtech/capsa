package mcp

import (
	"fmt"

	"github.com/svetlovtech/capsa/internal/service"
)

// feedPos is where a stream stands in the feed: the position of a feed over several logs, and its text as
// the client carries it. Over one log the text is a number, the log's own, and the position holds it at the
// home's entry — the one log there is.
type feedPos struct {
	pos  service.FeedPosition
	text string
	// number is the text when it is a number of one log, and byNumber says it is one.
	number   int64
	byNumber bool
}

// positionAt reads where a page ended as a stream's position: its cursor as the page answered it — a number
// of one log or a position's text over several logs. One that is neither is refused, as a cursor that does
// not decode is: a page of this server answers no other.
func positionAt(text string) (feedPos, error) {
	p := feedPos{text: text}
	if seq, ok := feedNumber(text); ok {
		p.number, p.byNumber = seq, true
		p.pos.Move("", seq)
		return p, nil
	}
	var err error
	if p.pos, err = service.ReadFeedPosition(text); err != nil {
		return p, fmt.Errorf("the feed's position: %w", err)
	}
	return p, nil
}

// rowLog is the log a row was read from: the one a base named is read in, where the page gives none, and
// the row's own otherwise.
func rowLog(row *service.Change, bundleLog string) string {
	if bundleLog != "" {
		return bundleLog
	}
	return row.Log
}

// after is the position past a row, as the client carries it: over one log the row's number, over several
// logs the position with the row's log moved to it.
func (p *feedPos) after(row *service.Change, bundleLog string) string {
	if p.byNumber {
		return feedCursorText(row.Cursor)
	}
	next := p.pos.Clone()
	next.Move(rowLog(row, bundleLog), row.Cursor)
	text, err := next.Cursor()
	if err != nil {
		return p.text // the position's text stands past its bound: the client keeps the one it had
	}
	return text
}

// advance takes the position past a row, to the text after answered, so that the next row's after is the position
// past both: a frame's cursor is the position after every row replayed before it, and a client returning with it
// repeats none of them.
func (p *feedPos) advance(row *service.Change, bundleLog, text string) {
	p.text = text
	if p.byNumber {
		p.number = row.Cursor
		return
	}
	p.pos.Move(rowLog(row, bundleLog), row.Cursor)
}

// past says whether a row stands past the position's own entry in its log: a stream skips one that does not.
func (p *feedPos) past(row *service.Change, bundleLog string) bool {
	if p.byNumber {
		return row.Cursor > p.number
	}
	return row.Cursor > p.pos.ReadAfter(rowLog(row, bundleLog))
}
