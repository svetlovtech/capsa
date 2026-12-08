package service

// BenchmarkVectorsSidecar is the sidecar's two ends on 1,000 vectors of the
// shipped width (store.VectorDim), with the fake provider: the export's
// page — its time and the bytes of its answer — and the file; the import's
// sequence — its requests' bytes, the largest, their count, the time end to
// end — against the indexer's pass on the same chunks, for the order of
// magnitude only (a real provider is not this benchmark's to time). The
// figures it gave are in docs/helixdb.md, with their day. Run by `-bench`
// alone: nothing here asserts a time.
import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The sidecar's corpus: concepts of sections long enough to be a chunk
// each (okf.ChunkBody packs small sections up to its minimum), so that the
// bundle is sidecarBenchChunks vectors.
const (
	sidecarBenchSections = 20
	sidecarBenchConcepts = 50
	sidecarBenchChunks   = sidecarBenchSections * sidecarBenchConcepts
)

// sidecarBenchFiles is the corpus: a concept of twenty sections of its own.
func sidecarBenchFiles() map[string]string {
	files := make(map[string]string, sidecarBenchConcepts)
	for i := range sidecarBenchConcepts {
		var b strings.Builder
		fmt.Fprintf(&b, "---\ntype: Note\ntitle: sidecar-%03d\n---\n\n", i)
		for k := range sidecarBenchSections {
			fmt.Fprintf(&b, "## Section %d\n\n", k)
			for j := range 10 {
				fmt.Fprintf(&b, "The note %d keeps its own account of the matter in section %d, line %d of it, so that the section is long enough to stand as one chunk of its own.\n\n", i, k, j)
			}
		}
		files[fmt.Sprintf("notes/n%03d.md", i)] = b.String()
	}
	return files
}

// countingTransport counts what crosses to the server — the bodies of
// the requests and of their answers — and keeps the largest of each.
type countingTransport struct {
	base                          http.RoundTripper
	n                             int
	requestBytes, answerBytes     int64
	largestRequest, largestAnswer int64
}

func (t *countingTransport) reset() {
	t.n, t.requestBytes, t.answerBytes, t.largestRequest, t.largestAnswer = 0, 0, 0, 0, 0
}

func (t *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.n++
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		t.requestBytes += int64(len(body))
		t.largestRequest = max(t.largestRequest, int64(len(body)))
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	answer, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	t.answerBytes += int64(len(answer))
	t.largestAnswer = max(t.largestAnswer, int64(len(answer)))
	resp.Body = io.NopCloser(bytes.NewReader(answer))
	return resp, nil
}

// countedRepo is a repository on the server the client names, every request
// of it counted.
func countedRepo(b *testing.B, c *helixdb.Client) (*store.Repo, *countingTransport) {
	b.Helper()
	t := &countingTransport{base: http.DefaultTransport}
	cc, err := helixdb.New(c.URL(), helixdb.WithHTTPClient(&http.Client{Transport: t}))
	if err != nil {
		b.Fatal(err)
	}
	return store.New(cc), t
}

// indexedWhole runs the indexer's passes over a bundle until nothing is left.
func indexedWhole(b *testing.B, ctx context.Context, s *Service, slug string) {
	b.Helper()
	for {
		step, err := s.IndexPass(ctx, 128)
		if err != nil {
			b.Fatal(err)
		}
		if step.Embedded == 0 {
			return
		}
	}
}

func BenchmarkVectorsSidecar(b *testing.B) {
	ctx := b.Context()
	files := sidecarBenchFiles()
	svc := func(r *store.Repo, p embed.Provider) *Service {
		return New(r, p, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	}
	kib := func(n int64) float64 { return float64(n) / 1024 }

	// The source: the bundle indexed once, then exported with its vectors.
	srcRepo, src := countedRepo(b, testdb.New(b))
	source := svc(srcRepo, embed.NewFake(store.VectorDim))
	if _, err := source.ImportBundle(ctx, "agent", writeFilesB(b, files), "kb", false, false); err != nil {
		b.Fatal(err)
	}
	t0 := time.Now()
	indexedWhole(b, ctx, source, "kb")
	b.Logf("the source's index: %s", time.Since(t0).Round(time.Millisecond))
	dir := filepath.Join(b.TempDir(), "out")
	src.reset()
	t0 = time.Now()
	written, err := source.ExportVectors(ctx, "kb", dir)
	if err != nil {
		b.Fatal(err)
	}
	exported := time.Since(t0)
	info, err := os.Stat(filepath.Join(dir, VectorsFile))
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("EXPORT %d vectors: %s; %d requests, %.0f KiB of answers, the largest %.0f KiB; the file %.0f KiB (%.1f KiB a vector)",
		written, exported.Round(time.Millisecond), src.n, kib(src.answerBytes), kib(src.largestAnswer), kib(info.Size()), float64(info.Size())/1024/float64(written))

	// The other end: the same files imported, pending, then the sidecar.
	dstRepo, dst := countedRepo(b, testdb.Another(b))
	target := svc(dstRepo, embed.NewFake(store.VectorDim))
	if _, err := target.ImportBundle(ctx, "agent", writeFilesB(b, files), "kb", false, false); err != nil {
		b.Fatal(err)
	}
	dst.reset()
	t0 = time.Now()
	v, err := target.ImportVectors(ctx, "kb", dir)
	if err != nil {
		b.Fatal(err)
	}
	imported := time.Since(t0)
	b.Logf("IMPORT %d taken, %d kept, %d stale, %d refused: %s; %d requests, %.0f KiB requested, the largest %.0f KiB, %.0f KiB answered",
		v.Taken, v.Kept, v.Stale, v.Refused, imported.Round(time.Millisecond), dst.n, kib(dst.requestBytes), kib(dst.largestRequest), kib(dst.answerBytes))
	bundles, err := target.ListBundles(ctx)
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("after the sidecar: %d pending; a pass embeds %d", bundles[0].Pending, mustStep(b, ctx, target).Embedded)

	// The indexer's pass on the same chunks: the order of magnitude only.
	thirdRepo, third := countedRepo(b, testdb.Another(b))
	plain := svc(thirdRepo, embed.NewFake(store.VectorDim))
	if _, err := plain.ImportBundle(ctx, "agent", writeFilesB(b, files), "kb", false, false); err != nil {
		b.Fatal(err)
	}
	third.reset()
	t0 = time.Now()
	indexedWhole(b, ctx, plain, "kb")
	b.Logf("INDEX %s; %d requests, %.0f KiB requested, the largest %.0f KiB", time.Since(t0).Round(time.Millisecond), third.n, kib(third.requestBytes), kib(third.largestRequest))
}

// writeFilesB is writeFiles for a benchmark.
func writeFilesB(b *testing.B, files map[string]string) string {
	b.Helper()
	root := b.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

func mustStep(b *testing.B, ctx context.Context, s *Service) IndexResult {
	b.Helper()
	step, err := s.IndexPass(ctx, 128)
	if err != nil {
		b.Fatal(err)
	}
	return step
}
