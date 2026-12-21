package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// The pictures' pass (service.IndexImages): the chunks of an empty text — a picture's, one a picture — read with the
// asset's hash and media type, and the asset's state written by the pass alone. A picture's vector is never asked of
// the text's page: its rule is the chunk's, its state the asset's.

// picturesRule is the rule that makes a picture's chunk k pending for the model in the statement being built — the
// text's page's rule, which the counts read too: pending by identity, or flagged by the adoption — a vector at
// another width under the model's own identity, which the rule by identity alone leaves out for good. The model is
// adopted first, as the text's page adopts it: a marker that names the model at the store's width is one read. With
// no model named nothing is adopted and only a missing vector counts.
func (s *Store) picturesRule(ctx context.Context, model string, args []any) (rule string, out []any, err error) {
	if adoptErr := s.adoptModel(ctx, model); adoptErr != nil {
		return "", nil, adoptErr
	}
	rule, out = picturesRuleOf(model, args)
	return rule, out, nil
}

// picturesRuleOf is picturesRule's condition alone, for a status read — which writes nothing and adopts no model:
// the rule by identity beside the flag an adoption raised, as CountPendingChunks reads it. With a model named, a
// picture that model itself judged — refused, type, no_bytes (imageJudged) — is left out: the pass asked, the answer
// was a reason, and its bytes do not go to the provider every tick. Judged no_capability it is not left out — a
// model that takes pictures lists what a model without the capability left — and judged by another model it is not
// either. With no model named nothing is judged by it and only a missing vector counts.
func picturesRuleOf(model string, args []any) (rule string, out []any) {
	rule, out = pendingRule(model, args, false)
	if model == "" {
		return rule, out
	}
	rule = `(` + rule + ` OR ` + fmt.Sprintf(adoptedFlag, len(out)) + `) AND NOT ` + fmt.Sprintf(imageJudged, len(out)+1)
	return rule, append(out, model)
}

// imageJudged is a picture the model asked of ($1) judged by itself: the asset's reason is one the pass answers
// for the picture alone — the provider refused it, a type it does not take, no bytes under the hash — and the
// model that wrote it is the one asked. Such a picture is in no page and no count of the model. Both columns are
// read through COALESCE: a NULL under NOT is no row, and a picture with no reason, or one judged by no model
// named, is every model's to list.
const imageJudged = `(COALESCE(a.unembedded, '') IN ('` + store.AssetUnembeddedRefused + `', '` + store.AssetUnembeddedType + `', ` +
	`'` + store.AssetUnembeddedNoBytes + `') AND COALESCE(a.unembedded_model, '') = $%[1]d)`

// pendingImages is the statement of ListPendingImagesAfter: a picture's chunk with its concept and its asset's row,
// pending for the model by the pictures' rule (picturesRule, $3), after the key ($1, $2 — the keyset on the chunk's own
// columns: the page is a picture a concept, and small), at most $4 rows. The hash is asked for: a row whose bytes
// were never fetched is no picture to read.
const pendingImages = `SELECT k.concept_id, k.ord, c.version, c.path, a.sha256, a.media_type, a.size
	FROM chunks k JOIN concepts c ON c.id = k.concept_id JOIN assets a ON a.concept_id = k.concept_id
	WHERE c.deleted_at IS NULL AND k.text = '' AND a.sha256 IS NOT NULL AND (k.concept_id, k.ord) > ($1, $2) AND (`

// ListPendingImagesAfter is Store.ListPendingImagesAfter.
func (s *Store) ListPendingImagesAfter(ctx context.Context, limit int, model string, after store.ChunkKey) ([]store.PendingImage, error) {
	args := []any{after.ConceptID, after.Ord}
	rule, args, err := s.picturesRule(ctx, model, args)
	if err != nil {
		return nil, err
	}
	//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
	q := pendingImages + rule + `) ORDER BY k.concept_id, k.ord`
	if limit > 0 {
		args = append(args, limit)
		q += fmt.Sprintf(` LIMIT $%d`, len(args))
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list pending images: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.PendingImage, 0)
	for rows.Next() {
		var p store.PendingImage
		var sum sql.NullString
		if err := rows.Scan(&p.ConceptID, &p.Ord, &p.Version, &p.Path, &sum, &p.MediaType, &p.Size); err != nil {
			return nil, fmt.Errorf("list pending images: %w", mapErr(err))
		}
		if !sum.Valid {
			continue
		}
		p.SHA256 = sum.String
		out = append(out, p)
	}
	return out, mapErr(rows.Err())
}

