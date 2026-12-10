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

// The concept write: read, decide, write in one request (doc.go, rule 5).
//
// The read sees the concept in one snapshot, and not the chunks: no vector
// crosses the wire to decide anything. The request judges its lanes on what
// stands when it runs: the key, the version the read saw, the lease rule
// and the chunks.
//
// 	n       the create lane: nothing under the key, and a bundle to hang it in
// 	u       the rows at the version the read saw, for a checked write and an
// 	        unchecked one alike: two writers that read one version cannot both
// 	        write v+1
// 	ouch     the rows of u with another content hash, at the expected version
// 	        when one was expected, that the lease rule lets through
// 	usame   the rows of u with the sent hash at the expected version: no-op
// 	upast   the rows of u with the sent hash past the expected version: the
// 	        retried write whose answer was lost — a no-op with the stored version
//
// A write that changed nothing under it writes nothing. A write whose lane
// went stale is read again and sent again, a bounded number of times
// (writeRounds).
//
// What hangs under the concept is dropped through the relationship streams of
// the lane's node, never by ids from the read: a resend converges. The chunks
// go last among them, each the node no row took. An edge is removed alone
// (DropEdges), a child node with its relationships (DropChildren). The audit
// rows are the last entries, under their lanes.

// conceptPlan is what the client decides on the read: the rows the request
// carries and the lanes it has.
type conceptPlan struct {
	read   int  // the version the read saw, 0 when the concept is missing
	alike  bool // the new chunking is the stored one: the changed lane leaves every chunk node as it stands
	create bool // the request carries the create lane: no version is expected and the read found nothing under the key
	// chunks are the rows no stored chunk answers: a new pending node each.
	// take are the rows that take a stored chunk, by its heading and text,
	// inside the request. The create lane is carried only by a read that found
	// nothing, so it has chunks alone.
	chunks, take []map[string]any
	kept         []int64
	links        []map[string]any
	tags         []map[string]any
	linkPaths    []string // the distinct targets of its links, sorted
	// normalise is the repository's (Repo.SetNormalisedWords): on, every chunk
	// row carries its `text_norm` (fts_norm.go).
	normalise bool
	// createdAt is the stored node's when it carries one: a concept
	// rewritten into a Task takes it as its default rank.
	createdAt *time.Time
}

// plan decides, for a write of c under o, what the request carries.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func plan(c *Concept, o WriteOptions, rd conceptRead, slug string, normalise bool) *conceptPlan {
	p := &conceptPlan{normalise: normalise, createdAt: rd.createdAt}
	if rd.found {
		p.read = rd.version
	}
	p.planChunks(slug+"/"+c.Path, o.Chunks, rd.chunks, rd.found)
	// The create lane is carried only when no version is expected and the read
	// found nothing: beside a stored concept it would be refused and its rows
	// walked for nothing.
	p.create = o.ExpectedVersion <= 0 && !rd.found
	p.addLinks(slug, o.Links)
	for _, tag := range slices.Compact(slices.Sorted(slices.Values(c.Tags))) {
		p.tags = append(p.tags, map[string]any{propName: tag})
	}
	return p
}

// planChunks sets the chunk rows the request carries and alike. A row on
// the ordinal of a stored chunk, with its heading and text, stays as it
// stands: no row, no mark. Another row with a stored twin takes its node
// inside the request; a row without one is a new pending node.
//
// `queued` is a row's place in the indexer's page while it is pending. A
// kept pending chunk gets it from this write, since its ordinal may have
// moved (chunks.go).
func (p *conceptPlan) planChunks(key string, rows []ChunkInput, storedChunks []storedChunk, found bool) {
	stored := make(map[int]storedChunk, len(storedChunks))
	for _, s := range storedChunks {
		stored[s.ord] = s
	}
	stays := staying(rows, stored)
	taken := map[int]bool{}
	for _, ch := range rows {
		if stays[ch.Ord] {
			continue
		}
		from := twinOf(stored, stays, taken, ch)
		if from < 0 {
			p.chunks = append(p.chunks, p.chunkRow(key, ch))
			continue
		}
		taken[from] = true
		p.take = append(p.take, p.chunkRow(key, ch))
	}
	p.alike = found && len(stays) == len(stored) && len(stored) == len(rows)
	p.keptOrds(stays)
}

// staying is the ordinals of the rows that stay as they stand: a row on
// the ordinal of a stored chunk, with its heading and its text.
func staying(rows []ChunkInput, stored map[int]storedChunk) map[int]bool {
	stays := make(map[int]bool, len(rows))
	for _, ch := range rows {
		if s, ok := stored[ch.Ord]; ok && s.heading == ch.Heading && s.text == ch.Text {
			stays[ch.Ord] = true
		}
	}
	return stays
}

