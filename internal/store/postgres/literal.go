package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The literal search (memory_grep) over the stored files: the lines of a bundle's concepts that hold a string as
// written, cut by the store's own cutting (store.CutLiteral), which the line break, the limit and the cursor rule.
// What changes with the database is the round alone: the next page of concepts behind the key, in byte order.

// SearchLiteral answers the lines of one bundle's concepts that hold the needle as written — at most limit, with
// their context — current or not, a Task alike. The token's restriction holds as in every search: the bundle asked
// for is searched only inside it, and no statement is made for one outside. Filter.PathPrefix narrows the walk to the
// concepts under it, and its created range to those first written between its two times.
//
// It is a walk over the stored source of the bundle's concepts, in the order of the concepts' keys: a round reads
// the next page of concepts behind the cursor and the needle is looked for here, line by line — a literal, never a
// pattern. skip is where a cursor continues. A page ends at the limit (Next: behind its last line) or at the end of
// what the prefix keeps (Next: nil).
func (s *Store) SearchLiteral(ctx context.Context, slug string, q store.LiteralQuery, f *store.Filter, skip store.LiteralPos, limit int) (*store.LiteralPage, error) {
	page := &store.LiteralPage{Matches: []store.LiteralMatch{}}
	allowed, ok := bundlesAllowed(f)
	if !ok || limit <= 0 || q.Needle == "" {
		return page, nil // a bundle outside the token's restriction, or nothing asked: no statement
	}
	pos := skip
	for range store.LiteralRounds {
		concepts, err := s.literalConcepts(ctx, slug, allowed, pos, f)
		if err != nil {
			return nil, err
		}
		kept := store.UnderPrefix(concepts, f.PathPrefix)
		out, end, full := store.CutLiteral(kept, q, pos, limit)
		page.Matches = append(page.Matches, out...)
		switch {
		case full:
			next := page.Matches[len(page.Matches)-1].Pos
			page.Next = &next
			return page, nil
		case len(kept) < store.LiteralBatch:
			return page, nil // the limit is not reached, and the bundle or the prefix ended
		}
		pos = end
	}
	// Every round brought a full page and no line filled the limit: the answer says a next page follows, from
	// behind the last concept read.
	page.Next = &pos
	return page, nil
}

// bundlesAllowed names the bundles a literal search may read, and false when the bundle asked for is outside the
// token's restriction. It is the rule of every search, written here until the filter's condition stands once.
func bundlesAllowed(f *store.Filter) (ids []string, ok bool) {
	if len(f.BundleIDs) == 0 {
		if f.BundleID == "" {
			return nil, true
		}
		return []string{f.BundleID}, true
	}
	if f.BundleID == "" {
		return f.BundleIDs, true
	}
	// A bundle is named: it alone is searched, and only inside the restriction.
	return []string{f.BundleID}, slices.Contains(f.BundleIDs, f.BundleID)
}

// literalConcepts is one statement: the next page of the bundle's concepts behind pos, in the order of the keys
// (byte order), with their stored source. The bundle's keys are contiguous, so the walk is bounded by the bundle's
// end and never reads another bundle's. The token's restriction stands beside the bound: a cursor's key is not
// signed, and no row of another bundle comes back. Under a prefix the bound is the prefix's start.
func (s *Store) literalConcepts(ctx context.Context, slug string, allowed []string, pos store.LiteralPos, f *store.Filter) ([]store.LiteralConcept, error) {
	query := `SELECT c.key, c.path, COALESCE(c.data->>'content', ''), (c.data->>'stale_after')::bigint,
			COALESCE((c.data->>'stale_malformed')::boolean, false)
		FROM concepts c WHERE c.key >= $1 AND c.key < $2`
	args := []any{max(pos.Key, slug+"/"+f.PathPrefix), bundleEnd(slug)}
	if len(allowed) > 0 {
		args = append(args, allowed)
		query += fmt.Sprintf(` AND c.bundle_id = ANY($%d::text[])`, len(args))
	}
	if !f.CreatedAfter.IsZero() {
		args = append(args, f.CreatedAfter)
		query += fmt.Sprintf(` AND c.created_at >= $%d`, len(args))
	}
	if !f.CreatedBefore.IsZero() {
		args = append(args, f.CreatedBefore)
		query += fmt.Sprintf(` AND c.created_at <= $%d`, len(args))
	}
	rows, err := s.db.QueryContext(ctx, query+fmt.Sprintf(` ORDER BY c.key LIMIT %d`, store.LiteralBatch), args...)
	if err != nil {
		return nil, fmt.Errorf("literal search: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []store.LiteralConcept
	for rows.Next() {
		var (
			c     store.LiteralConcept
			after sql.NullInt64
		)
		if err := rows.Scan(&c.Key, &c.Path, &c.Content, &after, &c.StaleMalformed); err != nil {
			return nil, fmt.Errorf("literal search: %w", mapErr(err))
		}
		if after.Valid {
			at := time.UnixMilli(after.Int64).UTC()
			c.StaleAfter = &at
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}
