package okf

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preparedShape is a tiny bundle in the shape scripts/public_benchmark.py prepare writes of a public
// benchmark set: three made-up documents, each one concept of type Document, under the root index.md that
// declares the bundle's version and lists them.
const preparedShape = "../testdata/beir-shape/corpus"

// TestAPreparedPublicCorpusIsABundleOfDocuments: what the writer makes parses as a concept of type Document
// with its title and its description, the root index.md declares the version, and nothing is an error.
func TestAPreparedPublicCorpusIsABundleOfDocuments(t *testing.T) {
	b, err := ScanBundle(preparedShape)
	require.NoError(t, err)
	assert.Equal(t, KnownVersion, b.Version)
	assert.Equal(t, "SciFact", b.Title)
	assert.Empty(t, b.NonConcepts, "every document is a concept: an import wraps none")
	want := map[string][2]string{
		"doc-amber-1":  {"Amber preserves a wing for forty million years", "A wing inside a Baltic amber piece keeps its veins and its colour. The piece was cut in"},
		"doc-basalt-2": {"Basalt under a wet `climate`: what the [core] shows", "A core of basalt holds less water than a core of"},
		"doc-cinder-3": {"", "Cinder from a charcoal kiln carries no seed: nine samples, none that grew."},
	}
	require.Len(t, b.Concepts, len(want))
	for _, c := range b.Concepts {
		assert.Equal(t, DocumentType, c.Type, c.ID)
		assert.Equal(t, want[c.ID][0], c.Title, c.ID)
		assert.Equal(t, want[c.ID][1], c.Description, c.ID)
		assert.True(t, c.IsCurrent(), c.ID)
	}
	assert.Contains(t, b.Concepts[0].Content, "\n---\n\n# Amber preserves a wing for forty million years\n\nA wing")
	assert.Contains(t, b.Concepts[2].Content, "\n---\n\nCinder from a charcoal kiln", "no title: no heading")

	report, err := LintBundle(b, LintOptions{})
	require.NoError(t, err)
	assert.Equal(t, 0, report.Errors)
	assert.Equal(t, 0, report.Warnings)
	for _, f := range report.Findings {
		assert.Equal(t, SeverityInfo, f.Severity, f.Rule)
		assert.NotEqual(t, "index.md", f.Path, "the index lists every concept: its rules find nothing")
	}
}
