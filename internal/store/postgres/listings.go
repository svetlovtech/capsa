package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// The listings of a bundle's concepts. A bundle is named by its slug — the prefix of its concepts' keys — and a
// bundle's keys are contiguous in byte order, so a listing is a range: one indexed query from its cursor.

// listingPage is how many rows one round of a listing reads when the listing has no limit of its own.
const listingPage = 500

// bundleEnd is where a bundle's keys end: every key under slug + "/" sorts before it, and no key of another bundle
// between — "/" is the byte before "0".
func bundleEnd(slug string) string { return slug + "0" }

// keyAfterPrefix is the first text, in byte order, that does not start with prefix: the prefix with its last rune one
// higher. A rune that is the last code point is dropped and the one before it is raised; of a prefix made of them
// alone nothing is left (""), and the caller ends its range elsewhere. The answer is a valid UTF-8 text, as a key
// is: it crosses to the server as a parameter.
func keyAfterPrefix(prefix string) string {
	for prefix != "" {
		r, size := utf8.DecodeLastRuneInString(prefix)
		if r < utf8.MaxRune {
			next := r + 1
			if r == 0xD7FF {
				next = 0xE000 // the surrogates are no text
			}
			return prefix[:len(prefix)-size] + string(utf8.AppendRune(nil, next))
		}
		prefix = prefix[:len(prefix)-size]
	}
	return ""
}

// listingQuery is a listing's statement: the columns it reads, the condition that names the bundle's rows (its
// parameters first), then the type, the statuses, the where keys, in the order of the keys. The listing asks for
// no type and for the current statuses alone — its default —: a type whose concepts are never current knowledge
// (neverCurrent) is left out there, whatever status one stands at. A type named is asked positively, and a listing
// of every status lists every type: the export walks it, and the links are read from every concept.
func listingQuery(columns, keyCond string, keys []any, typ string, statuses []string, where map[string]string, neverCurrent []string) (query string, args []any) {
	query = `SELECT ` + columns + `, c.key FROM concepts c WHERE (` + keyCond + `) AND c.deleted_at IS NULL`
	args = keys
	wheres := make([]string, 0, len(where))
	if typ != "" {
		args = append(args, typ)
		query += fmt.Sprintf(` AND c.type = $%d`, len(args))
	}
	if len(statuses) > 0 {
		args = append(args, statuses)
		query += fmt.Sprintf(` AND c.status = ANY($%d::text[])`, len(args))
		if typ == "" && len(neverCurrent) > 0 {
			args = append(args, neverCurrent)
			query += fmt.Sprintf(` AND c.type <> ALL($%d::text[])`, len(args))
		}
	}
	for _, k := range slices.Sorted(maps.Keys(where)) {
		wheres = append(wheres, frontmatterIs(func(v any) string {
			args = append(args, v)
			return fmt.Sprintf("$%d", len(args))
		}, k, where[k]))
	}
	return query + strings.Join(wheres, "") + orderByKey, args
}

// orderByKey closes every statement of listingQuery: a condition added after it is set before it.
const orderByKey = ` ORDER BY c.key`

// listBundle lists, in path order, the concepts of the bundle slug whose path is under prefix and after the cursor
// after: with the type ("" any) and one of the statuses (nil: every one). limit of zero or less is every one.
// gathered is how many rows the caller keeps so far; each reads one — its last column is the concept's key — and
// answers that key. The concept whose path is the prefix itself sorts before the prefix's own bound: it is read
// first, by its key. The range ends where the prefix does: a listing under a narrow prefix of a large bundle reads
// no row of another path.
func (s *Store) listBundle(ctx context.Context, slug, prefix, after, typ string, statuses []string, assignee string, where map[string]string, limit int, columns string, each func(*sql.Rows) (string, error), gathered func() int) error {
	return s.listBundleOf(ctx, slug, prefix, after, typ, statuses, assignee, false, where, limit, columns, each, gathered)
}

