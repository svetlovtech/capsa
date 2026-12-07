package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// The store spells the Skill type for its statements; okf is where it is
// defined, and the change feed lists the files' action. They must not drift.
func TestSkillFileVocabulary(t *testing.T) {
	assert.Equal(t, okf.SkillType, skillType)
	assert.Contains(t, changeActions, skillFilesAction)
}

// skill is a Skill concept as the service builds one.
func skill(bundleID, path, body string) *Concept {
	c := concept(bundleID, path, body)
	c.Type, c.Frontmatter = skillType, []byte(`{"type":"Skill"}`)
	return c
}

// fileSet is a set of text files whose content names its path.
func fileSet(paths ...string) []SkillFileInput {
	out := make([]SkillFileInput, 0, len(paths))
	for _, p := range paths {
		out = append(out, SkillFileInput{Path: p, MediaType: mimeTextPlain, Content: "content of " + p})
	}
	return out
}

// sha256Of is the hex SHA-256 of a content — what the store computes.
func sha256Of(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// pathsOfFiles is a listing's paths, in its order.
func pathsOfFiles(files []SkillFileInfo) []string {
	out := make([]string, len(files))
	for i := range files {
		out[i] = files[i].Path
	}
	return out
}

// actions are the audit rows' actions, newest first as they come.
func actions(rows []AuditEntry) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Action
	}
	return out
}

// bigFile is a file whose content exercises the wire: UTF-8 of one, two and
// three bytes, control characters, the bytes JSON escapes, a backslash and
// quotes — size bytes of it, cut where it lands.
func bigFile(path string, size int) SkillFileInput {
	const pattern = "héllo мир 世界 <b>&\"x\"\x01\x1f\x7f\t\n\r\\ end; "
	return SkillFileInput{Path: path, MediaType: mimeTextPlain, Content: strings.Repeat(pattern, size/len(pattern)+1)[:size]}
}

// A skill and three files from ONE request: each file a node behind a
// HAS_FILE edge with its path, media type, size, the content's sha256 and
// the content; the listing in path order though written out of order; two
// rows, the files' first; and a detail that holds fingerprints, never a
// byte of a file. A file of the wire's whole vocabulary comes back as it
// went.
func TestSkillWithThreeFilesInOneRequest(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	large := bigFile("references/big.md", 1<<20)
	files := []SkillFileInput{
		{Path: "scripts/run.sh", MediaType: "text/x-sh", Content: "echo run\n"},
		large,
		{Path: "assets/logo.svg", MediaType: "image/svg+xml", Content: "<svg/>\n"},
	}
	audit := AuditRow{TokenID: tokenTok, Actor: actorAgent, Action: actionSkillPut}
	res, err := r.PutSkillWithFiles(ctx, skill(b.ID, "skills/triage", "the triage skill"), actorAgent, files, WriteOptions{Audit: &audit})
	require.NoError(t, err)
	assert.True(t, res.Created)
	assert.Equal(t, 1, res.Version)
	require.NotNil(t, res.Files, "the same request answers the files")
	assert.Equal(t, &SkillsAudit{Written: 3}, res.Files)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept))
	assert.Equal(t, int64(3), countNodes(ctx, t, r, helixdb.LabelSkillFile))
	assert.Equal(t, int64(3), countEdges(ctx, t, r, helixdb.EdgeHasFile))

	list, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)
	require.Len(t, list, 3)
	assert.Equal(t, []string{"assets/logo.svg", "references/big.md", "scripts/run.sh"}, pathsOfFiles(list), "path order, not the write's")
	byPath := map[string]SkillFileInput{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	for i := range list {
		want := byPath[list[i].Path]
		assert.Equal(t, want.MediaType, list[i].MediaType, list[i].Path)
		assert.Equal(t, len(want.Content), list[i].Size, list[i].Path)
		assert.Equal(t, sha256Of(want.Content), list[i].SHA256, list[i].Path)
		assert.WithinDuration(t, time.Now(), list[i].CreatedAt, time.Minute, "the server's clock")
	}
	got, err := r.GetSkillFile(ctx, res.ID, "references/big.md")
	require.NoError(t, err)
	assert.Equal(t, large.Content, got.Content, "byte for byte")
	assert.Equal(t, res.ID, got.ConceptID)
	assert.Equal(t, "scripts/run.sh", mustFile(t, r, res.ID, "scripts/run.sh").Path)

	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2, "the skill and its files: one request, two rows")
	assert.Equal(t, []string{actionSkillPut, skillFilesAction}, actions(rows), "the files' row first, newest last")
	assert.Equal(t, true, auditDetail(t, &rows[1])[extraChanged])
	assert.JSONEq(t, `{"changed":true,"files":[
		{"path":"assets/logo.svg","sha256":"`+sha256Of("<svg/>\n")+`"},
		{"path":"references/big.md","sha256":"`+sha256Of(large.Content)+`"},
		{"path":"scripts/run.sh","sha256":"`+sha256Of("echo run\n")+`"}]}`, string(rows[1].Detail))
}

