package service

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The CLI's lint fix writes as the process: it fixes a Skill like any other
// concept. FixBundleAs used to stand in with a token of no scope, and the
// type rule refused every fixable Skill — `capsa lint --slug --fix --yes`
// failed on a bundle that held one.
func TestFixBundleAsFixesASkill(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	owner := token(t, svc, store.ScopeWrite, store.ScopeSkills)
	_, _, err := svc.PutConcept(t.Context(), owner, f.slug, "skills/legacy", "---\ntype: Skill\nname: legacy\n---\n# Legacy\n\nHow to run the old thing.\n")
	require.NoError(t, err)
	_, fixed, err := svc.FixBundleAs(t.Context(), "cli:lint", f.slug, true)
	require.NoError(t, err)
	require.Len(t, fixed, 1)
	assert.Equal(t, "skills/legacy", fixed[0].Path)
	got := mustGet(t, svc, owner, f.slug, "skills/legacy")
	assert.Contains(t, got.Content, "description: How to run the old thing.")
	assert.Equal(t, "cli:lint", f.versions(t, "skills/legacy")[0].Actor)
	assert.Equal(t, "cli:lint", mustAudit(t, f.repo, "bundle.lint_fix", "").Actor)
}

// A report over a stored bundle has the bundle's context — the neighbors,
// the ids — and the token's restriction: a foreign bundle is not found.
func TestLintStoredBundle(t *testing.T) {
	svc, _ := newService(t, nil)
	root := writeFiles(t, map[string]string{
		fileNameIndex:      "---\nokf_version: \"0.3\"\n---\n# KB\n- [chat](services/chat.md)\n",
		"log.md":           "# Log\n\n## May 1\n",
		"README.md":        "# not stored\n",
		"services/chat.md": "---\ntype: Service\ntitle: chat\ndescription: The bridge\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\nstatus: Active\n---\n# chat\n\nSee [joy](joy.md) and [gone](/nope.md).\n",
		"services/joy.md":  "---\ntype: Service\ntitle: joy\ndescription: The other\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# joy\n",
	})
	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Equal(t, LintCounts{Errors: 1, Warnings: 1}, st.Lint, "a log.md date and an unknown status; the import is not blocked")
	assert.Equal(t, 2, st.Concepts)

	tok := token(t, svc, store.ScopeRead)
	rep, err := svc.LintBundle(t.Context(), tok, "kb", okf.LintOptions{})
	require.NoError(t, err)
	assert.Equal(t, "kb", rep.Bundle)
	assert.Equal(t, "0.3", rep.OKFVersion)
	assert.Equal(t, LintSourceStored, rep.Source)
	assert.Equal(t, 2, rep.Files)
	assert.Zero(t, rep.Errors, "the log.md is not stored, so its date is not the stored bundle's problem")
	assert.Equal(t, []string{"services/chat.md:6:OKF-W006", "services/chat.md:10:OKF-I007"}, keysOf(rep))

	// The same directory lints with more: the files capsa does not keep.
	dir := lintDir(t, root)
	assert.Equal(t, 1, dir.Errors)
	assert.Len(t, dir.Findings, len(rep.Findings)+3, "the log date, the README, and the index entry without a description")

	_, err = svc.CreateBundle(t.Context(), "admin", fixtureOther, "", "")
	require.NoError(t, err)
	_, other, err := svc.CreateToken(t.Context(), "admin", "other-only", []string{store.ScopeRead}, []string{fixtureOther})
	require.NoError(t, err)
	_, err = svc.LintBundle(t.Context(), other, "kb", okf.LintOptions{})
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle answers like an unknown one")
	_, err = svc.LintBundle(t.Context(), tok, "nope", okf.LintOptions{})
	assert.ErrorIs(t, err, ErrNoBundle)
}

// keysOf lists a report's findings as path:line:rule.
func keysOf(rep *LintReport) []string {
	keys := make([]string, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		keys = append(keys, f.Path+":"+itoa(f.Line)+":"+f.Rule)
	}
	return keys
}

func itoa(n int) string { return strconv.Itoa(n) }

