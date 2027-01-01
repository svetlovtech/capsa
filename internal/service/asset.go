package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"

	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/filetext"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// An asset's upload: a file of a bundle whose bytes go to a file store by their hash, whose text — read by a
// reader, never by a model — is a concept's body of the type Asset, and whose chunks and vectors are the
// search's as every concept's are (docs/files.md).

// SetFileDir names the directory of the file store, CAPSA_FILES_DIR: the store is opened at the first upload.
// Empty: no store is set, and an upload is refused with filestore.ErrNoStore before a byte is read.
func (s *Service) SetFileDir(dir string) { s.fileDir = dir }

// SetFileStore names the store the configuration opened — a bucket or a directory, one store an installation —
// in place of a directory opened at the first upload. Nil is no store.
func (s *Service) SetFileStore(fs filestore.Store) { s.fileStore = fs }

// ErrAssetStore wraps filestore.ErrNoStore as the service's answer of an upload with no store set.
var errAssetStore = filestore.ErrNoStore

// assetStore is the file store: the one the configuration set, else a directory opened at the first upload —
// capsa's alone, under the bound CAPSA_FILE_MAX_MB.
func (s *Service) assetStore() (filestore.Store, error) {
	if s.fileStore != nil {
		return s.fileStore, nil
	}
	if s.fileDir == "" {
		return nil, errAssetStore
	}
	fs, err := filestore.NewLocal(s.fileDir, s.FileMaxBytes())
	if err != nil {
		return nil, fmt.Errorf("the file store: %w", err)
	}
	s.fileStore = fs
	return fs, nil
}

// Asset is what an upload answers: the concept's path and version, the figures of the text, the count of the
// chunks, and the asset's row as it stands.
type Asset struct {
	Path    string      `json:"path"`
	Version int         `json:"version"`
	Text    FileText    `json:"text"`
	Chunks  int         `json:"chunks"`
	Asset   store.Asset `json:"asset"`
}

// PutAsset stores a file of a bundle as an asset: its bytes in the file store by their SHA-256, its text —
// read without a model — as a concept of the type Asset with the file's facts in its frontmatter, and the
// asset's row in the concept's own request, its audit row last. name is the file's path under the bundle and
// the concept's is it with .md in the place of its extension, as a Document's is; mediaType what the client
// says of the bytes, and the bytes decide; size the length the client declared, −1 when none was. Every
// format the readers take is taken; a picture is one chunk of an empty text; a format no reader takes is
// stored with its facts alone and no chunk — its state is read in both, and the vectors are the worker's.
// The rights are asked before a byte is read; no store set refuses the upload by name; a stream over the
// bound, or not what its hash names, is refused whole and nothing stays in the store.
func (s *Service) PutAsset(ctx context.Context, tok *store.Token, slug, name, title, mediaType string, size int64, r io.Reader) (*Asset, error) {
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	p, err := fileConceptPath(name)
	if err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := bundlePolicy(tok, b); err != nil {
		return nil, err
	}
	if err := writable(b); err != nil {
		return nil, err
	}
	fs, err := s.assetStore()
	if err != nil {
		return nil, err
	}
	src, err := spoolBounded(r, size, mediaTypeOf(mediaType), s.FileMaxBytes())
	if err != nil {
		return nil, err
	}
	defer src.close()
	if err := src.rewind(); err != nil {
		return nil, err
	}
	if err := fs.Put(ctx, src.sum, src.size, src.f); err != nil {
		return nil, fmt.Errorf("put asset: the store: %w", err)
	}
	body, text, picture, err := s.readAssetText(ctx, name, src)
	if err != nil {
		return nil, err
	}
	c := okf.WrapAsset(p, path.Dir(p), title, body, src.sum, src.mediaType, okf.AssetUpload)
	in := &store.AssetInput{Kind: store.AssetUpload, ExternalID: name, Name: path.Base(name), Path: name,
		MediaType: src.mediaType, Size: src.size, SHA256: src.sum, State: store.AssetRead}
	return s.writeAsset(ctx, tok, b, p, c, picture, in, src.sum, text)
}

// spoolBounded is spool under the one bound: a stream that declares more than the bound is refused before a
// byte, and one that flows past it is cut there and refused whole (store.ErrBlobTooLarge): nothing is stored.
func spoolBounded(r io.Reader, declared int64, mediaType string, bound int64) (*spooled, error) {
	if declared > bound {
		return nil, &store.BlobTooLargeError{Size: declared, Max: bound}
	}
	if declared >= 0 {
		return spool(r, declared, mediaType)
	}
	src, err := spool(io.LimitReader(r, bound+1), -1, mediaType)
	if err != nil {
		return nil, err
	}
	if src.size > bound {
		src.close()
		return nil, &store.BlobTooLargeError{Size: src.size, Max: bound}
	}
	return src, nil
}

