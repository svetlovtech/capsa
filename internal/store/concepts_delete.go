package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// DeleteConceptsNotIn removes the concepts of the bundle whose path is not
// among paths — the import's prune, which takes back only what an import
// gave (pruneCandidates). A concept a LIVE lease sits on is kept,
// whoever holds it; a lease that ran out does not keep it. With an audit
// row, each deleted concept gets one (the action, the bundle, its path and
// the version it had) in the request that deleted it: a deleted concept is
// never without its row. Only the named bundle's concepts are touched,
// whatever their path; an unknown bundle has none to delete. An entry of a
// task's journal is left: nothing takes it but its task's delete — and a
// task's delete takes each of its entries whole, with a row of its own.
//
// Not one transaction: one read names the candidates and, in one read more,
// the entries behind each of them, then one request deletes each — under
// the version the read saw, and the lease judged inside the request on the
// server's clock. A concept rewritten meanwhile is left alone: the rule
// keeps what another's write touched, and the prune does not ask which way
// wrote it. All but the last request are unawaited: the last awaited one
// makes them durable (doc.go, "A sequence of requests"). gone counts what
// this call deleted — the candidates alone, an entry with its task — kept
// what stands: held by a live lease, or another's write moved it since the
// read.
func (r *Repo) DeleteConceptsNotIn(ctx context.Context, bundleID string, paths []string, audit *AuditRow) (gone, kept int64, err error) {
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, opErr(pruneOp, err)
	}
	candidates, _, _, err := pruneCandidates(ctx, r, bundleID, paths)
	if err != nil {
		return 0, 0, err
	}
	entries, err := r.entriesBehind(ctx, candidates, bundleID)
	if err != nil {
		return 0, 0, err
	}
	b := &Bundle{ID: bundleID, Slug: slug}
	for i, c := range candidates {
		// All but the last request are unawaited: the last awaited one
		// makes them durable.
		deleted, stood, err := r.pruneOne(ctx, b, c, entries[c.id], audit, i == len(candidates)-1)
		if err != nil {
			return gone, kept, err
		}
		gone, kept = gone+deleted, kept+stood
	}
	return gone, kept, nil
}

// MissingConcepts is what a prune would do, read before anything is
// written: missing, the paths of the bundle's concepts that are not among
// paths and that an import gave; native, the paths of the others the
// directory does not hold, which the prune leaves; and total, how many
// concepts of the bundle an import gave. Nothing is written, and no lease is
// judged here — the delete alone keeps a held task. An unknown bundle has
// none.
func (r *Repo) MissingConcepts(ctx context.Context, bundleID string, paths []string) (missing, native []string, total int, err error) {
	_, err = r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil, 0, nil
	}
	if err != nil {
		return nil, nil, 0, opErr(pruneOp, err)
	}
	candidates, native, total, err := pruneCandidates(ctx, r, bundleID, paths)
	if err != nil {
		return nil, nil, 0, err
	}
	missing = make([]string, len(candidates))
	for i, c := range candidates {
		missing[i] = c.path
	}
	return missing, native, total, nil
}

// pruneOp is the operation every error of the prune carries.
const pruneOp = "delete missing concepts"

// pruneCandidate is a concept the prune may delete: the read saw it in the
// bundle, on a path nobody keeps, at a version.
type pruneCandidate struct {
	id      int64
	path    string
	version int
}

