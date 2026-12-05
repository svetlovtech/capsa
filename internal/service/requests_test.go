package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// Requests a call (step H1d). One tool call is several HelixDB requests, and
// every awaited write among them costs one flush interval of the write-ahead
// log — 100 ms at the server's default. Counted by the engine's own counter
// on 2026-12-05 (run/reports/H1a.md): `task_claim` 15, `task_create` 12,
// `memory_put` of a new concept 9, one of them the token's lookup, which is
// the bearer gate's and not the service's. These tests name what the service
// sends, one line a request, and hold the list: a request more fails here.
// The name is the request's own (a write's or a read's) or, for a page — they
// are all named "page" — the label, the filtered property and the projected
// ones; never a parameter's value (AGENTS.md, rule 1).

// nameTransport notes every request that leaves: its name, and whether it
// was awaited (the write sender sets X-Helix-Await-Durable on each write).
type nameTransport struct {
	base http.RoundTripper

	mu    sync.Mutex
	names []string
}

func (n *nameTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	name := ""
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		name = requestName(body)
		// A write is awaited unless its sender says otherwise (store.Unawaited).
		if req.Header.Get("X-Helix-Await-Durable") == "false" {
			name += " (unawaited)"
		}
	}
	n.mu.Lock()
	n.names = append(n.names, name)
	n.mu.Unlock()
	return n.base.RoundTrip(req)
}

// take answers the names so far, one a request, and forgets them.
func (n *nameTransport) take() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := n.names
	n.names = nil
	return out
}

// requestName names a request by its body alone: the SDK's envelope carries
// the query's name, and for a page — they are all named "page" — the root
// says its shape: the label, the properties it filters on and how many it
// projects. A write says so. `go test -run TestRequestsPerCall -v` prints the
// three lists.
func requestName(body []byte) string {
	var top struct {
		Type  string `json:"request_type"`
		Name  string `json:"query_name"`
		Query struct {
			Read  json.RawMessage `json:"read"`
			Write json.RawMessage `json:"write"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &top); err != nil || top.Name == "" {
		return "?"
	}
	name := top.Name
	if top.Type == "write" {
		name = "write " + name
	}
	if top.Name != "page" {
		return name
	}
	var payload struct {
		Entries []struct {
			Query struct {
				Root json.RawMessage `json:"root"`
			} `json:"query"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(top.Query.Read, &payload); err != nil || len(payload.Entries) == 0 {
		return name
	}
	label, by, props := pageShape(payload.Entries[0].Query.Root)
	name += " " + label
	if len(by) > 0 {
		name += " by " + strings.Join(by, "+")
	}
	return fmt.Sprintf("%s (%d props)", name, props)
}

// pageShape walks a page's root with the decoder's tokens — a map would lose
// the body's order — and answers the label, the filtered properties in the
// body's order, and how many properties it projects. Only names are read: a
// page's values — a key, an id — sit under other keys and are never taken.
func pageShape(root []byte) (label string, by []string, props int) {
	dec := json.NewDecoder(bytes.NewReader(root))
	var (
		kinds   []json.Delim // the open containers
		keys    []string     // each container's pending key
		arrProp int          // inside an array that is the value of "properties"
		atLabel bool         // the next string is the label's value
	)
	key := ""
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return label, by, props
		}
		if err != nil {
			return "?", nil, 0
		}
		switch v := tok.(type) {
		case json.Delim:
			switch v {
			case '{', '[':
				if v == '[' && key == "properties" {
					arrProp++
				}
				kinds, keys = append(kinds, v), append(keys, key)
				key = ""
			case '}', ']':
				last := len(kinds) - 1
				if v == ']' && keys[last] == "properties" {
					arrProp--
				}
				kinds, keys, key = kinds[:last], keys[:last], ""
			}
		case string:
			if len(kinds) == 0 {
				continue
			}
			if kinds[len(kinds)-1] == '{' && key == "" {
				key = v // a key, not a value
				continue
			}
			switch {
			case atLabel:
				label, atLabel = v, false // the value of the node's own $label
			case key == "property":
				if v == "$label" {
					atLabel = true
				} else {
					by = append(by, v)
				}
			case arrProp > 0:
				props++
			}
			if kinds[len(kinds)-1] == '{' {
				key = ""
			}
		}
	}
}

func newNameService(t *testing.T) (*Service, *nameTransport) {
	t.Helper()
	base := testdb.New(t)
	tr := &nameTransport{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: tr}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	svc := New(store.New(client), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	return svc, tr
}

// lines is the list as the test words a mismatch: one a request.
func lines(names []string) string {
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "\n\t\t%s,", n)
	}
	return b.String()
}

// The three heaviest calls, as the service sends them today (2026-12-05; the
// bearer gate's lookup of the token is one request more, and not the
// service's). What each one decides is in run/reports/H1d.md.
func TestRequestsPerCall(t *testing.T) {
	svc, tr := newNameService(t)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeSkills)
	_, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Path: "tasks/one", Title: "one"})
	require.NoError(t, err)

	t.Run("task_create", func(t *testing.T) {
		tr.take()
		_, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "two"})
		require.NoError(t, err)
		got := tr.take()
		t.Logf("task_create: %d requests%s", len(got), lines(got))
		require.Equal(t, []string{
			"page Bundle by slug (8 props)",  // the service resolves the bundle
			"page Bundle by id (1 props)",    // GetConcept looks its slug up
			"page Concept by key (20 props)", // the exists check
			"page Bundle by slug (8 props)",  // bundleForWrite: the same bundle
			"page Bundle by id (1 props)",    // decideConcept's pre-read: the slug again
			"page Concept by key (20 props)", // decideConcept's pre-read: the same concept
			"page Bundle by slug (1 props)",  // the store's draft lookup
			"concept_read",                   // the plan's read
			"write upsert_concept",
			"page Concept by key+key (5 props)", // the relink of a created path
			"neighbors",                         // the view
		}, got)
	})

	t.Run("memory_put of a new concept", func(t *testing.T) {
		tr.take()
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/n1", "---\ntype: Note\n---\nA note.")
		require.NoError(t, err)
		got := tr.take()
		t.Logf("memory_put: %d requests%s", len(got), lines(got))
		require.Equal(t, []string{
			"page Bundle by slug (8 props)",
			"page Bundle by id (1 props)",
			"page Concept by key (20 props)",
			"page Bundle by slug (1 props)",
			"concept_read",
			"write upsert_concept",
			"page Concept by key+key (5 props)",
			"neighbors",
		}, got)
	})

	t.Run("task_claim next", func(t *testing.T) {
		tr.take()
		claimed, err := svc.ClaimNextTask(t.Context(), writer, "kb", "", "")
		require.NoError(t, err)
		require.NotNil(t, claimed)
		got := tr.take()
		t.Logf("task_claim: %d requests%s", len(got), lines(got))
		require.Equal(t, []string{
			"page Bundle by slug (8 props)",
			"page Bundle by id (1 props)",
			"page Concept by key+bundle_id+type+status+key (2 props)", // the candidates
			"depends_on",
			"write claim_task",
			"page Bundle by id (1 props)", // claimed reads the task: the slug again
			"page Concept by key (20 props)",
			"page Bundle by slug (8 props)",  // bundleForWrite: the same bundle
			"page Bundle by id (1 props)",    // decideConcept's pre-read
			"page Concept by key (20 props)", // the same concept, read again
			"page Bundle by slug (1 props)",  // the store's draft lookup
			"concept_read",
			"write upsert_concept", // the status in_progress: the second awaited write
			"neighbors",
		}, got)
	})
}
