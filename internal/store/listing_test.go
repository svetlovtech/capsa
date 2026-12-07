package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// A listing of a whole label answers maxListing nodes and refuses the row
// past the bound: the limit it sends is the bound's, and nothing is cut.
func TestBoundedListingRefusesPastTheBound(t *testing.T) {
	tests := []struct {
		name string
		rows int
		pass bool
	}{
		{"no row", 0, true},
		{"one row under the bound", maxListing - 1, true},
		{"the bound itself", maxListing, true},
		{"one row past the bound", maxListing + 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := make([]Row, tt.rows)
			got, err := bounded("list tokens", helixdb.LabelToken, rows)
			if tt.pass {
				require.NoError(t, err)
				assert.Len(t, got, tt.rows, "every row is answered")
				return
			}
			require.ErrorIs(t, err, ErrListingBounded)
			assert.ErrorContains(t, err, "list tokens: more than 10000 Token nodes", "the error names the listing, the label and the bound")
			assert.Nil(t, got, "a row past the bound answers nothing, never a cut page")
		})
	}
	require.Equal(t, maxListing+1, listingLimit, "the listing asks the engine for one row more than it answers")
}
