package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// Three sizes at the edge, measured for step H1l: the listing of the bundles
// (1, 40 and 400 bundles of three concepts; one bundle of 5,000 concepts),
// a write's own pre-read over a concept of 3, 100 and 300 chunks that carry
// vectors, and a concept of 500 … 8,000 chunks against the planner's budget.
// Every request is seen by a transport of the benchmark's own — its name,
// the bytes of its body and of its answer — so a count is a fact of the
// requests and not a time on a shared host. A benchmark is not a test:
// nothing here asserts, and the suite runs none of it — only `-bench` does.
//
//	go test ./internal/store/ -run '^$' -bench H1UsageBundles -benchtime 1x -v
//	go test ./internal/store/ -run '^$' -bench H1UsagePreread -benchtime 1x -v
//	go test ./internal/store/ -run '^$' -bench H1UsageChunkRows -benchtime 1x -v
//
// Each on a server of its own (a fresh test binary): a graph of 20,000
// chunks cannot be emptied by one statement (`query live buffers exceed the
// memory budget`), and the first leaves one behind.

// wireReq is one request as it left and as it was answered.
type wireReq struct {
	name       string
	sent, back int
}

// wireTransport notes every request that leaves: its name (a shape, never a
// value — AGENTS.md, rule 1), its body's bytes and its answer's.
type wireTransport struct {
	base http.RoundTripper

	mu   sync.Mutex
	seen []wireReq
}

func (w *wireTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	seen := wireReq{}
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		seen = wireReq{name: shapeOf(body).name, sent: len(body)}
	}
	res, err := w.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	back, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	res.Body = io.NopCloser(bytes.NewReader(back))
	seen.back = len(back)
	w.mu.Lock()
	w.seen = append(w.seen, seen)
	w.mu.Unlock()
	return res, nil
}

// take answers the requests seen so far and forgets them.
func (w *wireTransport) take() []wireReq {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.seen
	w.seen = nil
	return out
}

// wireLine sums a call's requests: how many, and the bytes that went and came
// back — and the most one answer of a name carried.
func wireLine(seen []wireReq, name string) (n, sent, back, largest int) {
	for _, s := range seen {
		n++
		sent += s.sent
		back += s.back
		if s.name == name && s.back > largest {
			largest = s.back
		}
	}
	return n, sent, back, largest
}

// wiredRepo is a second door to the harness's server, behind the transport
// of the benchmark.
func wiredRepo(tb testing.TB, base *helixdb.Client) (*Repo, *wireTransport) {
	tb.Helper()
	tr := &wireTransport{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: tr}))
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = client.Close() })
	return New(client), tr
}

// h1Text is a chunk's text as the benchmarks write it: short, for the rows
// are what is counted here, not the text.
func h1Text(path string, i int) string {
	return fmt.Sprintf("the text of chunk %d in %s", i, path)
}

// h1Chunks is a concept's n chunks, in the ords 0 … n-1.
func h1Chunks(path string, n int) []ChunkInput {
	in := make([]ChunkInput, n)
	for i := range in {
		in[i] = ChunkInput{Ord: i, Heading: path, Text: h1Text(path, i)}
	}
	return in
}

// BenchmarkH1UsageBundles is the listing of the bundles with its counts —
// the concepts of each and its chunks pending for the model — on 1, 40 and
// 400 bundles of three concepts and on one bundle of 5,000: three chunks a
// concept, none with a vector, so every one is pending. One call is the
// store's ListBundles, which answers both counts; before the step it was
// the listing, a page of ids a bundle, and a count of pending chunks a
// bundle (1 + 2N requests).
func BenchmarkH1UsageBundles(b *testing.B) {
	for _, tc := range []struct{ bundles, concepts int }{{1, 3}, {40, 3}, {400, 3}, {1, 5000}} {
		b.Run(fmt.Sprintf("N=%dx%d", tc.bundles, tc.concepts), func(b *testing.B) {
			ctx := context.Background()
			r, wire := wiredRepo(b, testdb.New(b))
			for i := range tc.bundles {
				slug := fmt.Sprintf("b%04d", i)
				bun, err := r.UpsertBundle(ctx, slug, slug, "", "0.3", json.RawMessage(`{}`))
				if err != nil {
					b.Fatal(err)
				}
				for j := range tc.concepts {
					path := fmt.Sprintf("notes/%05d", j)
					if _, err := r.UpsertConceptIf(ctx, concept(bun.ID, path, path), "bench", WriteOptions{Chunks: h1Chunks(path, 3)}); err != nil {
						b.Fatal(err)
					}
				}
			}
			wire.take()
			calls := 0
			p50, p95, _ := h1Time(b, nil, func() error {
				calls++
				list, err := r.ListBundles(ctx, "m")
				if err != nil {
					return err
				}
				if len(list) != tc.bundles {
					return fmt.Errorf("%d bundles listed of %d", len(list), tc.bundles)
				}
				return nil
			})
			n, sent, back, largest := wireLine(wire.take(), "")
			b.Logf("%d bundles x %d concepts: %d requests a call, %d bytes sent and %d back (the most one answer: %d); p50 %.1f ms, p95 %.1f ms — %d calls",
				tc.bundles, tc.concepts, n/calls, sent/calls, back/calls, largest, p50, p95, calls)
		})
	}
}

