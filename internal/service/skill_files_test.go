package service

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

const (
	rollout = "#!/bin/sh\nexec harbor rollout\n"
	notes   = "# Rollback\n"
)

func skillFile(path, content string) SkillFileInput {
	return SkillFileInput{Path: path, Content: content}
}

func filepaths(files []SkillFileInfo) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func TestPutSkillWithFilesWritesListsReads(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	ctx := t.Context()
	sk := token(t, svc, store.ScopeSkills)
	reader := token(t, svc, store.ScopeRead)
	files := []SkillFileInput{skillFile("scripts/rollout.sh", rollout), skillFile("references/rollback.md", notes)}

	v, created, err := svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", skillDesc, skillBody, files, 0)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, 1, v.Version)
	assert.Equal(t, "skills/deploy", v.Path)
	assert.Equal(t, "---\ntype: Skill\nname: deploy\ntitle: deploy\ndescription: "+yamlValue(skillDesc)+"\n---\n\n"+skillBody+"\n", v.Content,
		"the SKILL.md is PutSkill's, files or no files")

	list, err := svc.ListSkillFiles(ctx, reader, "kb", "deploy")
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, []string{"references/rollback.md", "scripts/rollout.sh"}, filepaths(list), "path order")
	assert.Equal(t, "text/markdown", list[0].MediaType)
	assert.Equal(t, len(notes), list[0].Size)
	assert.Equal(t, hash(notes), list[0].SHA256, "the hash is of the content")
	assert.False(t, list[0].CreatedAt.IsZero())
	assert.Contains(t, mustJSON(t, list), `"path":"scripts/rollout.sh","media_type":"text/x-sh","size":`+strconv.Itoa(len(rollout))+`,"sha256":"`+hash(rollout)+`"`,
		"the listing is JSON with path, media type, size and hash")

	got, err := svc.GetSkillFile(ctx, reader, "kb", "deploy", "scripts/rollout.sh")
	require.NoError(t, err)
	assert.Equal(t, rollout, got.Content)
	assert.Equal(t, "text/x-sh", got.MediaType)
	assert.Equal(t, SkillFile{Path: "scripts/rollout.sh", MediaType: "text/x-sh", Size: len(rollout), SHA256: hash(rollout), CreatedAt: list[1].CreatedAt, Content: rollout}, *got)
	assert.Contains(t, mustJSON(t, got), `"path":"scripts/rollout.sh","media_type":"text/x-sh","size":`+strconv.Itoa(len(rollout))+`,"sha256":"`+hash(rollout)+`","created_at":"`,
		"the file is JSON with its listing")
	assert.Contains(t, mustJSON(t, got), `"content":"#!/bin/sh\nexec harbor rollout\n"}`, "and its content")

	// By path, and with a .md; an unknown file; a path that cannot be one.
	_, err = svc.GetSkillFile(ctx, reader, "kb", "skills/deploy.md", "references/rollback.md")
	require.NoError(t, err)
	_, err = svc.GetSkillFile(ctx, reader, "kb", "deploy", "scripts/missing.sh")
	assert.ErrorIs(t, err, store.ErrNotFound)
	for _, bad := range []string{"../x", "/etc/passwd", "a\\b", "scripts//x"} {
		_, err = svc.GetSkillFile(ctx, reader, "kb", "deploy", bad)
		assert.ErrorIs(t, err, ErrInvalidSkillFile, bad)
	}
	_, err = svc.GetSkillFile(ctx, reader, "kb", "nope", "x")
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.ListSkillFiles(ctx, reader, "nope", "deploy")
	assert.ErrorIs(t, err, ErrNoBundle)

	// The set is replaced as a whole; PutSkill alone leaves the files alone.
	v2, created, err := svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", skillDesc, skillBody+" More.", []SkillFileInput{skillFile("references/notes.md", "notes\n")}, 1)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 2, v2.Version)
	list, err = svc.ListSkillFiles(ctx, reader, "kb", "deploy")
	require.NoError(t, err)
	assert.Equal(t, []string{"references/notes.md"}, filepaths(list), "the previous set is gone with the write")
	writtenAt := list[0].CreatedAt
	v3, _, err := svc.PutSkill(ctx, sk, "kb", "deploy", skillDesc, skillBody+" More. Even more.", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, v3.Version)
	list, err = svc.ListSkillFiles(ctx, reader, "kb", "deploy")
	require.NoError(t, err)
	assert.Equal(t, []string{"references/notes.md"}, filepaths(list), "PutSkill alone does not touch the files")

	// The same set again: nothing is written — not re-sealed — and no audit row.
	_, _, err = svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", skillDesc, skillBody+" More. Even more.", []SkillFileInput{skillFile("references/notes.md", "notes\n")}, 0)
	require.NoError(t, err)
	list, err = svc.ListSkillFiles(ctx, reader, "kb", "deploy")
	require.NoError(t, err)
	assert.Equal(t, writtenAt, list[0].CreatedAt, "the file is the same row")

	// An empty set removes them; the listing answers an empty list, not nil.
	_, _, err = svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", skillDesc, skillBody+" More. Even more.", []SkillFileInput{}, 0)
	require.NoError(t, err)
	list, err = svc.ListSkillFiles(ctx, reader, "kb", "deploy")
	require.NoError(t, err)
	assert.Empty(t, list)
	assert.Contains(t, mustJSON(t, list), `[]`)

	// Every write of the files left its audit row; the unchanged set left none.
	rows := 0
	for _, a := range auditEntries(t, f.repo) {
		if a.Action == "skill.replace_files" && a.Path == "skills/deploy" {
			rows++
			assert.Equal(t, sk.Name, a.Actor)
		}
	}
	assert.Equal(t, 3, rows, "created, replaced, emptied")
	newest := mustAudit(t, f.repo, "skill.replace_files", "skills/deploy")
	assert.Equal(t, []any{}, mustKey(t, newest.Detail, "files"), "newest first: the empty set")
	assert.Equal(t, []any{"references/notes.md"}, mustKey(t, newest.Detail, "removed"), "and the path that went")

	// A retry completes a write whose files did not land, without a second version.
	stale, _, err := svc.PutSkill(ctx, sk, "kb", "deploy", skillDesc, "retry body", 0)
	require.NoError(t, err)
	done, created, err := svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", skillDesc, "retry body", files, 0)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, stale.Version, done.Version, "the SKILL.md was already there: no new version for the files")
	list, err = svc.ListSkillFiles(ctx, reader, "kb", "deploy")
	require.NoError(t, err)
	assert.Equal(t, []string{"references/rollback.md", "scripts/rollout.sh"}, filepaths(list))

	// expected_version: a conflict changes nothing, the files included.
	_, _, err = svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", skillDesc, skillBody, []SkillFileInput{skillFile("other.txt", "x")}, 1)
	assert.ErrorIs(t, err, ErrVersionConflict)
	list, err = svc.ListSkillFiles(ctx, reader, "kb", "deploy")
	require.NoError(t, err)
	assert.Len(t, list, 2)

	// A concept that is not a skill sits at the path; a name that is not one
	// is refused before any file is looked at.
	writer := token(t, svc, store.ScopeWrite)
	_, _, err = svc.PutConcept(ctx, writer, "kb", "skills/taken", "---\ntype: Note\n---\n")
	require.NoError(t, err)
	_, _, err = svc.PutSkillWithFiles(ctx, sk, "kb", "taken", skillDesc, skillBody, files, 0)
	assert.ErrorIs(t, err, ErrExists)
	_, _, err = svc.PutSkillWithFiles(ctx, sk, "kb", "Deploy", skillDesc, skillBody, files, 0)
	assert.ErrorIs(t, err, ErrInvalidSkill)
	_, _, err = svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", "  ", skillBody, files, 0)
	assert.ErrorIs(t, err, ErrInvalidSkill, "a description is required, files or no files")
}

