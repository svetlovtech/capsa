package filetext

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"  // a GIF's header
	_ "image/jpeg" // a JPEG's header
	_ "image/png"  // a PNG's header

	_ "golang.org/x/image/webp" // a WebP's header
)

// readText reads TXT and Markdown as they are: no byte is changed.
func readText(_ context.Context, _ *Reader, src *source) (*draft, error) {
	return &draft{reader: "txt", text: string(src.data)}, nil
}

// readImage reads a picture's header: the format, the width and the height. No
// text is read — a picture is stored as it is, and its text is the operator's.
func readImage(_ context.Context, _ *Reader, src *source) (*draft, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(src.data))
	if err != nil {
		return nil, fmt.Errorf("the picture's header cannot be read: %w", err)
	}
	return &draft{reader: "image", facts: Facts{Width: cfg.Width, Height: cfg.Height}}, nil
}
