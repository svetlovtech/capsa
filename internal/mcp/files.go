package mcp

import (
	"context"
	"encoding/json"
	"strings"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// toolFile is memory_file's name.
const toolFile = "memory_file"

// filed is memory_file's annotation: a read that changes nothing, of the store alone.
var filed = gomcp.ToolAnnotations{IdempotentHint: true, ReadOnlyHint: true, OpenWorldHint: new(false)}

// fileTool is memory_file: the read of an asset — a file memory_attach stored with bytes, or a source's.
// It summarises nothing: the text is the reader's, as the concept's body holds it, and the bytes are a door's.
var fileTool = &gomcp.Tool{
	Name: "memory_file",
	Description: "When an upload's file is asked for by name, answer the asset: its facts, its text within the byte budget, and the way to its " +
		"bytes — an HTTP path to fetch. Reads what memory_attach stored; a concept is memory_get.",
	Annotations: &filed,
	InputSchema: json.RawMessage(fileSchema),
}

// fileInput is memory_file's arguments: the bundle, the asset's path — the concept's, as memory_attach answered
// it — and the window of a text the budget cut: offset is where the rest starts, limit its most bytes.
type fileInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// fileOutput is what memory_file answers: the asset's row of the assets, the text — the concept's body, the
// reader's, cut to the byte budget and then truncated with next_offset — and, under bytes, the way to the
// bytes themselves: the hash, the size, the mime type and the path of the HTTP door that serves them.
type fileOutput struct {
	Bundle  string      `json:"bundle"`
	Path    string      `json:"path"`
	Version int         `json:"version"`
	Asset   store.Asset `json:"asset"`
	Content string      `json:"content"`
	// Bytes is the way to the file's bytes: the door's path takes ?content=1 for them.
	Bytes fileBytes `json:"bytes"`
	// Truncated says the text continues after this window; NextOffset is where it starts, ContentBytes the
	// whole text's length.
	Truncated    bool `json:"truncated"`
	NextOffset   int  `json:"next_offset,omitempty"`
	ContentBytes int  `json:"content_bytes,omitempty"`
}

// fileBytes is the way to an asset's bytes: what they are and where an agent on the host fetches them.
type fileBytes struct {
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
	URL      string `json:"url"`
}

// file is memory_file's handler: the read scope first, then the row — a path that is not an asset answers
// the not-found of a concept — then the concept's text, its window under the byte budget. The opening of the
// concept is counted when the call is answered, as memory_get counts one.
func (s *Server) file(ctx context.Context, _ *gomcp.CallToolRequest, in fileInput) (*gomcp.CallToolResult, fileOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out fileOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	a, err := s.svc.GetAsset(ctx, tok, in.Bundle, in.Path)
	if err != nil {
		return s.notFoundFailure(ctx, toolFile, in.Bundle, in.Path, "memory_attach answers the path of a file it stored as an asset", err), out, nil
	}
	// The row's path is the file's name as it was uploaded; the concept's is the one asked, in its normal form.
	p := service.NormalizePath(in.Path)
	v, err := s.svc.GetConcept(ctx, tok, in.Bundle, p)
	if err != nil {
		return fail(toolFile, err), out, nil
	}
	// The text is the concept's body — the reader's, what the chunks are cut from — never its frontmatter:
	// the facts stand under asset, once.
	_, text, ok := okf.SplitFrontmatter(v.Content)
	if !ok {
		text = v.Content
	}
	text = strings.TrimPrefix(text, "\n")
	if in.Offset > len(text) {
		return invalid(toolFile, "offset %d is past the end of the text (%d bytes)", in.Offset, len(text)), out, nil
	}
	out = fileOutput{Bundle: in.Bundle, Path: p, Version: v.Version, Asset: *a,
		Bytes: fileBytes{SHA256: a.SHA256, Size: a.Size, MimeType: a.MediaType, URL: service.AssetURL(in.Bundle, p)}}
	// The widest the window's own fields take is counted before the text: what they leave is the text's.
	wide := out
	wide.Content, wide.Truncated, wide.NextOffset, wide.ContentBytes = "", true, 1<<30, 1<<31
	w := s.cut(text, in.Offset, in.Limit, s.opts.MaxResultBytes-jsonBytes(wide))
	out.Content, out.Truncated, out.NextOffset, out.ContentBytes = w.part, w.more, 0, 0
	if w.more {
		out.NextOffset, out.ContentBytes = w.next, w.size
	}
	s.svc.Opened(ctx, v)
	return nil, out, nil
}
