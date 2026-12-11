package postgres

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The one statement of store.Filter. The two searches and the grep read a chunk through its concept's row, named c,
// and the filter is the condition on that row: written once here, before the ranking or the order, so the limit is
// never spent on a concept the filter excludes. A statement is written for the shape of the filter it is asked
// with, and every value travels as a parameter.

// stmt is one statement being written: its text and its parameters, in the order the text names them.
type stmt struct {
	sql  string
	args []any
}

// param appends a parameter and answers its placeholder.
func (b *stmt) param(v any) string {
	b.args = append(b.args, v)
	return fmt.Sprintf("$%d", len(b.args))
}

// add appends text to the statement.
func (b *stmt) add(sql string) { b.sql += sql }

// allowedBundles is the ids of the bundles a search may read: the bundle asked for, inside the token's restriction.
// ok is false when that bundle is outside the restriction — no hits, and no statement.
func allowedBundles(f *store.Filter) (ids []string, ok bool) {
	if len(f.BundleIDs) == 0 {
		if f.BundleID == "" {
			return nil, true
		}
		return []string{f.BundleID}, true
	}
	if f.BundleID == "" {
		return f.BundleIDs, true
	}
	// A bundle is named: it alone is searched, and only inside the restriction — the service refuses a foreign one
	// before, and this holds with no service at all.
	return []string{f.BundleID}, slices.Contains(f.BundleIDs, f.BundleID)
}

// filter appends the condition of the filter on the concept's row: the allowed bundles, the type, the statuses —
// draft and stable unless the rest is asked for — the path prefix, the created range, the updated range and the
// tags. What the filter does not name is not written, so a search without it has no dead comparison to plan around.
func (b *stmt) filter(f *store.Filter, allowed []string) {
	if len(allowed) > 0 {
		b.sql += ` AND c.bundle_id = ANY(` + b.param(allowed) + `::text[])`
	}
	if f.Type != "" {
		b.sql += ` AND c.type = ` + b.param(f.Type)
	}
	if !f.IncludeNotCurrent {
		b.sql += ` AND c.status = ANY(` + b.param(currentStatuses) + `::text[])`
	}
	if f.PathPrefix != "" {
		b.sql += ` AND starts_with(c.path, ` + b.param(f.PathPrefix) + `)`
	}
	if !f.CreatedAfter.IsZero() {
		b.sql += ` AND c.created_at >= ` + b.param(lowerBound(f.CreatedAfter))
	}
	if !f.CreatedBefore.IsZero() {
		b.sql += ` AND c.created_at <= ` + b.param(f.CreatedBefore.Truncate(time.Millisecond).UTC())
	}
	if !f.UpdatedAfter.IsZero() {
		b.sql += ` AND c.updated_at >= ` + b.param(lowerBound(f.UpdatedAfter))
	}
	if !f.UpdatedBefore.IsZero() {
		b.sql += ` AND c.updated_at <= ` + b.param(f.UpdatedBefore.Truncate(time.Millisecond).UTC())
	}
	if len(f.Tags) > 0 {
		if f.TagsAll {
			for _, tag := range f.Tags {
				b.sql += ` AND EXISTS (SELECT 1 FROM concept_tags ct JOIN tags t ON t.id = ct.tag_id
					WHERE ct.concept_id = c.id AND t.name = ` + b.param(tag) + `)`
			}
		} else {
			b.sql += ` AND EXISTS (SELECT 1 FROM concept_tags ct JOIN tags t ON t.id = ct.tag_id
				WHERE ct.concept_id = c.id AND t.name = ANY(` + b.param(f.Tags) + `::text[]))`
		}
	}
	for _, k := range slices.Sorted(maps.Keys(f.Where)) {
		b.sql += ` AND c.data->>` + b.param(k) + ` = ` + b.param(f.Where[k])
	}
}

// lowerBound is where a created range's lower bound stands: the instant itself at a whole millisecond, the next
// millisecond when it has a fraction. The column keeps whole milliseconds, and the one a fraction falls in is
// before the bound: it is not admitted. Both bounds are inclusive, as Filter says.
func lowerBound(after time.Time) time.Time {
	if after.Nanosecond()%int(time.Millisecond) == 0 {
		return after.UTC()
	}
	return after.Truncate(time.Millisecond).Add(time.Millisecond).UTC()
}
