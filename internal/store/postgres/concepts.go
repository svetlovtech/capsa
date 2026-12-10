package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept is one row of one bundle, unique by its key: the bundle's slug, a slash, and its path. What a statement
// filters on, guards by or orders by is a column; the rest is one jsonb, read whole and stored as written. Its tags
// are rows of their own, stored once under their name.

// conceptData is what a concept's data holds.
type conceptData struct {
	Title        string `json:"title"`
	Description  string `json:"description"`
	SupersededBy string `json:"superseded_by"`
	TrustTier    string `json:"trust_tier"`
	// StaleAfter is the instant `stale_after` names, in milliseconds since the epoch; absent when the file names none.
	StaleAfter *int64 `json:"stale_after,omitempty"`
	// StaleMalformed says the file's `stale_after` could not be read as an instant.
	StaleMalformed bool `json:"stale_malformed,omitempty"`
	// LinkPaths are the distinct paths the concept's links name, in order: what a relink reads.
	LinkPaths   []string `json:"link_paths,omitempty"`
	Frontmatter string   `json:"frontmatter"`
	Body        string   `json:"body"`
	Content     string   `json:"content"`
	CreatedBy   string   `json:"created_by"`
}

// conceptColumns is what every read of one concept selects, in scanConcept's order.
const conceptColumns = `c.id, c.bundle_id, c.path, c.type, c.status, c.version, c.content_hash, c.rank, c.data, c.created_at, c.updated_at`

// querier is what a read asks of: the pool, or the transaction of a write.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (d *conceptData) raw() ([]byte, error) {
	raw, err := json.Marshal(d) //nolint:errchkjson // a concept's fields are strings, numbers and JSON
	if err != nil {
		return nil, fmt.Errorf("a concept's data: %w", err)
	}
	return raw, nil
}

// conceptDataOf is the concept as a write stores it. The write names who made it: the actor at a creation, the stored
// name at a rewrite.
func conceptDataOf(c *store.Concept, linkPaths []string) conceptData {
	d := conceptData{
		Title: c.Title, Description: c.Description, SupersededBy: c.SupersededBy, TrustTier: c.TrustTier,
		StaleMalformed: c.StaleMalformed, LinkPaths: linkPaths, CreatedBy: c.CreatedBy,
		Frontmatter: string(c.Frontmatter), Body: c.Body, Content: c.Content,
	}
	if c.StaleAfter != nil {
		at := c.StaleAfter.UnixMilli()
		d.StaleAfter = &at
	}
	return d
}

// scanConcept decodes one row of conceptColumns, followed by whatever else the statement reads (extra, its
// destinations in the statement's order). The tags are not among the columns: a statement that reads them with the
// concept reads them after, as conceptByKey does.
func scanConcept(scan func(dest ...any) error, extra ...any) (*store.Concept, error) {
	var (
		c    store.Concept
		rank sql.NullInt64
		raw  []byte
	)
	if err := scan(append([]any{&c.ID, &c.BundleID, &c.Path, &c.Type, &c.Status, &c.Version, &c.ContentHash, &rank, &raw, &c.CreatedAt, &c.UpdatedAt}, extra...)...); err != nil {
		return nil, err
	}
	var d conceptData
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("a concept's data: %w", err)
	}
	c.Title, c.Description, c.SupersededBy, c.TrustTier = d.Title, d.Description, d.SupersededBy, d.TrustTier
	if d.StaleAfter != nil {
		at := time.UnixMilli(*d.StaleAfter).UTC()
		c.StaleAfter = &at
	}
	c.StaleMalformed = d.StaleMalformed
	c.Frontmatter, c.Body, c.Content, c.CreatedBy = []byte(d.Frontmatter), d.Body, d.Content, d.CreatedBy
	if rank.Valid {
		r := rank.Int64
		c.Rank = &r
	}
	c.CreatedAt, c.UpdatedAt = utc(c.CreatedAt), utc(c.UpdatedAt)
	return &c, nil
}

// GetConcept returns the concept by bundle and path: the bundle's slug by its id, then the concept by its key — two
// indexed lookups. A bundle that is not there answers ErrNotFound too, as a path that is not.
func (s *Store) GetConcept(ctx context.Context, bundleID, path string) (*store.Concept, error) {
	var slug string
	if err := s.db.QueryRowContext(ctx, `SELECT slug FROM bundles WHERE id = $1`, bundleID).Scan(&slug); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		return nil, fmt.Errorf("get concept: %w", mapErr(err))
	}
	return s.conceptByKey(ctx, slug+"/"+path)
}

// GetConceptOf is GetConcept for a caller that has the bundle: the concept by its key alone.
func (s *Store) GetConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	return s.conceptByKey(ctx, b.Slug+"/"+path)
}

// conceptTags is a concept's tags as one array, in the order its file names them, for a statement that reads them
// beside the concept's own columns: both from one snapshot, so a write that changes both is seen whole or not at all.
const conceptTags = `(SELECT COALESCE(array_agg(t.name ORDER BY ct.position), '{}')
	FROM concept_tags ct JOIN tags t ON t.id = ct.tag_id WHERE ct.concept_id = c.id)`

// conceptByKey reads one concept by its key with its tags, from one statement; one that is not there is ErrNotFound.
func (s *Store) conceptByKey(ctx context.Context, key string) (*store.Concept, error) {
	var tags []string
	c, err := scanConcept(s.db.QueryRowContext(ctx, `SELECT `+conceptColumns+`, `+conceptTags+` FROM concepts c WHERE c.key = $1`, key).Scan, &tags)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		return nil, fmt.Errorf("get concept: %w", mapErr(err))
	}
	if len(tags) > 0 {
		c.Tags = tags
	}
	return c, nil
}

// linkPaths are the distinct targets of a concept's links, in order: what the concept carries beside its links.
func linkPaths(links []store.LinkInput) []string {
	var paths []string
	for _, l := range links {
		if !slices.Contains(paths, l.Path) {
			paths = append(paths, l.Path)
		}
	}
	slices.Sort(paths)
	return paths
}
