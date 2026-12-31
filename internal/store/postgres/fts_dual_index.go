package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// The dual index of the words: a chunk's words under the dual rule (fts_dual.go) in a column of its own, and the
// BM25 index over it. It is the `dual-token` arm of `capsa eval run --arm` alone that makes it and reads it — never
// a start, never the ledger (no index is built an installation may never read) and never a write: a chunk written
// keeps the dual words of the text it had at the fill, so the arm measures a corpus as its import left it. The
// bundle's restriction holds as on every read: the statement is the word search's own over another column.

const (
	// dualWordsIndex is the index of the dual words, under the same configuration as the word search's own.
	dualWordsIndex = "chunks_by_dual_words"
	// errDualOff refuses the dual index where the words are not normalised: the rule is the normaliser's.
	errDualOff = "the dual words are made by the normaliser of the words: CAPSA_FTS_NORM is off"
)

// EnsureDualWords makes the column of the dual words, the rule they were made by and the index over them, where the
// database has none — the index at the store's pair of BM25's parameters, as the word search's own: one standing at
// another pair is built again first, where the options named one (ensureWordIndex), and never by a store opened
// without a pair. A second call changes nothing. Refused where the normalisation is off.
func (s *Store) EnsureDualWords(ctx context.Context) error {
	if !s.norm {
		return errors.New(errDualOff)
	}
	for _, statement := range []string{
		`ALTER TABLE chunks ADD COLUMN IF NOT EXISTS text_dual text COLLATE "C"`,
		`ALTER TABLE chunks ADD COLUMN IF NOT EXISTS dual_rule smallint`,
		`ALTER TABLE chunks ADD COLUMN IF NOT EXISTS dual_of text`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("the dual words' columns: %w", mapErr(err))
		}
	}
	if err := s.ensureWordIndex(ctx, dualWordsIndex, `text_dual`); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, s.wordIndexDefinition(`CREATE INDEX IF NOT EXISTS `+dualWordsIndex, `text_dual`)); err != nil {
		return fmt.Errorf("the dual words' index: %w", mapErr(err))
	}
	return nil
}

// dualInputsSQL is the hash of a chunk's inputs to the dual rule: its concept's title, its heading, its text and its
// place — the first chunk alone takes the title before the rest (setDualWords). A write keeps a reused chunk's dual
// words as they were at the fill (nothing of a write touches the column): the hash, kept beside them at the fill
// (dual_of), says when the inputs it reads have changed — a title re-imported, a chunk moved to or from the first
// place — and the fill makes the chunk's words again, though its rule is current.
const dualInputsSQL = `md5(COALESCE(c.data->>'title', '') || E'\n' || COALESCE(k.data->>'heading', '') || E'\n' || k.text || E'\n' || k.ord::text)`

// chunksWithoutDualSQL is the chunks of a page's concepts that the fill makes: no dual words, words made by an older
// rule than the store's, or words made of other inputs than the chunk's — the read of the normalised words' fill
// (chunksWithoutNormSQL), apart by the column.
const chunksWithoutDualSQL = `SELECT k.concept_id, k.ord, COALESCE(c.data->>'title', ''), COALESCE(k.data->>'heading', ''), k.text
	FROM chunks k JOIN concepts c ON c.id = k.concept_id
	WHERE c.id = ANY($1::bigint[]) AND c.deleted_at IS NULL AND (k.dual_rule IS NULL OR k.dual_rule < $2 OR k.dual_of IS DISTINCT FROM ` + dualInputsSQL + `)
	ORDER BY c.key, k.ord`

// setDualWordsSQL is one statement of the fill of the dual words, under the proof of the row it read
// (setTextNormSQL): a chunk rewritten between the read and this statement is left waiting. The hash of the inputs
// is kept beside the words, as the read computed it of the row it proved.
const setDualWordsSQL = `UPDATE chunks k SET text_dual = v.norm, dual_rule = $6, dual_of = ` + dualInputsSQL + `
	FROM concepts c, unnest($1::bigint[], $2::int[], $3::text[], $4::text[], $5::text[], $7::text[]) AS v(concept_id, ord, norm, heading, text, title)
	WHERE c.id = k.concept_id AND COALESCE(c.data->>'title', '') = v.title AND k.concept_id = v.concept_id AND k.ord = v.ord
		AND COALESCE(k.data->>'heading', '') = v.heading AND k.text = v.text AND (k.dual_rule IS NULL OR k.dual_rule < $6 OR k.dual_of IS DISTINCT FROM ` + dualInputsSQL + `)`

