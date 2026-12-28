package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
)

// The plugins' state as one process holds it. Two sources say whether a plugin is on — CAPSA_PLUGINS and the
// table of the console's rows — and plugin.Resolve is the one rule over them (docs/plugins.md). The service loads
// the table at the first ask, never in a constructor, and holds the answer in one pointer: a request reads no
// table for it, the worker asks again once a tick (ReloadPlugins), and a write of this process moves the held set
// itself. A failed load answers the defaults, is said once in a warn line, and is asked again after a minute.

// ErrUnknownPlugin marks a write that names an id no plugin has. Nothing is written.
var ErrUnknownPlugin = errors.New("capsa: unknown plugin")

// ErrPluginFixed marks a write refused because CAPSA_PLUGINS names the plugins of the installation: the
// configuration is the whole truth, and the console cannot change it.
var ErrPluginFixed = errors.New("capsa: the plugins are named by CAPSA_PLUGINS; change them there")

// pluginRetry is how long a failed load stands before the table is asked again.
const pluginRetry = time.Minute

// pluginLoadTimeout is the span of the load's one read, whatever context the caller brought: a pool holds four
// connections a database, and a read that hangs instead of failing would hold one of them — and its caller, the
// API's gates and the hook among them — for good. A read that runs out of the span is a failed read: the defaults
// answer, one warn line says it and the table is asked again after pluginRetry. A variable for the tests, which
// shorten it; TestPluginLoadTimeoutIsFiveSeconds holds its value.
var pluginLoadTimeout = 5 * time.Second

// pluginSet is what is held: the ids that are on, the console's rows as they were read, whether the
// configuration fixed the answer, when it was loaded, and whether the table was read at all — false is the
// defaults after a failure.
type pluginSet struct {
	on     map[string]bool
	rows   map[string]store.PluginState
	fixed  bool
	loaded time.Time
	read   bool
}

// clone is the set as it stands, apart: a write changes its own copy and stores that.
func (p *pluginSet) clone() *pluginSet {
	return &pluginSet{on: maps.Clone(p.on), rows: maps.Clone(p.rows), fixed: p.fixed, loaded: p.loaded, read: p.read}
}

// PluginStatus is one plugin as the console and the API see it: the registry's entry, whether the plugin is on
// now, and — when the console set it — when and by whose hand. ChangedAt is null when the console never set it.
type PluginStatus struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Summary   string     `json:"summary"`
	Default   bool       `json:"default"`
	Enabled   bool       `json:"enabled"`
	Fixed     bool       `json:"fixed"`
	ChangedAt *time.Time `json:"changed_at"`
	ChangedBy string     `json:"changed_by"`
	Group     string     `json:"group"`
	Section   string     `json:"section"`
}

// status is the registry's entry as it stands in the held set.
func (p *pluginSet) status(info *plugin.Info) PluginStatus {
	s := PluginStatus{ID: info.ID, Title: info.Title, Summary: info.Summary, Default: info.Default,
		Enabled: p.on[info.ID], Fixed: p.fixed, Group: info.Group, Section: info.Section}
	if row, ok := p.rows[info.ID]; ok {
		at := row.ChangedAt
		s.ChangedAt, s.ChangedBy = &at, row.ChangedBy
	}
	return s
}

// heldPlugins answers the held set: the one that stands when it was read, or the one a load makes now — the first
// ask, and a failed one a minute after. The error is of the load; the set answered is the defaults then.
func (s *Service) heldPlugins(ctx context.Context) (*pluginSet, error) {
	if held := s.pluginSet.Load(); held != nil && (held.read || s.now().Sub(held.loaded) < pluginRetry) {
		return held, nil
	}
	return s.loadPlugins(ctx)
}

// loadPlugins reads the table once and holds the answer. With CAPSA_PLUGINS set the configuration alone says what
// is on, and a row that cannot be read changes nothing of it; unset, a failed read leaves every plugin in its
// default and is said in one line of identifiers.
func (s *Service) loadPlugins(ctx context.Context) (*pluginSet, error) {
	held := &pluginSet{on: map[string]bool{}, rows: map[string]store.PluginState{}, fixed: s.cfg.Plugins != nil, loaded: s.now()}
	rows, err := s.readPluginRows(ctx)
	if err == nil {
		for _, row := range rows {
			held.rows[row.ID] = row
		}
		held.read = true
	}
	held.on, _ = plugin.Resolve(s.cfg.Plugins, held.enabledOf())
	s.pluginSet.Store(held)
	if err != nil {
		s.logger.Warn("capsa: the plugins' rows are not read; every plugin stands in its default",
			"error", err, "retry", pluginRetry.String())
	}
	return held, err
}

