package main

import (
	"fmt"
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The decision on the warm-up of the frequent queries (docs/design.md, §7)
// stands on three facts of the code: how many query vectors a process keeps,
// how long the query log keeps a search, and that a row of the log answers the
// text of its search. The document names the first two and a figure derived
// from them; a bound moved in the code fails here until the document's line
// moves with it. Files alone: no server, no configuration.
func TestDesignPinsTheWarmUpOfTheQueryVectors(t *testing.T) {
	section := designDecisions(readmeBytes(t, "../../docs/design.md"))
	require.NotEmpty(t, section, "docs/design.md, §7. Decisions")
	const (
		day        = "2026-12-31"
		searches   = 361 // the measure of the day: searches in the window
		windowDays = 17
		days       = (embed.DefaultQueryCacheEntries*windowDays + searches/2) / searches
	)
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"the decision, with its day", "The query log warms no vectors", "The query log warms no vectors, and the warm-up of the frequent queries takes no source from it (" + day + ")."},
		{"the cache's bound is the code's", "an LRU of", fmt.Sprintf("an LRU of %s entries (`internal/embed/cache.go`)", withThousands(embed.DefaultQueryCacheEntries))},
		{"the retention is a setting, its default the configuration's", "for `CAPSA_QUERYLOG_RETENTION_DAYS`", "for `CAPSA_QUERYLOG_RETENTION_DAYS`"},
		{"the entries against the measured volume", "the 4,096 entries hold", fmt.Sprintf("the %s entries hold %d days of searches", withThousands(embed.DefaultQueryCacheEntries), days)},
		{"the refusal", "Refused:", "Refused: no pass reads the log, and no setting is born of it."},
		{"what rule 1 leaves, built: the setting and the pass", "Built so:", "Built so: `CAPSA_WARM_QUERIES_FILE` names the file, and the worker's `warm-queries` pass embeds its lines as queries"},
		{"the caps of the file are the service's", "at most", fmt.Sprintf("at most %d lines of %s bytes", service.WarmQueriesMaxLines, withThousands(service.WarmQueriesMaxLineBytes))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, squashed(section), squashed(tt.want), "docs/design.md, §7: %s", tt.in)
		})
	}

	// The log keeps the text of a search: a row answers it, under the key the store writes.
	field, ok := reflect.TypeFor[store.QueryLogEntry]().FieldByName("Query")
	require.True(t, ok, "store.QueryLogEntry answers the text of its search")
	assert.Equal(t, "query", field.Tag.Get("json"))

	// The retention's setting is one the env template documents.
	assert.Contains(t, readmeBytes(t, "../../.env.example"), "CAPSA_QUERYLOG_RETENTION_DAYS=")
}

// withThousands is a count as the document writes it: a comma every three digits.
func withThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
