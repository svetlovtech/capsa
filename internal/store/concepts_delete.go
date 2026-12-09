package store

import (
	"context"
	"errors"
	"fmt"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// DeleteConceptsNotIn removes the concepts of the bundle whose path is not
// among paths — the import's prune. A concept a LIVE lease sits on is kept,
// whoever holds it; a lease that ran out does not keep it. With an audit
// row, each deleted concept gets one (the action, the bundle, its path and
// the version it had) in the request that deleted it: a deleted concept is
// never without its row. Only the named bundle's concepts are touched,
// whatever their path; an unknown bundle has none to delete.
//
// Not one transaction: one read names the candidates, then one request
// deletes each — under the version the read saw, and the lease judged
// inside the request on the server's clock. A concept rewritten meanwhile
// is read again, once, and left alone when it keeps moving. All but the
// last request are unawaited: the last awaited one makes them durable
// (doc.go, "A sequence of requests"). gone counts what this call deleted,
// kept what stands — held by a live lease, or moving under the prune.
func (r *Repo) DeleteConceptsNotIn(ctx context.Context, bundleID string, paths []string, audit *AuditRow) (gone, kept int64, err error) {
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, opErr(pruneOp, err)
	}
	candidates, _, err := pruneCandidates(ctx, r, bundleID, paths)
	if err != nil {
		return 0, 0, err
	}
	b := &Bundle{ID: bundleID, Slug: slug}
	for i, c := range candidates {
		// All but the last request are unawaited: the last awaited one
		// makes them durable.
		deleted, stood, err := r.pruneOne(ctx, b, c, audit, i == len(candidates)-1)
		if err != nil {
			return gone, kept, err
		}
		gone, kept = gone+deleted, kept+stood
	}
	return gone, kept, nil
}

// MissingConcepts is what a prune would delete, read before anything is
// written: the paths of the bundle's concepts that are not among paths, and
// how many concepts the bundle has. Nothing is written, and no lease is
// judged here — the delete alone keeps a held task. An unknown bundle has
// none.
func (r *Repo) MissingConcepts(ctx context.Context, bundleID string, paths []string) (missing []string, total int, err error) {
	_, err = r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, opErr(pruneOp, err)
	}
	candidates, total, err := pruneCandidates(ctx, r, bundleID, paths)
	if err != nil {
		return nil, 0, err
	}
	missing = make([]string, len(candidates))
	for i, c := range candidates {
		missing[i] = c.path
	}
	return missing, total, nil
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

// pruneCandidates is the read that names what the prune deletes: every
// concept of the bundle whose path is not among paths, with the version the
// read saw, and how many concepts the bundle has. A concept gone meanwhile —
// another's delete, not this call's — is neither: nothing is added.
func pruneCandidates(ctx context.Context, r *Repo, bundleID string, paths []string) (candidates []pruneCandidate, total int, err error) {
	keep := make(map[string]bool, len(paths))
	for _, path := range paths {
		keep[path] = true
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", bundleID).Props(propID, propPath, propVersion))
	if err != nil {
		return nil, 0, opErr(pruneOp, err)
	}
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, 0, fmt.Errorf("%s: %w", pruneOp, err)
		}
		if !keep[rows[i].Str(propPath)] {
			candidates = append(candidates, pruneCandidate{rows[i].ID(), rows[i].Str(propPath), rows[i].Int(propVersion)})
		}
	}
	return candidates, len(rows), nil
}

// pruneOne sends one candidate's delete — under the version the read saw,
// the lease judged inside the request on the server's clock — and answers
// what it came to: 1 deleted by this call, or 1 kept (a live lease on it, or
// moving under the prune); neither when another's delete took it meanwhile.
// awaited says it is the prune's last request, the one the others are made
// durable by. A concept rewritten meanwhile is read again, once.
func (r *Repo) pruneOne(ctx context.Context, b *Bundle, c pruneCandidate, audit *AuditRow, awaited bool) (deleted, kept int64, err error) {
	var opts []SendOption
	if !awaited {
		opts = append(opts, Unawaited())
	}
	for tries := 2; tries > 0; tries-- {
		ans, err := r.Send(ctx, deleteConceptWrite(b, c.id, c.version, c.path, audit), opts...)
		if err != nil {
			return 0, 0, fmt.Errorf("%s: %w", pruneOp, err)
		}
		if ans.Has("k") {
			return 1, 0, nil
		}
		if !ans.Has("cn") {
			return 0, 0, nil // gone meanwhile: another's delete, not this call's
		}
		// Not taken: a live lease, or the concept moved on since the read.
		stood, again, err := r.notTaken(ctx, &c, ans, tries)
		if !again || err != nil {
			return 0, stood, err
		}
	}
	return 0, 0, nil
}

// notTaken reads the answer of a delete that did not delete. The concept
// stands at the version the read saw: a live lease kept it — 1 kept, and
// again is false. Else it moved on since the read: it is read again — its
// path and its version for the next send, again true — unless it is gone
// meanwhile, another's delete; and the last try keeps it whatever moved.
func (r *Repo) notTaken(ctx context.Context, c *pruneCandidate, ans *Answer, tries int) (kept int64, again bool, err error) {
	row, _, err := ans.Row("cr")
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", pruneOp, err)
	}
	if (row != nil && row.Int(propVersion) == c.version) || tries == 1 {
		return 1, false, nil
	}
	fresh, found, err := r.OneByID(ctx, c.id, propPath, propVersion)
	if err != nil {
		return 0, false, opErr(pruneOp, err)
	}
	if !found {
		return 0, false, nil // gone meanwhile: another's delete, not this call's
	}
	c.path, c.version = fresh.Str(propPath), fresh.Int(propVersion)
	return 0, true, nil
}

// deleteConceptWrite is one concept's delete: the concept by `$id`, its
// version read for the answer, and the lane — the concept at the version the
// read saw, with no live lease on it. Under the lane: what hangs under the
// concept (its chunks, versions and notes) with its relationships — the
// LINKS and CITES edges go with the node — the node, then the counter and
// the row.
func deleteConceptWrite(b *Bundle, id int64, version int, path string, audit *AuditRow) *writeBatch {
	w := newWrite("delete_concept")
	w.Bind("cn", ByID(w.I64s("ids", []int64{id})))
	w.Project("cr", "cn", propVersion)
	w.When("k", "cn", Of("cn", helix.PredEq(propVersion, w.I64("read_version", int64(version))), leaseFree()))
	w.DropChildren("chunks", "k", "k", helixdb.EdgeHasChunk)
	w.DropChildren("versions", "k", "k", helixdb.EdgeHasVersion)
	// A task's journal goes with it: its notes hang behind HAS_NOTE.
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