// twinOf is the stored chunk a row takes: the first of its heading and text,
// by ordinal, that no row stays on and no row took — a stored node answers
// one row. -1 when the row has none: a new pending node.
func twinOf(stored map[int]storedChunk, stays, taken map[int]bool, ch ChunkInput) int {
	from := -1
	for ord, s := range stored {
		if !stays[ord] && !taken[ord] && s.heading == ch.Heading && s.text == ch.Text && (from < 0 || ord < from) {
			from = ord
		}
	}
	return from
}

// chunkRow is a chunk's row in the request, its `text_norm` with it when
// the repository normalises.
func (p *conceptPlan) chunkRow(key string, ch ChunkInput) map[string]any {
	row := map[string]any{"ord": int64(ch.Ord), "heading": ch.Heading, propText: ch.Text, "queued": queuedOf(key, ch.Ord)}
	if p.normalise {
		row[PropTextNorm] = normChunkText(ch.Heading, ch.Text)
	}
	return row
}

// keptOrds are the ordinals that stay as they stand, in order.
func (p *conceptPlan) keptOrds(stays map[int]bool) {
	for _, ord := range slices.Sorted(maps.Keys(stays)) {
		p.kept = append(p.kept, int64(ord))
	}
}

// addLinks is the concept's links, one per (kind, target), each with the key
// of its target: a target of another bundle is never found, so never an edge.
// A link of the kind has_note is no LINKS edge — it names the task a journal
// entry belongs to, whose HAS_NOTE edge is made under the task's guarded
// read (taskGuard) — but its path is among link_paths, so the relink pass
// finds the entry when the task is stored.
func (p *conceptPlan) addLinks(slug string, links []LinkInput) {
	seen := map[string]bool{}
	for _, l := range links {
		k := l.Kind + "\x00" + l.Path
		if seen[k] {
			continue
		}
		seen[k] = true
		if !slices.Contains(p.linkPaths, l.Path) {
			p.linkPaths = append(p.linkPaths, l.Path)
		}
		if l.Kind == okf.EdgeHasNote {
			continue
		}
		p.links = append(p.links, map[string]any{propKey: slug + "/" + l.Path, propKind: l.Kind})
	}
	slices.Sort(p.linkPaths)
}

// UpsertConcept is UpsertConceptIf with no condition: a new version, carrying
// the actor, when the content hash changed; nothing when it did not.
func (r *Repo) UpsertConcept(ctx context.Context, c *Concept, actor string) (UpsertConceptResult, error) {
	return r.UpsertConceptIf(ctx, c, actor, WriteOptions{})
}

// UpsertConceptIfVersion is UpsertConcept under a read: a positive
// expectedVersion must be the stored one, zero means the concept must not
// exist yet — a VersionConflictError otherwise.
func (r *Repo) UpsertConceptIfVersion(ctx context.Context, c *Concept, actor string, expectedVersion int) (UpsertConceptResult, error) {
	return r.UpsertConceptIf(ctx, c, actor, WriteOptions{ExpectedVersion: expectedVersion, MustNotExist: expectedVersion == 0})
}

// UpsertConceptIf is UpsertConcept under WriteOptions: one request from one
// read. Unchanged content at or past the version the caller read is a no-op
// that answers the stored version; unchanged content below it is a conflict,
// as is changed content at any other version. The bundle must be stored: one
// nobody wrote into yet is UpsertConceptIn.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (r *Repo) UpsertConceptIf(ctx context.Context, c *Concept, actor string, o WriteOptions) (UpsertConceptResult, error) {
	slug, err := r.bundleSlug(ctx, c.BundleID)
	if err != nil {
		return UpsertConceptResult{}, err // ErrNotFound: an answer, never prefixed
	}
	return r.writeConcept(ctx, c, &Bundle{ID: c.BundleID, Slug: slug}, false, actor, o)
}

