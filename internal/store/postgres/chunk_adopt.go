package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/svetlovtech/capsa/internal/store"
)

// The adoption of a model, and the page of the chunks that wait for a vector of it. The page is the one read
// that starts from every concept at once: it walks queued, the concept's key and the ordinal, and adopts the
// model before it is read.

// The markers of the adoption, in meta: the model the installation's chunks were last adopted to, the one that
// adoption replaced, and the width it judged the vectors at.
const (
	embeddingModelMarker = "embedding-model"
	embeddingReplaced    = "embedding-model-replaced"
	embeddingWidthMarker = "embedding-width"
)

// flagStaleVectors flags, in one statement, every chunk whose stored vector the model did not make — one another
// model made, or one of no recorded model — judged on what stands when it runs: pending again, with its place in
// the page. The place is queuedOf's form: the concept's key, a space, the ordinal in six digits — more when the
// ordinal has more: lpad cuts a longer text down to its width, and two chunks would take one place. The rule is
// closed in brackets beside the width's: open, its last term would pass a chunk beside every concept's row, and
// the place would be an arbitrary concept's. It locks the chunk rows alone, and runs after queueAllForNear: a
// concept's row before its chunks, the order of a write.
const flagStaleVectors = `UPDATE chunks k SET pending = true, queued = c.key || ' ' ||
	CASE WHEN k.ord < 1000000 THEN lpad(k.ord::text, 6, '0') ELSE k.ord::text END
	FROM concepts c WHERE c.id = k.concept_id AND `

// otherWidth is a vector that stands at a width other than the store's, whatever model made it: one made before
// the width was a setting carries the bare name, which the model takes at the first width too. The adoption flags
// it with the vectors another model made — never ranked, made again by the indexer. It reads every vector, so no
// count carries it: the flag does, from the adoption on.
const otherWidth = `%[1]s.embedding IS NOT NULL AND vector_dims(%[1]s.embedding) <> $%[2]d`

// queueAllForNear makes every concept wait for the near pass again: each under its own key. It runs before
// flagStaleVectors, for the order of the locks written there.
const queueAllForNear = `UPDATE concepts SET near_queued = key`

// queueOfOtherWidth makes the concepts that carry a vector of another width wait for the near pass again: the
// adoption that found the model standing and the width changed. It runs before the flag, as queueAllForNear does.
const queueOfOtherWidth = `UPDATE concepts SET near_queued = key WHERE id IN (SELECT k.concept_id FROM chunks k WHERE `

// lockAdoption takes the adoption's lock for the transaction: it lives to the transaction's end, so two adoptions
// at once take the marker in order — the second reads the first's. Every write of a
// vector takes it as an adoption does, so the two never stand beside one another. An adoption flags the chunks
// that have a vector when its statement runs: a vector stored beside it would be neither flagged — nothing was
// there to be seen — nor refused — the marker was not written yet. Under the lock the write stands before the
// adoption, which flags it, or after it, which the write reads in the marker (adoptedOnly) and stores nothing.
func lockAdoption(ctx context.Context, tx *sql.Tx, op string) error {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, adoptLock); err != nil {
		return fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return nil
}

// adoption is what the markers say of the last adoption: the model it named, and the width it judged the vectors
// at. Either is nil when no adoption wrote it.
type adoption struct {
	model *string
	width *string
}

// isFor says whether the last adoption stands for model at dim: a page that finds it so adopts nothing.
func (a adoption) isFor(model string, dim int) bool {
	if a.model == nil || *a.model != model || a.width == nil {
		return false
	}
	n, err := strconv.Atoi(*a.width)
	return err == nil && n == dim
}

