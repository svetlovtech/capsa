package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The reviewed set: a case per row, written from a logged search; its audit row in the same transaction, the row
// first and the audit row last; and the results a run over the set writes on its rows.

const opEvalCases = "eval cases"

// evalCaseColumns is what a read of a case selects, in scanEvalCase's order.
const evalCaseColumns = `id, bundle_id, query, tool, mode, path, section, from_entry, kept_by, kept_at, result, result_at, regressed`

// scanEvalCase decodes one row of evalCaseColumns: the instants read back as UTC, at the milliseconds the
// columns keep.
func scanEvalCase(scan func(dest ...any) error) (store.EvalCase, error) {
	var (
		c   store.EvalCase
		at  sql.NullTime
		err error
	)
	if err = scan(&c.ID, &c.BundleID, &c.Query, &c.Tool, &c.Mode, &c.Path, &c.Section, &c.FromEntry, &c.KeptBy, &c.KeptAt, &c.Result, &at, &c.Regressed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return store.EvalCase{}, store.ErrNotFound
		}
		return store.EvalCase{}, mapErr(err)
	}
	c.KeptAt = utc(c.KeptAt)
	if at.Valid {
		resultAt := utc(at.Time)
		c.ResultAt = &resultAt
	}
	return c, nil
}

// evalCaseOfBundles keeps the cases of the given bases: the restriction is the statement's filter. None given,
// every base's — the clause is empty and so are the arguments. The condition is joined to the statement's with
// AND; the parameter is numbered after the statement's own.
func evalCaseOfBundles(bundleIDs []string, before int) (condition string, args []any) {
	if len(bundleIDs) == 0 {
		return "", nil
	}
	return fmt.Sprintf(` AND bundle_id = ANY($%d::text[])`, before+1), []any{bundleIDs}
}

// EvalCases answers the cases of the given bases in one statement, oldest first; none given, every base's.
func (s *Store) EvalCases(ctx context.Context, bundleIDs []string) ([]store.EvalCase, error) {
	out := []store.EvalCase{}
	ofBundles, args := evalCaseOfBundles(bundleIDs, 0)
	rows, err := s.db.QueryContext(ctx, `SELECT `+evalCaseColumns+` FROM eval_cases WHERE true`+ofBundles+` ORDER BY id`, args...) //nolint:gosec // the clause is made of this file's constants; a value is a parameter
	if err != nil {
		return nil, fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		c, err := scanEvalCase(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", opEvalCases, err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
	}
	return out, nil
}

// EvalCase answers the case of the id among the given bases; ErrNotFound for one outside them, as for an id no
// case has — the caller learns no case it was not given.
func (s *Store) EvalCase(ctx context.Context, bundleIDs []string, id int64) (*store.EvalCase, error) {
	ofBundles, args := evalCaseOfBundles(bundleIDs, 1)
	c, err := scanEvalCase(s.db.QueryRowContext(ctx, `SELECT `+evalCaseColumns+` FROM eval_cases WHERE id = $1`+ofBundles, append([]any{id}, args...)...).Scan)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%s: %w", opEvalCases, err) // a case outside the bundles: the sentinel as it is
		}
		return nil, fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
	}
	return &c, nil
}

// keepEvalCaseSQL brings a case in where its like does not stand, and answers nothing where one does: the unique
// index of a repeated save. The conflict is on the index's own expressions.
const keepEvalCaseSQL = `INSERT INTO eval_cases (bundle_id, query, tool, mode, path, section, from_entry, kept_by, kept_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	ON CONFLICT (bundle_id, tool, mode, path, md5(section), md5(query)) DO NOTHING RETURNING id`

// keepAttempts bounds how many times a keep asks again for the case that stood in its way: under Read Committed
// the conflicting row is not held for the read that follows, and a drop that commits in between leaves that read
// nothing. The next insert finds the row gone and brings the case in.
const keepAttempts = 3

