package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// Skills left capsa (#163) and no path writes skill.put, skill.replace_files
// or bundle.import_skills any more: a row of a build before that reads in the
// change feed as it was written — a kind like another, never an error.
func TestChangesReadsTheRowsOfAPastBuild(t *testing.T) {
	svc, repo := newService(t, embed.NewFake(store.VectorDim))
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "skills/deploy", "---\ntype: Skill\nname: deploy\ndescription: d\n---\n# Deploy\n\nHow to.\n")
	require.NoError(t, err)
	b, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	for _, action := range []string{"skill.put", "skill.replace_files"} {
		require.NoError(t, repo.Audit(t.Context(), "", "agent", action, b.ID, "skills/deploy", nil))
	}
	require.NoError(t, repo.Audit(t.Context(), "", "cli:import", "bundle.import_skills", b.ID, "", nil))

	page, err := svc.Changes(t.Context(), writer, new(int64(0)), "kb", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"concept.put", "skill.put", "skill.replace_files", "bundle.import_skills"}, kinds(page))
	for _, c := range page.Changes[1:] {
		assert.Equal(t, "kb", c.Bundle, c.Kind)
	}
}