// UpsertConceptIn is UpsertConceptIf into the bundle b, stored or not: when
// nothing stands under b's slug, the request creates the bundle itself, with
// b's id and metadata, and a refused write leaves no empty bundle behind. A
// bundle is a draft while its CreatedAt is zero: one that another request
// made meanwhile under the same slug is the one written into. A bundle the
// caller read as stored is written into as it is: no request asks whether it
// stands.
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
	text, err := handoffOf(&o, c, b)
	if err != nil {
		return UpsertConceptResult{}, err
	}
	for _, t := range underTasks(&o) {
		if t.ConceptID <= 0 || t.Path == "" {
			// No task stands under no id or path.
			return UpsertConceptResult{}, fmt.Errorf("upsert concept: no task of that bundle and path: %w", ErrNotFound)
		}
	}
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
		if draft && len(underTasks(&o)) > 0 {
			// No task stands in a bundle nobody wrote into. The lookup above settles a caller that
			// says draft of a stored bundle — the import, whose every request is sent that way.
			return UpsertConceptResult{}, fmt.Errorf("upsert concept: no task of that bundle and path: %w", ErrNotFound)
		}
		rd, err := r.readConceptOf(ctx, b.Slug+"/"+c.Path)
		if err != nil {
			return UpsertConceptResult{}, opErr("upsert concept", err)
		}
		if text != "" && !rd.found {
			// A handoff goes with the write that changes a stored task:
			// nothing under the key — removed meanwhile — leaves none.
			return UpsertConceptResult{}, fmt.Errorf("upsert concept: the task of the handoff is not there: %w", ErrNotFound)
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
	x := &conceptRequest{w: newWrite("upsert_concept"), c: c, b: b, draft: draft, o: o, p: p}
	x.head()
	x.params(actor)
	x.taskGuard()
	x.rows()
	x.tagNodes()
	x.createLane()
	if o.MustNotExist {
		return x.w // a creation only: nothing else may write
	}
	x.unchangedLanes()
	x.changedLane()
	return x.w
}

// conceptRequest is the one request of a content write while it is built:
// the batch, what it is written for, and the parameters the lanes read. A
// writeBatch's calls are made in the order of the request.
type conceptRequest struct {
	w                             *writeBatch
	c                             *Concept
	b                             *Bundle
	draft                         bool
	o                             WriteOptions
	p                             *conceptPlan
	f                             bundleFields
	path, key, content, hash, who helix.ParamRef
	next, read                    helix.ParamRef
	common                        helix.Props
	tags, linkPaths, staleAfter   *helix.ParamRef
	expected                      *helix.ParamRef
}

// head is the start of the request — the parameters and the lookups — and,
// when the request can create the concept, the bundle a draft makes.
func (x *conceptRequest) head() {
	w := x.w
	x.f = w.bundleParams(x.b.ID, x.b.Slug, x.b.Title, x.b.Description, x.b.OKFVersion, x.b.Settings)
	x.path = w.Str(propPath, x.c.Path)
	x.key = w.Str(propKey, x.b.Slug+"/"+x.c.Path)
	w.Lookup("b", helixdb.LabelBundle, "slug", x.f.slug)
	if x.draft && x.o.ExpectedVersion <= 0 {
		// Only a request that can create the concept makes the bundle.
		w.Create("bn", "b", helixdb.LabelBundle, x.f.props())
	}
	// The concept, by its key: the arbiter of every lane.
	w.Lookup("cn", helixdb.LabelConcept, propKey, x.key)
	w.Project("cr", "cn", propID, propVersion, "content_hash")
}

// underTasks is every task a write hangs under (WriteOptions): the one its file names first, then
// those the stored concept stands behind. Empty: an ordinary write.
func underTasks(o *WriteOptions) []UnderTask {
	if o.UnderTask == nil {
		return o.BehindTasks
	}
	return append([]UnderTask{*o.UnderTask}, o.BehindTasks...)
}

// underTask reports whether the write hangs under a task at all (underTasks).
func (x *conceptRequest) underTask() bool {
	return x.o.UnderTask != nil || len(x.o.BehindTasks) > 0
}

// taskGuard is the read a write under a task begins with (WriteOptions.UnderTask, BehindTasks): every
// task the write names, by its id — a Task of the bundle at that path — read twice, in two chains. tu
// is each task as it stands: the parent of the lanes that change nothing, for a lease never refuses an
// unchanged write (lease.go). tk is the same read under the lease rule of underTaskRule: the parent of
// the lanes that write, so one that refused the write writes nothing. In a chain a task's read hangs
// under the one before it, and a lane under the last: a write stands under every task's lease or under
// none. The lease that refused a task is read in the same request (held), one a task, for the answer to
// name the holder of the first that refused.
func (x *conceptRequest) taskGuard() {
	tasks := underTasks(&x.o)
	if len(tasks) == 0 {
		return
	}
	w := x.w
	token := x.o.ExceptLeaseOf
	if x.o.Audit != nil {
		token = x.o.Audit.TokenID
	}
	rule, refused := underTaskRule(token, x.o.AnyLeaseRefuses)
	for i, t := range tasks {
		n := strconv.Itoa(i)
		node, plain, guarded := "t"+n, "tu"+n, "tk"+n
		plainParent, guardedParent := node, node // the first read of a chain hangs under its node
		if i > 0 {
			plainParent, guardedParent = "tu"+strconv.Itoa(i-1), "tk"+strconv.Itoa(i-1)
		}
		w.Bind(node, taskNode(t.ConceptID))
		isTask := []helix.Predicate{
			helix.PredEq(propType, okf.TaskType),
			helix.PredEq("bundle", x.f.slug),
			helix.PredEq(propPath, w.Str("task_path"+n, t.Path)),
		}
		w.When(plain, plainParent, Of(node, isTask...))
		w.When(guarded, guardedParent, Of(node, append(slices.Clone(isTask), rule)...))
		w.Bind("held"+n, taskNode(t.ConceptID).
			Where(helix.PredAnd(helix.PredEq(propType, okf.TaskType), refused)).
			ValueMap(leaseHolder, leaseUntil, propPath))
	}
}

