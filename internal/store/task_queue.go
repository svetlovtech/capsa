package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// candidatePage is how many open tasks one page of the queue reads.
const candidatePage = 50

// claimNextOp is the operation every error of the queue's claim carries.
const claimNextOp = "claim next task"

// queueStatuses are the statuses the queue hands out: open, and "stable" —
// a task without a status, which the parser reads as stable, is open.
var queueStatuses = []string{okf.TaskOpen, okf.StatusStable}

// queueCandidate is one open task a page of the queue showed.
type queueCandidate struct {
	id   int64
	key  string
	rank int64
}

// ClaimNextReadyTask claims the first ready task of the bundle in the
// board's order — the lowest rank first (P3g; journal 027: the board's order
// is the agents' queue): open, every dependency done, no live lease. prefix
// limits the candidates to a path prefix ("" is the whole bundle); an
// unknown bundle is nothing ready.
//
// There is no skip-locked here: the queue is a page of candidates and then
// the guarded claims (journal 029). The candidates are the bundle's open
// tasks under the prefix — a native page in the rank index's order — and
// "ready" is judged in Go from the depends_on edges; each candidate in
// order goes through the claim's own request. A claim that lost a race (the
// lane empty) moves to the next candidate. A full page is followed by the
// next one, which reads `rank >= ` its last row's rank — an inclusive bound,
// so a tie on the boundary comes back and is not skipped: the rows shown
// already are dropped here, and inside a page a tie is in path order. Two
// workers pulling at once get two different tasks, never the same one; and
// no two ever hold one task, whoever lost the race. What this is not is one
// statement: a dependency reopened between the page and the claim is not
// seen, and a caller that must be exact checks again after the claim. And a
// page cannot tell apart more tasks than it holds at one rank: when a whole
// page at one rank was shown already, the next page starts past that rank —
// the tasks behind such a page wait for ranks of their own (a reorder). The
// bundle's slug is looked up for the id: a caller that has the bundle calls
// ClaimNextReadyTaskIn.
func (r *Repo) ClaimNextReadyTask(ctx context.Context, bundleID, prefix, tokenID, holder string, lease time.Duration) (ClaimedTaskRow, bool, error) {
	return r.ClaimNextReadyTaskBy(ctx, bundleID, prefix, tokenID, Claimant{Holder: holder}, lease)
}

// ClaimNextReadyTaskBy is ClaimNextReadyTask with the claimant whole, as
// ClaimTaskRowBy is ClaimTaskRow. The claim of the task it takes is sent
// with opts, as ClaimNextReadyTaskIn says.
func (r *Repo) ClaimNextReadyTaskBy(ctx context.Context, bundleID, prefix, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error) {
	if err := who.validate(); err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", claimNextOp, err)
	}
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return ClaimedTaskRow{}, false, nil
	}
	if err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", claimNextOp, err)
	}
	return r.ClaimNextReadyTaskIn(ctx, &Bundle{ID: bundleID, Slug: slug}, prefix, tokenID, who, lease, opts...)
}

// ClaimNextReadyTaskIn is ClaimNextReadyTask for a caller that has the
// bundle — its id and its slug — so no request looks the one up for the
// other. The claim of the task it takes is sent with opts: the service's
// claim is a sequence (doc.go) whose awaited write is the status in_progress
// that follows, so it hands Unawaited; without an option the claim is
// awaited like any request.
func (r *Repo) ClaimNextReadyTaskIn(ctx context.Context, b *Bundle, prefix, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error) {
	bundleID, slug := b.ID, b.Slug
	keyPrefix := slug + "/" + prefix
	shown := map[int64]bool{}
	var after int64
	// The first page has no bound (the lowest rank first); a resume reads
	// from the last row's rank.
	first := true
	for {
		page := queueQuery(bundleID, keyPrefix)
		if first {
			first = false
		} else {
			page = page.From(taskRank, after)
		}
		rows, err := r.Rows(ctx, page)
		if err != nil {
			return ClaimedTaskRow{}, false, opErr(claimNextOp, err)
		}
		candidates, err := queueCandidates(rows, shown)
		if err != nil {
			return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", claimNextOp, err)
		}
		got, ok, err := r.claimCandidates(ctx, candidates, slug, tokenID, who, lease, opts...)
		if err != nil || ok {
			return got, ok, err // taken — or a conflict that outlived the retry, an error and never "nothing ready"
		}
		// A short page: the listing is done.
		if len(rows) < candidatePage {
			return ClaimedTaskRow{}, false, nil
		}
		after = nextRank(rows, len(candidates))
	}
}

