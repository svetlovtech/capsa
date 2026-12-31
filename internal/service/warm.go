package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/embed"
)

// The bounds of the warm-up file (CAPSA_WARM_QUERIES_FILE): how many lines are warmed and how long one may be.
// The lines go to the provider in chunks of WarmChunk — the client's own batch size — so at most four calls
// are made, and a chunk the provider answered stands in the cache before the next is asked.
const (
	WarmQueriesMaxLines     = 256
	WarmQueriesMaxLineBytes = 1024
	// WarmChunk is how many lines one call of the warm-up asks of the provider: the client's own batch size
	// (embed's default), so a call is one request. A chunk that failed leaves the chunks before it warmed,
	// and the next tick asks for none of them again.
	WarmChunk = 64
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
// reads is the one filled, and a line the cache holds costs no call. The lines go in chunks of WarmChunk, each
// through the provider's breaker as a search's query and an indexing batch go: a chunk the provider answered
// stands in the cache before the next is asked, and a chunk that failed leaves the ones before it warmed — the
// count in the answer says what the next tick need not ask for again. With no provider, or no line, nothing is
// sent. The provider's failure is the call's, wrapped: the client's errors carry counts and the model's name,
// never a text — a line of the file reaches no error and no log.
func (s *Service) WarmQueries(ctx context.Context, raw []byte) (WarmResult, error) {
	r := WarmResult{}
	queries, skipped := ParseWarmQueries(raw)
	r.Lines, r.Skipped = len(queries), skipped
	if s.embed == nil || len(queries) == 0 {
		return r, nil
	}
	for start := 0; start < len(queries); start += WarmChunk {
		end := min(start+WarmChunk, len(queries))
		// The breaker's leave, as every path that asks the provider takes it: refused, the provider is not
		// asked and the chunk stays unwarmed — the file's hash is not noted, and the next tick tries from the
		// refusal's end once the breaker closes.
		callCtx, skip, _ := s.breakers().ask(ctx)
		if skip != nil {
			return r, fmt.Errorf("warming the queries' vectors: %w", skip)
		}
		_, err := s.embed.Embed(callCtx, queries[start:end], embed.Query)
		// The breaker hears the verdict: a failure that can change opens the pause every path reads, a
		// success closes it.
		s.breakers().record(err)
		if err != nil {
			// The chunk's own lines are counted by none — the client holds nothing back of a call that
			// failed; the chunks before it stand in the cache, and Embedded says so.
			return r, fmt.Errorf("warming the queries' vectors: %w", err)
		}
		r.Embedded += end - start
	}
	return r, nil
}
