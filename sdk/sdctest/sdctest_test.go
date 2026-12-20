package sdctest_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/sdk"
	"github.com/svetlovtech/capsa/sdk/sdctest"
)

// The suite is green on its own fake: a plugin written as the contract asks conforms.
func TestConform(t *testing.T) {
	sdctest.Conform(t, &sdctest.Extension{})
}

// The fake extension writes through the Host it was handed, as a plugin does.
func TestTheFakeExtensionWritesThroughTheHandedHost(t *testing.T) {
	ext := &sdctest.Extension{}
	h := sdctest.NewHost(ext.Rules())
	ext.UseHost(h)
	res, err := ext.Create(t.Context(), sdk.Caller{ID: "tok", Name: "tok", Scopes: []string{"write"}}, sdctest.Bundles()[0], "probe/a", "a body")
	require.NoError(t, err)
	require.True(t, res.Created)
	rows := h.Rows()
	require.Len(t, rows, 1)
	require.Equal(t, "probe.create", rows[0].Action)
	require.Equal(t, "tok", rows[0].TokenID)
}

// A caller under read alone writes nothing through the fake, as through the service: the write is refused
// before anything changes — no concept, no row — and the next write under the write scope creates.
func TestTheFakeRefusesAReadOnlyCallerSWrite(t *testing.T) {
	ext := &sdctest.Extension{}
	h := sdctest.NewHost(ext.Rules())
	ext.UseHost(h)
	b := sdctest.Bundles()[0]
	reader := sdk.Caller{ID: "tok", Name: "tok", Scopes: []string{"read"}}
	_, err := ext.Create(t.Context(), reader, b, "probe/a", "a body")
	require.ErrorIs(t, err, sdctest.ErrRefused)
	require.Empty(t, h.Rows(), "a refused write writes no row")

	writer := sdk.Caller{ID: "tok", Name: "tok", Scopes: []string{"read", "write"}}
	res, err := ext.Create(t.Context(), writer, b, "probe/a", "a body")
	require.NoError(t, err)
	require.True(t, res.Created, "the refused write stored nothing: this one creates")
	admin := sdk.Caller{ID: "tok", Name: "tok", Scopes: []string{"admin"}}
	res, err = ext.Create(t.Context(), admin, b, "probe/b", "a body")
	require.NoError(t, err, "admin writes too")
	require.True(t, res.Created)
}
