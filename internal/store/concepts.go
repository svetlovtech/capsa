package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// The concept write: read–decide–write in one request (doc.go, rule 5).
//
// The READ sees the concept and its skill's files, in one snapshot — and not
// the chunks: no vector crosses the wire to decide anything. The client
// decides on it: the version the lanes are guarded by, whether the files
// differ. The WRITE is one request whose lanes are judged inside it, on what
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
//	uf   the rows of u whose skill's files differ: the files alone, no version
//
// What hangs under the concept is dropped through the relationship streams of
// the lane's node, never by ids from the read: a re-send converges. The
// chunks go last among them, each the node no row took (conceptWrite's
// `under`). An edge is removed alone (DropEdges), a child node with its
// relationships (DropChildren). The audit rows are the last entries, under
// their lanes.

// storedChunk is a chunk as a read shows it: a reader's with its vector and
// its flag, what it checks after a write; a write's with its ordinal, its
// heading and its text alone (readConceptOf) — what plan compares the new
// chunking against. A write sends no vector back: its request matches a row
// by heading and text and keeps the node (the package's write, above).
type storedChunk struct {
	ord           int
	heading, text string
	vector        []float32
	model         string
	pending       bool
}

// storedFile is a skill's file as the read saw it: its fingerprint.
type storedFile struct {
	path, sha256 string
}

// conceptRead is what one read answered for a concept.
type conceptRead struct {
	found   bool
	version int
	hash    string
	chunks  []storedChunk
	files   []storedFile
	// createdAt is the node's when it carries one: a concept rewritten
	// into a Task takes it as its default rank (tasks.go, P3g).
	createdAt *time.Time
}

var conceptProps = []string{"$id", "bundle_id", "path", "type", "title", "description", "tags", "status", "stale_after",
	"stale_malformed", "superseded_by", "trust_tier", "frontmatter", "body", "content", "content_hash",
	"version", "created_by", "created_at", "updated_at", taskRank}

// readConcept is the concept under the key with its chunks — their vectors
// and the models that made them — and its files, in one snapshot: a seam for
// the tests alone (chunks_test.go and concepts_test.go read what a write
// stored per chunk). The product reads a concept's chunks without their
// vectors (readConceptOf): 4.2 KB a chunk each way, and no read of the
// product sends a vector back. A concept that is not there is a zero read,
// not an error.
func (r *Repo) readConcept(ctx context.Context, key string) (conceptRead, error) { //nolint:unparam // a seam for the tests alone
	return r.readConceptAs(ctx, key, "ord", "heading", "text", "embedding", "embedding_model", "pending")
}

// readConceptOf is readConcept as a write sends it: the concept, its files
// and its chunks without their vectors — each chunk's ordinal, heading and
// text, what the plan sets the new chunking against. The read asked for
// every vector to send it back: 4.2 KB a chunk each way. When the chunking
// is the stored one the request carries no row at all; otherwise a row
// takes a stored chunk of the lane's by its heading and text.
func (r *Repo) readConceptOf(ctx context.Context, key string) (conceptRead, error) {
	return r.readConceptAs(ctx, key, "ord", "heading", "text")
}

// readConceptAs is the one read; chunkProps is what it asks of a chunk.
func (r *Repo) readConceptAs(ctx context.Context, key string, chunkProps ...string) (rd conceptRead, err error) {
	at := func() *helix.Traversal {
		return helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq("key", helix.ExprVal(key)))
	}
	q := helix.ReadQuery("concept_read")
	q.VarAs("cn", at().ValueMap("$id", "version", "content_hash", "created_at"))
	q.VarAs("k", at().Out(helixdb.EdgeHasChunk).ValueMap(chunkProps...))
	q.VarAs("sf", at().Out(helixdb.EdgeHasFile).ValueMap("path", "sha256"))
	var out map[string]json.RawMessage
	if err = r.read(ctx, q.Returning("cn", "k", "sf"), &out); err != nil {
		return rd, opErr("get concept", err)
	}
	rows, err := Rows(out["cn"])
	if err != nil {
		return rd, fmt.Errorf("get concept: %w", err)
	}
	if len(rows) > 1 {
		return rd, fmt.Errorf("get concept: %d concepts under one key", len(rows))
	}
	if len(rows) == 1 {
		rd.found, rd.version, rd.hash = true, rows[0].Int("version"), rows[0].Str("content_hash")
		if rows[0].Has("created_at") {
			at := rows[0].Time("created_at")
			rd.createdAt = &at
		}
		if err := rows[0].Err(); err != nil {
			return rd, fmt.Errorf("get concept: %w", err)
		}
	}
	chunks, err := Rows(out["k"])
	if err != nil {
		return rd, fmt.Errorf("get concept: %w", err)
	}
	for i := range chunks {
		rd.chunks = append(rd.chunks, storedChunk{
			ord: chunks[i].Int("ord"), heading: chunks[i].Str("heading"), text: chunks[i].Str("text"),
			vector: chunks[i].Vec("embedding"), model: chunks[i].Str("embedding_model"), pending: chunks[i].Bool("pending"),
		})
	}
	files, err := Rows(out["sf"])
	if err != nil {
		return rd, fmt.Errorf("get concept: %w", err)
	}
	for i := range files {
		rd.files = append(rd.files, storedFile{path: files[i].Str("path"), sha256: files[i].Str("sha256")})
	}
	return rd, nil
}

