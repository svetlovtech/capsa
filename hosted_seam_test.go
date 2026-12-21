package capsa

import (
	"io"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/sdk"
)

// hostedProbe is a plugin that takes its Host after its construction (sdk.Hosted).
type hostedProbe struct {
	host  sdk.Host
	hands atomic.Int32
}

func (*hostedProbe) Rules() []sdk.TypeRule { return nil }

func (p *hostedProbe) UseHost(h sdk.Host) {
	p.host = h
	p.hands.Add(1)
}

// The composition root hands the service to every registered extension that takes its Host after its construction:
// once, and before the first request. A plugin built with its Host, or one that carries no extension, is handed
// nothing.
func TestTheCompositionRootHandsTheHostToARegisteredExtension(t *testing.T) {
	probe := &hostedProbe{}
	require.NoError(t, plugin.Register(plugin.Info{ID: "probe", Title: "Probe", Section: "/"}, probe))
	t.Cleanup(func() { plugin.Unregister("probe") })

	svc, err := (&Config{}).NewService(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	require.EqualValues(t, 1, probe.hands.Load(), "handed once")
	require.Equal(t, sdk.Host(svc), probe.host, "and it is the service")
}
