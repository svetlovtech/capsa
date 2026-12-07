package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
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
//
// The diagnostics are the installation's: a property another test filters
// on is in them too, for the rest of the binary. A test whose own reads must
// add no line compares engineQueries before and after them.
func engineNames(ctx context.Context, t *testing.T, c *helixdb.Client, texts ...string) []string {
	t.Helper()
	checks, err := c.Diagnostics(ctx)
	require.NoError(t, err)
	var named []string
	for _, ch := range checks {
		if ch.ID != diagMissingIndexes && ch.ID != diagUnboundedScans {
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

// engineQueries is the queries the engine's diagnostics counted, a line of
// engineNames without its count and its age: `<what the query did>: <n>
// queries, last seen …`.
func engineQueries(ctx context.Context, t *testing.T, c *helixdb.Client, texts ...string) map[string]int {
	t.Helper()
	counts := make(map[string]int)
	for _, line := range engineNames(ctx, t, c, texts...) {
		name, rest, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		if n, _, ok := strings.Cut(rest, " "); ok {
			if queries, err := strconv.Atoi(n); err == nil {
				counts[name] += queries
			}
		}
	}
	return counts
}

// engineAdded is what the later counts have over the earlier: a line first
// seen, or one that counted more queries. Nothing: the reads between the two
// asked for no property without an index and read no whole label.
func engineAdded(before, after map[string]int) []string {
	var added []string
	for name, n := range after {
		if more := n - before[name]; more > 0 {
			added = append(added, fmt.Sprintf("%s: %d more", name, more))
		}
	}
	slices.Sort(added)
	return added
}
