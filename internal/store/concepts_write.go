package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// The concept write: read–decide–write in one request (doc.go, rule 5).
//
// The READ sees the concept, in one snapshot — and not the chunks: no
// vector crosses the wire to decide anything. The client decides on it:
// the version the lanes are guarded by. The WRITE is one request whose
// lanes are judged inside it, on what
// stands when it runs — the key, the version the read saw, the lease rule of
// journal 021, and the chunks: each chunk row takes ONE stored chunk of the
// lane's with its heading and text — kept as it stands, vector, model and
// flag with it, under the row's ordinal — or, when none is left to take, a
// new pending node is made for it; what no row took is dropped. So a write
// that changed nothing under it writes nothing, and a write whose lane went
// stale is read again and sent again, a bounded number of times.
//
//	n    the create lane: nothing under the key, and a bundle to hang it in —
//	     carried by a request whose read found nothing under the key alone
//	u    the rows at the version the read saw — for a checked write and an
//	     unchecked one alike (the guard the row lock was: two writers that read
//	     one version cannot both write v+1)
//	uch  the rows of u with another content hash, at the expected version when
//	     one was expected, that the lease rule lets through: the write
//	usame the rows of u with the sent hash at the expected version: no-op
//	upast the rows of u with the sent hash past the expected version: the
//	     retried write whose answer was lost — a no-op with the stored version
//
// What hangs under the concept is dropped through the relationship streams of
// the lane's node, never by ids from the read: a re-send converges. The
// chunks go last among them, each the node no row took (conceptWrite's
// `under`). An edge is removed alone (DropEdges), a child node with its
// relationships (DropChildren). The audit rows are the last entries, under
// their lanes.

// conceptPlan is what the client decides on the read: the rows the request
// carries and the lanes it has.
type conceptPlan struct {
	read   int  // the version the read saw, 0 when the concept is missing
	alike  bool // the new chunking is the stored one: the changed lane leaves every chunk node as it stands
	create bool // the request carries the create lane: no version is expected and the read found nothing under the key
	// chunks are the rows no stored chunk answers: a new pending node each.
	// take are the rows that take a stored chunk — by its heading and text,
	// in the request — and kept the stored ordinals that stay as they stand,
	// marked by nobody. The create lane stands only when the read found
	// nothing, so no row of it has a stored twin: it carries chunks alone.
	chunks, take []map[string]any
	kept         []int64
	links        []map[string]any
	tags         []map[string]any
	cites        []map[string]any
	linkPaths    []string // the distinct targets of its links, sorted
	// normalise is the repository's own (Repo.SetNormalisedWords): with the
	// word search's opt-in normalisation on, every chunk row carries its
	// `text_norm` (fts_norm.go).
	normalise bool
	// createdAt is the stored node's when it carries one: a concept
	// rewritten into a Task takes it as its default rank (P3g).
	createdAt *time.Time
}

