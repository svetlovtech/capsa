package store

import (
	"errors"
	"time"
)

// The connection: a folder of a provider one bundle's files are followed by (docs/files.md §3, §4). Its settings
// are its row — the provider, the root, the mime types and the size bound — its secret is in a table of its own
// (ConnectionSecret: the one read, by the one method that calls the provider), and the pass keeps its cursor, its
// backoff and when its next pass is due. A view answers the row without the secret and without the cursor's value.

// The states of a connection, as the table keeps them.
const (
	// ConnectionActive: the worker's pass follows it when its next pass is due.
	ConnectionActive = "active"
	// ConnectionPaused: a hand stopped it; nothing is asked of the provider until it is active again.
	ConnectionPaused = "paused"
	// ConnectionRefused: its token ran out — the provider refused it — and a hand changes its secret.
	ConnectionRefused = "refused"
)

// ErrInvalidConnection marks a connection whose facts are not well-formed: a state not of the three, an empty
// provider, title or root, one of them over MaxConnectionText, a mime type not written as one is, a size bound
// under one.
var ErrInvalidConnection = errors.New("capsa: the connection's facts are not well-formed")

// TakenTitleError says a connection's title is the bundle's another connection's: nothing was written. Title is
// the one the caller gave, and the text names nothing else.
type TakenTitleError struct {
	Title string
}

func (e *TakenTitleError) Error() string {
	return "a connection of the bundle stands under the title " + e.Title
}

func (e *TakenTitleError) Unwrap() error { return ErrExists }

// MaxConnectionText is the bound of a connection's provider, title and root, in bytes.
const MaxConnectionText = 1024

// ConnectionPageLimit is the most due connections one page answers.
const ConnectionPageLimit = 100

// Connection is a connection's row as it stands. CursorAt is nil until a pass kept a cursor. Cursor is where the
// last pass stopped — in no view and no answer: the row's JSON carries the cursor's age alone.
type Connection struct {
	ID         int64      `json:"id"`
	BundleID   string     `json:"bundle_id"`
	Provider   string     `json:"provider"`
	Title      string     `json:"title"`
	Root       string     `json:"root"`
	MimeTypes  []string   `json:"mime_types"`
	MaxMB      int        `json:"max_mb"`
	Cursor     string     `json:"-"`
	CursorAt   *time.Time `json:"cursor_at"`
	NextPassAt time.Time  `json:"next_pass_at"`
	Backoff    int        `json:"backoff"`
	State      string     `json:"state"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// Check refuses a connection whose facts are not well-formed, before anything is sent. The size bound's ceiling
// is the service's to ask: CAPSA_FILE_MAX_MB is the configuration's, and the store knows no setting.
func (c *Connection) Check() error {
	text := func(s string) bool { return s != "" && len(s) <= MaxConnectionText }
	switch {
	case c.State != ConnectionActive && c.State != ConnectionPaused && c.State != ConnectionRefused:
		return ErrInvalidConnection
	case !text(c.Provider), !text(c.Title), !text(c.Root), c.MaxMB < 1:
		return ErrInvalidConnection
	}
	for _, mt := range c.MimeTypes {
		if !mediaTypeWellFormed(mt) {
			return ErrInvalidConnection
		}
	}
	return nil
}