// conceptHeldAt takes the concept's row FOR SHARE — held to the transaction's end — and says whether the concept
// stands at version. It is the guard of every statement of the asset's state the pass writes, and it is taken
// first: a write of the concept takes the concept's row and then, last, the asset's row (changeConcept), so under
// the hold a write stands wholly before this read or wholly after the commit, and the statement finds the asset's
// row as the version's. A guard by a subquery on the version alone does not do: under read committed an UPDATE
// that waits for a write holding the asset's row re-checks its condition on the row the write left, with the
// snapshot of its own start — the version the write replaced — and stamps the replacement.
func conceptHeldAt(ctx context.Context, tx *sql.Tx, what string, conceptID int64, version int) (bool, error) {
	var standing int
	err := tx.QueryRowContext(ctx, `SELECT version FROM concepts WHERE id = $1 FOR SHARE`, conceptID).Scan(&standing)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, mapErr(err))
	}
	return standing == version, nil
}

// assetStamped runs, in a transaction that holds the concept's row (conceptHeldAt), one statement of the asset's
// state after the pass and answers whether a row changed.
func assetStamped(ctx context.Context, tx *sql.Tx, what, q string, args ...any) (bool, error) {
	res, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, mapErr(err))
	}
	return n > 0, nil
}

// SetImageVector is Store.SetImageVector: the pictures' pass's one write, as SetChunkEmbeddings is the texts' — the
// chunk takes its vector under the concept's version, only while pending for the model, under the adoption's lock —
// and, in the same transaction, where the chunk took it, the asset is stamped embedded. The count of a page is never
// under what was committed, and a stamp never names a replacement: the concept's row is held from the read of its
// version to the commit, in the order of a write's and of an adoption's — the adoption's lock, then the concept's
// row, then the chunk's — so a concept rewritten meanwhile takes nothing, and its asset is not written either.
func (s *Store) SetImageVector(ctx context.Context, conceptID int64, version int, model string, ord int, vec []float32) (bool, error) {
	ords, vecs := []int{ord}, [][]float32{vec}
	if err := s.usableAll(opEmbeddings, "", ords, vecs); err != nil {
		return false, err
	}
	stored := false
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if err := lockAdoption(ctx, tx, opEmbeddings); err != nil {
			return err
		}
		at, err := conceptHeldAt(ctx, tx, opEmbeddings, conceptID, version)
		if err != nil || !at {
			return err
		}
		n, err := setVectors(ctx, tx, conceptID, version, model, ords, vecs)
		if err != nil {
			return fmt.Errorf("%s: %w", opEmbeddings, err)
		}
		if n == 0 {
			return nil
		}
		stored = true
		if _, err := tx.ExecContext(ctx, `UPDATE assets SET state = 'embedded', embedded_at = now(), unembedded = NULL,
			unembedded_model = NULL, updated_at = now() WHERE concept_id = $1
			AND (state <> 'embedded' OR unembedded IS NOT NULL OR embedded_at IS NULL)`, conceptID); err != nil {
			return fmt.Errorf("set asset embedded: %w", mapErr(err))
		}
		return nil
	})
	return stored, err
}

// SetAssetUnembedded is Store.SetAssetUnembedded: the asset at embedded with the reason, for the model whose pass
// judged it, and no stamp — only while the concept stands at version, its row held from the read to the commit
// (conceptHeldAt), and only while the picture is still pending for that model (picturePending): a judgement that
// comes after the model's own vector — a second pass listed the picture before the first stored — writes nothing,
// so a reason never stands over a current vector. The adoption's lock is taken first, as SetImageVector takes it.
// Changed when the reason or the model differs from what stands. A vector another model made is
// left where it is: never ranked, pending until it is made again, as a text's is.
func (s *Store) SetAssetUnembedded(ctx context.Context, conceptID int64, reason, model string, version int) (bool, error) {
	if !slices.Contains(store.AssetUnembeddedReasons[:], reason) {
		return false, fmt.Errorf("%w: an asset's reason to stand without a vector", store.ErrInvalidAsset)
	}
	const what = "set asset unembedded"
	stamped := false
	err := s.transact(ctx, func(tx *sql.Tx) error {
		// The adoption's lock first, as SetImageVector takes it: a vector's write and a judgement of one picture
		// stand in order, and the judgement reads what the write left or is read by it.
		if err := lockAdoption(ctx, tx, what); err != nil {
			return err
		}
		at, err := conceptHeldAt(ctx, tx, what, conceptID, version)
		if err != nil || !at {
			return err
		}
		pending, err := picturePending(ctx, tx, what, conceptID, model)
		if err != nil || !pending {
			return err
		}
		stamped, err = assetStamped(ctx, tx, what, `UPDATE assets SET state = 'embedded', unembedded = $2,
			unembedded_model = NULLIF($3, ''), embedded_at = NULL, updated_at = now()
			WHERE concept_id = $1 AND (state <> 'embedded' OR unembedded IS DISTINCT FROM $2
				OR unembedded_model IS DISTINCT FROM NULLIF($3, ''))`, conceptID, reason, model)
		return err
	})
	return stamped, err
}