// underTaskRule is the lease rule of a write under a task (taskGuard): the
// token's that writes — the rule of a note, only the holder's token writes
// and a lease of another token refusing it, ran out or not. A writer with no
// token holds no lease, so any live lease refuses it; so does one the rule
// says any lease refuses. The second answer reads the lease that refused.
func underTaskRule(token string, anyRefuses bool) (rule, refused helix.Predicate) {
	if anyRefuses || token == "" {
		return anyLeaseRefuses(), leaseLive()
	}
	return exceptLeaseOf(token), leaseOfAnother(token)
}

// anchor is the variable a lane that writes hangs under: the concept by its key, or — under a task —
// the last task's guarded read, the one every chain runs through.
func (x *conceptRequest) anchor() string {
	if x.underTask() {
		return "tk" + strconv.Itoa(len(underTasks(&x.o))-1)
	}
	return "cn"
}

// unchangedAnchor is the variable the lanes that change nothing hang under: the concept by its key or,
// under a task, the last task's plain read — a lease never refuses an unchanged write.
func (x *conceptRequest) unchangedAnchor() string {
	if x.underTask() {
		return "tu" + strconv.Itoa(len(underTasks(&x.o))-1)
	}
	return "cn"
}

// params declares the parameters the lanes read; the optional ones only
// when the concept has them.
func (x *conceptRequest) params(actor string) {
	w, c, p, o := x.w, x.c, x.p, x.o
	x.content = w.Str(propContent, c.Content)
	x.hash = w.Str("content_hash", c.ContentHash)
	x.common = helix.Props{
		helix.Prop(propType, w.Str(propType, c.Type)), helix.Prop(propTitle, w.Str(propTitle, c.Title)),
		helix.Prop(propDescription, w.Str(propDescription, c.Description)), helix.Prop(propStatus, w.Str(propStatus, c.Status)),
		helix.Prop("stale_malformed", w.Bool("stale_malformed", c.StaleMalformed)),
		helix.Prop("superseded_by", w.Str("superseded_by", c.SupersededBy)), helix.Prop("trust_tier", w.Str("trust_tier", c.TrustTier)),
		helix.Prop("frontmatter", w.Str("frontmatter", string(c.Frontmatter))), helix.Prop("body", w.Str("body", c.Body)),
		helix.Prop(propContent, x.content), helix.Prop("content_hash", x.hash),
	}
	x.next = w.I64("new_version", int64(p.read+1))
	x.read = w.I64("read_version", int64(p.read))
	x.who = w.Str("actor", actor)
	if len(c.Tags) > 0 {
		x.tags = new(w.Strs("tags", c.Tags))
	}
	if len(p.linkPaths) > 0 {
		x.linkPaths = new(w.Strs("link_paths", p.linkPaths))
	}
	if c.StaleAfter != nil {
		x.staleAfter = new(w.I64("stale_after", Millis(*c.StaleAfter)))
	}
	if o.ExpectedVersion > 0 {
		x.expected = new(w.I64("expected_version", int64(o.ExpectedVersion)))
	}
}

// rows declares the arrays the for_each bodies walk, each declared once.
func (x *conceptRequest) rows() {
	chunkFields := map[string]helix.QueryParamType{
		"ord": helix.ParamTypeI64(), "heading": helix.ParamTypeString(), propText: helix.ParamTypeString(),
		"queued": helix.ParamTypeString()}
	if x.p.normalise {
		chunkFields[PropTextNorm] = helix.ParamTypeString()
	}
	x.w.Rows("chunk_rows", x.p.chunks, helix.ParamTypeObjectFields(chunkFields))
	x.w.Rows("take_rows", x.p.take, helix.ParamTypeObjectFields(chunkFields))
	x.w.Rows("link_rows", x.p.links, helix.ParamTypeObjectFields(map[string]helix.QueryParamType{propKey: helix.ParamTypeString(), propKind: helix.ParamTypeString()}))
	x.w.Rows("tag_rows", x.p.tags, helix.ParamTypeObjectFields(map[string]helix.QueryParamType{propName: helix.ParamTypeString()}))
}

