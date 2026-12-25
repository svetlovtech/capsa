package postgres

// The pass that moves a blob's bytes from the column to the file store: a page behind a cursor, a row a statement —
// the model of the fill of the normalised words (fts_norm.go).

import (
	"context"
	"fmt"
	"sync"

	"github.com/svetlovtech/capsa/internal/store"
)

// blobMove is the audit action of the pass's one row: a summary of what the pass moved, what it left and whether
// it ended whole. Counts alone, never a byte or a name of a file.
const blobMove = "blob.move"

// pageOfBlobsToMove is one page of the rows still carrying their bytes: the base's id, the sum and the size, in
// the order of the key, after the cursor.
const pageOfBlobsToMove = `SELECT bundle_id, sha256, size FROM blobs
	WHERE content IS NOT NULL AND (bundle_id, sha256) > ($1, $2)
	ORDER BY bundle_id, sha256 LIMIT $3`

// unmoveBlob is the pass's ONE statement a row: the column is emptied where the row still carries its bytes — a row
// another process moved in the meantime answers zero, and the file stands in the store for both.
const unmoveBlob = `UPDATE blobs SET content = NULL WHERE bundle_id = $1 AND sha256 = $2 AND content IS NOT NULL`

// blobPass is a pass in progress on this store: what its pages moved and what they failed, from the page that began
// at the first row to the one that is not full, where the counts are taken and reset. A page that begins elsewhere
// than at the first row joins the pass in progress; a page that fails is sent again from its cursor, and its rows
// made before the failure are not counted twice — they no longer wait. Two processes may each run a pass, and each
// then writes of what it moved.
type blobPass struct {
	mu     sync.Mutex
	moved  int
	failed int
}

// MoveBlobs is Store.MoveBlobs.
func (s *Store) MoveBlobs(ctx context.Context, after *store.BlobCursor, limit int, audit *store.AuditRow) (*store.BlobMove, error) {
	out := &store.BlobMove{Complete: true}
	if after != nil {
		out.Last = *after
	}
	if limit <= 0 {
		return out, nil
	}
	s.blobPass.mu.Lock()
	if after == nil || *after == (store.BlobCursor{}) {
		s.blobPass.moved, s.blobPass.failed = 0, 0
	}
	s.blobPass.mu.Unlock()
	fs := s.fileStoreOf()
	if fs == nil {
		// Nothing to move to: the answer counts what waits.
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM blobs WHERE content IS NOT NULL`).Scan(&out.Waiting); err != nil {
			return nil, fmt.Errorf("move blobs: %w", mapErr(err))
		}
		return out, nil
	}
	page, more, err := s.blobsToMove(ctx, after, limit)
	if err != nil {
		return nil, err
	}
	out.More = more
	for _, row := range page {
		if err := s.moveBlob(ctx, fs, row); err != nil {
			out.Failed = append(out.Failed, store.BlobRef{BundleID: row.bundleID, SHA256: row.sum})
			continue
		}
		out.Moved++
		out.Last = store.BlobCursor{BundleID: row.bundleID, SHA256: row.sum}
	}
	s.blobPass.mu.Lock()
	s.blobPass.moved += out.Moved
	s.blobPass.failed += len(out.Failed)
	if more {
		s.blobPass.mu.Unlock()
		return out, nil
	}
	// The pass is over: its counts are the row's, and the next pass begins from zero.
	moved, failed := s.blobPass.moved, s.blobPass.failed
	s.blobPass.moved, s.blobPass.failed = 0, 0
	s.blobPass.mu.Unlock()
	// The end of the pass: what still waits, and its one row — when something moved.
	out.Complete = failed == 0
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM blobs WHERE content IS NOT NULL`).Scan(&out.Waiting); err != nil {
		return nil, fmt.Errorf("move blobs: %w", mapErr(err))
	}
	if moved > 0 && audit != nil {
		if err := s.auditBlobMove(ctx, *audit, moved, out.Waiting, out.Complete); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// CountBlobsWaiting is Store.CountBlobsWaiting.
func (s *Store) CountBlobsWaiting(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM blobs WHERE content IS NOT NULL`).Scan(&n); err != nil {
		return 0, fmt.Errorf("move blobs: %w", mapErr(err))
	}
	return n, nil
}

// blobToMove is a row of a page: where it is, and how many bytes it carries.
type blobToMove struct {
	bundleID string
	sum      string
	size     int64
}

// blobsToMove reads one page after the cursor, and whether a page stands after it. after nil is the first row.
func (s *Store) blobsToMove(ctx context.Context, after *store.BlobCursor, limit int) ([]blobToMove, bool, error) {
	var key store.BlobCursor
	if after != nil {
		key = *after
	}
	rows, err := s.db.QueryContext(ctx, pageOfBlobsToMove, key.BundleID, key.SHA256, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("move blobs: the page: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var page []blobToMove
	for rows.Next() {
		var r blobToMove
		if err := rows.Scan(&r.bundleID, &r.sum, &r.size); err != nil {
			return nil, false, fmt.Errorf("move blobs: the page: %w", mapErr(err))
		}
		page = append(page, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("move blobs: the page: %w", mapErr(err))
	}
	if len(page) > limit {
		return page[:limit], true, nil
	}
	return page, false, nil
}

// moveBlob is one row: its bytes read from the column and Put to the file store by the sum — the store checks
// the size and the hash as they flow — and then ONE statement. A row the store refuses stands as it was; a file
// the store held already is no write.
func (s *Store) moveBlob(ctx context.Context, fs store.BlobFileStore, row blobToMove) error {
	rc, err := s.copyColumn(ctx, row.bundleID, row.sum, row.size)
	if err != nil {
		return err
	}
	putErr := fs.Put(ctx, row.sum, row.size, rc)
	_ = rc.Close()
	if putErr != nil {
		return fmt.Errorf("move blob %s: the file store: %w", row.sum, putErr)
	}
	res, err := s.db.ExecContext(ctx, unmoveBlob, row.bundleID, row.sum)
	if err != nil {
		return fmt.Errorf("move blob %s: %w", row.sum, mapErr(err))
	}
	if _, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("move blob %s: %w", row.sum, mapErr(err))
	}
	return nil
}

// auditBlobMove writes the pass's one row: its own transaction, the summary of the pass.
func (s *Store) auditBlobMove(ctx context.Context, a store.AuditRow, moved, left int, complete bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("move blobs: the audit row: %w", mapErr(err))
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := auditRow(ctx, tx, a, nil, "", map[string]any{"moved": moved, "left": left, "complete": complete}); err != nil {
		return err
	}
	committed = true
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("move blobs: the audit row: %w", mapErr(err))
	}
	s.wakeFeed()
	return nil
}
