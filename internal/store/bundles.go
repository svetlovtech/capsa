package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The bundles: one node of the label Bundle, named by its slug (unique) and
// carrying the uuid every API hands out. A bundle is created by the first
// concept written into it (concepts_write.go) or by the admin API's CreateBundle;
// UpsertBundle is the old create-or-refresh, kept for a caller that must not
// fail on a bundle that is not there yet.

// bundleFields are the string properties of a Bundle node as parameters: one
// declaration each, shared by the create lane and the update lane.
type bundleFields struct {
	id, slug, title, description, version, settings helix.ParamRef
}

// bundleParams declares the bundle's properties once. Empty settings are
// `{}`; an empty OKF version is 0.3, as the service wrote it.
func (w *writeBatch) bundleParams(id, slug, title, description, version string, settings json.RawMessage) bundleFields {
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	if version == "" {
		version = "0.3"
	}
	return bundleFields{
		id: w.Str("bundle_id", id), slug: w.Str("bundle_slug", slug), title: w.Str("bundle_title", title),
		description: w.Str("bundle_description", description), version: w.Str("bundle_version", version),
		settings: w.Str("bundle_settings", string(settings)),
	}
}

// props are a Bundle node's properties as its create lane writes them: both
// times from the server's clock.
func (f *bundleFields) props() helix.Props {
	return helix.Props{
		helix.Prop("id", f.id), helix.Prop("slug", f.slug), helix.Prop(propTitle, f.title), helix.Prop(propDescription, f.description),
		helix.Prop("okf_version", f.version), helix.Prop("settings", f.settings),
		helix.Prop(propCreatedAt, helix.ExprTimestamp()), helix.Prop(propUpdatedAt, helix.ExprTimestamp()),
	}
}

// refresh is the update lane's sets: the metadata as a whole, and the time.
func (f *bundleFields) refresh() helix.Props {
	return helix.Props{
		helix.Prop(propTitle, f.title), helix.Prop(propDescription, f.description), helix.Prop("okf_version", f.version),
		helix.Prop("settings", f.settings), helix.Prop(propUpdatedAt, helix.ExprTimestamp()),
	}
}

// bundleOf reads the times of what a request answered: the node a create lane
// made, or one an update lane touched. They are the server's.
func (b *Bundle) readTimes(ans *Answer, made, kept string) error {
	if !ans.Has(made) && !ans.Has(kept) {
		return nil
	}
	name := made
	if !ans.Has(made) {
		name = kept
	}
	row, found, err := ans.Row(name)
	if err != nil || !found {
		return fmt.Errorf("the lane %s answered no row: %w", name, err)
	}
	if row.Has("id") {
		b.ID = row.Str("id") // a bundle another request made meanwhile keeps its own uuid
	}
	b.CreatedAt, b.UpdatedAt = row.Time(propCreatedAt), row.Time(propUpdatedAt)
	return row.Err()
}

// bundleRow decodes a Bundle node's properties.
func bundleRow(row *Row) (*Bundle, error) {
	b := &Bundle{
		ID:          row.Str("id"),
		Slug:        row.Str("slug"),
		Title:       row.Str(propTitle),
		Description: row.Str(propDescription),
		OKFVersion:  row.Str("okf_version"),
		Settings:    json.RawMessage(row.Str("settings")),
		CreatedAt:   row.Time(propCreatedAt),
		UpdatedAt:   row.Time(propUpdatedAt),
	}
	if len(b.Settings) == 0 {
		b.Settings = json.RawMessage(`{}`)
	}
	return b, row.Err()
}

// UpsertBundle creates the bundle or refreshes its metadata; settings are
// replaced as a whole. One request: a lookup by the slug, a create lane only
// when nothing is there, an update lane otherwise. Two first writers of one
// slug are decided by the unique index: the loser's create is refused with
// nothing committed, and the request is sent once more — into the update lane.
// Awaited, like any request sent alone, unless an option says otherwise: an
// import refreshes a stored bundle's metadata Unawaited, under the audit row
// that ends it.
func (r *Repo) UpsertBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage, opts ...SendOption) (*Bundle, error) {
	b := DraftBundle(slug, title, description, version, settings)
	for range 2 {
		w := newWrite("upsert_bundle")
		f := w.bundleParams(b.ID, slug, title, description, version, settings)
		w.Lookup("c", helixdb.LabelBundle, "slug", f.slug)
		w.Create("n", "c", helixdb.LabelBundle, f.props())
		w.Set("u", "c", "c", f.refresh())
		w.Project("made", "n", propCreatedAt, propUpdatedAt)
		w.Project("kept", "u", "id", propCreatedAt, propUpdatedAt)
		ans, err := r.Send(ctx, w, opts...)
		taken, lost := errors.AsType[*UniqueViolationError](err)
		switch {
		case err == nil:
			if err := b.readTimes(ans, "made", "kept"); err != nil {
				return nil, fmt.Errorf("upsert bundle: %w", err)
			}
			return b, nil
		case lost && taken.Index == helixdb.IdxBundleSlug:
			continue // created by another request between the lookup and the create
		default:
			return nil, opErr("upsert bundle", err)
		}
	}
	return nil, opErr("upsert bundle", &UniqueViolationError{Index: helixdb.IdxBundleSlug, Err: errors.New("the slug was taken while the bundle was written")})
}

