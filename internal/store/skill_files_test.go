package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The store spells the Skill type for its statements; okf is where it is
// defined. The two must not drift.
func TestSkillFileVocabulary(t *testing.T) {
	assert.Equal(t, okf.SkillType, skillType)
}

// The associated data of a skill file is its natural key, built by the one
// factory next to the others: the column is appended by the callers.
func TestSkillFileAAD(t *testing.T) {
	assert.Equal(t, "memory:skill_file:7:scripts/run.sh:", skillFileAAD(7, "scripts/run.sh"))
}

// seedSkill stores a concept of type Skill and returns it with its id.
func seedSkill(t *testing.T, r *Repo, bundleID, conceptPath string) Concept {
	t.Helper()
	c := concept(bundleID, conceptPath, "body")
	c.Type = skillType
	c.Frontmatter = []byte(`{"type":"Skill"}`)
	res, err := r.UpsertConcept(t.Context(), c, "test")
	require.NoError(t, err)
	c.ID, c.Version = res.ID, res.Version
	return *c
}

// fileSet is a set of text files whose content names its path.
func fileSet(paths ...string) []SkillFileInput {
	out := make([]SkillFileInput, 0, len(paths))
	for _, p := range paths {
		out = append(out, SkillFileInput{Path: p, MediaType: "text/plain", Content: "content of " + p})
	}
	return out
}

func TestSkillFilesReplaceListGet(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := seedSkill(t, r, b.ID, "skills/deploy")
	other := seedSkill(t, r, b.ID, "skills/triage")

	// The set, in path order; the size and the hash are the store's.
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, fileSet("references/rollback.md", "scripts/rollout.sh"), nil))
	list, err := r.ListSkillFiles(ctx, c.ID)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "references/rollback.md", list[0].Path, "path order")
	assert.Equal(t, "text/plain", list[0].MediaType)
	assert.Equal(t, len("content of references/rollback.md"), list[0].Size)
	assert.Equal(t, contentHash("content of references/rollback.md"), list[0].SHA256)
	assert.Positive(t, list[0].ID)
	assert.False(t, list[0].CreatedAt.IsZero())
	assert.Equal(t, "scripts/rollout.sh", list[1].Path)
	firstID := list[1].ID

	got, err := r.GetSkillFile(ctx, c.ID, "scripts/rollout.sh")
	require.NoError(t, err)
	assert.Equal(t, "content of scripts/rollout.sh", got.Content)
	assert.Equal(t, list[1], got.SkillFileInfo)
	_, err = r.GetSkillFile(ctx, c.ID, "scripts/missing.sh")
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = r.GetSkillFile(ctx, other.ID, "scripts/rollout.sh")
	assert.ErrorIs(t, err, ErrNotFound, "a file belongs to one skill")

	// The set is replaced as a whole, and an empty set empties it.
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, fileSet("scripts/rollout.sh"), nil))
	list, err = r.ListSkillFiles(ctx, c.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "scripts/rollout.sh", list[0].Path, "the reference is gone with the set it belonged to")
	assert.NotEqual(t, firstID, list[0].ID, "a replaced file is a new row")
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, nil, nil))
	list, err = r.ListSkillFiles(ctx, c.ID)
	require.NoError(t, err)
	assert.Empty(t, list)
	empty, err := r.ListSkillFiles(ctx, other.ID)
	require.NoError(t, err)
	assert.Empty(t, empty, "a skill without files has an empty list, not an error")

	// A skill that does not exist: the foreign key refuses, and nothing is stored.
	err = r.ReplaceSkillFiles(ctx, 1<<40, fileSet("x"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "replace skill files:")
	assert.Contains(t, err.Error(), "violates foreign key constraint")
	var n int
	require.NoError(t, r.db.QueryRow(ctx, `SELECT count(*) FROM memory_skill_files WHERE concept_id = $1`, int64(1<<40)).Scan(&n))
	assert.Zero(t, n)
}