// mustFile reads one file of a skill, or fails the test.
func mustFile(t *testing.T, r *Repo, conceptID int64, path string) *SkillFile {
	t.Helper()
	f, err := r.GetSkillFile(t.Context(), conceptID, path)
	require.NoError(t, err)
	return f
}

// One of three files changed under an unchanged SKILL.md, and one dropped:
// every file is a new node (the set is whole), none is left behind, the
// version does not move, and the rows are the files' first, then the
// skill's own — saying the skill changed nothing.
func TestSkillFileReplaced(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	sk := skill(b.ID, "skills/triage", "the triage skill")
	audit := AuditRow{Actor: actorAgent, Action: actionSkillPut}
	res, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(pathAMD, pathBMD, "d.txt"), WriteOptions{Audit: &audit})
	require.NoError(t, err)
	before, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)

	changed := []SkillFileInput{fileSet(pathAMD)[0], {Path: pathBMD, MediaType: mimeTextPlain, Content: "rewritten"}}
	res, err = r.PutSkillWithFiles(ctx, sk, actorAgent, changed, WriteOptions{Audit: &audit})
	require.NoError(t, err)
	assert.False(t, res.Changed, "the SKILL.md did not change")
	assert.Equal(t, 1, res.Version, "no version for the files alone")
	assert.Equal(t, &SkillsAudit{Written: 2, Removed: []string{"d.txt"}}, res.Files)
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelSkillFile), "no node left behind")
	assert.Equal(t, int64(2), countEdges(ctx, t, r, helixdb.EdgeHasFile))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelVersion))

	after, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{pathAMD, pathBMD}, pathsOfFiles(after))
	oldIDs := map[int64]bool{}
	for _, f := range before {
		oldIDs[f.ID] = true
	}
	for _, f := range after {
		assert.False(t, oldIDs[f.ID], "file %s is a new node: the set is written whole", f.Path)
	}
	assert.Equal(t, "rewritten", mustFile(t, r, res.ID, pathBMD).Content)
	assert.Equal(t, sha256Of("rewritten"), after[1].SHA256)
	_, err = r.GetSkillFile(ctx, res.ID, "d.txt")
	require.ErrorIs(t, err, ErrNotFound, "the dropped file is gone")

	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 4)
	assert.Equal(t, []string{actionSkillPut, skillFilesAction, actionSkillPut, skillFilesAction}, actions(rows),
		"each write: the files' row, then the skill's own saying it changed nothing")
	assert.Equal(t, false, auditDetail(t, &rows[0])[extraChanged])
	detail := auditDetail(t, &rows[1])
	assert.Equal(t, []any{"d.txt"}, detail["removed"])
	assert.Equal(t, true, detail[extraChanged])

	// An empty set removes every file, and its row says so with `files: []`
	// — an empty list, never null — and the paths that went.
	res, err = r.PutSkillWithFiles(ctx, sk, actorAgent, nil, WriteOptions{Audit: &audit})
	require.NoError(t, err)
	assert.Equal(t, &SkillsAudit{Removed: []string{pathAMD, pathBMD}}, res.Files)
	assert.Empty(t, mustFileList(t, r, res.ID))
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 6)
	assert.Equal(t, []string{actionSkillPut, skillFilesAction}, actions(rows[:2]), "the files' row, then the skill's own")
	assert.JSONEq(t, `{"changed":true,"files":[],"removed":["a.md","b.md"]}`, string(rows[1].Detail))
}