// lintDir lints the directory the way the CLI does.
func lintDir(t *testing.T, root string) *okf.LintReport {
	t.Helper()
	b, err := okf.ScanBundleWith(root, okf.ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	rep, err := okf.LintBundle(b, okf.LintOptions{})
	require.NoError(t, err)
	return rep
}

// The fix path: a dry run changes nothing and says what would change; apply
// stores a new version of each fixed concept through PutConcept, under the
// calling token, and audits it.
func TestFixStoredBundle(t *testing.T) {
	svc, repo := newService(t, nil)
	writer := token(t, svc, store.ScopeWrite)
	body := "# chat\n\nThe bridge runs on 8110. See [joy](joy.md).\n"
	in := "---\ntype: Service\nx-keep: yes\n---\n" + body
	_, created, err := svc.PutConcept(t.Context(), writer, "kb", fixtureServicesChat, in)
	require.NoError(t, err)
	assert.True(t, created)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "services/joy", "---\ntype: Service\ntitle: joy\ndescription: fine\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# joy\n")
	require.NoError(t, err)

	rep, fixed, err := svc.FixBundle(t.Context(), writer, "kb", false)
	require.NoError(t, err)
	require.Len(t, fixed, 1)
	assert.Equal(t, FixedConcept{Path: fixtureServicesChat, Applied: []string{"add title from the first heading", "add description from the first prose line"}}, fixed[0], "a dry run writes no version")
	c, err := svc.GetConcept(t.Context(), writer, "kb", fixtureServicesChat)
	require.NoError(t, err)
	assert.Equal(t, 1, c.Version, "the dry run changed nothing")
	assert.Equal(t, in, c.Content)
	assert.True(t, rep.Warnings >= 0 && rep.Errors == 0, "the dry run reports what is there now")

	rep, fixed, err = svc.FixBundle(t.Context(), writer, "kb", true)
	require.NoError(t, err)
	require.Len(t, fixed, 1)
	assert.Equal(t, 2, fixed[0].Version)
	assert.Equal(t, []string{fixtureServicesChat}, pathsOf(fixed))
	assert.False(t, hasRuleKey(rep, "OKF-I001") || hasRuleKey(rep, "OKF-I002"), "the report after apply shows what is left: nothing fixable")
	c, err = svc.GetConcept(t.Context(), writer, "kb", fixtureServicesChat)
	require.NoError(t, err)
	assert.Equal(t, 2, c.Version)
	assert.Equal(t, "chat", c.Title)
	assert.Equal(t, "The bridge runs on 8110. See [joy](joy.md).", c.Description)
	assert.True(t, strings.HasSuffix(c.Content, body), "the body is byte for byte what it was")
	assert.Contains(t, c.Content, "x-keep: yes\n", "the unknown key survives")
	assertActor(t, repo, "kb", fixtureServicesChat, 2, writer.Name, "the token is the actor of the version")

	audit, err := repo.RecentAudit(t.Context(), 20)
	require.NoError(t, err)
	actions := make([]string, 0, len(audit))
	for _, a := range audit {
		actions = append(actions, a.Action)
	}
	assert.Contains(t, actions, "bundle.lint_fix")
	assert.Contains(t, actions, auditConceptPut)

	// Nothing left to fix.
	_, fixed, err = svc.FixBundle(t.Context(), writer, "kb", true)
	require.NoError(t, err)
	assert.Empty(t, fixed)
	c, err = svc.GetConcept(t.Context(), writer, "kb", fixtureServicesChat)
	require.NoError(t, err)
	assert.Equal(t, 2, c.Version, "a second apply writes no version")

	// The CLI's path: an actor instead of a token.
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "draft", "---\ntype: Note\n---\n# Draft\n\nA draft note.\n")
	require.NoError(t, err)
	_, fixed, err = svc.FixBundleAs(t.Context(), "cli:lint", "kb", true)
	require.NoError(t, err)
	require.Len(t, fixed, 1)
	assert.Equal(t, "draft", fixed[0].Path)
	assert.Equal(t, 2, fixed[0].Version)
	assertActor(t, repo, "kb", "draft", 2, "cli:lint", "the CLI's actor is on the version")

	_, _, err = svc.FixBundle(t.Context(), writer, "nope", true)
	assert.ErrorIs(t, err, ErrNoBundle)
}