// The brief's test: a bad file — binary, too large, a bad path, too many —
// refuses the whole write with the path in the error, and the concept does
// not change. Neither do the files; nothing is audited.
func TestPutSkillWithFilesRefusesABadFile(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	sk := token(t, svc, store.ScopeSkills)
	reader := token(t, svc, store.ScopeRead)
	ctx := t.Context()
	const marker = "CANARY-7b3e9c21-refused-file"
	before, _, err := svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", skillDesc, skillBody, []SkillFileInput{skillFile("scripts/rollout.sh", "v1\n")}, 0)
	require.NoError(t, err)
	stored, err := svc.ListSkillFiles(ctx, reader, "kb", "deploy")
	require.NoError(t, err)
	rows, err := f.repo.RecentAudit(ctx, 1000)
	require.NoError(t, err)
	audited := len(rows)

	many := make([]SkillFileInput, 0, okf.MaxSkillFiles+1)
	for i := range okf.MaxSkillFiles + 1 {
		many = append(many, skillFile("f"+strconv.Itoa(i)+".txt", marker))
	}
	cases := map[string]struct {
		files []SkillFileInput
		path  string // what the error must name
	}{
		"binary":               {[]SkillFileInput{skillFile("scripts/rollout.sh", "v2\n"), skillFile("images/diag.png", "\x89PNG\r\n\x1a\n"+marker)}, "images/diag.png"},
		"a NUL byte":           {[]SkillFileInput{skillFile("a.txt", marker+"\x00")}, "a.txt"},
		"invalid UTF-8":        {[]SkillFileInput{skillFile("a.txt", marker+"\xe9")}, "a.txt"},
		"too large":            {[]SkillFileInput{skillFile("big.txt", strings.Repeat("a", okf.MaxSkillFileSize+1))}, "big.txt"},
		"escapes the folder":   {[]SkillFileInput{skillFile("../"+marker, "x")}, "../" + marker},
		"absolute":             {[]SkillFileInput{skillFile("/etc/"+marker, "x")}, "/etc/" + marker},
		"a backslash":          {[]SkillFileInput{skillFile("a\\b.txt", "x")}, "a\\b.txt"},
		"not in normal form":   {[]SkillFileInput{skillFile("./a.txt", "x")}, "./a.txt"},
		"too many":             {many, "f64.txt"},
		"only by case":         {[]SkillFileInput{skillFile("README.md", "a"), skillFile("readme.md", "b")}, "readme.md"},
		"the skill's own file": {[]SkillFileInput{skillFile("SKILL.md", "x")}, "SKILL.md"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := svc.PutSkillWithFiles(ctx, sk, "kb", "deploy", skillDesc, marker+" body", tc.files, 0)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidSkillFile)
			assert.Contains(t, err.Error(), tc.path, "the path is in the error")
			assert.NotContains(t, err.Error(), marker+" body", "the content never is")
			assert.NotContains(t, err.Error(), "v2")

			got, err := svc.GetSkill(ctx, reader, "kb", "deploy")
			require.NoError(t, err)
			assert.Equal(t, before.Version, got.Version, "the concept did not change")
			assert.Equal(t, before.Content, got.Content)
			list, err := svc.ListSkillFiles(ctx, reader, "kb", "deploy")
			require.NoError(t, err)
			assert.Equal(t, stored, list, "and neither did the files")
			rows, err := f.repo.RecentAudit(ctx, 1000)
			require.NoError(t, err)
			assert.Len(t, rows, audited, "nothing was written, so nothing was audited")
		})
	}
	// A refused write of a new skill leaves no bundle behind.
	_, _, err = svc.PutSkillWithFiles(ctx, sk, "fresh", "deploy", skillDesc, skillBody, []SkillFileInput{skillFile("a.png", "\x89PNG")}, 0)
	assert.ErrorIs(t, err, ErrInvalidSkillFile)
	bundles, err := svc.ListBundles(ctx)
	require.NoError(t, err)
	assert.Len(t, bundles, 1, "kb only")
}

