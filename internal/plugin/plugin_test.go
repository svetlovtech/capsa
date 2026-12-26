package plugin

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/sdk"
)

func TestParse(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		// want is the list; nil with unset means the variable is unset, never an empty list.
		want    []string
		unset   bool
		wantErr string
	}{
		{name: "empty: the variable is unset", in: "", unset: true},
		{name: "spaces alone are as unset", in: "   ", unset: true},
		{name: "none: an empty list that is set", in: "none", want: []string{}},
		{name: "none in spaces", in: " none ", want: []string{}},
		{name: "a list", in: "tasks", want: []string{"tasks"}},
		{name: "a duplicate is dropped", in: "tasks,tasks", want: []string{"tasks"}},
		{name: "spaces around a name are cut", in: " tasks , ", want: []string{"tasks"}},
		{name: "an unknown name", in: "memory", wantErr: `unknown plugin "memory" (tasks)`},
		{name: "an upper-case id is not the plugin's", in: "Tasks", wantErr: `unknown plugin "Tasks" (tasks)`},
		{name: "none beside an id", in: "none,tasks", wantErr: `unknown plugin "none" (tasks)`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Parse(tc.in)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			if tc.unset {
				require.Nil(t, got, "an unset variable is nil, never an empty list")
				return
			}
			require.NotNil(t, got, "a set variable is a list, empty or not")
			require.Equal(t, tc.want, got)
		})
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	// A second plugin, off by default, stands for one a later release adds: the rule is read
	// over a list, never over the registry's one entry.
	all := []Info{Tasks, {ID: "other", Title: "Other", Group: "other", Section: "/other"}}
	cases := []struct {
		name       string
		configured []string
		stored     map[string]bool
		want       map[string]bool
		fixed      bool
	}{
		{
			name: "unset without rows: every plugin in its default",
			want: map[string]bool{"tasks": true, "other": false},
		},
		{
			name:   "unset with a row that turns Tasks off",
			stored: map[string]bool{"tasks": false},
			want:   map[string]bool{"tasks": false, "other": false},
		},
		{
			name:   "unset with a row that turns the other on",
			stored: map[string]bool{"other": true},
			want:   map[string]bool{"tasks": true, "other": true},
		},
		{
			name:   "unset with a row for an id no plugin has: ignored",
			stored: map[string]bool{"ghost": true, "tasks": false},
			want:   map[string]bool{"tasks": false, "other": false},
		},
		{
			name:       "set naming every plugin: the rows count for nothing",
			configured: []string{"other", "tasks"},
			stored:     map[string]bool{"tasks": false, "other": false},
			want:       map[string]bool{"tasks": true, "other": true},
			fixed:      true,
		},
		{
			name:       "set naming one: the other is off whatever was stored",
			configured: []string{"other"},
			stored:     map[string]bool{"tasks": true},
			want:       map[string]bool{"tasks": false, "other": true},
			fixed:      true,
		},
		{
			name:       "set naming none: an empty list is set",
			configured: []string{},
			stored:     map[string]bool{"tasks": true},
			want:       map[string]bool{"tasks": false, "other": false},
			fixed:      true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			on, fixed := resolveFrom(all, tc.configured, tc.stored)
			require.Equal(t, tc.want, on)
			require.Equal(t, tc.fixed, fixed)
		})
	}
}

func TestResolveReadsTheRegistry(t *testing.T) {
	t.Parallel()
	on, fixed := Resolve(nil, nil)
	require.Equal(t, map[string]bool{"tasks": true}, on)
	require.False(t, fixed)

	on, fixed = Resolve([]string{}, nil)
	require.Equal(t, map[string]bool{"tasks": false}, on)
	require.True(t, fixed)
}

func TestRegistry(t *testing.T) {
	t.Parallel()
	require.Len(t, All, 1)
	require.Equal(t, Tasks, All[0].Info)
	require.Nil(t, All[0].Ext, "the tasks plugin registers no extension yet: its code stays in the core")
	for _, p := range All {
		require.Equal(t, strings.ToLower(p.ID), p.ID, "an id is lower case: %q", p.ID)
		require.NotEmpty(t, p.Title)
		require.NotEmpty(t, p.Summary)
		require.True(t, strings.HasPrefix(p.Section, "/"), "a section is a path: %q", p.Section)
		if p.Group != "" {
			got, ok := OfGroup(p.Group)
			require.True(t, ok)
			require.Equal(t, p.Info, got, "one plugin owns a group")
		}
	}

	got, ok := Lookup(Tasks.ID)
	require.True(t, ok)
	require.Equal(t, Tasks, got)
	_, ok = Lookup("memory")
	require.False(t, ok, "a tool group no plugin owns is not a plugin")

	_, ok = OfGroup("")
	require.False(t, ok, "the empty group is nobody's")
	for _, group := range []string{"memory", "lint", "literal", "core", "board"} {
		_, ok = OfGroup(group)
		require.False(t, ok, "a group no plugin owns: %q", group)
	}
	got, ok = OfGroup(Tasks.Group)
	require.True(t, ok)
	require.Equal(t, Tasks, got)
}