// conceptOf decodes a Concept node's properties. BundleID is read from the
// node: the bundle's uuid, as the service names it.
func conceptOf(row *Row) (*Concept, error) {
	c := &Concept{
		ID: row.ID(), BundleID: row.Str("bundle_id"), Path: row.Str("path"), Type: row.Str("type"),
		Title: row.Str("title"), Description: row.Str("description"), Tags: row.Strs("tags"), Status: row.Str("status"),
		StaleAfter: row.TimePtr("stale_after"), StaleMalformed: row.Bool("stale_malformed"), SupersededBy: row.Str("superseded_by"),
		TrustTier: row.Str("trust_tier"), Frontmatter: []byte(row.Str("frontmatter")), Body: row.Str("body"), Content: row.Str("content"),
		ContentHash: row.Str("content_hash"), Version: row.Int("version"), CreatedBy: row.Str("created_by"),
		CreatedAt: row.Time("created_at"), UpdatedAt: row.Time("updated_at"),
	}
	if row.Has(taskRank) {
		rank := row.Int64(taskRank)
		c.Rank = &rank
	}
	return c, row.Err()
}

// GetConcept returns the concept by bundle and path: the bundle's slug by
// its indexed id, then the concept by its key — two indexed lookups. (The
// traversal from the bundle's node, filtered by the path, is the bundle's
// whole size: measured 48 ms at 20,000 concepts, whatever the path.) A
// bundle that is not there answers ErrNotFound too — there is no concept
// of it.
func (r *Repo) GetConcept(ctx context.Context, bundleID, path string) (*Concept, error) {
	b, found, err := r.One(ctx, helixdb.LabelBundle, "id", bundleID, "slug")
	if err != nil {
		return nil, opErr("get concept", err)
	}
	if !found {
		return nil, ErrNotFound
	}
	if err := b.Err(); err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	rows, err := r.Lookup(ctx, helixdb.LabelConcept, "key", b.Str("slug")+"/"+path, conceptProps...)
	if err != nil {
		return nil, opErr("get concept", err)
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	c, err := conceptOf(&rows[0])
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	return c, nil
}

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
	files        *filePlan
	// normalise is the repository's own (Repo.SetNormalisedWords): with the
	// word search's opt-in normalisation on, every chunk row carries its
	// `text_norm` (fts_norm.go).
	normalise bool
	// createdAt is the stored node's when it carries one: a concept
	// rewritten into a Task takes it as its default rank (P3g).
	createdAt *time.Time
}

// filePlan is a write's skill files: the rows the request writes and whether
// they differ from what the read saw. olds are the stored paths the read
// saw — the row's `removed` is taken from them.
type filePlan struct {
	rows   []map[string]any
	prints []map[string]string // path and sha256, for the row
	olds   []string
	differ bool
}

