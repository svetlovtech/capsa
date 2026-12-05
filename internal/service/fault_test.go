package service

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// A fault at the door of the graph, where a CHECK constraint used to be.
// There is no constraint to add on the graph (the port's ruling on a test
// with no counterpart on the old store), so the refusal is the transport's:
// a second client on the harness's own server whose RoundTripper answers an
// any request whose JSON body carries every marker of one of the groups —
// an audit action, a path, a chunk's word. Nothing reaches the server, which
// is exactly the semantics the old constraint had: a refused row committed
// nothing, and here nothing was even sent.

// faultTransport refuses marked requests and passes everything else to the
// real transport, whose body it never consumes.
type faultTransport struct {
	base http.RoundTripper

	mu     sync.Mutex
	groups [][]string
	hits   int
}

func (f *faultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if f.marked(req) {
		f.mu.Lock()
		f.hits++
		f.mu.Unlock()
		return nil, errors.New("fault: the request is refused at the door")
	}
	return f.base.RoundTrip(req)
}

// marked reads the body to decide, and puts it back: a refused request is
// answered with an error, and a passed one must still carry it.
func (f *faultTransport) marked(req *http.Request) bool {
	f.mu.Lock()
	groups := slices.Clone(f.groups)
	f.mu.Unlock()
	if len(groups) == 0 || req.Body == nil {
		return false
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return false
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	for _, group := range groups {
		held := true
		for _, marker := range group {
			if !bytes.Contains(body, []byte(marker)) {
				held = false
				break
			}
		}
		if held {
			return true
		}
	}
	return false
}

// faultGun is the hand on the fault: it arms and disarms the refuser. The
// markers are read on every request, so a test arms mid-flight — a first
// import goes through whole, the second one is broken — and disarms to let
// the same command finish the work.
type faultGun struct {
	tr *faultTransport
}

// refuse arms the fault: every request whose body carries all the markers
// of one of the groups is answered with an error before it leaves.
func (g *faultGun) refuse(groups ...[]string) {
	g.tr.mu.Lock()
	defer g.tr.mu.Unlock()
	g.tr.groups = groups
}

// allow disarms it: everything passes.
func (g *faultGun) allow() { g.refuse() }

// refused is how many requests the fault has taken so far.
func (g *faultGun) refused() int {
	g.tr.mu.Lock()
	defer g.tr.mu.Unlock()
	return g.tr.hits
}

// newFaultClient is a client of the harness's own server whose requests
// pass one transport: the refuser, unarmed. Everything a test does through
// it is its own; the groups it arms are the fault.
func newFaultClient(t *testing.T) (*helixdb.Client, *faultGun) {
	t.Helper()
	base := testdb.New(t)
	tr := &faultTransport{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: tr}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client, &faultGun{tr: tr}
}

// faultService is a service over a fault client: the same graph as a plain
// one, with the gun beside it. Writes and reads go through the one client,
// so a marker on a read's body — a path a lookup names — is refused alike,
// and every marker a test arms must be one no honest request of the test
// carries.
func faultService(t *testing.T, provider embed.Provider) (*Service, *store.Repo, *faultGun) {
	t.Helper()
	client, gun := newFaultClient(t)
	repo := store.New(client)
	svc := New(repo, provider, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	return svc, repo, gun
}
