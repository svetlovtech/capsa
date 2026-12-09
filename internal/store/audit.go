package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// bundleActions are the actions of a whole bundle, whose row names a
// directory or nothing: the feed shows them with no path.
var bundleActions = []string{"bundle.import", "bundle.import_skills", "bundle.delete"}

// changeActions are the actions the change feed shows: what changed the
// knowledge. Not the tokens', not an episode's append (an append-only log
// nobody searches), not a bundle's creation (empty: its first concept is the
// change), not a lint run's summary (each fixed concept is a concept.put).
// An episode's mark is one too: it says the episode was handled, with which
// outcome — a person must be able to see that in the feed.
//
// `skill.put`, `skill.replace_files` and `bundle.import_skills` are of the
// Skill feature, which left capsa: no write records them any more. The three
// names stay so that a row of a past build is a change in the feed, never an
// error.
var changeActions = []string{
	"concept.put", "concept.edit", "concept.deprecate", "concept.delete",
	"task.create", "task.claim", "task.complete", "task.fail", "task.release",
	"task.cancel", "task.reopen", "task.reorder",
	"skill.put", "skill.replace_files",
	"bundle.import", "bundle.import_skills", "bundle.delete",
	"episode.consolidate",
}

// Audit records who did what to which concept, as a request of its own:
// the counter grown and the row written in one transaction, so the row takes
// a number that follows commits (doc.go, rule 4). tokenID and bundleID may
// be empty; detail may be nil (an empty object then). A bundle that is gone
// keeps its id on the row, its slug taken from the detail's `slug` when the
// row carries one.
func (r *Repo) Audit(ctx context.Context, tokenID, actor, action, bundleID, path string, detail json.RawMessage) error {
	if len(detail) == 0 {
		detail = json.RawMessage(`{}`)
	}
	var extra map[string]any
	if err := json.Unmarshal(detail, &extra); err != nil {
		return fmt.Errorf("audit detail: %w", err) // not a request: what failed is named
	}
	b, err := r.auditBundle(ctx, bundleID, extra)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	w := newWrite("audit")
	w.CounterIf("", helixdb.AuditCounter)
	w.AuditIf("", AuditRow{TokenID: tokenID, Actor: actor, Action: action}, b, path, extra)
	if _, err := r.Send(ctx, w); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// auditBundle is the bundle an audit row names: by its id, with the slug
// looked up while the bundle stands — and taken from the detail's `slug`
// once the bundle is gone (a deletion's row outlives it).
func (r *Repo) auditBundle(ctx context.Context, bundleID string, detail map[string]any) (*Bundle, error) {
	if bundleID == "" {
		return nil, nil
	}
	slug, err := r.bundleSlug(ctx, bundleID)
	switch {
	case err == nil:
		return &Bundle{ID: bundleID, Slug: slug}, nil
	case errors.Is(err, ErrNotFound):
		slug, _ = detail["slug"].(string)
		return &Bundle{ID: bundleID, Slug: slug}, nil
	default:
		return nil, err
	}
}

// WriteAudit records a concept write's row as a request of its own: the
// detail is identifiers only — created, changed, the version after the
// write and the content hash, plus what the caller adds. A concept write
// that can carries its row in its own request (WriteOptions.Audit); this is
// for a write that is done already and changed nothing.
func (r *Repo) WriteAudit(ctx context.Context, a AuditRow, c *Concept, res UpsertConceptResult) error {
	detail := make(map[string]any, len(a.Extra)+4)
	maps.Copy(detail, a.Extra)
	detail["created"] = res.Created
	detail[propChanged] = res.Changed
	detail[propVersion] = res.Version
	detail["hash"] = c.ContentHash
	slug, err := r.bundleSlug(ctx, c.BundleID)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	w := newWrite("write_audit")
	w.CounterIf("", helixdb.AuditCounter)
	w.AuditIf("", a, &Bundle{ID: c.BundleID, Slug: slug}, c.Path, detail)
	if _, err := r.Send(ctx, w); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// auditEntryOf is one audit row as the admin log lists it.
func auditEntryOf(row *Row) (AuditEntry, error) {
	return AuditEntry{
		ID:        row.Int64("seq"),
		Actor:     row.Str("actor"),
		Action:    row.Str("action"),
		Path:      row.Str(propPath),
		Detail:    row.JSON("detail"),
		CreatedAt: row.Time("at"),
	}, row.Err()
}

// RecentAudit returns the newest audit rows — the end of the sequence, read
// backwards from its start. limit of zero or less is no rows.
func (r *Repo) RecentAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		return []AuditEntry{}, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelAudit).
		After("seq", 0).Desc("seq").Limit(limit).
		Props("seq", "actor", "action", propPath, "detail", "at"))
	if err != nil {
		return nil, opErr("recent audit", err)
	}
	out := make([]AuditEntry, len(rows))
	for i := range rows {
		entry, err := auditEntryOf(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("recent audit: %w", err)
		}
		out[i] = entry
	}
	return out, nil
}

