package service

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

const (
	skillDesc = "How to deploy: when a release must go out"
	skillBody = "Run `capsa deploy`, then watch the ready check."
)

func TestSkillPutGetList(t *testing.T) {
	f := newServiceFixture(t)
	svc, repo := f.svc, f.repo
	sk := token(t, svc, store.ScopeSkills)
	reader := token(t, svc, store.ScopeRead)
	writer := token(t, svc, store.ScopeWrite)

	for name, tc := range map[string]struct {
		name, desc string
		version    int
		want       error
	}{
		"empty name":       {"", "d", 0, ErrInvalidSkill},
		"upper case":       {fixtureDeployWord, "d", 0, ErrInvalidSkill},
		"space":            {"deploy app", "d", 0, ErrInvalidSkill},
		"underscore":       {"deploy_app", "d", 0, ErrInvalidSkill},
		"slash":            {skillPathDeploy, "d", 0, ErrInvalidSkill},
		"dot":              {"deploy.md", "d", 0, ErrInvalidSkill},
		"cyrillic":         {fixtureDeployRu, "d", 0, ErrInvalidSkill},
		"too long":         {strings.Repeat("a", okf.MaxSkillName+1), "d", 0, ErrInvalidSkill},
		"no description":   {fixtureDeploy, "  ", 0, ErrInvalidSkill},
		"negative version": {fixtureDeploy, "d", -1, ErrInvalidSkill},
		"reserved name":    {fixtureIndex, "d", 0, ErrInvalidSkill}, // skills/index is a reserved file
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := svc.PutSkill(t.Context(), sk, "kb", tc.name, tc.desc, "body", tc.version)
			assert.ErrorIs(t, err, tc.want)
		})
	}
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	assert.Empty(t, bundles, "a refused skill creates no bundle")

	// Create: skills/<name>, title = name, the description quoted when it
	// must be.
	v, created, err := svc.PutSkill(t.Context(), sk, "kb", " deploy ", skillDesc, skillBody, 0)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, skillPathDeploy, v.Path)
	assert.Equal(t, okf.SkillType, v.Type)
	assert.Equal(t, 1, v.Version)
	assert.Equal(t, okf.StatusStable, v.Status, "current knowledge: an agent finds it through search")
	assert.Equal(t, fixtureDeploy, v.Title)
	assert.Equal(t, skillDesc, v.Description)
	assert.Equal(t, "---\ntype: Skill\nname: deploy\ntitle: deploy\ndescription: "+yamlValue(skillDesc)+"\n---\n\n"+skillBody+"\n", v.Content)
	c, err := okf.ParseConcept(v.Path, "skills", []byte(v.Content))
	require.NoError(t, err)
	assert.Equal(t, fixtureDeploy, c.SkillName())
	assert.Equal(t, skillBody, strings.TrimSpace(c.Body))
	audit := mustAudit(t, repo, "skill.put", skillPathDeploy)
	assert.Equal(t, sk.Name, audit.Actor)
	assert.Equal(t, true, mustKey(t, audit.Detail, "created"))

	// Read by name, by path, with a .md; a name that is not there; a
	// concept at the path that is not a skill.
	named, err := svc.GetSkill(t.Context(), reader, "kb", fixtureDeploy)
	require.NoError(t, err)
	assert.Equal(t, v.Path, named.Path)
	pathed, err := svc.GetSkill(t.Context(), reader, "kb", "skills/deploy.md")
	require.NoError(t, err)
	assert.Equal(t, v.Path, pathed.Path)
	_, err = svc.GetSkill(t.Context(), reader, "kb", "nope")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.GetSkill(t.Context(), reader, "kb", "../x")
	require.ErrorIs(t, err, ErrInvalidSkill)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "skills/notes", "---\ntype: Note\n---\n")
	require.NoError(t, err)
	_, err = svc.GetSkill(t.Context(), reader, "kb", "notes")
	require.ErrorIs(t, err, ErrNotASkill)
	skills, err := svc.ListSkills(t.Context(), reader, "kb")
	require.NoError(t, err)
	require.Len(t, skills, 1)
	assert.Equal(t, SkillSummary{Path: skillPathDeploy, Name: fixtureDeploy, Description: skillDesc, Version: 1}, SkillSummary{Path: skills[0].Path, Name: skills[0].Name,
		Description: skills[0].Description, Version: skills[0].Version})
	assert.False(t, skills[0].UpdatedAt.IsZero())
	assert.Contains(t, mustJSON(t, skills), `"path":"skills/deploy","name":"deploy"`, "the listing is JSON with name and path")

	// The same skill again: nothing written. A change with the right
	// expected version: a version. A stale one: a conflict.
	v2, created, err := svc.PutSkill(t.Context(), sk, "kb", fixtureDeploy, skillDesc, skillBody, 0)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 1, v2.Version, "unchanged content is a no-op")
	v3, created, err := svc.PutSkill(t.Context(), sk, "kb", fixtureDeploy, skillDesc, skillBody+" More.", 1)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 2, v3.Version)
	_, _, err = svc.PutSkill(t.Context(), sk, "kb", fixtureDeploy, skillDesc, skillBody+" Even more.", 1)
	require.ErrorIs(t, err, ErrVersionConflict)
	_, _, err = svc.PutSkill(t.Context(), sk, "kb", fixtureDeploy, "A new sentence.", skillBody, 0)
	require.NoError(t, err, "0 is no check")

	// An update keeps the keys PutSkill does not know (§4.1) and rewrites
	// the ones it does.
	const hand = "---\ntype: Skill\nname: hand\ntitle: Hand\ndescription: old\ntags: [a]\nx-acme-owner: team-a\nstatus: draft\n---\nold body\n"
	_, _, err = svc.PutConcept(t.Context(), sk, "kb", "skills/hand", hand)
	require.NoError(t, err, "a skills token writes a Skill through the plain put too")
	hv, created, err := svc.PutSkill(t.Context(), sk, "kb", "hand", "new: when to use", "new body", 0)
	require.NoError(t, err)
	assert.False(t, created, "an update, not a second skill")
	assert.Equal(t, 2, hv.Version)
	// The description is rewritten where it stood; the other keys stay as they are.
	assert.Equal(t, "---\ntype: Skill\nname: hand\ntitle: hand\ndescription: 'new: when to use'\ntags: [a]\nx-acme-owner: team-a\nstatus: draft\n---\n\nnew body\n", hv.Content)

	// A concept that is not a skill sits at the path.
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "skills/taken", "---\ntype: Note\n---\n")
	require.NoError(t, err)
	_, _, err = svc.PutSkill(t.Context(), sk, "kb", "taken", "d", "b", 0)
	require.ErrorIs(t, err, ErrExists)

	// A skill imported under another path is found by its frontmatter name;
	// its name is taken; one without a name goes by its path.
	root := writeFiles(t, map[string]string{
		"legacy/SKILL.md": "---\ntype: Skill\nname: legacy\ndescription: imported\n---\nimported body\n",
		"tools/x.md":      "---\ntype: Skill\ndescription: no name here\n---\n",
	})
	_, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	got, err := svc.GetSkill(t.Context(), reader, "kb", "legacy")
	require.NoError(t, err)
	assert.Equal(t, "legacy/SKILL", got.Path, "by its frontmatter name, wherever it lives")
	assert.Equal(t, got.Path, mustGet(t, svc, reader, "kb", "legacy/SKILL.md").Path, "and by path")
	_, _, err = svc.PutSkill(t.Context(), sk, "kb", "legacy", "d", "b", 0)
	require.ErrorIs(t, err, ErrExists, "the name is unique inside the bundle")
	assert.Contains(t, err.Error(), "legacy/SKILL")
	skills, err = svc.ListSkills(t.Context(), reader, "kb")
	require.NoError(t, err)
	byName := map[string]SkillSummary{}
	for _, s := range skills {
		byName[s.Path] = s
	}
	assert.Equal(t, "legacy", byName["legacy/SKILL"].Name)
	assert.Equal(t, "x", byName["tools/x"].Name, "no frontmatter name: the last path segment")
	assert.Equal(t, "hand", byName["skills/hand"].Name)
	assert.Len(t, skills, 4, "the Note at skills/notes and skills/taken are not skills")

	// Deprecate: a version with status deprecated and the replacement; the
	// skill leaves the listing and stays readable.
	old, err := svc.GetSkill(t.Context(), reader, "kb", fixtureDeploy)
	require.NoError(t, err)
	dep, err := svc.DeprecateSkill(t.Context(), sk, "kb", fixtureDeploy, "skills/hand")
	require.NoError(t, err)
	assert.Equal(t, okf.StatusDeprecated, dep.Status)
	assert.Equal(t, old.Version+1, dep.Version)
	assert.Equal(t, "/skills/hand.md", dep.SupersededBy)
	skills, err = svc.ListSkills(t.Context(), reader, "kb")
	require.NoError(t, err)
	assert.Len(t, skills, 3, "no longer current knowledge")
	still, err := svc.GetSkill(t.Context(), reader, "kb", fixtureDeploy)
	require.NoError(t, err)
	assert.Equal(t, skillPathDeploy, still.Path, "still readable by name")
	_, err = svc.GetSkill(t.Context(), reader, "nope", fixtureDeploy)
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.DeprecateSkill(t.Context(), sk, "nope", fixtureDeploy, "")
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.DeprecateSkill(t.Context(), sk, "kb", "notes", "")
	require.ErrorIs(t, err, ErrNotASkill)

	// The longest name is fine.
	long, created, err := svc.PutSkill(t.Context(), sk, "kb", strings.Repeat("a", okf.MaxSkillName), "d", "b", 0)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, "skills/"+strings.Repeat("a", okf.MaxSkillName), long.Path)
}