// A deleted skill takes its files with it, and the prune of a skills
// directory touches Skill concepts only.
func TestDeleteSkillsNotIn(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	gone := seedSkill(t, r, b.ID, "skills/deploy")
	kept := seedSkill(t, r, b.ID, "skills/triage")
	legacy := seedSkill(t, r, b.ID, "legacy/SKILL")
	seedConcept(t, r, b.ID, "notes/plain", "a Note is not a skill", nil)
	for _, c := range []Concept{gone, kept, legacy} {
		require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, fileSet("references/a.md"), nil))
	}

	n, err := r.DeleteSkillsNotIn(ctx, b.ID, []string{"skills/triage", "notes/plain"})
	require.NoError(t, err)
	assert.Equal(t, int64(2), n, "deploy and the skill under another path; the path of the Note changes nothing")
	for _, gone := range []string{"skills/deploy", "legacy/SKILL"} {
		_, err = r.GetConcept(ctx, b.ID, gone)
		assert.ErrorIs(t, err, ErrNotFound, gone)
	}
	for _, stays := range []string{"skills/triage", "notes/plain"} {
		_, err = r.GetConcept(ctx, b.ID, stays)
		assert.NoError(t, err, stays)
	}
	list, err := r.ListSkillFiles(ctx, kept.ID)
	require.NoError(t, err)
	assert.Len(t, list, 1, "the kept skill keeps its files")
	n, err = r.DeleteSkillsNotIn(ctx, b.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "only the Skill went; the Note stays")
	_, err = r.GetConcept(ctx, b.ID, "notes/plain")
	assert.NoError(t, err)
}

// The audit row of a files write commits with the files: when the row cannot
// be written, the files are not replaced either. The detail names the files
// — their paths and content hashes, the paths that went — and no content.
func TestSkillFilesAuditCommitsWithTheFiles(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := seedSkill(t, r, b.ID, "skills/deploy")
	tok, err := r.CreateToken(ctx, "agent", "hash", "mem_a", []string{ScopeSkills}, nil, nil)
	require.NoError(t, err)
	audit := &SkillFilesAudit{TokenID: tok.ID, Actor: "agent", BundleID: b.ID, Path: c.Path}
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, fileSet("a.txt", "b.txt"), audit))
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, skillFilesAction, rows[0].Action)
	assert.Equal(t, c.Path, rows[0].Path)
	assert.Equal(t, "agent", rows[0].Actor)
	var detail struct {
		Changed bool                   `json:"changed"`
		Files   []skillFileFingerprint `json:"files"`
		Removed []string               `json:"removed"`
	}
	require.NoError(t, json.Unmarshal(rows[0].Detail, &detail))
	assert.True(t, detail.Changed)
	assert.Equal(t, []skillFileFingerprint{{Path: "a.txt", SHA256: contentHash("content of a.txt")}, {Path: "b.txt", SHA256: contentHash("content of b.txt")}}, detail.Files)
	assert.Empty(t, detail.Removed)
	assert.NotContains(t, string(rows[0].Detail), "content of", "no content in the row")

	// A row that cannot be written takes the files down with it.
	audit.TokenID = "not a uuid"
	err = r.ReplaceSkillFiles(ctx, c.ID, fileSet("c.txt"), audit)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "audit skill files")
	list, err := r.ListSkillFiles(ctx, c.ID)
	require.NoError(t, err)
	assert.Len(t, list, 2, "the previous set stands: nothing was half-written")

	// Removing every file is a write too: it has its row.
	audit.TokenID = tok.ID
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, nil, audit))
	list, err = r.ListSkillFiles(ctx, c.ID)
	require.NoError(t, err)
	assert.Empty(t, list)
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, skillFilesAction, rows[0].Action)
	require.NoError(t, json.Unmarshal(rows[0].Detail, &detail))
	assert.Empty(t, detail.Files)
	assert.Equal(t, []string{"a.txt", "b.txt"}, detail.Removed, "the paths that went")
}