// picturePending says whether the picture of the concept is pending for the model — by the rule of the chunks
// beside the adoption's flag, as its page lists it and as setVectors takes its vector, and whatever reason stands
// on the asset. It is read in a transaction that holds the adoption's lock and the concept's row.
func picturePending(ctx context.Context, tx *sql.Tx, what string, conceptID int64, model string) (bool, error) {
	args := []any{conceptID}
	rule, args := pendingRule(model, args, false)
	q := `SELECT EXISTS (SELECT 1 FROM chunks k WHERE k.concept_id = $1 AND k.text = '' AND (` + rule
	if model != "" {
		q += ` OR ` + fmt.Sprintf(adoptedFlag, len(args))
	}
	var pending bool
	//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
	if err := tx.QueryRowContext(ctx, q+`))`, args...).Scan(&pending); err != nil {
		return false, fmt.Errorf("%s: %w", what, mapErr(err))
	}
	return pending, nil
}

// MarkImagesUnembedded is Store.MarkImagesUnembedded: one statement over every picture of the database pending for
// the model — the rule of the chunks, with the pictures that model itself judged left out — that does not already
// stand at embedded for the reason and the model. How many rows it changed; none when the pass judged them so before.
func (s *Store) MarkImagesUnembedded(ctx context.Context, model, reason string) (int64, error) {
	if !slices.Contains(store.AssetUnembeddedReasons[:], reason) {
		return 0, fmt.Errorf("%w: an asset's reason to stand without a vector", store.ErrInvalidAsset)
	}
	args := make([]any, 0, 2)
	args = append(args, reason)
	rule, args, err := s.picturesRule(ctx, model, args)
	if err != nil {
		return 0, err
	}
	// The model is bound once more for the column it is written to: with none named the rule has no parameter.
	args = append(args, model)
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(`UPDATE assets a SET state = 'embedded', unembedded = $1,
		unembedded_model = NULLIF($%[1]d, ''), embedded_at = NULL, updated_at = now()
		FROM chunks k JOIN concepts c ON c.id = k.concept_id
		WHERE k.concept_id = a.concept_id AND c.deleted_at IS NULL AND k.text = '' AND a.sha256 IS NOT NULL AND (`+rule+`)
			AND (a.state <> 'embedded' OR a.unembedded IS DISTINCT FROM $1
				OR a.unembedded_model IS DISTINCT FROM NULLIF($%[1]d, '') OR a.embedded_at IS NOT NULL)`, len(args)), args...)
	if err != nil {
		return 0, fmt.Errorf("mark images unembedded: %w", mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("mark images unembedded: %w", mapErr(err))
	}
	return n, nil
}

// CountImagesUnembeddedBy is Store.CountImagesUnembeddedBy: the pictures pending for the model — by the rule of the
// chunks beside the adoption's flag, as their page lists them, so a vector another model made is a picture without
// one for this model, and a picture this model judged — refused, type, no_bytes — is none — a count a reason, ""
// for one the pass has not judged. A status read: nothing is written and the model is not adopted. A concept in
// the trash is not counted.
func (s *Store) CountImagesUnembeddedBy(ctx context.Context, model string) (map[string]int64, error) {
	rule, args := picturesRuleOf(model, nil)
	//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(a.unembedded, ''), count(*) FROM assets a
		JOIN concepts c ON c.id = a.concept_id AND c.deleted_at IS NULL
		JOIN chunks k ON k.concept_id = a.concept_id AND k.text = '' AND (`+rule+`)
		GROUP BY 1`, args...)
	if err != nil {
		return nil, fmt.Errorf("count images unembedded: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var reason string
		var n int64
		if err := rows.Scan(&reason, &n); err != nil {
			return nil, fmt.Errorf("count images unembedded: %w", mapErr(err))
		}
		out[reason] = n
	}
	return out, mapErr(rows.Err())
}
