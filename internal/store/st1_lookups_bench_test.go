package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// BenchmarkST1Lookups is the audit of the store's exact lookups — a read by
// a full key (docs/helixdb.md, "The exact lookups") — each with its p50 and
// p95 over 200 sends, as the Repo sends it: the statement is the product's
// own, never a probe's. Two stages on one server: `corpus`, then `beside` —
// the same lookups after a synthetic label of 20,000 rows is written next
// to the graph (2,000 rows a request, no index on it). A lookup whose
// latency grows with an unrelated label's size is a scan. A benchmark is
// not a test: nothing here asserts a time.
//
// The stand is testdb's own server — empty, every index built — with a
// stand of the corpus' size written by the store's own write (898 concepts
// of 6 chunks), unless ST1_HELIX_URL names a server: then the lookups run
// over that server's graph as it is, and ST1_BUNDLE is the slug of the
// bundle the product imported. Either way the token, the user, the session,
// the task and the versions are the benchmark's own, in a bundle of its own
// (st1-bench), which it leaves behind. ST1_PID, the server's pid, adds the
// server's resident set (VmRSS) at idle and after the sends.
//
//	go test ./internal/store/ -run '^$' -bench ST1Lookups -benchtime 200x -v
func BenchmarkST1Lookups(b *testing.B) {
	ctx := context.Background()
	var r *Repo
	if raw := os.Getenv("ST1_HELIX_URL"); raw != "" {
		c, err := helixdb.New(raw)
		if err != nil {
			b.Fatal(err)
		}
		r = New(c)
	} else {
		r = New(testdb.New(b))
	}
	st1RSS(b, "the stand before the benchmark's own writes")
	bun, err := r.UpsertBundle(ctx, "st1-bench", "st1-bench", "", "0.3", json.RawMessage(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	seedSlug := os.Getenv("ST1_BUNDLE")
	if seedSlug == "" {
		seedSlug = "st1-seed"
		if _, err := r.UpsertBundle(ctx, seedSlug, seedSlug, "", "0.3", json.RawMessage(`{}`)); err != nil {
			b.Fatal(err)
		}
	}
	seed, err := r.GetBundle(ctx, seedSlug)
	if err != nil {
		b.Fatal(err)
	}
	if os.Getenv("ST1_BUNDLE") == "" {
		// A stand of the corpus' size, by the store's own write.
		for i := range st1Concepts {
			if _, err := h1WriteChunks(ctx, r, seed.ID, fmt.Sprintf("notes/%04d", i), 6, i); err != nil {
				b.Fatal(err)
			}
		}
	}
	page, err := r.ListConceptsPage(ctx, seedSlug, "", "", 1, false)
	if err != nil || len(page) == 0 {
		b.Fatalf("the stand's first concept: %d rows, %v", len(page), err)
	}
	path := page[0].Path

	// The benchmark's own objects, in its bundle.
	const hash = "0000000000000000000000000000000000000000000000000000000000000001"
	tok, err := r.CreateToken(ctx, "st1-bench", hash, "st1", []string{ScopeRead}, nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	user, err := r.CreateUser(ctx, "st1-bench", "held, never read", nil)
	if err != nil {
		b.Fatal(err)
	}
	const sessionHash = "0000000000000000000000000000000000000000000000000000000000000002"
	if _, err := r.CreateSession(ctx, user.ID, sessionHash, time.Hour, nil); err != nil {
		b.Fatal(err)
	}
	// Three writes make versions 1 and 2 of one concept.
	for i := range 3 {
		if _, err := r.UpsertConcept(ctx, concept(bun.ID, "notes/versioned", fmt.Sprintf("the body, write %d", i)), "bench"); err != nil {
			b.Fatal(err)
		}
	}
	versioned, err := r.GetConcept(ctx, bun.ID, "notes/versioned")
	if err != nil {
		b.Fatal(err)
	}
	// A task under a lease, as a claim leaves it.
	w := newWrite("seed_task")
	w.Bind("c", helix.G().AddN(helixdb.LabelConcept, helix.Props{
		helix.Prop(conceptKeyProp, w.Str("_key", bun.Slug+"/tasks/0001")), helix.Prop("bundle", w.Str("_bundle", bun.Slug)),
		helix.Prop("bundle_id", w.Str("_bundle_id", bun.ID)), helix.Prop("path", w.Str("_path", "tasks/0001")),
		helix.Prop("type", helix.ExprVal(okf.TaskType)), helix.Prop("status", w.Str("_status", okf.TaskInProgress)),
		helix.Prop(extraVersion, helix.ExprVal(int64(1))), helix.Prop("content", helix.ExprVal("---\ntype: Task\n---\n")),
	}))
	w.Set("s", "c", "c", helix.Props{
		helix.Prop(leaseToken, w.Str("_token", tok.ID)), helix.Prop(leaseHolder, helix.ExprVal(claimantHolder)),
		helix.Prop(leaseClaimedAt, helix.ExprTimestamp()),
		helix.Prop(leaseUntil, helix.ExprTimestamp().Add(helix.ExprVal(int64(3_600_000)))),
	})
	if _, err := r.Send(ctx, w); err != nil {
		b.Fatal(err)
	}
	task, err := r.GetConcept(ctx, bun.ID, "tasks/0001")
	if err != nil {
		b.Fatal(err)
	}
	chunks, err := r.Rows(ctx, NewPage(helixdb.LabelChunk).Limit(1).Props("$id"))
	if err != nil || len(chunks) == 0 {
		b.Fatalf("a chunk's id: %d rows, %v", len(chunks), err)
	}
	chunkID := chunks[0].ID()

	lookups := []struct {
		name string
		call func() error
	}{
		{"concept-by-key", func() error {
			_, err := r.GetConcept(ctx, seed.ID, path)
			return err
		}},
		{"concept-preread", func() error {
			_, err := r.readConceptOf(ctx, seedSlug+"/"+path)
			return err
		}},
		{"bundle-by-slug", func() error {
			_, err := r.GetBundle(ctx, seedSlug)
			return err
		}},
		{"chunk-by-id", func() error {
			_, _, err := r.OneByID(ctx, chunkID, chunkOrdProp, chunkHeadingProp, chunkTextProp)
			return err
		}},
		{"version-by-number", func() error {
			_, err := r.GetVersion(ctx, versioned.ID, 2)
			return err
		}},
		{"lease-of-a-task", func() error {
			_, _, err := r.GetTaskLease(ctx, task.ID)
			return err
		}},
		{"token-by-hash", func() error {
			_, err := r.GetTokenByHash(ctx, hash)
			return err
		}},
		{"token-by-id", func() error {
			_, err := r.GetToken(ctx, tok.ID)
			return err
		}},
		{"session-by-hash", func() error {
			_, err := r.GetSession(ctx, sessionHash)
			return err
		}},
		{"user-by-login", func() error {
			_, err := r.GetUserByLogin(ctx, "st1-bench")
			return err
		}},
	}
	// Every lookup answers a row before anything is timed: a lookup that
	// finds nothing measures an empty answer.
	for _, l := range lookups {
		if err := l.call(); err != nil {
			b.Fatalf("%s: %v", l.name, err)
		}
	}
	stage := func(name string) {
		st1RSS(b, name+": idle, before the sends")
		for _, l := range lookups {
			b.Run(name+"/"+l.name, func(b *testing.B) {
				took := make([]time.Duration, 0, b.N)
				for range b.N {
					t0 := time.Now()
					err := l.call()
					took = append(took, time.Since(t0))
					if err != nil {
						b.Fatal(err)
					}
				}
				slices.Sort(took)
				at := func(p float64) float64 {
					return float64(took[int(math.Round(p*float64(len(took)-1)))].Microseconds()) / 1000
				}
				b.ReportMetric(at(0.50), "p50-ms")
				b.ReportMetric(at(0.95), "p95-ms")
			})
		}
	}
	stage("corpus")
	st1RSS(b, "corpus: after the sends")
	if os.Getenv("ST1_NO_SYNTHETIC") == "" {
		for at := 0; at < st1SyntheticRows; at += st1SyntheticBatch {
			w := newWrite("seed_synthetic")
			for i := range st1SyntheticBatch {
				w.Bind(fmt.Sprintf("n%d", i), helix.G().AddN(st1SyntheticLabel, helix.Props{
					helix.Prop(auditSeqProp, helix.ExprVal(int64(at+i))), helix.Prop("note", helix.ExprVal("neither read nor indexed")),
				}))
			}
			if _, err := r.Send(ctx, w); err != nil {
				b.Fatal(err)
			}
		}
		b.Logf("beside: %d rows of the label %s, no index on it", st1SyntheticRows, st1SyntheticLabel)
	}
	stage("beside")
	st1RSS(b, "beside: after the sends")
}

const (
	// st1Concepts and the six chunks of each are the benchmark corpus'
	// shape: 898 concepts, 5,758 chunks.
	st1Concepts = 898
	// st1SyntheticLabel is no label of the graph's.
	st1SyntheticLabel = "Synthetic"
	// st1SyntheticRows is the label's size; a request carries
	// st1SyntheticBatch of them.
	st1SyntheticRows  = 20_000
	st1SyntheticBatch = 2_000
)

// st1RSS logs the server's resident set, when ST1_PID names the server.
func st1RSS(b *testing.B, at string) {
	b.Helper()
	pid := os.Getenv("ST1_PID")
	if pid == "" {
		return
	}
	raw, err := os.ReadFile("/proc/" + pid + "/status")
	if err != nil {
		b.Logf("%s: VmRSS not read: %v", at, err)
		return
	}
	for line := range strings.Lines(string(raw)) {
		if strings.HasPrefix(line, "VmRSS:") {
			b.Logf("%s: %s", at, strings.TrimSpace(line))
			return
		}
	}
}