// plan decides, for a write of c under o, what the request carries. It is
// refused here — before anything is sent — for a set of files that is not
// one path per file.
//
// plan is what one write of the concept will ask: read beside the stored
// concept. normalise is the repository's setting of the word search
// (Repo.SetNormalisedWords): on, every chunk carries its `text_norm`.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func plan(c *Concept, o WriteOptions, rd conceptRead, slug string, normalise bool) (*conceptPlan, error) {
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
		row := map[string]any{"ord": int64(ch.Ord), "heading": ch.Heading, "text": ch.Text, "queued": queuedOf(key, ch.Ord)}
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
		p.links = append(p.links, map[string]any{"key": slug + "/" + l.Path, "kind": l.Kind})
		if !slices.Contains(p.linkPaths, l.Path) {
			p.linkPaths = append(p.linkPaths, l.Path)
		}
	}
	slices.Sort(p.linkPaths)
	for _, tag := range slices.Compact(slices.Sorted(slices.Values(c.Tags))) {
		p.tags = append(p.tags, map[string]any{"name": tag})
	}
	for _, id := range o.DerivedFrom {
		p.cites = append(p.cites, map[string]any{"ids": []int64{id}})
	}
	fp, err := planFiles(o, rd)
	if err != nil {
		return nil, err
	}
	p.files = fp
	return p, nil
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

// GetConceptOf is GetConcept for a caller that has the bundle: the concept
// by its key alone, one indexed lookup — the bundle's node is not read again
// to learn the slug the caller holds. A path that is not there answers
// ErrNotFound.
func (r *Repo) GetConceptOf(ctx context.Context, b *Bundle, path string) (*Concept, error) {
	rows, err := r.Lookup(ctx, helixdb.LabelConcept, "key", b.Slug+"/"+path, conceptProps...)
	if err != nil {
		return nil, opErr("get concept", err)
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	c, err := conceptOf(&rows[0])
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	return c, nil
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
		p, err := plan(c, o, rd, b.Slug, r.norm)
		if err != nil {
			return UpsertConceptResult{}, fmt.Errorf("upsert concept: %w", err)
		}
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

// fileRows is what a for_each writes a skill's files from — the size and the
// sha256 are the store's, from the content — and the fingerprints the files'
// audit row carries, in path order. Two files of one path are refused here,
// before anything is sent.
func fileRows(files []SkillFileInput) (rows []map[string]any, prints []map[string]string, err error) {
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.Path] {
			return nil, nil, fmt.Errorf("the files of %s name %s twice", "the skill", f.Path)
		}
		seen[f.Path] = true
		sum := sha256.Sum256([]byte(f.Content))
		digest := hex.EncodeToString(sum[:])
		prints = append(prints, map[string]string{"path": f.Path, "sha256": digest})
		rows = append(rows, map[string]any{"path": f.Path, "media_type": f.MediaType, "size": int64(len(f.Content)), "sha256": digest, "content": f.Content})
	}
	slices.SortFunc(prints, func(a, b map[string]string) int { return strings.Compare(a["path"], b["path"]) })
	return rows, prints, nil
}

// planFiles decides whether the write's files differ from what the read saw:
// nothing to write when the set is the same, by sha256.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func planFiles(o WriteOptions, rd conceptRead) (*filePlan, error) {
	if o.Files == nil {
		return nil, nil
	}
	rows, prints, err := fileRows(o.Files.Files)
	if err != nil {
		return nil, err
	}
	fp := &filePlan{rows: rows, prints: prints}
	stored := map[string]string{}
	for _, f := range rd.files {
		stored[f.path] = f.sha256
		fp.olds = append(fp.olds, f.path)
	}
	slices.Sort(fp.olds)
	fp.differ = len(stored) != len(prints)
	for _, pr := range prints {
		if stored[pr["path"]] != pr["sha256"] {
			fp.differ = true
		}
	}
	return fp, nil
}

// removed is the paths the read saw and the new set does not name.
func (fp *filePlan) removed() []string {
	var out []string
	kept := map[string]bool{}
	for _, pr := range fp.prints {
		kept[pr["path"]] = true
	}
	for _, path := range fp.olds {
		if !kept[path] {
			out = append(out, path)
		}
	}
	return out
}

