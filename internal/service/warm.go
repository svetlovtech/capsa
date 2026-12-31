package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/embed"
)

// The bounds of the warm-up file (CAPSA_WARM_QUERIES_FILE): how many lines are warmed and how long one may be.
// The lines go to the provider in the client's own batches, so the count bounds the calls: four at the most.
const (
	WarmQueriesMaxLines     = 256
	WarmQueriesMaxLineBytes = 1024
)

// WarmResult is what one warm-up did: counts alone — a line of the file reaches no answer and no log line.
// The keys are snake_case, as every type the shape walk reaches holds: the counts go to a log's attributes
// today, and the tags keep the shape the type would answer with, were it ever encoded.
type WarmResult struct {
	Lines    int `json:"lines"`    // the queries the file names: a line one, a line asked twice warmed once
	Embedded int `json:"embedded"` // those the provider answered: every line when the call stood
	Skipped  int `json:"skipped"`  // the lines left out: one over the cap of its bytes, and one past the cap of the file
}

// ParseWarmQueries reads the bytes of the warm-up file: a line a query, trimmed; an empty line and one that
// starts with `#` are skipped; a line the file asks twice is warmed once. A line over WarmQueriesMaxLineBytes
// is left out, and so is every line past WarmQueriesMaxLines — both counted — so a file names at most as much
// as the bounds say, whatever it holds. The text is the search's: the cache's key is the model, the kind and
// the text, so a warmed line is the vector the next search of it reads.
func ParseWarmQueries(raw []byte) (queries []string, skipped int) {
	text := strings.TrimPrefix(string(raw), "\ufeff") // a file written with a byte-order mark: the mark is not the query's
	seen := make(map[string]struct{}, WarmQueriesMaxLines)
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > WarmQueriesMaxLineBytes || len(queries) == WarmQueriesMaxLines {
			skipped++
			continue
		}
		if _, dup := seen[line]; dup {
			continue
		}
		seen[line] = struct{}{}
		queries = append(queries, line)
	}
	return queries, skipped
}

// WarmQueries makes the vectors of the queries — the warm-up file's bytes, parsed here — through the
// configured provider, as a search asks for a query's vector: the kind is the query's, so the cache a search
// reads is the one filled, and a line the cache holds costs no call. With no provider, or no line, nothing is
// sent. The provider's failure is the call's, wrapped: the client's errors carry counts and the model's name,
// never a text — a line of the file reaches no error and no log.
func (s *Service) WarmQueries(ctx context.Context, raw []byte) (WarmResult, error) {
	r := WarmResult{}
	queries, skipped := ParseWarmQueries(raw)
	r.Lines, r.Skipped = len(queries), skipped
	if s.embed == nil || len(queries) == 0 {
		return r, nil
	}
	if _, err := s.embed.Embed(ctx, queries, embed.Query); err != nil {
		return r, fmt.Errorf("warming the queries' vectors: %w", err)
	}
	r.Embedded = len(queries)
	return r, nil
}