// The same SKILL.md and the same set, by sha256: no file is written again —
// the same nodes — no files row, and one row saying the skill changed
// nothing. The same SKILL.md and one file changed: the files are written
// and the version unmoved.
func TestAnUnchangedSkillWritesNoFileAgain(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	sk := skill(b.ID, "skills/triage", "the triage skill")
	audit := AuditRow{Actor: actorAgent, Action: actionSkillPut}
	res, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(pathAMD, pathBMD), WriteOptions{Audit: &audit})
	require.NoError(t, err)
	before, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)

	// The same content under another media type is still the same set: the
	// set is compared by path and sha256.
	again := []SkillFileInput{fileSet(pathBMD)[0], {Path: pathAMD, MediaType: "text/other", Content: "content of a.md"}}
	res, err = r.PutSkillWithFiles(ctx, sk, actorAgent, again, WriteOptions{Audit: &audit})
	require.NoError(t, err)
	assert.Equal(t, &SkillsAudit{Written: 0}, res.Files)
	assert.False(t, res.Changed)
	after, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, before, after, "the same nodes, untouched")
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{actionSkillPut, actionSkillPut, skillFilesAction}, actions(rows),
		"one row, the skill's own saying it changed nothing: no files row")
	assert.Equal(t, false, auditDetail(t, &rows[0])[extraChanged])

	// One file changed under the same SKILL.md.
	res, err = r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(pathAMD, "c.md"), WriteOptions{Audit: &audit})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Version)
	assert.Equal(t, &SkillsAudit{Written: 2, Removed: []string{pathBMD}}, res.Files)
}

// A refused write leaves the files alone — no node, no edge, no row, the
// counter unmoved: a creation only of a skill that is there; a stale
// version on a skill that is not there; two files of one path; an audit
// detail that does not marshal.
func TestAFailedSkillWriteLeavesNothing(t *testing.T) {
	cases := []struct {
		name string
		call func(ctx context.Context, r *Repo, b *Bundle, sk *Concept, audit *AuditRow) error
	}{
		{"a creation only of a skill that is there", func(ctx context.Context, r *Repo, _ *Bundle, sk *Concept, audit *AuditRow) error {
			_, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet("new.md"), WriteOptions{MustNotExist: true, Audit: audit})
			return err
		}},
		{"a stale version on a skill that is not there", func(ctx context.Context, r *Repo, b *Bundle, _ *Concept, audit *AuditRow) error {
			_, err := r.PutSkillWithFiles(ctx, skill(b.ID, "skills/other", slugOther), actorAgent, fileSet(pathAMD), WriteOptions{ExpectedVersion: 3, Audit: audit})
			return err
		}},
		{"two files of one path", func(ctx context.Context, r *Repo, _ *Bundle, sk *Concept, audit *AuditRow) error {
			_, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(pathAMD, pathAMD), WriteOptions{Audit: audit})
			return err
		}},
		{"an audit detail that does not marshal", func(ctx context.Context, r *Repo, _ *Bundle, sk *Concept, _ *AuditRow) error {
			bad := AuditRow{Actor: actorAgent, Action: actionSkillPut, Extra: map[string]any{extraBad: make(chan int)}}
			_, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet("c.md"), WriteOptions{Audit: &bad})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t)
			ctx := t.Context()
			b := seedBundle(t, r, "kb")
			audit := AuditRow{Actor: actorAgent, Action: actionSkillPut}
			sk := skill(b.ID, "skills/triage", "the triage skill")
			res, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(pathAMD), WriteOptions{Audit: &audit})
			require.NoError(t, err)
			sk.ID = res.ID
			before, err := r.ListSkillFiles(ctx, res.ID)
			require.NoError(t, err)
			head, err := r.AuditHead(ctx)
			require.NoError(t, err)

			err = tc.call(ctx, r, b, sk, &audit)
			require.Error(t, err)

			assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept), "no concept was written")
			assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelSkillFile), "no file was written")
			assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeHasFile))
			after, err := r.ListSkillFiles(ctx, res.ID)
			require.NoError(t, err)
			assert.Equal(t, before, after, "the files are as they were")
			now, err := r.AuditHead(ctx)
			require.NoError(t, err)
			assert.Equal(t, head, now, "no row: the counter did not move")
		})
	}
}