// DraftBundle is a bundle that is not stored yet: what the service hands a
// concept write for a bundle nobody has written into (UpsertConceptIn). Its
// id is a fresh uuid; the request that first needs it creates the node.
func DraftBundle(slug, title, description, version string, settings json.RawMessage) *Bundle {
	b := &Bundle{ID: newUUID(), Slug: slug, Title: title, Description: description, OKFVersion: version, Settings: settings}
	if len(settings) == 0 {
		b.Settings = json.RawMessage(`{}`)
	}
	if version == "" {
		b.OKFVersion = "0.3"
	}
	return b
}

// CreateBundle stores a new bundle and records its row in the same request —
// the admin API's way; it never updates. A slug that is taken is refused
// here, not typed: the service answers ErrExists before it comes to that.
func (r *Repo) CreateBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage, audit *AuditRow) (*Bundle, error) {
	b := DraftBundle(slug, title, description, version, settings)
	w := newWrite("create_bundle")
	f := w.bundleParams(b.ID, slug, title, description, version, settings)
	w.Lookup("c", helixdb.LabelBundle, "slug", f.slug)
	w.Create("n", "c", helixdb.LabelBundle, f.props())
	w.Project("made", "n", propCreatedAt, propUpdatedAt)
	if audit != nil {
		w.CounterIf("n", helixdb.AuditCounter)
		w.AuditIf("n", *audit, b, slug, audit.Extra)
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return nil, opErr("create bundle", err)
	}
	if !ans.Has("n") {
		return nil, fmt.Errorf("create bundle: slug %s is taken", slug)
	}
	if err := b.readTimes(ans, "made", ""); err != nil {
		return nil, fmt.Errorf("create bundle: %w", err)
	}
	return b, nil
}

// GetBundle returns the bundle by slug.
func (r *Repo) GetBundle(ctx context.Context, slug string) (*Bundle, error) {
	row, found, err := r.One(ctx, helixdb.LabelBundle, "slug", slug,
		"id", "slug", propTitle, propDescription, "okf_version", "settings", propCreatedAt, propUpdatedAt)
	if err != nil {
		return nil, opErr("get bundle", err)
	}
	if !found {
		return nil, ErrNotFound
	}
	b, err := bundleRow(row)
	if err != nil {
		return nil, fmt.Errorf("get bundle: %w", err)
	}
	return b, nil
}

