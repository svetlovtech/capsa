package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The searches' suite over the PostgreSQL store: the vector search, the word search, the literal lookup and the
// word search's opt-in normalisation, whose index the store builds at its switch.
func TestSuiteSearch(t *testing.T) {
	storetest.Search(t, newEmptyStore)
	storetest.NormalisedWords(t, newEmptyStore)
}