// readAssetText reads a spooled file's text as an asset's: the body, the figures and the reader's name. A
// picture gives no text — the body is empty and picture says so. A format no reader takes is no error here:
// the body is empty, the reader says none took it, and the file is stored with its facts alone. A reader that
// fails, or answers past its bound, is an error and nothing is stored. A PDF with no reader set is stored as
// written, with no text, as a Document's is.
func (s *Service) readAssetText(ctx context.Context, name string, src *spooled) (body string, text FileText, picture bool, err error) {
	if err := src.rewind(); err != nil {
		return "", text, false, err
	}
	res, rerr := s.fileReader().Read(ctx, name, src.mediaType, src.f, src.size)
	switch {
	case rerr == nil && res.NoText:
		return "", FileText{Reader: res.Reader}, src.size > 0, nil
	case rerr == nil:
		return res.Body(), FileText{Characters: res.Chars, Reader: res.Reader}, false, nil
	case errors.Is(rerr, filetext.ErrNoPDFReader):
		return "", FileText{Reader: pdfNoReaderNote}, false, nil
	case errors.Is(rerr, filetext.ErrUnsupported):
		return "", FileText{Reader: "none: no reader takes " + path.Ext(name)}, false, nil
	default:
		return "", text, false, fmt.Errorf("%w: the reader of %q failed or answered past its bound: %w", ErrFileReader, path.Ext(name), rerr)
	}
}

// writeAsset is the one request of an upload: the concept with its chunks, the asset's row beside it and the
// audit row last. A picture's chunk is one, of an empty text, and is sent to no embedder here: its vector is
// a multimodal model's, not this step's. What the write meets is decided as a concept write's is, as a
// Document's file is: an unchecked write, sent again into the base's database when the base moved.
func (s *Service) writeAsset(ctx context.Context, tok *store.Token, b *store.Bundle, p string, c *okf.Concept, picture bool, in *store.AssetInput, sum string, text FileText) (*Asset, error) {
	return s.writeAssetAs(ctx, tok, b, p, c, picture, in, sum, text, store.ActionFilePut)
}

// writeAssetAs is writeAsset under a given action: an upload's file.put, or a connection's pass with asset.upsert
// (connections.go) — whose row carries no hash yet, so the detail names none.
func (s *Service) writeAssetAs(ctx context.Context, tok *store.Token, b *store.Bundle, p string, c *okf.Concept, picture bool, in *store.AssetInput, sum string, text FileText, action string) (*Asset, error) {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	o := writeOpts(nil)
	moved := false
	var stored *store.Concept
	for attempts := 0; attempts < writeAttempts; {
		attempts++
		next, row, met, err := s.decideConcept(ctx, tok, repo, b, p, c, nil, false, false)
		stored = met
		if err == nil {
			so := storeWrite(tok, &o, next, stored, bundleManifest(b))
			if picture {
				so.Chunks = []store.ChunkInput{{Text: ""}}
			}
			so.Asset = in
			if so.Audit.Extra == nil {
				so.Audit.Extra = map[string]any{}
			}
			if sum != "" {
				so.Audit.Extra["sha256"] = sum
			}
			so.Audit.Action = action
			res, werr := repo.UpsertConceptIn(ctx, row, b, tok.Name, so)
			if werr == nil {
				if _, _, err := s.written(ctx, b, row, res, picture); err != nil {
					return nil, err
				}
				a, err := repo.GetAsset(ctx, b, p)
				if err != nil {
					return nil, fmt.Errorf("put asset: %w", err)
				}
				// The row cites another hash now, or none until a fetch: the bytes it cited before go once
				// nothing cites them — after the row, which stands.
				s.releaseFiles(ctx, res.Freed, "a replaced asset")
				return &Asset{Path: p, Version: res.Version, Text: text, Chunks: len(so.Chunks), Asset: *a}, nil
			}
			if errors.Is(werr, store.ErrMoved) && !moved {
				// The base was moved while the write waited at its row: nothing landed here. Once more, there.
				current, other, merr := s.movedTo(ctx, b)
				if merr != nil {
					return nil, merr
				}
				b, repo, moved, attempts = current, other, true, 0
				continue
			}
			if !errors.Is(werr, store.ErrVersionConflict) {
				return nil, s.writeAnswer(ctx, repo, tok, stored, werr)
			}
			continue // an unchecked write that met another: read again, decide again
		}
		current, other, merr := s.askMoved(ctx, b, moved)
		if merr != nil {
			return nil, merr
		}
		if other == nil {
			return nil, err
		}
		b, repo, moved, attempts = current, other, true, 0
	}
	return nil, s.writeAnswer(ctx, repo, tok, stored, store.ErrVersionConflict)
}

// ListAssets is the listing of a base's assets — the rows beside their concepts' paths, a page at a time — for
// the admin API's alone: the token's admin scope is asked first, then the bundle under the token's restriction,
// as on every read (a foreign bundle answers as an unknown one). A read: no audit row and no write. The state
// and the connection are the query's, taken as the door checked them; a limit outside the page's bound is the
// page's own.
func (s *Service) ListAssets(ctx context.Context, tok *store.Token, slug string, q store.AssetListQuery, after store.AssetListCursor, limit int) (*store.AssetListPage, error) {
	repo, b, err := s.connectionBundle(ctx, tok, slug, false)
	if err != nil {
		return nil, err
	}
	var cursor *store.AssetListCursor
	if after.ID > 0 {
		cursor = &after
	}
	page, err := repo.ListAssets(ctx, b, q, cursor, limit)
	if err != nil {
		return nil, wrap("list assets", err)
	}
	return page, nil
}
