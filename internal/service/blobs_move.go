package service

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// blobMoveActor is the audit actor of the pass that moves the blobs' bytes to the file store, whoever runs it — the
// worker or `capsa index`.
const blobMoveActor = "system:blobs"

// BlobMoveResult is what the pass that moves the blobs' bytes to the file store answers over every database.
type BlobMoveResult struct {
	// Moved is the rows the pass moved; Waiting the rows that still carry their bytes in the column — every blob
	// where no file store is set.
	Moved   int `json:"moved"`
	Waiting int `json:"waiting"`
	// Failed is the rows the file store refused: each stands as it was, and the next pass tries it again.
	Failed   int  `json:"failed"`
	Complete bool `json:"complete"`
}

// MoveBlobsPass is one pass over the blobs that still carry their bytes in the column, in every database — the
// home's first, then every base that has a database, one after another (walkDatabases) —, page by awaited page
// until the end of them there, and what the pass answers is the sum. With no file store set nothing moves and the
// answer counts what waits. Each database's pass writes its one audit row (blob.move) when it moved a row.
func (s *Service) MoveBlobsPass(ctx context.Context, page int) (BlobMoveResult, error) {
	if page <= 0 {
		page = defaultBatch
	}
	var total BlobMoveResult
	total.Complete = true
	audit := &store.AuditRow{Actor: blobMoveActor, Action: "blob.move"}
	err := s.walkDatabases(ctx, "move_blobs", func(ctx context.Context, repo store.Store, _ string) error {
		files, ok := repo.(store.Files)
		if !ok {
			return nil
		}
		var after *store.BlobCursor
		for {
			m, err := files.MoveBlobs(ctx, after, page, audit)
			if err != nil {
				return fmt.Errorf("move the blobs' bytes to the file store: %w", err)
			}
			total.Moved += m.Moved
			total.Failed += len(m.Failed)
			if !m.More {
				// The pass of this database is over: what still waits there is in its answer's count.
				total.Waiting += m.Waiting
				total.Complete = total.Complete && m.Complete
				return nil
			}
			after = &store.BlobCursor{BundleID: m.Last.BundleID, SHA256: m.Last.SHA256}
		}
	})
	return total, err
}
