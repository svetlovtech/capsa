package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/fetch"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// toolAttach is memory_attach's name.
const toolAttach = "memory_attach"

// attached is memory_attach's annotation: a write that loses nothing and, for the same source, changes
// nothing — and a call to the open world, since the file comes from outside.
var attached = gomcp.ToolAnnotations{
	IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(true),
}

// attachTool is memory_attach: a file by its URL or its path becomes a Document, and bytes become an asset.
// It summarises nothing: a reader reads the text, as the door of a file does.
var attachTool = &gomcp.Tool{
	Name:  "memory_attach",
	Title: "Attach a file",
	Description: "Attach a file to a bundle: by its URL (http, https) or a path under CAPSA_FILE_ROOTS as a Document, " +
		"or by content_base64 as an asset (CAPSA_FILES_DIR). Bytes stored under their SHA-256; a reader reads the text, " +
		"never a model. Example: {\"bundle\": \"ops\", \"url\": \"https://example.com/a.pdf\"}.",
	Annotations: &attached,
	InputSchema: json.RawMessage(attachSchema),
}

// attachInput is memory_attach's arguments: a bundle, one source of three — a URL, a path under the roots, or
// bytes under the path as their name — the mime type beside the bytes, and an optional title.
type attachInput struct {
	Bundle        string `json:"bundle"`
	Url           string `json:"url"`
	Path          string `json:"path"`
	ContentBase64 string `json:"content_base64"`
	MimeType      string `json:"mime_type"`
	Title         string `json:"title"`
}

// attachOutput is what memory_attach answers: the Document's path and version, the source's hash and size,
// the figures of the text and the count of the chunks — service.File, as the door of a file answers it; and,
// for bytes, the asset's row beside the same figures.
type attachOutput struct {
	Bundle string     `json:"bundle"`
	File   attachFile `json:"file"`
}

// attachFile is the `file` of a memory_attach answer: a Document's service.File — its hash and size — or an
// asset's figures with its row. The hash and the size are a Document's alone, and are nil for an asset.
type attachFile struct {
	Path    string           `json:"path"`
	Version int              `json:"version"`
	SHA256  *string          `json:"sha256,omitempty"`
	Bytes   *int64           `json:"bytes,omitempty"`
	Text    service.FileText `json:"text"`
	Chunks  int              `json:"chunks"`
	Asset   *store.Asset     `json:"asset,omitempty"`
}

// attachSource is a file as memory_attach took it: a stream the caller closes, the name the Document takes
// when no title is given, and what the source said of the bytes.
type attachSource struct {
	body        io.ReadCloser
	name        string
	contentType string
	size        int64 // the declared length, −1 when none was
}

func (s *attachSource) close() { _ = s.body.Close() }

// attach is memory_attach's handler: the write scope first, then one source of the three, then the one way
// a Document is made — service.PutFile, the door's — or the one way an asset is, service.PutAsset. The
// rights are asked before a path is resolved or an address is connected to; a refusal carries what to do
// next.
func (s *Server) attach(ctx context.Context, _ *gomcp.CallToolRequest, in attachInput) (*gomcp.CallToolResult, attachOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out attachOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	switch {
	case in.Url != "" && in.Path != "":
		return invalid(toolAttach, "url and path together: a file comes in by one of the three"), out, nil
	case in.Url != "" && in.ContentBase64 != "":
		return invalid(toolAttach, "url and content_base64 together: a file comes in by one of the three"), out, nil
	case in.Url == "" && in.Path == "" && in.ContentBase64 == "":
		return invalid(toolAttach, "neither url, path nor content_base64: a file comes in by one of the three"), out, nil
	case in.ContentBase64 != "" && in.Path == "":
		return invalid(toolAttach, "content_base64 without path: the file's name under the bundle is required"), out, nil
	}
	if in.ContentBase64 != "" {
		return s.upload(ctx, tok, &in)
	}
	src, err := s.source(ctx, &in)
	if err != nil {
		return fail(toolAttach, attachError(err)), out, nil
	}
	defer src.close()
	file, err := s.svc.PutFile(ctx, tok, in.Bundle, src.name, in.Title, src.contentType, src.size, src.body)
	if err != nil {
		return fail(toolAttach, attachError(err)), out, nil
	}
	out = attachOutput{Bundle: in.Bundle, File: attachFile{Path: file.Path, Version: file.Version, SHA256: &file.SHA256,
		Bytes: &file.Bytes, Text: file.Text, Chunks: file.Chunks}}
	return nil, out, nil
}

// upload is memory_attach with bytes: an asset, by the service's one way. The base64 is decoded on the way
// and never held whole; a length is declared to none, so the bytes are counted against the one bound as they
// flow. A body that does not decode as base64 is invalid — the schema could not refuse it — and nothing is
// stored, as on every refusal.
func (s *Server) upload(ctx context.Context, tok *store.Token, in *attachInput) (*gomcp.CallToolResult, attachOutput, error) {
	var out attachOutput
	decoded := base64.NewDecoder(base64.StdEncoding, strings.NewReader(in.ContentBase64))
	a, err := s.svc.PutAsset(ctx, tok, in.Bundle, in.Path, in.Title, in.MimeType, -1, decoded)
	if err != nil {
		if _, corrupt := errors.AsType[base64.CorruptInputError](err); corrupt {
			return invalid(toolAttach, "content_base64 is not base64: the bytes of a file, encoded in the standard alphabet"), out, nil
		}
		return fail(toolAttach, attachError(err)), out, nil
	}
	out = attachOutput{Bundle: in.Bundle, File: attachFile{Path: a.Path, Version: a.Version, Text: a.Text, Chunks: a.Chunks, Asset: &a.Asset}}
	return nil, out, nil
}

// source is the file an argument names: by its URL through the fetcher, under the addresses the
// configuration allows and the file's bound; by its path under the roots, opened by the seam — after the
// rights were asked — and asked of its size before a byte is read.
func (s *Server) source(ctx context.Context, in *attachInput) (*attachSource, error) {
	if in.Url != "" {
		res, err := fetch.Fetch(ctx, in.Url, fetch.Options{Allow: s.opts.FetchAllow, MaxBytes: s.svc.FileMaxBytes()})
		if err != nil {
			return nil, fmt.Errorf("the file by its URL: %w", err)
		}
		return &attachSource{body: res.Body, name: res.Name, contentType: res.ContentType, size: res.Declared}, nil
	}
	f, name, err := s.openFile(in.Path, s.opts.FileRoots)
	if err != nil {
		return nil, fmt.Errorf("the file by its path: %w", err)
	}
	src := &attachSource{body: f, name: name, size: -1}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("attach: ask the file of its size: %w", err)
	}
	if bound := s.svc.FileMaxBytes(); info.Size() > bound {
		_ = f.Close()
		return nil, fmt.Errorf("the file by its path: %w", &store.BlobTooLargeError{Size: info.Size(), Max: bound})
	}
	return src, nil
}

// attachError words a refusal with what to do next. A refused address and a missing root name their setting
// already, and a format no reader takes names the readers; the bound is named here.
func attachError(err error) error {
	if _, over := errors.AsType[*store.BlobTooLargeError](err); over {
		return fmt.Errorf("%w; CAPSA_FILE_MAX_MB is the bound — a smaller file, or the administrator raises it", err)
	}
	return err
}
