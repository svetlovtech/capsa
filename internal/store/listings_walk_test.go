package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A page whose row of the bundle carries no path ends a listing's walk by an error: the cursor
// cannot move past the row, and asking for the page again would never end. A unit test: the walk's
// step alone, over rows decoded here — no server.
func TestAWalkEndsByAnErrorOnAPageThatCarriesNoPath(t *testing.T) {
	of := func(*Row) (string, error) { return "kept", nil }
	w := listingWalk[string]{
		l:         bundleListing[string]{page: func() *Page { return &Page{} }, size: 10, of: of},
		prefixKey: "kb/",
	}

	rows, err := Rows([]byte(`[{"key":"kb/a","path":"a"},{"key":"kb/b"},{"key":"kb/c","path":"c"}]`))
	require.NoError(t, err)
	done, added, err := w.take(rows)
	assert.False(t, done)
	assert.Equal(t, 1, added, "the rows before it are kept")
	require.ErrorIs(t, err, ErrListingNoPath)

	// A row outside the bundle ends the walk, with or without a path.
	rows, err = Rows([]byte(`[{"key":"kb/a","path":"a"},{"key":"zz/b"}]`))
	require.NoError(t, err)
	done, added, err = w.take(rows)
	require.NoError(t, err)
	assert.True(t, done, "the walk left the bundle")
	assert.Equal(t, 1, added)
}