// tagNodes is the tag nodes, one per tag, before anything hangs from them: a
// tag that stands is looked up, a new one is created by its lane. Two first
// writers of one tag are decided by the unique index (isRace).
func (x *conceptRequest) tagNodes() {
	for i := range x.p.tags {
		name := x.w.Str("tag_name_"+strconv.Itoa(i), x.p.tags[i][propName].(string))
		x.w.Lookup("tag_"+strconv.Itoa(i), helixdb.LabelTag, propName, name)
		x.w.Unless("new_tag_"+strconv.Itoa(i), "tag_"+strconv.Itoa(i), helix.G().AddN(helixdb.LabelTag, helix.Props{helix.Prop(propName, name)}))
	}
}

// createLane is the create lane: nothing under the key, and a bundle that
// stands — in a request whose read found nothing there (plan's create). On
// it every chunk is a new node.
func (x *conceptRequest) createLane() {
	if !x.p.create {
		return
	}
	w := x.w
	source := "cx" // the concept hangs under the lane's node
	switch {
	case x.underTask():
		// Under a task the lane hangs under the tasks' guarded reads; the
		// concept hangs under the bundle, as every concept does.
		w.Unless("cx", "cn", Of(x.anchor()))
		source = "b"
	case x.draft:
		w.Unless("cx", "cn", Of("bn"))
	default:
		w.Unless("cx", "cn", Of("b", helix.PredEq("id", x.f.id)))
	}
	props := append(helix.Props{
		helix.Prop(propKey, x.key), helix.Prop("bundle", x.f.slug), helix.Prop("bundle_id", x.f.id), helix.Prop(propPath, x.path),
	}, x.common...)
	props = append(props, helix.Prop(propVersion, x.next), helix.Prop("created_by", x.who),
		helix.Prop(propCreatedAt, helix.ExprTimestamp()), helix.Prop(propUpdatedAt, helix.ExprTimestamp()))
	props = append(props, x.optionalProps()...)
	props = append(props, taskRankProps(x.c, w, true)...)    // a Task's rank (task_rank.go)
	props = append(props, helix.Prop(propNearQueued, x.key)) // a new concept waits for the near pass
	w.When("n", "cx", helix.G().AddN(helixdb.LabelConcept, props))
	w.Edge("ce", "n", source, helixdb.EdgeHasConcept, "n", nil)
	x.under("n", false)
	if x.o.UnderTask != nil {
		// The node's own id orders the journal, newest last, as a note's does.
		w.When("nid", "n", helix.G().N(helix.NodeVar("n")).SetProperty("nid", helix.ExprID()))
	}
	x.noteEdge("n")
	if x.o.Audit != nil {
		w.CounterIf("n", helixdb.AuditCounter)
		w.AuditIf("n", *x.o.Audit, x.b, x.c.Path, x.detail(true, true, x.p.read+1))
	}
}

// noteEdge is the HAS_NOTE edge from the task to the concept a write under it stores: the entry of a
// journal behind its task, as a note is. It hangs under the lane, which hangs under the task's read —
// the guarded read of the task the file names, the first of the write's tasks.
func (x *conceptRequest) noteEdge(lane string) {
	if x.o.UnderTask == nil {
		return
	}
	x.w.Edge("note_edge_"+lane, lane, "tk0", helixdb.EdgeHasNote, lane, nil)
}

// optionalProps are the properties a lane writes only when the concept has
// them: its tags, its stale_after, its link_paths — none when it has none.
func (x *conceptRequest) optionalProps() helix.Props {
	var props helix.Props
	if x.tags != nil {
		props = append(props, helix.Prop("tags", *x.tags))
	}
	if x.staleAfter != nil {
		props = append(props, helix.Prop("stale_after", *x.staleAfter))
	}
	if x.linkPaths != nil {
		props = append(props, helix.Prop("link_paths", *x.linkPaths))
	}
	return props
}

// clearedProps are the properties the changed lane's set removes: the ones
// the concept no longer has.
func (x *conceptRequest) clearedProps() []string {
	var removes []string
	if x.tags == nil {
		removes = append(removes, "tags")
	}
	if x.staleAfter == nil {
		removes = append(removes, "stale_after")
	}
	if x.linkPaths == nil {
		removes = append(removes, "link_paths")
	}
	return removes
}