// AuditAfter returns up to limit audit rows after the cursor since, oldest
// first — a page of the log read from where the last one stopped, never the
// newest rows of the whole log again. Every row is shown, with its detail.
// limit of zero or less is no rows.
func (r *Repo) AuditAfter(ctx context.Context, since int64, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		return []AuditEntry{}, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelAudit).
		After("seq", since).Asc("seq").Limit(limit).
		Props("seq", "actor", "action", propPath, "detail", "at"))
	if err != nil {
		return nil, opErr("audit after", err)
	}
	out := make([]AuditEntry, len(rows))
	for i := range rows {
		entry, err := auditEntryOf(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("audit after: %w", err)
		}
		out[i] = entry
	}
	return out, nil
}

// AuditHead is the newest seq of the audit log — where a baseline cursor
// starts, and where the next page begins when this one is the last. It is
// the audit counter's value: every row takes its number inside its write,
// so none is still in flight below it. Zero before the first row.
func (r *Repo) AuditHead(ctx context.Context) (int64, error) {
	row, found, err := r.One(ctx, helixdb.LabelCounter, propName, helixdb.AuditCounter, "value")
	if err != nil {
		return 0, opErr("audit head", err)
	}
	if !found {
		return 0, nil
	}
	return row.Int64("value"), opErr("audit head", row.Err())
}

// FirstChangeSince answers the smallest seq of the audit log whose row is
// at or after at — the cursor a time opens the feed at: `Changes` from
// `seq - 1` shows every change from that time on. ok is false when no row
// is at or after the time; a time before the first row answers the first
// row's seq, and the first row is the first change's.
//
// No index of `at` is in the contract, and a filter by a time would read
// every row of the label: the row is found by the binary search over the
// counter (seek.go) — the head, ⌈log₂ N⌉ probes and at most one landing, each
// a hit of the `seq` index. Every audit row is searched, the hidden ones
// too: a row that changed nothing is at its time like any other, and the
// feed's own filter is applied by the page that follows.
func (r *Repo) FirstChangeSince(ctx context.Context, at time.Time) (seq int64, ok bool, err error) {
	return r.seekByTime(ctx, helixdb.LabelAudit, "at", Millis(at))
}

// changedVisible keeps a row the feed shows: one that says nothing of
// `changed`, or says true. A row that changed nothing is hidden; the
// property has its equality index (audit.changed).
var changedVisible = helix.SourceOr(helix.SourceIsNull(propChanged), helix.SourceEq(propChanged, true))

// isBundleAction: the row's path is a directory or nothing, and the feed
// shows it blank.
func isBundleAction(action string) bool { return slices.Contains(bundleActions, action) }

// Changes returns up to limit changes after the cursor since, oldest first,
// of the given bundles only (none given: every bundle), and the head — the
// audit counter's value, where the next page begins when this one is the
// last. One request reads both: one snapshot, so a row that commits between
// two reads cannot be missed. A row of a write that changed nothing
// (changed: false) is not a change.
func (r *Repo) Changes(ctx context.Context, since int64, limit int, bundleIDs []string) ([]Change, int64, error) {
	q := helix.ReadQuery("changes")
	after := q.ParamI64("since", since)
	source := helix.SourceAnd(helix.SourceGt("seq", after), changeSource(q, bundleIDs))
	return r.changesRead(ctx, q, source, false, limit)
}

// ChangesOf is Changes narrowed to one concept: path is the concept's path as
// it is stored, and only its rows are read. A row of the bundle as a whole —
// an import's, a deletion's — names a directory or nothing, so it is not one
// of them. A path no row names is an empty page: the feed says whether rows
// are there, never whether a concept is. The path has its equality index:
// without one the page costs seventeen times a page of the bundle
// (docs/helixdb.md §3).
func (r *Repo) ChangesOf(ctx context.Context, since int64, limit int, bundleIDs []string, path string) ([]Change, int64, error) {
	q := helix.ReadQuery("changes")
	after := q.ParamI64("since", since)
	source := helix.SourceAnd(helix.SourceGt("seq", after), changeSource(q, bundleIDs),
		helix.SourceEq(propPath, q.ParamString("path", path)))
	return r.changesRead(ctx, q, source, false, limit)
}