// conceptWrite is the one request of a content write: the bundle, the
// concept by its key, and the lanes — each under the one before it.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func conceptWrite(c *Concept, b *Bundle, draft bool, actor string, o WriteOptions, p *conceptPlan) *writeBatch {
	w := newWrite("upsert_concept")
	f := w.bundleParams(b.ID, b.Slug, b.Title, b.Description, b.OKFVersion, b.Settings)
	path := w.Str("path", c.Path)
	key := w.Str("key", b.Slug+"/"+c.Path)
	w.Lookup("b", helixdb.LabelBundle, "slug", f.slug)
	if draft && o.ExpectedVersion <= 0 {
		// Only a request that can create the concept makes the bundle.
		w.Create("bn", "b", helixdb.LabelBundle, f.props())
	}
	// The concept, by its key: the arbiter of every lane.
	w.Lookup("cn", helixdb.LabelConcept, "key", key)
	w.Project("cr", "cn", "$id", "version", "content_hash")

	content := w.Str("content", c.Content)
	hash := w.Str("content_hash", c.ContentHash)
	common := helix.Props{
		helix.Prop("type", w.Str("type", c.Type)), helix.Prop("title", w.Str("title", c.Title)),
		helix.Prop("description", w.Str("description", c.Description)), helix.Prop("status", w.Str("status", c.Status)),
		helix.Prop("stale_malformed", w.Bool("stale_malformed", c.StaleMalformed)),
		helix.Prop("superseded_by", w.Str("superseded_by", c.SupersededBy)), helix.Prop("trust_tier", w.Str("trust_tier", c.TrustTier)),
		helix.Prop("frontmatter", w.Str("frontmatter", string(c.Frontmatter))), helix.Prop("body", w.Str("body", c.Body)),
		helix.Prop("content", content), helix.Prop("content_hash", hash),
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
			helix.Prop("version", next), helix.Prop("content", content), helix.Prop("content_hash", hash),
			helix.Prop("actor", who), helix.Prop("created_at", helix.ExprTimestamp()),
		}))
		w.Edge("version_edge_"+lane, "version_"+lane, lane, helixdb.EdgeHasVersion, "version_"+lane, nil)
		chunkProps := helix.Props{
			helix.Prop("ord", helix.ExprParam("ord")), helix.Prop("heading", helix.ExprParam("heading")),
			helix.Prop("text", helix.ExprParam("text")), helix.Prop("pending", helix.ExprVal(true)),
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
						helix.PredEq("heading", helix.ExprParam("heading")), helix.PredEq("text", helix.ExprParam("text")))).Limit(1))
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
			bd.When("t", lane, helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq("key", helix.ExprParam("key"))))
			bd.When("e", "t", helix.G().N(helix.NodeVar(lane)).AddE(helixdb.EdgeLinks, helix.NodeVar("t"),
				helix.Props{helix.Prop("kind", helix.ExprParam("kind"))}))
		})
		if len(p.tags) > 0 {
			w.Each("tag_rows", func(bd *writeBody) {
				bd.When("t", lane, helix.G().NWithLabelWhere(helixdb.LabelTag, helix.SourceEq("name", helix.ExprParam("name"))))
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
	filesUnder := func(lane string) {
		w.Each("file_rows", func(bd *writeBody) {
			bd.Bind("_child", helix.G().N(helix.NodeVar(lane)).AddN(helixdb.LabelSkillFile, helix.Props{
				helix.Prop("path", helix.ExprParam("path")), helix.Prop("media_type", helix.ExprParam("media_type")),
				helix.Prop("size", helix.ExprParam("size")), helix.Prop("sha256", helix.ExprParam("sha256")),
				helix.Prop("content", helix.ExprParam("content")), helix.Prop("created_at", helix.ExprTimestamp()),
			}))
			bd.Bind("_edge", helix.G().N(helix.NodeVar(lane)).AddE(helixdb.EdgeHasFile, helix.NodeVar("_child"), nil))
		})
	}
	detail := func(created, changed bool, version int) map[string]any {
		d := make(map[string]any, 5)
		if o.Audit != nil {
			maps.Copy(d, o.Audit.Extra)
		}
		d["created"], d["changed"], d["version"], d["hash"] = created, changed, version, c.ContentHash
		return d
	}
	filesRow := func(lane string, removed []string) {
		if o.Audit == nil {
			return
		}
		d := map[string]any{"changed": true, "files": orEmpty(p.files.prints)} // an emptied set is [], never null
		if len(removed) > 0 {
			d["removed"] = removed
		}
		w.CounterIf(lane, helixdb.AuditCounter)
		w.AuditIf(lane, AuditRow{TokenID: o.Audit.TokenID, Actor: o.Audit.Actor, Action: "skill.replace_files"}, b, c.Path, d)
	}

	// The arrays the for_each bodies walk, each declared once.
	obj := func(fields map[string]helix.QueryParamType) helix.QueryParamType {
		return helix.ParamTypeObjectFields(fields)
	}
	chunkFields := map[string]helix.QueryParamType{
		"ord": helix.ParamTypeI64(), "heading": helix.ParamTypeString(), "text": helix.ParamTypeString(),
		"queued": helix.ParamTypeString()}
	if p.normalise {
		chunkFields[PropTextNorm] = helix.ParamTypeString()
	}
	w.Rows("chunk_rows", p.chunks, obj(chunkFields))
	w.Rows("take_rows", p.take, obj(chunkFields))
	w.Rows("link_rows", p.links, obj(map[string]helix.QueryParamType{"key": helix.ParamTypeString(), "kind": helix.ParamTypeString()}))
	w.Rows("tag_rows", p.tags, obj(map[string]helix.QueryParamType{"name": helix.ParamTypeString()}))
	w.Rows("cite_rows", p.cites, obj(map[string]helix.QueryParamType{"ids": helix.ParamTypeArray(helix.ParamTypeI64())}))
	if p.files != nil {
		w.Rows("file_rows", p.files.rows, obj(map[string]helix.QueryParamType{
			"path": helix.ParamTypeString(), "media_type": helix.ParamTypeString(), "size": helix.ParamTypeI64(),
			"sha256": helix.ParamTypeString(), "content": helix.ParamTypeString()}))
	}

	// The tag nodes, one per tag, before anything hangs from them: a tag
	// that stands is looked up, a new one is created by its lane. Two first
	// writers of one tag are decided by the unique index, and the loser is
	// read again (isRace).
	for i := range p.tags {
		name := w.Str("tag_name_"+strconv.Itoa(i), p.tags[i]["name"].(string))
		w.Lookup("tag_"+strconv.Itoa(i), helixdb.LabelTag, "name", name)
		w.Unless("new_tag_"+strconv.Itoa(i), "tag_"+strconv.Itoa(i), helix.G().AddN(helixdb.LabelTag, helix.Props{helix.Prop("name", name)}))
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
			helix.Prop("key", key), helix.Prop("bundle", f.slug), helix.Prop("bundle_id", f.id), helix.Prop("path", path),
		}, common...)
		props = append(props, helix.Prop("version", next), helix.Prop("created_by", who),
			helix.Prop("created_at", helix.ExprTimestamp()), helix.Prop("updated_at", helix.ExprTimestamp()))
		if tags != nil {
			props = append(props, helix.Prop("tags", *tags))
		}
		if staleAfter != nil {
			props = append(props, helix.Prop("stale_after", *staleAfter))
		}
		if linkPaths != nil {
			props = append(props, helix.Prop("link_paths", *linkPaths))
		}
		props = append(props, taskRankProps(c, w, true)...) // a Task's rank (tasks.go, P3g)
		w.When("n", "cx", helix.G().AddN(helixdb.LabelConcept, props))
		w.Edge("ce", "n", "cx", helixdb.EdgeHasConcept, "n", nil)
		if p.files != nil && p.files.differ {
			filesUnder("n")
			filesRow("n", nil)
		}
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
	w.When("u", "cn", Of("cn", helix.PredEq("version", read)))
	same := []helix.Predicate{helix.PredEq("content_hash", hash)}
	if expected != nil {
		same = append(same, helix.PredEq("version", *expected))
	}
	// The skill's files: a lane of their own, for a skill whose text did not
	// change. The row is the files', before the concept's own. The lane is
	// guarded as the write's answer is: a stale expected version must not
	// replace the files, and a CHANGED write's files go by its lease rule —
	// an unchanged write's files are never refused by a lease (the hash's arm).
	if p.files != nil && p.files.differ {
		filesGuard := []helix.Predicate{}
		if expected != nil {
			filesGuard = append(filesGuard, helix.PredEq("version", *expected))
		}
		if rule, ok := leaseGuard(o); ok {
			filesGuard = append(filesGuard, helix.PredOr(helix.PredEq("content_hash", hash), rule))
		}
		w.When("uf", "u", Of("u", filesGuard...))
		// The paths of the files that are there, read before they go: the
		// row's `removed` is taken from them.
		w.Bind("old_files", helix.G().N(helix.NodeVar("uf")).Out(helixdb.EdgeHasFile).ValueMap("path"))
		w.DropChildren("old_file_nodes", "uf", "uf", helixdb.EdgeHasFile)
		filesUnder("uf")
		filesRow("uf", p.files.removed())
	}
	// Unchanged at the expected version: nothing but the row.
	w.When("usame", "u", Of("u", same...))
	if o.Audit != nil {
		w.CounterIf("usame", helixdb.AuditCounter)
		w.AuditIf("usame", *o.Audit, b, c.Path, detail(false, false, p.read))
	}
	// Unchanged, past the expected version: the write whose answer was lost.
	if expected != nil {
		w.When("upast", "u", Of("u", helix.PredEq("content_hash", hash), helix.PredGt("version", *expected)))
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
		helix.Prop("version", next), helix.Prop("updated_at", helix.ExprTimestamp()),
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
		// (tasks.go, P3g): a task without a rank is on no page of the queue.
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
	if o.Files != nil {
		res.Files = &SkillsAudit{}
	}
	id := func(lane string) int64 {
		v, _ := ans.ID(lane)
		return v
	}
	filesOf := func() {
		if old, err := ans.Rows("old_files"); err == nil {
			kept := map[string]bool{}
			for _, pr := range p.files.prints {
				kept[pr["path"]] = true
			}
			for i := range old {
				if path := old[i].Str("path"); !kept[path] {
					res.Files.Removed = append(res.Files.Removed, path)
				}
			}
		}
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
			stored = row.Int("version")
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
	if o.Files != nil {
		res.Files = &SkillsAudit{} // the lanes above answer without it
	}
	if ans.Has("uf") || (ans.Has("n") && p.files != nil && p.files.differ) {
		if o.Files != nil {
			res.Files.Written = len(p.files.rows)
			if ans.Has("uf") {
				filesOf()
			}
		}
	}
	return res, nil, false
}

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
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", bundleID).Props("$id", "path", "version"))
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
		if !keep[rows[i].Str("path")] {
			candidates = append(candidates, candidate{rows[i].ID(), rows[i].Str("path"), rows[i].Int("version")})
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
			if (row != nil && row.Int("version") == c.version) || tries == 1 {
				kept++
				break
			}
			fresh, found, err := r.OneByID(ctx, c.id, "path", "version")
			if err != nil {
				return gone, kept, opErr(op, err)
			}
			if !found {
				break
			}
			c.path, c.version = fresh.Str("path"), fresh.Int("version")
		}
	}
	return gone, kept, nil
}

// deleteConceptWrite is one concept's delete: the concept by `$id`, its
// version read for the answer, and the lane — the concept at the version the
// read saw, with no live lease on it. Under the lane: what hangs under the
// concept (its chunks, versions and files) with its relationships — the
// LINKS and CITES edges go with the node — the node, then the counter and
// the row.
func deleteConceptWrite(b *Bundle, id int64, version int, path string, audit *AuditRow) *writeBatch {
	w := newWrite("delete_concept")
	w.Bind("cn", ByID(w.I64s("ids", []int64{id})))
	w.Project("cr", "cn", "version")
	w.When("k", "cn", Of("cn", helix.PredEq("version", w.I64("read_version", int64(version))), leaseFree()))
	w.DropChildren("chunks", "k", "k", helixdb.EdgeHasChunk)
	w.DropChildren("versions", "k", "k", helixdb.EdgeHasVersion)
	w.DropChildren("files", "k", "k", helixdb.EdgeHasFile)
	// A task's journal goes with it: its notes hang behind HAS_NOTE.
	w.DropChildren("notes", "k", "k", helixdb.EdgeHasNote)
	if audit != nil {
		// Before the node's own drop: a lane is EMPTY once its nodes are
		// dropped (measured on v0.0.21), so a row after it would never be
		// written. The row and the drop are one request still.
		w.CounterIf("k", helixdb.AuditCounter)
		w.AuditIf("k", *audit, b, path, map[string]any{"deleted": true, "version": version, "changed": true})
	}
	w.DropNodes("gone", "k", "k")
	return w
}

// normProp is the one property a chunk's node carries only under the word
// search's opt-in normalisation (fts_norm.go): its `text_norm`.
func normProp(on bool) helix.Props {
	if !on {
		return nil
	}
	return helix.Props{helix.Prop(PropTextNorm, helix.ExprParam(PropTextNorm))}
}