// A checked write whose expected version is STALE, on a skill that is
// there, with the same SKILL.md and other files: the files lane takes the
// expected version, so it does not take under a version that is not the
// stored one — the write answers the conflict, and the files are as they
// were. Before the lane's guard it took the lane: the files were replaced
// under a refused write.
func TestARefusedWriteLeavesAnExistingSkillsFiles(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	sk := skill(b.ID, "skills/triage", "the triage skill")
	res, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(pathAMD), WriteOptions{})
	require.NoError(t, err)
	before, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)

	_, err = r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(pathBMD), WriteOptions{ExpectedVersion: 5})
	require.ErrorIs(t, err, ErrVersionConflict)
	after, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a refused write leaves the files alone")
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelSkillFile), "no file node was written")
	_, err = r.GetSkillFile(ctx, res.ID, pathBMD)
	assert.ErrorIs(t, err, ErrNotFound, "the refused write's file is not there")
}

// The files lane takes the lease rule of a CHANGED write, never of an
// unchanged one. In the product a lease sits on a task's node; here it sits
// on a skill's, to pin the lane's guard at the store. Under a live lease of
// another token: the same SKILL.md with other files is written — the lane's
// content_hash arm lets it through, under either rule, and no version
// moves; a changed SKILL.md with other files is refused — ErrLeaseHeld —
// and the files are as they were. A stale expected version is refused
// through the holder's own lease too: the version and the rule are one
// guard, not two alternatives.
func TestALeaseGuardsAChangedSkillsFilesNeverAnUnchangedOnes(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	sk := skill(b.ID, "skills/triage", "the triage skill")
	res, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(pathAMD), WriteOptions{})
	require.NoError(t, err)
	lease(t, r, res.ID, tokenHolder, 60_000)
	rules := []struct {
		name string
		o    WriteOptions
	}{
		{"another token", WriteOptions{ExceptLeaseOf: tokenOther}},
		{actorJanitor, WriteOptions{AnyLeaseRefuses: true}},
	}
	version := func() int {
		stored, err := r.GetConcept(ctx, b.ID, "skills/triage")
		require.NoError(t, err)
		return stored.Version
	}
	// Unchanged: the same SKILL.md, other files — written under both rules.
	prev := pathAMD
	for i, rule := range rules {
		o := rule.o
		o.ExpectedVersion = 1
		next := fmt.Sprintf("%d.md", i+2)
		got, err := r.PutSkillWithFiles(ctx, sk, actorAgent, fileSet(next), o)
		require.NoError(t, err, rule.name)
		assert.False(t, got.Changed, rule.name)
		assert.Equal(t, &SkillsAudit{Written: 1, Removed: []string{prev}}, got.Files, rule.name)
		assert.Equal(t, 1, version(), rule.name)
		prev = next
	}

	// Changed: another SKILL.md, other files — refused under both rules.
	before, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"3.md"}, pathsOfFiles(before))
	changed := skill(b.ID, "skills/triage", "the triage skill, rewritten")
	for _, rule := range rules {
		o := rule.o
		o.ExpectedVersion = 1
		_, err := r.PutSkillWithFiles(ctx, changed, actorAgent, fileSet(pathZMD), o)
		require.ErrorIs(t, err, ErrLeaseHeld, rule.name)
	}
	after, err := r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a refused write leaves the files alone")
	assert.Equal(t, 1, version())

	// A stale expected version through a rule that passes — the holder's
	// own: refused as well, and the files with it.
	_, err = r.PutSkillWithFiles(ctx, changed, actorAgent, fileSet(pathZMD), WriteOptions{ExceptLeaseOf: tokenHolder, ExpectedVersion: 5})
	require.ErrorIs(t, err, ErrVersionConflict)
	after, err = r.ListSkillFiles(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, before, after, "the version and the rule are one guard")
	assert.Equal(t, 1, version())

	// The holder itself, at the stored version: a changed SKILL.md takes
	// its files with it.
	got, err := r.PutSkillWithFiles(ctx, changed, actorAgent, fileSet(pathZMD), WriteOptions{ExceptLeaseOf: tokenHolder, ExpectedVersion: 1})
	require.NoError(t, err)
	assert.True(t, got.Changed)
	assert.Equal(t, 2, version())
	assert.Equal(t, &SkillsAudit{Written: 1, Removed: []string{"3.md"}}, got.Files)
}

