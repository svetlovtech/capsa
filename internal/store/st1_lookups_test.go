package store

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The exact lookups of the store — a read by a full key — are index hits on
// the pinned image (docs/helixdb.md, "The exact lookups"). The engine says
// so itself: `/v2/diagnostics` names, in `queries.missing_indexes`, a
// filter that scans without an index behind it, and
// `queries.unbounded_scans` a read of a whole label. On a server of its
// own every lookup is sent as the Repo sends it — the statement is the
// product's own — and the two checks are read right after it: a line about
// a label of the graph fails the test with the engine's own words. The
// control is the shape the store had before H1f — an equality on `$id`
// laid over the label's rows — which the same server names.

// exactStand is what the lookups are sent against.
type exactStand struct {
	bundle  *Bundle
	board   *leaseBoard
	free    int64 // a concept without chunks
	chunkID int64
	versioned,
	skill int64
	token       *Token
	sessionHash string
}

// newExactStand stores, in the bundle b, what the lookups are sent against —
// by the store's own writes.
func newExactStand(t *testing.T, r *Repo, b *Bundle) *exactStand {
	t.Helper()
	ctx := t.Context()
	s := &exactStand{bundle: b, board: newLeaseBoard(t, r)}
	s.free = seedTyped(t, r, b, "notes/free", typePlaybook, okf.StatusStable)
	if _, err := h1WriteChunks(ctx, r, b.ID, "notes/chunked", 3, 0); err != nil {
		t.Fatal(err)
	}
	// Three writes: two versions stand under the concept.
	for i := range 3 {
		if _, err := r.UpsertConcept(ctx, concept(b.ID, "notes/versioned", fmt.Sprintf("the body, write %d", i)), actorAgent); err != nil {
			t.Fatal(err)
		}
	}
	versioned, err := r.GetConcept(ctx, b.ID, "notes/versioned")
	if err != nil {
		t.Fatal(err)
	}
	s.versioned = versioned.ID
	res, err := r.PutSkillWithFiles(ctx, skill(b.ID, "skills/triage", "the triage skill"), actorAgent, fileSet(pathAMD, pathBMD), WriteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s.skill = res.ID
	chunks, err := r.Rows(ctx, NewPage(helixdb.LabelChunk).Limit(1).Props("$id"))
	if err != nil || len(chunks) == 0 {
		t.Fatalf("a chunk's id: %d rows, %v", len(chunks), err)
	}
	s.chunkID = chunks[0].ID()
	const hash = "0000000000000000000000000000000000000000000000000000000000000001"
	s.token, err = r.CreateToken(ctx, "exact", hash, "ex", []string{ScopeRead}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	user, err := r.CreateUser(ctx, "exact", "held, never read", nil)
	if err != nil {
		t.Fatal(err)
	}
	s.sessionHash = "0000000000000000000000000000000000000000000000000000000000000002"
	if _, err := r.CreateSession(ctx, user.ID, s.sessionHash, time.Hour, nil); err != nil {
		t.Fatal(err)
	}
	return s
}

// exactLookup is one read of the store by a full key, as the Repo sends it.
type exactLookup struct {
	name string
	call func(ctx context.Context, r *Repo, s *exactStand) error
}

// exactLookups lists them.
func exactLookups() []exactLookup {
	const hash = "0000000000000000000000000000000000000000000000000000000000000001"
	return []exactLookup{
		{"a bundle by its slug", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, err := r.GetBundle(ctx, s.bundle.Slug)
			return err
		}},
		{"a concept by its bundle and path", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, err := r.GetConcept(ctx, s.bundle.ID, "notes/free")
			return err
		}},
		{"a write's pre-read by the key", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, err := r.readConceptOf(ctx, s.bundle.Slug+"/notes/chunked")
			return err
		}},
		{"a concept by its id", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, _, err := r.OneByID(ctx, s.free, "path", extraVersion)
			return err
		}},
		{"a chunk by its id", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, _, err := r.OneByID(ctx, s.chunkID, chunkOrdProp, chunkHeadingProp)
			return err
		}},
		{"a version by its number", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, err := r.GetVersion(ctx, s.versioned, 1)
			return err
		}},
		{"the lease of a task", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, _, err := r.GetTaskLease(ctx, s.board.live)
			return err
		}},
		{"a token by its hash", func(ctx context.Context, r *Repo, _ *exactStand) error {
			_, err := r.GetTokenByHash(ctx, hash)
			return err
		}},
		{"a token by its id", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, err := r.GetToken(ctx, s.token.ID)
			return err
		}},
		{"a token by its name", func(ctx context.Context, r *Repo, _ *exactStand) error {
			_, err := r.GetTokenByName(ctx, "exact")
			return err
		}},
		{"a user by the login", func(ctx context.Context, r *Repo, _ *exactStand) error {
			_, err := r.GetUserByLogin(ctx, "exact")
			return err
		}},
		{"a session by its hash", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, err := r.GetSession(ctx, s.sessionHash)
			return err
		}},
		{"a skill's file by its path", func(ctx context.Context, r *Repo, s *exactStand) error {
			_, err := r.GetSkillFile(ctx, s.skill, pathAMD)
			return err
		}},
	}
}

