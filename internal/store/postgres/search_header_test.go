package postgres

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A search reads the chunk and the concept header. Returning the whole concept
// here would repeat its body and its source once for every matching chunk.
func TestHitProjectionKeepsOnlyTheHeader(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	chunksWithVectors(t, s, 1)
	at := time.Date(2026, time.January, 2, 3, 4, 5, 678000000, time.UTC)
	when := at.UnixMilli()
	body := strings.Repeat("not needed in a hit\n", 2048)
	d := conceptData{
		Title: "Маяк", Description: "Открытие", TrustTier: "human-reviewed", StaleAfter: &when, StaleMalformed: true,
		Content: body, Body: body, Frontmatter: "{}", Tags: []string{"tag"}, LinkPaths: []string{"elsewhere"}, CreatedBy: "writer", SupersededBy: "later",
	}
	raw, err := d.raw()
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE concepts SET data = $1::jsonb", string(raw))
	require.NoError(t, err)

	var header []byte
	require.NoError(t, db.QueryRowContext(ctx, "SELECT "+hitHeader+" FROM concepts c").Scan(&header))
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(header, &fields))
	assert.Len(t, fields, 5)
	hits, err := s.SearchGrep(ctx, "one", &store.Filter{}, 1)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	h := hits[0]
	assert.Equal(t, "one", h.Text)
	assert.Equal(t, d.Title, h.Title)
	assert.Equal(t, d.Description, h.Description)
	assert.Equal(t, d.TrustTier, h.TrustTier)
	require.NotNil(t, h.StaleAfter)
	assert.Equal(t, at, *h.StaleAfter)
	assert.True(t, h.StaleMalformed)
}
