package service

import (
	"crypto/sha256"
	"path"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A Document's source. A Document is a concept whose text was read from a file, and the file is in the
// store by the SHA-256 its frontmatter names (okf.SourceSHAKey); the reader that made the text is named
// beside it (okf.SourceReaderKey). What says a concept is such a Document is one rule, documentSource: every
// reader of the two keys asks it.

// ConceptSource is a Document's source in the answer of its concept: the SHA-256 of the file as the
// store names it, and the name of the reader that made the text — empty where the frontmatter names
// none. The two are as the server parsed the frontmatter.
type ConceptSource struct {
	SHA256 string `json:"sha256"`
	Reader string `json:"reader"`
}

// documentSource is the one rule that says a parsed concept is a Document with a source: its type is
// Document and its frontmatter carries a well-formed x-capsa-source-sha256 — 64 lower-case hex
// characters, as a source is named by it. The sum is the source's hash, and the reader is what
// x-capsa-source-reader names. Any other concept, and a Document whose key is not a hash, names none.
func documentSource(c *okf.Concept) (ConceptSource, bool) {
	if c.Type != okf.DocumentType {
		return ConceptSource{}, false
	}
	sum, _ := c.Frontmatter[okf.SourceSHAKey].(string)
	if !validSourceHash(sum) {
		return ConceptSource{}, false
	}
	reader, _ := c.Frontmatter[okf.SourceReaderKey].(string)
	return ConceptSource{SHA256: sum, Reader: reader}, true
}

// validSourceHash says whether sum is a SHA-256 as a source is named: 64 lower-case hex characters.
func validSourceHash(sum string) bool {
	if len(sum) != sha256.Size*2 {
		return false
	}
	for _, ch := range sum {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// sourceAnswered is a stored concept's source for the answer of the concept: the rule asked of its
// file as the server parses it. A file that does not parse names none.
func sourceAnswered(c *store.Concept) *ConceptSource {
	parsed, err := okf.ParseConcept(c.Path, path.Dir(c.Path), []byte(c.Content))
	if err != nil {
		return nil
	}
	src, ok := documentSource(parsed)
	if !ok {
		return nil
	}
	return &src
}