// detail is the audit row's detail of a lane: what the write did — created,
// changed, at which version — beside the extras the caller sent.
func (x *conceptRequest) detail(created, changed bool, version int) map[string]any {
	d := make(map[string]any, 5)
	if x.o.Audit != nil {
		maps.Copy(d, x.o.Audit.Extra)
	}
	d["created"], d[propChanged], d[propVersion], d["hash"] = created, changed, version, x.c.ContentHash
	return d
}

// under is what hangs under the lane's node, written from it: the version
// node, the chunks, the links, the tags, the citations — and last, on a
// stored concept whose chunking changed, the chunks no row took.
func (x *conceptRequest) under(lane string, replaced bool) {
	w, p := x.w, x.p
	version := helix.Props{
		helix.Prop(propVersion, x.next), helix.Prop(propContent, x.content), helix.Prop("content_hash", x.hash),
		helix.Prop("actor", x.who), helix.Prop(propCreatedAt, helix.ExprTimestamp()),
	}
	if x.o.Imported {
		version = append(version, helix.Prop(propImported, helix.ExprVal(true)))
	}
	w.When("version_"+lane, lane, helix.G().N(helix.NodeVar(lane)).AddN(helixdb.LabelVersion, version))
	w.Edge("version_edge_"+lane, "version_"+lane, lane, helixdb.EdgeHasVersion, "version_"+lane, nil)
	untaken := x.chunksUnder(lane, replaced)
	x.linkRows(lane)
	if len(p.tags) > 0 {
		x.tagRows(lane)
	}
	if replaced && !p.alike {
		// Last of what hangs under the lane: the chunks no row took.
		w.When("old_chunks", lane, helix.G().N(helix.NodeVar(lane)).Out(helixdb.EdgeHasChunk).
			Where(helix.PredEq("ord", untaken)).Drop())
	}
}

// chunksUnder is the lane's chunk rows: on the create lane every chunk is a
// new node. replaced: the lane stands on a stored concept — when the new
// chunking is the stored one every node stays as it stands; otherwise a row
// takes ONE stored chunk with its heading and text. It answers the parameter
// the untaken chunks are marked with: the zero one when none is.
func (x *conceptRequest) chunksUnder(lane string, replaced bool) helix.ParamRef {
	w, p := x.w, x.p
	var untaken helix.ParamRef // the ordinal of a stored chunk no row has taken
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
		return untaken
	}
	if p.alike {
		return untaken
	}
	// Every stored chunk is first marked untaken, its ordinal taken away, and a
	// row takes one back by heading and text: the node keeps its vector, its
	// model and its flag and takes the row's ordinal and, when pending, its
	// place in the indexer's page. A row that finds none gets a new pending
	// node. So no vector crosses the wire twice, and a text that stands twice
	// is taken by two rows, once each.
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
	return untaken
}

// linkRows are the lane's links: the target looked up by its key inside the
// body, and the edge under the lookup — an edge whose source is an empty
// stream and whose target is bound would dangle. The bodies run for both
// lanes; the refused one writes nothing.
func (x *conceptRequest) linkRows(lane string) {
	x.w.Each("link_rows", func(bd *writeBody) {
		bd.When("t", lane, helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq(propKey, helix.ExprParam(propKey))))
		bd.When("e", "t", helix.G().N(helix.NodeVar(lane)).AddE(helixdb.EdgeLinks, helix.NodeVar("t"),
			helix.Props{helix.Prop(propKind, helix.ExprParam(propKind))}))
	})
}

// tagRows are the lane's tags: the node looked up by its name inside the
// body, and the edge under the lookup.
func (x *conceptRequest) tagRows(lane string) {
	x.w.Each("tag_rows", func(bd *writeBody) {
		bd.When("t", lane, helix.G().NWithLabelWhere(helixdb.LabelTag, helix.SourceEq(propName, helix.ExprParam(propName))))
		bd.When("e", "t", helix.G().N(helix.NodeVar(lane)).AddE(helixdb.EdgeHasTag, helix.NodeVar("t"), nil))
	})
}

// unchangedLanes are the lanes of a write that changes nothing: the rows at
// the version the read saw; of them, the ones with the sent hash at the
// expected version (nothing but the row); and past it (the write whose
// answer was lost).
func (x *conceptRequest) unchangedLanes() {
	w := x.w
	// The rows at the version the read saw.
	w.When("u", x.unchangedAnchor(), Of("cn", helix.PredEq(propVersion, x.read)))
	same := []helix.Predicate{helix.PredEq("content_hash", x.hash)}
	if x.expected != nil {
		same = append(same, helix.PredEq(propVersion, *x.expected))
	}
	// Unchanged at the expected version: nothing but the row.
	w.When("usame", "u", Of("u", same...))
	if x.o.Audit != nil {
		w.CounterIf("usame", helixdb.AuditCounter)
		w.AuditIf("usame", *x.o.Audit, x.b, x.c.Path, x.detail(false, false, x.p.read))
	}
	// Unchanged, past the expected version: the write whose answer was lost.
	if x.expected != nil {
		w.When("upast", "u", Of("u", helix.PredEq("content_hash", x.hash), helix.PredGt(propVersion, *x.expected)))
		if x.o.Audit != nil {
			w.CounterIf("upast", helixdb.AuditCounter)
			w.AuditIf("upast", *x.o.Audit, x.b, x.c.Path, x.detail(false, false, x.p.read))
		}
	}
}