// A set of files too large for one request is refused before anything is
// sent — ErrRequestTooLarge, nothing stored — and the same answer comes
// against a server that is down: nothing was sent for it to refuse.
func TestAFileSetTooLargeForOneRequest(t *testing.T) {
	const n, size = 64, 64 << 10
	big := make([]SkillFileInput, n)
	for i := range big {
		big[i] = SkillFileInput{Path: fmt.Sprintf("bin/%02d.dat", i), MediaType: "application/octet-stream", Content: strings.Repeat("\x01", size)}
	}
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	sk := skill(b.ID, "skills/triage", "the triage skill")
	_, err := r.PutSkillWithFiles(ctx, sk, actorAgent, big, WriteOptions{})
	require.ErrorIs(t, err, ErrRequestTooLarge)
	assert.Contains(t, err.Error(), "skills/triage", "the error names the skill, never a byte of it")
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelConcept), "nothing was stored")
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelSkillFile))
	head, err := r.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(0), head)

	down := downRepo(t)
	ctx2, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err = down.PutSkillWithFiles(ctx2, sk, actorAgent, big, WriteOptions{})
	require.ErrorIs(t, err, ErrRequestTooLarge, "the same answer with nothing sent")
	err = down.ReplaceSkillFiles(ctx2, 1, big, nil)
	require.ErrorIs(t, err, ErrRequestTooLarge)
	// A set that fits is sent: the server that is down answers, and the
	// answer is an error — never a quiet nothing.
	_, err = down.PutSkillWithFiles(ctx2, sk, actorAgent, fileSet(pathAMD), WriteOptions{})
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrRequestTooLarge, "a set that fits is the server's to refuse: %v", err)
}

// downRepo is a repository over a server that is not there.
func downRepo(t *testing.T) *Repo {
	t.Helper()
	c, err := helixdb.New("http://127.0.0.1:1")
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return New(c)
}

