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
	const op = "delete missing concepts"
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, opErr(op, err)
	}
	keep := make(map[string]bool, len(paths))
	for _, path := range paths {
		keep[path] = true
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", bundleID).Props(propID, propPath, propVersion))
	if err != nil {
		return 0, 0, opErr(op, err)
	}
	type candidate struct {
		id      int64
		path    string
		version int
	}
	var candidates []candidate
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return 0, 0, fmt.Errorf("%s: %w", op, err)
		}
		if !keep[rows[i].Str(propPath)] {
			candidates = append(candidates, candidate{rows[i].ID(), rows[i].Str(propPath), rows[i].Int(propVersion)})
		}
	}
	b := &Bundle{ID: bundleID, Slug: slug}
	for i, c := range candidates {
		var opts []SendOption
		if i < len(candidates)-1 {
			opts = append(opts, Unawaited())
		}
		for tries := 2; tries > 0; tries-- {
			ans, err := r.Send(ctx, deleteConceptWrite(b, c.id, c.version, c.path, audit), opts...)
			if err != nil {
				return gone, kept, fmt.Errorf("%s: %w", op, err)
			}
			if ans.Has("k") {
				gone++
				break
			}
			if !ans.Has("cn") {
				break // gone meanwhile: another's delete, not this call's
			}
			// Not taken: a live lease, or the concept moved on since the read.
			row, _, err := ans.Row("cr")
			if err != nil {
				return gone, kept, fmt.Errorf("%s: %w", op, err)
			}
			if (row != nil && row.Int(propVersion) == c.version) || tries == 1 {
				kept++
				break
			}
			fresh, found, err := r.OneByID(ctx, c.id, propPath, propVersion)
			if err != nil {
				return gone, kept, opErr(op, err)
			}
			if !found {
				break
			}
			c.path, c.version = fresh.Str(propPath), fresh.Int(propVersion)
		}
	}
	return gone, kept, nil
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
		// dropped (measured on v0.0.21), so a row after it would never be
		// written. The row and the drop are one request still.
		w.CounterIf("k", helixdb.AuditCounter)
		w.AuditIf("k", *audit, b, path, map[string]any{"deleted": true, propVersion: version, propChanged: true})
	}
	w.DropNodes("gone", "k", "k")
	return w
}
