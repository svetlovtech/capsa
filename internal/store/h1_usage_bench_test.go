package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// Three sizes at the edge, measured for step H1l: the listing of the bundles
// (1, 40 and 400 bundles of three concepts; one bundle of 5,000 concepts),
// a write over a concept of 3 … 8,000 chunks that carry vectors, in the
// shapes its chunking can take against the stored one, and a concept of
// 500 … 8,000 chunks against the planner's budget.
// Every request is seen by a transport of the benchmark's own — its name,
// the bytes of its body and of its answer — so a count is a fact of the
// requests and not a time on a shared host. A benchmark is not a test:
// nothing here asserts, and the suite runs none of it — only `-bench` does.
//
//	go test ./internal/store/ -run '^$' -bench H1UsageBundles -benchtime 1x -v
//	go test ./internal/store/ -run '^$' -bench H1UsagePreread -benchtime 1x -v
//	go test ./internal/store/ -run '^$' -bench 'H1UsagePreread/N=(300|1000)/' -benchtime 1x -v   (some sizes and shapes alone)
//	go test ./internal/store/ -run '^$' -bench H1UsageChunkRows -benchtime 1x -v
//
// Each on a server of its own (a fresh test binary): a graph of 20,000
// chunks cannot be emptied by one statement (`query live buffers exceed the
// memory budget`), and the first leaves one behind.

// wireReq is one request as it left, as it was answered, and how long it took.
type wireReq struct {
	name       string
	sent, back int
	took       time.Duration
}

// wireTransport notes every request that leaves: its name (a shape, never a
// value — AGENTS.md, rule 1), its body's bytes and its answer's.
type wireTransport struct {
	base http.RoundTripper

	mu   sync.Mutex
	seen []wireReq
}

func (w *wireTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t0 := time.Now()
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
	seen.back, seen.took = len(back), time.Since(t0)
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

// wireP50s answers, over calls of per requests each, the p50 time of each
// place among a call's requests — in milliseconds — and the requests' names.
func wireP50s(seen []wireReq, per int) (names []string, p50s []float64) {
	if per <= 0 || len(seen) < per {
		return nil, nil
	}
	calls := len(seen) / per
	for i := range per {
		took := make([]time.Duration, calls)
		for c := range calls {
			took[c] = seen[c*per+i].took
		}
		slices.Sort(took)
		names = append(names, seen[i].name)
		p50s = append(p50s, float64(took[calls/2])/float64(time.Millisecond))
	}
	return names, p50s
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

// BenchmarkH1UsagePreread is a write over a concept whose chunks carry a
// vector of the stored width — three requests a write: the bundle's lookup,
// the pre-read and the write — on 3, 100, 300, 1,000, 2,000, 4,000 and 8,000
// chunks, in three shapes of the new chunking against the stored one:
//
//   - stored: the body changes and the chunking is the stored one, no
//     version expected. No node is marked or dropped and no row is sent:
//     the request carries no create lane, since its read found the concept.
//     It carried one — with every row of the stored chunking, which the
//     engine walked under the refused lane — until the lane was left out.
//     Before the step the pre-read answered every chunk's vector and the
//     write sent it back.
//   - expected: the stored chunking under an expected version — the same
//     request, its version guarded: what a write costs once nothing walks
//     the rows.
//   - edit: the common edit — a text in the middle changes and a section
//     comes at the end. Two rows; the rest stays.
//   - moved: every chunk one ordinal on and a new one at the top. A row
//     takes its node by a match inside the request, a scan a row — so it is
//     run at 3, 100, 300 and 1,000 alone.
//
// The bytes are what the three answer and send, a call; the pre-read's own
// answer is named apart, and so is each request's own time: what a write
// spends on the pre-read and on the request itself.
func BenchmarkH1UsagePreread(b *testing.B) {
	ctx := context.Background()
	r, wire := wiredRepo(b, testdb.New(b))
	bun, err := r.UpsertBundle(ctx, "h1-usage", "h1-usage", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	type shape struct {
		name string
		// expected: the write names the version it stands on.
		expected bool
		of       func(take int) []ChunkInput
	}
	for _, n := range []int{3, 100, 300, 1000, 2000, 4000, 8000} {
		path := fmt.Sprintf("notes/c%d", n)
		base := h1Chunks(path, n)
		// The concept and its vectors are made by the first shape that runs,
		// so a `-bench` filter on the sizes spares the rest: the vectors of
		// every size here are minutes on the engine's vector index.
		var res UpsertConceptResult
		at := 0 // the concept's version, as the last write of any shape left it
		ready := false
		setup := func(b *testing.B) {
			b.Helper()
			if ready {
				return
			}
			var err error
			res, err = r.UpsertConceptIf(ctx, concept(bun.ID, path, path), "bench", WriteOptions{Chunks: base})
			if err != nil {
				b.Fatal(err)
			}
			stored, err := r.SetChunkEmbeddings(ctx, res.ID, res.Version, "m", ordsOf(n), unitsOf(n))
			if err != nil || stored != n {
				b.Fatalf("stored %d vectors of %d: %v", stored, n, err)
			}
			at, ready = res.Version, true
		}
		shapes := []shape{
			{"stored", false, func(int) []ChunkInput { return base }},
			{"expected", true, func(int) []ChunkInput { return base }},
			{"edit", false, func(take int) []ChunkInput {
				in := append([]ChunkInput(nil), base...)
				in[n/2].Text = fmt.Sprintf("the text of chunk %d in %s, edited %d", n/2, path, take)
				return append(in, ChunkInput{Ord: n, Heading: path, Text: fmt.Sprintf("the section added in %s, %d", path, take)})
			}},
		}
		if n <= 1000 {
			// One ordinal on for every chunk — down on an odd take, up on an
			// even one — so every call is a full move against the last.
			shapes = append(shapes, shape{textMoved, false, func(take int) []ChunkInput {
				in := make([]ChunkInput, n)
				for i := range in {
					ord := (i + 1) % n
					if take%2 == 1 {
						ord = (i - 1 + n) % n
					}
					in[i] = ChunkInput{Ord: ord, Heading: path, Text: base[i].Text}
				}
				return in
			}})
		}
		for _, sh := range shapes {
			b.Run(fmt.Sprintf("N=%d/%s", n, sh.name), func(b *testing.B) {
				setup(b)
				wire.take()
				take, calls := 0, 0
				p50, p95, _ := h1Time(b, nil, func() error {
					take++
					calls++
					o := WriteOptions{Chunks: sh.of(take)}
					if sh.expected {
						o.ExpectedVersion = at
					}
					out, err := r.UpsertConceptIf(ctx, concept(bun.ID, path, fmt.Sprintf("%s, take %d", path, take)), "bench", o)
					if err == nil {
						at = out.Version
					}
					return err
				})
				seen := wire.take()
				readN, _, readBack, readMost := wireLine(seen, "concept_read")
				_, sent, _, _ := wireLine(seen, "")
				// readBack is all three answers of a write; readMost is the pre-read's own.
				b.Logf("%d chunks with vectors, %s: a write's three requests answer %d bytes (the pre-read's own: %d) and send %d; p50 %.1f ms, p95 %.1f ms (%d requests a write)",
					n, sh.name, readBack/calls, readMost, sent/calls, p50, p95, readN/calls)
				if names, own := wireP50s(seen, readN/calls); len(own) == 3 {
					b.Logf("%d chunks with vectors, %s: each request's own p50 — %s %.1f ms, %s %.1f ms, %s %.1f ms",
						n, sh.name, names[0], own[0], names[1], own[1], names[2], own[2])
				}
			})
		}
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
