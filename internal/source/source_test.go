package source

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