// Writing needs the skills scope (write alone does not imply it, admin does
// not either); reading is for every read token; and the bundle restriction
// holds on every path — a foreign bundle reads as not found, a write into it
// is forbidden.
func TestSkillFileScopesAndBundles(t *testing.T) {
	svc := newServiceFixture(t).svc
	files := []SkillFileInput{skillFile("a.txt", "a\n")}
	cases := map[string]struct {
		scopes []string
		write  bool
	}{
		"read":         {[]string{store.ScopeRead}, false},
		"write":        {[]string{store.ScopeWrite}, false},
		"admin":        {[]string{store.ScopeAdmin}, false},
		"skills":       {[]string{store.ScopeSkills}, true},
		"read+skills":  {[]string{store.ScopeRead, store.ScopeSkills}, true},
		"write+skills": {[]string{store.ScopeWrite, store.ScopeSkills}, true},
		"all":          {[]string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin, store.ScopeSkills}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			slug := strings.ReplaceAll(name, "+", "-")
			tok := token(t, svc, tc.scopes...)
			_, _, err := svc.PutSkillWithFiles(t.Context(), tok, slug, "s", skillDesc, skillBody, files, 0)
			if !tc.write {
				assert.ErrorIs(t, err, ErrForbidden)
				return
			}
			require.NoError(t, err)
			list, err := svc.ListSkillFiles(t.Context(), tok, slug, "s")
			require.NoError(t, err)
			assert.Len(t, list, 1)
		})
	}

	owner := token(t, svc, store.ScopeWrite, store.ScopeSkills)
	ctx := t.Context()
	for _, slug := range []string{"alpha", "beta"} {
		_, _, err := svc.PutSkillWithFiles(ctx, owner, slug, "s", skillDesc, skillBody, files, 0)
		require.NoError(t, err)
	}
	_, restricted, err := svc.CreateToken(ctx, "admin", "alpha-only", []string{store.ScopeRead, store.ScopeSkills}, []string{"alpha"})
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		call func() error
		want error
	}{
		"list": {func() error { _, err := svc.ListSkillFiles(ctx, restricted, "beta", "s"); return err }, ErrNoBundle},
		"get":  {func() error { _, err := svc.GetSkillFile(ctx, restricted, "beta", "s", "a.txt"); return err }, ErrNoBundle},
		"put": {func() error {
			_, _, err := svc.PutSkillWithFiles(ctx, restricted, "beta", "s", skillDesc, skillBody, files, 0)
			return err
		}, ErrForbidden},
		"fresh": {func() error {
			_, _, err := svc.PutSkillWithFiles(ctx, restricted, "gamma", "s", skillDesc, skillBody, files, 0)
			return err
		}, ErrForbidden},
	} {
		t.Run("restricted "+name, func(t *testing.T) {
			assert.ErrorIs(t, tc.call(), tc.want)
		})
	}
	// Its own bundle is open to it.
	_, _, err = svc.PutSkillWithFiles(ctx, restricted, "alpha", "s", skillDesc, skillBody+" 2", files, 0)
	require.NoError(t, err)
	bundles, err := svc.ListBundles(ctx)
	require.NoError(t, err)
	assert.Len(t, bundles, 6, "the four tokens that may write made a bundle each, and alpha and beta; a restricted token never creates one")
}