// Across the bundle: every Skill with its file, opened, each with the path
// of the skill it belongs to — what an export writes back as folders.
func TestListSkillContentsAcrossABundle(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ops := seedBundle(t, r, "ops")
	deploy := seedSkill(t, r, kb.ID, "skills/deploy")
	triage := seedSkill(t, r, kb.ID, "skills/triage")
	seedSkill(t, r, kb.ID, "skills/quiet")
	seedConcept(t, r, kb.ID, "notes/plain", "a Note is not a skill", nil)
	elsewhere := seedSkill(t, r, ops.ID, "legacy/SKILL")
	require.NoError(t, r.ReplaceSkillFiles(ctx, deploy.ID, fileSet("b.sh", "a.sh"), nil))
	require.NoError(t, r.ReplaceSkillFiles(ctx, triage.ID, fileSet("references/deep/notes.md"), nil))
	require.NoError(t, r.ReplaceSkillFiles(ctx, elsewhere.ID, fileSet("x.md"), nil))

	docs, err := r.ListSkillConcepts(ctx, kb.ID)
	require.NoError(t, err)
	require.Len(t, docs, 3, "the Skills of the bundle, in path order; the Note and the other bundle are not in it")
	assert.Equal(t, []string{"skills/deploy", "skills/quiet", "skills/triage"}, []string{docs[0].Path, docs[1].Path, docs[2].Path})
	assert.Equal(t, deploy.Content, docs[0].Content, "opened")
	assert.Equal(t, deploy.ID, docs[0].ID)

	all, err := r.ListSkillFileContents(ctx, kb.ID)
	require.NoError(t, err)
	require.Len(t, all, 3, "the other bundle's file is not in it")
	assert.Equal(t, "skills/deploy", all[0].ConceptPath)
	assert.Equal(t, "a.sh", all[0].Path, "skill path order, then file path")
	assert.Equal(t, "content of a.sh", all[0].Content, "opened")
	assert.Equal(t, deploy.ID, all[0].ConceptID)
	assert.Equal(t, "skills/deploy", all[1].ConceptPath)
	assert.Equal(t, "b.sh", all[1].Path)
	assert.Equal(t, "skills/triage", all[2].ConceptPath)
	assert.Equal(t, "references/deep/notes.md", all[2].Path)
	assert.Equal(t, triage.ID, all[2].ConceptID)
}

// The spine: a skill file is a content column. A write stores the file as it
// is; the count counts it; and a file 0.1.0's shape sealed — sealed for its
// own (concept, path) — opens with that key, is refused without it or with
// another, and the proof names the one table with a sealed value.
func TestSkillFileIsAContentColumn(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedBundle(t, r, "files")
	c := seedConcept(t, r, b.ID, "skills/deploy", "body", nil)

	before, err := r.CountContent(ctx)
	require.NoError(t, err)
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, []SkillFileInput{{Path: "scripts/rollout.sh", MediaType: "text/x-sh", Content: "Прямой SSH запрещён"}}, nil))
	after, err := r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: before.Plain + 1}, after, "the file is one more content value")

	// the database holds the file itself
	var content, sha string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content, sha256 FROM memory_skill_files WHERE concept_id = $1`, c.ID).Scan(&content, &sha))
	assert.Equal(t, "Прямой SSH запрещён", content)
	assert.Equal(t, contentHash("Прямой SSH запрещён"), sha, "the hash is a fingerprint of the content, like content_hash")

	// every read returns it
	got, err := r.GetSkillFile(ctx, c.ID, "scripts/rollout.sh")
	require.NoError(t, err)
	assert.Equal(t, "Прямой SSH запрещён", got.Content)
	all, err := r.ListSkillFileContents(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "Прямой SSH запрещён", all[0].Content)

	// A sealed file, as the walk finds one: sealed for its own (concept,
	// path), and the only sealed value here. (The column arrived after
	// 0.1.0, so no 0.1.0 database holds it sealed; the walk covers every
	// content column all the same, and TestDecryptForgetsNoColumn holds it
	// to that.) Without the key, or with another, the reads refuse rather
	// than handing out ciphertext, and the proof names the one table with a
	// sealed value.
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content FROM memory_skill_files WHERE concept_id = $1`, c.ID).Scan(&content))
	stored, err := box.Seal(content, skillFileAAD(c.ID, "scripts/rollout.sh")+"content")
	require.NoError(t, err)
	_, err = r.db.Exec(ctx, `UPDATE memory_skill_files SET content = $2 WHERE concept_id = $1`, c.ID, stored)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: before.Plain, Sealed: 1}, mustCount(ctx, t, r))
	for _, tc := range []struct {
		name string
		box  *Box
	}{
		{"no key", nil},
		{"another key", other},
	} {
		repo := New(r.db)
		repo.SetBox(tc.box)
		_, err = repo.GetSkillFile(ctx, c.ID, "scripts/rollout.sh")
		require.Error(t, err, "GetSkillFile, %s", tc.name)
		assert.Contains(t, err.Error(), "sealed")
		_, err = repo.ListSkillFileContents(ctx, b.ID)
		require.Error(t, err, "ListSkillFileContents, %s", tc.name)
		err = repo.ProveContentKey(ctx)
		require.Error(t, err, "the proof, %s", tc.name)
		if tc.box != nil {
			assert.Contains(t, err.Error(), "memory_skill_files:", "the table is named: it is the only one with sealed content")
		}
	}
	// With the key: opened through every read, and back for good.
	withKey := New(r.db)
	withKey.SetBox(box)
	got, err = withKey.GetSkillFile(ctx, c.ID, "scripts/rollout.sh")
	require.NoError(t, err)
	assert.Equal(t, "Прямой SSH запрещён", got.Content)
	n, err := withKey.DecryptAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, after, mustCount(ctx, t, r))
}