// bundleSlugOf names a base by its id for an audit row: the registry's key, read in the transaction that writes
// the row. A base the registry no longer holds names the empty slug: the row still carries the id.
func bundleSlugOf(ctx context.Context, q querier, id string) (string, error) {
	var slug string
	if err := q.QueryRowContext(ctx, `SELECT slug FROM bundles WHERE id = $1`, id).Scan(&slug); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%s: the base's name: %w", opEvalCases, mapErr(err))
	}
	return slug, nil
}

// caseDetail is an audit row's detail of a case: the caller's identifiers, then the case's — its id, the
// logged search it was kept from and its section.
func caseDetail(extra map[string]any, id int64, c *store.EvalCase) map[string]any {
	detail := maps.Clone(extra)
	if detail == nil {
		detail = map[string]any{}
	}
	detail["case"], detail["entry"] = id, c.FromEntry
	if c.Section != "" {
		detail["section"] = c.Section
	}
	return detail
}

// KeepEvalCase writes a case and its audit row in one transaction: the row, then the audit row by auditRow,
// last. A repeated save answers the case that stands and writes nothing — the audit row with it. The audit
// row's path is the intended file's; its detail is identifiers alone: the case, the logged search and the
// section.
func (s *Store) KeepEvalCase(ctx context.Context, c *store.EvalCase, audit store.AuditRow) (standing *store.EvalCase, created bool, err error) {
	err = s.transact(ctx, func(tx *sql.Tx) error {
		for attempt := 1; ; attempt++ {
			var id int64
			err := tx.QueryRowContext(ctx, keepEvalCaseSQL, c.BundleID, c.Query, c.Tool, c.Mode, c.Path, c.Section, c.FromEntry, c.KeptBy, c.KeptAt).Scan(&id)
			if err == nil {
				slug, err := bundleSlugOf(ctx, tx, c.BundleID)
				if err != nil {
					return err
				}
				if err := auditRow(ctx, tx, audit, &store.Bundle{ID: c.BundleID, Slug: slug}, c.Path, caseDetail(audit.Extra, id, c)); err != nil {
					return err
				}
				row, err := scanEvalCase(tx.QueryRowContext(ctx, `SELECT `+evalCaseColumns+` FROM eval_cases WHERE id = $1`, id).Scan)
				if err != nil {
					return fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
				}
				standing, created = &row, true
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
			}
			// The case stands: answered as it is, and nothing is written — no audit row. A conflicting row
			// dropped before this read is not found: the insert is asked again, keepAttempts times at most.
			row, err := scanEvalCase(tx.QueryRowContext(ctx, `SELECT `+evalCaseColumns+` FROM eval_cases
				WHERE bundle_id = $1 AND tool = $2 AND mode = $3 AND path = $4 AND md5(section) = md5($5) AND md5(query) = md5($6)`,
				c.BundleID, c.Tool, c.Mode, c.Path, c.Section, c.Query).Scan)
			switch {
			case err == nil:
				standing = &row
				return nil
			case errors.Is(err, store.ErrNotFound) && attempt < keepAttempts:
				continue
			}
			return fmt.Errorf("%s: the standing case is not read: %w", opEvalCases, err)
		}
	})
	if err != nil {
		return nil, false, err
	}
	return standing, created, nil
}

// DropEvalCase deletes the case as it was read and writes its audit row in the same transaction. A case gone
// meanwhile is ErrNotFound and writes no row. The bundle filter stands in the statement: a row read of another
// base is nobody's here.
func (s *Store) DropEvalCase(ctx context.Context, c *store.EvalCase, audit store.AuditRow) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		out, err := tx.ExecContext(ctx, `DELETE FROM eval_cases WHERE id = $1 AND bundle_id = $2`, c.ID, c.BundleID)
		if err != nil {
			return fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
		}
		if n, err := out.RowsAffected(); err != nil || n == 0 {
			return store.ErrNotFound
		}
		slug, err := bundleSlugOf(ctx, tx, c.BundleID)
		if err != nil {
			return err
		}
		return auditRow(ctx, tx, audit, &store.Bundle{ID: c.BundleID, Slug: slug}, c.Path, caseDetail(audit.Extra, c.ID, c))
	})
}

