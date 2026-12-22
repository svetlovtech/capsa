package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/store"
)

// The fetch on demand (docs/files.md §3): the bytes of a connection's file are fetched when an agent asks for
// them — never in the pass, never on a write's path. The stream is counted as it flows, under the connection's
// bound and the service's own, the bytes are stored by their hash, the asset's sha256 is written under the
// guard of the asker's read — two asks of one asset store once — and the audit row file.fetch stands with
// identifiers alone. The next ask opens the store.

// fetchAsset is the way to the bytes of an asset of a connection that were never fetched: the connection's
// Source built from its row and its secret (sourceOf, the one read), the file fetched by its ref, spooled
// under the lesser of the two bounds and stored. A file whose size is not the one the pass read is refused
// whole — it changed at the source, and the next pass writes its facts; nothing is stored. The answer is
// the store's, by the hash: the row as this ask leaves it and the stream.
// conceptPath is the concept's path: the asset's own Path is the file's name, another thing.
func (s *Service) fetchAsset(ctx context.Context, tok *store.Token, b *store.Bundle, repo store.Store, a *store.Asset, conceptPath string) (*store.Asset, io.ReadCloser, error) {
	c, err := repo.GetConnection(ctx, *a.ConnectionID)
	if err != nil {
		return nil, nil, fmt.Errorf("the asset's connection: %w", err)
	}
	src, err := s.sourceOf(ctx, repo, c)
	if err != nil {
		return nil, nil, &policyError{reason: "the connection's source could not be built: " + err.Error(), cause: source.ErrInvalidSecret}
	}
	rc, facts, err := src.Fetch(ctx, source.Ref{Root: c.Root, ExternalID: a.ExternalID, Name: a.Name})
	if err != nil {
		return nil, nil, &policyError{reason: "the source did not answer the file: " + err.Error(), cause: err}
	}
	defer rc.Close()
	fs, err := s.assetStore()
	if err != nil {
		return nil, nil, err
	}
	file, err := spoolBounded(rc, facts.Size, mediaTypeOf(a.MediaType), min(int64(c.MaxMB)<<20, s.FileMaxBytes()))
	if err != nil {
		return nil, nil, err
	}
	defer file.close()
	if file.size != a.Size {
		return nil, nil, fmt.Errorf("%w: the file at the source is no longer the size the pass read; the next pass writes its facts", ErrVersionConflict)
	}
	if err := file.rewind(); err != nil {
		return nil, nil, err
	}
	if err := fs.Put(ctx, file.sum, file.size, file.f); err != nil {
		return nil, nil, fmt.Errorf("fetch asset: the store: %w", err)
	}
	// The guard is the row as the asker read it: no hash, pending, the source hash it read. Another ask that
	// landed first answers false, and the bytes are the store's by their hash all the same. A row set anew under
	// the ask — the file changed at the source and a write carried its new hash — answers false with its hash
	// moved: the bytes the ask fetched are not the row's, and nothing of them is served.
	landed, err := repo.AssetFetched(ctx, b, conceptPath, a.SourceHash, "", file.sum, a.Size, a.ModifiedAt,
		store.AuditRow{TokenID: tok.ID, Actor: tok.Name,
			Action: store.ActionFileFetch, Extra: map[string]any{"sha256": file.sum}})
	if err != nil {
		return nil, nil, fmt.Errorf("asset fetched: %w", err)
	}
	if !landed {
		now, err := repo.GetAsset(ctx, b, conceptPath)
		if err != nil {
			return nil, nil, fmt.Errorf("fetch asset: %w", err)
		}
		if now.SourceHash != a.SourceHash || now.Size != a.Size || !sameInstant(now.ModifiedAt, a.ModifiedAt) {
			return nil, nil, fmt.Errorf("%w: the file changed under the ask; the next ask fetches it", ErrVersionConflict)
		}
		// A relist sets the row gone under the ask with the source hash as it was: the bytes the ask fetched are no
		// row's, and nothing of them is served. The row stands for the ask where it is pending, or read under the
		// hash this ask fetched — another ask that landed first.
		fetchedFirst := now.State == store.AssetRead && now.SHA256 == file.sum
		if now.State != store.AssetPending && !fetchedFirst {
			return nil, nil, fmt.Errorf("%w: the file went away under the ask; the next ask reads the row", ErrVersionConflict)
		}
	}
	out := *a
	out.SHA256, out.State = file.sum, store.AssetRead
	stream, err := s.openStored(ctx, fs, out.SHA256, conceptPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open asset: %w", err)
	}
	return &out, stream, nil
}

// sameInstant says whether two nullable times name one instant: two nil alike, a nil and a time not.
func sameInstant(x, y *time.Time) bool {
	if x == nil || y == nil {
		return x == y
	}
	return x.Equal(*y)
}

// openStored is the file store's stream under a hash: a blob the store holds not is ErrAssetBytes, named by
// the asset's path; the store's own failure is itself.
func (s *Service) openStored(ctx context.Context, fs filestore.Store, sha256, path string) (io.ReadCloser, error) {
	rc, err := fs.Open(ctx, sha256)
	switch {
	case err == nil:
		return rc, nil
	case errors.Is(err, store.ErrNotFound):
		return nil, fmt.Errorf("%w: the store holds nothing under the hash of the asset %s", ErrAssetBytes, path)
	default:
		return nil, fmt.Errorf("open asset: the store: %w", err)
	}
}
