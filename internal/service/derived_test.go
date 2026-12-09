package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// derivedFromOf reads what a concept's file cites: the import hands it to the store beside the file.
func TestDerivedFromOf(t *testing.T) {
	for _, tc := range []struct {
		fm   map[string]any
		want []int64
	}{
		{map[string]any{}, nil},
		{map[string]any{DerivedFromKey: []any{7, 3, 7}}, []int64{7, 3}},
		{map[string]any{DerivedFromKey: 7}, []int64{7}},
		{map[string]any{DerivedFromKey: "7"}, []int64{7}},
		{map[string]any{DerivedFromKey: []any{"anne", -1, 0, 2.0}}, []int64{2}},
	} {
		assert.Equal(t, tc.want, derivedFromOf(tc.fm))
	}
}