// adoptModel makes every chunk whose stored vector the model did not make pending for model — and every chunk
// whose vector stands at a width other than the store's, whatever model made it — and writes the markers: the
// model, the width, and beside the model the one this adoption replaced ("" when none was adopted before). The
// vector is kept — never ranked for the model, made again by the indexer — and a concept whose vector may be
// made again waits for the near pass: every one for another model, the ones of another width when the model
// stands. One transaction: the markers stand together with the flags they explain — and they can stand in a cycle
// with a write, which the server breaks; the adoption takes the round again. With no model named nothing is
// adopted; a marker that names the model at the store's width is one read.
func (s *Store) adoptModel(ctx context.Context, model string) error {
	if model == "" {
		return nil
	}
	return s.transactAgain(ctx, func(tx *sql.Tx) error {
		adopted, err := readAdoption(ctx, tx)
		if err != nil {
			return fmt.Errorf("adopt embedding model: %w", err)
		}
		if adopted.isFor(model, s.dim) {
			return nil
		}
		// Another adoption may have committed since the read: the marker is read again under the lock.
		if err := lockAdoption(ctx, tx, "adopt embedding model"); err != nil {
			return err
		}
		adopted, err = readAdoption(ctx, tx)
		if err != nil {
			return fmt.Errorf("adopt embedding model: %w", err)
		}
		if adopted.isFor(model, s.dim) {
			return nil
		}
		// Concept rows first, then chunk rows: a write's own order — changeConcept takes a concept's row and
		// then its chunks. The other way round, an adoption holding a concept's chunks and waiting for its row
		// would stand in a cycle with a write holding the row and waiting for the chunks. What cycles remain —
		// every concept's row against a write's neighbours, in another order — the server breaks (40P01), and
		// the adoption takes the round again.
		if adopted.model != nil && *adopted.model == model {
			if _, err := tx.ExecContext(ctx, queueOfOtherWidth+fmt.Sprintf(otherWidth, "k", 1)+`)`, s.dim); err != nil {
				return fmt.Errorf("adopt embedding model: %w", mapErr(err))
			}
		} else if _, err := tx.ExecContext(ctx, queueAllForNear); err != nil {
			return fmt.Errorf("adopt embedding model: %w", mapErr(err))
		}
		flag := flagStaleVectors + `(` + fmt.Sprintf(chunkStale, "k", 1) + ` OR ` + fmt.Sprintf(otherWidth, "k", 2) + `)` //nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
		if _, err := tx.ExecContext(ctx, flag, model, s.dim); err != nil {
			return fmt.Errorf("adopt embedding model: %w", mapErr(err))
		}
		if adopted.model == nil || *adopted.model != model {
			replaced := ""
			if adopted.model != nil {
				replaced = *adopted.model
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO meta (name, value) VALUES ($1, $2), ($3, $4)
				ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value`, embeddingModelMarker, model, embeddingReplaced, replaced); err != nil {
				return fmt.Errorf("adopt embedding model: %w", mapErr(err))
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta (name, value) VALUES ($1, $2)
			ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value`, embeddingWidthMarker, strconv.Itoa(s.dim)); err != nil {
			return fmt.Errorf("adopt embedding model: %w", mapErr(err))
		}
		return nil
	})
}

// readAdoption is what the markers say of the last adoption.
func readAdoption(ctx context.Context, q querier) (a adoption, err error) {
	if a.model, err = metaMarker(ctx, q, embeddingModelMarker); err != nil {
		return adoption{}, err
	}
	a.width, err = metaMarker(ctx, q, embeddingWidthMarker)
	return a, err
}

// metaMarker is the value a marker of meta names, nil when nothing wrote it.
func metaMarker(ctx context.Context, q querier, name string) (*string, error) {
	var value *string
	err := q.QueryRowContext(ctx, `SELECT value FROM meta WHERE name = $1`, name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return value, mapErr(err)
}

// ListPendingChunks returns up to limit chunks that are pending for model — the worker's and `capsa index`'s
// work, which after a model switch is the whole corpus again. Every one when limit is not above zero.
func (s *Store) ListPendingChunks(ctx context.Context, limit int, model string) ([]store.PendingChunk, error) {
	return s.ListPendingChunksAfter(ctx, limit, model, store.ChunkKey{})
}

// pendingAfterHead and pendingAfterOrder are the statement of ListPendingChunksAfter: the flagged chunks past
// their place in the page, in the order of it. The head ends in otherWidth's rule for the rows of the page alone
// ($2 is the store's width): a page reads its rows' vectors, never the table's. A chunk of an empty text — a
// picture's, whose vector is a multimodal model's and no text's — is in no page: nothing is sent of it.
var pendingAfterHead = `SELECT k.ord, COALESCE(k.data->>'heading', ''), k.text, c.id, c.path, c.version, COALESCE(c.data->>'title', ''),
	COALESCE(c.data->>'description', ''), (` + fmt.Sprintf(otherWidth, "k", 2) + `)
	FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE k.pending AND k.queued > $1 AND k.text <> ''`

// pendingAfterOrder is the page's order.
const pendingAfterOrder = ` ORDER BY k.queued`

// ListPendingChunksAfter is ListPendingChunks from after the key on, in the order of the page: the concept's key,
// then the ordinal in six digits, more when the ordinal has more. That is the order of a text: past six digits it
// is not the ordinal's, but each chunk has a place of its own, so a page resumes where the last one stopped and
// takes every chunk once. A pass over the chunks resumes after the last one it took, so a chunk the provider
// refused is tried again by the next; a concept that is gone puts the cursor back at the beginning. The model is
// adopted first. With no model named nothing is adopted and a flagged chunk counts as pending. Each chunk says
// whether its vector stands at another width than the store's.
func (s *Store) ListPendingChunksAfter(ctx context.Context, limit int, model string, after store.ChunkKey) ([]store.PendingChunk, error) {
	if err := s.adoptModel(ctx, model); err != nil {
		return nil, err
	}
	from, err := s.queuedAt(ctx, after)
	if err != nil {
		return nil, err
	}
	args := []any{from, s.dim}
	q := pendingAfterHead + pendingAfterOrder //nolint:gosec // G202: two constants of this file, never a value of a request
	if limit > 0 {
		args = append(args, limit)
		q += fmt.Sprintf(` LIMIT $%d`, len(args))
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list pending chunks: %w", mapErr(err))
	}
	return pendingPage(rows)
}

// queuedAt is the cursor's place in the order of the page: "" for the zero key and for a concept that is gone;
// otherwise the concept's key and the ordinal.
func (s *Store) queuedAt(ctx context.Context, after store.ChunkKey) (string, error) {
	if after.ConceptID == 0 {
		return "", nil
	}
	var key string
	err := s.db.QueryRowContext(ctx, `SELECT key FROM concepts WHERE id = $1`, after.ConceptID).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("list pending chunks: %w", mapErr(err))
	}
	return queuedOf(key, after.Ord), nil
}
