package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// oneLine carries what the request wrote — a path, an error's text — into a
// warning of the log on one line: a line break in either would forge a line.
// Every carriage return and every line feed is replaced, so "\r\n" is two
// spaces — that keeps the two strings.ReplaceAll the sanitizer's shape.
func TestOneLinePutsAValueOnOneLine(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"a path untouched", "tasks/write-a-file.md", "tasks/write-a-file.md"},
		{"a path with a line feed", "tasks/one\ntwo.md", "tasks/one two.md"},
		{"a path with a carriage return and a line feed", "tasks/one\r\ntwo.md", "tasks/one  two.md"},
		{"an empty string", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, oneLine(tt.in))
		})
	}
}