// Four writers, four sets, three rounds each, on one skill: whatever the
// order, the skill ends with one whole set — its listing is one of the
// four, exactly — and no file node is left behind.
func TestSkillFilesConcurrentWriters(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	sets := make([][]SkillFileInput, 4)
	for w := range sets {
		for f := 0; f <= w; f++ {
			sets[w] = append(sets[w], SkillFileInput{Path: fmt.Sprintf("set%d/%d.md", w, f), MediaType: mimeTextPlain, Content: fmt.Sprintf("writer %d file %d", w, f)})
		}
	}
	var wg sync.WaitGroup
	for w := range sets {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for range 3 {
				if _, err := r.PutSkillWithFiles(ctx, skill(b.ID, "skills/triage", "the triage skill"), actorAgent, sets[w], WriteOptions{}); err != nil {
					t.Errorf("writer %d: %v", w, err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	rows, err := r.Lookup(ctx, helixdb.LabelConcept, conceptKeyProp, "kb/skills/triage", "$id")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	list, err := r.ListSkillFiles(ctx, rows[0].ID())
	require.NoError(t, err)
	contents := map[string]string{}
	whole := false
	for _, set := range sets {
		joined := strings.Join(pathsOfInputs(set), "\x00")
		for _, f := range set {
			contents[f.Path] = f.Content
		}
		if strings.Join(pathsOfFiles(list), "\x00") == joined {
			whole = true
		}
	}
	assert.True(t, whole, "one whole set, got %v", pathsOfFiles(list))
	for i := range list {
		assert.Equal(t, sha256Of(contents[list[i].Path]), list[i].SHA256, list[i].Path)
	}
	assert.Equal(t, int64(len(list)), countNodes(ctx, t, r, helixdb.LabelSkillFile), "no node left behind")
	assert.Equal(t, int64(len(list)), countEdges(ctx, t, r, helixdb.EdgeHasFile))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept))
}

// pathsOfInputs is a set's paths.
func pathsOfInputs(files []SkillFileInput) []string {
	out := make([]string, len(files))
	for i := range files {
		out[i] = files[i].Path
	}
	return out
}

// The prune takes the Skill concepts of the bundle whose path is not in the
// list — with their files, versions and chunks — and nothing else: a Note
// stays, a skill of another bundle stays, and a skill under a live lease
// stays until the lease runs out. With an audit row each deleted skill has
// one; with none, none has. An unknown bundle has none to delete.
func TestDeleteSkillsNotIn(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	other := seedBundle(t, r, slugOther)
	kept, err := r.PutSkillWithFiles(ctx, skill(b.ID, "skills/keep", "keep"), actorImport, fileSet(pathAMD, pathBMD), WriteOptions{})
	require.NoError(t, err)
	dropped, err := r.PutSkillWithFiles(ctx, skill(b.ID, "skills/drop", "drop"), actorImport, fileSet("c.md", "d.md"), WriteOptions{})
	require.NoError(t, err)
	leased, err := r.PutSkillWithFiles(ctx, skill(b.ID, "skills/leased", "leased"), actorImport, fileSet("e.md"), WriteOptions{})
	require.NoError(t, err)
	lease(t, r, leased.ID, tokenTok, 60_000)
	_, err = r.UpsertConcept(ctx, concept(b.ID, "notes/plain", "a note, not a skill"), actorImport)
	require.NoError(t, err)
	_, err = r.UpsertConcept(ctx, skill(other.ID, "skills/drop", pathElsewhere), actorImport)
	require.NoError(t, err)

	audit := AuditRow{Actor: actorImport, Action: actionConceptDelete}
	gone, err := r.DeleteSkillsNotIn(ctx, b.ID, []string{"skills/keep", "notes/plain", "skills/leased"}, &audit)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)
	_, err = r.GetConcept(ctx, b.ID, "skills/drop")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = r.GetConcept(ctx, b.ID, "notes/plain")
	require.NoError(t, err, "a Note stays")
	list, err := r.ListSkillFiles(ctx, dropped.ID)
	require.NoError(t, err)
	assert.Empty(t, list, "the files went with their skill")
	assert.Len(t, mustFileList(t, r, kept.ID), 2, "a kept skill keeps its files")
	assert.Len(t, mustFileList(t, r, leased.ID), 1, "a skill under a live lease stays, files and all")
	assert.Equal(t, int64(3), countNodes(ctx, t, r, helixdb.LabelSkillFile), "2 kept, 1 leased; elsewhere has none")
	assert.Equal(t, int64(4), countNodes(ctx, t, r, helixdb.LabelVersion), "one per skill and note that stays")
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1, "one row for the skill that went")
	assert.Equal(t, actionConceptDelete, rows[0].Action)
	assert.Equal(t, "skills/drop", rows[0].Path)
	assert.Equal(t, true, auditDetail(t, &rows[0])["deleted"])

	// The lease ran out: the skill is the prune's now, and with no audit
	// row nothing is written but the delete.
	expire(t, r, leased.ID)
	gone, err = r.DeleteSkillsNotIn(ctx, b.ID, []string{"skills/keep", "notes/plain"}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, rows, 1, "no row without an audit")
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelSkillFile))

	gone, err = r.DeleteSkillsNotIn(ctx, newUUID(), nil, &audit)
	require.NoError(t, err)
	assert.Equal(t, int64(0), gone, "an unknown bundle has no skills")
}

// mustFileList lists a skill's files, or fails the test.
func mustFileList(t *testing.T, r *Repo, conceptID int64) []SkillFileInfo {
	t.Helper()
	list, err := r.ListSkillFiles(t.Context(), conceptID)
	require.NoError(t, err)
	return list
}

