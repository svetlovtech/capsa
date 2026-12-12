package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The one grammar of a slug, as every door reads it through ValidSlug: what a row may keep.
func TestValidSlug(t *testing.T) {
	cases := []struct {
		slug string
		want bool
	}{
		{"a", true},
		{"capsa", true},
		{"run-books_2", true},
		{strings.Repeat("a", 100), true},
		{"", false},
		{strings.Repeat("a", 101), false},
		{"Run-Books", false},
		{"run books", false},
		{"run/books", false},
		{"run?books", false},
		{"books ", false},
		{"drafts's", false},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, ValidSlug(c.slug), "ValidSlug(%q)", c.slug)
	}
}