// fakeExt is a plugin of the tests: an extension with one type's rule, registered beside the core's entry
// and taken out again.
type fakeExt struct{ rules []sdk.TypeRule }

func (f fakeExt) Rules() []sdk.TypeRule { return f.rules }

// The registry registers an extension beside its Info and holds its rules from the start: the entry answers
// by Extension, the rules join Rules, and the state of the plugin is not asked — a plugin off keeps its rules.
// An id a plugin has is refused, and so is an upper-case one; Unregister leaves the registry as it was, and
// never takes the core's own entry.
func TestRegisterHoldsTheExtensionAndItsRules(t *testing.T) {
	rule := sdk.TypeRule{Type: "Ticket", Statuses: []string{"open", "done"}, Current: false, Leased: true}
	info := Info{ID: "fake", Title: "Fake", Summary: "a plugin of the tests", Default: false, Group: "", Section: "/fake"}
	t.Cleanup(func() { require.True(t, Unregister("fake")) })
	require.NoError(t, Register(info, fakeExt{rules: []sdk.TypeRule{rule}}))
	require.Len(t, All, 2)
	got, ok := Lookup("fake")
	require.True(t, ok)
	require.Equal(t, info, got)
	ext, ok := Extension("fake")
	require.True(t, ok)
	require.Equal(t, []sdk.TypeRule{rule}, ext.Rules())
	require.Equal(t, []sdk.TypeRule{rule}, Rules())
	_, ok = Extension(Tasks.ID)
	require.False(t, ok, "a plugin whose code carries no extension answers none")

	require.Error(t, Register(info, fakeExt{}), "an id a plugin has is refused")
	require.Error(t, Register(Info{ID: "Fake"}, fakeExt{}), "an id is lower case")
	require.Error(t, Register(Info{ID: ""}, fakeExt{}), "an id is named")
	require.Error(t, Register(Info{ID: noneList}, fakeExt{}), "none is CAPSA_PLUGINS' word for no plugin: no plugin is under it")
	// An id a list could not name is refused: CAPSA_PLUGINS would split it at the comma and trim it, and
	// select another id — or none.
	for _, id := range []string{"work,home", " work", "work ", "two words", "work\ttabs"} {
		require.Error(t, Register(Info{ID: strings.ToLower(id)}, fakeExt{}), "an id with a comma or a whitespace in it is refused: %q", id)
	}
	_, err := Parse("work,home")
	require.EqualError(t, err, `unknown plugin "work" (tasks, fake)`, "the list names two ids, and neither is registered")
	require.Len(t, All, 2, "a refused registration adds no entry")

	// Off, the rules stand: the registry keeps them whatever the state.
	on, _ := Resolve([]string{Tasks.ID}, nil)
	require.False(t, on["fake"])
	require.Equal(t, []sdk.TypeRule{rule}, Rules())
}