// pruneCandidates is the read that names what the prune deletes. The prune
// takes back only what an import gave: a concept goes when its newest version
// was written by one, and another's write — a concept, a task, a task's
// state, an edit — keeps what is stored, whatever the directory holds. So:
// every concept of the bundle whose path is not among paths and that an
// import gave, with the version the read saw; the paths of the others the
// directory does not hold; and how many concepts of the bundle an import
// gave, the number a prune's tenth is taken of. A concept gone meanwhile —
// another's delete, not this call's — is neither: nothing is added. An entry
// of a task's journal is no candidate while a task stands behind it: the
// task's delete takes it, so the directory's not holding it leaves it, named
// among the native paths. Behind no task — its task gone, or never stored —
// an entry is a candidate as any concept is.
func pruneCandidates(ctx context.Context, r *Repo, bundleID string, paths []string) (candidates []pruneCandidate, native []string, total int, err error) {
	keep := make(map[string]bool, len(paths))
	for _, path := range paths {
		keep[path] = true
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", bundleID).Props(propID, propPath, propVersion, propType))
	if err != nil {
		return nil, nil, 0, opErr(pruneOp, err)
	}
	ids := make([]int64, len(rows))
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, nil, 0, fmt.Errorf("%s: %w", pruneOp, err)
		}
		ids[i] = rows[i].ID()
	}
	bases, err := r.ImportBases(ctx, ids)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("%s: %w", pruneOp, err)
	}
	// Every entry is asked for its task: one behind a task is left out as a whole, kept by the directory
	// or not, as the count of what an import gave is taken without it.
	var entries []int64
	for i := range rows {
		if rows[i].Str(propType) == okf.TaskEntryType {
			entries = append(entries, ids[i])
		}
	}
	behind, err := r.entriesBehindTasks(ctx, entries)
	if err != nil {
		return nil, nil, 0, err
	}
	for i := range rows {
		path := rows[i].Str(propPath)
		if behind[ids[i]] {
			// An entry behind its task: the task's delete takes it, and the directory's not holding it
			// leaves it.
			if !keep[path] {
				native = append(native, path)
			}
			continue
		}
		if !bases[ids[i]].NewestImported {
			if !keep[path] {
				native = append(native, path)
			}
			continue
		}
		total++
		if !keep[path] {
			candidates = append(candidates, pruneCandidate{ids[i], path, rows[i].Int(propVersion)})
		}
	}
	return candidates, native, total, nil
}

// entriesBehindTasks is, in one read, which of the entries stand behind a
// task: a HAS_NOTE edge reaches each of them. The others are orphans — their
// task gone, or never stored — and a delete takes an orphan as any concept.
// No entries: no request.
func (r *Repo) entriesBehindTasks(ctx context.Context, ids []int64) (map[int64]bool, error) {
	behind := make(map[int64]bool, len(ids))
	if len(ids) == 0 {
		return behind, nil
	}
	q := helix.ReadQuery("prune_orphans")
	param := q.ParamArray("ids", ids, helix.ParamTypeI64())
	q.VarAs("edges", helix.G().N(helix.NodeParam(param.Name)).InE(helixdb.EdgeHasNote).ValueMap("$from", "$to"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("edges"), &out); err != nil {
		return nil, opErr(pruneOp, err)
	}
	edges, err := Rows(out["edges"])
	if err != nil {
		return nil, opErr(pruneOp, err)
	}
	for i := range edges {
		if err := edges[i].Err(); err != nil {
			return nil, opErr(pruneOp, err)
		}
		behind[edges[i].Int64("$to")] = true
	}
	return behind, nil
}

// entriesBehind names, in one read, the entries of each of the candidates
// a delete may take: the concepts the HAS_NOTE edges of the candidates lead
// to, with the task they hang under — the path and the version as the read
// saw them. Only a Concept of the bundle is an entry; a note of the older
// kind behind the same edge is not one, and goes as that edge's node. No
// candidates: no request.
func (r *Repo) entriesBehind(ctx context.Context, candidates []pruneCandidate, bundleID string) (map[int64][]pruneCandidate, error) {
	entries := make(map[int64][]pruneCandidate, len(candidates))
	ids := make([]int64, len(candidates))
	for i, c := range candidates {
		ids[i] = c.id
	}
	if len(ids) == 0 {
		return entries, nil
	}
	q := helix.ReadQuery("prune_entries")
	param := q.ParamArray("ids", ids, helix.ParamTypeI64())
	// The shape ImportBases reads in: the edges say whose an entry is.
	q.VarAs("edges", helix.G().N(helix.NodeParam(param.Name)).OutE(helixdb.EdgeHasNote).ValueMap("$from", "$to"))
	q.VarAs("entries", helix.G().N(helix.NodeParam(param.Name)).Out(helixdb.EdgeHasNote).
		ValueMap(propID, propPath, propVersion, "bundle_id"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("edges", "entries"), &out); err != nil {
		return nil, opErr(pruneOp, err)
	}
	edges, err := Rows(out["edges"])
	if err != nil {
		return nil, opErr(pruneOp, err)
	}
	owner := make(map[int64]int64, len(edges))
	for i := range edges {
		if err := edges[i].Err(); err != nil {
			return nil, opErr(pruneOp, err)
		}
		owner[edges[i].Int64("$to")] = edges[i].Int64("$from")
	}
	rows, err := Rows(out["entries"])
	if err != nil {
		return nil, opErr(pruneOp, err)
	}
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, opErr(pruneOp, err)
		}
		if rows[i].Str("bundle_id") != bundleID || rows[i].Str(propPath) == "" {
			continue
		}
		if task, ok := owner[rows[i].ID()]; ok {
			entries[task] = append(entries[task], pruneCandidate{rows[i].ID(), rows[i].Str(propPath), rows[i].Int(propVersion)})
		}
	}
	return entries, nil
}

