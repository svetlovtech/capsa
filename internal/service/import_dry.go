package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// CappedPaths is one list of a plan's document: the first pruneNamed paths in path order, and how many
// more there are. A path is an identifier: it names no body.
type cappedPaths struct {
	Paths []string `json:"paths"`
	More  int      `json:"more,omitempty"`
}

func capPaths(paths []string) cappedPaths {
	sorted := slices.Sorted(slices.Values(paths))
	if sorted == nil {
		sorted = []string{}
	}
	return cappedPaths{Paths: sorted[:min(pruneNamed, len(sorted))], More: max(0, len(sorted)-pruneNamed)}
}

// ImportPaths is the plan's lists: the files of the directory by what the import would do with them.
type importPaths struct {
	Created   cappedPaths `json:"created"`
	Updated   cappedPaths `json:"updated"`
	Unchanged cappedPaths `json:"unchanged"`
	Kept      cappedPaths `json:"kept"`
	// KeptTrashed is what the import leaves in the trash: a concept there whose file says what it stores.
	KeptTrashed cappedPaths `json:"kept_trashed"`
	Conflicts   cappedPaths `json:"conflicts"`
	ClaimedLeft cappedPaths `json:"claimed_left"`
	// Pruned is what --prune would take. Refused is what it would take and the tenth keeps from it without Yes.
	Pruned  cappedPaths `json:"pruned"`
	Refused cappedPaths `json:"refused"`
	// KeptNative is what the directory no longer holds and the prune leaves: another way wrote its newest version.
	KeptNative cappedPaths `json:"kept_native"`
}

// ImportPlan is an import as it would run, written nowhere: the import's own counts, and the files by
// what the import does with them. Edges and Pending are the bundle's as it stands — a plan relinks
// nothing and embeds nothing — and a concept whose stored row has no version on record counts Updated.
type ImportPlan struct {
	ImportStats
	// DryRun says the document is a plan: nothing was written.
	DryRun bool `json:"dry_run"`
	// Record is true when the import would write the bundle's own record: its title, description, OKF
	// version or manifest.
	Record bool        `json:"record,omitempty"`
	Paths  importPaths `json:"paths"`
}

// PlanImport is ImportBundleWith as it would run, written nowhere: for every file of the directory what
// the import does with it — by the comparison the import makes when it writes — and what a prune would
// take. Nothing is written: no concept, no chunk, no link, no vector, no audit row. The lint runs as an
// import's does and its gate stands the same: a line that looks like a secret refuses the plan.
func (s *Service) PlanImport(ctx context.Context, dir, slug string, opts ImportOptions) (*ImportPlan, error) {
	src, err := s.readImport(ctx, dir, slug, opts)
	if err != nil {
		return nil, err
	}
	concepts, sourceHashes := importConcepts(src.bundle, src.wrapped)
	want := bundleRecord{Title: cmp.Or(src.bundle.Title, slug), Description: src.bundle.Description, Version: src.bundle.Version}
	bundle, _, record, err := s.importRecord(ctx, slug, want, src.manifest)
	if err != nil {
		return nil, err
	}
	// The base's store, as the import's run takes it: a plan is answered where the import would write — in the
	// database of a base of its own, not in the home's, which holds nothing of it.
	repo, err := s.storeOf(ctx, bundle)
	if err != nil {
		return nil, err
	}
	r := &importRun{
		s: s, slug: slug, bundle: bundle, record: record, repo: repo,
		st: &ImportStats{Concepts: len(concepts), Excluded: src.bundle.Excluded, Complete: true, Lint: src.lint, SecretsAllowed: src.secrets},
	}
	if opts.Prune {
		if err := r.planPrune(ctx, concepts); err != nil {
			return nil, err
		}
	}
	plan, err := r.dryRun(ctx, concepts, sourceHashes, dir, src.sources, opts)
	if err != nil {
		return nil, err
	}
	s.logger.Info("capsa: import planned; nothing written", "bundle", slug, "concepts", plan.Concepts, "created", plan.Created,
		"updated", plan.Updated, "unchanged", plan.Unchanged, "removed", plan.Removed, "claimed_left", plan.ClaimedLeft,
		"kept_trashed", plan.KeptTrashed,
		"excluded", plan.Excluded, "record", plan.Record)
	return plan, nil
}

