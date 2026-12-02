package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// writeBundle writes through an os.Root and generates the index: the
// metadata as frontmatter, the title (or the slug) as the heading, the
// concepts in path order. What cannot be written is an error naming the step.
func TestWriteBundle(t *testing.T) {
	withMetadata := &store.Bundle{Slug: "kb", Title: "KB", Description: "The knowledge base", OKFVersion: "0.3"}
	rows := []store.ConceptContent{
		{ID: 1, Path: "services/chat", Content: "---\ntype: Service\n---\nchat\n"},
		{ID: 2, Path: "a", Content: "---\ntype: Note\n---\na\n"},
	}
	dir := filepath.Join(t.TempDir(), "out")
	require.NoError(t, writeBundle(dir, withMetadata, rows))

	raw, err := os.ReadFile(filepath.Join(dir, "services", "chat.md"))
	require.NoError(t, err)
	assert.Equal(t, rows[0].Content, string(raw), "each concept exactly as stored")
	info, err := os.Stat(filepath.Join(dir, "services", "chat.md"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "export is plaintext: files private to the owner")

	index, err := os.ReadFile(filepath.Join(dir, "index.md"))
	require.NoError(t, err)
	assert.Equal(t, `---
okf_version: "0.3"
title: "KB"
description: "The knowledge base"
---

# KB

- [a](a.md)
- [services/chat](services/chat.md)
`, string(index), "the metadata as frontmatter, then the concepts in path order")

	// No metadata: no frontmatter, and the slug is the title.
	plain := filepath.Join(t.TempDir(), "plain")
	require.NoError(t, writeBundle(plain, &store.Bundle{Slug: "plain"}, nil))
	index, err = os.ReadFile(filepath.Join(plain, "index.md"))
	require.NoError(t, err)
	assert.Equal(t, "# plain\n\n", string(index))

	// A file where the bundle directory should go.
	inTheWay := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(inTheWay, []byte("x"), 0o600))
	err = writeBundle(inTheWay, withMetadata, rows)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create bundle directory:")

	// A directory where a concept file should go.
	blocked := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, "a.md"), 0o755))
	err = writeBundle(blocked, withMetadata, rows)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "write a:")

	// The index itself cannot be written when a directory holds its name.
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, "index.md"), 0o755))
	err = writeBundle(blocked, withMetadata, rows[:1])
	require.Error(t, err)
	assert.Contains(t, err.Error(), "write index.md:")
}
