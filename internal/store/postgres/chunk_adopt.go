package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// The adoption of a model, and the page of the chunks that wait for a vector of it. The page is the one read
// that starts from every concept at once: it walks queued, the concept's key and the ordinal, and adopts the
// model before it is read.

// The marker of the adoption, in meta: the model the installation's chunks were last adopted to, and beside it
// the one that adoption replaced.
const (
	embeddingModelMarker = "embedding-model"
	embeddingReplaced    = "embedding-model-replaced"
)

// flagStaleVectors flags, in one statement, every chunk whose stored vector the model did not make — one another
// model made, or one of no recorded model — judged on what stands when it runs: pending again, with its place in
// the page. The place is queuedOf's form: the concept's key, a space, the ordinal in six digits — more when the
// ordinal has more: lpad cuts a longer text down to its width, and two chunks would take one place. It locks the
// chunk rows alone, and runs after queueAllForNear: a concept's row before its chunks, the order of a write.
const flagStaleVectors = `UPDATE chunks k SET pending = true, queued = c.key || ' ' ||
	CASE WHEN k.ord < 1000000 THEN lpad(k.ord::text, 6, '0') ELSE k.ord::text END
	FROM concepts c WHERE c.id = k.concept_id AND `

// queueAllForNear makes every concept wait for the near pass again: each under its own key. It runs before
// flagStaleVectors, for the order of the locks written there.
const queueAllForNear = `UPDATE concepts SET near_queued = key`

// adoptLock is the advisory lock of an adoption. It lives to the transaction's end, so two adoptions at once take
// the marker in order: the second reads the first's. Of another model it names that one as the model it replaced;
// of the same model it writes nothing.
const adoptLock int64 = 5211037702

// lockAdoption takes the adoption's lock for the transaction: it lives to the transaction's end. Every write of a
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

// adoptModel makes every chunk whose stored vector the model did not make pending for model, and writes the
// marker: the model, and beside it the one this adoption replaced ("" when none was adopted before). The vector
// is kept — never ranked for the model, made again by the indexer — and every concept waits for the near pass
// again, its edges standing on vectors that may be made again. One transaction: the marker stands together with
// the flags it explains — and it can stand in a cycle with a write, which the server breaks; the adoption takes
// the round again. With no model named nothing is adopted; a marker that already names the model is one read.
func (s *Store) adoptModel(ctx context.Context, model string) error {
	if model == "" {
		return nil
	}
	return s.transactAgain(ctx, func(tx *sql.Tx) error {
		adopted, err := adoptedModel(ctx, tx)
		if err != nil {
			return fmt.Errorf("adopt embedding model: %w", err)
		}
		if adopted != nil && *adopted == model {
			return nil
		}
		// Another adoption may have committed since the read: the marker is read again under the lock.
		if err := lockAdoption(ctx, tx, "adopt embedding model"); err != nil {
			return err
		}
		adopted, err = adoptedModel(ctx, tx)
		if err != nil {
			return fmt.Errorf("adopt embedding model: %w", err)
		}
		if adopted != nil && *adopted == model {
			return nil
		}
		// Concept rows first, then chunk rows: a write's own order — changeConcept takes a concept's row and
		// then its chunks. The other way round, an adoption holding a concept's chunks and waiting for its row
		// would stand in a cycle with a write holding the row and waiting for the chunks. What cycles remain —
		// every concept's row against a write's neighbours, in another order — the server breaks (40P01), and
		// the adoption takes the round again.
		if _, err := tx.ExecContext(ctx, queueAllForNear); err != nil {
			return fmt.Errorf("adopt embedding model: %w", mapErr(err))
		}
		if _, err := tx.ExecContext(ctx, flagStaleVectors+fmt.Sprintf(chunkStale, "k", 1), model); err != nil {
			return fmt.Errorf("adopt embedding model: %w", mapErr(err))
		}
		replaced := ""
		if adopted != nil {
			replaced = *adopted
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta (name, value) VALUES ($1, $2), ($3, $4)
			ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value`, embeddingModelMarker, model, embeddingReplaced, replaced); err != nil {
			return fmt.Errorf("adopt embedding model: %w", mapErr(err))
		}
		return nil
	})
}

// adoptedModel is the model the marker names, nil when nothing was adopted yet.
func adoptedModel(ctx context.Context, q querier) (*string, error) {
	var model *string
	err := q.QueryRowContext(ctx, `SELECT value FROM meta WHERE name = $1`, embeddingModelMarker).Scan(&model)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return model, mapErr(err)
}

// ListPendingChunks returns up to limit chunks that are pending for model — the worker's and `capsa index`'s
// work, which after a model switch is the whole corpus again. Every one when limit is not above zero.
func (s *Store) ListPendingChunks(ctx context.Context, limit int, model string) ([]store.PendingChunk, error) {
	return s.ListPendingChunksAfter(ctx, limit, model, store.ChunkKey{})
}

// pendingAfterHead and pendingAfterOrder are the statement of ListPendingChunksAfter: the flagged chunks past
// their place in the page, in the order of it.
const (
	pendingAfterHead = `SELECT k.ord, COALESCE(k.data->>'heading', ''), k.text, c.id, c.path, c.version, COALESCE(c.data->>'title', '')
		FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE k.pending AND k.queued > $1`
	pendingAfterOrder = ` ORDER BY k.queued`
)

// ListPendingChunksAfter is ListPendingChunks from after the key on, in the order of the page: the concept's key,
// then the ordinal in six digits, more when the ordinal has more. That is the order of a text: past six digits it
// is not the ordinal's, but each chunk has a place of its own, so a page resumes where the last one stopped and
// takes every chunk once. A pass over the chunks resumes after the last one it took, so a chunk the provider
// refused is tried again by the next; a concept that is gone puts the cursor back at the beginning. The model is
// adopted first. With no model named nothing is adopted and a flagged chunk counts as pending.
func (s *Store) ListPendingChunksAfter(ctx context.Context, limit int, model string, after store.ChunkKey) ([]store.PendingChunk, error) {
	if err := s.adoptModel(ctx, model); err != nil {
		return nil, err
	}
	from, err := s.queuedAt(ctx, after)
	if err != nil {
		return nil, err
	}
	args := []any{from}
	q := pendingAfterHead + pendingAfterOrder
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