// The lease invariant has no door left open to the CLI. `FixBundleAs` writes
// as the process, with a token of no id — and a token of no id holds no
// lease, so its write is refused while any lease sits on the task: a fix
// that would change a claimed task is refused with the holder named, the
// fixes before it stand, and the run stops there. Any other write through
// such a token is refused alike. The janitor writes without a token too,
// and it is not refused — and no door: the lease that ran out is deleted
// before its write, which finds none.
func TestFixBundleAsLeavesAClaimedTaskAlone(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	owner := token(t, svc, store.ScopeWrite)
	for path, content := range map[string]string{
		factPathBare: "---\ntype: Note\n---\n# Bare fact\n\nA fact with no title.\n",
		"tasks/held": "---\ntype: Task\nstatus: open\n---\n# Held\n\nDo it.\n",
	} {
		_, _, err := svc.PutConcept(t.Context(), owner, f.slug, path, content)
		require.NoError(t, err)
	}
	_, err := svc.ClaimTask(t.Context(), owner, f.slug, "tasks/held", "worker-a")
	require.NoError(t, err)
	before := f.get(t, "tasks/held")
	require.Equal(t, okf.TaskInProgress, before.Status)

	_, fixed, err := svc.FixBundleAs(t.Context(), "cli:lint", f.slug, true)
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.Contains(t, err.Error(), "tasks/held is held by worker-a until ", "the task, the holder and until when")
	assert.Equal(t, []string{factPathBare}, pathsOf(fixed), "the fix before the task stands; the run stops at the task")
	assert.Equal(t, 2, f.get(t, factPathBare).Version)
	assert.Equal(t, before.Version, f.get(t, "tasks/held").Version, "the claimed task is not written")
	assert.Nil(t, auditOf(auditEntries(t, f.repo), "bundle.lint_fix", ""), "and no row for the run")

	// Any write of the task through a token of no id is refused alike.
	cli := systemToken("cli")
	for name, write := range map[string]func() error{
		"a put": func() error {
			_, _, err := svc.PutConcept(t.Context(), cli, f.slug, "tasks/held", "---\ntype: Task\ntitle: Held\nstatus: done\n---\nDone, by someone else.\n")
			return err
		},
		"a deprecation": func() error {
			_, err := svc.DeprecateConcept(t.Context(), cli, f.slug, "tasks/held", "")
			return err
		},
		"a put over it": func() error {
			_, _, err := svc.PutConcept(t.Context(), cli, f.slug, "tasks/held", "---\ntype: Document\n---\nnot a task any more\n")
			return err
		},
	} {
		require.ErrorIs(t, write(), store.ErrLeaseHeld, name)
	}
	// A concept that is nobody's task is still the CLI's to write.
	_, _, err = svc.PutConcept(t.Context(), cli, f.slug, "facts/other", "---\ntype: Note\ntitle: Other\ndescription: A note.\n---\nA note.\n")
	require.NoError(t, err)

	// Once the task is free, the CLI fixes it.
	_, err = svc.ReleaseTask(t.Context(), owner, f.slug, "tasks/held", "")
	require.NoError(t, err)
	_, fixed, err = svc.FixBundleAs(t.Context(), "cli:lint", f.slug, true)
	require.NoError(t, err)
	assert.Len(t, fixed, 1)
	assert.Equal(t, "tasks/held", fixed[0].Path)
	assert.Equal(t, "cli:lint", f.versions(t, "tasks/held")[0].Actor, "the process writes it once it is free")
	assert.Contains(t, f.get(t, "tasks/held").Content, "title: Held\n")

	// The janitor: a lease that ran out is deleted before its write, and
	// the write lands as the process's — the one id-less writer that may
	// change a task somebody held.
	_, err = svc.ClaimTask(t.Context(), owner, f.slug, "tasks/held", "worker-b")
	require.NoError(t, err)
	f.expire(t, "tasks/held")
	n, err := svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	got := f.get(t, "tasks/held")
	assert.Equal(t, okf.TaskOpen, got.Status)
	assert.Equal(t, JanitorActor, f.versions(t, "tasks/held")[0].Actor)
}

// assertActor checks who stored one version of a concept.
func assertActor(t *testing.T, repo *store.Repo, slug, p string, version int, actor, msg string) {
	t.Helper()
	b, err := repo.GetBundle(t.Context(), slug)
	require.NoError(t, err)
	row, err := repo.GetConcept(t.Context(), b.ID, p)
	require.NoError(t, err)
	versions, err := repo.ListVersions(t.Context(), row.ID)
	require.NoError(t, err)
	for _, v := range versions {
		if v.Version == version {
			assert.Equal(t, actor, v.Actor, msg)
			return
		}
	}
	t.Fatalf("no version %d of %s", version, p)
}

func pathsOf(fixed []FixedConcept) []string {
	out := make([]string, len(fixed))
	for i, f := range fixed {
		out[i] = f.Path
	}
	return out
}

func hasRuleKey(rep *LintReport, id string) bool {
	for _, f := range rep.Findings {
		if f.Rule == id {
			return true
		}
	}
	return false
}

