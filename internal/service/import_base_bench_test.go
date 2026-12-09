package service

// BenchmarkImportBase is what an import pays to know the way of each of its
// files on a bundle of 1,000 concepts when 100 of the files changed: the two
// reads that answer it, each alone, and the whole run; then the prune's read,
// which asks the base of every concept of the bundle. The server is the test
// suite's, its graph in memory. The figures are in docs/helixdb.md, with
// their day. Run by `-bench` alone: nothing here asserts a time.
import (
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

const (
	// importBaseConcepts is the bundle, and importBaseChanged how many of its
	// files differ at the second import.
	importBaseConcepts = 1000
	importBaseChanged  = 100
	// importBaseSends is the sends a read is timed over, after two that are not.
	importBaseSends = 21
)

// importBaseFiles is the corpus: a concept of a few lines, a file each, no links.
func importBaseFiles() map[string]string {
	files := make(map[string]string, importBaseConcepts)
	for i := range importBaseConcepts {
		files[fmt.Sprintf("notes/n%04d.md", i)] = fmt.Sprintf("---\ntype: Note\ntitle: base-%04d\n---\n\n# Base %d\n\nA line of the account, and another.\n", i, i)
	}
	return files
}

// importBaseChangedFiles is the corpus with its first files rewritten.
func importBaseChangedFiles(files map[string]string) map[string]string {
	out := maps.Clone(files)
	for i := range importBaseChanged {
		out[fmt.Sprintf("notes/n%04d.md", i)] = fmt.Sprintf("---\ntype: Note\ntitle: base-%04d\n---\n\n# Base %d\n\nA line of the account, and another, changed.\n", i, i)
	}
	return out
}

// baseTransport counts the reads and the writes that leave: a write carries
// X-Helix-Await-Durable, a read none.
type baseTransport struct {
	countingTransport
	reads, writes int
}

func (t *baseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("X-Helix-Await-Durable") == "" {
		t.reads++
	} else {
		t.writes++
	}
	return t.countingTransport.RoundTrip(req)
}

func (t *baseTransport) resetAll() {
	t.countingTransport.reset()
	t.reads, t.writes = 0, 0
}

// baseRepo is a repository on the server the client names, every request of it counted.
func baseRepo(b *testing.B, c *helixdb.Client) (*store.Repo, *baseTransport) {
	b.Helper()
	t := &baseTransport{countingTransport: countingTransport{base: http.DefaultTransport}}
	cc, err := helixdb.New(c.URL(), helixdb.WithHTTPClient(&http.Client{Transport: t}))
	if err != nil {
		b.Fatal(err)
	}
	return store.New(cc), t
}

// baseRead is one read sent importBaseSends times: its p50 and p95, the
// requests one send makes, and the bytes of the last one.
type baseRead struct {
	p50, p95                      time.Duration
	requests                      [2]int
	requestBytes, answerBytes     int64
	largestRequest, largestAnswer int64
}

// timeRead sends one read importBaseSends times, after two it does not time.
func timeRead(b *testing.B, tr *baseTransport, run func() error) baseRead {
	b.Helper()
	for range 2 {
		tr.resetAll()
		if err := run(); err != nil {
			b.Fatal(err)
		}
	}
	var out baseRead
	times := make([]time.Duration, importBaseSends)
	for i := range importBaseSends {
		tr.resetAll()
		t0 := time.Now()
		if err := run(); err != nil {
			b.Fatal(err)
		}
		times[i] = time.Since(t0)
		if i == 0 || tr.n < out.requests[0] {
			out.requests[0] = tr.n
		}
		out.requests[1] = max(out.requests[1], tr.n)
		out.requestBytes, out.answerBytes = tr.requestBytes, tr.answerBytes
		out.largestRequest, out.largestAnswer = tr.largestRequest, tr.largestAnswer
	}
	slices.Sort(times)
	out.p50 = times[importBaseSends/2]
	out.p95 = times[(importBaseSends*95+99)/100-1]
	return out
}

func (r baseRead) log(b *testing.B, what string) {
	b.Logf("READ %s: %s / %s; %d to %d requests, %d bytes asked, %d answered",
		what, r.p50.Round(time.Microsecond), r.p95.Round(time.Microsecond), r.requests[0], r.requests[1], r.requestBytes, r.answerBytes)
}

func BenchmarkImportBase(b *testing.B) {
	ctx := b.Context()
	repo, tr := baseRepo(b, testdb.New(b))
	svc := New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	files := importBaseFiles()

	// The first import: every file is stored.
	tr.resetAll()
	t0 := time.Now()
	if _, err := svc.ImportBundle(ctx, "cli", writeFilesB(b, files), "kb", false, false); err != nil {
		b.Fatal(err)
	}
	b.Logf("IMPORT 1,000 new: %s; %d reads, %d writes", time.Since(t0).Round(time.Millisecond), tr.reads, tr.writes)
	bundles, err := svc.ListBundles(ctx)
	if err != nil {
		b.Fatal(err)
	}
	bundleID := bundles[0].ID

	// The two reads of the second import, each alone.
	stored := make(map[string]store.StoredConcept)
	timeRead(b, tr, func() error {
		var err error
		stored, err = repo.StoredHashes(ctx, bundleID)
		return err
	}).log(b, "StoredHashes, 1,000 concepts")
	// The base of the changed files, then of every concept: the prune's read.
	paths := slices.Sorted(maps.Keys(stored))
	ids := make([]int64, 0, importBaseChanged)
	for _, path := range paths[:importBaseChanged] {
		ids = append(ids, stored[path].ID)
	}
	timeRead(b, tr, func() error {
		_, err := repo.ImportBases(ctx, ids)
		return err
	}).log(b, "ImportBases, 100 ids")
	every := make([]int64, 0, len(stored))
	for _, c := range stored {
		every = append(every, c.ID)
	}
	timeRead(b, tr, func() error {
		_, err := repo.ImportBases(ctx, every)
		return err
	}).log(b, "ImportBases, 1,000 ids")

	// The second import: 100 files changed, and what the run leaves.
	changed := importBaseChangedFiles(files)
	tr.resetAll()
	t0 = time.Now()
	stats, err := svc.ImportBundle(ctx, "cli", writeFilesB(b, changed), "kb", false, false)
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("IMPORT 100 of 1,000 changed: %s; %d reads, %d writes; %d updated, %d unchanged, %d kept, %d conflicts",
		time.Since(t0).Round(time.Millisecond), tr.reads, tr.writes, stats.Updated, stats.Unchanged, stats.Kept, stats.Conflicts)

	// The prune's read: the directory no longer holds the first 100 paths.
	timeRead(b, tr, func() error {
		missing, native, total, err := repo.MissingConcepts(ctx, bundleID, paths[importBaseChanged:])
		if err != nil {
			return err
		}
		if len(missing) != importBaseChanged || len(native) != 0 || total != importBaseConcepts {
			return fmt.Errorf("prune: %d missing, %d native, %d total", len(missing), len(native), total)
		}
		return nil
	}).log(b, "MissingConcepts, 900 paths kept")
}