// setEvalCaseResultsSQL writes one run's result on each case it names, in the base it names, and answers the
// cases that regressed: the SET reads the row as it stood, so the comparison is between the run before and
// this one. A case of the list that stands in no row, or in another base, is left out.
const setEvalCaseResultsSQL = `WITH written AS (
	UPDATE eval_cases SET result_at = $3, regressed = (eval_cases.result = $4 AND moved.result = $5), result = moved.result
	FROM unnest($1::bigint[], $2::text[]) AS moved (id, result)
	WHERE eval_cases.id = moved.id AND eval_cases.bundle_id = $6
	RETURNING eval_cases.id, eval_cases.regressed
) SELECT id FROM written WHERE regressed ORDER BY id`

// SetEvalCaseResults writes the run's results in one transaction and answers the cases that regressed there:
// solved at the run before, not solved at this one. A result that names no kind — unrun among them — is refused
// before anything is written. No audit row: the result is what a run found, a count of use.
func (s *Store) SetEvalCaseResults(ctx context.Context, bundleID string, results []store.EvalCaseResultWrite, at time.Time) ([]int64, error) {
	if len(results) == 0 {
		return []int64{}, nil
	}
	ids, kinds := make([]int64, 0, len(results)), make([]string, 0, len(results))
	for _, r := range results {
		switch r.Result {
		case store.EvalCaseSolved, store.EvalCaseNotSolved, store.EvalCaseTargetMissing:
		default:
			// Unrun is what no run wrote: a write of it would store no result as one a run answered at.
			return nil, fmt.Errorf("%s: a result no kind names: case %d", opEvalCases, r.ID)
		}
		ids, kinds = append(ids, r.ID), append(kinds, string(r.Result))
	}
	var regressed []int64
	err := s.transact(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, setEvalCaseResultsSQL, ids, kinds, at.UTC(), store.EvalCaseSolved, store.EvalCaseNotSolved, bundleID)
		if err != nil {
			return fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
		}
		defer func() { _ = rows.Close() }()
		regressed = []int64{}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
			}
			regressed = append(regressed, id)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return regressed, nil
}

// evalCasesPageSQL is the one statement of a page of a base's eval: the base's rows ranked — a case that regressed
// first, then the ones the last run did not solve, then a target gone from the base, then the ones no run
// answered, then the solved —, its figures in one aggregate over every row whatever the page's filter, and the
// page's rows under the bound after the cursor, one more than the limit to learn whether a page follows. The
// filter is by the result a row stands at — the regressed are the ones flagged, among the not solved — and a page
// of the not solved holds the regressed too, first. The
// page joins the figures' one row on true: its figures stand on every row the statement answers, and on one row
// alone where the page is empty. It selects no query: the question's text never leaves the store. The parameters:
// the base, the filter's rank (0: every case), the cursor's rank and id (0: the first page) and the limit.
const evalCasesPageSQL = `WITH ranked AS (
	SELECT id, tool, mode, path, section, kept_by, kept_at, result, result_at, regressed,
		CASE WHEN regressed THEN 1 WHEN result = 'not_solved' THEN 2 WHEN result = 'target_missing' THEN 3 WHEN result = '' THEN 4 ELSE 5 END AS rank
	FROM eval_cases WHERE bundle_id = $1
), figures AS (
	SELECT COUNT(*)::bigint AS cases,
		(COUNT(*) FILTER (WHERE result = 'solved'))::bigint AS solved,
		(COUNT(*) FILTER (WHERE result = 'not_solved'))::bigint AS not_solved,
		(COUNT(*) FILTER (WHERE result = 'target_missing'))::bigint AS target_missing,
		(COUNT(*) FILTER (WHERE result = ''))::bigint AS unrun,
		(COUNT(*) FILTER (WHERE regressed))::bigint AS regressed,
		MAX(result_at) AS last_run_at
	FROM ranked
), page AS (
	SELECT * FROM ranked
	WHERE ($2::int = 0 OR ($2::int = 1 AND regressed)
		OR ($2::int > 1 AND result = (CASE $2::int WHEN 2 THEN 'not_solved' WHEN 3 THEN 'target_missing' WHEN 4 THEN '' ELSE 'solved' END)))
		AND ($3::bigint = 0 OR (rank, id) > ($3::bigint, $4::bigint))
	ORDER BY rank, id LIMIT $5
)
SELECT f.cases, f.solved, f.not_solved, f.target_missing, f.unrun, f.regressed, f.last_run_at,
	p.id, p.rank, p.tool, p.mode, p.path, p.section, p.kept_by, p.kept_at, p.result, p.result_at, p.regressed
FROM figures f LEFT JOIN page p ON true
ORDER BY p.rank, p.id`

