package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// The pictures' pass (service.IndexImages): the chunks of an empty text — a picture's, one a picture — read with the
// asset's hash and media type, and the asset's state written by the pass alone. A picture's vector is never asked of
// the text's page: its rule is the chunk's, its state the asset's.

// pendingImages is the statement of ListPendingImagesAfter: a picture's chunk with its concept and its asset's row,
// pending for the model by the rule of the chunks ($3), after the key ($1, $2 — the keyset on the chunk's own
// columns: the page is a picture a concept, and small), at most $4 rows. The hash is asked for: a row whose bytes
// were never fetched is no picture to read.
const pendingImages = `SELECT k.concept_id, k.ord, c.version, c.path, a.sha256, a.media_type, a.size
	FROM chunks k JOIN concepts c ON c.id = k.concept_id JOIN assets a ON a.concept_id = k.concept_id
	WHERE c.deleted_at IS NULL AND k.text = '' AND a.sha256 IS NOT NULL AND (k.concept_id, k.ord) > ($1, $2) AND (`

// ListPendingImagesAfter is Store.ListPendingImagesAfter.
func (s *Store) ListPendingImagesAfter(ctx context.Context, limit int, model string, after store.ChunkKey) ([]store.PendingImage, error) {
	args := []any{after.ConceptID, after.Ord}
	rule, args := pendingRule(model, args, false)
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

// assetStamped is the one statement of the asset's state after the pass: embedded — every chunk with its vector
// (the stamp written, the reason cleared) when reason is "", or embedded with the reason and no vector. A row that
// already says it is not written. No version is asked: the caller stores the vectors under the concept's version
// first, and writes the state only for what it stored.
func (s *Store) assetStamped(ctx context.Context, what string, q string, args ...any) (bool, error) {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, mapErr(err))
	}
	return n > 0, nil
}

// SetAssetEmbedded is Store.SetAssetEmbedded.
func (s *Store) SetAssetEmbedded(ctx context.Context, conceptID int64) (bool, error) {
	return s.assetStamped(ctx, "set asset embedded", `UPDATE assets SET state = 'embedded', embedded_at = now(), unembedded = NULL,
		updated_at = now() WHERE concept_id = $1 AND (state <> 'embedded' OR unembedded IS NOT NULL OR embedded_at IS NULL)`, conceptID)
}

// SetAssetUnembedded is Store.SetAssetUnembedded.
func (s *Store) SetAssetUnembedded(ctx context.Context, conceptID int64, reason string) (bool, error) {
	if !slices.Contains(store.AssetUnembeddedReasons, reason) {
		return false, fmt.Errorf("%w: an asset's reason to stand without a vector", store.ErrInvalidAsset)
	}
	return s.assetStamped(ctx, "set asset unembedded", `UPDATE assets SET state = 'embedded', unembedded = $2, updated_at = now()
		WHERE concept_id = $1 AND (state <> 'embedded' OR unembedded IS DISTINCT FROM $2)`, conceptID, reason)
}

// MarkImagesUnembedded is Store.MarkImagesUnembedded: one statement over every picture of the database pending for
// the model — the rule of the chunks, $2 — that does not already stand at embedded for the reason. How many rows
// it changed; none when the pass judged them so before.
func (s *Store) MarkImagesUnembedded(ctx context.Context, model, reason string) (int64, error) {
	if !slices.Contains(store.AssetUnembeddedReasons, reason) {
		return 0, fmt.Errorf("%w: an asset's reason to stand without a vector", store.ErrInvalidAsset)
	}
	args := []any{reason}
	rule, args := pendingRule(model, args, false)
	//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
	res, err := s.db.ExecContext(ctx, `UPDATE assets a SET state = 'embedded', unembedded = $1, updated_at = now()
		FROM chunks k JOIN concepts c ON c.id = k.concept_id
		WHERE k.concept_id = a.concept_id AND c.deleted_at IS NULL AND k.text = '' AND a.sha256 IS NOT NULL AND (`+rule+`)
			AND (a.state <> 'embedded' OR a.unembedded IS DISTINCT FROM $1)`, args...)
	if err != nil {
		return 0, fmt.Errorf("mark images unembedded: %w", mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("mark images unembedded: %w", mapErr(err))
	}
	return n, nil
}

// CountImagesUnembeddedBy is Store.CountImagesUnembeddedBy: the pictures with no vector, a count a reason — ""
// for one the pass has not judged. A concept in the trash is not counted.
func (s *Store) CountImagesUnembeddedBy(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(a.unembedded, ''), count(*) FROM assets a
		JOIN concepts c ON c.id = a.concept_id AND c.deleted_at IS NULL
		JOIN chunks k ON k.concept_id = a.concept_id AND k.text = '' AND k.embedding IS NULL
		GROUP BY 1`)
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
