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
	"unicode"

	"github.com/svetlovtech/capsa/sdk"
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
	Group:   GroupTasks,
	Section: "/board",
}

// All is every plugin, in the order the console lists them. A plugin whose code stays in the core carries no
// extension yet; one registered (Register) carries it beside its Info.
var All = []entry{{Info: Tasks}}

// Entry is one plugin of the registry: its Info, and its Extension — nil until the plugin's code is
// registered. The extension is held from the start whatever the plugin's state: its Rules are read by
// the search and the listings whichever way the plugin is set (docs/plugins-contract.md §1.4).
type entry struct {
	Info
	Ext sdk.Extension
}

// Register adds a plugin to the registry with its extension, at the end of the console's order. An id a plugin has
// is refused, and so is an upper-case one:
// an id is stable and lower case. So is an id with a comma or a whitespace in it: CAPSA_PLUGINS is a list
// of ids apart by commas and trimmed, which could not name it. So is `none`: it is CAPSA_PLUGINS' word for
// no plugin at all, and a plugin under it could be set by no setting. A group is a group's name — lower
// case, no separator of a list or of a grant in it, and never a group that left capsa — for a registered
// plugin's group is what the group lists accept from then on (ParseGroups).
//
// The tests are its door: a test of another package stands a fake plugin with it and takes it out with Unregister.
// The plugins of the tree are in All from the start, and the composition root gives each its extension by Attach.
func Register(info Info, ext sdk.Extension) error { //nolint:gocritic // the contract names an Info by value: a plugin hands its entry as it writes it
	if info.ID == "" || info.ID != strings.ToLower(info.ID) {
		return fmt.Errorf("plugin id %q is not a lower-case id", info.ID)
	}
	if strings.ContainsFunc(info.ID, func(r rune) bool { return unicode.IsSpace(r) || r == ',' }) {
		return fmt.Errorf("plugin id %q is not an id a list can name: no comma and no whitespace in it", info.ID)
	}
	if info.ID == noneList {
		return fmt.Errorf("plugin id %q is reserved: %s is CAPSA_PLUGINS' word for no plugin at all", info.ID, noneList)
	}
	if info.Group != "" && !isGroupName(info.Group) {
		return fmt.Errorf("plugin group %q is not a group's name: lower case, with no space, no comma and no colon", info.Group)
	}
	// A group that left capsa is refused as removed, whatever the registry holds: a plugin owning it would
	// own a group no list can select.
	if info.Group == removedGroupSkills || info.Group == removedGroupConsolidate {
		return fmt.Errorf("plugin group %q is a group that left capsa: no list selects it, and no plugin owns it", info.Group)
	}
	// A group is one plugin's: two plugins under one group would be switched together  a group kept on by
	// one plugin admits the other's rows though its plugin is off  and a built-in group without an owner
	// (core, memory, lint, literal) is the core's own. A plugin without a group stands without one.
	if info.Group != "" {
		for _, p := range All {
			if p.Group == info.Group {
				return fmt.Errorf("plugin group %q is the plugin %s's: a group is one plugin's", info.Group, p.ID)
			}
		}
		if slices.Contains(coreGroups, info.Group) {
			return fmt.Errorf("plugin group %q is the core's own: no plugin owns it", info.Group)
		}
	}
	if _, ok := Lookup(info.ID); ok {
		return fmt.Errorf("plugin %q is registered twice", info.ID)
	}
	All = append(All, entry{Info: info, Ext: ext})
	return nil
}

// Unregister takes the plugin of an id out of the registry: a test's way to leave the registry as it
// found it. False for an id no plugin has, and for the core's own entries — the first one stands. The
// tests are its door: nothing of production calls it.
func Unregister(id string) bool {
	for i, p := range All {
		if p.ID == id && i > 0 {
			All = slices.Delete(slices.Clone(All), i, i+1)
			return true
		}
	}
	return false
}

// Extension answers the extension the plugin of an id registered; false for an id no plugin has, and for
// one whose code carries none. The tests are its door: the seam tests of the doors read a plugin's extension
// by it; nothing of production calls it.
func Extension(id string) (sdk.Extension, bool) {
	for _, p := range All {
		if p.ID == id && p.Ext != nil {
			return p.Ext, true
		}
	}
	return nil, false
}

// Attach sets the extension of a plugin the registry already holds: the composition root's call for a
// plugin whose code is compiled in beside its entry. The root runs once a process and the tests build
// many, so a second call for the same id replaces and never appends. A nil ext clears the entry — the
// state of a plugin whose code carries none, and a test's way back. An id no plugin has is refused.
func Attach(id string, ext sdk.Extension) error {
	for i, p := range All {
		if p.ID == id {
			All[i].Ext = ext
			return nil
		}
	}
	return fmt.Errorf("unknown plugin %q (%s)", id, strings.Join(ids(), ", "))
}

// Rules are the type rules of every registered extension, in the registry's order — the table the search
// and the listings read, whichever way a plugin is set.
func Rules() []sdk.TypeRule {
	var out []sdk.TypeRule
	for _, p := range All {
		if p.Ext != nil {
			out = append(out, p.Ext.Rules()...)
		}
	}
	return out
}

