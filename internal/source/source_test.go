package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSource is a provider's stand-in: what its build was handed, answered back by a fetch.
type fakeSource struct {
	root  string
	bytes int64
}

func (f *fakeSource) Changes(context.Context, string, int) ([]Change, string, error) {
	return nil, "", ErrRefused
}

func (f *fakeSource) Fetch(context.Context, Ref) (io.ReadCloser, Facts, error) {
	return nil, Facts{Name: f.root, Size: f.bytes}, nil
}

// A registry answers a provider's Source built from the settings and the secret it was handed, a name nothing
// stands under by its own error, and the names in order.
func TestARegistryBuildsAConnectionsSourceByName(t *testing.T) {
	var r Registry
	assert.Empty(t, r.Names(), "the zero value is an empty registry")
	assert.False(t, r.Has("gdrive"))

	var handed json.RawMessage
	r.Register("gdrive", func(o Options, secret json.RawMessage) (Source, error) {
		handed = append(json.RawMessage(nil), secret...)
		if len(secret) == 0 || !json.Valid(secret) {
			return nil, ErrInvalidSecret
		}
		return &fakeSource{root: o.Root, bytes: o.MaxBytes}, nil
	})
	r.Register("dropbox", func(Options, json.RawMessage) (Source, error) { return &fakeSource{}, nil })
	assert.Equal(t, []string{"dropbox", "gdrive"}, r.Names(), "in order")
	assert.True(t, r.Has("gdrive"))

	src, err := r.Build("gdrive", Options{Root: "folder-1", MaxBytes: 20 << 20}, json.RawMessage(`{"refresh_token":"fixture"}`))
	require.NoError(t, err)
	assert.JSONEq(t, `{"refresh_token":"fixture"}`, string(handed), "the secret reaches the build alone, as it was kept")
	_, facts, err := src.Fetch(t.Context(), Ref{})
	require.NoError(t, err)
	assert.Equal(t, "folder-1", facts.Name)
	assert.Equal(t, int64(20<<20), facts.Size)

	_, err = r.Build("gdrive", Options{Root: "folder-1"}, nil)
	require.ErrorIs(t, err, ErrInvalidSecret, "the provider's own refusal is answered as it is")

	_, err = r.Build("no-such-provider", Options{}, nil)
	require.ErrorIs(t, err, ErrUnknownProvider)

	_, _, err = src.Changes(t.Context(), "", 10)
	require.True(t, errors.Is(err, ErrRefused))
	assert.False(t, errors.Is(ErrRefused, ErrCredential), "the two refusals are told apart")
}

// The envelope: a listing's cursor answers its inner one, its first page's mark and its last page's, whatever the
// inner one holds; a cursor without it — a provider's own, a source's JSON, a JSON of another shape, an envelope
// without an inner cursor — is answered as it stands and is not a listing's. An envelope written before the first
// page's mark stood is a page that continues its listing.
func TestTheEnvelopeOfAListing(t *testing.T) {
	for _, inner := range []string{"AAEvnXN0abcd", `{"k":"chg","p":"start-1"}`, "a cursor with \"quotes\" and é"} {
		for _, first := range []bool{false, true} {
			for _, last := range []bool{false, true} {
				got, gotFirst, gotLast, ok := UnwrapListing(WrapListing(inner, first, last))
				require.True(t, ok)
				assert.Equal(t, inner, got)
				assert.Equal(t, first, gotFirst)
				assert.Equal(t, last, gotLast)
			}
		}
	}
	for _, bare := range []string{"", "AAEvnXN0abcd", `{"k":"chg","p":"start-1"}`, `{"k":"list","s":"s-1","p":"p-1"}`,
		`{"capsa":"other","cursor":"x"}`, `{"capsa":"listing","cursor":""}`, `{"capsa":"listing","last":true}`, "not json"} {
		inner, first, last, ok := UnwrapListing(bare)
		assert.False(t, ok, "the cursor %q", bare)
		assert.False(t, first, "the cursor %q", bare)
		assert.False(t, last, "the cursor %q", bare)
		assert.Equal(t, bare, inner, "the cursor %q", bare)
	}
	inner, first, last, ok := UnwrapListing(`{"capsa":"listing","last":false,"cursor":"AAEvnXN0abcd"}`)
	assert.True(t, ok)
	assert.Equal(t, "AAEvnXN0abcd", inner)
	assert.False(t, first, "an envelope without the first page's mark is a page that continues its listing")
	assert.False(t, last)
}

// answered is a provider's status error as a test writes one: the code alone, as the providers' own are.
type answered struct{ code int }

func (a *answered) Error() string { return "the provider answered " + strconv.Itoa(a.code) }
func (a *answered) Status() int   { return a.code }