// queueQuery is the queue's page: the bundle's open tasks whose key starts
// with the prefix — the filters beside the range, as every listing's are —
// in the rank index's order. The first page has no bound; a resume adds the
// last row's rank as its lower bound.
func queueQuery(bundleID, keyPrefix string) *Page {
	return NewPage(helixdb.LabelConcept).Where(helix.SourceAnd(
		helix.SourceEq("bundle_id", bundleID),
		helix.SourceEq(propType, okf.TaskType),
		helix.SourceIsIn(propStatus, queueStatuses),
		helix.SourceStartsWith(propKey, keyPrefix),
	)).Asc(taskRank).Limit(candidatePage).Props(propID, propKey, taskRank)
}

// queueCandidates is a page's candidates: its rows that no earlier page
// showed, each marked shown, in the board's order — by rank, then by path,
// for the engine's order inside a tie is not promised.
func queueCandidates(rows []Row, shown map[int64]bool) ([]queueCandidate, error) {
	var candidates []queueCandidate
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
		if shown[rows[i].ID()] {
			continue // the inclusive bound brought back a tie that was shown
		}
		shown[rows[i].ID()] = true
		candidates = append(candidates, queueCandidate{id: rows[i].ID(), key: rows[i].Str(propKey), rank: rows[i].Int64(taskRank)})
	}
	slices.SortFunc(candidates, func(a, b queueCandidate) int {
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		return strings.Compare(a.key, b.key)
	})
	return candidates, nil
}

// nextRank is where the page after a full one starts: its last row's rank —
// an inclusive bound, so a tie on the boundary comes back and is not
// skipped — unless every row of it was shown already (fresh is how many rows
// are candidates), a whole page at one rank: then past that rank.
func nextRank(rows []Row, fresh int) int64 {
	after := rows[len(rows)-1].Int64(taskRank)
	if fresh == 0 {
		after++
	}
	return after
}

// claimCandidates sends each candidate's own claim, in order, until one is
// taken; a candidate that waits for a dependency that is not done is left
// alone. No candidate: nothing is sent.
func (r *Repo) claimCandidates(ctx context.Context, candidates []queueCandidate, slug, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error) {
	if len(candidates) == 0 {
		return ClaimedTaskRow{}, false, nil
	}
	ids := make([]int64, len(candidates))
	for i, c := range candidates {
		ids[i] = c.id
	}
	deps, err := r.ListDependsOn(ctx, ids)
	if err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", claimNextOp, err)
	}
	blocked := waitingOn(deps)
	for _, c := range candidates {
		if blocked[strings.TrimPrefix(c.key, slug+"/")] {
			continue // it waits for a dependency that is not done
		}
		got, ok, err := r.claim(ctx, c.id, tokenID, who, lease, opts...)
		if err != nil || ok {
			return got, ok, err // taken — or a conflict that outlived the retry, an error and never "nothing ready"
		}
	}
	return ClaimedTaskRow{}, false, nil
}

// waitingOn is the paths of the tasks that wait for a dependency that is not
// done.
func waitingOn(deps []DependencyEdge) map[string]bool {
	blocked := map[string]bool{}
	for _, d := range deps {
		if d.DstStatus != okf.TaskDone {
			blocked[d.SrcPath] = true
		}
	}
	return blocked
}
