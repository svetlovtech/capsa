package postgres

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// A vector of no recorded model was made at the first width, before the model was kept: it is ranked there beside the
// configured model's, and at no other width, the shipped one included. No door of the store leaves a chunk without a model,
// so the test writes that vector by a statement of its own.
func TestAnUnrecordedVectorIsRankedAtTheFirstWidthAlone(t *testing.T) {
	const models, unrecorded = "models chunk", "unrecorded chunk"
	for _, tc := range []struct {
		name string
		dim  uint
		want []string
	}{
		{"the first width", store.FirstVectorDim, []string{models, unrecorded}},
		{"another width", 512, []string{models}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.NewPG(t).DB(t)
			for _, extension := range []string{"vector", "pg_textsearch"} {
				_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
				require.NoError(t, err)
			}
			ctx := t.Context()
			s, err := NewDim(ctx, db, tc.dim)
			require.NoError(t, err)
			kb, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
			require.NoError(t, err)
			const content = "---\ntype: Note\n---\nbody\n"
			sum := sha256.Sum256([]byte(content))
			c, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: kb.ID, Path: "a", Type: "Note", Status: okf.StatusStable,
				Content: content, ContentHash: hex.EncodeToString(sum[:])}, kb, "ann",
				store.WriteOptions{Chunks: []store.ChunkInput{{Text: models}, {Ord: 1, Text: unrecorded}}})
			require.NoError(t, err)
			unit := make([]float32, tc.dim)
			unit[0] = 1
			n, err := s.SetChunkEmbeddings(ctx, c.ID, c.Version, "m", []int{0}, [][]float32{unit})
			require.NoError(t, err)
			require.Equal(t, 1, n, "the model's chunk took its vector")
			_, err = db.ExecContext(ctx, `UPDATE chunks SET embedding = $1::vector WHERE concept_id = $2 AND ord = 1`,
				pgvector.NewVector(unit).String(), c.ID)
			require.NoError(t, err)

			hits, err := s.SearchVector(ctx, unit, &store.Filter{EmbeddingModel: "m"}, 10)
			require.NoError(t, err)
			got := make([]string, len(hits))
			for i := range hits {
				got[i] = hits[i].Text
			}
			// Equal vectors: the chunk's place orders them.
			assert.Equal(t, tc.want, got, "at the first width alone an unrecorded vector is ranked beside the model's")
		})
	}
}
