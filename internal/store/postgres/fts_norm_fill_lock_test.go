package postgres

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The fill holds the rows of a batch's concepts FOR SHARE before it writes a chunk of theirs. A writer with the setting
// off changed a title and stands uncommitted: the fill waits at the concept's row — the writer's order, a concept
// before its chunks — and the statement that follows reads the title as the write left it, so the chunk is left
// waiting and the next fill gives the new title's words. Without the hold the statement's snapshot held the title the
// pass read: it waited at the chunk alone, or wrote at once, and set the old title's words under the current rule — a
// row no later pass reads again. No interval is measured: each wait ends on a state the server reports.
func TestTheFillWaitsForAWriterThatChangedTheTitle(t *testing.T) {
	const (
		heading  = "Руководство"
		text     = "Текст документа не повторяет название."
		oldTitle = "Хранение запасных частей"
		newTitle = "Учёт комплектующих изделий"
	)
	for _, tc := range []struct {
		name string
		// bare says the first chunk's words are empty already, as a write with the setting off leaves them: the writer
		// changes the title alone. Else the base is as the eighth rule made it, and the writer clears the words too, as
		// a write with the setting off does.
		bare bool
	}{
		{name: "the writer clears the words and changes the title", bare: false},
		{name: "the words are empty already, the writer changes the title", bare: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			pg := testdb.NewPG(t)
			db := pg.DB(t)
			s := wordsStoreOn(t, db)
			s.SetNormalisedWords(true)
			off := wordsStoreOn(t, pg.DB(t)) // the setting off: a write of it leaves a chunk's words empty
			b, err := s.UpsertBundle(ctx, "kb", "Titled", "", "0.3", json.RawMessage(`{}`))
			require.NoError(t, err)
			var id int64
			if tc.bare {
				titledWrite(t, off, b, "notes/one", oldTitle, heading, text)
			} else {
				titledWrite(t, s, b, "notes/one", oldTitle, heading, text)
				// The base as the eighth rule made it: the words of the heading and the text alone, under that rule.
				_, err := db.ExecContext(ctx, `UPDATE chunks k SET text_norm = $1, norm_rule = $2
					FROM concepts c WHERE c.id = k.concept_id AND c.key = 'kb/notes/one'`, normWordsBy(heading+"\n"+text, NormRuleArArticle), int16(NormRuleArArticle))
				require.NoError(t, err)
			}
			require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM concepts WHERE key = 'kb/notes/one'`).Scan(&id))
			// first is the first chunk's rule and words.
			first := func() (int16, sql.NullString) {
				t.Helper()
				var rule int16
				var words sql.NullString
				require.NoError(t, db.QueryRowContext(ctx, `SELECT norm_rule, text_norm FROM chunks WHERE concept_id = $1 AND ord = 0`, id).Scan(&rule, &words))
				return rule, words
			}

			// The writer's transaction stands open: the title changed, and the first chunk's words cleared as the
			// setting off writes them.
			writer, err := pg.DB(t).BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = writer.Rollback() }()
			var holder int
			require.NoError(t, writer.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&holder))
			_, err = writer.ExecContext(ctx, `UPDATE concepts SET data = jsonb_set(data, '{title}', to_jsonb($1::text)) WHERE id = $2`, newTitle, id)
			require.NoError(t, err)
			if !tc.bare {
				_, err = writer.ExecContext(ctx, `UPDATE chunks SET text_norm = NULL, norm_rule = $1 WHERE concept_id = $2 AND ord = 0`, int16(NormRuleWhole), id)
				require.NoError(t, err)
			}

			done := make(chan error, 1)
			go func() {
				_, _, _, err := s.FillTextNorm(ctx, "", 100)
				done <- err
			}()
			awaitBlockedBy(t, db, holder, done)

			require.NoError(t, writer.Commit())
			require.NoError(t, <-done)

			rule, words := first()
			assert.Equal(t, int16(NormRuleWhole), rule, "the first chunk is as the writer left it")
			assert.False(t, words.Valid, "the fill read the title before the writer: the chunk is left waiting")
			waiting, err := s.CountChunksWithoutNorm(ctx)
			require.NoError(t, err)
			assert.Equal(t, 1, waiting)

			// The next fill reads the title as the write left it.
			made, _, more, err := s.FillTextNorm(ctx, "", 100)
			require.NoError(t, err)
			assert.Equal(t, 1, made)
			assert.False(t, more)
			rule, words = first()
			assert.Equal(t, int16(NormRuleFirstTitle), rule)
			require.True(t, words.Valid)
			assert.Equal(t, normChunkText(newTitle, heading, text, firstChunkOrd, NormRuleFirstTitle), words.String)
		})
	}
}
