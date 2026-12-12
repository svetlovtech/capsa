package filetext

import (
	"archive/zip"
	"bytes"
	"path"
	"slices"
	"strings"
)

// mark is what a binary format writes at the head of its file.
type mark struct {
	format string
	bytes  string
}

// marks are the formats the first eight bytes name: those taken, and those
// refused by name. A mark is here only when no text begins with it.
var marks = []mark{
	{"pdf", "%PDF-"},
	{"zip", "PK\x03\x04"},
	{"zip", "PK\x05\x06"},
	{"zip", "PK\x07\x08"},
	{"png", "\x89PNG\r\n\x1a\n"},
	{"jpeg", "\xff\xd8\xff"},
	{"gif", "GIF87a"},
	{"gif", "GIF89a"},
	{"7z", "7z\xbc\xaf\x27\x1c"},
	{"rar", "Rar!\x1a\x07"},
	{"ole2", "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"},
	{"gzip", "\x1f\x8b"},
	{"tiff", "II*\x00"},
	{"tiff", "MM\x00*"},
	{"utf-16", "\xff\xfe"},
	{"utf-16", "\xfe\xff"},
}

// sniff names a document's format from its first eight bytes, and — when the
// bytes are a text's — from the media type and the name, which say whether the
// text is HTML. A document of no known mark whose head holds a byte no text
// holds is "binary".
func sniff(name, mediaType string, data []byte) string {
	head := data
	if len(head) > 8 {
		head = head[:8]
	}
	if webp(data) {
		return "webp"
	}
	switch {
	case bmp(head):
		return "bmp"
	case bzip2(head):
		return "bzip2"
	}
	for _, m := range marks {
		if bytes.HasPrefix(head, []byte(m.bytes)) {
			if m.format == "zip" {
				return zipKind(data)
			}
			return m.format
		}
	}
	for _, b := range head {
		if b < 0x20 && !strings.ContainsRune("\t\n\r\f", rune(b)) {
			return "binary"
		}
	}
	if isHTML(name, mediaType) {
		return "html"
	}
	return "txt"
}

// zipKind names a zip archive by the part that opens it: word/document.xml a
// DOCX, xl/workbook.xml an XLSX; any other archive is "zip", which no reader
// takes. Only the archive's directory is read for it.
func zipKind(data []byte) string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "zip"
	}
	if slices.ContainsFunc(zr.File, func(f *zip.File) bool { return f.Name == "word/document.xml" }) {
		return "docx"
	}
	if slices.ContainsFunc(zr.File, func(f *zip.File) bool { return f.Name == "xl/workbook.xml" }) {
		return "xlsx"
	}
	return "zip"
}

// webp reports a WebP file's head: a RIFF container whose form, at its eighth byte, is WEBP.
func webp(data []byte) bool {
	return len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.HasPrefix(data[8:12], []byte("WEBP"))
}

// bmp reports a bitmap file's head: "BM", a size, and two bytes that are always zero.
func bmp(head []byte) bool {
	if !bytes.HasPrefix(head, []byte("BM")) || len(head) < 8 {
		return false
	}
	return head[6] == 0 && head[7] == 0
}

// bzip2 reports a bzip2 file's head: "BZh", a level from 1 to 9, and the start of a block's pi.
func bzip2(head []byte) bool {
	if !bytes.HasPrefix(head, []byte("BZh")) || len(head) < 8 {
		return false
	}
	return head[3] >= '1' && head[3] <= '9' && bytes.HasPrefix(head[4:], []byte("\x31\x41\x59\x26"))
}

// isHTML reports whether the media type or the name says the text is HTML.
func isHTML(name, mediaType string) bool {
	if kindOf(mediaType) == "html" {
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".xhtml":
		return true
	}
	return false
}

// kindOf names the format a media type names, as sniff names one; "" when it
// names none, and "text" for a text of no kind in particular.
func kindOf(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(strings.SplitN(mediaType, ";", 2)[0])) {
	case "application/pdf":
		return "pdf"
	case "application/zip":
		return "zip"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "docx"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "xlsx"
	case "text/html", "application/xhtml+xml":
		return "html"
	case "text/plain", "text/markdown", "text/x-markdown", "text/csv", "text/tab-separated-values", "text/xml":
		return "text"
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpeg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	}
	return ""
}
