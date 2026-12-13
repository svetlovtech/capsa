package filetext

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtensionsNameEveryFormatOfTheReaders(t *testing.T) {
	exts := Extensions()
	for _, e := range readers {
		names, named := diskNames[e.format]
		require.True(t, named, "format %q of the readers has no name on a disk", e.format)
		for _, name := range names {
			assert.Contains(t, exts, name)
		}
	}
	assert.Len(t, exts, len(slices.Compact(slices.Sorted(slices.Values(exts))))) // each once
	for _, ext := range exts {
		assert.Equal(t, ext, stringLower(ext), "an extension is named in lower case")
		assert.NotContains(t, ext, ".", "an extension is named without its dot")
	}
}

func stringLower(s string) string {
	out := []byte(s)
	for i, b := range out {
		if 'A' <= b && b <= 'Z' {
			out[i] = b + 'a' - 'A'
		}
	}
	return string(out)
}

func TestExtensionOfNamesTheFormatByTheBytes(t *testing.T) {
	docx, xlsx := zipOf(t, "word/document.xml", "<document/>"), zipOf(t, "xl/workbook.xml", "<workbook/>")
	tests := []struct {
		name string
		data []byte
		ext  string
	}{
		{"a PDF", []byte("%PDF-1.7\n1 0 obj\n"), "pdf"},
		{"a PNG", []byte("\x89PNG\r\n\x1a\n\x00\x00"), "png"},
		{"a JPEG", []byte("\xff\xd8\xff\xe0\x00\x10"), "jpg"},
		{"a GIF", []byte("GIF89a\x01\x00"), "gif"},
		{"a WebP", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "webp"},
		{"a DOCX", docx, "docx"},
		{"an XLSX", xlsx, "xlsx"},
		{"an HTML text", []byte("<!DOCTYPE html>\n<html><body>Hi</body></html>\n"), "html"},
		{"a plain text", []byte("Just a note, in plain text.\n"), "txt"},
		{"an empty file", nil, "txt"},
		{"a zip archive that is neither", zipOf(t, "README.txt", "not a document"), "bin"},
		{"a binary of no known mark", []byte{0, 1, 2, 3, 4, 5, 6, 7}, "bin"},
		{"a TIFF", []byte("II*\x00\x10\x00\x00\x00"), "bin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.ext, ExtensionOf(tt.data))
		})
	}
}