// changedLane is the changed write under the lease rule: what
// hung under the concept is dropped, the concept is set and a Task without a
// rank gets its default; then what hangs under it now, and the row.
func (x *conceptRequest) changedLane() {
	w, c, o, p := x.w, x.c, x.o, x.p
	// The changed write, and its lease rule. Under a task it hangs under the task's guarded read, not
	// under the plain read of the lanes that change nothing.
	rows := "u"
	if x.underTask() {
		w.When("uu", x.anchor(), Of("cn", helix.PredEq(propVersion, x.read)))
		rows = "uu"
	}
	w.When("uch", rows, Of(rows, laneGuard(o, append([]helix.Predicate{helix.PredNeq("content_hash", x.hash)}, x.atExpected()...)...)...))
	w.DropEdges("old_links", "uch", "uch", helixdb.EdgeLinks)
	w.DropEdges("old_tags", "uch", "uch", helixdb.EdgeHasTag)
	// The near edges go, out and in: the scores stood on vectors that are
	// gone. The concept waits for the near pass again, and so does every
	// concept whose edge reached it (near.go).
	w.DropEdges("old_near", "uch", "uch", helixdb.EdgeNear)
	if x.underTask() {
		// The edges from the tasks the concept stood behind go: the lane makes the edge of the task the
		// file names again, when it names one.
		w.When("old_notes", "uch", helix.G().N(helix.NodeVar("uch")).InE(helixdb.EdgeHasNote).Drop())
	}
	w.When("near_in", "uch", helix.G().N(helix.NodeVar("uch")).In(helixdb.EdgeNear))
	w.When("old_near_in", "uch", helix.G().N(helix.NodeVar("uch")).InE(helixdb.EdgeNear).Drop())
	w.Set("near_in_wait", "near_in", "near_in", helix.Props{helix.Prop(propNearQueued, helix.ExprProp(propKey))})
	w.Set("set", "uch", "uch", append(x.setProps(), helix.Prop(propNearQueued, x.key)), append(x.clearedProps(), propNearModel)...)
	if c.Type == okf.TaskType && c.Rank == nil && p.createdAt != nil {
		// A concept rewritten into a Task gets its default rank in the same write,
		// as the create lane gives it (task_rank.go): a task without a rank is on no
		// page of the queue. One set meanwhile — a reorder's — stays.
		w.When("ur", "set", Of("set", helix.PredNot(helix.PredHasKey(taskRank))))
		w.Set("rk", "ur", "ur", helix.Props{helix.Prop(taskRank, w.I64("rank_r", Millis(*p.createdAt)))})
	}
	x.under("uch", true)
	x.noteEdge("uch")
	if o.UnderTask != nil {
		// The node's own id orders the journal, newest last: set as the entry first gains its edge, kept after.
		w.When("entry_nid", "uch", Of("uch", helix.PredNot(helix.PredHasKey("nid"))))
		w.When("entry_nid_set", "entry_nid", helix.G().N(helix.NodeVar("entry_nid")).SetProperty("nid", helix.ExprID()))
	}
	// The handoff, when the write carries one: after the version, before
	// the row — one request holds them.
	x.handoff("uch")
	if o.Audit != nil {
		w.CounterIf("uch", helixdb.AuditCounter)
		w.AuditIf("uch", *o.Audit, x.b, c.Path, x.detail(false, true, p.read+1))
	}
	if x.draft && o.ExpectedVersion <= 0 {
		// The bundle this request made goes when the concept was not written:
		// a refused write leaves no empty bundle behind.
		w.Unless("undo_bundle", "n", helix.G().N(helix.NodeVar("bn")).Drop())
	}
}

// atExpected is the expected version as a predicate on it, none when nothing
// is expected.
func (x *conceptRequest) atExpected() []helix.Predicate {
	if x.expected == nil {
		return nil
	}
	return []helix.Predicate{helix.PredEq(propVersion, *x.expected)}
}

