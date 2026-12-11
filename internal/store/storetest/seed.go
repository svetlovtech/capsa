package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// seedBundle makes a bundle through the store and writes no audit row: a
// test counts the rows of what it tests.
func seedBundle(t *testing.T, r store.Store, slug string) *store.Bundle {
	t.Helper()
	b, err := r.UpsertBundle(t.Context(), slug, slug, "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	return b
}

// isUUID says whether s is a uuid in the lower-case, hyphenated form every
// API hands out.
func isUUID(s string) bool {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// conceptSpec is a concept as the tests seed one. A missing status is stable; a version is as many writes.
type conceptSpec struct {
	path, typ, status    string
	title, description   string
	content, frontmatter string
	tags, linkPaths      []string
	version              int64
	trustTier            string
}

// seedFull stores a concept through the write — with what a listing or a search filters by, its file — and
// gives its id. The writes before the last store a content of their own, so the version is the spec's. An empty
// frontmatter is absent, as a write leaves it.
func seedFull(t *testing.T, r store.Store, b *store.Bundle, s *conceptSpec) int64 {
	t.Helper()
	if s.version == 0 {
		s.version = 1
	}
	if s.status == "" {
		s.status = okf.StatusStable
	}
	links := make([]store.LinkInput, 0, len(s.linkPaths))
	for _, p := range s.linkPaths {
		links = append(links, store.LinkInput{Kind: "link", Path: p})
	}
	var id int64
	for v := int64(1); v <= s.version; v++ {
		content := s.content
		if v < s.version {
			content = fmt.Sprintf("%s\nthe body of version %d", s.content, v)
		}
		sum := sha256.Sum256([]byte(content))
		c := &store.Concept{BundleID: b.ID, Path: s.path, Type: s.typ, Status: s.status, Title: s.title,
			Description: s.description, Tags: s.tags, TrustTier: s.trustTier,
			Body: content, Content: content, ContentHash: hex.EncodeToString(sum[:])}
		if s.frontmatter != "" {
			c.Frontmatter = []byte(s.frontmatter)
		}
		var in []store.LinkInput // nil: no links named is no change of them
		if len(links) > 0 {
			in = links
		}
		res, err := r.UpsertConceptIn(t.Context(), c, b, "seeder", store.WriteOptions{Links: in})
		require.NoError(t, err)
		id = res.ID
	}
	return id
}

// seedMany stores n plain concepts of the bundle — notes, drafts — through the write, each named by pathOf.
func seedMany(t *testing.T, r store.Store, b *store.Bundle, n int, pathOf func(i int) string) {
	t.Helper()
	for i := range n {
		path := pathOf(i)
		seedFull(t, r, b, &conceptSpec{path: path, typ: typeNote, status: okf.StatusDraft, title: path, content: path})
	}
}
