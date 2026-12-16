package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// insufficientPrivilege is the SQLSTATE class of a statement the role may not run (PostgreSQL 17,
// read 2026-12-11). ANALYZE of a named table the role may not take is not one: the server skips it
// with a warning and the statement answers whole — whether the server skipped it is read from the
// catalog before the statement, never from the statistics.
const insufficientPrivilege = "42501"

// searchTables are the tables whose statistics the plans of the two searches read. chunks and concepts
// are the ranking's join and order (rankedFrom in search.go); bundles carries the prefilter's restriction, tags
// and concept_tags its frontmatter and tag conditions — the tables the plan tests name. Nothing
// outside the searches reads them by their statistics: the audit's, the tokens' and the sessions'
// plans are none of a search's.
var searchTables = [...]string{"chunks", "concepts", "bundles", "tags", "concept_tags"}

// RefreshSearchStatistics makes the searches' statistics fresh: one ANALYZE a table, awaited. A big
// import or an indexing pass leaves the planner on statistics of before, where the word search is
// scored whole and sorted instead of walking its index (docs/postgresql.md §5, The plans); the
// commands that change content end with this, and autovacuum does the rest.
//
// A role that owns no table and is no member of pg_maintain is not refused: the server skips its
// ANALYZE with a warning and the statement answers. So the role's right on each table is read first,
// and a table it may not take is ErrAnalyzeDenied at the end. The five statements run whatever the
// statistics say: with track_counts off a successful ANALYZE moves nothing in them. The caller says
// so once, and what it wrote stands.
func (s *Store) RefreshSearchStatistics(ctx context.Context) error {
	var denied []string
	for _, table := range searchTables {
		may, err := s.mayAnalyze(ctx, table)
		if err != nil {
			return fmt.Errorf("analyze %s: %w", table, err)
		}
		if _, err := s.db.ExecContext(ctx, `ANALYZE `+table); err != nil {
			err = mapErr(err)
			if e, ok := errors.AsType[*Error](err); ok && e.SQLState == insufficientPrivilege {
				return fmt.Errorf("%w: %w", store.ErrAnalyzeDenied, err)
			}
			return fmt.Errorf("analyze %s: %w", table, err)
		}
		if !may {
			// The statement answered: the server skipped it with a warning.
			denied = append(denied, table)
		}
	}
	if len(denied) > 0 {
		return fmt.Errorf("%w: the server skipped %s — the role needs MAINTAIN on them or a membership of pg_maintain",
			store.ErrAnalyzeDenied, strings.Join(denied, ", "))
	}
	return nil
}

// mayAnalyze is whether the role may ANALYZE the table: PostgreSQL 17's MAINTAIN privilege, which
// has_table_privilege answers true for the table's owner, a superuser and a member of pg_maintain,
// directly or through a role (read 2026-12-11 on 17.12). The relation is the one ANALYZE takes —
// to_regclass resolves the name as the statement does — and never a row of pg_stat_user_tables
// picked by its name: a table of the same name in another schema is not the store's. A name that
// resolves to nothing may not be analyzed, and its statement refuses it by its own error.
func (s *Store) mayAnalyze(ctx context.Context, table string) (bool, error) {
	var may bool
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(has_table_privilege(to_regclass($1)::oid, 'MAINTAIN'), false)`, table).Scan(&may)
	return may, mapErr(err)
}