// The scope matrix of the service, checked by the service itself so that no
// transport can bypass it. `read` writes nothing. `write` writes every
// concept but a Skill, moves tasks, leaves episodes and applies lint fixes.
// `skills` writes Skill concepts only. `admin` writes as `write` does (the
// admin API stores concepts and moves tasks through the service with its
// token) and, like `write`, does not imply `skills`. A scope refusal is
// ErrForbidden naming the scope; any other answer — a task nobody holds, a
// concept that is not there — means the scope let the call through.
func TestScopeMatrix(t *testing.T) {
	svc := newServiceFixture(t).svc
	const (
		skill    = "---\ntype: Skill\nname: plain\ntitle: plain\ndescription: d\n---\nbody\n" // lint-clean: the fixer finds nothing in it
		playbook = "---\ntype: Playbook\n---\ntext\n"
	)
	everything := []string{fixturePutSkillName, "put a Skill", "put a Playbook", "deprecate a Skill", "deprecate a Playbook", "remember",
		"task", fixtureClaim, "claim next", "renew", "complete", "fail", "release", "lint fix"}
	skillWrites := []string{fixturePutSkillName, "put a Skill", "deprecate a Skill"}
	otherWrites := []string{"put a Playbook", "deprecate a Playbook", "remember", "task", fixtureClaim, "claim next", "renew", "complete", "fail", "release", "lint fix"}
	cases := map[string]struct {
		scopes  []string
		refused []string // the calls the scope set may not make
	}{
		fixtureRead:    {[]string{store.ScopeRead}, everything},
		fixtureWrite:   {[]string{store.ScopeWrite}, skillWrites},
		fixtureAdmin:   {[]string{store.ScopeAdmin}, skillWrites},
		"skills":       {[]string{store.ScopeSkills}, otherWrites},
		"read+skills":  {[]string{store.ScopeRead, store.ScopeSkills}, otherWrites},
		"write+skills": {[]string{store.ScopeWrite, store.ScopeSkills}, nil},
		"admin+skills": {[]string{store.ScopeAdmin, store.ScopeSkills}, nil},
	}
	owner := token(t, svc, store.ScopeWrite, store.ScopeSkills) // makes the fixture
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			slug := strings.ReplaceAll(name, "+", "-")
			tok := token(t, svc, tc.scopes...)
			_, _, err := svc.PutConcept(t.Context(), owner, slug, "skills/plain", skill)
			require.NoError(t, err)
			_, _, err = svc.PutConcept(t.Context(), owner, slug, "notes/p", playbook)
			require.NoError(t, err)
			for _, path := range []string{taskPathA, "tasks/b"} {
				_, err = svc.TaskCreate(t.Context(), owner, slug, TaskInput{Path: path, Title: path})
				require.NoError(t, err)
			}
			_, err = svc.ClaimTask(t.Context(), owner, slug, taskPathA, "") // a task somebody else holds
			require.NoError(t, err)
			refusedByScope := func(err error) bool {
				return err != nil && errors.Is(err, ErrForbidden) && strings.Contains(err.Error(), "scope")
			}
			calls := map[string]func() error{
				fixturePutSkillName: func() error { _, _, err := svc.PutSkill(t.Context(), tok, slug, "s", "d", "b", 0); return err },
				"put a Skill": func() error {
					_, _, err := svc.PutConcept(t.Context(), tok, slug, "skills/other", strings.ReplaceAll(skill, "plain", "other"))
					return err
				},
				"put a Playbook":       func() error { _, _, err := svc.PutConcept(t.Context(), tok, slug, "notes/q", playbook); return err },
				"deprecate a Skill":    func() error { _, err := svc.DeprecateSkill(t.Context(), tok, slug, "plain", ""); return err },
				"deprecate a Playbook": func() error { _, err := svc.DeprecateConcept(t.Context(), tok, slug, "notes/p", ""); return err },
				"remember":             func() error { _, err := svc.Remember(t.Context(), tok, slug, "a note"); return err },
				"task":                 func() error { _, err := svc.TaskCreate(t.Context(), tok, slug, TaskInput{Title: "t"}); return err },
				fixtureClaim:           func() error { _, err := svc.ClaimTask(t.Context(), tok, slug, "tasks/b", ""); return err },
				"claim next":           func() error { _, err := svc.ClaimNextTask(t.Context(), tok, slug, "", ""); return err },
				"renew":                func() error { _, err := svc.RenewTask(t.Context(), tok, slug, taskPathA, ""); return err },
				"complete":             func() error { _, err := svc.CompleteTask(t.Context(), tok, slug, taskPathA, ""); return err },
				"fail":                 func() error { _, err := svc.FailTask(t.Context(), tok, slug, taskPathA, "", "x"); return err },
				"release":              func() error { _, err := svc.ReleaseTask(t.Context(), tok, slug, taskPathA, ""); return err },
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
	// A read token reads both, and search finds a skill like any current
	// concept; it writes neither.
	reader := token(t, svc, store.ScopeRead)
	_, _, err := svc.PutConcept(t.Context(), owner, "kb", "skills/plain", skill)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), owner, "kb", "notes/p", playbook)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), reader, "kb", "skills/s", skill)
	require.ErrorIs(t, err, ErrForbidden)
	named, err := svc.GetSkill(t.Context(), reader, "kb", "plain")
	require.NoError(t, err)
	assert.Equal(t, "skills/plain", named.Path)
	assert.Equal(t, "notes/p", mustGet(t, svc, reader, "kb", "notes/p").Path)
	skills, err := svc.ListSkills(t.Context(), reader, "kb")
	require.NoError(t, err)
	assert.Len(t, skills, 1)
	res, err := svc.Search(t.Context(), reader, &Query{Text: "body", Bundle: "kb"})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "skills/plain", res.Hits[0].Path, "a skill is current knowledge and is searched")
	// `skills` is a scope CreateToken accepts, and no other is.
	_, _, err = svc.CreateToken(t.Context(), fixtureAdmin, "skill-token", []string{store.ScopeSkills}, nil)
	require.NoError(t, err)
	_, _, err = svc.CreateToken(t.Context(), fixtureAdmin, "skill-token-2", []string{"skill"}, nil)
	assert.ErrorIs(t, err, ErrInvalidScope)
}