// A transport failure is the pass's refusal — ErrRefused, the backoff — and keeps the client's error for
// errors.Is and errors.As; its text is the class alone and never the client's, where the address is whole with
// its query. An exchange that ran out of its time — the client's own bound, a dial out of its time, a deadline in
// the chain — is told from one that did not complete with no time run out.
func TestATransportFailureIsTheRefusalAndKeepsTheCause(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		class Class
		text  string
	}{
		{"a connection refused", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")},
			ClassUnreachable, "capsa: the source did not answer"},
		{"dropped before an answer", io.EOF, ClassUnreachable, "capsa: the source did not answer"},
		{"a dial out of its time", &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded},
			ClassTimeout, "capsa: the source did not answer in time"},
		{"a deadline in the chain", context.DeadlineExceeded, ClassTimeout, "capsa: the source did not answer in time"},
		{"the transport's bound on the headers", &transportTimeoutError{}, ClassTimeout, "capsa: the source did not answer in time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := error(&TransportError{Err: tc.cause})
			assert.ErrorIs(t, err, ErrRefused, "the pass ends and the backoff grow, as before")
			assert.NotErrorIs(t, err, ErrCredential, "a transport that did not answer is not the credential's refusal")
			assert.ErrorIs(t, err, tc.cause, "the cause travels: errors.Is reads it")
			assert.Equal(t, tc.text, err.Error(), "the text names the class")
			assert.Equal(t, tc.class, ClassOf(err), "and ClassOf answers it")
		})
	}

	// A door words the refusal in its own way; the class and the cause are read through the chain.
	cause := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
	worded := fmt.Errorf("%w: the token endpoint", &TransportError{Err: cause})
	assert.Equal(t, "capsa: the source did not answer: the token endpoint", worded.Error())
	assert.Equal(t, ClassUnreachable, ClassOf(worded))
	var op *net.OpError
	assert.True(t, errors.As(worded, &op), "errors.As reaches the client's error")
	assert.ErrorIs(t, worded, ErrRefused)

	// The caller's going away is the caller's: no class of the provider's, and still a refusal for the pass.
	cancelled := error(&TransportError{Err: context.Canceled})
	assert.Equal(t, ClassOther, ClassOf(cancelled), "a cancellation is not the provider's failure")
	assert.ErrorIs(t, cancelled, context.Canceled)
	assert.ErrorIs(t, cancelled, ErrRefused)
}

// transportTimeoutError is a client's own bound on the headers, as net/http words it: a net.Error whose Timeout
// says so and whose chain holds no deadline.
type transportTimeoutError struct{}

func (*transportTimeoutError) Error() string   { return "net/http: timeout awaiting response headers" }
func (*transportTimeoutError) Timeout() bool   { return true }
func (*transportTimeoutError) Temporary() bool { return true }

// ClassOf names the class by the kind of the error and never by its text: a 401 is the credential's, a 408 and
// a 504 the endpoint's own word that the time ran out, any other 4xx a refusal, a 5xx and an answer in no known
// shape the rest; a cancellation is the caller's.
func TestClassOfNamesTheClassByTheKindOfTheError(t *testing.T) {
	for status, class := range map[int]Class{
		http.StatusUnauthorized: ClassUnauthorized,
		http.StatusForbidden:    ClassRefused, http.StatusNotFound: ClassRefused, http.StatusTooManyRequests: ClassRefused,
		http.StatusRequestTimeout: ClassTimeout, http.StatusGatewayTimeout: ClassTimeout,
		http.StatusInternalServerError: ClassOther, http.StatusServiceUnavailable: ClassOther,
	} {
		assert.Equal(t, class, ClassOf(&answered{code: status}), "the status %d", status)
		assert.Equal(t, class, ClassOf(fmt.Errorf("a door: %w", &answered{code: status})), "the status %d through a door", status)
	}
	for name, tc := range map[string]struct {
		err   error
		class Class
	}{
		"a refusal":                {ErrRefused, ClassRefused},
		"a refusal by a page":      {fmt.Errorf("%w: no cursor in the answer", ErrRefused), ClassRefused},
		"the credential's refusal": {ErrCredential, ClassUnauthorized},
		"a secret not well-formed": {ErrInvalidSecret, ClassOther},
		"settings not taken":       {ErrInvalidOptions, ClassOther},
		"a file the source lacks":  {ErrUnknownFile, ClassOther},
		"the caller's going away":  {context.Canceled, ClassOther},
		"a deadline, no transport": {context.DeadlineExceeded, ClassOther},
		"an error nobody knows":    {errors.New("provider down"), ClassOther},
	} {
		assert.Equal(t, tc.class, ClassOf(tc.err), name)
	}
	assert.Equal(t, Class(""), ClassOf(nil), "no failure is no class")
}
