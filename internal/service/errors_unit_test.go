package service

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/store"
)

// The names the doors ask are the store's own values. A wrap of the service's is not found on a path
// that answers the store's error as it is; a copy with the store's text is a second value errors.Is
// does not join — and two errors of one text are deep-equal, so the pointer is asked as well.
func TestTheErrorsTheDoorsAskAreTheStoresValues(t *testing.T) {
	cases := []struct {
		name string
		ours error
		held error
	}{
		{"ErrNotFound", ErrNotFound, store.ErrNotFound},
		{"ErrExists", ErrExists, store.ErrExists},
		{"ErrVersionConflict", ErrVersionConflict, store.ErrVersionConflict},
		{"ErrLeaseHeld", ErrLeaseHeld, store.ErrLeaseHeld},
		{"ErrBlobTooLarge", ErrBlobTooLarge, store.ErrBlobTooLarge},
		{"ErrBlobHash", ErrBlobHash, store.ErrBlobHash},
		{"ErrBlobInvalid", ErrBlobInvalid, store.ErrBlobInvalid},
		{"ErrInvalidConnection", ErrInvalidConnection, store.ErrInvalidConnection},
		{"ErrLoginTaken", ErrLoginTaken, store.ErrLoginTaken},
		{"ErrLastAdmin", ErrLastAdmin, store.ErrLastAdmin},
		{"ErrUserNoBundle", ErrUserNoBundle, store.ErrUserNoBundle},
		{"ErrUserDisabled", ErrUserDisabled, store.ErrUserDisabled},
		{"ErrAnalyzeDenied", ErrAnalyzeDenied, store.ErrAnalyzeDenied},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Same(t, c.held, c.ours)
			require.Equal(t, reflect.ValueOf(c.held).Pointer(), reflect.ValueOf(c.ours).Pointer())
			require.ErrorIs(t, c.ours, c.held)
		})
	}
}