// ListBundles returns every bundle with its counts — the concepts under it,
// its chunks, among them the ones indexed for the model and the ones pending
// for it — by slug, in ONE request. The counts are the engine's: a
// groupCount over the traversal bundle → concept, and over bundle → concept
// → chunk → the chunk's concept for the chunks, the pending and the indexed
// ones, by the concept's `bundle_id` — an object a bundle, never a concept's
// id over the wire — and the waiting episodes by the episode's `bundle_id`. A bundle nothing hangs under has no object: zero. model
// is the configured embedding identity, "" without a provider — then only a
// missing vector is pending, as in CountPendingChunks, which the status of
// one bundle still asks alone. Every entry starts from the label under the
// honest bound (listing.go) — the engine names a read of a whole label an
// unbounded scan, and is quiet under a limit; more than maxListing bundles
// is ErrListingBounded, never a cut listing.
func (r *Repo) ListBundles(ctx context.Context, model string) ([]BundleWithCount, error) {
	const op = "list bundles"
	q := helix.ReadQuery("list_bundles")
	// The limit stands before the order: the engine is quiet under a limit
	// that bounds what it reads (measured 2026-12-07), and an order first
	// reads the whole label to sort it. The first listingLimit nodes of a
	// label within the bound are the whole label, so the order is today's.
	q.VarAs("bundles", helix.G().NWithLabel(helixdb.LabelBundle).Limit(listingLimit).OrderBy("slug", helix.OrderAsc).
		ValueMap("id", "slug", propTitle, propDescription, "okf_version", "settings", propCreatedAt, propUpdatedAt))
	under := func() *helix.Traversal {
		return helix.G().NWithLabel(helixdb.LabelBundle).Limit(listingLimit).Out(helixdb.EdgeHasConcept)
	}
	q.VarAs("concepts", under().GroupCount("bundle_id"))
	chunksOf := func() *helix.Traversal {
		return under().Out(helixdb.EdgeHasChunk).In(helixdb.EdgeHasChunk)
	}
	// The rule is applied on the chunk, before the way back to its concept:
	// after In the nodes are the concepts, and a concept owns no vector. The
	// parameter is declared once and named twice: the client refuses a
	// duplicate ("helix Serialization error: model: helix: duplicate parameter").
	m := q.ParamString("model", model)
	chunksWhere := func(rule helix.Predicate) *helix.Traversal {
		return under().Out(helixdb.EdgeHasChunk).Where(rule).In(helixdb.EdgeHasChunk)
	}
	q.VarAs("pending", chunksWhere(pendingFor(model, m)).GroupCount("bundle_id"))
	q.VarAs("chunks", chunksOf().GroupCount("bundle_id"))
	q.VarAs("indexed", chunksWhere(helix.PredNot(pendingFor(model, m))).GroupCount("bundle_id"))
	// The waiting episodes are counted off the label, as CountWaitingEpisodes
	// reads them — a bundle's own queue is its bundle_id on the episode —
	// never through a traversal a bundle.
	q.VarAs("waiting", helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceEq("pending", true)).GroupCount("bundle_id"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("bundles", "concepts", "pending", "chunks", "indexed", "waiting"), &out); err != nil {
		return nil, opErr(op, err)
	}
	rows, err := Rows(out["bundles"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	rows, err = bounded(op, helixdb.LabelBundle, rows)
	if err != nil {
		return nil, err
	}
	concepts, err := grouped(out["concepts"])
	if err != nil {
		return nil, fmt.Errorf("%s: the concepts' counts: %w", op, err)
	}
	pending, err := grouped(out["pending"])
	if err != nil {
		return nil, fmt.Errorf("%s: the pending counts: %w", op, err)
	}
	chunks, err := grouped(out["chunks"])
	if err != nil {
		return nil, fmt.Errorf("%s: the chunks' counts: %w", op, err)
	}
	indexed, err := grouped(out["indexed"])
	if err != nil {
		return nil, fmt.Errorf("%s: the indexed counts: %w", op, err)
	}
	waiting, err := grouped(out["waiting"])
	if err != nil {
		return nil, fmt.Errorf("%s: the waiting episodes' counts: %w", op, err)
	}
	list := make([]BundleWithCount, 0, len(rows))
	for i := range rows {
		b, err := bundleRow(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		list = append(list, BundleWithCount{Bundle: *b, Concepts: concepts[b.ID], Pending: pending[b.ID], Chunks: chunks[b.ID], Indexed: indexed[b.ID],
			Waiting: waiting[b.ID]})
	}
	return list, nil
}

// grouped decodes a groupCount's answer: one object a value of the grouped
// property, with its count — the count of each value.
func grouped(raw json.RawMessage) (map[string]int64, error) {
	rows, err := Rows(raw)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for i := range rows {
		out[rows[i].Str("bundle_id")] = rows[i].Int64("count")
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DeleteBundle removes a bundle with everything that hangs under it — its
// concepts with their chunks, versions, files and links, its episodes — and
// records its row in the same request: a row that cannot be written takes
// the deletion back with it. The row is written before the bundle's own node
// goes, so it never stands on a lane outliving its drop. An unknown slug is
// ErrNotFound, and nothing else of the graph is touched: the audit rows and
// the Tag nodes outlive the bundle.
func (r *Repo) DeleteBundle(ctx context.Context, slug string, audit *AuditRow) error {
	w := newWrite("delete_bundle")
	w.Lookup("b", helixdb.LabelBundle, "slug", w.Str("bundle_slug", slug))
	// What hangs under the bundle goes by what exists when the entry runs:
	// the children of its concepts first, then the concepts, then the episodes.
	for _, e := range []struct{ name, edge string }{
		{"chunks", helixdb.EdgeHasChunk}, {"versions", helixdb.EdgeHasVersion},
	} {
		w.When(e.name, "b", helix.G().N(helix.NodeVar("b")).Out(helixdb.EdgeHasConcept).Out(e.edge).Drop())
	}
	w.When("concepts", "b", helix.G().N(helix.NodeVar("b")).Out(helixdb.EdgeHasConcept).Drop())
	w.When("episodes", "b", helix.G().N(helix.NodeVar("b")).Out(helixdb.EdgeHasEpisode).Drop())
	if audit != nil {
		w.CounterIf("b", helixdb.AuditCounter)
		w.AuditIf("b", *audit, &Bundle{Slug: slug}, slug, audit.Extra)
	}
	w.DropNodes("gone", "b", "b")
	ans, err := r.Send(ctx, w)
	if err != nil {
		return opErr("delete bundle", err)
	}
	if !ans.Has("b") {
		return ErrNotFound
	}
	return nil
}