// BenchmarkH1UsagePreread is a write that changes a concept and keeps every
// chunk's text — so the pre-read sees each chunk's vector and the write sends
// it back — on 3, 100 and 300 chunks that carry a vector of the stored
// width. A write is three requests — the bundle's lookup, the pre-read, the
// write — and the bytes are what they answer and send, a call; the pre-read's
// own answer is named apart.
func BenchmarkH1UsagePreread(b *testing.B) {
	ctx := context.Background()
	r, wire := wiredRepo(b, testdb.New(b))
	bun, err := r.UpsertBundle(ctx, "h1-usage", "h1-usage", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{3, 100, 300} {
		path := fmt.Sprintf("notes/c%d", n)
		res, err := r.UpsertConceptIf(ctx, concept(bun.ID, path, path), "bench", WriteOptions{Chunks: h1Chunks(path, n)})
		if err != nil {
			b.Fatal(err)
		}
		stored, err := r.SetChunkEmbeddings(ctx, res.ID, res.Version, "m", ordsOf(n), unitsOf(n))
		if err != nil || stored != n {
			b.Fatalf("stored %d vectors of %d: %v", stored, n, err)
		}
		wire.take()
		take, calls := 0, 0
		p50, p95, _ := h1Time(b, nil, func() error {
			take++
			calls++
			_, err := r.UpsertConceptIf(ctx, concept(bun.ID, path, fmt.Sprintf("%s, take %d", path, take)), "bench", WriteOptions{Chunks: h1Chunks(path, n)})
			return err
		})
		seen := wire.take()
		readN, _, readBack, readMost := wireLine(seen, "concept_read")
		_, sent, _, _ := wireLine(seen, "")
		// readBack is all three answers of a write; readMost is the pre-read's own.
		b.Logf("%d chunks with vectors: a write's three requests answer %d bytes (the pre-read's own: %d) and send %d; p50 %.1f ms, p95 %.1f ms (%d requests a write)",
			n, readBack/calls, readMost, sent/calls, p50, p95, readN/calls)
	}
}

// BenchmarkH1UsageChunkRows is UpsertConceptIf at 500, 1,000, 2,000, 4,000
// and 8,000 chunks: where the planner's budget ends, and with what answer.
func BenchmarkH1UsageChunkRows(b *testing.B) {
	ctx := context.Background()
	r, wire := wiredRepo(b, testdb.New(b))
	bun, err := r.UpsertBundle(ctx, "h1-usage", "h1-usage", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{500, 1000, 2000, 4000, 8000} {
		path := fmt.Sprintf("notes/c%d", n)
		wire.take()
		t0 := time.Now()
		_, err := r.UpsertConceptIf(ctx, concept(bun.ID, path, path), "bench", WriteOptions{Chunks: h1Chunks(path, n)})
		took := time.Since(t0)
		_, sent, _, _ := wireLine(wire.take(), "")
		if err != nil {
			b.Logf("%d chunks: refused in %s — the write's body %d bytes; %v", n, took.Round(time.Millisecond), sent, err)
			continue
		}
		b.Logf("%d chunks: written in %s — the write's body %d bytes", n, took.Round(time.Millisecond), sent)
	}
}