// listBundleOf is listBundle judging the addressee two ways: assignee names an account, and unassigned keeps the
// tasks addressed to nobody alone.
func (s *Store) listBundleOf(ctx context.Context, slug, prefix, after, typ string, statuses []string, assignee string, unassigned bool, where map[string]string, limit int, columns string, each func(*sql.Rows) (string, error), gathered func() int) error {
	_, never := s.currentLists()
	// addressed keeps the tasks addressed to one account alone, or to nobody alone — the column the write keeps
	// beside the rank; neither named, every row of the range is read. The condition stands before the order, as a
	// where key's does. The two are never named together: the service refuses the mix before the store is asked.
	addressed := func(q string, args []any) (string, []any) {
		if assignee == "" && !unassigned {
			return q, args
		}
		if unassigned {
			// No parameter: the tasks addressed to nobody are told by the column alone.
			return strings.TrimSuffix(q, orderByKey) + ` AND c.assignee IS NULL` + orderByKey, args
		}
		args = append(slices.Clone(args), assignee)
		return strings.TrimSuffix(q, orderByKey) + fmt.Sprintf(` AND c.assignee = $%d`, len(args)) + orderByKey, args
	}
	read := func(q string, args ...any) (n int, last string, err error) {
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return 0, "", mapErr(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if key, err := each(rows); err != nil {
				return n, last, err
			} else {
				last = key
			}
			n++
		}
		return n, last, mapErr(rows.Err())
	}
	if prefix != "" && prefix > after {
		q, args := addressed(listingQuery(columns, `c.key = $1`, []any{slug + "/" + prefix}, typ, statuses, where, never))
		if _, _, err := read(q+` LIMIT 1`, args...); err != nil {
			return err
		}
		if limit > 0 && gathered() >= limit {
			return nil // the page is full with the concept whose path is the prefix
		}
	}
	hi := bundleEnd(slug)
	if end := keyAfterPrefix(slug + "/" + prefix); end != "" {
		hi = end
	}
	var cursor string
	for {
		ask := listingPage
		if limit > 0 {
			ask = max(limit-gathered(), 1)
		}
		lo := slug + "/" + max(after, prefix)
		if cursor != "" {
			lo = cursor
		}
		q, args := addressed(listingQuery(columns, `c.key > $1 AND c.key < $2`, []any{lo, hi}, typ, statuses, where, never))
		n, last, err := read(q+fmt.Sprintf(` LIMIT %d`, ask), args...)
		switch {
		case err != nil:
			return err
		case n < ask, limit > 0 && gathered() >= limit:
			return nil // the bundle ended, or enough rows are gathered
		}
		cursor = last
	}
}

// bodyHead is the body's head a row carries with it: its first 1 024 characters — store.BodyHeadRunes, as PostgreSQL
// counts them; the suite pins the two together. The
// service shows the first line of prose among them in place of a description the frontmatter has none of. It is
// content: it goes as far as the service, which clears it before the row leaves.
const bodyHead = `COALESCE(left(c.data->>'body', 1024), '')`

// contentBytes is the content's size in bytes — the file as memory_get answers it whole: store.Hit.Bytes and
// ConceptSummary.Bytes. Computed of the stored text, under no column and no migration.
const contentBytes = `COALESCE(octet_length(c.data->>'content'), 0)`

// ListConcepts lists every concept of the bundle under a path prefix, in path order. Not-current concepts
// (deprecated, of an unknown status) are listed only on request.
func (s *Store) ListConcepts(ctx context.Context, slug, prefix string, includeNotCurrent bool) ([]store.ConceptSummary, error) {
	return s.ListConceptsPage(ctx, slug, prefix, "", nil, 0, includeNotCurrent)
}

// ListConceptsPage lists up to limit concepts of the bundle slug whose path is under prefix and comes after the
// cursor after, in path order; a limit of zero or less is every one of them. Not-current concepts are listed only
// on request, and a type whose concepts are never current knowledge — a Task — is left out of the default,
// whatever status one stands at.
func (s *Store) ListConceptsPage(ctx context.Context, slug, prefix, after string, where map[string]string, limit int, includeNotCurrent bool) ([]store.ConceptSummary, error) {
	var statuses []string
	if !includeNotCurrent {
		statuses, _ = s.currentLists()
	}
	var out []store.ConceptSummary
	err := s.listBundle(ctx, slug, prefix, after, "", statuses, "", where, limit,
		`c.bundle_id, c.path, c.type, COALESCE(c.data->>'title', ''), COALESCE(c.data->>'description', ''), c.status, c.version, c.updated_at, `+bodyHead+`, `+contentBytes,
		func(rows *sql.Rows) (string, error) {
			var v store.ConceptSummary
			var key string
			if err := rows.Scan(&v.BundleID, &v.Path, &v.Type, &v.Title, &v.Description, &v.Status, &v.Version, &v.UpdatedAt, &v.BodyHead, &v.Bytes, &key); err != nil {
				return "", mapErr(err)
			}
			if strings.HasPrefix(v.Path, prefix) {
				v.UpdatedAt = utc(v.UpdatedAt)
				out = append(out, v)
			}
			return key, nil
		}, func() int { return len(out) })
	if err != nil {
		return nil, fmt.Errorf("list concepts: %w", err)
	}
	return out, nil
}

// staleAtSQL says a concept's row is stale at the clock given as the next parameter: its stale_after has passed, or
// is malformed — the rule of Hit.StaleAt, read as the freshness count reads it. A row that names neither is not stale.
const staleAtSQL = `COALESCE((c.data->>'stale_malformed')::boolean, false) OR COALESCE((c.data->>'stale_after')::bigint <= `

