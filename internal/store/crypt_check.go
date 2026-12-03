package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ContentCounts is how many stored content values are sealed and how many are
// still in plaintext, over every content column of every table.
type ContentCounts struct {
	Sealed int `json:"sealed"`
	Plain  int `json:"plain"`
}

// CountContent counts the sealed and the plaintext content values. A sealed
// value starts with the prefix; in the jsonb frontmatter column the sealed
// form is a JSON string holding it, so there the prefix follows the quote.
func (r *Repo) CountContent(ctx context.Context) (ContentCounts, error) {
	var c ContentCounts
	err := r.conn().QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE v LIKE $1 OR v LIKE $2) AS sealed,
		       count(*) FILTER (WHERE v NOT LIKE $1 AND v NOT LIKE $2) AS plain
		FROM (
			SELECT title AS v FROM memory_concepts UNION ALL SELECT description FROM memory_concepts
			UNION ALL SELECT frontmatter::text FROM memory_concepts
			UNION ALL SELECT body FROM memory_concepts UNION ALL SELECT content FROM memory_concepts
			UNION ALL SELECT content FROM memory_concept_versions
			UNION ALL SELECT heading FROM memory_chunks UNION ALL SELECT text FROM memory_chunks
			UNION ALL SELECT content FROM memory_episodes
			UNION ALL SELECT query FROM memory_query_log
			UNION ALL SELECT content FROM memory_skill_files
		) values WHERE v <> ''`,
		sealedPrefix+"%", `"`+sealedPrefix+`%`).Scan(&c.Sealed, &c.Plain)
	if err != nil {
		return c, fmt.Errorf("count content: %w", err)
	}
	return c, nil
}

// CheckContent is the startup self-check. Sealed values with no key, or a key
// that does not open what is stored, is an error: a service that starts that
// way answers every read with an error — or, without a key handed one, reads
// that fail one by one. The counts come back with the error, and when all is
// well they tell the caller how many values are still in plaintext (the rows
// written before the key was set: `capsa encrypt` seals them).
func (r *Repo) CheckContent(ctx context.Context) (ContentCounts, error) {
	c, err := r.CountContent(ctx)
	if err != nil || c.Sealed == 0 {
		return c, err
	}
	if !r.Enabled() {
		// The way out is in the message: an operator who removed the key to
		// stop encrypting is stopped here, before the decrypt that lets them.
		return c, fmt.Errorf("%d content values are sealed but no content key is configured (CAPSA_CONTENT_KEY): restore it, or — to stay without encryption — set it once more and run `capsa decrypt --yes`, then remove it", c.Sealed)
	}
	if err := r.proveKey(ctx); err != nil {
		return c, fmt.Errorf("the configured content key does not open the stored content (a different key sealed it): %w", err)
	}
	return c, nil
}

// proveKey opens the first sealed value of every table that has one, through
// the same row helpers the read paths use, so a wrong key is refused at
// startup rather than discovered one request at a time.
func (r *Repo) proveKey(ctx context.Context) error {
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