// dryRun is the plan of a run, from the reads its writes decide by: the ways under the bundle's stored
// concepts, and the prune's plan and its line. A lease is read for what the write's own condition and the
// delete would refuse: a file the import would send that a live lease sits on is left alone, and so is a
// concept the prune would take.
func (r *importRun) dryRun(ctx context.Context, concepts []*okf.Concept, sourceHashes map[string]string, dir string, held map[string]bool, opts ImportOptions) (*ImportPlan, error) {
	if err := r.storeSources(ctx, dir, concepts, held, true); err != nil {
		return nil, err
	}
	rows := r.s.importRows(r.bundle.ID, concepts, sourceHashes)
	stored, err := r.repo.StoredHashes(ctx, r.bundle.ID)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	ways, err := waysUnder(ctx, r.repo, stored, rows)
	if err != nil {
		return nil, err
	}
	live, err := r.leasedPaths(ctx, stored)
	if err != nil {
		return nil, err
	}
	plan := &ImportPlan{ImportStats: *r.st, DryRun: true, Record: r.record}
	var created, updated, unchanged, kept, keptTrashed, conflicts, left []string
	for i, row := range rows {
		switch ways[i] {
		case leaveTrashed:
			// The concept is in the trash and its file says what it stores: the delete stands and nothing is sent.
			keptTrashed = append(keptTrashed, row.Path)
			continue
		case keep:
			kept = append(kept, row.Path)
			continue
		case conflict:
			if !opts.Yes {
				conflicts = append(conflicts, row.Path)
				continue
			}
		case takeNoBase:
		case take:
		}
		// A file that says what its concept stores is sent and changes nothing: no lease refuses it.
		if s, ok := stored[row.Path]; ok && !fileDiffers(s, row) {
			unchanged = append(unchanged, row.Path)
			continue
		}
		if live[row.Path] {
			left = append(left, row.Path)
			continue
		}
		if _, ok := stored[row.Path]; ok {
			updated = append(updated, row.Path)
		} else {
			created = append(created, row.Path)
		}
		switch ways[i] {
		case conflict:
			plan.TakenConflicts++
		case takeNoBase:
			plan.TakenUnknownBase++
		case leaveTrashed, keep:
		case take:
		}
	}
	plan.Created, plan.Updated, plan.Unchanged = len(created), len(updated), len(unchanged)
	plan.Kept, plan.Conflicts, plan.KeptTrashed = len(kept), len(conflicts), len(keptTrashed)
	if len(keptTrashed) > 0 {
		plan.KeptTrashedPaths = capPaths(keptTrashed) // the plan's document says what the import's answer says
	}
	pruned, refused := r.planPruned(opts, live, &left)
	plan.Removed, plan.ClaimedLeft = len(pruned), len(left)
	if plan.Prune != nil {
		plan.Prune.Deleted = len(pruned)
	}
	// What the bundle holds as it stands: the counts the import answers of what it leaves behind.
	if plan.Edges, err = r.repo.CountLinks(ctx, r.bundle.ID); err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	if plan.Pending, err = r.repo.CountPendingChunks(ctx, r.bundle.ID, r.s.chunkIdentity()); err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	plan.Paths = importPaths{
		Created: capPaths(created), Updated: capPaths(updated), Unchanged: capPaths(unchanged), Kept: capPaths(kept),
		KeptTrashed: capPaths(keptTrashed),
		Conflicts:   capPaths(conflicts), ClaimedLeft: capPaths(left), Pruned: capPaths(pruned), Refused: capPaths(refused),
	}
	if r.plan != nil {
		plan.Paths.KeptNative = capPaths(r.plan.native)
	}
	return plan, nil
}

// planPruned is what the prune would take and what the tenth would refuse: decidePrune's answer, the
// import's own, so never both at once. A concept a live lease sits on is left alone and joins the files
// the write would leave.
func (r *importRun) planPruned(opts ImportOptions, live map[string]bool, left *[]string) (pruned, refused []string) {
	if r.plan == nil {
		return nil, nil
	}
	if err := r.decidePrune(opts); err != nil {
		return nil, r.plan.missing
	}
	for _, path := range r.plan.missing {
		if live[path] {
			*left = append(*left, path)
		} else {
			pruned = append(pruned, path)
		}
	}
	return pruned, nil
}

// leasedPaths is the paths of the bundle's concepts a live lease sits on: what AnyLeaseRefuses makes the
// import's write refuse, and what the prune's delete keeps.
func (r *importRun) leasedPaths(ctx context.Context, stored map[string]store.StoredConcept) (map[string]bool, error) {
	leases, err := r.repo.ListTaskLeases(ctx, r.bundle.ID)
	if err != nil {
		return nil, fmt.Errorf("import bundle: %w", err)
	}
	pathOf := make(map[int64]string, len(stored))
	for path, c := range stored {
		pathOf[c.ID] = path
	}
	live := make(map[string]bool, len(leases))
	for i := range leases {
		lease := &leases[i]
		if lease.Live {
			if path, ok := pathOf[lease.ConceptID]; ok {
				live[path] = true
			}
		}
	}
	return live, nil
}