// A sealed value moved to another file — another path of the same skill, or
// the same path of another skill — does not open: the associated data is
// the file's own (concept, path).
func TestSkillFileBoundToItsRow(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "bound")
	c := seedSkill(t, r, b.ID, "skills/deploy")
	second := seedSkill(t, r, b.ID, "skills/triage")
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, fileSet("scripts/rollout.sh"), nil))
	sealAs010(ctx, t, r, box)
	r.SetBox(box)
	sealed := sealedColumn(t, r, `SELECT content FROM memory_skill_files WHERE concept_id = $1`, c.ID)

	// Another path of the same skill: the only file row is the moved one,
	// so the proof cannot miss it.
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, fileSet("references/notes.md"), nil))
	_, err = r.db.Exec(ctx, `UPDATE memory_skill_files SET content = $2 WHERE concept_id = $1`, c.ID, sealed)
	require.NoError(t, err)
	_, err = r.GetSkillFile(ctx, c.ID, "references/notes.md")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not open")
	err = r.ProveContentKey(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "memory_skill_files:")

	// The same path of another skill: same refusal.
	require.NoError(t, r.ReplaceSkillFiles(ctx, second.ID, fileSet("scripts/rollout.sh"), nil))
	_, err = r.db.Exec(ctx, `UPDATE memory_skill_files SET content = $2 WHERE concept_id = $1`, second.ID, sealed)
	require.NoError(t, err)
	_, err = r.GetSkillFile(ctx, second.ID, "scripts/rollout.sh")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not open")
}

// What one seeded Skill concept with two files puts in the database, as the
// count sees it: the concept's title, frontmatter, body and content, its
// version row and the two files (an empty description is not a value); the
// fixture also seals that empty description, so it changes one more.
const (
	countedValues   = 7
	rewrittenValues = 8
)