// evalPageRow is one row of the page as the statement answers it: the columns are NULL where the page is empty.
type evalPageRow struct {
	ID, Rank                       *int64
	Tool, Mode, Path, Section, Kby *string
	KeptAt, ResultAt               *time.Time
	Result                         *string
	Regressed                      *bool
}

// EvalCasesPage is one page of a base's eval in one read: the base's figures in one aggregate and the page's rows
// under the bound, in their order. A filter that is not one of the five words is refused before anything is read;
// a limit under one or over EvalCasesLimit is EvalCasesLimit. One row more than the limit says where the next page
// starts: the rank and the id of the last row kept. The answer's rows are never nil.
func (s *Store) EvalCasesPage(ctx context.Context, q store.EvalCasesQuery) (*store.EvalCasesPage, error) {
	rank, ok := store.EvalRankOf(q.Result)
	if !ok {
		return nil, fmt.Errorf("%s: a filter the page does not know: %q", opEvalCases, q.Result)
	}
	limit := q.Limit
	if limit <= 0 || limit > store.EvalCasesLimit {
		limit = store.EvalCasesLimit
	}
	rows, err := s.db.QueryContext(ctx, evalCasesPageSQL, q.BundleID, rank, q.After.Rank, q.After.ID, limit+1)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := &store.EvalCasesPage{Cases: []store.EvalCaseRow{}}
	var places []store.EvalCasesCursor // each row read: its rank and its id — the page's cursor is the last row kept's
	for rows.Next() {
		var (
			lastRun sql.NullTime
			p       evalPageRow
		)
		if err = rows.Scan(&out.Figures.Cases, &out.Figures.Solved, &out.Figures.NotSolved, &out.Figures.TargetMissing, &out.Figures.Unrun, &out.Figures.Regressed, &lastRun,
			&p.ID, &p.Rank, &p.Tool, &p.Mode, &p.Path, &p.Section, &p.Kby, &p.KeptAt, &p.Result, &p.ResultAt, &p.Regressed); err != nil {
			return nil, fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
		}
		if lastRun.Valid {
			at := utc(lastRun.Time)
			out.Figures.LastRunAt = &at
		}
		if p.ID == nil {
			continue // the page is empty: the figures' row alone
		}
		places = append(places, store.EvalCasesCursor{Rank: *p.Rank, ID: *p.ID})
		c := store.EvalCaseRow{ID: *p.ID, Tool: *p.Tool, Mode: *p.Mode, Path: *p.Path, KeptBy: *p.Kby, KeptAt: utc(*p.KeptAt),
			Result: store.EvalCaseResult(*p.Result), Regressed: *p.Regressed}
		if p.Section != nil {
			c.Section = *p.Section
		}
		if p.ResultAt != nil {
			at := utc(*p.ResultAt)
			c.ResultAt = &at
		}
		out.Cases = append(out.Cases, c)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", opEvalCases, mapErr(err))
	}
	if len(out.Cases) > limit {
		// One row more than the limit stood: another page follows, from the last row kept.
		out.Next = places[limit-1]
		out.Cases = out.Cases[:limit]
	}
	return out, nil
}
