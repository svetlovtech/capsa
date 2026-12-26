package service

import (
	"context"
	"fmt"
	"io"
	"net/url"

	"github.com/svetlovtech/capsa/internal/store"
)

// An asset's read: its row of the assets and the way to its bytes (docs/files.md, §6). The bytes are never
// read into an answer whole — a door streams them from the file store, by the hash alone.

// AssetDoor is the door an agent fetches an asset's bytes by: the HTTP API's path, under the base address
// the server is reached at. The content query names the bytes; without it the door answers the row.
const AssetDoor = "/api/v1/bundles/%s/assets/%s"

// ErrAssetBytes marks an asset whose bytes the store holds not — a row with no hash yet, a source's file
// never fetched, or a blob gone from the store. It is a store.ErrNotFound: a door answers it as an unknown
// one, and names it.
var ErrAssetBytes = fmt.Errorf("%w: the asset's bytes are not in the store", store.ErrNotFound)

// AssetURL is the way to an asset's bytes: the HTTP API's path of the asset's door, the slug and the
// concept's path as a URL names them — an agent on the host fetches it with ?content=1.
func AssetURL(slug, path string) string {
	return fmt.Sprintf(AssetDoor, (&url.URL{Path: "/" + slug}).EscapedPath()[1:], (&url.URL{Path: path}).EscapedPath())
}

// GetAsset is the read of an asset: the row of the assets under a concept's path, through the token's
// restriction as on every read — a foreign bundle answers as an unknown one. A path that is not an asset
// answers store.ErrNotFound: an unknown one, one in the trash, and a concept of another type, a Task's.
func (s *Service) GetAsset(ctx context.Context, tok *store.Token, slug, path string) (*store.Asset, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	a, err := repo.GetAsset(ctx, b, NormalizePath(path))
	if err != nil {
		return nil, fmt.Errorf("get asset: %w", err)
	}
	return a, nil
}

// OpenAsset answers an asset's bytes as the file store holds them, with the row they belong to: the caller
// closes the stream. The rights are asked first, then the row; the store is opened by the hash alone —
// nothing of a request reaches a path. A row with no hash and a blob the store holds not answer
// ErrAssetBytes (store.ErrNotFound); no store set answers ErrAssetStore, as an upload's refusal does. A
// source's asset whose bytes were never fetched is fetched on this ask, and nowhere else (asset_fetch.go).
func (s *Service) OpenAsset(ctx context.Context, tok *store.Token, slug, path string) (*store.Asset, io.ReadCloser, error) {
	a, err := s.GetAsset(ctx, tok, slug, path)
	if err != nil {
		return nil, nil, err
	}
	if a.Kind == store.AssetConnection && a.State == store.AssetPending && a.SHA256 == "" && a.ConnectionID != nil {
		b, err := s.bundle(ctx, slug)
		if err != nil {
			return nil, nil, err
		}
		repo, err := s.storeOf(ctx, b)
		if err != nil {
			return nil, nil, err
		}
		return s.fetchAsset(ctx, tok, b, repo, a, NormalizePath(path))
	}
	if a.SHA256 == "" {
		return nil, nil, fmt.Errorf("%w: the asset %s has no hash yet", ErrAssetBytes, a.Path)
	}
	fs, err := s.assetStore()
	if err != nil {
		return nil, nil, err
	}
	rc, err := s.openStored(ctx, fs, a.SHA256, a.Path)
	if err != nil {
		return nil, nil, fmt.Errorf("open asset: %w", err)
	}
	return a, rc, nil
}
