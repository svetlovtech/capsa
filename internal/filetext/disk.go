package filetext

import (
	"net/http"
	"slices"
)

// What a file of a taken format is named on a disk. The readers' table names formats; a folder holds
// files, and an extension is how a person's tool names one. The two tables are held together by a test:
// a format added to readers gets its names here.

// diskNames are, for each format the readers take, the extensions a file of it carries on a disk —
// without the dot, in lower case. The first is the one a source takes when it is written under a name of
// its own (ExtensionOf).
var diskNames = map[string][]string{
	"txt":  {"txt"},
	"html": {"html", "htm", "xhtml"},
	"docx": {"docx"},
	"xlsx": {"xlsx"},
	"pdf":  {"pdf"},
	"png":  {"png"},
	"jpeg": {"jpg", "jpeg"},
	"gif":  {"gif"},
	"webp": {"webp"},
}

// Extensions names the extensions of the formats the readers take, as a file on a disk carries them:
// each once, without the dot, in lower case, in the table's order. A folder's walk asks this for what
// it takes and keeps no list of its own.
func Extensions() []string {
	out := make([]string, 0, len(readers))
	for _, e := range readers {
		out = append(out, diskNames[e.format]...)
	}
	return out
}

// ExtensionOf names the extension of a document's format as its bytes say it: pdf, png, jpg, gif, webp,
// docx, xlsx, html or txt — "bin" for a format the name has no extension for. The bytes decide and no
// client's type is asked: a text is HTML or plain by what it opens with, as the type read from the bytes
// says. It is what a source is named by when it is written under a name of its own.
func ExtensionOf(data []byte) string {
	format := sniff("", http.DetectContentType(data), data)
	if i := slices.IndexFunc(readers, func(e readerEntry) bool { return e.format == format }); i >= 0 {
		return diskNames[format][0]
	}
	return "bin"
}
