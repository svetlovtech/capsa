package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ContentCounts is how many stored content values are sealed — by capsa
// 0.1.0, the only version that sealed anything — and how many are in
// plaintext, over every content column of every table.
type ContentCounts struct {
	Sealed int `json:"sealed"`
	Plain  int `json:"plain"`
}

// contentColumn is one column that holds content.
type contentColumn struct {
	table  string
	column string
	// cast turns a column that is not text into it for the count (jsonb).
	cast string
}

// contentColumns is every column that holds content — the ten 0.1.0 sealed
// and the skill files' one, which arrived after it. The count is built from
// this list, and the rewrite of `capsa decrypt` (crypt_rewrite.go) walks the
// same columns by hand: TestContentCoverageCanary holds the two together.
var contentColumns = []contentColumn{
	{"memory_concepts", "title", ""},
	{"memory_concepts", "description", ""},
	{"memory_concepts", "frontmatter", "::text"},
	{"memory_concepts", "body", ""},
	{"memory_concepts", "content", ""},
	{"memory_concept_versions", "content", ""},
	{"memory_chunks", "heading", ""},
	{"memory_chunks", "text", ""},
	{"memory_episodes", "content", ""},
	{"memory_query_log", "query", ""},
	{"memory_skill_files", "content", ""},
}

// ContentColumns lists every column that holds content, as "table.column":
// what `capsa decrypt` rewrites and what the counts count.
func ContentColumns() []string {
	out := make([]string, len(contentColumns))
	for i, c := range contentColumns {
		out[i] = c.table + "." + c.column
	}
	return out
}

// contentUnion lists every content value of every table as v: the FROM of
// the count. Built from constants, never from a parameter.
func contentUnion() string {
	parts := make([]string, len(contentColumns))
	for i, c := range contentColumns {
		parts[i] = "SELECT " + c.column + c.cast + " AS v FROM " + c.table
	}
	return strings.Join(parts, " UNION ALL ")
}

// ContentQuerier is what CountContentOn runs on: a pool, or the one
// connection `capsa doctor` examines the database with.
type ContentQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// CountContent counts the sealed and the plaintext content values. A sealed
// value starts with the prefix; in the jsonb frontmatter column the sealed
// form is a JSON string holding it, so there the prefix follows the quote.
func (r *Repo) CountContent(ctx context.Context) (ContentCounts, error) {
	return CountContentOn(ctx, r.conn())
}

// CountContentOn is CountContent over any connection of the database.
func CountContentOn(ctx context.Context, q ContentQuerier) (ContentCounts, error) {
	var c ContentCounts
	err := q.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE v LIKE $1 OR v LIKE $2) AS sealed,
		       count(*) FILTER (WHERE v NOT LIKE $1 AND v NOT LIKE $2) AS plain
		FROM (`+contentUnion()+`) values WHERE v <> ''`,
		sealedPrefix+"%", `"`+sealedPrefix+`%`).Scan(&c.Sealed, &c.Plain)
	if err != nil {
		return c, fmt.Errorf("count content: %w", err)
	}
	return c, nil
}

// SealedContentFix is the way out of a 0.1.0 database, as every check that
// finds a sealed value says it: the startup check of the server, `capsa
// doctor` and `capsa config check`.
const SealedContentFix = "run `capsa decrypt --yes` with the key that sealed them (CAPSA_CONTENT_KEY for that one command), then remove the key and start again"

// SealedContentDetail is what a check found: how many values are sealed, and
// that no version after 0.1.0 stores anything but plaintext.
func SealedContentDetail(sealed int) string {
	if sealed == 1 {
		return "1 content value is sealed; capsa 0.2.0 and later store plaintext only"
	}
	return fmt.Sprintf("%d content values are sealed; capsa 0.2.0 and later store plaintext only", sealed)
}

// CheckContent is the startup self-check. A sealed value is an error: capsa
// stores plaintext only, and a read of such a value would answer with an
// error — one request at a time, and with no word on the way out. The counts
// come back with the error, and the message is the way out.
func (r *Repo) CheckContent(ctx context.Context) (ContentCounts, error) {
	c, err := r.CountContent(ctx)
	if err != nil || c.Sealed == 0 {
		return c, err
	}
	return c, fmt.Errorf("%s; %s", SealedContentDetail(c.Sealed), SealedContentFix)
}

// ProveContentKey opens the first sealed value of every table that has one,
// through the same row helpers the read paths use. `capsa decrypt` proves the
// key before it touches a row, so a wrong one is refused once, up front,
// rather than discovered one row at a time. Nothing sealed proves nothing and
// is fine.
func (r *Repo) ProveContentKey(ctx context.Context) error {
	var (
		value          string
		bundleID, path string
		conceptID      int64
		version, ord   int
	)
	// probe runs one query and opens the sealed value it found. Nothing
	// sealed in that table proves nothing and is fine; every other outcome
	// but a clean open is an error.
	probe := func(table, q string, dest []any, aad func() string) error {
		err := r.conn().QueryRow(ctx, q, sealedPrefix+"%").Scan(dest...)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err == nil {
			_, err = r.open(value, aad())
		}
		if err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
		return nil
	}
	if err := probe("memory_concepts",
		`SELECT bundle_id, path, content FROM memory_concepts WHERE content LIKE $1 LIMIT 1`,
		[]any{&bundleID, &path, &value}, func() string { return conceptAAD(bundleID, path) + "content" }); err != nil {
		return err
	}
	if err := probe("memory_concept_versions",
		`SELECT concept_id, version, content FROM memory_concept_versions WHERE content LIKE $1 LIMIT 1`,
		[]any{&conceptID, &version, &value}, func() string { return versionAAD(conceptID, version) + "content" }); err != nil {
		return err
	}
	if err := probe("memory_chunks",
		`SELECT concept_id, ord, text FROM memory_chunks WHERE text LIKE $1 LIMIT 1`,
		[]any{&conceptID, &ord, &value}, func() string { return chunkAAD(conceptID, ord) + "text" }); err != nil {
		return err
	}
	if err := probe("memory_skill_files",
		`SELECT concept_id, path, content FROM memory_skill_files WHERE content LIKE $1 LIMIT 1`,
		[]any{&conceptID, &path, &value}, func() string { return skillFileAAD(conceptID, path) + "content" }); err != nil {
		return err
	}
	if err := probe("memory_episodes",
		`SELECT bundle_id, content FROM memory_episodes WHERE content LIKE $1 LIMIT 1`,
		[]any{&bundleID, &value}, func() string { return episodeAAD(bundleID) }); err != nil {
		return err
	}
	return probe("memory_query_log",
		`SELECT query FROM memory_query_log WHERE query LIKE $1 LIMIT 1`,
		[]any{&value}, queryAAD)
}