// Setting is a plugin's setting as data: the name of its CAPSA_* variable, its default and its
// parser. DECLARED only — the root's reader, Validate and the config command's table do not walk
// it yet; the setting's three edits are what makes it read.
type Setting struct {
	Name    string
	Default string
	Parse   func(value string) (any, error)
}

// Settings is what a plugin gives of settings. DECLARED only: nothing asks it yet (Setting). A
// setting is read and validated at load whatever the plugin's state, and used only while on
// (docs/plugins-contract.md §1.3).
type Settings interface{ Settings() []Setting }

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
			return p.Info, true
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
			return p.Info, true
		}
	}
	return Info{}, false
}

// The tool groups (CAPSA_TOOLS): the configuration decides what an agent sees, and a token's
// scopes decide what it may call. A token's catalog is the installation's groups met with its
// own (docs/mcp.md §3). A plugin owns a group by its name, and the doors — the tools' and the
// HTTP routes' — read the names here: the leaf is what every one of them imports.
const (
	GroupMemory = "memory"
	GroupTasks  = "tasks"
	GroupLint   = "lint"
	// GroupLiteral is the literal search (memory_grep), off by default: an empty CAPSA_TOOLS is every
	// group but this one, and a list names it to turn it on. A token may carry it as its own group.
	GroupLiteral = "literal"
	// GroupCore is the core profile, within memory: the tools every agent needs. A list holding
	// both is memory.
	GroupCore = "core"
)

// coreGroups are the built-in groups no plugin owns: the core's tools alone stand under them, and a plugin
// claiming one would be switched with the core's own group. The tasks group is the Tasks plugin's (All).
var coreGroups = []string{GroupCore, GroupMemory, GroupLint, GroupLiteral}

// AllGroups is every built-in group that is on by default, in the order they are documented; the
// literal group is not among them. The default selection as the registry stands is DefaultGroups: a
// registered plugin's group joins it when the plugin's Default says so.
var AllGroups = []string{GroupMemory, GroupTasks, GroupLint}

// GroupNames is every name a group list may hold, read from the registry as it stands: the built-in
// groups, core, and the group of every registered plugin — Register adds a plugin's group to them and
// Unregister takes it out again.
func GroupNames() []string {
	out := append(slices.Clone(AllGroups), GroupCore, GroupLiteral)
	for _, p := range All {
		if p.Group != "" && !slices.Contains(out, p.Group) {
			out = append(out, p.Group)
		}
	}
	return out
}

// DefaultGroups is the default selection — what an empty group list means: CAPSA_TOOLS unset, a token
// without the field. The built-in groups on by default, then the group of every registered plugin whose
// Default is true, in the registry's order; a plugin off by default adds none.
func DefaultGroups() []string {
	out := slices.Clone(AllGroups)
	for _, p := range All {
		if p.Group != "" && p.Default && !slices.Contains(out, p.Group) {
			out = append(out, p.Group)
		}
	}
	return out
}

// isGroupName says whether name is a group's name as a list reads one: lower case, with no whitespace,
// no comma and no colon — the separators of a list and of a grant. A plugin's group is granted as
// `slug:level:groups`, so a colon in it would be read as a grant's own.
func isGroupName(name string) bool {
	return name != "" && name == strings.ToLower(name) && strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ':'
	}) < 0
}

// A tool group that left capsa is an unknown group like any other, and the message says it
// was removed — never silently.
const (
	removedGroupSkills      = "skills"
	removedGroupConsolidate = "consolidate"
)

// ParseGroups reads a group list (CAPSA_TOOLS, a token's `--tools`): a comma-separated
// allow-list of the groups and of core — the registry's names (GroupNames), a registered plugin's
// group among them. An unknown name is refused, the order does not matter, a duplicate is dropped,
// and an empty value means the default selection (DefaultGroups). Memory is always on unless the
// list narrows it to core.
func ParseGroups(s string) ([]string, error) {
	seen := map[string]bool{}
	names := GroupNames()
	for name := range strings.SplitSeq(s, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		switch name {
		case removedGroupSkills:
			return nil, fmt.Errorf("unknown tool group %q (the skills group was removed: Skills left capsa; %s)", name, strings.Join(names, ", "))
		case removedGroupConsolidate:
			return nil, fmt.Errorf("unknown tool group %q (the consolidate group was removed: memory is stored while the session lives — memory_store, a draft when its place is unsure, or task_create; %s)", name, strings.Join(names, ", "))
		}
		if !slices.Contains(names, name) {
			return nil, fmt.Errorf("unknown tool group %q (%s)", name, strings.Join(names, ", "))
		}
		seen[name] = true
	}
	if len(seen) == 0 {
		return DefaultGroups(), nil
	}
	if !seen[GroupCore] {
		seen[GroupMemory] = true // memory is always on, unless the list narrows it to core
	}
	return slices.Sorted(maps.Keys(seen)), nil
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
	return resolveFrom(infos(), configured, stored)
}

// infos is the registry's entries as the Infos the rule and the listings read.
func infos() []Info {
	out := make([]Info, 0, len(All))
	for _, p := range All {
		out = append(out, p.Info)
	}
	return out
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
