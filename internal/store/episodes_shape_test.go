package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The listing's own requests after a switch (the queue's step H1k), as a
// transport of the test's own sees them leave. With the marker of the
// adoption in the graph the stale page is one read that filters on
// `embedding_model` — the equality index — and no walk is sent: the walk
// reads every embedded waiting episode of the scope, two properties a row,
// and asks nothing about the model. A graph that never adopted a model has
// no marker, and its stale page is the walk's. Nothing here is timed: which
// read the listing sends is a fact of its requests on any host; what the
// two cost is TestStaleEpisodesComeBackThroughTheIndex's.
func TestStaleEpisodeListingAsksTheIndex(t *testing.T) {
	base := testdb.New(t)
	r := New(base)
	ctx := t.Context()
	b := seedBundle(t, r, "kb-shape")
	all := make([]int64, 0, 5)
	for i := range 5 {
		all = append(all, insertEpisode(t, r, b.ID, fmt.Sprintf("note %d", i)))
	}
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, all, "model-a", unitsOf(5)))

	// A second door to the same server, behind the transport of the test.
	tr := &shapeTransport{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: tr}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	seen := New(client)

	// No marker: the installation never adopted a model, and the stale
	// page is the walk's.
	page, err := seen.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 2)
	require.NoError(t, err)
	assert.Equal(t, all[:2], idsOf(page))
	assertAsked(t, tr.take(), 0, 1, "no marker: the walk, and no read through the index")

	// The installation adopted model-a — a chunk page with it writes the
	// marker — and not model-b yet: the page is the index's, in the bundle
	// and in every bundle.
	_, err = r.ListPendingChunksAfter(ctx, 1, "model-a", ChunkKey{})
	require.NoError(t, err)
	for _, scope := range []struct{ what, bundle string }{{"the bundle", b.ID}, {"every bundle", ""}} {
		page, err = seen.ListUnembeddedEpisodes(ctx, scope.bundle, "model-b", 2)
		require.NoError(t, err)
		assert.Equal(t, all[:2], idsOf(page), scope.what)
		assertAsked(t, tr.take(), 1, 0, scope.what+": one read through the index, no walk")
	}

	// The chunk page after the switch adopts model-b: the marker names the
	// model it replaced, and the page is the index's still.
	_, err = r.ListPendingChunksAfter(ctx, 1, "model-b", ChunkKey{})
	require.NoError(t, err)
	page, err = seen.ListUnembeddedEpisodes(ctx, b.ID, "model-b", 2)
	require.NoError(t, err)
	assert.Equal(t, all[:2], idsOf(page))
	assertAsked(t, tr.take(), 1, 0, "after the adoption: one read through the index, no walk")
}

// assertAsked counts, among the requests the listing sent, the read that
// filters on `embedding_model` — the page through the equality index — and
// the walk: a page of two properties that carries the model's name
// unfiltered. The shapes themselves word a mismatch: names, never a value.
func assertAsked(t *testing.T, shapes []requestShape, indexed, walked int, msg string) {
	t.Helper()
	var got [2]int
	for _, s := range shapes {
		switch {
		case slices.Contains(s.by, "embedding_model"):
			got[0]++
		case len(s.props) == 2 && slices.Contains(s.props, "embedding_model"):
			got[1]++
		}
	}
	assert.Equal(t, [2]int{indexed, walked}, got,
		"%s (reads through the index, walks): %s", msg, line(shapes))
}

// line is the shapes as a mismatch words them: one a request — a page by
// its filters and the size of its projection.
func line(shapes []requestShape) string {
	parts := make([]string, len(shapes))
	for i, s := range shapes {
		if s.name != shapePage {
			parts[i] = s.name
			continue
		}
		parts[i] = fmt.Sprintf("page by %s (%d props)", strings.Join(s.by, "+"), len(s.props))
	}
	return strings.Join(parts, "; ")
}

// shapeTransport notes every request that leaves, by its shape alone: a
// page's — the properties its root filters on and the ones it projects — or
// another request's name. Names only, never a value (AGENTS.md, rule 1).
type shapeTransport struct {
	base http.RoundTripper

	mu     sync.Mutex
	shapes []requestShape
}

// requestShape is one request: name is the query's ("page" for a page), by
// the properties a page filters on, props the ones it projects.
type requestShape struct {
	name  string
	by    []string
	props []string
}

func (s *shapeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	shape := requestShape{}
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		shape = shapeOf(body)
	}
	s.mu.Lock()
	s.shapes = append(s.shapes, shape)
	s.mu.Unlock()
	return s.base.RoundTrip(req)
}

// take answers the shapes so far, one a request, and forgets them.
func (s *shapeTransport) take() []requestShape {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.shapes
	s.shapes = nil
	return out
}

// shapeOf names a request by its body: the SDK's envelope carries the
// query's name, and a page — they are all named "page" — says in its root
// which properties it filters on and which it projects.
func shapeOf(body []byte) requestShape {
	var top struct {
		Name  string          `json:"query_name"`
		Query json.RawMessage `json:"query"`
	}
	if err := json.Unmarshal(body, &top); err != nil || top.Name != shapePage || len(top.Query) == 0 {
		return requestShape{name: top.Name}
	}
	var read struct {
		Read struct {
			Entries []struct {
				Query struct {
					Root json.RawMessage `json:"root"`
				} `json:"query"`
			} `json:"entries"`
		} `json:"read"`
	}
	if err := json.Unmarshal(top.Query, &read); err != nil || len(read.Read.Entries) == 0 {
		return requestShape{name: "?"}
	}
	var root any
	if err := json.Unmarshal(read.Read.Entries[0].Query.Root, &root); err != nil {
		return requestShape{name: "?"}
	}
	s := requestShape{name: shapePage}
	collect(root, "", false, &s)
	slices.Sort(s.by)
	slices.Sort(s.props)
	return s
}

// collect walks a page's root: a filter names its property under the key
// "property" (the node's own "$label" aside), and the projection is the
// array under the key "properties".
func collect(v any, key string, inProps bool, s *requestShape) {
	switch x := v.(type) {
	case map[string]any:
		for k, y := range x {
			if k == "property" {
				if name, ok := y.(string); ok && name != "$label" {
					s.by = append(s.by, name)
				}
				continue
			}
			collect(y, k, false, s)
		}
	case []any:
		for _, y := range x {
			collect(y, key, key == "properties", s)
		}
	case string:
		if inProps {
			s.props = append(s.props, x)
		}
	}
}
