package store

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// engineNames is the lines of the two checks of the engine's diagnostics
// that speak of the requests — `queries.missing_indexes` and
// `queries.unbounded_scans` — that carry any of the given texts: the
// engine's own words, counts and all. The suite leaves none of its own
// behind (step H1i): a test that filters a page on a property no index
// covers, or reads a whole label, asks this after it and is answered with
// nothing. The server's other checks are no business of these tests: an
// in-memory test server always warns about its storage.
func engineNames(ctx context.Context, t *testing.T, c *helixdb.Client, texts ...string) []string {
	t.Helper()
	checks, err := c.Diagnostics(ctx)
	require.NoError(t, err)
	var named []string
	for _, ch := range checks {
		if ch.ID != "queries.missing_indexes" && ch.ID != "queries.unbounded_scans" {
			continue
		}
		for line := range strings.Lines(ch.Detail) {
			for _, text := range texts {
				if strings.Contains(line, text) {
					named = append(named, strings.TrimSpace(line))
				}
			}
		}
	}
	return named
}
