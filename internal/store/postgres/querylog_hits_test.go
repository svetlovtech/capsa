package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/svetlovtech/capsa/internal/store"
)

// More keys than a row keeps are cut to the first store.QueryLogHits, and an empty one is left out.
func TestKeptHitsKeepTheFirstEight(t *testing.T) {
	nine := []string{"a/1", "a/2", "a/3", "a/4", "a/5", "a/6", "a/7", "a/8", "a/9"}
	assert.Equal(t, nine[:store.QueryLogHits], keptHits(nine))
	assert.Equal(t, []string{"a/1", "a/2"}, keptHits([]string{"", "a/1", "", "a/2"}))
	assert.Nil(t, keptHits(nil))
	assert.Equal(t, 8, store.QueryLogHits)
}
