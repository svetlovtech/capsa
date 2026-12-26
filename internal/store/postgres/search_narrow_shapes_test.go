package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The excluded paths, the source and the generated range are written into the two statements when the
// filter names them and not otherwise — no dead comparison to plan around — and every value a named one
// carries travels as a parameter.
func TestTheStatementsWriteTheExcludedTheSourceAndTheGeneratedOnlyWhenNamed(t *testing.T) {
	s, _, _ := openedURL(t)
	unit := make([]float32, s.dim)
	unit[0] = 1
	plain := &store.Filter{EmbeddingModel: "m"}
	statements := func(f *store.Filter) []*stmt {
		return []*stmt{s.vectorStatement(unit, f, nil, 10), s.wordsStatement("k.text", wordsIndex, "one", f, nil, 10)}
	}
	const (
		excluded  = "NOT starts_with(c.path, $"
		source    = "e ->> 'resource'"
		generated = "'generated'"
	)
	for _, st := range statements(plain) {
		for _, comparison := range []string{excluded, source, generated} {
			assert.NotContains(t, st.sql, comparison, "unnamed: no comparison is written")
		}
	}
	before := statements(plain)
	named := statements(&store.Filter{EmbeddingModel: "m", ExcludePathPrefixes: []string{"a/", "b/"}, Source: "https://x/",
		GeneratedAfter: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), GeneratedBefore: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)})
	for i, st := range named {
		for _, comparison := range []string{excluded, source, generated, "pg_input_is_valid"} {
			assert.Contains(t, st.sql, comparison)
		}
		// Two exclusions, the source and the two bounds: five parameters more than the unnamed statement's.
		require.Len(t, st.args, len(before[i].args)+5)
		for _, value := range []any{"a/", "b/", "https://x/"} {
			assert.Contains(t, st.args, value, "a value travels as a parameter")
		}
		assert.NotContains(t, st.sql, "https://x/", "never in the statement's text")
	}
}
