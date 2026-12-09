package store

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// newRepo gives the test a repository on an empty graph with every index of
// the schema built — the test's alone (internal/testdb).
// goneID is the id of a node that is not there: beyond any id the engine gives a test
// binary. Ids grow from one counter across a run, so a small number is met sooner or
// later — one test's second concept was 9999 once.
const goneID = int64(1) << 40

func newRepo(t *testing.T) *Repo {
	t.Helper()
	return New(testdb.New(t))
}

// mustSend builds and sends a write batch, and fails the test on anything
// but an answer.
func mustSend(t *testing.T, r *Repo, w *writeBatch) *Answer {
	t.Helper()
	ans, err := r.Send(t.Context(), w)
	require.NoError(t, err)
	return ans
}

// countNodes is how many nodes of the label the graph holds.
func countNodes(ctx context.Context, t *testing.T, r *Repo, label string) int64 {
	t.Helper()
	res, err := r.client.Cypher(ctx, "count_nodes", "MATCH (n:"+label+") RETURN count(n) AS n", nil)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	n, ok := res.Rows[0][0].(json.Number)
	require.True(t, ok, "%T came back, not a number", res.Rows[0][0])
	out, err := n.Int64()
	require.NoError(t, err)
	return out
}

// countEdges is how many edges of the type the graph holds.
func countEdges(ctx context.Context, t *testing.T, r *Repo, edge string) int64 {
	t.Helper()
	res, err := r.client.Cypher(ctx, "count_edges", "MATCH ()-[r:"+edge+"]->() RETURN count(r) AS n", nil)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	n, ok := res.Rows[0][0].(json.Number)
	require.True(t, ok, "%T came back, not a number", res.Rows[0][0])
	out, err := n.Int64()
	require.NoError(t, err)
	return out
}

// seedBundle stores a Bundle node the way a write does — a uuid, its slug,
// the server's clock — and gives the Bundle. It is a test's stand-in for the
// bundles family, not a way into the store.
func seedBundle(t *testing.T, r *Repo, slug string) *Bundle {
	t.Helper()
	b := &Bundle{ID: newUUID(), Slug: slug, Title: slug, OKFVersion: "0.3", Settings: json.RawMessage(`{}`)}
	w := newWrite("seed_bundle")
	w.Bind("b", helix.G().AddN(helixdb.LabelBundle, helix.Props{
		helix.Prop("id", w.Str("_id", b.ID)), helix.Prop("slug", w.Str("_slug", b.Slug)),
		helix.Prop("title", w.Str("_title", b.Title)), helix.Prop("description", helix.ExprVal("")),
		helix.Prop("okf_version", w.Str("_okf", b.OKFVersion)), helix.Prop("settings", helix.ExprVal("{}")),
		helix.Prop("created_at", helix.ExprTimestamp()), helix.Prop("updated_at", helix.ExprTimestamp()),
	}))
	w.Project("made", "b", "created_at", "updated_at")
	ans := mustSend(t, r, w)
	made, found, err := ans.Row("made")
	require.NoError(t, err)
	require.True(t, found)
	b.CreatedAt, b.UpdatedAt = made.Time("created_at"), made.Time("updated_at")
	require.NoError(t, made.Err())
	return b
}

// seedTask stores a Concept node of type Task with its key, bundle and
// bundle_id, at version 1 — what a lease sits on.
func seedTask(t *testing.T, r *Repo, b *Bundle, path string) (id int64, key string) {
	t.Helper()
	key = b.Slug + "/" + path
	w := newWrite("seed_task")
	w.Bind("c", helix.G().AddN(helixdb.LabelConcept, helix.Props{
		helix.Prop(conceptKeyProp, w.Str("_key", key)), helix.Prop("bundle", w.Str("_bundle", b.Slug)),
		helix.Prop("bundle_id", w.Str("_bundle_id", b.ID)), helix.Prop("path", w.Str("_path", path)),
		helix.Prop("type", helix.ExprVal(okf.TaskType)), helix.Prop("status", helix.ExprVal(okf.TaskOpen)),
		helix.Prop(extraVersion, helix.ExprVal(int64(1))),
		// A task's rank, as a concept write gives a new one its own: the
		// instant of its creation — creation order, which is the
		// path order where the seeds are made in it.
		helix.Prop("rank", now()),
	}))
	ans := mustSend(t, r, w)
	id, ok := ans.ID("c")
	require.True(t, ok)
	return id, key
}

// lease puts a lease on a task node the way a claim does: the four
// properties, until ms from the server's now.
func lease(t *testing.T, r *Repo, task int64, token string, ms int64) {
	t.Helper()
	w := newWrite("seed_lease")
	w.Bind("c", ByID(w.I64s("_ids", []int64{task})))
	w.Set("s", "c", "c", helix.Props{
		helix.Prop(leaseToken, w.Str("_token", token)), helix.Prop(leaseHolder, helix.ExprVal(claimantHolder)),
		helix.Prop(leaseClaimedAt, helix.ExprTimestamp()),
		helix.Prop(leaseUntil, helix.ExprTimestamp().Add(helix.ExprVal(ms))),
	})
	mustSend(t, r, w)
}