// plan decides, for a write of c under o, what the request carries.
//
// plan is what one write of the concept will ask: read beside the stored
// concept. normalise is the repository's setting of the word search
// (Repo.SetNormalisedWords): on, every chunk carries its `text_norm`.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func plan(c *Concept, o WriteOptions, rd conceptRead, slug string, normalise bool) *conceptPlan {
	p := &conceptPlan{normalise: normalise, createdAt: rd.createdAt}
	if rd.found {
		p.read = rd.version
	}
	// The new chunking against the stored one. A row on the ordinal of a
	// stored chunk, with its heading and its text, stays as it stands: no
	// row, no mark. Another row with a stored twin takes its node — by the
	// heading and the text, inside the request — and a row without one is a
	// new pending node. `queued` is the place in the indexer's page a row
	// has while it is pending: a new node's from its write, a kept pending
	// one's from this write, since its ordinal may have moved (chunks.go).
	key := slug + "/" + c.Path
	stored := make(map[int]storedChunk, len(rd.chunks))
	for _, s := range rd.chunks {
		stored[s.ord] = s
	}
	stays := make(map[int]bool, len(o.Chunks))
	for _, ch := range o.Chunks {
		if s, ok := stored[ch.Ord]; ok && s.heading == ch.Heading && s.text == ch.Text {
			stays[ch.Ord] = true
		}
	}
	taken := map[int]bool{}
	for _, ch := range o.Chunks {
		if stays[ch.Ord] {
			continue
		}
		row := map[string]any{"ord": int64(ch.Ord), "heading": ch.Heading, propText: ch.Text, "queued": queuedOf(key, ch.Ord)}
		if p.normalise {
			row[PropTextNorm] = normChunkText(ch.Heading, ch.Text)
		}
		// The twin: the first stored chunk of the text, by ordinal, that no
		// row stays on and no row took — a stored node answers one row.
		from := -1
		for ord, s := range stored {
			if !stays[ord] && !taken[ord] && s.heading == ch.Heading && s.text == ch.Text && (from < 0 || ord < from) {
				from = ord
			}
		}
		if from < 0 {
			p.chunks = append(p.chunks, row)
			continue
		}
		taken[from] = true
		p.take = append(p.take, row)
	}
	// Every row stays and nothing is stored besides: the chunking is the
	// stored one, and the changed lane sends no row and marks no node.
	p.alike = rd.found && len(stays) == len(stored) && len(stored) == len(o.Chunks)
	// The create lane is carried only when no expected version is given —
	// and only when the read found nothing under the key. A concept the read
	// found is written by the update lane alone: the create lane would stand
	// beside it and be refused, its rows walked for nothing. A concept
	// removed between the read and the write is read again, and made by the
	// lane then (interpret's again) — one round more.
	p.create = o.ExpectedVersion <= 0 && !rd.found
	for _, ord := range slices.Sorted(maps.Keys(stays)) {
		p.kept = append(p.kept, int64(ord))
	}
	// Links: one per (kind, target), each with the key its target is looked
	// up by; a target of another bundle is never found, so never an edge.
	seenLink := map[string]bool{}
	for _, l := range o.Links {
		k := l.Kind + "\x00" + l.Path
		if seenLink[k] {
			continue
		}
		seenLink[k] = true
		p.links = append(p.links, map[string]any{propKey: slug + "/" + l.Path, propKind: l.Kind})
		if !slices.Contains(p.linkPaths, l.Path) {
			p.linkPaths = append(p.linkPaths, l.Path)
		}
	}
	slices.Sort(p.linkPaths)
	for _, tag := range slices.Compact(slices.Sorted(slices.Values(c.Tags))) {
		p.tags = append(p.tags, map[string]any{propName: tag})
	}
	for _, id := range o.DerivedFrom {
		p.cites = append(p.cites, map[string]any{"ids": []int64{id}})
	}
	return p
}

// UpsertConcept inserts the concept, or — when its content hash changed —
// stores a new version of it; unchanged content is left alone. The actor is
// recorded on the version node. It is UpsertConceptIf with no condition.
func (r *Repo) UpsertConcept(ctx context.Context, c *Concept, actor string) (UpsertConceptResult, error) {
	return r.UpsertConceptIf(ctx, c, actor, WriteOptions{})
}

// UpsertConceptIfVersion is UpsertConcept for a caller that has read the
// concept: a positive expectedVersion must be the stored one, and zero
// means the concept must not exist yet — each is a VersionConflictError
// otherwise.
func (r *Repo) UpsertConceptIfVersion(ctx context.Context, c *Concept, actor string, expectedVersion int) (UpsertConceptResult, error) {
	return r.UpsertConceptIf(ctx, c, actor, WriteOptions{ExpectedVersion: expectedVersion, MustNotExist: expectedVersion == 0})
}

// UpsertConceptIf is UpsertConcept under WriteOptions: one request from one
// read. A write of unchanged content at or past the version the caller read
// is a no-op that answers the stored version; unchanged content below that
// version is a conflict, as is changed content at any other version. The
// bundle must be stored: a bundle nobody wrote into yet is UpsertConceptIn.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (r *Repo) UpsertConceptIf(ctx context.Context, c *Concept, actor string, o WriteOptions) (UpsertConceptResult, error) {
	slug, err := r.bundleSlug(ctx, c.BundleID)
	if err != nil {
		return UpsertConceptResult{}, err // ErrNotFound: an answer, never prefixed
	}
	return r.writeConcept(ctx, c, &Bundle{ID: c.BundleID, Slug: slug}, false, actor, o)
}

