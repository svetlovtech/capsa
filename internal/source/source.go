// Package source is the one interface of an integration that follows a folder at a provider: its changes
// answered page by page behind a cursor the caller keeps, and a file fetched by its id when an agent asks for it
// (docs/files.md §3). A provider is a package of its own — gdrive, dropbox, yandex — that stands a Source under
// the registry by name; the service builds one from a connection's row and its secret, and nothing here knows a
// store, a service or a setting. The package imports the standard library alone.
package source

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Change is one thing a source says of a file: seen for the first time, changed, or gone (Deleted). The hash is
// as the source gives it and empty where it gives none; the path is the file's as the source knows it.
type Change struct {
	ExternalID string
	Name       string
	Path       string
	MediaType  string
	Size       int64
	Hash       string
	ModifiedAt time.Time
	Deleted    bool
	Link       string
}

// Ref names a file at the source: what a fetch asks by — the connection's root and the provider's id of the file.
type Ref struct {
	Root       string
	ExternalID string
	Name       string
}

// Facts are what a fetch answers beside the stream: what the provider said of the file with its bytes. The caller
// counts the stream and decides by its own hash; the size here is the declared one.
type Facts struct {
	Name       string
	MediaType  string
	Size       int64
	ModifiedAt time.Time
	Link       string
}

// Source is a provider's folder: Changes walks the change log behind a cursor, Fetch answers a file's bytes.
// The stream is the caller's to close and to count.
type Source interface {
	// Changes answers at most n changes after the cursor and the cursor to keep. An empty cursor is a
	// connection's first pass: the provider says what it answers there. A page that did not come is ErrRefused; a
	// credential the provider refused is ErrCredential — and an error's text says a status or a class, never
	// more.
	// A page of a listing — the first pass's, or the one an invalidated cursor starts again, inside the same
	// call — answers its cursor in the envelope (WrapListing), its first page marked so; the other pages answer
	// the source's own.
	Changes(ctx context.Context, cursor string, n int) ([]Change, string, error)
	// Fetch answers the bytes and the facts; the stream is counted by the caller.
	Fetch(ctx context.Context, ref Ref) (io.ReadCloser, Facts, error)
}

// Inbox is a Source whose provider wakes capsa by a call to its webhook: Account is the provider's id of the
// account the connection follows — empty where the secret names none, and then no call names the connection —
// and Verify says whether a notification's body carries the signature the provider makes of it under the
// connection's own secret. A provider without a webhook stands no Inbox.
type Inbox interface {
	Source
	Account() string
	Verify(body []byte, signature string) bool
	// Accounts reads a verified body for the accounts it names; a body not in the provider's shape is refused.
	Accounts(body []byte) ([]string, bool)
}

// The refusals a source answers, told apart by the caller's pass. An error's text says a status or a class alone —
// never a body, a credential or a file's name — and an exchange that did not complete keeps the client's error
// under its own (TransportError) for errors.Is and errors.As: nothing prints it, for it carries the address whole.
var (
	// ErrRefused is a page or a file the provider did not answer now: a 429, a 5xx — and an exchange that did
	// not complete, a TransportError, which says whether it ran out of its time. The pass ends and the
	// connection's backoff grows.
	ErrRefused = errors.New("capsa: the source refused the request")
	// ErrCredential is a credential the provider refused — a token that ran out and cannot be renewed. The
	// connection is marked refused until a hand changes its secret.
	ErrCredential = errors.New("capsa: the source refused the credential")
	// ErrUnknownFile is a file the source no longer has: the asset is gone.
	ErrUnknownFile = errors.New("capsa: the source has no such file")
	// ErrUnknownProvider is a name no provider stands under in the registry.
	ErrUnknownProvider = errors.New("capsa: no such source provider")
	// ErrInvalidSecret is a secret the provider cannot read: refused before any request is sent.
	ErrInvalidSecret = errors.New("capsa: the source's credential is not well-formed")
	// ErrInvalidOptions is a connection's setting a provider cannot take — a root not written as the provider
	// names a folder: refused before any request is sent.
	ErrInvalidOptions = errors.New("capsa: the connection's settings are not ones the source takes")
	// ErrTooLarge is a file over the connection's size bound, said before a byte flows: never a row, never a
	// fetch's answer.
	ErrTooLarge = errors.New("capsa: the file is over the connection's bound")
)

// TransportError is an exchange that did not complete: the host was not reached, the connection dropped before
// an answer, or the request ran out of its time. It is ErrRefused for the caller — the pass ends and the
// connection's backoff grows — and it keeps the cause: Unwrap answers the sentinel and the client's own error,
// so errors.Is and errors.As read both. The client's error is never the text — it carries the address whole, a
// file's path or a page's cursor in its query — the text is the class alone.
type TransportError struct {
	// Err is the client's own error.
	Err error
}

func (e *TransportError) Error() string {
	if e.outOfTime() {
		return "capsa: the source did not answer in time"
	}
	return "capsa: the source did not answer"
}

// Unwrap answers ErrRefused and the cause.
func (e *TransportError) Unwrap() []error { return []error{ErrRefused, e.Err} }

// outOfTime says the exchange ran out of its time: the client's own bound or a deadline in the chain.
func (e *TransportError) outOfTime() bool { return timedOut(e.Err) }

