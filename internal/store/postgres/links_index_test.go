package postgres

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The plan of the read that follows a stored concept — the concepts whose link_paths name its path. The index on
// the array answers it: the rows that name the path are read, and the bundle's other files are not detoasted to
// find them. The rows are written straight into the table, in the store's own shape: the plan is what is asked of.
func TestTheConceptsNamingALinkAreReadThroughTheIndexOfTheArray(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		SELECT $1, 'p/' || i, 'kb/p/' || i, 'Note', 'stable', 1, 'h',
			jsonb_build_object('content', repeat('x ', 1000), 'link_paths', jsonb_build_array('p/' || i)), now(), now()
		FROM generate_series(1, 3000) AS i`, b.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ANALYZE concepts`)
	require.NoError(t, err)

	query, args := listingQuery(`c.id`, namingCond, []any{"kb/", bundleEnd("kb"), "p/1500"}, "", nil, nil, nil)
	var plan string
	require.NoError(t, db.QueryRowContext(ctx, `EXPLAIN (FORMAT JSON) `+query, args...).Scan(&plan))
	assert.Contains(t, plan, `"Index Name": "concepts_naming_a_link"`, "the index of the array answers the question")
	assert.NotContains(t, plan, `"Node Type": "Seq Scan"`, "the bundle's rows are not walked")
	assert.NotContains(t, plan, "concepts_by_key", "and not read one by one behind the key, each with its file")

	sources, err := s.RelinkSources(ctx, "kb", "p/1500")
	require.NoError(t, err)
	require.Len(t, sources, 1, "the one concept that names the path")
	assert.Equal(t, "p/1500", sources[0].Path)
	none, err := s.RelinkSources(ctx, "kb", "p/nowhere")
	require.NoError(t, err)
	assert.Empty(t, none)
}