func TestExactLookupsAreIndexHits(t *testing.T) {
	ctx := t.Context()
	c := testdb.Another(t)
	r := New(c)
	s := newExactStand(t, r, seedBundle(t, r, "exact"))
	assert.Empty(t, engineNames(ctx, t, c, helixdb.Labels...), "the stand's own writes named a scan")

	for _, l := range exactLookups() {
		t.Run(l.name, func(t *testing.T) {
			require.NoError(t, l.call(ctx, r, s))
			named := engineNames(ctx, t, c, helixdb.Labels...)
			assert.Empty(t, named, "the engine names a filter without an index behind this lookup")
		})
	}

	t.Run("the control", func(t *testing.T) {
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("$id", s.free).Props("path"))
		require.NoError(t, err)
		require.Len(t, rows, 1)
		named := engineNames(ctx, t, c, "Concept.$id")
		assert.Len(t, named, 1, "an equality on $id over the label's rows is named — H1f's shape")
	})
}

// st1Bound is what an exact lookup may cost at the median on a stand of the
// corpus' size. Measured 2026-12-06 on v0.0.21: 0.5–3.3 ms p50 over 200
// sends on the benchmark corpus as the product imported it; the bound is
// six times the slowest of them, so a host shared with other work does not
// break it. A walk of a label is another order: 4.5 s a label-wide page
// over 20,000 chunks (H1e, docs/helixdb.md).
const st1Bound = 20 * time.Millisecond

// TestExactLookupLatency is the second pin: with the server of the pinned
// image — HELIX_BIN names it; without it the test skips and says so, the
// bound being that image's — the p50 of each exact lookup stays under
// st1Bound on a stand of the corpus' size (898 concepts of six chunks, by
// the store's own write). A statement that changes from an index hit to a
// walk of a label of this size grows past it.
func TestExactLookupLatency(t *testing.T) {
	if os.Getenv("HELIX_BIN") == "" {
		t.Skip("set HELIX_BIN to the server of the pinned image: the bound is that image's")
	}
	ctx := t.Context()
	r := New(testdb.New(t))
	b := seedBundle(t, r, "st1-latency")
	for i := range st1Concepts {
		if _, err := h1WriteChunks(ctx, r, b.ID, fmt.Sprintf("notes/%04d", i), 6, i); err != nil {
			t.Fatal(err)
		}
	}
	s := newExactStand(t, r, b)
	for _, l := range exactLookups() {
		t.Run(l.name, func(t *testing.T) {
			took := make([]time.Duration, 0, 51)
			for range 51 {
				t0 := time.Now()
				if err := l.call(ctx, r, s); err != nil {
					t.Fatal(err)
				}
				took = append(took, time.Since(t0))
			}
			slices.Sort(took)
			if p50 := took[len(took)/2]; p50 > st1Bound {
				t.Errorf("p50 %s is past the bound of %s: this lookup walks where it found an index", p50, st1Bound)
			}
		})
	}
}
