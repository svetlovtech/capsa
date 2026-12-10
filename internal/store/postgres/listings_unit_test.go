package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The end of a listing's range: the first text above every text that starts with the prefix, in byte order, and a
// valid text itself. Every key of the prefix sorts before it and no other path of the bundle does.
func TestKeyAfterPrefixIsTheFirstTextAboveThePrefix(t *testing.T) {
	for prefix, want := range map[string]string{
		"kb/a":                 "kb/b",
		"kb/a/b":               "kb/a/c",
		"kb/\u00e9":            "kb/\u00ea",
		"kb/\x7f":              "kb/\u0080", // the byte 0x7f raised is the code point U+0080, in two bytes
		"kb/z\U0010ffff":       "kb/{",      // the last code point cannot be raised: the rune before it is
		"\U0010ffff\U0010ffff": "",
		"":                     "",
	} {
		c, w := prefix, want
		t.Run(c, func(t *testing.T) {
			got := keyAfterPrefix(c)
			assert.Equal(t, w, got)
			if got != "" {
				assert.Greater(t, got, c, "the end is above the prefix itself")
				assert.Less(t, c+"zzzz", got, "and above every key under the prefix")
			}
		})
	}
	assert.Equal(t, bundleEnd("kb"), keyAfterPrefix("kb/"), "a bundle's whole range is the range of no prefix")
}