// pruneOne sends one candidate's delete — under the version the read saw,
// the lease judged inside the request on the server's clock — and answers
// what it came to: 1 deleted by this call, or 1 kept (a live lease on it, or
// another's write moved it since the read); neither when another's delete
// took it meanwhile. awaited says it is the prune's last request, the one
// the others are made durable by. entries are the task's, as entriesBehind
// read them; they count for nothing here: an entry goes with its task.
func (r *Repo) pruneOne(ctx context.Context, b *Bundle, c pruneCandidate, entries []pruneCandidate, audit *AuditRow, awaited bool) (deleted, kept int64, err error) {
	var opts []SendOption
	if !awaited {
		opts = append(opts, Unawaited())
	}
	ans, err := r.Send(ctx, deleteConceptWrite(b, c.id, c.version, c.path, entries, audit), opts...)
	if err != nil {
		return 0, 0, fmt.Errorf("%s: %w", pruneOp, err)
	}
	switch {
	case ans.Has("k"):
		return 1, 0, nil
	case ans.Has("cn"):
		return 0, 1, nil // stands: a live lease on it, or moved since the read
	}
	return 0, 0, nil // gone meanwhile: another's delete, not this call's
}

// deleteConceptWrite is one concept's delete: the concept by `$id`, its
// version read for the answer, and the lane — the concept at the version the
// read saw, with no live lease on it. Under the lane: what hangs under the
// concept (its chunks, versions and notes) with its relationships — the
// LINKS and CITES edges go with the node — the node, then the counter and
// the row.
//
// A task takes its journal whole. Each entry entriesBehind read behind it
// has a lane of its own under the task's — a task the request keeps is left
// with its journal — where its chunks and versions go and its row is
// written, as the task's are below; then the node. An entry is not asked
// for its version: one rewritten since the read still hangs under the task,
// and goes with it. What the read did not see — an entry written after it, a note of
// the older kind — goes as the edge's node, with its relationships and
// without a row. A lane asks for the edge from this task, inside the request: an entry that a write
// moved to another task after the read is not taken.
func deleteConceptWrite(b *Bundle, id int64, version int, path string, entries []pruneCandidate, audit *AuditRow) *writeBatch {
	w := newWrite("delete_concept")
	w.Bind("cn", ByID(w.I64s("ids", []int64{id})))
	w.Project("cr", "cn", propVersion)
	w.When("k", "cn", Of("cn", helix.PredEq(propVersion, w.I64("read_version", int64(version))), leaseFree()))
	for i, e := range entries {
		lane := fmt.Sprintf("e%d", i)
		w.When(lane, "k", helix.G().N(helix.NodeVar("k")).Out(helixdb.EdgeHasNote).
			Where(helix.PredEq(propID, w.I64("_entry_id"+strconv.Itoa(i), e.id))))
		w.DropChildren(lane+"_chunks", lane, lane, helixdb.EdgeHasChunk)
		w.DropChildren(lane+"_versions", lane, lane, helixdb.EdgeHasVersion)
		if audit != nil {
			w.CounterIf(lane, helixdb.AuditCounter)
			w.AuditIf(lane, *audit, b, e.path, map[string]any{"deleted": true, propVersion: e.version, propChanged: true})
		}
		w.DropNodes(lane+"_gone", lane, lane)
	}
	w.DropChildren("chunks", "k", "k", helixdb.EdgeHasChunk)
	w.DropChildren("versions", "k", "k", helixdb.EdgeHasVersion)
	// A task's journal goes with it: its notes hang behind HAS_NOTE. An entry the read did not see goes
	// whole too — what hangs under it, then the node.
	w.Bind("late", helix.G().N(helix.NodeVar("k")).Out(helixdb.EdgeHasNote))
	w.DropChildren("late_chunks", "late", "late", helixdb.EdgeHasChunk)
	w.DropChildren("late_versions", "late", "late", helixdb.EdgeHasVersion)
	w.DropChildren("notes", "k", "k", helixdb.EdgeHasNote)
	if audit != nil {
		// Before the node's own drop: a lane is EMPTY once its nodes are
		// dropped, so a row after it would never be written. The row and the
		// drop are one request still.
		w.CounterIf("k", helixdb.AuditCounter)
		w.AuditIf("k", *audit, b, path, map[string]any{"deleted": true, propVersion: version, propChanged: true})
	}
	w.DropNodes("gone", "k", "k")
	return w
}
