package service

// A family of documents is retired by a filter. The dry run counts the concepts the filter keeps and names the
// first paths; the confirm deprecates every one of them through DeprecateConcept — each its own version and its own
// audit row — in the listing's order, and stops at the first write that fails. No transaction spans the writes: the
// answer says where a run stopped, and the same confirm again takes the rest up.

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// DeprecateCap is how many concepts one confirm retires at the most. A filter that keeps more is refused before
// anything is written, and the dry run's count tells before.
const deprecateCap = 200

// deprecateShown is how many paths a dry run and a confirm name.
const deprecateShown = 20

// ErrInvalidDeprecate marks a retirement by a filter that cannot be made as it was asked: no filter named, or
// a type that is a task's.
var errInvalidDeprecate = errors.New("capsa: invalid deprecate")

// ErrTooManyToDeprecate marks a filter that keeps more concepts than one confirm retires.
var errTooManyToDeprecate = errors.New("capsa: too many concepts in the filter")

// DeprecateStop names a write that failed and ended the run: the path, and the reason in the write's own words.
type DeprecateStop struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// DeprecateManyResult is the answer of a retirement by a filter. Without confirm — the dry run — Count is how many
// current concepts the filter keeps, Paths the first of them in the store's order, Truncated true when Count stands
// over those named, and Cap the number one confirm retires at the most. With confirm, Deprecated is how many the
// store committed, Already how many under the filter stood deprecated when the confirm began, Paths the first
// written, and Stopped the write that failed — a concept replaced since the listing, a Task met under a path, a
// store call whose answer did not arrive —; nil when every one was written.
type deprecateManyResult struct {
	Bundle     string         `json:"bundle"`
	Count      int            `json:"count"`
	Paths      []string       `json:"paths"`
	Truncated  bool           `json:"truncated"`
	Cap        int            `json:"cap"`
	Deprecated int            `json:"deprecated"`
	Already    int            `json:"already"`
	Stopped    *DeprecateStop `json:"stopped,omitempty"`
}

// filters says whether the query names a filter: an argument that keeps some concepts and leaves others. A query
// that names none keeps a bundle's whole content, which no tool retires.
func (q *Query) filters() bool {
	return q.Type != "" || len(q.Tags) > 0 || q.PathPrefix != "" || len(q.ExcludePathPrefixes) > 0 || q.Source != "" ||
		!q.Stale.None() || !q.CreatedAfter.IsZero() || !q.CreatedBefore.IsZero() || !q.UpdatedAfter.IsZero() ||
		!q.UpdatedBefore.IsZero() || !q.GeneratedAfter.IsZero() || !q.GeneratedBefore.IsZero() || len(q.Where) > 0
}

