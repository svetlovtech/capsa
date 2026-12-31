package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Requests a call. One tool call is several requests of the store, and every awaited write among
// them costs one flush interval of the write-ahead log — 100 ms at the server's default. On
// PostgreSQL the requests are the store's methods, and the pin here is the sequence of the method
// calls one call of the service makes: a recording store names each, one line a call, and holds
// the list — a call more fails here.

// callRecorder is a store that records the reads and writes a call makes, in order. Every method
// the recorder does not name goes through to the store it wraps unrecorded.
type callRecorder struct {
	store.Store

	mu    sync.Mutex
	calls []string
}

func (r *callRecorder) record(name string) {
	r.mu.Lock()
	r.calls = append(r.calls, name)
	r.mu.Unlock()
}

func (r *callRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

func (r *callRecorder) GetBundle(ctx context.Context, slug string) (*store.Bundle, error) {
	r.record("GetBundle")
	return r.Store.GetBundle(ctx, slug)
}

func (r *callRecorder) GetConcept(ctx context.Context, bundleID, path string) (*store.Concept, error) {
	r.record("GetConcept")
	return r.Store.GetConcept(ctx, bundleID, path)
}

func (r *callRecorder) GetConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	r.record("GetConceptOf")
	return r.Store.GetConceptOf(ctx, b, path)
}

func (r *callRecorder) StoredConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	r.record("StoredConceptOf")
	return r.Store.StoredConceptOf(ctx, b, path)
}

func (r *callRecorder) UpsertConceptIn(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions) (store.UpsertConceptResult, error) { //nolint:gocritic // the store's signature
	r.record("UpsertConceptIn")
	return r.Store.UpsertConceptIn(ctx, c, b, actor, o)
}

func (r *callRecorder) RelinkBundle(ctx context.Context, slug, path string, linksOf func(store.RelinkSource) ([]store.LinkInput, error), opts ...store.SendOption) (int, error) {
	r.record("RelinkBundle")
	return r.Store.RelinkBundle(ctx, slug, path, linksOf, opts...)
}

func (r *callRecorder) ListNeighbors(ctx context.Context, conceptID int64) ([]store.Neighbor, error) {
	r.record("ListNeighbors")
	return r.Store.ListNeighbors(ctx, conceptID)
}

func (r *callRecorder) ListDependsOn(ctx context.Context, conceptIDs []int64) ([]store.DependencyEdge, error) {
	r.record("ListDependsOn")
	return r.Store.ListDependsOn(ctx, conceptIDs)
}

func (r *callRecorder) ClaimNextReadyTaskIn(ctx context.Context, b *store.Bundle, prefix, account, tokenID string, who store.Claimant, lease time.Duration, opts ...store.SendOption) (store.ClaimedTaskRow, bool, error) {
	r.record("ClaimNextReadyTaskIn")
	return r.Store.ClaimNextReadyTaskIn(ctx, b, prefix, account, tokenID, who, lease, opts...)
}

func (r *callRecorder) CountReadyTasksIn(ctx context.Context, b *store.Bundle, prefix, account string) (int, error) {
	r.record("CountReadyTasksIn")
	return r.Store.CountReadyTasksIn(ctx, b, prefix, account)
}

// lines is the list as the test words a mismatch: one a call.
func lines(names []string) string {
	var b strings.Builder
	for _, n := range names {
		b.WriteString("\n\t\t" + n + ",")
	}
	return b.String()
}

// The three heaviest calls, as the service makes them on the store.
func TestRequestsPerCall(t *testing.T) {
	svc, repo, _ := faultService(t)
	rec := &callRecorder{Store: repo}
	svc = New(rec, nil, svc.logger, svc.cfg)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Path: "tasks/one", Title: "one"})
	require.NoError(t, err)

	t.Run("task_create", func(t *testing.T) {
		rec.take()
		_, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "two"})
		require.NoError(t, err)
		got := rec.take()
		t.Logf("task_create: %d calls%s", len(got), lines(got))
		require.Equal(t, []string{
			"GetBundle",       // bundleForNewTask resolves the bundle
			"StoredConceptOf", // pathIsFree: the path is free — nothing stands under it, live or in the trash
			"UpsertConceptIn", // the task stored, its task.create row the write's last entry
			"RelinkBundle",    // a created path is linked into: nothing links to a fresh task here
			"ListNeighbors",   // the view
		}, got)
	})

	t.Run("memory_store of a new concept", func(t *testing.T) {
		rec.take()
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/n1", "---\ntype: Note\n---\nA note.")
		require.NoError(t, err)
		got := rec.take()
		t.Logf("memory_store: %d calls%s", len(got), lines(got))
		require.Equal(t, []string{
			"GetBundle",       // bundleForWrite: the bundle exists, the token may write it
			"StoredConceptOf", // the pre-read, one request: the path is missing, in the trash or live
			"UpsertConceptIn", // the concept, its chunks and its concept.put row, one write
			"RelinkBundle",    // the created path is linked into
			"ListNeighbors",   // the view
		}, got)
	})

	t.Run("task_claim next", func(t *testing.T) {
		rec.take()
		claimed, err := svc.ClaimNextTask(t.Context(), writer, "kb", "", "")
		require.NoError(t, err)
		require.NotNil(t, claimed)
		got := rec.take()
		t.Logf("task_claim: %d calls%s", len(got), lines(got))
		require.Equal(t, []string{
			"GetBundle",            // bundleForTaskWrite resolves the bundle
			"ClaimNextReadyTaskIn", // the guarded claim, ready filtered in its own statement
			"GetConceptOf",         // claimed reads the task: still claimable
			"UpsertConceptIn",      // status in_progress as a version, its task.claim row
			"ListNeighbors",        // the view
			"CountReadyTasksIn",    // how many are ready after it: a read of its own, the lease live
		}, got)
	})
}