// The decrypt walks the skill files like every content table: the whole
// count moves to the sealed side and back, and a file comes out as it went
// in.
func TestDecryptAllWalksSkillFiles(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedBundle(t, r, "legacy")
	c := seedSkill(t, r, b.ID, "skills/deploy")
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, fileSet("a.txt", "b.txt"), nil))
	before, err := r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: countedValues}, before)

	n := sealAs010(ctx, t, r, box)
	assert.Equal(t, rewrittenValues, n, "one change per value, the two files included")
	sealed := sealedColumn(t, r, `SELECT content FROM memory_skill_files WHERE concept_id = $1`, c.ID)
	assert.Contains(t, sealed, box.KeyID(), "sealed with the key")
	counts, err := r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Sealed: rewrittenValues}, counts)

	r.SetBox(box)
	got, err := r.GetSkillFile(ctx, c.ID, "a.txt")
	require.NoError(t, err)
	assert.Equal(t, "content of a.txt", got.Content, "sealed in the database, plaintext through the read path")
	n, err = r.DecryptAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, rewrittenValues, n)
	var content string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content FROM memory_skill_files WHERE concept_id = $1 AND path = 'b.txt'`, c.ID).Scan(&content))
	assert.Equal(t, "content of b.txt", content)
	counts, err = r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, before, counts)
}

// A write that lands while the decrypt runs is not lost, for skill files as
// for concepts: the rewrite locks the rows it walks, so the writer's text is
// what ends up in the row.
func TestDecryptAllKeepsAConcurrentSkillFileWrite(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedBundle(t, r, "race")
	c := seedSkill(t, r, b.ID, "skills/deploy")
	require.NoError(t, r.ReplaceSkillFiles(ctx, c.ID, fileSet("scripts/rollout.sh"), nil))
	sealAs010(ctx, t, r, box)
	var id int64
	require.NoError(t, r.db.QueryRow(ctx, `SELECT id FROM memory_skill_files WHERE concept_id = $1`, c.ID).Scan(&id))

	// The writer holds the file's row: its text replaces the sealed one,
	// and its transaction stays open.
	tx, err := r.db.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	_, err = tx.Exec(ctx, `UPDATE memory_skill_files SET content = 'новый текст' WHERE id = $1`, id)
	require.NoError(t, err)

	r.SetBox(box)
	done := make(chan error, 1)
	go func() {
		_, err := r.DecryptAll(ctx)
		done <- err
	}()
	// the rewrite is blocked on the writer's row: wait until it really is
	require.Eventually(t, func() bool {
		var waiting int
		require.NoError(t, r.db.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&waiting))
		return waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "DecryptAll must wait for the row the writer holds")
	require.NoError(t, tx.Commit(ctx))
	require.NoError(t, <-done)

	got, err := r.GetSkillFile(ctx, c.ID, "scripts/rollout.sh")
	require.NoError(t, err)
	assert.Equal(t, "новый текст", got.Content)
	assert.Empty(t, sealedColumns(ctx, t, r), "and everything else was opened")
}

// A repository over a closed database answers every skill-file method with
// an error, never with an empty list that reads as "no files".
func TestSkillFilesAgainstAClosedDatabase(t *testing.T) {
	pool := testdb.New(t)
	pool.Close()
	r := New(pool)
	ctx := t.Context()
	tests := []struct {
		name string
		call func() error
	}{
		{"ReplaceSkillFiles", func() error { return r.ReplaceSkillFiles(ctx, 1, fileSet("a"), nil) }},
		{"ListSkillFiles", func() error { _, err := r.ListSkillFiles(ctx, 1); return err }},
		{"GetSkillFile", func() error { _, err := r.GetSkillFile(ctx, 1, "a"); return err }},
		{"ListSkillFileContents", func() error { _, err := r.ListSkillFileContents(ctx, bundleIDZero); return err }},
		{"ListSkillConcepts", func() error { _, err := r.ListSkillConcepts(ctx, bundleIDZero); return err }},
		{"DeleteSkillsNotIn", func() error { _, err := r.DeleteSkillsNotIn(ctx, bundleIDZero, nil); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "closed pool", "the cause is named: %v", err)
		})
	}
}

func TestContentHash(t *testing.T) {
	assert.Equal(t, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", contentHash(""), "the hex SHA-256 of the empty string")
	assert.Len(t, contentHash("x"), 64)
	assert.NotEqual(t, contentHash("x"), contentHash("y"))
}