// UpsertConceptIn is UpsertConceptIf into the bundle b — stored or not: when
// nothing stands under b's slug, the request creates the bundle itself, with
// b's id and metadata, and hangs the concept in it. A refused write leaves
// no empty bundle behind. A bundle that another request made meanwhile under
// the same slug is the one written into — that is the draft's case, a bundle
// no request has stored yet (CreatedAt is zero, as in the service's
// bundleForWrite). A bundle the caller read as stored is written into as it
// is: no request asks whether it stands.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (r *Repo) UpsertConceptIn(ctx context.Context, c *Concept, b *Bundle, actor string, o WriteOptions) (UpsertConceptResult, error) {
	return r.writeConcept(ctx, c, b, b.CreatedAt.IsZero(), actor, o)
}

// writeRounds bounds the read–decide–write: a lane that went stale because
// another writer moved the concept is read again and sent again this many
// times; then the write answers the conflict it is.
const writeRounds = 4

//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (r *Repo) writeConcept(ctx context.Context, c *Concept, b *Bundle, draft bool, actor string, o WriteOptions, opts ...SendOption) (UpsertConceptResult, error) {
	var last int
	for range writeRounds {
		if draft {
			// The bundle may stand by now: another request's, under the slug.
			row, found, err := r.One(ctx, helixdb.LabelBundle, "slug", b.Slug, "id")
			if err != nil {
				return UpsertConceptResult{}, opErr("upsert concept", err)
			}
			if found {
				b, draft = &Bundle{ID: row.Str("id"), Slug: b.Slug}, false
			}
		}
		rd, err := r.readConceptOf(ctx, b.Slug+"/"+c.Path)
		if err != nil {
			return UpsertConceptResult{}, opErr("upsert concept", err)
		}
		p := plan(c, o, rd, b.Slug, r.norm)
		last = p.read
		ans, err := r.Send(ctx, conceptWrite(c, b, draft, actor, o, p), opts...)
		if err != nil && isRace(err) {
			continue // a create that lost the unique index: read again
		}
		if err != nil {
			return UpsertConceptResult{}, fmt.Errorf("upsert concept: %w", err)
		}
		res, answer, again := interpret(ans, c, o, p)
		if !again {
			return res, answer
		}
	}
	return UpsertConceptResult{}, &VersionConflictError{Path: c.Path, Stored: last, meanwhile: true}
}

// isRace reports whether err is a create that lost a unique index to another
// request: nothing committed, and the next read sees what that request made.
func isRace(err error) bool {
	taken, ok := errors.AsType[*UniqueViolationError](mapErr(err))
	return ok && (taken.Index == helixdb.IdxConceptKey || taken.Index == helixdb.IdxBundleSlug || taken.Index == helixdb.IdxTagName)
}

