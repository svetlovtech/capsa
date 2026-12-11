package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/usage"
)

// A usage row is one day's use of one provider: counts by a day, a role, a kind, a model and a host. The row
// records use, not knowledge: it is grown, never audited and in no feed. A concept's reads (concept_reads) are
// the other write that records use: the two are grown alike, and neither carries an audit row.

// usageColumns is what a read of a usage row selects, in the order a UsageRow is answered.
const usageColumns = `day::text, role, kind, model, host, calls, errors, texts, tokens, no_usage`

// growUsageSQL grows every delta in one statement: a row that stands is grown where it stands, and one that does
// not is made with the delta. Two writers of one row leave the sum of their deltas: the second waits for the
// first's lock on the row and adds to what the first wrote.
const growUsageSQL = `INSERT INTO usage (day, role, kind, model, host, calls, errors, texts, tokens, no_usage)
SELECT u.day::date, u.role, u.kind, u.model, u.host, u.calls, u.errors, u.texts, u.tokens, u.no_usage
FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[],
	$6::bigint[], $7::bigint[], $8::bigint[], $9::bigint[], $10::bigint[])
	AS u(day, role, kind, model, host, calls, errors, texts, tokens, no_usage)
ON CONFLICT (day, role, kind, model, host) DO UPDATE SET
	calls = usage.calls + EXCLUDED.calls,
	errors = usage.errors + EXCLUDED.errors,
	texts = usage.texts + EXCLUDED.texts,
	tokens = usage.tokens + EXCLUDED.tokens,
	no_usage = usage.no_usage + EXCLUDED.no_usage`

// Grow is the meter's sink: what a flush holds, written in one statement.
func (s *Store) Grow(ctx context.Context, deltas []usage.Delta) error {
	return s.GrowUsage(ctx, deltas, store.Unawaited())
}

// GrowUsage adds each delta to the row of its key, every row in one statement. A statement may not touch one row
// twice, so the deltas of one key are summed before it is sent. The send options change nothing: a statement
// is always awaited. The row grows no counter and writes no audit row, so the change feed never shows it.
func (s *Store) GrowUsage(ctx context.Context, deltas []usage.Delta, _ ...store.SendOption) error {
	if len(deltas) == 0 {
		return nil
	}
	merged := make(map[string]usage.Delta, len(deltas))
	for _, d := range deltas {
		key := store.UsageKey(d.Day, d.Role, d.Kind, d.Model, d.Host)
		sum, seen := merged[key]
		if !seen {
			merged[key] = d
			continue
		}
		sum.Calls += d.Calls
		sum.Errors += d.Errors
		sum.Texts += d.Texts
		sum.Tokens += d.Tokens
		sum.NoUsage += d.NoUsage
		merged[key] = sum
	}
	var (
		days, roles, kinds, models, hosts  []string
		calls, errors, texts, tokens, none []int64
	)
	for _, d := range merged {
		days, roles, kinds = append(days, d.Day), append(roles, d.Role), append(kinds, d.Kind)
		models, hosts = append(models, d.Model), append(hosts, d.Host)
		calls, errors, texts = append(calls, d.Calls), append(errors, d.Errors), append(texts, d.Texts)
		tokens, none = append(tokens, d.Tokens), append(none, d.NoUsage)
	}
	if _, err := s.db.ExecContext(ctx, growUsageSQL, days, roles, kinds, models, hosts, calls, errors, texts, tokens, none); err != nil {
		return fmt.Errorf("usage rows: %w", mapErr(err))
	}
	return nil
}

// UsageRows returns the rows of the days from since on — a day is UTC's — the newest day first, and inside a
// day by role, kind, model and host, cut to limit (zero or less: none). The primary key is (day, role, kind,
// model, host): its first column read backwards and the rest forwards answers that order and stops at the limit.
func (s *Store) UsageRows(ctx context.Context, since time.Time, limit int) ([]store.UsageRow, error) {
	if limit <= 0 {
		return []store.UsageRow{}, nil
	}
	before := since.UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	rows, err := s.db.QueryContext(ctx, `SELECT `+usageColumns+` FROM usage
		WHERE day > $1::date ORDER BY day DESC, role, kind, model, host LIMIT $2`, before, limit)
	if err != nil {
		return nil, fmt.Errorf("usage rows: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.UsageRow{}
	for rows.Next() {
		var r store.UsageRow
		if err := rows.Scan(&r.Day, &r.Role, &r.Kind, &r.Model, &r.Host, &r.Calls, &r.Errors, &r.Texts, &r.Tokens, &r.NoUsage); err != nil {
			return nil, fmt.Errorf("usage rows: %w", mapErr(err))
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("usage rows: %w", mapErr(err))
	}
	return out, nil
}