// RecentChanges returns the newest changes, newest first — up to limit, of
// the given bundles only (none given: every bundle) — and the head, as
// Changes reads it. The window is the bundles' own: the newest rows are read
// backwards from the head under the filter itself, so a bundle with no
// change among the last rows of the whole log still shows its newest — a
// page read forwards from a cursor of the whole log would pass them by. One
// bound, from the low end, and Desc (Page). limit of zero or less is no rows,
// and the head still.
func (r *Repo) RecentChanges(ctx context.Context, limit int, bundleIDs []string) ([]Change, int64, error) {
	q := helix.ReadQuery("recent_changes")
	low := q.ParamI64("since", 0)
	source := helix.SourceAnd(helix.SourceGt("seq", low), changeSource(q, bundleIDs))
	return r.changesRead(ctx, q, source, true, limit)
}

// changeSource is the filter both reads of the feed share: the actions the
// feed shows, the rows that changed something — and, given bundles, the
// token's restriction: a row of another bundle, or of none, never appears.
func changeSource(q *helix.ReadQueryBuilder, bundleIDs []string) helix.SourcePredicate {
	kinds := q.ParamArray("kinds", changeActions, helix.ParamTypeString())
	source := helix.SourceAnd(helix.SourceIsIn("action", kinds), changedVisible)
	if len(bundleIDs) > 0 {
		ids := q.ParamArray("bundles", bundleIDs, helix.ParamTypeString())
		source = helix.SourceAnd(source, helix.SourceIsIn("bundle_id", ids))
	}
	return source
}

// changesRead sends the feed's one request: the audit rows that pass source,
// by seq in the order asked, cut to limit (no limit asked: no rows, and the
// head still) — and the head, the audit counter's value, in the same
// request: one snapshot, so a row that commits between two reads cannot be
// missed.
func (r *Repo) changesRead(ctx context.Context, q *helix.ReadQueryBuilder, source helix.SourcePredicate, desc bool, limit int) ([]Change, int64, error) {
	lim := q.ParamI64("limit", int64(max(limit, 0)))
	rowsRead := helix.G().NWithLabelWhere(helixdb.LabelAudit, source)
	if desc {
		rowsRead = rowsRead.OrderBy("seq", helix.OrderDesc)
	} else {
		rowsRead = rowsRead.OrderBy("seq", helix.OrderAsc)
	}
	q.VarAs("rows", rowsRead.Limit(lim).
		ValueMap("seq", "at", "actor", "token_id", "action", "bundle", propPath, "detail"))
	q.VarAs("head", helix.G().
		NWithLabelWhere(helixdb.LabelCounter, helix.SourceEq(propName, q.ParamString("_counter", helixdb.AuditCounter))).
		ValueMap("value"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("rows", "head"), &out); err != nil {
		return nil, 0, fmt.Errorf("changes: %w", err)
	}
	rows, err := Rows(out["rows"])
	if err != nil {
		return nil, 0, fmt.Errorf("changes: %w", err)
	}
	head, err := Rows(out["head"])
	if err != nil {
		return nil, 0, fmt.Errorf("changes: the audit counter: %w", err)
	}
	if len(head) > 1 {
		return nil, 0, fmt.Errorf("changes: the audit counter answered %d rows where one node is", len(head))
	}
	var at int64
	if len(head) == 1 {
		if at = head[0].Int64("value"); head[0].Err() != nil {
			return nil, 0, fmt.Errorf("changes: the audit counter: %w", head[0].Err())
		}
	}
	changes := make([]Change, len(rows))
	for i := range rows {
		c, err := changeOf(&rows[i])
		if err != nil {
			return nil, 0, fmt.Errorf("changes: %w", err)
		}
		changes[i] = c
	}
	return changes, at, nil
}

// changeOf is the feed's view of one audit row: identifiers and a version.
func changeOf(row *Row) (Change, error) {
	c := Change{
		Cursor:  row.Int64("seq"),
		At:      row.Time("at"),
		Kind:    row.Str("action"),
		Actor:   row.Str("actor"),
		TokenID: row.Str("token_id"),
		Bundle:  row.Str("bundle"),
		Path:    row.Str(propPath),
	}
	var detail map[string]any
	if err := json.Unmarshal(row.JSON("detail"), &detail); err != nil {
		return c, fmt.Errorf("the detail of seq %d: %w", c.Cursor, err)
	}
	if c.Bundle == "" {
		// A bundle that was gone when its row was written names itself in
		// the detail.
		c.Bundle, _ = detail["slug"].(string)
	}
	if isBundleAction(c.Kind) {
		c.Path = ""
	}
	if version, ok := detail[propVersion].(float64); ok {
		c.Version = int(version)
	}
	return c, row.Err()
}