// The reads: a file the skill does not hold is not found, worded as the
// transports quote it; one path under two skills is two files; a bundle's
// export lists its own skills' files only, in (skill, file) path order
// though written out of order; a skill without files has an empty list,
// never a nil one; an unknown skill has none.
func TestSkillFileReads(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	kb2 := seedBundle(t, r, "kb2")
	run := fileSet("run.sh")[0]
	one, err := r.PutSkillWithFiles(ctx, skill(kb.ID, "skills/one", "one"), actorAgent, []SkillFileInput{
		{Path: pathZMD, MediaType: mimeTextPlain, Content: "one z"}, {Path: pathAMD, MediaType: mimeTextPlain, Content: "one a"}, run,
	}, WriteOptions{})
	require.NoError(t, err)
	two, err := r.PutSkillWithFiles(ctx, skill(kb.ID, "skills/two", textTwo), actorAgent, []SkillFileInput{
		run, {Path: "deep/notes.md", MediaType: "text/markdown", Content: "two deep"},
	}, WriteOptions{})
	require.NoError(t, err)
	_, err = r.UpsertConcept(ctx, skill(kb.ID, "skills/bare", "no files"), actorAgent)
	require.NoError(t, err)
	_, err = r.PutSkillWithFiles(ctx, skill(kb2.ID, "skills/elsewhere", pathElsewhere), actorAgent, fileSet("x.md"), WriteOptions{})
	require.NoError(t, err)
	_, err = r.UpsertConcept(ctx, concept(kb.ID, "notes/plain", "a note"), actorAgent)
	require.NoError(t, err)

	_, err = r.GetSkillFile(ctx, one.ID, "missing.sh")
	require.ErrorIs(t, err, ErrNotFound)
	assert.Contains(t, err.Error(), "get skill file: capsa: not found")
	assert.Equal(t, "one a", mustFile(t, r, one.ID, pathAMD).Content)
	assert.Equal(t, "content of run.sh", mustFile(t, r, one.ID, "run.sh").Content, "one path, two skills: this is one's")
	assert.Equal(t, "content of run.sh", mustFile(t, r, two.ID, "run.sh").Content, "and this is two's")
	assert.NotEqual(t, mustFile(t, r, one.ID, "run.sh").ID, mustFile(t, r, two.ID, "run.sh").ID)

	bare, err := r.GetConcept(ctx, kb.ID, "skills/bare")
	require.NoError(t, err)
	empty, err := r.ListSkillFiles(ctx, bare.ID)
	require.NoError(t, err)
	assert.NotNil(t, empty, "an empty list, not a nil one")
	assert.Empty(t, empty)
	unknown, err := r.ListSkillFiles(ctx, 1<<40)
	require.NoError(t, err)
	assert.NotNil(t, unknown, "an unknown skill: an empty list, not an error")
	assert.Empty(t, unknown)

	all, err := r.ListSkillFileContents(ctx, kb.ID)
	require.NoError(t, err)
	got := make([]string, len(all))
	for i := range all {
		got[i] = all[i].ConceptPath + " → " + all[i].Path + ": " + all[i].Content
		require.NoError(t, wellFormed(&all[i]))
	}
	assert.Equal(t, []string{
		"skills/one → a.md: one a", "skills/one → run.sh: content of run.sh", "skills/one → z.md: one z",
		"skills/two → deep/notes.md: two deep", "skills/two → run.sh: content of run.sh",
	}, got, "the bundle's skills only, by (skill, file)")
	none, err := r.ListSkillFileContents(ctx, newUUID())
	require.NoError(t, err)
	assert.NotNil(t, none)
	assert.Empty(t, none, "an unknown bundle: an empty list")
}

// wellFormed reports whether an export's row carries what its content says.
func wellFormed(f *SkillFileContent) error {
	if f.Size != len(f.Content) || f.SHA256 != sha256Of(f.Content) || f.ConceptID == 0 {
		return fmt.Errorf("the file %s of %s: size %d, a hash, an id", f.Path, f.ConceptPath, f.Size)
	}
	return nil
}

