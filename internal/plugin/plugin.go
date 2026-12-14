// Package plugin is the registry of capsa's plugins: features the process
// can run without. A plugin is compiled in — no code moves between packages
// — and named by the id of its entry; the tool group it owns, the console's
// section, the worker's passes and the hook's brief all follow its state
// (docs/plugins.md). The package is a leaf: it imports nothing of capsa's,
// so the configuration, the service and the transports each read one
// registry.
package plugin

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// noneList is CAPSA_PLUGINS' word for no plugin at all: an empty list that
// is set, which the console cannot change — and never an unset variable.
const noneList = "none"

// Tasks is the Tasks plugin: the tools under the tasks group, their routes,
// the Board and the passes of the worker. It is on until a setting or the
// console says otherwise.
var Tasks = Info{
	ID:      "tasks",
	Title:   "Tasks",
	Summary: "Tasks with a lease, claimed and closed by agents, and the Board that lists them.",
	Default: true,
	Group:   "tasks",
	Section: "/board",
}

// All is every plugin, in the order the console lists them.
var All = []Info{Tasks}

// Info is one plugin's entry in the registry.
type Info struct {
	// ID is stable and lower case: the setting, the console and the store
	// name a plugin by it.
	ID string
	// Title is the name a screen shows.
	Title string
	// Summary is one line in a screen's plain words: what the plugin gives.
	Summary string
	// Default is the state of a plugin nobody has set: neither the setting
	// nor the console.
	Default bool
	// Group is the tool group the plugin owns: its tools stand under it and
	// its routes are of it; empty when it has none.
	Group string
	// Section is the path of the console's section the plugin gives; "/"
	// when it gives none.
	Section string
}

// Lookup answers the plugin of an id; false for an id no plugin has.
func Lookup(id string) (Info, bool) {
	for _, p := range All {
		if p.ID == id {
			return p, true
		}
	}
	return Info{}, false
}

// OfGroup answers the plugin that owns a tool group; false for a group no
// plugin owns — memory, lint, literal and core — and for the empty group.
func OfGroup(group string) (Info, bool) {
	if group == "" {
		return Info{}, false
	}
	for _, p := range All {
		if p.Group == group {
			return p, true
		}
	}
	return Info{}, false
}

// Parse reads CAPSA_PLUGINS: nil for an empty value (the variable is unset),
// an empty list that is not nil for `none`, and otherwise a comma list of
// ids — an unknown name is refused, a duplicate is dropped, the answer is
// sorted. `none` stands alone: beside another id it is an unknown name, for
// the two words disagree.
func Parse(s string) ([]string, error) {
	if strings.TrimSpace(s) == noneList {
		return []string{}, nil
	}
	seen := map[string]bool{}
	for id := range strings.SplitSeq(s, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := Lookup(id); !ok {
			return nil, fmt.Errorf("unknown plugin %q (%s)", id, strings.Join(ids(), ", "))
		}
		seen[id] = true
	}
	if len(seen) == 0 {
		return nil, nil
	}
	return slices.Sorted(maps.Keys(seen)), nil
}

// ids is every plugin's id, in the registry's order: what an unknown name
// is refused beside.
func ids() []string {
	out := make([]string, 0, len(All))
	for _, p := range All {
		out = append(out, p.ID)
	}
	return out
}

// Resolve is the rule of a plugin's state, and pure. `configured` is what
// Parse read: nil — the variable is unset — and the console's stored word
// decides, a plugin never set standing in its Default, `fixed` false; set —
// even empty — and a plugin is on if and only if the list names it, `fixed`
// true: the configuration is the whole truth, and the console cannot change
// it. An id in `stored` that no plugin has is ignored.
func Resolve(configured []string, stored map[string]bool) (on map[string]bool, fixed bool) {
	return resolveFrom(All, configured, stored)
}

// resolveFrom is Resolve's rule over a list: the registry's, or one a test
// builds to read the rule with more than one plugin in it.
func resolveFrom(all []Info, configured []string, stored map[string]bool) (map[string]bool, bool) {
	on := make(map[string]bool, len(all))
	if configured != nil {
		for _, p := range all {
			on[p.ID] = slices.Contains(configured, p.ID)
		}
		return on, true
	}
	for _, p := range all {
		on[p.ID] = p.Default
		if state, set := stored[p.ID]; set {
			on[p.ID] = state
		}
	}
	return on, false
}