// setProps is what the changed lane sets on the concept: the next version,
// the common and the optional properties, and only a rank the file names.
func (x *conceptRequest) setProps() helix.Props {
	sets := append(helix.Props{
		helix.Prop(propVersion, x.next), helix.Prop(propUpdatedAt, helix.ExprTimestamp()),
	}, x.common...)
	sets = append(sets, x.optionalProps()...)
	sets = append(sets, taskRankProps(x.c, x.w, false)...) // only a rank the file names
	return sets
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
		if o.Handoff != "" {
			if res.Note, err = handoffWrote(ans, &o); err != nil {
				return UpsertConceptResult{}, err, false
			}
		}
	case ans.Has("usame"), ans.Has("upast"):
		res = UpsertConceptResult{ID: id("usame"), Changed: false, Version: p.read}
		if ans.Has("upast") {
			res.ID = id("upast")
		}
	default:
		if o.UnderTask != nil || len(o.BehindTasks) > 0 {
			if err, refused := taskRefused(ans, len(underTasks(&o))); refused {
				return UpsertConceptResult{}, err, false
			}
		}
		return nothingWrote(ans, c.Path, p.read, o.ExpectedVersion, o.MustNotExist)
	}
	return res, nil, false
}

// taskRefused is the answer of a write under a task (WriteOptions.UnderTask,
// BehindTasks; n is how many it named) that no lane wrote: refused is false
// when every task let the write through — the concept under the key is then
// the cause, and nothingWrote says which. A lease of another token names the
// holder, the end and the path (LeaseHeldError): of the first task that
// refused, where the chain stopped. Anything else is no task of that bundle
// and path.
func taskRefused(ans *Answer, n int) (err error, refused bool) {
	if ans.Has("tk" + strconv.Itoa(n-1)) {
		return nil, false
	}
	for i := range n {
		held, ok, err := ans.Row("held" + strconv.Itoa(i))
		if err != nil {
			return fmt.Errorf("upsert concept: the lease that refused it: %w", err), true
		}
		if !ok {
			continue
		}
		if err := held.Err(); err != nil {
			return fmt.Errorf("upsert concept: the lease that refused it: %w", err), true
		}
		return &LeaseHeldError{Holder: held.Str(leaseHolder), Until: held.Time(leaseUntil), Path: held.Str(propPath)}, true
	}
	return fmt.Errorf("upsert concept: no task of that bundle and path: %w", ErrNotFound), true
}

// storedVersion is the version stored under the key when the request ran; 0
// when nothing stood there.
func storedVersion(ans *Answer) (int, error) {
	row, found, err := ans.Row("cr")
	if err != nil {
		return 0, fmt.Errorf("upsert concept: %w", err)
	}
	if found {
		return row.Int(propVersion), nil
	}
	return 0, nil
}

// nothingWrote is the answer of a write no lane wrote: what stands under the
// key when the request ran decides — nothing there (read again), a version
// other than the read saw (read again), other than the one expected (a
// conflict), or everything as it should be and the lease rule refusing.
func nothingWrote(ans *Answer, path string, read, expected int, mustNotExist bool) (res UpsertConceptResult, err error, again bool) {
	stored, err := storedVersion(ans)
	if err != nil {
		return UpsertConceptResult{}, err, false
	}
	if !ans.Has("cn") {
		return keyEmpty(ans, path, expected)
	}
	if mustNotExist {
		return UpsertConceptResult{}, &VersionConflictError{Path: path, Stored: stored, MustNotExist: true}, false
	}
	if stored != read {
		return UpsertConceptResult{}, nil, true // moved on since the read
	}
	if expected > 0 && stored != expected {
		return UpsertConceptResult{}, &VersionConflictError{Path: path, Stored: stored, Expected: expected}, false
	}
	return UpsertConceptResult{}, ErrLeaseHeld, false // everything else passed: the lease rule refused
}

// keyEmpty is the answer when nothing stands under the key and no lane wrote:
// a write that expected a version is a conflict, a bundle that is gone is not
// found — else the concept was made or removed meanwhile: read again.
func keyEmpty(ans *Answer, path string, expected int) (res UpsertConceptResult, err error, again bool) {
	if expected > 0 {
		return UpsertConceptResult{}, &VersionConflictError{Path: path, Expected: expected}, false
	}
	if !ans.Has("b") && !ans.Has("bn") {
		return UpsertConceptResult{}, ErrNotFound, false // the bundle is gone
	}
	return UpsertConceptResult{}, nil, true // nothing under the key now: made or removed meanwhile
}

// normProp is the one property a chunk's node carries only under the word
// search's opt-in normalisation (fts_norm.go): its `text_norm`.
func normProp(on bool) helix.Props {
	if !on {
		return nil
	}
	return helix.Props{helix.Prop(PropTextNorm, helix.ExprParam(PropTextNorm))}
}