// ListConceptPaths names the live concepts the filter keeps, in path order — the first limit, every one under a
// limit of one or less — and how many it keeps in all: each with its version, its status and its type. The filter is
// the searches' own statement on the concept's row; the stale filter, which a search applies to the candidates it
// ranked, is asked of the row here, and Statuses keeps the concepts a status stands at. A type whose concepts are
// never current knowledge is not a document to retire and never stands among the rows. The count is the statement's own, read with the page.
func (s *Store) ListConceptPaths(ctx context.Context, f *store.Filter, limit int) (rows []store.PathRow, count int, err error) {
	allowed, ok := allowedBundles(f)
	if !ok {
		return nil, 0, nil
	}
	q := &stmt{}
	q.sql = `SELECT c.path, c.version, c.status, c.type, COUNT(*) OVER () FROM concepts c WHERE c.deleted_at IS NULL`
	s.filter(q, f, allowed)
	if !f.Stale.None() {
		stale := staleAtSQL + q.param(time.Now().UnixMilli()) + `, false)`
		if f.Stale == store.StaleOnly {
			q.add(` AND (` + stale + `)`)
		} else {
			q.add(` AND NOT (` + stale + `)`)
		}
	}
	q.add(` ORDER BY c.path COLLATE "C"`)
	if limit > 0 {
		q.add(` LIMIT ` + q.param(limit))
	}
	rs, err := s.db.QueryContext(ctx, q.sql, q.args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list concept paths: %w", mapErr(err))
	}
	defer func() { _ = rs.Close() }()
	out := []store.PathRow{}
	for rs.Next() {
		var r store.PathRow
		if err := rs.Scan(&r.Path, &r.Version, &r.Status, &r.Type, &count); err != nil {
			return nil, 0, fmt.Errorf("list concept paths: %w", mapErr(err))
		}
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		return nil, 0, fmt.Errorf("list concept paths: %w", mapErr(err))
	}
	return out, count, nil
}

// ListConceptsByType lists the concepts of the bundle with the type, in path order: under TypedQuery.Prefix, with
// one of TypedQuery.Statuses (none given: every status — a task's status is its lifecycle, not its currency, so
// not-current concepts are listed here on purpose), after the cursor TypedQuery.After. TypedQuery.Limit caps the
// page; zero or less is every concept of the type. TypedQuery.Assignee keeps the tasks addressed to one account,
// and TypedQuery.Unassigned the ones addressed to nobody.
func (s *Store) ListConceptsByType(ctx context.Context, slug, typ string, q store.TypedQuery) ([]store.TypedConcept, error) { //nolint:gocritic // the interface takes a query by value, as the listings take theirs
	var out []store.TypedConcept
	err := s.listBundleOf(ctx, slug, q.Prefix, q.After, typ, q.Statuses, q.Assignee, q.Unassigned, nil, q.Limit,
		// The frontmatter is read as it stands — absent is nil, an empty one is empty bytes — never filled in.
		`c.id, c.path, c.type, COALESCE(c.data->>'title', ''), COALESCE(c.data->>'description', ''), c.status, c.version, c.updated_at, c.data->>'frontmatter', c.rank, COALESCE(c.assignee, '')`,
		func(rows *sql.Rows) (string, error) {
			var (
				v           store.TypedConcept
				frontmatter sql.Null[string]
				rank        sql.NullInt64
				key         string
			)
			if err := rows.Scan(&v.ID, &v.Path, &v.Type, &v.Title, &v.Description, &v.Status, &v.Version, &v.UpdatedAt, &frontmatter, &rank, &v.Assignee, &key); err != nil {
				return "", mapErr(err)
			}
			if frontmatter.Valid {
				v.Frontmatter = []byte(frontmatter.V)
			}
			if strings.HasPrefix(v.Path, q.Prefix) {
				if rank.Valid {
					r := rank.Int64
					v.Rank = &r
				}
				v.UpdatedAt = utc(v.UpdatedAt)
				out = append(out, v)
			}
			return key, nil
		}, func() int { return len(out) })
	if err != nil {
		return nil, fmt.Errorf("list concepts by type: %w", err)
	}
	return out, nil
}

// ListConceptContents returns the id, the path and the whole file of every concept of the bundle — any type, any
// status — in path order: what the service parses the links of a bundle from, and what an export writes back.
func (s *Store) ListConceptContents(ctx context.Context, slug string) ([]store.ConceptContent, error) {
	var out []store.ConceptContent
	err := s.listBundle(ctx, slug, "", "", "", nil, "", nil, 0,
		`c.id, c.path, COALESCE(c.data->>'content', ''), c.rank, c.version, c.updated_at`,
		func(rows *sql.Rows) (string, error) {
			var (
				v    store.ConceptContent
				rank sql.NullInt64
				key  string
			)
			if err := rows.Scan(&v.ID, &v.Path, &v.Content, &rank, &v.Version, &v.UpdatedAt, &key); err != nil {
				return "", mapErr(err)
			}
			if rank.Valid {
				r := rank.Int64
				v.Rank = &r
			}
			v.UpdatedAt = utc(v.UpdatedAt)
			out = append(out, v)
			return key, nil
		}, func() int { return len(out) })
	if err != nil {
		return nil, fmt.Errorf("list concept contents: %w", err)
	}
	return out, nil
}