// FillDualWords makes the dual words of every chunk of the live concepts that has none, an older rule's or other
// inputs' — a title re-imported, a chunk moved to or from the first place —, page by page as the normalised words'
// fill does, and answers how many it set. EnsureDualWords stands before it.
func (s *Store) FillDualWords(ctx context.Context) (int, error) {
	if !s.norm {
		return 0, errors.New(errDualOff)
	}
	var total int
	after := ""
	for {
		ids, last, err := s.fillPage(ctx, after, fillBatch)
		if err != nil {
			return 0, fmt.Errorf("fill dual words: %w", err)
		}
		if len(ids) == 0 {
			return total, nil
		}
		batch, err := s.chunksWithoutDual(ctx, ids)
		if err != nil {
			return 0, err
		}
		n, err := s.setDualWords(ctx, batch)
		if err != nil {
			return 0, err
		}
		total += n
		after = last
	}
}

// chunksWithoutDual reads the chunks of the page's concepts that wait for their dual words.
func (s *Store) chunksWithoutDual(ctx context.Context, ids []int64) ([]normChunk, error) {
	rows, err := s.db.QueryContext(ctx, chunksWithoutDualSQL, ids, int16(s.normRule))
	if err != nil {
		return nil, fmt.Errorf("fill dual words: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []normChunk
	for rows.Next() {
		var c normChunk
		if err := rows.Scan(&c.conceptID, &c.ord, &c.title, &c.heading, &c.text); err != nil {
			return nil, fmt.Errorf("fill dual words: %w", mapErr(err))
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}

// setDualWords is one transaction of the fill on a batch: the concept of the first chunk alone takes its title
// before the heading and the text, as the normalised words do (normChunkText), each under the dual rule.
func (s *Store) setDualWords(ctx context.Context, batch []normChunk) (int, error) {
	return s.setChunkWords(ctx, batch, setDualWordsSQL, "dual words", func(c normChunk) string {
		if c.ord == firstChunkOrd {
			return normWordsDual(c.title+"\n"+c.heading+"\n"+c.text, s.normRule)
		}
		return normWordsDual(c.heading+"\n"+c.text, s.normRule)
	})
}

// SearchFTSDual ranks the chunks by the dual words of the query over the dual index, BM25 as the word search ranks,
// on the same filter — the token's restriction stands from the first bound. The query is made by the dual rule's
// own side of a query (normWordsDualQuery). A chunk without dual words is never answered; the fill stands before a
// run. Nil without a term, for a bundle outside the restriction or for nothing asked; an error where the
// normalisation is off.
func (s *Store) SearchFTSDual(ctx context.Context, text string, f *store.Filter, limit int) ([]store.Hit, error) {
	if !s.norm {
		return nil, errors.New(errDualOff)
	}
	if !hasTerm(text) {
		return nil, nil
	}
	allowed, ok := allowedBundles(f)
	if !ok || limit <= 0 {
		return nil, nil
	}
	asked := normWordsDualQuery(text, s.normRule)
	hits, err := s.wordsStatement(`k.text_dual`, dualWordsIndex, asked, f, allowed, limit).hits(ctx, s.db, "dual word search")
	if err != nil {
		return nil, err
	}
	return scored(hits), nil
}

// The document frequency of terms: PostgreSQL's own statistics over the tokens of the normalised words, under the
// configuration the index is built with — one pass over the chunks, whatever the number of the terms asked.
const (
	countIndexedSQL = `SELECT count(*) FROM chunks WHERE text_norm IS NOT NULL`
	termDocsSQL     = `SELECT word, ndoc FROM ts_stat('SELECT to_tsvector(''simple'', text_norm) FROM chunks') WHERE word = ANY($1::text[])`
)

// TermDocs answers how many chunks the word search's index holds, and how many of them hold each term asked —
// the terms as the index's normaliser made them. A term asked of nobody is absent from the answer. No term asked is
// one statement, the count. Nil where the normalisation is off.
func (s *Store) TermDocs(ctx context.Context, terms []string) (indexed int, docs map[string]int, err error) {
	if !s.norm {
		return 0, nil, errors.New(errDualOff)
	}
	if err := s.db.QueryRowContext(ctx, countIndexedSQL).Scan(&indexed); err != nil {
		return 0, nil, fmt.Errorf("the terms' document frequency: %w", mapErr(err))
	}
	if len(terms) == 0 {
		return indexed, nil, nil
	}
	rows, err := s.db.QueryContext(ctx, termDocsSQL, terms)
	if err != nil {
		return 0, nil, fmt.Errorf("the terms' document frequency: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	docs = make(map[string]int, len(terms))
	for rows.Next() {
		var term string
		var n int
		if err := rows.Scan(&term, &n); err != nil {
			return 0, nil, fmt.Errorf("the terms' document frequency: %w", mapErr(err))
		}
		docs[term] = n
	}
	return indexed, docs, mapErr(rows.Err())
}

// IndexWords is a text as the index's words: normalised by the store's normaliser, the index's own side, the words
// apart by spaces. The candidates of a query's expansion are read so, and the query's own terms beside them.
func (s *Store) IndexWords(text string) []string {
	if !s.norm {
		return nil
	}
	return strings.Fields(normWordsBy(text, s.normRule))
}