// Nothing of a skill's files is readable in the database: a file's content
// is a content column, sealed like the SKILL.md.
func TestSkillFilesSealed(t *testing.T) {
	key := sha256.Sum256([]byte("skill files key"))
	box, err := store.NewBox(key[:])
	require.NoError(t, err)
	pool := testdb.New(t)
	repo := store.New(pool)
	repo.SetBox(box)
	svc := New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	const marker = "CANARY-5d84ee17-skill-file-content"
	sk := token(t, svc, store.ScopeSkills)
	_, _, err = svc.PutSkillWithFiles(t.Context(), sk, "sealed", "deploy", "When to use "+marker, marker+" body", []SkillFileInput{
		skillFile("references/notes.md", marker+" reference"),
		skillFile("scripts/run.sh", "#!/bin/sh\necho "+marker+"\n"),
	}, 0)
	require.NoError(t, err)
	assertNoPlaintext(t, pool, marker)
	reader := token(t, svc, store.ScopeRead)
	got, err := svc.GetSkillFile(t.Context(), reader, "sealed", "deploy", "scripts/run.sh")
	require.NoError(t, err)
	assert.Equal(t, "#!/bin/sh\necho "+marker+"\n", got.Content, "sealed in the database, plaintext through the read path")
	var content string
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT content FROM memory_skill_files WHERE path = 'scripts/run.sh'`).Scan(&content))
	assert.True(t, strings.HasPrefix(content, "enc1:"), "the database holds the sealed form")
}

// skillsFixture is the directory of Agent Skills under testdata.
func skillsFixture(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../testdata/skills")
	require.NoError(t, err)
	return dir
}

// tree reads a directory into slash paths → content.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(raw)
		return nil
	}))
	return out
}

// copyTree copies a directory, files and folders only (no links).
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	for rel, content := range tree(t, src) {
		p := filepath.Join(dst, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
}

// stored is what the fixture's SKILL.md becomes once stored: itself when it
// declares `type: Skill`, itself with that one line added when it does not.
func stored(skmd string) string {
	if strings.HasPrefix(skmd, "---\ntype: Skill\n") {
		return skmd
	}
	return strings.Replace(skmd, "---\n", "---\ntype: Skill\n", 1)
}

// The round trip is the proof: a skills directory comes in whole — every
// file byte for byte, sealed with its skill — and goes back out as the same
// folders; a SKILL.md that had no `type` differs by that one line.
func TestSkillsRoundTrip(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	ctx := t.Context()
	reader := token(t, svc, store.ScopeRead)
	src := skillsFixture(t)
	source := tree(t, src)
	require.Len(t, source, 10, "three SKILL.md, six files, a README")

	st, err := svc.ImportSkills(ctx, "cli", src, "harbor", false)
	require.NoError(t, err)
	assert.Equal(t, SkillImportStats{Skills: 3, Created: 3, Files: 6, Pending: 3}, *st, "three SKILL.md bodies chunked, each one piece")
	assert.Contains(t, mustJSON(t, st), `"skills":3,"created":3,"updated":0,"unchanged":0,"removed":0,"files":6,`)

	// Every file of every folder is stored, byte for byte, under its skill.
	for rel, content := range source {
		folder, rest, found := strings.Cut(rel, "/")
		if !found || rest == okf.SkillFileName {
			continue // the README, and the SKILL.md files: checked below
		}
		got, err := svc.GetSkillFile(ctx, reader, "harbor", folder, rest)
		require.NoError(t, err, rel)
		assert.Equal(t, content, got.Content, rel)
		assert.Equal(t, len(content), got.Size, rel)
	}
	skills, err := svc.ListSkills(ctx, reader, "harbor")
	require.NoError(t, err)
	require.Len(t, skills, 3)
	assert.Equal(t, []string{"deploy", "release-notes", "triage"}, []string{skills[0].Name, skills[1].Name, skills[2].Name}, "path order, the name from the frontmatter else the folder")
	for _, name := range []string{"deploy", "release-notes", "triage"} {
		got := mustGet(t, svc, reader, "harbor", "skills/"+name)
		assert.Equal(t, stored(source[name+"/"+okf.SkillFileName]), got.Content, name)
		assert.Equal(t, okf.SkillType, got.Type)
		assert.Equal(t, 1, got.Version)
	}
	assert.Equal(t, "Roll a release of the Harbor stack out, canary first. Use when a release has to go out, or when a rollout has to be undone.",
		mustGet(t, svc, reader, "harbor", "skills/deploy").Description, "the description is the frontmatter's")
	list, err := svc.ListSkillFiles(ctx, reader, "harbor", "triage")
	require.NoError(t, err)
	assert.Equal(t, []string{"assets/.env.example", "assets/template.md", "references/deep/severity.md"}, filepaths(list))
	audit := mustAudit(t, f.repo, "bundle.import_skills", src)
	assert.Equal(t, float64(6), mustKey(t, audit.Detail, "files"), "the import is audited with its counts")

	// Export: every file byte for byte; a SKILL.md without a type by one line.
	out := filepath.Join(t.TempDir(), "harbor-skills")
	skillsWritten, filesWritten, err := svc.ExportSkills(ctx, "harbor", out, false)
	require.NoError(t, err)
	assert.Equal(t, 3, skillsWritten)
	assert.Equal(t, 6, filesWritten)
	exported := tree(t, out)
	require.Len(t, exported, len(source)-1, "the README is not a skill and does not travel")
	for rel, content := range exported {
		want := source[rel]
		if strings.HasSuffix(rel, "/"+okf.SkillFileName) {
			want = stored(want)
		}
		assert.Equal(t, want, content, rel)
	}
	assert.Equal(t, source["deploy/"+okf.SkillFileName], exported["deploy/"+okf.SkillFileName], "byte-identical when it already had the type")
	assert.NotContains(t, source["triage/"+okf.SkillFileName], "type: Skill")
	assert.Contains(t, exported["triage/"+okf.SkillFileName], "---\ntype: Skill\nname: triage\n", "otherwise exactly one line more")
	info, err := os.Stat(filepath.Join(out, "deploy", "scripts", "rollout.sh"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "export is plaintext: files private to the owner")

	// A re-import changes nothing: no version, no file written.
	st, err = svc.ImportSkills(ctx, "cli", src, "harbor", true)
	require.NoError(t, err)
	assert.Equal(t, SkillImportStats{Skills: 3, Unchanged: 3, Files: 6, Pending: 3}, *st)
	assert.Equal(t, 1, mustGet(t, svc, reader, "harbor", "skills/deploy").Version)

	// A changed file is stored under an unchanged SKILL.md (no version); a
	// changed SKILL.md is a version; a removed folder goes only with prune.
	work := filepath.Join(t.TempDir(), "work")
	copyTree(t, src, work)
	require.NoError(t, os.WriteFile(filepath.Join(work, "triage", "assets", "template.md"), []byte("A changed template.\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(work, "deploy", "SKILL.md"), []byte(source["deploy/SKILL.md"]+"Tag twice.\n"), 0o600))
	require.NoError(t, os.RemoveAll(filepath.Join(work, "release-notes")))
	st, err = svc.ImportSkills(ctx, "cli", work, "harbor", false)
	require.NoError(t, err)
	assert.Equal(t, SkillImportStats{Skills: 2, Updated: 1, Unchanged: 1, Files: 6, Pending: 3}, *st,
		"deploy's new body is one new pending chunk in place of its old one")
	got, err := svc.GetSkillFile(ctx, reader, "harbor", "triage", "assets/template.md")
	require.NoError(t, err)
	assert.Equal(t, "A changed template.\n", got.Content)
	assert.Equal(t, 1, mustGet(t, svc, reader, "harbor", "skills/triage").Version, "the SKILL.md did not change: no version")
	assert.Equal(t, 2, mustGet(t, svc, reader, "harbor", "skills/deploy").Version)
	skills, err = svc.ListSkills(ctx, reader, "harbor")
	require.NoError(t, err)
	assert.Len(t, skills, 3, "still there without prune")
	st, err = svc.ImportSkills(ctx, "cli", work, "harbor", true)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Removed)
	_, err = svc.GetSkill(ctx, reader, "harbor", "release-notes")
	assert.ErrorIs(t, err, store.ErrNotFound)
	skills, err = svc.ListSkills(ctx, reader, "harbor")
	require.NoError(t, err)
	assert.Len(t, skills, 2)

	// A pruned skill takes its files with it.
	require.NoError(t, os.RemoveAll(filepath.Join(work, "triage")))
	st, err = svc.ImportSkills(ctx, "cli", work, "harbor", true)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Removed)
	b, err := svc.bundle(ctx, "harbor")
	require.NoError(t, err)
	rows, err := f.repo.ListSkillFileContents(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, rows, 3, "deploy's three files, and nothing of the two pruned skills")
	for _, r := range rows {
		assert.Equal(t, "skills/deploy", r.ConceptPath)
	}
}

// What an import refuses, and what it leaves behind: nothing.
func TestImportSkillsRefuses(t *testing.T) {
	svc := newServiceFixture(t).svc
	ctx := t.Context()
	src := skillsFixture(t)
	bundles := func() int {
		list, err := svc.ListBundles(ctx)
		require.NoError(t, err)
		return len(list)
	}
	_, err := svc.ImportSkills(ctx, "cli", src, "Bad Slug", false)
	assert.ErrorIs(t, err, ErrInvalidPath)
	_, err = svc.ImportSkills(ctx, "cli", filepath.Join(src, "missing"), "kb", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read skills directory")
	assert.Zero(t, bundles(), "nothing is created for a refused import")

	// One binary file in the last folder refuses the whole import by path.
	work := filepath.Join(t.TempDir(), "binary")
	copyTree(t, src, work)
	require.NoError(t, os.WriteFile(filepath.Join(work, "triage", "assets", "diagram.png"), []byte("\x89PNG\r\n\x1a\n"), 0o600))
	_, err = svc.ImportSkills(ctx, "cli", work, "kb", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "skill folder triage")
	assert.Contains(t, err.Error(), "assets/diagram.png")
	assert.Contains(t, err.Error(), "not text")
	assert.Zero(t, bundles(), "not even the bundle: everything is read before anything is stored")

	// A symbolic link where a skill folder should be is refused, never followed.
	link := filepath.Join(t.TempDir(), "link")
	copyTree(t, src, link)
	require.NoError(t, os.Symlink(src+"/deploy", filepath.Join(link, "linked")))
	_, err = svc.ImportSkills(ctx, "cli", link, "kb", false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "linked: a symbolic link is not a skill folder")
	assert.Zero(t, bundles())

	// Two folders of one skill name; a folder whose skill is a reserved filename.
	dup := filepath.Join(t.TempDir(), "dup")
	copyTree(t, src, dup)
	require.NoError(t, os.MkdirAll(filepath.Join(dup, "zz"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dup, "zz", okf.SkillFileName), []byte(tree(t, src)["triage/SKILL.md"]), 0o600))
	_, err = svc.ImportSkills(ctx, "cli", dup, "kb", false)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidSkill)
	assert.Contains(t, err.Error(), "two skill folders hold a skill named triage: triage and zz")
	reserved := filepath.Join(t.TempDir(), "reserved")
	copyTree(t, src, reserved)
	require.NoError(t, os.MkdirAll(filepath.Join(reserved, "log"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(reserved, "log", okf.SkillFileName), []byte("---\ndescription: The harbor log.\n---\n"), 0o600))
	_, err = svc.ImportSkills(ctx, "cli", reserved, "kb", false)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidSkill)
	assert.Contains(t, err.Error(), "skill folder log is named \"log\", a reserved filename")
	assert.Zero(t, bundles())

	// A skill of that name under another path: the name is unique in a bundle.
	_, err = svc.ImportSkills(ctx, "cli", src, "kb", false)
	require.NoError(t, err)
	owner := token(t, svc, store.ScopeWrite, store.ScopeSkills)
	_, _, err = svc.PutConcept(ctx, owner, "kb", "legacy/SKILL", "---\ntype: Skill\nname: roll\ndescription: imported before\n---\n")
	require.NoError(t, err)
	more := filepath.Join(t.TempDir(), "more")
	require.NoError(t, os.MkdirAll(filepath.Join(more, "roll"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(more, "roll", okf.SkillFileName), []byte("---\nname: roll\ndescription: d\n---\n"), 0o600))
	_, err = svc.ImportSkills(ctx, "cli", more, "kb", true)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrExists)
	assert.Contains(t, err.Error(), "legacy/SKILL")
	_, err = svc.GetConcept(ctx, owner, "kb", "skills/roll")
	assert.ErrorIs(t, err, store.ErrNotFound, "nothing of the refused import was stored (the skill under the other path is still found by that name)")
	// With prune, a refused import removes nothing either: the three skills
	// of the fixture and the one under another path all stand.
	skills, err := svc.ListSkills(ctx, owner, "kb")
	require.NoError(t, err)
	assert.Len(t, skills, 4)
}

// An existing bundle keeps its title and its description through a skills
// import; a new one takes the slug for its title.
func TestImportSkillsIntoAnExistingBundle(t *testing.T) {
	svc := newServiceFixture(t).svc
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", "kb", "Runbooks", "How we run things")
	require.NoError(t, err)
	st, err := svc.ImportSkills(ctx, "cli", skillsFixture(t), "kb", false)
	require.NoError(t, err)
	assert.Equal(t, 3, st.Skills)
	b, err := svc.repo.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, "Runbooks", b.Title)
	assert.Equal(t, "How we run things", b.Description)
	_, err = svc.repo.GetBundle(ctx, "fresh")
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.ImportSkills(ctx, "cli", skillsFixture(t), "fresh", false)
	require.NoError(t, err)
	b, err = svc.repo.GetBundle(ctx, "fresh")
	require.NoError(t, err)
	assert.Equal(t, "fresh", b.Title)

	// A skill written through skill_put exports as a folder too.
	out := t.TempDir()
	skillsWritten, _, err := svc.ExportSkills(ctx, "fresh", out, false)
	require.NoError(t, err)
	assert.Equal(t, 3, skillsWritten)
}

// An export writes into an empty directory or not at all, unless told to;
// a skill that cannot be a folder refuses it before anything is written; a
// symbolic link in the directory cannot direct a write outside it.
func TestExportSkillsRefuses(t *testing.T) {
	svc := newServiceFixture(t).svc
	ctx := t.Context()
	src := skillsFixture(t)
	_, err := svc.ImportSkills(ctx, "cli", src, "harbor", false)
	require.NoError(t, err)

	// A directory that is not empty: refused, and left as it was.
	kept := filepath.Join(t.TempDir(), "kept")
	require.NoError(t, os.MkdirAll(kept, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(kept, "mine.txt"), []byte("keep me"), 0o600))
	_, _, err = svc.ExportSkills(ctx, "harbor", kept, false)
	require.ErrorIs(t, err, ErrDirNotEmpty)
	assert.Contains(t, err.Error(), "holds 1 entries and nothing was written")
	entries, err := os.ReadDir(kept)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
	// Told to: it writes, and leaves what was there.
	skillsWritten, _, err := svc.ExportSkills(ctx, "harbor", kept, true)
	require.NoError(t, err)
	assert.Equal(t, 3, skillsWritten)
	keptBytes, err := os.ReadFile(filepath.Join(kept, "mine.txt"))
	require.NoError(t, err)
	assert.Equal(t, "keep me", string(keptBytes))
	_, _, err = svc.ExportSkills(ctx, "nope", t.TempDir(), false)
	assert.ErrorIs(t, err, ErrNoBundle)
	// A directory where a file stands in its place.
	inTheWay := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(inTheWay, []byte("x"), 0o600))
	_, _, err = svc.ExportSkills(ctx, "harbor", inTheWay, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "export skills:")

	// Two skills of one name refuse the export; so does a skill whose name is
	// not a skill name; nothing is written either time, not even the directory.
	owner := token(t, svc, store.ScopeWrite, store.ScopeSkills)
	fresh := filepath.Join(t.TempDir(), "fresh")
	_, _, err = svc.PutConcept(ctx, owner, "harbor", "tools/y", "---\ntype: Skill\nname: deploy\ndescription: d\n---\n")
	require.NoError(t, err)
	_, _, err = svc.ExportSkills(ctx, "harbor", fresh, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrExists)
	assert.Contains(t, err.Error(), "two skills are named deploy: skills/deploy and tools/y")
	_, _, err = svc.PutConcept(ctx, owner, "harbor", "tools/y", "---\ntype: Skill\nname: y\ndescription: d\n---\n")
	require.NoError(t, err, "renamed: the export passes that skill")
	_, _, err = svc.PutConcept(ctx, owner, "harbor", "tools/x", "---\ntype: Skill\nname: Not A Name\ndescription: d\n---\n")
	require.NoError(t, err)
	_, _, err = svc.ExportSkills(ctx, "harbor", fresh, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidSkill)
	assert.Contains(t, err.Error(), "tools/x cannot be written as a folder")
	_, err = os.Stat(fresh)
	assert.True(t, os.IsNotExist(err), "nothing was written, not even the directory")

	// A symbolic link left in the directory is not followed.
	_, err = svc.ImportSkills(ctx, "cli", src, "links", false)
	require.NoError(t, err)
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	out := filepath.Join(base, "out")
	for _, d := range []string{outside, out} {
		require.NoError(t, os.MkdirAll(d, 0o750))
	}
	require.NoError(t, os.Symlink(outside, filepath.Join(out, "triage")))
	_, _, err = svc.ExportSkills(ctx, "links", out, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "path escapes")
	_, statErr := os.Stat(filepath.Join(outside, okf.SkillFileName))
	assert.True(t, os.IsNotExist(statErr), "nothing was written outside the directory")
}

// A skill and its files are one transaction: a files write whose audit row
// cannot be written takes the SKILL.md back with it — where two commits
// left the new SKILL.md stored and the files not. A failure in the files
// leaves nothing: no version, no skill.
func TestPutSkillWithFilesIsOneTransaction(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	_, plain, err := svc.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeSkills}, nil)
	require.NoError(t, err)
	// A token whose id the audit row cannot carry: written around the
	// service, since the store creates ids.
	broken := *plain
	broken.ID = "not a uuid"
	_, _, err = svc.PutSkillWithFiles(t.Context(), &broken, "kb", "deploy", skillDesc, skillBody, []SkillFileInput{skillFile("run.sh", "echo run\n")}, 0)
	require.Error(t, err)
	_, _, err = svc.PutSkillWithFiles(t.Context(), plain, "kb", "deploy", skillDesc, skillBody, []SkillFileInput{skillFile("run.sh", "echo run\n")}, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, mustGet(t, svc, plain, "kb", "skills/deploy").Version, "the first call left no version behind")
}

// The files of a skill are in the change feed: each write of them is a
// skill.replace_files row after the skill's own, naming the skill's path
// and — in the detail — the files' relative paths with their content hashes
// and the paths that went, and never a byte of a file. An import of a
// skills directory is one row of the whole bundle, as a bundle's import is.
func TestSkillFilesAreInTheFeed(t *testing.T) {
	svc, repo, _ := sealedService(t, nil)
	sk := token(t, svc, store.ScopeSkills, store.ScopeRead)
	files := []SkillFileInput{skillFile("scripts/rollout.sh", rollout), skillFile("references/rollback.md", notes)}
	_, _, err := svc.PutSkillWithFiles(t.Context(), sk, "kb", "deploy", skillDesc, skillBody, files, 0)
	require.NoError(t, err)
	page, err := svc.Changes(t.Context(), sk, new(int64(0)), "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 2)
	// One transaction: the files' row and the skill's, the skill's last —
	// it is the write's last statement — so the files' has the lower id.
	assert.Equal(t, []string{"skill.replace_files", "skill.put"}, kinds(page))
	assert.Equal(t, "skills/deploy", page.Changes[0].Path)
	assert.Equal(t, sk.Name, page.Changes[0].Actor)
	var detail struct {
		Changed bool                  `json:"changed"`
		Files   []store.SkillFileInfo `json:"files"`
		Removed []string              `json:"removed"`
	}
	require.NoError(t, json.Unmarshal(mustAudit(t, repo, "skill.replace_files", "skills/deploy").Detail, &detail))
	assert.True(t, detail.Changed)
	assert.ElementsMatch(t, []store.SkillFileInfo{{Path: "scripts/rollout.sh", SHA256: hash(rollout)}, {Path: "references/rollback.md", SHA256: hash(notes)}},
		[]store.SkillFileInfo{{Path: detail.Files[0].Path, SHA256: detail.Files[0].SHA256}, {Path: detail.Files[1].Path, SHA256: detail.Files[1].SHA256}})
	assert.Empty(t, detail.Removed)
	assert.NotContains(t, string(mustAudit(t, repo, "skill.replace_files", "skills/deploy").Detail), "harbor rollout", "never a byte of a file")
	// A set with one file gone: the row names what went.
	_, _, err = svc.PutSkillWithFiles(t.Context(), sk, "kb", "deploy", skillDesc, skillBody, files[:1], 0)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(mustAudit(t, repo, "skill.replace_files", "skills/deploy").Detail, &detail))
	assert.Equal(t, []string{"references/rollback.md"}, detail.Removed)
	// The same set again: the files write no row of their own. (The put of
	// the unchanged SKILL.md still records its no-op row, hidden from the feed.)
	count := func() int {
		n := 0
		for _, a := range auditEntries(t, repo) {
			if a.Action == "skill.replace_files" {
				n++
			}
		}
		return n
	}
	before := count()
	_, _, err = svc.PutSkillWithFiles(t.Context(), sk, "kb", "deploy", skillDesc, skillBody, files[:1], 0)
	require.NoError(t, err)
	assert.Equal(t, before, count())

	// An import of a skills directory: one row of the whole bundle, with no
	// path — the directory is not a concept.
	page, err = svc.Changes(t.Context(), sk, new(page.Next), "", 0)
	require.NoError(t, err)
	_, err = svc.ImportSkills(t.Context(), "cli", "../../testdata/skills", "kb", false)
	require.NoError(t, err)
	page, err = svc.Changes(t.Context(), sk, new(page.Next), "", 0)
	require.NoError(t, err)
	require.NotEmpty(t, page.Changes)
	last := page.Changes[len(page.Changes)-1]
	assert.Equal(t, "bundle.import_skills", last.Kind)
	assert.Empty(t, last.Path, "the directory is not a concept")
	assert.Equal(t, "cli", last.Actor)
}

// An import of a skills directory is one transaction: while its audit row
// waits for a lock another write holds, nothing of it is visible — not a
// SKILL.md, not a file — where statement-by-statement commits showed the
// first folders stored and the last not.
func TestImportSkillsIsOneTransaction(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", f.slug, "", "")
	require.NoError(t, err)
	sk := token(t, svc, store.ScopeSkills)
	// A transaction with its audit row written, held open: the import's
	// own row waits for the lock it holds.
	held, release, heldDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	free := releaseOnce(t, release)
	go func() {
		heldDone <- f.repo.InTx(ctx, func(tx *store.Repo) error {
			if err := tx.Audit(ctx, "", "holder", "bundle.lint_fix", "", "", nil); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	done := make(chan error, 1)
	go func() {
		_, err := svc.ImportSkills(ctx, "cli", "../../testdata/skills", f.slug, false)
		done <- err
	}()
	// the import is blocked on the audit lock: wait until it really is
	require.Eventually(t, func() bool {
		var waiting int
		require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&waiting))
		return waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "the import must wait for the audit lock")
	list, err := svc.ListSkills(ctx, sk, f.slug)
	require.NoError(t, err)
	assert.Empty(t, list, "nothing of it is visible while its row waits")
	free()
	require.NoError(t, <-heldDone)
	require.NoError(t, <-done)
	list, err = svc.ListSkills(ctx, sk, f.slug)
	require.NoError(t, err)
	assert.Len(t, list, 3, "and all of it is once the row landed")
}
