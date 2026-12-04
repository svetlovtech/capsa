package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// ConceptSummary is a listing entry: what memory_list and the admin listing
// show of a concept. BundleID is its bundle's uuid.
type ConceptSummary struct {
	BundleID    string    `db:"bundle_id" json:"bundle_id"`
	Path        string    `db:"path" json:"path"`
	Type        string    `db:"type" json:"type"`
	Title       string    `db:"title" json:"title"`
	Description string    `db:"description" json:"description"`
	Status      string    `db:"status" json:"status"`
	Version     int       `db:"version" json:"version"`
	UpdatedAt   time.Time `db:"updated_at" json:"updated_at"`
}

// How many rows a request of a listing carries while the listing has no
// limit of its own: rows without a file, and rows with one (measured
// 2026-12-04: 100 concepts with their content are 354 KB on the wire).
const (
	listingPage = 500
	contentPage = 100
)

// currentStatuses are what a listing shows unless it is asked for the rest:
// current knowledge is draft and stable (OKF §5.4).
var currentStatuses = []string{"draft", "stable"}

// skillType is the concept type of a skill, as a file spells it.
const skillType = "Skill"

// The properties of the two listings' rows: the bundle's uuid is a property
// of the concept, so one read carries it.
var (
	summaryProps = []string{"$id", "key", "path", "type", "title", "description", "status", "version", "updated_at", "bundle_id"}
	typedProps   = []string{"$id", "key", "path", "type", "title", "description", "status", "version", "updated_at", "frontmatter"}
	contentProps = []string{"$id", "key", "path", "content"}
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
				p.In("status", currentStatuses)
			}
			return p.Asc("key").Props(summaryProps...)
		},
		props: summaryProps,
		keep:  func(row *Row) bool { return includeNotCurrent || slices.Contains(currentStatuses, row.Str("status")) },
		size:  listingPage,
		of:    summaryOf,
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
// page; zero or less is every concept of the type (the old store's default of
// 50 capped the skill listing, inventory ⚠5).
func (r *Repo) ListConceptsByType(ctx context.Context, slug, typ string, q TypedQuery) ([]TypedConcept, error) {
	l := bundleListing[TypedConcept]{
		page: func() *Page {
			p := NewPage(helixdb.LabelConcept).Eq("type", typ)
			if len(q.Statuses) > 0 {
				p.In("status", q.Statuses)
			}
			return p.Asc("key").Props(typedProps...)
		},
		props: typedProps,
		keep: func(row *Row) bool {
			return row.Str("type") == typ && (len(q.Statuses) == 0 || slices.Contains(q.Statuses, row.Str("status")))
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
		page:  func() *Page { return NewPage(helixdb.LabelConcept).Asc("key").Props(contentProps...) },
		props: contentProps,
		size:  contentPage,
		of:    contentOf,
	}
	out, err := l.read(ctx, r, slug, "", "", 0)
	if err != nil {
		return nil, opErr("list concept contents", err)
	}
	return out, nil
}

// ListSkillConcepts returns every Skill concept of the bundle with its whole
// file, in path order: the SKILL.md of each skill, wherever it is stored.
func (r *Repo) ListSkillConcepts(ctx context.Context, slug string) ([]SkillConcept, error) {
	l := bundleListing[SkillConcept]{
		page: func() *Page {
			return NewPage(helixdb.LabelConcept).Eq("type", skillType).Asc("key").Props(contentProps...)
		},
		props: append(slices.Clone(contentProps), "type"),
		keep:  func(row *Row) bool { return row.Str("type") == skillType },
		size:  contentPage,
		of:    skillOf,
	}
	out, err := l.read(ctx, r, slug, "", "", 0)
	if err != nil {
		return nil, opErr("list skill concepts", err)
	}
	return out, nil
}

// bundleListing is one listing of a bundle's concepts.
type bundleListing[T any] struct {
	// page builds a page: the filters beside the bound, the order and the
	// properties of its rows.
	page func() *Page
	// props is what a row carries — what page asks for, by name.
	props []string
	// keep, when set, is the page's filters judged in Go on the one row that
	// is read by its key (a page's Eq names its parameter, so a second one
	// beside the bound's is refused).
	keep func(*Row) bool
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
// and the first row outside `slug + "/"` ends the listing. A path prefix is a
// raw string prefix, as LIKE was. The concept whose path is the prefix itself
// sorts before that bound; it is read first, by its key.
func (l bundleListing[T]) read(ctx context.Context, r *Repo, slug, prefix, after string, limit int) ([]T, error) {
	var out []T
	prefixKey := slug + "/"
	// take keeps the rows that are the bundle's and under the prefix, up to
	// the limit; done says the walk left the bundle or enough rows are
	// gathered, and added is how many it kept.
	take := func(rows []Row) (done bool, added int, err error) {
		for i := range rows {
			if key := rows[i].Str("key"); !strings.HasPrefix(key, prefixKey) {
				return true, added, rows[i].Err()
			}
			after = rows[i].Str("path")
			if (limit > 0 && len(out) >= limit) || !strings.HasPrefix(after, prefix) {
				continue
			}
			v, err := l.of(&rows[i])
			if err != nil {
				return false, added, err
			}
			out = append(out, v)
			added++
		}
		for i := range rows {
			if err := rows[i].Err(); err != nil {
				return false, added, err
			}
		}
		return limit > 0 && len(out) >= limit, added, nil
	}
	if prefix != "" && prefix > after {
		row, found, err := r.One(ctx, helixdb.LabelConcept, "key", prefixKey+prefix, l.props...)
		if err != nil {
			return nil, err
		}
		if found && (l.keep == nil || l.keep(row)) {
			v, err := l.of(row)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		after = prefix
	}
	if limit > 0 && len(out) >= limit {
		return out, nil
	}
	// A page asks for the rows still wanted; one that added nothing makes
	// the next ask twice as many, so rows to skip cost logarithmically many
	// requests and never a wider page than size.
	var wide int
	for {
		want := l.size
		if limit > 0 {
			want = max(limit-len(out), 1)
		}
		ask := min(l.size, max(want, wide))
		rows, err := r.Rows(ctx, l.page().After("key", prefixKey+max(after, prefix)).Limit(ask))
		if err != nil {
			return nil, err
		}
		done, added, err := take(rows)
		if err != nil || done || len(rows) < ask {
			return out, err
		}
		wide = 0
		if added == 0 {
			wide = min(2*ask, l.size)
		}
	}
}

// summaryOf is a listing entry as its row carries it.
func summaryOf(row *Row) (ConceptSummary, error) {
	s := ConceptSummary{
		BundleID:    row.Str("bundle_id"),
		Path:        row.Str("path"),
		Type:        row.Str("type"),
		Title:       row.Str("title"),
		Description: row.Str("description"),
		Status:      row.Str("status"),
		Version:     row.Int("version"),
		UpdatedAt:   row.Time("updated_at"),
	}
	return s, row.Err()
}

// typedOf is a concept as the task and skill listings read it; the frontmatter
// is stored as JSON text and read as its bytes.
func typedOf(row *Row) (TypedConcept, error) {
	c := TypedConcept{
		ID:          row.ID(),
		Path:        row.Str("path"),
		Type:        row.Str("type"),
		Title:       row.Str("title"),
		Description: row.Str("description"),
		Status:      row.Str("status"),
		Version:     row.Int("version"),
		UpdatedAt:   row.Time("updated_at"),
	}
	if row.Has("frontmatter") {
		c.Frontmatter = []byte(row.Str("frontmatter"))
	}
	return c, row.Err()
}

// contentOf is a concept's identity and its whole file.
func contentOf(row *Row) (ConceptContent, error) {
	c := ConceptContent{ID: row.ID(), Path: row.Str("path"), Content: row.Str("content")}
	return c, row.Err()
}

// skillOf is a Skill concept's identity and its whole file.
func skillOf(row *Row) (SkillConcept, error) {
	c := SkillConcept{ID: row.ID(), Path: row.Str("path"), Content: row.Str("content")}
	return c, row.Err()
}