// conceptWrite is the one request of a content write: the bundle, the
// concept by its key, and the lanes — each under the one before it.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func conceptWrite(c *Concept, b *Bundle, draft bool, actor string, o WriteOptions, p *conceptPlan) *writeBatch {
	w := newWrite("upsert_concept")
	f := w.bundleParams(b.ID, b.Slug, b.Title, b.Description, b.OKFVersion, b.Settings)
	path := w.Str(propPath, c.Path)
	key := w.Str(propKey, b.Slug+"/"+c.Path)
	w.Lookup("b", helixdb.LabelBundle, "slug", f.slug)
	if draft && o.ExpectedVersion <= 0 {
		// Only a request that can create the concept makes the bundle.
		w.Create("bn", "b", helixdb.LabelBundle, f.props())
	}
	// The concept, by its key: the arbiter of every lane.
	w.Lookup("cn", helixdb.LabelConcept, propKey, key)
	w.Project("cr", "cn", propID, propVersion, "content_hash")

	content := w.Str(propContent, c.Content)
	hash := w.Str("content_hash", c.ContentHash)
	common := helix.Props{
		helix.Prop(propType, w.Str(propType, c.Type)), helix.Prop(propTitle, w.Str(propTitle, c.Title)),
		helix.Prop(propDescription, w.Str(propDescription, c.Description)), helix.Prop(propStatus, w.Str(propStatus, c.Status)),
		helix.Prop("stale_malformed", w.Bool("stale_malformed", c.StaleMalformed)),
		helix.Prop("superseded_by", w.Str("superseded_by", c.SupersededBy)), helix.Prop("trust_tier", w.Str("trust_tier", c.TrustTier)),
		helix.Prop("frontmatter", w.Str("frontmatter", string(c.Frontmatter))), helix.Prop("body", w.Str("body", c.Body)),
		helix.Prop(propContent, content), helix.Prop("content_hash", hash),
	}
	next := w.I64("new_version", int64(p.read+1))
	read := w.I64("read_version", int64(p.read))
	who := w.Str("actor", actor)
	var tags, linkPaths, staleAfter, expected *helix.ParamRef
	if len(c.Tags) > 0 {
		tags = new(w.Strs("tags", c.Tags))
	}
	if len(p.linkPaths) > 0 {
		linkPaths = new(w.Strs("link_paths", p.linkPaths))
	}
	if c.StaleAfter != nil {
		staleAfter = new(w.I64("stale_after", Millis(*c.StaleAfter)))
	}
	if o.ExpectedVersion > 0 {
		expected = new(w.I64("expected_version", int64(o.ExpectedVersion)))
	}

	// What hangs under the concept, written from the lane's node. On the
	// create lane every chunk is a new node. replaced: the lane stands on a
	// stored concept — when the new chunking is the stored one every node
	// stays as it stands (no row, no mark, nothing dropped); otherwise a
	// row takes ONE stored chunk with its heading and text and keeps it as
	// it stands.
	under := func(lane string, replaced bool) {
		var untaken helix.ParamRef // the ordinal of a stored chunk no row has taken
		w.When("version_"+lane, lane, helix.G().N(helix.NodeVar(lane)).AddN(helixdb.LabelVersion, helix.Props{
			helix.Prop(propVersion, next), helix.Prop(propContent, content), helix.Prop("content_hash", hash),
			helix.Prop("actor", who), helix.Prop(propCreatedAt, helix.ExprTimestamp()),
		}))
		w.Edge("version_edge_"+lane, "version_"+lane, lane, helixdb.EdgeHasVersion, "version_"+lane, nil)
		chunkProps := helix.Props{
			helix.Prop("ord", helix.ExprParam("ord")), helix.Prop("heading", helix.ExprParam("heading")),
			helix.Prop(propText, helix.ExprParam(propText)), helix.Prop("pending", helix.ExprVal(true)),
			helix.Prop("queued", helix.ExprParam("queued")),
		}
		if p.normalise {
			chunkProps = append(chunkProps, normProp(p.normalise)...)
		}
		if !replaced {
			// The create lane stands only on a read that found nothing: no
			// row has a stored twin, so every row is a new node.
			w.Children("chunk_rows", lane, helixdb.LabelChunk, helixdb.EdgeHasChunk, chunkProps)
		} else if !p.alike {
			// The stored chunks are marked untaken first — the ordinal taken
			// away — and the rows take theirs back: the first chunk of the
			// lane's with the row's heading and text that nobody took, kept
			// with its vector, its model and its flag, under the row's
			// ordinal (a pending one's place in the indexer's page with it);
			// a row that finds none gets a new pending node. So no vector
			// crosses the wire twice, and a text that stands twice is taken
			// by two rows, once each.
			untaken = w.I64("untaken", -1)
			storedChunks := helix.G().N(helix.NodeVar(lane)).Out(helixdb.EdgeHasChunk)
			if len(p.kept) > 0 {
				// A row that stays on its ordinal keeps its node out of the
				// match: the node is not marked, so no row takes it.
				w.I64s("kept_ords", p.kept)
				storedChunks = storedChunks.Where(helix.PredNot(helix.PredIsInExpr("ord", helix.ExprParam("kept_ords"))))
			}
			w.When("untake", lane, storedChunks.SetProperty("ord", untaken))
			w.Each("take_rows", func(bd *writeBody) {
				bd.When("take", lane, helix.G().N(helix.NodeVar(lane)).Out(helixdb.EdgeHasChunk).
					Where(helix.PredAnd(helix.PredEq("ord", untaken),
						helix.PredEq("heading", helix.ExprParam("heading")), helix.PredEq(propText, helix.ExprParam(propText)))).Limit(1))
				bd.When("takesord", "take", helix.G().N(helix.NodeVar("take")).SetProperty("ord", helix.ExprParam("ord")))
				bd.When("takesplace", "take", helix.G().N(helix.NodeVar("take")).Where(helix.PredEq("pending", helix.ExprVal(true))).
					SetProperty("queued", helix.ExprParam("queued")))
				if p.normalise {
					bd.When("takesnorm", "take", helix.G().N(helix.NodeVar("take")).SetProperty(PropTextNorm, helix.ExprParam(PropTextNorm)))
				}
				bd.Unless("fresh", "take", helix.G().N(helix.NodeVar(lane)).AddN(helixdb.LabelChunk, chunkProps))
				bd.Unless("freshedge", "take", helix.G().N(helix.NodeVar(lane)).AddE(helixdb.EdgeHasChunk, helix.NodeVar("fresh"), nil))
			})
			w.Children("chunk_rows", lane, helixdb.LabelChunk, helixdb.EdgeHasChunk, chunkProps)
		}
		//
		// A lookup inside a body is under the lane, and the edge under the
		// lookup: a refused lane binds no target, and an edge whose source is
		// an empty stream and whose target is bound would be a dangling one
		// (measured: one per found target). The bodies run for both lanes;
		// the refused one writes nothing.
		w.Each("link_rows", func(bd *writeBody) {
			bd.When("t", lane, helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq(propKey, helix.ExprParam(propKey))))
			bd.When("e", "t", helix.G().N(helix.NodeVar(lane)).AddE(helixdb.EdgeLinks, helix.NodeVar("t"),
				helix.Props{helix.Prop(propKind, helix.ExprParam(propKind))}))
		})
		if len(p.tags) > 0 {
			w.Each("tag_rows", func(bd *writeBody) {
				bd.When("t", lane, helix.G().NWithLabelWhere(helixdb.LabelTag, helix.SourceEq(propName, helix.ExprParam(propName))))
				bd.When("e", "t", helix.G().N(helix.NodeVar(lane)).AddE(helixdb.EdgeHasTag, helix.NodeVar("t"), nil))
			})
		}
		if o.DerivedFrom != nil {
			// The old citations hang under the episodes: the edges alone go.
			// A set that is empty empties them — the file no longer names an
			// episode — and a nil one leaves them: the caller that says
			// nothing about episodes says nothing about the edges.
			w.When("old_cites_"+lane, lane, helix.G().N(helix.NodeVar(lane)).InE(helixdb.EdgeCites).Drop())
			w.Each("cite_rows", func(bd *writeBody) {
				// An id is an episode's seq, not the engine's node id: the
				// episodes are bound by it, inside the bundle, the way the
				// links are bound by their key. A seq that is not one of the
				// bundle's binds nothing, and the edge lane under it writes
				// nothing.
				bd.When("ep", lane, helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(
					helix.SourceEq("bundle_id", f.id), helix.SourceIsIn("seq", helix.ExprParam("ids")))))
				bd.When("ce", "ep", helix.G().N(helix.NodeVar("ep")).AddE(helixdb.EdgeCites, helix.NodeVar(lane), nil))
			})
		}
		if replaced && !p.alike {
			// Last of what hangs under the lane: the chunks no row took.
			w.When("old_chunks", lane, helix.G().N(helix.NodeVar(lane)).Out(helixdb.EdgeHasChunk).
				Where(helix.PredEq("ord", untaken)).Drop())
		}
	}
	detail := func(created, changed bool, version int) map[string]any {
		d := make(map[string]any, 5)
		if o.Audit != nil {
			maps.Copy(d, o.Audit.Extra)
		}
		d["created"], d[propChanged], d[propVersion], d["hash"] = created, changed, version, c.ContentHash
		return d
	}
	// The arrays the for_each bodies walk, each declared once.
	obj := func(fields map[string]helix.QueryParamType) helix.QueryParamType {
		return helix.ParamTypeObjectFields(fields)
	}
	chunkFields := map[string]helix.QueryParamType{
		"ord": helix.ParamTypeI64(), "heading": helix.ParamTypeString(), propText: helix.ParamTypeString(),
		"queued": helix.ParamTypeString()}
	if p.normalise {
		chunkFields[PropTextNorm] = helix.ParamTypeString()
	}
	w.Rows("chunk_rows", p.chunks, obj(chunkFields))
	w.Rows("take_rows", p.take, obj(chunkFields))
	w.Rows("link_rows", p.links, obj(map[string]helix.QueryParamType{propKey: helix.ParamTypeString(), propKind: helix.ParamTypeString()}))
	w.Rows("tag_rows", p.tags, obj(map[string]helix.QueryParamType{propName: helix.ParamTypeString()}))
	w.Rows("cite_rows", p.cites, obj(map[string]helix.QueryParamType{"ids": helix.ParamTypeArray(helix.ParamTypeI64())}))

	// The tag nodes, one per tag, before anything hangs from them: a tag
	// that stands is looked up, a new one is created by its lane. Two first
	// writers of one tag are decided by the unique index, and the loser is
	// read again (isRace).
	for i := range p.tags {
		name := w.Str("tag_name_"+strconv.Itoa(i), p.tags[i][propName].(string))
		w.Lookup("tag_"+strconv.Itoa(i), helixdb.LabelTag, propName, name)
		w.Unless("new_tag_"+strconv.Itoa(i), "tag_"+strconv.Itoa(i), helix.G().AddN(helixdb.LabelTag, helix.Props{helix.Prop(propName, name)}))
	}

	// The create lane: nothing under the key, and a bundle that stands — in
	// a request whose read found nothing there (plan's create).
	if p.create {
		if draft {
			w.Unless("cx", "cn", Of("bn"))
		} else {
			w.Unless("cx", "cn", Of("b", helix.PredEq("id", f.id)))
		}
		props := append(helix.Props{
			helix.Prop(propKey, key), helix.Prop("bundle", f.slug), helix.Prop("bundle_id", f.id), helix.Prop(propPath, path),
		}, common...)
		props = append(props, helix.Prop(propVersion, next), helix.Prop("created_by", who),
			helix.Prop(propCreatedAt, helix.ExprTimestamp()), helix.Prop(propUpdatedAt, helix.ExprTimestamp()))
		if tags != nil {
			props = append(props, helix.Prop("tags", *tags))
		}
		if staleAfter != nil {
			props = append(props, helix.Prop("stale_after", *staleAfter))
		}
		if linkPaths != nil {
			props = append(props, helix.Prop("link_paths", *linkPaths))
		}
		props = append(props, taskRankProps(c, w, true)...) // a Task's rank (task_rank.go, P3g)
		w.When("n", "cx", helix.G().AddN(helixdb.LabelConcept, props))
		w.Edge("ce", "n", "cx", helixdb.EdgeHasConcept, "n", nil)
		under("n", false)
		if o.Audit != nil {
			w.CounterIf("n", helixdb.AuditCounter)
			w.AuditIf("n", *o.Audit, b, c.Path, detail(true, true, p.read+1))
		}
	}

	if o.MustNotExist {
		return w // a creation only: nothing else may write
	}
	// The rows at the version the read saw.
	w.When("u", "cn", Of("cn", helix.PredEq(propVersion, read)))
	same := []helix.Predicate{helix.PredEq("content_hash", hash)}
	if expected != nil {
		same = append(same, helix.PredEq(propVersion, *expected))
	}
	// Unchanged at the expected version: nothing but the row.
	w.When("usame", "u", Of("u", same...))
	if o.Audit != nil {
		w.CounterIf("usame", helixdb.AuditCounter)
		w.AuditIf("usame", *o.Audit, b, c.Path, detail(false, false, p.read))
	}
	// Unchanged, past the expected version: the write whose answer was lost.
	if expected != nil {
		w.When("upast", "u", Of("u", helix.PredEq("content_hash", hash), helix.PredGt(propVersion, *expected)))
		if o.Audit != nil {
			w.CounterIf("upast", helixdb.AuditCounter)
			w.AuditIf("upast", *o.Audit, b, c.Path, detail(false, false, p.read))
		}
	}
	// The changed write, and its lease rule (journal 021).
	w.When("uch", "u", Of("u", laneGuard(o, append([]helix.Predicate{helix.PredNeq("content_hash", hash)}, same[1:]...)...)...))
	w.DropEdges("old_links", "uch", "uch", helixdb.EdgeLinks)
	w.DropEdges("old_tags", "uch", "uch", helixdb.EdgeHasTag)
	sets := append(helix.Props{
		helix.Prop(propVersion, next), helix.Prop(propUpdatedAt, helix.ExprTimestamp()),
	}, common...)
	if tags != nil {
		sets = append(sets, helix.Prop("tags", *tags))
	}
	if staleAfter != nil {
		sets = append(sets, helix.Prop("stale_after", *staleAfter))
	}
	if linkPaths != nil {
		sets = append(sets, helix.Prop("link_paths", *linkPaths))
	}
	var removes []string
	if tags == nil {
		removes = append(removes, "tags")
	}
	if staleAfter == nil {
		removes = append(removes, "stale_after")
	}
	if linkPaths == nil {
		removes = append(removes, "link_paths")
	}
	sets = append(sets, taskRankProps(c, w, false)...) // only a rank the file names
	w.Set("set", "uch", "uch", sets, removes...)
	if c.Type == okf.TaskType && c.Rank == nil && p.createdAt != nil {
		// A concept rewritten into a Task gets its default rank in the same
		// write — the creation's instant, as the create lane gives it
		// (task_rank.go, P3g): a task without a rank is on no page of the queue.
		// Guarded by "no rank yet": one set meanwhile — a reorder's — stays.
		w.When("ur", "set", Of("set", helix.PredNot(helix.PredHasKey(taskRank))))
		w.Set("rk", "ur", "ur", helix.Props{helix.Prop(taskRank, w.I64("rank_r", Millis(*p.createdAt)))})
	}
	under("uch", true)
	if o.Audit != nil {
		w.CounterIf("uch", helixdb.AuditCounter)
		w.AuditIf("uch", *o.Audit, b, c.Path, detail(false, true, p.read+1))
	}
	if draft && o.ExpectedVersion <= 0 {
		// The bundle this request made goes when the concept was not written:
		// a refused write leaves no empty bundle behind.
		w.Unless("undo_bundle", "n", helix.G().N(helix.NodeVar("bn")).Drop())
	}
	return w
}