// Bundle restriction on every skill path: a foreign bundle reads as not
// found, a write into it is forbidden.
func TestSkillBundleRestriction(t *testing.T) {
	svc := newServiceFixture(t).svc
	writer := token(t, svc, store.ScopeWrite, store.ScopeSkills)
	for _, slug := range []string{fixtureAlpha, "beta"} {
		_, _, err := svc.PutSkill(t.Context(), writer, slug, "s", "d", "b", 0)
		require.NoError(t, err)
	}
	_, restricted, err := svc.CreateToken(t.Context(), fixtureAdmin, "alpha-only", []string{store.ScopeRead, store.ScopeSkills}, []string{fixtureAlpha})
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		call func() error
		want error
	}{
		fixtureGet:  {func() error { _, err := svc.GetSkill(t.Context(), restricted, "beta", "s"); return err }, ErrNoBundle},
		fixtureList: {func() error { _, err := svc.ListSkills(t.Context(), restricted, "beta"); return err }, ErrNoBundle},
		fixturePut:  {func() error { _, _, err := svc.PutSkill(t.Context(), restricted, "beta", "s", "d", "b", 0); return err }, ErrForbidden},
		"put plain": {func() error {
			_, _, err := svc.PutConcept(t.Context(), restricted, "beta", "skills/s", "---\ntype: Skill\nname: s\n---\n")
			return err
		}, ErrForbidden},
		"deprecate": {func() error { _, err := svc.DeprecateSkill(t.Context(), restricted, "beta", "s", ""); return err }, ErrNoBundle},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, tc.call(), tc.want)
		})
	}
	// Its own bundle is open to it.
	v, created, err := svc.PutSkill(t.Context(), restricted, fixtureAlpha, "s", "d", "b 2", 0)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 2, v.Version)
	// A restricted token never creates a bundle.
	_, _, err = svc.PutSkill(t.Context(), restricted, "gamma", "s", "d", "b", 0)
	require.ErrorIs(t, err, ErrForbidden)
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	assert.Len(t, bundles, 2)
}

