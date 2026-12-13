package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// The change feed is the audit log: the rows among the feed's kinds that changed something. A page and the head
// are one snapshot, the token's bundle restriction is a filter of the statement, and a row answers identifiers
// and a version alone.

// bundleActions are the actions of a whole bundle, whose row names a directory, a slug or nothing: the feed
// shows them with no path, and a page asked for one path leaves them out.
var bundleActions = []string{
	store.ActionBundleImport, store.ActionBundleImportSkills, store.ActionBundleDelete, store.ActionBundleMigrate,
}

// feedColumns is what a row of the feed answers, each under its name. The detail never leaves the database
// whole: of it two keys are read where the row stands — the slug of a bundle that was gone when its row was
// written, and the version.
const feedColumns = "seq, at, action, COALESCE(data->>'actor', '') AS actor, COALESCE(data->>'token', '') AS token," +
	" COALESCE(data->>'bundle', '') AS bundle, COALESCE(path, '') AS path," +
	" COALESCE(data->'detail'->>'slug', '') AS slug, data->'detail'->>'version' AS version"

// feedPageSQL reads one page of the feed and the head — the newest number a row took — in one statement, so the
// two are one snapshot: a row that commits under a reader is in its page or under the head it is answered, never
// between the two. The head is of the whole log, the page of the filter. A page with no row still answers one
// row: the head and no row of the feed. The primary key serves the page's order from its cursor, the newest rows
// backwards and the head — the last row of the index. The kinds, `changed` and the bundles are filters on it.
// cond is made of this file's constants; every value is a parameter. An empty page answers the head beside a row
// of NULLs, so the outer select reads every column of the page through COALESCE.
const feedPageSQL = `SELECT p.seq, p.at, COALESCE(p.action, ''), COALESCE(p.actor, ''), COALESCE(p.token, ''),
	COALESCE(p.bundle, ''), COALESCE(p.path, ''), COALESCE(p.slug, ''), p.version, h.value
FROM (SELECT COALESCE((SELECT seq FROM audit_log ORDER BY seq DESC LIMIT 1), 0) AS value) AS h
LEFT JOIN (
	SELECT ` + feedColumns + ` FROM audit_log WHERE `

// feedPage reads one page of the feed: the rows after seq — or every row, newest first — of the feed's kinds
// that changed something, of the given bundles and of the path when one is named, and the head.
func (s *Store) feedPage(ctx context.Context, op string, after int64, path *string, limit int, bundleIDs []string, newest bool) ([]store.Change, int64, error) {
	statement, args := feedStatement(after, path, limit, bundleIDs, newest)
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var (
		out  = []store.Change{}
		head int64
	)
	for rows.Next() {
		var (
			c          store.Change
			at         sql.NullTime
			seq        sql.NullInt64
			slug, vers sql.NullString
		)
		if err := rows.Scan(&seq, &at, &c.Kind, &c.Actor, &c.TokenID, &c.Bundle, &c.Path, &slug, &vers, &head); err != nil {
			return nil, 0, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		if !seq.Valid {
			continue // the page's one row when it is empty: the head alone
		}
		c.Cursor, c.At = seq.Int64, utc(at.Time)
		if c.Bundle == "" {
			// A bundle that was gone when its row was written names itself in the detail.
			c.Bundle = slug.String
		}
		if slices.Contains(bundleActions, c.Kind) {
			c.Path = ""
		}
		if v, err := strconv.ParseFloat(vers.String, 64); err == nil {
			c.Version = int(v)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return out, head, nil
}

// feedStatement is one page of the feed — the rows after seq, of the feed's kinds that changed something, of the
// given bundles and of the path when one is named, oldest first or the newest — and the head beside it. It
// answers the statement and its parameters.
func feedStatement(after int64, path *string, limit int, bundleIDs []string, newest bool) (statement string, args []any) {
	conds := []string{"seq > $1", "changed", "action = ANY($2)"}
	args = []any{after, store.ChangeKinds()}
	if len(bundleIDs) > 0 {
		args = append(args, bundleIDs)
		conds = append(conds, fmt.Sprintf("bundle_id = ANY($%d)", len(args)))
	}
	if path != nil {
		// A row of a bundle as a whole is no concept's row, whatever path it names — a move's names the slug, and
		// a concept may stand under it: left out here, it takes no place of a concept's row in the page.
		args = append(args, *path, bundleActions)
		conds = append(conds, fmt.Sprintf("path = $%d", len(args)-1), fmt.Sprintf("action <> ALL($%d)", len(args)))
	}
	args = append(args, max(limit, 0))
	order := "ASC"
	if newest {
		order = "DESC"
	}
	// The page is ordered inside the statement, under its limit, and the one-row head is joined to it.
	statement = feedPageSQL + strings.Join(conds, " AND ") +
		fmt.Sprintf(` ORDER BY seq %s LIMIT $%d) AS p ON true ORDER BY p.seq %s`, order, len(args), order)
	return statement, args
}

// Changes returns up to limit changes after the cursor since, oldest first, of the given bundles only (none
// given: every bundle), and the head — where the next page begins when this one is the last. A row of a write
// that changed nothing is not a change. A limit of zero or less is no rows, and the head still.
func (s *Store) Changes(ctx context.Context, since int64, limit int, bundleIDs []string) ([]store.Change, int64, error) {
	return s.feedPage(ctx, "changes", since, nil, limit, bundleIDs, false)
}

// ChangesOf is Changes narrowed to one concept: path is the concept's path as it is stored, and only its rows
// are read. A row of the bundle as a whole — an import's, a deletion's, a move's — is not one of them, whatever
// path its row names: it is left out before the page is cut. A path no row names is an empty page: the feed says
// whether rows are there, never whether a concept is.
func (s *Store) ChangesOf(ctx context.Context, since int64, limit int, bundleIDs []string, path string) ([]store.Change, int64, error) {
	if path == "" {
		// No row of a concept stands without a path, and a row of a bundle as a whole is not one of them.
		return s.feedPage(ctx, "changes of", since, nil, 0, bundleIDs, false)
	}
	return s.feedPage(ctx, "changes of", since, &path, limit, bundleIDs, false)
}

// RecentChanges returns the newest changes, newest first — up to limit, of the given bundles only (none given:
// every bundle) — and the head, as Changes reads it. The newest rows are read backwards under the filter itself,
// so a bundle with no change among the last rows of the whole log still shows its newest. A limit of zero or
// less is no rows, and the head still.
func (s *Store) RecentChanges(ctx context.Context, limit int, bundleIDs []string) ([]store.Change, int64, error) {
	return s.feedPage(ctx, "recent changes", 0, nil, limit, bundleIDs, true)
}