// interpret reads the answer of a content write: which lane wrote, and —
// when none did — which answer that is. again says the lane went stale: read
// again and send again.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func interpret(ans *Answer, c *Concept, o WriteOptions, p *conceptPlan) (res UpsertConceptResult, err error, again bool) {
	id := func(lane string) int64 {
		v, _ := ans.ID(lane)
		return v
	}
	switch {
	case ans.Has("n"):
		res = UpsertConceptResult{ID: id("n"), Changed: true, Version: 1, Created: true}
	case ans.Has("uch"):
		res = UpsertConceptResult{ID: id("uch"), Changed: true, Version: p.read + 1}
	case ans.Has("usame"), ans.Has("upast"):
		res = UpsertConceptResult{ID: id("usame"), Changed: false, Version: p.read}
		if ans.Has("upast") {
			res.ID = id("upast")
		}
	default:
		var stored int
		if row, found, err := ans.Row("cr"); err != nil {
			return UpsertConceptResult{}, fmt.Errorf("upsert concept: %w", err), false
		} else if found {
			stored = row.Int(propVersion)
		}
		if !ans.Has("cn") {
			if o.ExpectedVersion > 0 {
				return UpsertConceptResult{}, &VersionConflictError{Path: c.Path, Expected: o.ExpectedVersion}, false
			}
			if !ans.Has("b") && !ans.Has("bn") {
				return UpsertConceptResult{}, ErrNotFound, false // the bundle is gone
			}
			return UpsertConceptResult{}, nil, true // nothing under the key now: made or removed meanwhile — read again
		}
		if o.MustNotExist {
			return UpsertConceptResult{}, &VersionConflictError{Path: c.Path, Stored: stored, MustNotExist: true}, false
		}
		if stored != p.read {
			return UpsertConceptResult{}, nil, true // moved on since the read
		}
		if o.ExpectedVersion > 0 && stored != o.ExpectedVersion {
			return UpsertConceptResult{}, &VersionConflictError{Path: c.Path, Stored: stored, Expected: o.ExpectedVersion}, false
		}
		return UpsertConceptResult{}, ErrLeaseHeld, false // everything else passed: the lease rule refused
	}
	return res, nil, false
}

// normProp is the one property a chunk's node carries only under the word
// search's opt-in normalisation (fts_norm.go): its `text_norm`.
func normProp(on bool) helix.Props {
	if !on {
		return nil
	}
	return helix.Props{helix.Prop(PropTextNorm, helix.ExprParam(PropTextNorm))}
}
