package plugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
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
	require.Equal(t, Tasks, All[0])
	for _, p := range All {
		require.Equal(t, strings.ToLower(p.ID), p.ID, "an id is lower case: %q", p.ID)
		require.NotEmpty(t, p.Title)
		require.NotEmpty(t, p.Summary)
		require.True(t, strings.HasPrefix(p.Section, "/"), "a section is a path: %q", p.Section)
		if p.Group != "" {
			got, ok := OfGroup(p.Group)
			require.True(t, ok)
			require.Equal(t, p, got, "one plugin owns a group")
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
