package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A task held by another token is named by the task and the holder alone: the scope's own sentence is
// not said to a person who is reading the bundle. To a transport it stays the refusal it was.
func TestATaskHeldByAnotherTokenIsNamedWithoutTheScope(t *testing.T) {
	err := heldByAnother("tasks/pack", "packer")
	require.Error(t, err)
	assert.Equal(t, "tasks/pack is held by another token (packer)", err.Error())
	assert.ErrorIs(t, err, ErrForbidden)
	assert.NotErrorIs(t, err, store.ErrLeaseHeld)
	assert.NotErrorIs(t, err, ErrLeaseExpired)
}