// ReplaceSkillFiles on its own: the set is replaced whole under a skill
// known by its id, with one row carrying the fingerprints and the paths
// that went; the same set again writes nothing — no file, no row; an empty
// set removes every file and writes the row; a skill that is not there is
// not found; and a detail that does not marshal refuses before the request.
func TestReplaceSkillFilesOnItsOwn(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConcept(ctx, skill(b.ID, "skills/triage", "the triage skill"), actorAgent)
	require.NoError(t, err)
	audit := &SkillFilesAudit{TokenID: tokenTok, Actor: actorAgent, BundleID: b.ID, Path: "skills/triage"}

	require.NoError(t, r.ReplaceSkillFiles(ctx, res.ID, fileSet(pathAMD, pathBMD), audit))
	first := mustFileList(t, r, res.ID)
	assert.Equal(t, []string{pathAMD, pathBMD}, pathsOfFiles(first))
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1, "the skill's own write records nothing here; the files' row is one")
	assert.Equal(t, skillFilesAction, rows[0].Action)
	assert.Equal(t, actorAgent, rows[0].Actor)
	assert.JSONEq(t, `{"changed":true,"files":[{"path":"a.md","sha256":"`+sha256Of("content of a.md")+`"},{"path":"b.md","sha256":"`+sha256Of("content of b.md")+`"}]}`,
		string(rows[0].Detail))

	// The same set again: nothing — the same nodes, no row.
	require.NoError(t, r.ReplaceSkillFiles(ctx, res.ID, fileSet(pathBMD, pathAMD), audit))
	assert.Equal(t, first, mustFileList(t, r, res.ID))
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, rows, 1, "no row for the same set")

	// One replaced, one dropped, no version moved.
	require.NoError(t, r.ReplaceSkillFiles(ctx, res.ID, []SkillFileInput{fileSet(pathAMD)[0], {Path: "c.txt", MediaType: mimeTextPlain, Content: modelNew}}, audit))
	second := mustFileList(t, r, res.ID)
	assert.Equal(t, []string{pathAMD, "c.txt"}, pathsOfFiles(second))
	assert.NotEqual(t, first[0].ID, second[0].ID, "the set is written whole: every file a new node")
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.JSONEq(t, `{"changed":true,"files":[{"path":"a.md","sha256":"`+sha256Of("content of a.md")+`"},{"path":"c.txt","sha256":"`+sha256Of(modelNew)+`"}],"removed":["b.md"]}`,
		string(rows[0].Detail))
	stored, err := r.GetConcept(ctx, b.ID, "skills/triage")
	require.NoError(t, err)
	assert.Equal(t, res.Version, stored.Version, "no version for the files")

	// An empty set removes every file, and writes the row.
	require.NoError(t, r.ReplaceSkillFiles(ctx, res.ID, nil, audit))
	assert.Empty(t, mustFileList(t, r, res.ID))
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelSkillFile))
	assert.Equal(t, int64(0), countEdges(ctx, t, r, helixdb.EdgeHasFile))
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	assert.JSONEq(t, `{"changed":true,"files":[],"removed":["a.md","c.txt"]}`, string(rows[0].Detail))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelVersion), "no version for the files: the skill's own alone")

	err = r.ReplaceSkillFiles(ctx, 1<<40, fileSet(pathAMD), nil)
	require.ErrorIs(t, err, ErrNotFound)
	assert.Contains(t, err.Error(), "replace skill files")
	err = r.ReplaceSkillFiles(ctx, res.ID, fileSet(pathAMD, pathAMD), nil)
	require.Error(t, err, "two files of one path")
	assert.Empty(t, mustFileList(t, r, res.ID), "nothing was written")
}

// Against a server that is down, every skill-file method answers an error —
// never an empty list that reads as "no files".
func TestSkillFilesAgainstADownServer(t *testing.T) {
	r := downRepo(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	calls := []struct {
		name string
		call func() error
	}{
		{"ListSkillFiles", func() error { _, err := r.ListSkillFiles(ctx, 1); return err }},
		{"GetSkillFile", func() error { _, err := r.GetSkillFile(ctx, 1, "a"); return err }},
		{"ListSkillFileContents", func() error { _, err := r.ListSkillFileContents(ctx, newUUID()); return err }},
		{"ReplaceSkillFiles", func() error { return r.ReplaceSkillFiles(ctx, 1, fileSet("a"), nil) }},
		{"DeleteSkillsNotIn", func() error { _, err := r.DeleteSkillsNotIn(ctx, newUUID(), nil, nil); return err }},
		{"PutSkillWithFiles", func() error {
			_, err := r.PutSkillWithFiles(ctx, skill(newUUID(), pathSkillsX, "x"), actorAgent, fileSet("a"), WriteOptions{})
			return err
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrRequestTooLarge, "a small set was sent: %v", err)
			assert.NotErrorIs(t, err, ErrNotFound, "a server that is down is not an answer: %v", err)
		})
	}
}