// timedOut says whether an exchange ran out of its time — the client's bound on the headers, a dial out of its
// time, a deadline in the chain — as the embeddings client reads it of its own.
func timedOut(err error) bool {
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// The classes of a source's failure, in the words the embeddings client names its own (embed.Classify): never a
// value — a log line carries a class where the client's error, an address whole, may not.
const (
	// ClassUnauthorized: the provider refused the credential (401).
	ClassUnauthorized Class = "unauthorized"
	// ClassTimeout: the exchange ran out of its time, or the endpoint's own word that it did (408, 504).
	ClassTimeout Class = "timeout"
	// ClassUnreachable: the exchange did not complete and no time ran out — the host not reached, a connection
	// refused or dropped.
	ClassUnreachable Class = "unreachable"
	// ClassRefused: the provider answered a 4xx that is neither the credential's nor the time's.
	ClassRefused Class = "refused"
	// ClassOther: the rest — a 5xx, an answer in no known shape, a caller that went away, a setting refused
	// before any request.
	ClassOther Class = "other"
)

// A Class names why a source did not answer.
type Class string

// Answered is an error that is the status a provider answered where an answer was looked for, and nothing of
// the body: what every provider's status error is.
type Answered interface {
	error
	Status() int
}

// ClassOf names the class of an error a source answered — "" for none — by the kind of the error and never by
// its text. A cancellation is the caller's, not the provider's: ClassOther, as is an error ClassOf does not know.
func ClassOf(err error) Class {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return ClassOther
	}
	if cut, ok := errors.AsType[*TransportError](err); ok {
		if cut.outOfTime() {
			return ClassTimeout
		}
		return ClassUnreachable
	}
	if answered, ok := errors.AsType[Answered](err); ok {
		switch {
		case answered.Status() == http.StatusUnauthorized:
			return ClassUnauthorized
		case answered.Status() == http.StatusRequestTimeout || answered.Status() == http.StatusGatewayTimeout:
			return ClassTimeout
		case answered.Status() >= 400 && answered.Status() < 500:
			return ClassRefused
		}
		return ClassOther
	}
	switch {
	case errors.Is(err, ErrCredential):
		return ClassUnauthorized
	case errors.Is(err, ErrRefused):
		return ClassRefused
	}
	return ClassOther
}

// Options are a connection's settings as a provider takes them: the root folder as the provider names it, the
// size bound of a file in bytes and the media types the connection takes — empty, every type.
type Options struct {
	Root      string
	MaxBytes  int64
	MimeTypes []string
	// Client is the one the provider talks by; nil is NewClient's.
	Client *http.Client
}

// Takes says whether the mime types the connection names take the type: an empty list takes every one;
// «type/*» takes the type. The type is matched in the lower case.
func (o Options) Takes(mt string) bool {
	if len(o.MimeTypes) == 0 {
		return true
	}
	mt = strings.ToLower(mt)
	for _, t := range o.MimeTypes {
		t = strings.ToLower(t)
		if t == mt || strings.HasSuffix(t, "/*") && strings.HasPrefix(mt, strings.TrimSuffix(t, "*")) {
			return true
		}
	}
	return false
}

// The envelope of a listing's cursor. A listing — the pages that name every file of a folder, a first pass's or
// the one a provider's invalidated cursor starts again — spans passes, and a Source lives one: what the caller
// must know of the page it was answered travels in the cursor alone, the one thing of a pass that lives.
// WrapListing makes the cursor a source answers for a page of a listing; UnwrapListing reads one. A cursor that
// carries no envelope is the source's own, as before the envelope stood: handed back as it is. The envelope says
// whether its page is the listing's first: a listing begun again under a call — a cursor the provider no longer
// knew — answers its first page's envelope as a first pass does, so the caller knows the listing is another one
// while its cursor was a listing's.
const listingMark = "listing"

type listingCursor struct {
	Envelope string `json:"capsa"`
	First    bool   `json:"first"`
	Last     bool   `json:"last"`
	Cursor   string `json:"cursor"`
}

// WrapListing answers the cursor of a page of a listing: inner is the source's own cursor for the page that
// follows, first says the page begins a listing, and last says the listing ends with this one — then inner is the
// cursor of the change log the source walks once the listing is whole.
func WrapListing(inner string, first, last bool) string {
	b, _ := json.Marshal(listingCursor{Envelope: listingMark, First: first, Last: last, Cursor: inner})
	return string(b)
}

// UnwrapListing reads a cursor. ok says whether it carries the envelope of a listing; then inner is the source's
// own cursor, first whether the page that answered it begins a listing, and last whether the listing ends with
// it. A cursor without the envelope is answered as it stands, ok false. An envelope written before the first
// page's mark stood is read as a page that continues its listing.
func UnwrapListing(cursor string) (inner string, first, last, ok bool) {
	var l listingCursor
	if json.Unmarshal([]byte(cursor), &l) != nil || l.Envelope != listingMark || l.Cursor == "" {
		return cursor, false, false, false
	}
	return l.Cursor, l.First, l.Last, true
}

// Build stands a connection's Source up from its settings and its secret — the JSON text the connection keeps,
// read by the service in the one method that calls the provider and handed to the build alone.
type build func(o Options, secret json.RawMessage) (Source, error)

// Registry is the providers by name: gdrive, dropbox and yandex. The zero value
// is an empty registry.
type Registry struct {
	providers map[string]build
}

// Register stands a provider under its name, over one that stood there.
func (r *Registry) Register(name string, b build) {
	if r.providers == nil {
		r.providers = map[string]build{}
	}
	r.providers[name] = b
}

// Names answers the providers registered, in order.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Has says whether a provider stands under the name.
func (r *Registry) Has(name string) bool {
	_, ok := r.providers[name]
	return ok
}

// Build answers the connection's Source: the provider's own error is answered as it is — ErrInvalidSecret
// before any request — and a name nothing stands under is ErrUnknownProvider.
func (r *Registry) Build(name string, o Options, secret json.RawMessage) (Source, error) {
	b, ok := r.providers[name]
	if !ok {
		return nil, ErrUnknownProvider
	}
	return b(o, secret)
}
