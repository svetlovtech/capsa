package service

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// A concept on its way into capsa is linted by the one registry: at the door of memory_store a document too long
// trips CAPSA-I019, as the lint of a directory reports it.
func TestServiceLintContentLongDocument(t *testing.T) {
	svc := New(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	body := "# A long fact\n\n" + strings.Repeat("word ", 397)
	findings := svc.LintContent("concepts/long.md", "---\ntype: Fact\ntitle: A long fact\ndescription: Long.\n---\n"+body, okf.LintOptions{})
	var long []okf.Finding
	for _, f := range findings {
		if f.Rule == "CAPSA-I019" {
			long = append(long, f)
		}
	}
	require.Len(t, long, 1, "the registry of a directory's lint answers here too")
	assert.Equal(t, "concepts/long.md", long[0].Path)
	assert.Equal(t, 6, long[0].Line)
	assert.Contains(t, long[0].Message, "401 words, over the 400")
}