// The import reports what the linter found, and is never blocked by it.
func TestImportReportsLintCounts(t *testing.T) {
	svc, _ := newService(t, nil)
	clean := writeFiles(t, map[string]string{fileNameA: "---\ntype: x\ntitle: A\ndescription: A\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n---\n# A\n\nText.\n"})
	st, err := svc.ImportBundle(t.Context(), "import", clean, "clean", false, false)
	require.NoError(t, err)
	assert.Equal(t, LintCounts{}, st.Lint)

	ugly := writeFiles(t, map[string]string{
		"log.md":    "# Log\n\n## May 1\n",
		"broken.md": "---\ntype: [oops\n---\n",
		"status.md": "---\ntype: x\ntitle: S\ndescription: S\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\nstatus: Archived\n---\n# S\n",
	})
	_, err = svc.ImportBundle(t.Context(), "import", ugly, "ugly", false, false)
	require.Error(t, err, "a file that does not parse still stops the import: that is not the linter's call")
	ugly = writeFiles(t, map[string]string{
		"log.md":    "# Log\n\n## May 1\n",
		"status.md": "---\ntype: x\ntitle: S\ndescription: S\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\nstatus: Archived\n---\n# S\n",
	})
	st, err = svc.ImportBundle(t.Context(), "import", ugly, "ugly", false, false)
	require.NoError(t, err)
	assert.Equal(t, LintCounts{Errors: 1, Warnings: 1}, st.Lint)
	assert.Equal(t, 1, st.Created, "the concept is stored although its status is unknown")
}

func TestServiceLintContent(t *testing.T) {
	svc, _ := newService(t, nil)
	findings := svc.LintContent("concepts/deploy.md", "---\ntype: x\nstatus: Active\n---\n# T\n\nSee [a](./a.md).\n", okf.LintOptions{})
	rules := make([]string, 0, len(findings))
	for _, f := range findings {
		rules = append(rules, f.Rule)
	}
	assert.Contains(t, rules, "OKF-W006")
	assert.Equal(t, "concepts/deploy.md", findings[0].Path, "the .md is taken off the way memory_put does")
	assert.NotContains(t, rules, "OKF-I007")
}

// FixConcept is the linter's fix for one concept: a dry run says what would
// change and writes nothing; apply stores it as a new version under the
// calling token, with the scope rules of any write.
func TestFixConcept(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	owner := token(t, svc, store.ScopeWrite, store.ScopeSkills)
	const plain = "---\ntype: Note\n---\n# Deploy\n\nRun the playbook.\n"
	_, _, err := svc.PutConcept(t.Context(), owner, f.slug, "notes/deploy", plain)
	require.NoError(t, err)

	applied, err := svc.FixConcept(t.Context(), token(t, svc, store.ScopeRead), f.slug, "notes/deploy", false)
	require.NoError(t, err, "a dry run is a read")
	assert.ElementsMatch(t, []string{"add title from the first heading", "add description from the first prose line"}, applied)
	assert.Equal(t, plain, f.get(t, "notes/deploy").Content, "and writes nothing")

	_, err = svc.FixConcept(t.Context(), token(t, svc, store.ScopeRead), f.slug, "notes/deploy", true)
	require.ErrorIs(t, err, ErrForbidden, "applying is a write")
	_, _, err = svc.PutConcept(t.Context(), owner, f.slug, "skills/bare", "---\ntype: Skill\nname: bare\n---\n# Bare\n\nRun it.\n")
	require.NoError(t, err)
	_, err = svc.FixConcept(t.Context(), token(t, svc, store.ScopeWrite), f.slug, "skills/bare", true)
	require.ErrorIs(t, err, ErrForbidden, "a Skill takes skills, as for any write")

	applied, err = svc.FixConcept(t.Context(), owner, f.slug, "notes/deploy.md", true)
	require.NoError(t, err)
	require.Len(t, applied, 2)
	got := f.get(t, "notes/deploy")
	assert.Equal(t, 2, got.Version)
	assert.Contains(t, got.Content, "title: Deploy\n")
	assert.Contains(t, got.Content, "description: Run the playbook.\n")
	assert.Equal(t, owner.Name, f.versions(t, "notes/deploy")[0].Actor)

	applied, err = svc.FixConcept(t.Context(), owner, f.slug, "notes/deploy", true)
	require.NoError(t, err)
	assert.Empty(t, applied, "a fixed concept needs nothing")
	assert.Equal(t, 2, got.Version, "and writes nothing")

	_, err = svc.FixConcept(t.Context(), owner, f.slug, "notes/ghost", true)
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.FixConcept(t.Context(), owner, "no-bundle", "notes/deploy", false)
	assert.ErrorIs(t, err, ErrNoBundle)
}

