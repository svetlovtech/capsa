package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// storedChunk is a chunk as a read shows it: a reader's with its vector and
// its flag, what it checks after a write; a write's with its ordinal, its
// heading and its text alone (readConceptOf) — what plan compares the new
// chunking against. A write sends no vector back: its request matches a row
// by heading and text and keeps the node (the package's write, concepts_write.go).
type storedChunk struct {
	ord           int
	heading, text string
	vector        []float32
	model         string
	pending       bool
}

// conceptRead is what one read answered for a concept.
type conceptRead struct {
	found   bool
	version int
	hash    string
	chunks  []storedChunk
	// createdAt is the node's when it carries one: a concept rewritten
	// into a Task takes it as its default rank (task_rank.go, P3g).
	createdAt *time.Time
}

var conceptProps = []string{propID, "bundle_id", propPath, propType, propTitle, propDescription, "tags", propStatus, "stale_after",
	"stale_malformed", "superseded_by", "trust_tier", "frontmatter", "body", propContent, "content_hash",
	propVersion, "created_by", propCreatedAt, propUpdatedAt, taskRank}

// readConcept is the concept under the key with its chunks — their vectors
// and the models that made them, in one snapshot: a seam for
// the tests alone (chunks_test.go and concepts_test.go read what a write
// stored per chunk). The product reads a concept's chunks without their
// vectors (readConceptOf): 4.2 KB a chunk each way, and no read of the
// product sends a vector back. A concept that is not there is a zero read,
// not an error.
func (r *Repo) readConcept(ctx context.Context, key string) (conceptRead, error) { //nolint:unparam // a seam for the tests alone
	return r.readConceptAs(ctx, key, "ord", "heading", propText, "embedding", "embedding_model", "pending")
}

// readConceptOf is readConcept as a write sends it: the concept and its
// chunks without their vectors — each chunk's ordinal, heading and
// text, what the plan sets the new chunking against. The read asked for
// every vector to send it back: 4.2 KB a chunk each way. When the chunking
// is the stored one the request carries no row at all; otherwise a row
// takes a stored chunk of the lane's by its heading and text.
func (r *Repo) readConceptOf(ctx context.Context, key string) (conceptRead, error) {
	return r.readConceptAs(ctx, key, "ord", "heading", propText)
}

// readConceptAs is the one read; chunkProps is what it asks of a chunk.
func (r *Repo) readConceptAs(ctx context.Context, key string, chunkProps ...string) (rd conceptRead, err error) {
	at := func() *helix.Traversal {
		return helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq(propKey, helix.ExprVal(key)))
	}
	q := helix.ReadQuery("concept_read")
	q.VarAs("cn", at().ValueMap(propID, propVersion, "content_hash", propCreatedAt))
	q.VarAs("k", at().Out(helixdb.EdgeHasChunk).ValueMap(chunkProps...))
	var out map[string]json.RawMessage
	if err = r.read(ctx, q.Returning("cn", "k"), &out); err != nil {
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
		rd.found, rd.version, rd.hash = true, rows[0].Int(propVersion), rows[0].Str("content_hash")
		if rows[0].Has(propCreatedAt) {
			at := rows[0].Time(propCreatedAt)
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
			ord: chunks[i].Int("ord"), heading: chunks[i].Str("heading"), text: chunks[i].Str(propText),
			vector: chunks[i].Vec("embedding"), model: chunks[i].Str("embedding_model"), pending: chunks[i].Bool("pending"),
		})
	}
	return rd, nil
}

// conceptOf decodes a Concept node's properties. BundleID is read from the
// node: the bundle's uuid, as the service names it.
func conceptOf(row *Row) (*Concept, error) {
	c := &Concept{
		ID: row.ID(), BundleID: row.Str("bundle_id"), Path: row.Str(propPath), Type: row.Str(propType),
		Title: row.Str(propTitle), Description: row.Str(propDescription), Tags: row.Strs("tags"), Status: row.Str(propStatus),
		StaleAfter: row.TimePtr("stale_after"), StaleMalformed: row.Bool("stale_malformed"), SupersededBy: row.Str("superseded_by"),
		TrustTier: row.Str("trust_tier"), Frontmatter: []byte(row.Str("frontmatter")), Body: row.Str("body"), Content: row.Str(propContent),
		ContentHash: row.Str("content_hash"), Version: row.Int(propVersion), CreatedBy: row.Str("created_by"),
		CreatedAt: row.Time(propCreatedAt), UpdatedAt: row.Time(propUpdatedAt),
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
	rows, err := r.Lookup(ctx, helixdb.LabelConcept, propKey, b.Str("slug")+"/"+path, conceptProps...)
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

// GetConceptOf is GetConcept for a caller that has the bundle: the concept
// by its key alone, one indexed lookup — the bundle's node is not read again
// to learn the slug the caller holds. A path that is not there answers
// ErrNotFound.
func (r *Repo) GetConceptOf(ctx context.Context, b *Bundle, path string) (*Concept, error) {
	rows, err := r.Lookup(ctx, helixdb.LabelConcept, propKey, b.Slug+"/"+path, conceptProps...)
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
