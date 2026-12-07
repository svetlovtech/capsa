package service

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The scope matrix of the service, checked by the service itself so that no
// transport can bypass it. `read` writes nothing. `write` writes concepts,
// moves tasks, leaves episodes and applies lint fixes. `admin` writes as
// `write` does (the admin API stores concepts and moves tasks through the
// service with its token). A scope refusal is ErrForbidden naming the scope;
// any other answer — a task nobody holds, a concept that is not there —
// means the scope let the call through.
func TestScopeMatrix(t *testing.T) {
	svc := newServiceFixture(t).svc
	const playbook = "---\ntype: Playbook\n---\ntext\n"
	everything := []string{"put a Playbook", "deprecate a Playbook", "remember",
		"task", "claim", "claim next", "renew", "complete", "fail", "release", "lint fix"}
	cases := map[string]struct {
		scopes  []string
		refused []string // the calls the scope set may not make
	}{
		"read":  {[]string{store.ScopeRead}, everything},
		"write": {[]string{store.ScopeWrite}, nil},
		"admin": {[]string{store.ScopeAdmin}, nil},
	}
	owner := token(t, svc, store.ScopeWrite)
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			slug := name
			tok := token(t, svc, tc.scopes...)
			_, _, err := svc.PutConcept(t.Context(), owner, slug, "notes/p", playbook)
			require.NoError(t, err)
			for _, p := range []string{"tasks/a", "tasks/b"} {
				_, err = svc.TaskCreate(t.Context(), owner, slug, TaskInput{Path: p, Title: p})
				require.NoError(t, err)
			}
			_, err = svc.ClaimTask(t.Context(), owner, slug, "tasks/a", "") // a task somebody else holds
			require.NoError(t, err)
			refusedByScope := func(err error) bool {
				return err != nil && errors.Is(err, ErrForbidden) && strings.Contains(err.Error(), "scope")
			}
			calls := map[string]func() error{
				"put a Playbook":       func() error { _, _, err := svc.PutConcept(t.Context(), tok, slug, "notes/q", playbook); return err },
				"deprecate a Playbook": func() error { _, err := svc.DeprecateConcept(t.Context(), tok, slug, "notes/p", ""); return err },
				"remember":             func() error { _, err := svc.Remember(t.Context(), tok, slug, "a note"); return err },
				"task":                 func() error { _, err := svc.TaskCreate(t.Context(), tok, slug, TaskInput{Title: "t"}); return err },
				"claim":                func() error { _, err := svc.ClaimTask(t.Context(), tok, slug, "tasks/b", ""); return err },
				"claim next":           func() error { _, err := svc.ClaimNextTask(t.Context(), tok, slug, "", ""); return err },
				"renew":                func() error { _, err := svc.RenewTask(t.Context(), tok, slug, "tasks/a", ""); return err },
				"complete":             func() error { _, err := svc.CompleteTask(t.Context(), tok, slug, "tasks/a", ""); return err },
				"fail":                 func() error { _, err := svc.FailTask(t.Context(), tok, slug, "tasks/a", "", "x"); return err },
				"release":              func() error { _, err := svc.ReleaseTask(t.Context(), tok, slug, "tasks/a", ""); return err },
				"lint fix":             func() error { _, _, err := svc.FixBundle(t.Context(), tok, slug, true); return err },
			}
			for call, do := range calls {
				err := do()
				assert.Equal(t, slices.Contains(tc.refused, call), refusedByScope(err), "%s: %v", call, err)
			}
			// A refused write leaves nothing behind: no bundle, no version.
			if slices.Contains(tc.refused, "put a Playbook") {
				_, _, err := svc.PutConcept(t.Context(), tok, "fresh-"+slug, "notes/q", playbook)
				assert.ErrorIs(t, err, ErrForbidden)
				_, err = svc.bundle(t.Context(), "fresh-"+slug)
				assert.ErrorIs(t, err, ErrNoBundle, "a refused put creates no bundle")
			}
		})
	}
}

// A scope refusal names the scope and nothing else: not the bundle, which is
// one refusal among several (2026-12-03).
func TestScopeRefusalsNameTheScope(t *testing.T) {
	svc, _ := newService(t, nil)
	reader := token(t, svc, store.ScopeRead)
	err := mayWrite(reader)
	require.ErrorIs(t, err, ErrForbidden)
	assert.Equal(t, `capsa: this token (`+reader.Name+`) has no "write" scope`, err.Error())
	assert.NotContains(t, err.Error(), "bundle")
}