// The docs agent's mixed bundle: a Note and a Skill, both fixable. The CLI
// fixes both — it writes as the operator, and `capsa lint --slug --fix --yes`
// used to refuse the Skill after writing the Note before it. An agent token
// without `skills` changes nothing at all: the run does not write until it
// knows every fix applies.
func TestFixBundleMixedBundle(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	owner := token(t, svc, store.ScopeWrite, store.ScopeSkills)
	for path, content := range map[string]string{
		factPathBare:       "---\ntype: Note\n---\n# Bare fact\n\nA fact with no title.\n",
		"skills/deploy.md": "---\ntype: Skill\nname: deploy\n---\n# Deploy\n\nHow to deploy.\n",
	} {
		_, _, err := svc.PutConcept(t.Context(), owner, f.slug, path, content)
		require.NoError(t, err)
	}
	agent := token(t, svc, store.ScopeWrite)

	// A dry run is a read: the agent sees both.
	_, fixed, err := svc.FixBundle(t.Context(), agent, f.slug, false)
	require.NoError(t, err)
	assert.Len(t, fixed, 2)

	// Applying as the agent: refused on the Skill, and nothing was written.
	_, fixed, err = svc.FixBundle(t.Context(), agent, f.slug, true)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), skillPathDeploy, "the error names the concept the token may not write")
	assert.Empty(t, fixed, "nothing was written")
	for _, path := range []string{factPathBare, skillPathDeploy} {
		assert.Equal(t, 1, f.get(t, path).Version, "%s stays as it was", path)
	}
	assert.Nil(t, auditOf(auditEntries(t, f.repo), "bundle.lint_fix", ""), "and no row for the run")

	// Applying as the CLI: both are fixed, one row for the run.
	_, fixed, err = svc.FixBundleAs(t.Context(), "cli:lint", f.slug, true)
	require.NoError(t, err)
	assert.Len(t, fixed, 2)
	for _, path := range []string{factPathBare, skillPathDeploy} {
		got := f.get(t, path)
		assert.Equal(t, 2, got.Version, path)
		assert.Contains(t, got.Content, "title: ", path)
		assert.Equal(t, "cli:lint", f.versions(t, path)[0].Actor, path)
	}
	assert.Equal(t, "cli:lint", mustAudit(t, f.repo, "bundle.lint_fix", "").Actor)
}

// A fix run whose write fails midway leaves the concepts before it as
// complete versions, relinks what landed, and says where it stopped. The
// failure is the door's (there is no CHECK constraint on the graph): a
// request whose body carries both the audit action and one concept's marker
// word is refused before it leaves — that concept's write commits nothing.
func TestFixBundleStopsWhereAWriteFails(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	owner := token(t, svc, store.ScopeWrite)
	const stop = "STOPFIX-4b7d"
	for path, content := range map[string]string{
		notePathA: "---\ntype: Note\n---\n# notes/a\n\nText of notes/a, linking [b](/notes/b.md).\n",
		notePathB: "---\ntype: Note\n---\n# notes/b\n\nText of notes/b " + stop + ", linking nothing.\n",
		"notes/c": "---\ntype: Note\n---\n# notes/c\n\nText of notes/c.\n",
	} {
		_, _, err := svc.PutConcept(t.Context(), owner, f.slug, path, content)
		require.NoError(t, err)
	}
	// The fault: the fix of notes/b writes its content back with the marker
	// word in it and its own row under it. The dry run is a read and passes;
	// only the applying write of b is taken.
	f.gun.refuse([]string{auditConceptPut, stop})

	_, fixed, err := svc.FixBundle(t.Context(), owner, f.slug, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fix notes/b")
	require.Len(t, fixed, 1, "the one concept written before the failure")
	assert.Equal(t, notePathA, fixed[0].Path)
	assert.Equal(t, 2, f.get(t, notePathA).Version)
	assert.Equal(t, 1, f.get(t, notePathB).Version, "its write went back with its row")
	assert.Equal(t, 1, f.get(t, "notes/c").Version)
	// The links of what landed are whole.
	b, err := svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	a, err := f.repo.GetConcept(t.Context(), b.ID, notePathA)
	require.NoError(t, err)
	nb, err := f.repo.ListNeighbors(t.Context(), a.ID)
	require.NoError(t, err)
	assert.Equal(t, []store.Neighbor{{Path: notePathB, Kind: "link", Out: true}}, nb)
}