// readPluginRows is the one place the store is asked for the plugin rows, under a span of the load's own — never
// longer than the caller's context, and ended where that one has no end. The read's error is the load's: the
// store's under the load's one wrap — the context's own when the span ran out, which errors.Is knows there.
func (s *Service) readPluginRows(ctx context.Context) ([]store.PluginState, error) {
	ctx, cancel := context.WithTimeout(ctx, pluginLoadTimeout)
	defer cancel()
	rows, err := s.repo.PluginStates(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the plugins' rows: %w", err)
	}
	return rows, nil
}

// enabledOf is the console's word as Resolve reads it: a plugin's row by its id.
func (p *pluginSet) enabledOf() map[string]bool {
	stored := make(map[string]bool, len(p.rows))
	for id, row := range p.rows {
		stored[id] = row.Enabled
	}
	return stored
}

// PluginOn says whether the plugin of an id is on; false for an id no plugin has.
func (s *Service) PluginOn(id string) bool {
	if _, ok := plugin.Lookup(id); !ok {
		return false
	}
	held, _ := s.heldPlugins(context.Background())
	return held.on[id]
}

// PluginOfGroup answers the plugin that owns a tool group; false for a group no plugin owns.
func (s *Service) PluginOfGroup(group string) (plugin.Info, bool) {
	return plugin.OfGroup(group)
}

// GroupOn says whether a tool group is on: false if and only if a plugin owns it and is off. A group no plugin
// owns — memory, lint, literal, core — and the empty group are always on.
func (s *Service) GroupOn(group string) bool {
	owner, ok := plugin.OfGroup(group)
	if !ok {
		return true
	}
	return s.PluginOn(owner.ID)
}

// Plugins answers every plugin's status, in the registry's order.
func (s *Service) Plugins(ctx context.Context) ([]PluginStatus, error) {
	held, err := s.heldPlugins(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PluginStatus, 0, len(plugin.All))
	for i := range plugin.All {
		out = append(out, held.status(&plugin.All[i].Info))
	}
	return out, nil
}

// SetPlugin turns a plugin by the console's hand and answers its status. An id no plugin has is ErrUnknownPlugin;
// a configuration that names the plugins is ErrPluginFixed. A write that changes nothing writes no row; one that
// writes moves the held set when its transaction has committed.
func (s *Service) SetPlugin(ctx context.Context, actor, id string, on bool) (PluginStatus, error) {
	info, ok := plugin.Lookup(id)
	if !ok {
		return PluginStatus{}, ErrUnknownPlugin
	}
	held, err := s.heldPlugins(ctx)
	if err != nil && !held.fixed {
		return PluginStatus{}, err
	}
	if held.fixed {
		return PluginStatus{}, ErrPluginFixed
	}
	if held.on[id] == on {
		return held.status(&info), nil
	}
	row := store.PluginState{ID: id, Enabled: on, ChangedAt: s.now().UTC(), ChangedBy: actor}
	action := store.ActionPluginDisable
	if on {
		action = store.ActionPluginEnable
	}
	audit := store.AuditRow{Actor: actor, Action: action, Extra: map[string]any{"plugin": id, "enabled": on}}
	if err := s.repo.SetPluginState(ctx, row, audit); err != nil {
		return PluginStatus{}, fmt.Errorf("write the plugin %s: %w", id, err)
	}
	// The row stands: the held set is moved under it, from whatever a reload put there meanwhile.
	if current := s.pluginSet.Load(); current != nil && current != held {
		held = current.clone()
	} else {
		held = held.clone()
	}
	held.on[id], held.rows[id] = on, row
	s.pluginSet.Store(held)
	return held.status(&info), nil
}

// ReloadPlugins reads the table again: another process's word. The error is of the read; the set answered then is
// the defaults.
func (s *Service) ReloadPlugins(ctx context.Context) error {
	_, err := s.loadPlugins(ctx)
	return err
}
