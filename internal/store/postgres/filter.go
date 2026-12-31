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

// filter appends the condition of the filter on the concept's row: the allowed bundles, the type, the store's
// never-current types never, unless the read asks for them beside itself, the statuses — draft and stable unless
// the rest is asked for — the path prefix, the exact path, the created range, the updated
// range, the excluded paths, the source, the generated range, the tags and the frontmatter's keys. What the
// filter does not name is not written, so a search without it has no dead comparison to plan around.
//
// The two lists are the store's, built from the table of the types' rules at the open and crossed as parameters: a
// type whose concepts are never current knowledge is excluded by its type and not by its status alone — a Task is
// not current knowledge whatever status it stands at, the not-current asked for or not, and the vocabulary reads one
// stored at stable, which an absent status reads as, as an open task, so the status clause let it through. A filter
// that names such a type keeps nothing: the two clauses contradict. IncludeNotCurrentTypes lifts the type's
// exclusion alone — a read of one named document admits the type the concept's own read admitted; the searches
// keep it.
func (s *Store) filter(b *stmt, f *store.Filter, allowed []string) {
	current, neverCurrent := s.currentLists()
	if len(allowed) > 0 {
		b.sql += ` AND c.bundle_id = ANY(` + b.param(allowed) + `::text[])`
	}
	if f.Type != "" {
		b.sql += ` AND c.type = ` + b.param(f.Type)
	}
	if !f.IncludeNotCurrent {
		b.sql += ` AND c.status = ANY(` + b.param(current) + `::text[])`
	}
	if !f.IncludeNotCurrentTypes {
		b.sql += ` AND c.type <> ALL(` + b.param(neverCurrent) + `::text[])`
	}
	if len(f.Statuses) > 0 {
		b.sql += ` AND c.status = ANY(` + b.param(f.Statuses) + `::text[])`
	}
	if f.PathPrefix != "" {
		b.sql += ` AND starts_with(c.path, ` + b.param(f.PathPrefix) + `)`
	}
	if f.PathExact != "" {
		b.sql += ` AND c.path = ` + b.param(f.PathExact)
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
	for _, prefix := range f.ExcludePathPrefixes {
		b.sql += ` AND NOT starts_with(c.path, ` + b.param(prefix) + `)`
	}
	if f.Source != "" {
		b.add(sourceStartsWith(b.param, f.Source))
	}
	if !f.GeneratedAfter.IsZero() || !f.GeneratedBefore.IsZero() {
		b.add(generatedBetween(b.param, f.GeneratedAfter, f.GeneratedBefore))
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
		b.add(frontmatterIs(b.param, k, f.Where[k]))
	}
}

// frontmatterIs is the condition of one where key on the concept's row, and the one place it is written: the
// searches' prefilter and the listing ask it. A concept's frontmatter is kept in its data as one JSON text, so the
// text is parsed and read at the key. The value is compared as text when it is a scalar — a string, a number or a
// boolean: `->` would answer an array's or an object's JSON text, and jsonb_typeof stands before the comparison.
// A key that is absent, or whose value is an array, an object or a null, never equals; nor does a row whose
// frontmatter is no JSON — absent, or not an object — which pg_input_is_valid keeps from failing the cast. param
// takes a value and answers its placeholder: the key, then the value.
func frontmatterIs(param func(any) string, key, value string) string {
	const fm = `(c.data->>'frontmatter')`
	k, v := param(key), param(value)
	return ` AND CASE WHEN pg_input_is_valid(` + fm + `, 'jsonb')
		THEN jsonb_typeof(` + fm + `::jsonb -> ` + k + `) IN ('string', 'number', 'boolean') AND ` + fm + `::jsonb ->> ` + k + ` = ` + v + `
		ELSE false END`
}

// sourceStartsWith is the condition of Filter.Source on the concept's row: a `sources` entry whose
// `resource` starts with the value. The entries are read where frontmatterIs reads a key — a list, or a bare
// mapping as the one entry OKF reads it as — and a resource is compared as the scalar it is, never as the
// JSON text of an array or an object. A row with no entry, and one whose frontmatter is no JSON, is
// outside. param takes the value and answers its placeholder.
func sourceStartsWith(param func(any) string, source string) string {
	const fm = `(c.data->>'frontmatter')`
	sources := fm + `::jsonb -> 'sources'`
	return ` AND CASE WHEN pg_input_is_valid(` + fm + `, 'jsonb')
		THEN EXISTS (SELECT 1 FROM jsonb_array_elements(CASE jsonb_typeof(` + sources + `)
			WHEN 'array' THEN ` + sources + ` WHEN 'object' THEN jsonb_build_array(` + sources + `) END) e
			WHERE jsonb_typeof(e -> 'resource') IN ('string', 'number', 'boolean') AND starts_with(e ->> 'resource', ` + param(source) + `))
		ELSE false END`
}

// generatedBetween is the condition of the generated range on the concept's row: `generated.at` of the
// frontmatter, the document's own date, at or after the one bound and at or before the other — the sides
// the filter names alone. The stamp is read as a time when the base reads it so (pg_input_is_valid keeps
// a row it cannot from failing the cast); a row without one is outside, as one outside a range is never a
// candidate. A full date is its midnight UTC — as OKF reads it — and not the session's zone: every other
// shape the base reads itself. The bounds are compared as they stand, never raised to the next
// millisecond as a column's are: the stamp keeps the fraction its file wrote. param takes a bound and
// answers its placeholder.
func generatedBetween(param func(any) string, after, before time.Time) string {
	stamp := `(c.data->>'frontmatter')::jsonb -> 'generated' ->> 'at'`
	value := `(` + stamp + `)` // in parentheses: a cast binds closer than the operator that reads it
	read := `CASE WHEN ` + value + ` ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'
		THEN ` + value + `::date::timestamp AT TIME ZONE 'UTC' ELSE ` + value + `::timestamptz END`
	sql := ` AND CASE WHEN pg_input_is_valid(` + stamp + `, 'timestamptz') THEN `
	sep := ""
	if !after.IsZero() {
		sql += `(` + read + `) >= ` + param(after.UTC())
		sep = " AND "
	}
	if !before.IsZero() {
		sql += sep + `(` + read + `) <= ` + param(before.UTC())
	}
	return sql + ` ELSE false END`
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