// DeprecateMany retires by a filter the current knowledge of one bundle. Without confirm nothing is written: the
// answer counts the concepts the filter keeps — the store's listing under the searches' own filter, a Task never
// among them — and names the first paths. With confirm every concept the filter keeps at that moment is deprecated,
// each through DeprecateConcept with no replacement under the version the listing read: its own version and its own
// audit row, in the listing's order; a write that fails ends the run there and the answer names it, and the same
// confirm again retires the rest. A write the store committed counts as written when the view read after it fails;
// a write whose store call failed stops the run — a refusal in its own words, and any other failure with the
// write's outcome unknown, the reason saying so. A filter that keeps more than deprecateCap is refused before
// anything is written. The refusals write nothing: a
// token without write, a bundle the token may not touch or that is read-only, a query that names no filter, a
// filter past its bounds, the type Task — a task's status is the task tools' to write. No model is called.
func (s *Service) DeprecateMany(ctx context.Context, tok *store.Token, q *Query, confirm bool) (*deprecateManyResult, error) {
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	if q.Type == okf.TaskType {
		return nil, fmt.Errorf("%w: type Task retires nothing; a task's status is the task tools' to write", errInvalidDeprecate)
	}
	if !q.filters() {
		return nil, fmt.Errorf("%w: name a filter; a bundle's whole content is an administrator's to delete, not a tool's to retire", errInvalidDeprecate)
	}
	if !q.Stale.Valid() {
		return nil, ErrInvalidStale
	}
	if err := q.filterRefused(); err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, q.Bundle)
	if err != nil {
		return nil, err
	}
	if err := bundlePolicy(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	filter := filterOf(q, tok)
	filter.BundleID = b.ID
	// The confirm reads the listing as it stands at that moment, not the dry run's: a concept stored since is
	// retired too, and one gone is not.
	limit := deprecateShown
	if confirm {
		limit = deprecateCap + 1
	}
	rows, count, err := repo.ListConceptPaths(ctx, &filter, limit)
	if err != nil {
		return nil, fmt.Errorf("deprecate by a filter in %s: %w", b.Slug, err)
	}
	paths := make([]string, 0, len(rows))
	for _, row := range rows {
		paths = append(paths, row.Path)
	}
	// The listing's paths, made an empty slice when it kept none: an answer is an array, never null.
	res := &deprecateManyResult{Bundle: b.Slug, Count: count, Paths: paths, Cap: deprecateCap}
	if res.Paths == nil {
		res.Paths = []string{}
	}
	if !confirm {
		res.Truncated = count > deprecateShown
		return res, nil
	}
	if count > deprecateCap {
		return nil, fmt.Errorf("%w: %d concepts stand in the filter; the cap is %d — name a narrower filter", errTooManyToDeprecate, count, deprecateCap)
	}
	// A concept deprecated under this filter before — between the dry run and the confirm, or by a run that stopped —
	// is counted as the store reads its status, and written no more; a status outside the vocabulary is neither.
	deprecated := filter
	deprecated.IncludeNotCurrent, deprecated.Statuses = true, []string{okf.StatusDeprecated}
	if _, already, err := repo.ListConceptPaths(ctx, &deprecated, 1); err == nil {
		res.Already = already
	}
	var failure error
	var stoppedAt string
	unviewed := 0
	written := make([]string, 0, len(rows))
	for _, row := range rows {
		// The row the write reads is checked for its type first: a Task met under the path is not written.
		if stored, err := repo.StoredConceptOf(ctx, b, row.Path); err == nil && stored.Type == okf.TaskType {
			failure, stoppedAt = fmt.Errorf("%w: a task's status is the task tools' to write", errInvalidDeprecate), row.Path
			break
		}
		// The version the listing read is the write's expected one: a concept replaced since is a conflict, and the
		// run stops there.
		_, landed, err := s.deprecateConceptResult(ctx, tok, b.Slug, row.Path, "", ExpectVersion(row.Version))
		var unread *viewUnreadError
		if err != nil && !errors.As(err, &unread) {
			// The store's call failed: it refused the write, or its answer did not arrive. The run stops at the
			// path, and landed is nobody's to read — a result is read only where the store answered without an
			// error.
			failure, stoppedAt = err, row.Path
			break
		}
		if err != nil {
			// The store committed the write — landed is its answer, under no error — and the view read after it
			// failed: written all the same, and the run goes on.
			unviewed++
		}
		if landed.Changed {
			written = append(written, row.Path)
		} else {
			res.Already++
		}
	}
	if unviewed > 0 {
		s.logger.Warn("capsa: concepts deprecated by a filter, their view not read", "count", unviewed)
	}
	res = &deprecateManyResult{Bundle: b.Slug, Deprecated: len(written), Already: res.Already, Paths: written}
	if len(res.Paths) > deprecateShown {
		res.Paths = res.Paths[:deprecateShown]
	}
	if failure != nil {
		res.Stopped = &DeprecateStop{Path: stoppedAt, Reason: stopReason(failure)}
	}
	return res, nil
}

// stopReason words the end of a run at a write whose store call failed. A refusal the contract names says in its
// own words that nothing was written. Any other failure — a commit whose answer did not come back — leaves the
// write's outcome unknown, and the reason says so: the dry run reads where the concept stands.
func stopReason(err error) string {
	if refused(err) {
		return err.Error()
	}
	return err.Error() + "; the store's answer did not arrive; the dry run says where the concept stands"
}

// refused says whether a write's error is a refusal the contract names — the store's guards and the service's,
// each saying that nothing was written — against a failure whose answer did not arrive.
func refused(err error) bool {
	return errors.Is(err, store.ErrVersionConflict) || errors.Is(err, store.ErrLeaseHeld) || errors.Is(err, store.ErrNotFound) ||
		errors.Is(err, store.ErrMoved) || errors.Is(err, ErrReadOnly) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrNoBundle) ||
		errors.Is(err, ErrInvalidVersion) || errors.Is(err, ErrInvalidPath) || errors.Is(err, errMalformedFrontmatter) ||
		errors.Is(err, ErrTaskBody) || errors.Is(err, errInvalidDeprecate)
}
