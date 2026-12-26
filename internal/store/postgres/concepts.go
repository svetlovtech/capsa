package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept is one row of one bundle, unique by its key: the bundle's slug, a slash, and its path. What a statement
// filters on, guards by or orders by is a column; the rest is one jsonb, read whole and stored as written. Its tags
// are rows of their own too, each name stored once under it: what a search and a listing filter by.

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
	// Tags are the concept's tags as its file names them, a name twice kept twice: what a read of the concept
	// answers. concept_tags holds each name once, for a search and a listing that filter by a tag.
	Tags []string `json:"tags,omitempty"`
	// LinkPaths are the distinct paths the concept's links name, in order: what a relink reads.
	LinkPaths   []string `json:"link_paths,omitempty"`
	Frontmatter string   `json:"frontmatter"`
	Body        string   `json:"body"`
	Content     string   `json:"content"`
	CreatedBy   string   `json:"created_by"`
}

// conceptColumns is what every read of one concept selects, in scanConcept's order.
//
// The trash's one predicate is `deleted_at IS NULL`, under whichever alias a statement names the concept: every
// read of the store stands under it, so a concept in the trash answers as an unknown one. The writes do not: a
// write reads what stands under the key, and makes a trashed concept live again.
const conceptColumns = `c.id, c.bundle_id, c.path, c.type, c.status, c.version, c.content_hash, c.rank, c.assignee, c.data, c.created_at, c.updated_at`

// querier is what a statement asks of: the pool, or the transaction of a write.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (d *conceptData) raw() ([]byte, error) {
	raw, err := json.Marshal(d) //nolint:errchkjson // a concept's fields are strings, numbers and JSON
	if err != nil {
		return nil, fmt.Errorf("a concept's data: %w", err)
	}
	return raw, nil
}

// staleAfter is the instant the data's stale_after names, nil when it names none.
func (d *conceptData) staleAfter() *time.Time {
	if d.StaleAfter == nil {
		return nil
	}
	at := time.UnixMilli(*d.StaleAfter).UTC()
	return &at
}

// setStaleAfter is the write's twin of staleAfter: the instant as the data stores it. nil leaves the field absent.
func (d *conceptData) setStaleAfter(at *time.Time) {
	if at == nil {
		return
	}
	ms := at.UnixMilli()
	d.StaleAfter = &ms
}

// head is what a read answers of a concept's data beside its file: the title, the description, the trust tier and
// the stale stamp. A concept and a hit alike read them here, decoded once.
func (d *conceptData) head() (title, description, tier string, stale *time.Time, malformed bool) {
	return d.Title, d.Description, d.TrustTier, d.staleAfter(), d.StaleMalformed
}

// conceptDataOf is the concept as a write stores it. The write names who made it: the actor at a creation, the stored
// name at a rewrite.
func conceptDataOf(c *store.Concept, linkPaths []string) conceptData {
	d := conceptData{
		Title: c.Title, Description: c.Description, SupersededBy: c.SupersededBy, TrustTier: c.TrustTier,
		StaleMalformed: c.StaleMalformed, Tags: c.Tags, LinkPaths: linkPaths, CreatedBy: c.CreatedBy,
		Frontmatter: string(c.Frontmatter), Body: c.Body, Content: c.Content,
	}
	d.setStaleAfter(c.StaleAfter)
	return d
}

// scanConcept decodes one row of conceptColumns. The tags are in the row's data: as its file names them.
func scanConcept(scan func(dest ...any) error) (*store.Concept, error) {
	var (
		c        store.Concept
		rank     sql.NullInt64
		assignee sql.NullString
		raw      []byte
	)
	if err := scan(&c.ID, &c.BundleID, &c.Path, &c.Type, &c.Status, &c.Version, &c.ContentHash, &rank, &assignee, &raw, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	var d conceptData
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("a concept's data: %w", err)
	}
	c.Title, c.Description, c.TrustTier, c.StaleAfter, c.StaleMalformed = d.head()
	c.SupersededBy, c.Tags = d.SupersededBy, d.Tags
	c.Frontmatter, c.Body, c.Content, c.CreatedBy = []byte(d.Frontmatter), d.Body, d.Content, d.CreatedBy
	if rank.Valid {
		r := rank.Int64
		c.Rank = &r
	}
	c.Assignee = assignee.String
	c.CreatedAt, c.UpdatedAt = utc(c.CreatedAt), utc(c.UpdatedAt)
	return &c, nil
}

// GetConcept returns the concept by bundle and path: the bundle's slug by its id, then the concept by its key — two
// indexed lookups. A bundle that is not there answers ErrNotFound too, as a path that is not.
func (s *Store) GetConcept(ctx context.Context, bundleID, path string) (*store.Concept, error) {
	slug, err := s.bundleSlugByID(ctx, bundleID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("get concept: %w", err)
	}
	return s.conceptByKey(ctx, slug+"/"+path)
}

// GetConceptOf is GetConcept for a caller that has the bundle: the concept by its key alone.
func (s *Store) GetConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	return s.conceptByKey(ctx, b.Slug+"/"+path)
}

// StoredConceptOf is the concept as it stands under its key, live or in the trash, with Trashed said: the
// pre-read of a write alone (StoredConceptOf on store.Store).
func (s *Store) StoredConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	c, _, _, err := storedUnderKey(ctx, s.db, b.Slug+"/"+path)
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	if c == nil {
		return nil, store.ErrNotFound
	}
	return c, nil
}

// conceptByKey reads one concept by its key, its tags with it: they are in its row. One that is not there is ErrNotFound.
func (s *Store) conceptByKey(ctx context.Context, key string) (*store.Concept, error) {
	c, err := scanConcept(s.db.QueryRowContext(ctx, `SELECT `+conceptColumns+` FROM concepts c WHERE c.key = $1 AND c.deleted_at IS NULL`, key).Scan)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		return nil, fmt.Errorf("get concept: %w", mapErr(err))
	}
	return c, nil
}
