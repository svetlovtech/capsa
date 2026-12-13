package service

import (
	"context"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// The position of a feed over several logs, as a door keeps one across requests — the Events extension's reader
// (docs/mcp.md §6a) holds a position a stream and moves it by the pages it reads. The feed's own page changes
// nothing here: every way below is the position's, as changes.go and feed.go read and write it.

// ReadFeedPosition reads a cursor the feed issued: one that does not decode, is of another listing or stands past
// its bound is ErrBadFeedCursor, never read as a position.
func ReadFeedPosition(s string) (FeedPosition, error) { return decodeFeedPosition(s) }

// Cursor is the position as a cursor: the base64url of a JSON object, not signed. One whose cursor stands past
// MaxFeedCursorBytes is ErrFeedCursorBound — never answered for the decoder to refuse.
func (p FeedPosition) Cursor() (string, error) { return p.encode() }

// ReadAfter is the number a log's page is read after: 0 for a log the position does not know.
func (p FeedPosition) ReadAfter(log string) int64 { return p.after(log) }

// Move moves a log's entry to a number, or makes its entry.
func (p *FeedPosition) Move(log string, after int64) { p.set(log, after) }

// Below moves each entry of p to the lesser number of its own and other's — a log one of the two does not know is
// read from its beginning there, which is the lesser number, whichever of the two knows it alone: the position a
// group of readers is read from, so that each gets every row past its own. The same least from either side.
func (p *FeedPosition) Below(other FeedPosition) {
	for i := range p.places {
		if _, found := other.search(p.places[i].Log); !found {
			p.places[i].After = 0
		}
	}
	for _, place := range other.places {
		i, found := p.search(place.Log)
		switch {
		case !found:
			p.set(place.Log, 0)
		case place.After < p.places[i].After:
			p.set(place.Log, place.After)
		}
	}
}

// Clone is p on its own: moving the one moves not the other.
func (p FeedPosition) Clone() FeedPosition { return FeedPosition{places: slices.Clone(p.places)} }

// FeedLog is the log a feed that names a base reads — the database of the base's own, "" the home's —, as a
// row of a page over several logs carries it in log. A base the token may not read answers ErrNoBundle, like an
// unknown one.
func (s *Service) FeedLog(ctx context.Context, tok *store.Token, bundle string) (string, error) {
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return "", err
	}
	return b.Database, nil
}