// A registered plugin's group is a group the lists accept: ParseGroups names it while the plugin is
// registered and refuses it before and after; the default selection takes it only when the plugin's
// Default says so; a group that is not a group's name is refused at Register.
func TestARegisteredPluginSGroupIsAGroup(t *testing.T) {
	tickets := Info{ID: "tickets", Title: "Tickets", Summary: "a plugin of the tests", Group: "tickets", Section: "/tickets"}
	_, err := ParseGroups("tickets")
	require.Error(t, err, "before the plugin is registered its group is no group")
	builtIn := []string{GroupMemory, GroupTasks, GroupLint}
	require.Equal(t, builtIn, AllGroups)
	require.Equal(t, builtIn, DefaultGroups(), "the built-ins' default selection")

	require.NoError(t, Register(tickets, fakeExt{}))
	got, err := ParseGroups("memory,tickets")
	require.NoError(t, err)
	require.Equal(t, []string{"memory", "tickets"}, got)
	require.Equal(t, append(slices.Clone(builtIn), "core", "literal", "tickets"), GroupNames(), "the registry's names, a plugin's group last")
	def, err := ParseGroups("")
	require.NoError(t, err)
	require.Equal(t, builtIn, def, "a plugin off by default adds no group to the default selection")

	require.Error(t, Register(Info{ID: "upper", Group: "Tickets"}, fakeExt{}), "a group is lower case")
	require.Error(t, Register(Info{ID: "spaced", Group: "two words"}, fakeExt{}), "a group has no space in it")
	// The grammar, not a parser: a colon is a grant's own separator (`slug:level:groups`), so no group is
	// named with one — the registry refuses it, and every door reads a group's name whole.
	require.Error(t, Register(Info{ID: "versioned", Group: "tickets:v2"}, fakeExt{}), "a group has no colon in it")
	// A group that left capsa is nobody's: a plugin owning it would own a group no list selects, and
	// the lists keep saying it was removed.
	for _, gone := range []string{removedGroupSkills, removedGroupConsolidate} {
		require.Error(t, Register(Info{ID: gone + "-again", Group: gone}, fakeExt{}), "a group that left capsa is refused at Register: %q", gone)
		_, err = ParseGroups(gone)
		require.ErrorContains(t, err, "unknown tool group \""+gone+"\" (the "+gone+" group was removed: ", "the message is the removed group's")
	}
	// A group is one plugin's: a second plugin under the tickets group, a claim on a built-in group no plugin
	// owns and a claim on the tasks group the Tasks plugin owns are refused; a plugin without a group stands.
	require.Error(t, Register(Info{ID: "rival", Group: "tickets"}, fakeExt{}), "a group is one plugin's: the tickets group is taken")
	for _, own := range []string{GroupCore, GroupMemory, GroupTasks, GroupLint, GroupLiteral} {
		require.Error(t, Register(Info{ID: "claims-" + own, Group: own}, fakeExt{}), "the built-in group %q is the core's or the Tasks plugin's: no plugin claims it", own)
	}
	require.NoError(t, Register(Info{ID: "bare", Title: "Bare", Summary: "no group"}, fakeExt{}), "a plugin without a group stands")
	require.True(t, Unregister("bare"))
	require.Len(t, All, 2, "a refused registration adds no entry")

	require.True(t, Unregister(tickets.ID))
	_, err = ParseGroups("tickets")
	require.Error(t, err, "unregistered, its group is no group again")

	notes := Info{ID: "notes", Title: "Notes", Summary: "a plugin of the tests", Default: true, Group: "notes", Section: "/notes"}
	require.NoError(t, Register(notes, fakeExt{}))
	t.Cleanup(func() { require.True(t, Unregister(notes.ID)) })
	def, err = ParseGroups("")
	require.NoError(t, err)
	require.Equal(t, []string{GroupMemory, GroupTasks, GroupLint, "notes"}, def, "on by default when the plugin is")
	require.Equal(t, append(slices.Clone(builtIn), "core", "literal", "notes"), GroupNames())
}

// Attach sets the extension of a plugin the registry already holds, and never appends: a second call
// replaces the first. A nil clears the entry, and an id no plugin has is refused with the registry as
// it was.
func TestAttachSetsTheExtensionOfARegisteredPlugin(t *testing.T) {
	info := Info{ID: "attachable", Title: "Attachable", Summary: "a plugin of the tests", Section: "/attachable"}
	require.NoError(t, Register(info, nil))
	t.Cleanup(func() { require.True(t, Unregister(info.ID)) })
	before := len(All)
	_, ok := Extension(info.ID)
	require.False(t, ok, "registered without an extension, it carries none")

	first := fakeExt{rules: []sdk.TypeRule{{Type: "First"}}}
	require.NoError(t, Attach(info.ID, first))
	got, ok := Extension(info.ID)
	require.True(t, ok)
	require.Equal(t, []sdk.TypeRule{{Type: "First"}}, got.Rules())
	require.Contains(t, Rules(), sdk.TypeRule{Type: "First"})

	second := fakeExt{rules: []sdk.TypeRule{{Type: "Second"}}}
	require.NoError(t, Attach(info.ID, second))
	got, ok = Extension(info.ID)
	require.True(t, ok)
	require.Equal(t, []sdk.TypeRule{{Type: "Second"}}, got.Rules(), "a second attach replaces")
	require.Len(t, All, before, "and never appends: the registry keeps its length")
	require.NotContains(t, Rules(), sdk.TypeRule{Type: "First"})

	require.NoError(t, Attach(info.ID, nil))
	_, ok = Extension(info.ID)
	require.False(t, ok, "a nil clears the entry")
	require.NotContains(t, Rules(), sdk.TypeRule{Type: "Second"})

	err := Attach("ghost", first)
	require.ErrorContains(t, err, `unknown plugin "ghost" (tasks`, "an id no plugin has is refused as Parse refuses it")
	require.Len(t, All, before, "a refused attach adds no entry")
	_, ok = Extension(info.ID)
	require.False(t, ok, "and leaves the entries as they were")
}
