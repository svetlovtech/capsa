package capsa

import (
	"io"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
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

// The composition root attaches the Tasks plugin's extension to the registry's entry: the entry answers by
// Extension, its one rule is the Task's — the core's rule spelled again — and the table of the types' rules
// keeps the core's alone, a type named twice keeping its first rule.
func TestNewServiceAttachesTheTasksExtension(t *testing.T) {
	_, err := (&Config{}).NewService(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	ext, ok := plugin.Extension(plugin.Tasks.ID)
	require.True(t, ok, "the registry's entry carries the tasks' extension once the service is built")
	rules := ext.Rules()
	require.Len(t, rules, 1)
	require.Equal(t, okf.TaskType, rules[0].Type)
	require.Equal(t, rules, plugin.Rules(), "and through the registry's rules alone: the core's rule is not the registry's")

	table := store.TypeRules()
	require.Len(t, table, 1, "the table is one rule: the plugin's spelling never stands beside the core's")
	require.Equal(t, sdk.TypeRule{
		Type:     okf.TaskType,
		Statuses: []string{okf.TaskOpen, okf.TaskInProgress, okf.TaskDone, okf.TaskFailed, okf.TaskCancelled},
		Current:  false,
		Leased:   true,
	}, table[0])
	require.Equal(t, table[0], rules[0], "the core's and the plugin's are one value")
}
