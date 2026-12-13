package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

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

// attachTool is memory_attach: a file by its URL or its path becomes a Document. It takes no bytes and
// summarises nothing: a reader reads the text, as the door of a file does.
var attachTool = &gomcp.Tool{
	Name: "memory_attach",
	Description: "Attach a file to a bundle as a Document by its URL (http, https) or a path under CAPSA_FILE_ROOTS — exactly one. " +
		"The bytes are stored as written under their SHA-256; a reader reads the text, never a model: nothing is summarised. " +
		"Takes no bytes. Example: {\"bundle\": \"ops\", \"url\": \"https://example.com/a.pdf\"}.",
	Annotations: &attached,
	InputSchema: json.RawMessage(attachSchema),
}

// attachInput is memory_attach's arguments: a bundle, exactly one of a URL and a path, and an optional title.
type attachInput struct {
	Bundle string `json:"bundle"`
	Url    string `json:"url"`
	Path   string `json:"path"`
	Title  string `json:"title"`
}

// attachOutput is what memory_attach answers: the Document's path and version, the source's hash and size,
// the figures of the text and the count of the chunks — service.File, as the door of a file answers it.
type attachOutput struct {
	Bundle string       `json:"bundle"`
	File   service.File `json:"file"`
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

// attach is memory_attach's handler: the write scope first, then one source of the two, then the one way a
// Document is made — service.PutFile, the door's. The rights are asked before a path is resolved or an
// address is connected to; a refusal carries what to do next.
func (s *Server) attach(ctx context.Context, _ *gomcp.CallToolRequest, in attachInput) (*gomcp.CallToolResult, attachOutput, error) {
	var out attachOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	switch {
	case in.Url != "" && in.Path != "":
		return invalid(toolAttach, "url and path together: a file comes in by one of the two"), out, nil
	case in.Url == "" && in.Path == "":
		return invalid(toolAttach, "neither url nor path: a file comes in by one of the two"), out, nil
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
	out = attachOutput{Bundle: in.Bundle, File: *file}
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
