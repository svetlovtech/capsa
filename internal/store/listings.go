package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// ErrListingNoPath marks a page of a listing whose row of the bundle carries no path: the walk's
// cursor cannot move past such a row, so the walk ends here instead of asking for the page again.
var ErrListingNoPath = errors.New("capsa: a listing's page carries no path")

// ConceptSummary is a listing entry: what memory_list and the admin listing
// show of a concept. BundleID is its bundle's uuid.
type ConceptSummary struct {
	BundleID    string    `json:"bundle_id"`
	Path        string    `json:"path"`
	Type        string    `json:"type"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// How many rows a request of a listing carries while the listing has no limit
// of its own: rows without a file, and rows with one.
const (
	listingPage = 500
	contentPage = 100
)

// currentStatuses are what a listing shows unless it is asked for the rest:
// current knowledge is draft and stable (OKF §5.4).
var currentStatuses = []string{"draft", "stable"}

// The properties of the two listings' rows: the bundle's uuid is a property
// of the concept, so one read carries it.
var (
	summaryProps = []string{propID, propKey, propPath, propType, propTitle, propDescription, propStatus, propVersion, propUpdatedAt, "bundle_id"}
	typedProps   = []string{propID, propKey, propPath, propType, propTitle, propDescription, propStatus, propVersion, propUpdatedAt, "frontmatter", taskRank}
	contentProps = []string{propID, propKey, propPath, propContent, taskRank}
)

// ListConcepts lists every concept of the bundle under a path prefix, in path
// order. Not-current concepts (deprecated, of an unknown status) are listed
// only on request.
func (r *Repo) ListConcepts(ctx context.Context, slug, prefix string, includeNotCurrent bool) ([]ConceptSummary, error) {
	return r.ListConceptsPage(ctx, slug, prefix, "", 0, includeNotCurrent)
}

// ListConceptsPage lists up to limit concepts of the bundle slug whose path
// is under prefix and comes after the cursor after, in path order; a limit of
// zero or less is every one of them. Not-current concepts are listed only on
// request. The bundle is named by its slug — the prefix of its concepts' keys.
func (r *Repo) ListConceptsPage(ctx context.Context, slug, prefix, after string, limit int, includeNotCurrent bool) ([]ConceptSummary, error) {
	l := bundleListing[ConceptSummary]{
		page: func() *Page {
			p := NewPage(helixdb.LabelConcept)
			if !includeNotCurrent {
				p.In(propStatus, currentStatuses)
			}
			return p.Asc(propKey).Props(summaryProps...)
		},
		size: listingPage,
		of:   summaryOf,
	}
	out, err := l.read(ctx, r, slug, prefix, after, limit)
	if err != nil {
		return nil, opErr("list concepts", err)
	}
	return out, nil
}

// ListConceptsByType lists the concepts of the bundle with the type, in path
// order, a page at a time: under TypedQuery.Prefix, with one of
// TypedQuery.Statuses (none given: every status — a task's status is its
// lifecycle, not its currency, so not-current concepts are listed here on
// purpose), after the cursor TypedQuery.After. TypedQuery.Limit caps the
// page; zero or less is every concept of the type.
func (r *Repo) ListConceptsByType(ctx context.Context, slug, typ string, q TypedQuery) ([]TypedConcept, error) {
	l := bundleListing[TypedConcept]{
		page: func() *Page {
			p := NewPage(helixdb.LabelConcept).Eq(propType, typ)
			if len(q.Statuses) > 0 {
				p.In(propStatus, q.Statuses)
			}
			return p.Asc(propKey).Props(typedProps...)
		},
		size: listingPage,
		of:   typedOf,
	}
	out, err := l.read(ctx, r, slug, q.Prefix, q.After, q.Limit)
	if err != nil {
		return nil, opErr("list concepts by type", err)
	}
	return out, nil
}

// ListConceptContents returns the id, the path and the whole file of every
// concept of the bundle — any type, any status — in path order: what the
// service parses the links of a bundle from, and what an export writes back.
func (r *Repo) ListConceptContents(ctx context.Context, slug string) ([]ConceptContent, error) {
	l := bundleListing[ConceptContent]{
		page: func() *Page { return NewPage(helixdb.LabelConcept).Asc(propKey).Props(contentProps...) },
		size: contentPage,
		of:   contentOf,
	}
	out, err := l.read(ctx, r, slug, "", "", 0)
	if err != nil {
		return nil, opErr("list concept contents", err)
	}
	return out, nil
}

// listingWalk is one run of bundleListing's read over a bundle: the rows
// gathered so far, the cursor and the bound.
type listingWalk[T any] struct {
	l         bundleListing[T]
	r         *Repo
	prefixKey string
	prefix    string
	// after is the cursor: moved by every row of the bundle the walk meets,
	// listed or skipped.
	after string
	limit int
	out   []T
}

// bundleListing is one listing of a bundle's concepts.
type bundleListing[T any] struct {
	// page builds a page: the filters beside the bound, the order and the
	// properties of its rows — the key and the path among them, for the walk
	// reads the first to know it left the bundle and moves its cursor by the
	// second.
	page func() *Page
	// size is how many rows a request asks while the listing has no limit.
	size int
	// of is a row as the listing answers it.
	of func(*Row) (T, error)
}

// read lists, in key order, the concepts of the bundle slug whose path is
// under prefix and after the cursor after: a native page at a time (doc.go,
// rule 1), cut here at the bundle's end. limit of zero or less is every
// concept.
//
// The key is `slug + "/" + path`, and a bundle's keys are contiguous, so the
// lower bound is the cursor's — the prefix's when the cursor is before it —
// and the first row outside `slug + "/"` ends the listing. The concept whose
// path is the prefix itself sorts before that bound; it is read first, by its key.
func (l bundleListing[T]) read(ctx context.Context, r *Repo, slug, prefix, after string, limit int) ([]T, error) {
	w := listingWalk[T]{l: l, r: r, prefixKey: slug + "/", prefix: prefix, after: after, limit: limit}
	if prefix != "" && prefix > after {
		if done, err := w.prefixOwn(ctx); err != nil || done {
			return w.out, err
		}
	}
	if w.full() {
		return w.out, nil
	}
	return w.walk(ctx)
}

// prefixOwn reads the concept whose path is the prefix itself, by its key,
// before the pages: done says the walk ends with it.
func (w *listingWalk[T]) prefixOwn(ctx context.Context) (done bool, err error) {
	// A one-member list is the key's equality: a page's Eq names its
	// parameter without a number, so a second one beside the page's own
	// is refused.
	rows, err := w.r.Rows(ctx, w.l.page().In(propKey, []string{w.prefixKey + w.prefix}).Limit(1))
	if err != nil {
		return false, err
	}
	done, _, err = w.take(rows)
	return done, err
}

// full says enough rows are gathered for the limit.
func (w *listingWalk[T]) full() bool {
	return w.limit > 0 && len(w.out) >= w.limit
}

// skips says a row of the bundle is not listed: enough rows are gathered, or
// its path is not under the prefix.
func (w *listingWalk[T]) skips(path string) bool {
	return w.full() || !strings.HasPrefix(path, w.prefix)
}

// walk reads the pages behind the cursor until the bundle ends, enough rows
// are gathered or a page comes short. A page asks for the rows still wanted;
// one that added nothing makes the next ask twice as many, so rows to skip
// cost logarithmically many requests and never a wider page than size.
func (w *listingWalk[T]) walk(ctx context.Context) ([]T, error) {
	var wide int
	for {
		ask := w.askFor(wide)
		rows, err := w.r.Rows(ctx, w.l.page().After(propKey, w.prefixKey+max(w.after, w.prefix)).Limit(ask))
		if err != nil {
			return nil, err
		}
		done, added, err := w.take(rows)
		if err != nil || done || len(rows) < ask {
			return w.out, err
		}
		wide = 0
		if added == 0 {
			wide = min(2*ask, w.l.size)
		}
	}
}

// askFor is how many rows the next page asks for: the rows still wanted, or
// the wider ask after a page that added nothing, never more than size.
func (w *listingWalk[T]) askFor(wide int) int {
	want := w.l.size
	if w.limit > 0 {
		want = max(w.limit-len(w.out), 1)
	}
	return min(w.l.size, max(want, wide))
}

// take keeps the rows that are the bundle's and under the prefix, up to the
// limit; done says the walk left the bundle or enough rows are gathered, and
// added is how many it kept. A row of the bundle that carries no path ends
// the walk by ErrListingNoPath: the cursor could not move past it.
func (w *listingWalk[T]) take(rows []Row) (done bool, added int, err error) {
	for i := range rows {
		if key := rows[i].Str(propKey); !strings.HasPrefix(key, w.prefixKey) {
			return true, added, rows[i].Err()
		}
		w.after = rows[i].Str(propPath)
		if !rows[i].Has(propPath) {
			// A page the cursor cannot move past would be asked again whole,
			// for ever: the walk ends here, by an error.
			return false, added, fmt.Errorf("%w: the page's row %d carries no path", ErrListingNoPath, i)
		}
		if w.skips(w.after) {
			continue
		}
		v, err := w.l.of(&rows[i])
		if err != nil {
			return false, added, err
		}
		w.out = append(w.out, v)
		added++
	}
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return false, added, err
		}
	}
	return w.full(), added, nil
}

// summaryOf is a listing entry as its row carries it.
func summaryOf(row *Row) (ConceptSummary, error) {
	s := ConceptSummary{
		BundleID:    row.Str("bundle_id"),
		Path:        row.Str(propPath),
		Type:        row.Str(propType),
		Title:       row.Str(propTitle),
		Description: row.Str(propDescription),
		Status:      row.Str(propStatus),
		Version:     row.Int(propVersion),
		UpdatedAt:   row.Time(propUpdatedAt),
	}
	return s, row.Err()
}

// typedOf is a concept as the task listing reads it; the frontmatter
// is stored as JSON text and read as its bytes.
func typedOf(row *Row) (TypedConcept, error) {
	c := TypedConcept{
		ID:          row.ID(),
		Path:        row.Str(propPath),
		Type:        row.Str(propType),
		Title:       row.Str(propTitle),
		Description: row.Str(propDescription),
		Status:      row.Str(propStatus),
		Version:     row.Int(propVersion),
		UpdatedAt:   row.Time(propUpdatedAt),
	}
	if row.Has(taskRank) {
		rank := row.Int64(taskRank)
		c.Rank = &rank
	}
	if row.Has("frontmatter") {
		c.Frontmatter = []byte(row.Str("frontmatter"))
	}
	return c, row.Err()
}

// contentOf is a concept's identity and its whole file.
func contentOf(row *Row) (ConceptContent, error) {
	c := ConceptContent{ID: row.ID(), Path: row.Str(propPath), Content: row.Str(propContent)}
	if row.Has(taskRank) {
		rank := row.Int64(taskRank)
		c.Rank = &rank
	}
	return c, row.Err()
}