// The scope rule applies to the concept a write replaces, not only to the
// new file: a token with `write` alone cannot put a Document over a Skill —
// the skill would be gone from skill_list while its path served the
// Document to every search, the rule defeated by deletion. A token with
// `skills` may; the other way round was refused already (a Skill needs
// `skills` whatever it replaces).
func TestASkillIsNotReplacedByAnotherTypeUnderWrite(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	skilled := token(t, svc, store.ScopeSkills, store.ScopeWrite)
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutSkill(t.Context(), skilled, f.slug, fixtureDeploy, "Deploy a service", "Run it.", 0)
	require.NoError(t, err)

	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, skillPathDeploy, "---\ntype: Document\n---\nnot a skill any more\n")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), "skills/deploy is a Skill; replacing it with a Document needs the \"skills\" scope too")
	got, err := svc.GetSkill(t.Context(), writer, f.slug, fixtureDeploy)
	require.NoError(t, err, "the skill is where it was")
	assert.Equal(t, okf.SkillType, got.Type)
	// A deprecation of the skill by the same token: the type rule of the new file.
	_, err = svc.DeprecateConcept(t.Context(), writer, f.slug, skillPathDeploy, "")
	require.ErrorIs(t, err, ErrForbidden)
	// A token with the scope may replace it — and then the path is a Document.
	_, _, err = svc.PutConcept(t.Context(), skilled, f.slug, skillPathDeploy, "---\ntype: Document\n---\nnot a skill any more\n")
	require.NoError(t, err)
	_, err = svc.GetSkill(t.Context(), skilled, f.slug, fixtureDeploy)
	require.ErrorIs(t, err, ErrNotASkill, "skill_get sees a Document where the skill was")
	list, err := svc.ListSkills(t.Context(), skilled, f.slug)
	require.NoError(t, err)
	assert.Empty(t, list)
}

// A refusal by scope names the scope and never the bundle: it is ErrForbidden
// to the layers that map an error (403, the bearer gate), and its words are
// its own. Wrapped with ErrForbidden's text, each of them used to begin "token
// may not access this bundle" (2026-12-03).
func TestScopeRefusalsNameTheScope(t *testing.T) {
	svc, _ := newService(t, nil)
	reader := token(t, svc, store.ScopeRead)
	skills := token(t, svc, store.ScopeSkills)
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"a reader cannot write", mayWrite(reader), `capsa: this token (` + reader.Name + `) has no "write" scope`},
		{"skills alone writes no other type", mayWrite(skills), `capsa: the "skills" scope alone writes Skills only`},
		{"a Skill takes the skills scope", mayPutType(reader, okf.SkillType), `capsa: writing a Skill needs the "skills" scope`},
		{"a Skill is not replaced under write alone", mayOverwriteType(reader, &store.Concept{Path: "skills/x", Type: okf.SkillType}, "Document"),
			`capsa: skills/x is a Skill; replacing it with a Document needs the "skills" scope too`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, tt.err, ErrForbidden)
			assert.Equal(t, tt.want, tt.err.Error())
			assert.NotContains(t, tt.err.Error(), "bundle")
		})
	}
}
