package service

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

func remember(t *testing.T, svc *Service, tok *store.Token, slug, text string) int64 {
	t.Helper()
	id, err := svc.Remember(t.Context(), tok, slug, text)
	require.NoError(t, err)
	return id
}

func citedBy(t *testing.T, svc *Service, slug string, ids ...int64) map[int64][]string {
	t.Helper()
	b, err := svc.bundle(t.Context(), slug)
	require.NoError(t, err)
	paths, err := svc.repo.CitedBy(t.Context(), b.ID, ids)
	require.NoError(t, err)
	return paths
}

func auditDetail(t *testing.T, svc *Service, action, conceptPath string) map[string]any {
	t.Helper()
	var detail map[string]any
	require.NoError(t, json.Unmarshal(mustAudit(t, svc.repo, action, conceptPath).Detail, &detail))
	return detail
}

// mergeDerivedFrom is a line edit: the entries the file has stay in order,
// each new id follows, none repeats, and everything else — the delimiters,
// a byte order mark, the body, the line endings, a comment — stays byte for
// byte. The forms a file's list can take are each met where they are.
func TestMergeDerivedFromIsALineEdit(t *testing.T) {
	cases := map[string]struct {
		content string
		ids     []int64
		want    string
	}{
		"no key, after type": {
			"---\ntype: Note\ntitle: t\n---\nbody\n", []int64{7, 3},
			"---\ntype: Note\nx-capsa-derived-from: [7, 3]\ntitle: t\n---\nbody\n"},
		"no key, no type line: the end of the block": {
			"---\ntitle: t\n---\nbody\n", []int64{7},
			"---\ntitle: t\nx-capsa-derived-from: [7]\n---\nbody\n"},
		"no type, no keys": {
			"---\n---\nbody\n", []int64{7},
			"---\nx-capsa-derived-from: [7]\n---\nbody\n"},
		"CRLF stays CRLF": {
			"---\r\ntype: Note\r\n---\r\nbody\r\n", []int64{7},
			"---\r\ntype: Note\r\nx-capsa-derived-from: [7]\r\n---\r\nbody\r\n"},
		"the file's mixed endings: the line it follows": {
			"---\r\ntitle: t\n---\nbody\n", []int64{7},
			"---\r\ntitle: t\nx-capsa-derived-from: [7]\n---\nbody\n"},
		"a byte order mark stays": {
			"\ufeff---\ntype: Note\n---\nbody\n", []int64{7},
			"\ufeff---\ntype: Note\nx-capsa-derived-from: [7]\n---\nbody\n"},
		"a flow list gains at the end, in order": {
			"---\ntype: Note\nx-capsa-derived-from: [7, 3]\n---\nbody\n", []int64{9, 3, 5},
			"---\ntype: Note\nx-capsa-derived-from: [7, 3, 9, 5]\n---\nbody\n"},
		"a comment after a flow list stays": {
			"---\ntype: Note\nx-capsa-derived-from: [7]  # anne's note\n---\nbody\n", []int64{9},
			"---\ntype: Note\nx-capsa-derived-from: [7, 9]  # anne's note\n---\nbody\n"},
		"a block list gains item lines at its indentation": {
			"---\ntype: Note\nx-capsa-derived-from:\n  - 7\n  - 3\ntitle: t\n---\nbody\n", []int64{9, 3},
			"---\ntype: Note\nx-capsa-derived-from:\n  - 7\n  - 3\n  - 9\ntitle: t\n---\nbody\n"},
		"a block list in a CRLF file": {
			"---\r\ntype: Note\r\nx-capsa-derived-from:\r\n    - 7\r\n---\r\nbody\r\n", []int64{9},
			"---\r\ntype: Note\r\nx-capsa-derived-from:\r\n    - 7\r\n    - 9\r\n---\r\nbody\r\n"},
		"already there: the file is returned as it is": {
			"---\ntype: Note\nx-capsa-derived-from: [7, 3]\n---\nbody\n", []int64{3, 7, 7},
			"---\ntype: Note\nx-capsa-derived-from: [7, 3]\n---\nbody\n"},
		"a scalar becomes a list": {
			"---\ntype: Note\nx-capsa-derived-from: 7\n---\nbody\n", []int64{9},
			"---\ntype: Note\nx-capsa-derived-from: [7, 9]\n---\nbody\n"},
		"an entry that is not an id is dropped from the list": {
			"---\ntype: Note\nx-capsa-derived-from: [7, anne, 3]\n---\nbody\n", []int64{9},
			"---\ntype: Note\nx-capsa-derived-from: [7, 3, 9]\n---\nbody\n"},
		"the last line of a block without a line break": {
			"---\ntype: Note\n---\nbody\n", []int64{1},
			"---\ntype: Note\nx-capsa-derived-from: [1]\n---\nbody\n"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := mergeDerivedFrom(tc.content, tc.ids)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			if !strings.Contains(tc.content, "type:") {
				return // a file without a type is no concept; the line edit is all that is asked of it here
			}
			c, err := okf.ParseConcept("x", "", []byte(got))
			require.NoError(t, err, "the merged file parses")
			// What the file says is what is read back: the entries it had,
			// then the new ones, none repeated.
			want := derivedFromOfContent(tc.content)
			for _, id := range tc.ids {
				if !slices.Contains(want, id) {
					want = append(want, id)
				}
			}
			assert.Equal(t, want, derivedFromOf(c.Frontmatter))
		})
	}
	_, err := mergeDerivedFrom("not a concept", []int64{1})
	assert.ErrorIs(t, err, ErrInvalidConcept)
}

func TestDerivedFromOf(t *testing.T) {
	for _, tc := range []struct {
		fm   map[string]any
		want []int64
	}{
		{map[string]any{}, nil},
		{map[string]any{DerivedFromKey: []any{7, 3, 7}}, []int64{7, 3}},
		{map[string]any{DerivedFromKey: 7}, []int64{7}},
		{map[string]any{DerivedFromKey: "7"}, []int64{7}},
		{map[string]any{DerivedFromKey: []any{"anne", -1, 0, 2.0}}, []int64{2}},
	} {
		assert.Equal(t, tc.want, derivedFromOf(tc.fm))
	}
}

// DerivedFrom on a write: the ids are merged into the file, the link rows
// follow it, the audit row names them, and every refusal stores nothing.
func TestDerivedFromWrite(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	ctx := t.Context()
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	one := remember(t, svc, writer, "kb", "Прямой SSH запрещён, всё через ansible")
	two := remember(t, svc, writer, "kb", "Деплой идёт через ansible на contabo-main")
	three := remember(t, svc, writer, "kb", "Аренда квартир, порт 8110")
	foreign := remember(t, svc, writer, "ops", "another bundle's note")

	// A new concept cites two episodes, unsorted and repeated: the file
	// gets the sorted, distinct ids, the row and the link table the same.
	v, created, err := svc.PutConcept(ctx, writer, "kb", runbookPathDeploy, "---\ntype: Playbook\nstatus: draft\n---\nДеплой через ansible.\n",
		MustNotExist(), DerivedFrom([]int64{two, one, two}))
	require.NoError(t, err)
	require.True(t, created)
	assert.Equal(t, "---\ntype: Playbook\nx-capsa-derived-from: [1, 2]\nstatus: draft\n---\nДеплой через ansible.\n", v.Content)
	assert.Equal(t, map[int64][]string{one: {runbookPathDeploy}, two: {runbookPathDeploy}}, citedBy(t, svc, "kb", one, two, three))
	detail := auditDetail(t, svc, "concept.put", runbookPathDeploy)
	assert.Equal(t, []any{float64(one), float64(two)}, detail["episodes"], "the audit row names the episodes")
	assert.NotContains(t, string(mustAudit(t, svc.repo, "concept.put", runbookPathDeploy).Detail), "ansible", "and never a text")

	// The same write again changes nothing: no version, no new row.
	again, created, err := svc.PutConcept(ctx, writer, "kb", runbookPathDeploy, v.Content, DerivedFrom([]int64{one}))
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 1, again.Version)
	assert.False(t, again.Changed)

	// An edit cites a third episode beside the two: the list grows, the
	// version moves, and the edit's row carries the ids it cited.
	edited, changed, err := svc.EditConcept(ctx, writer, "kb", runbookPathDeploy, &Edit{Section: fixtureDeployWord, Append: true, Content: "Canary first."}, DerivedFrom([]int64{three}))
	require.NoError(t, err)
	require.True(t, changed)
	assert.Equal(t, 2, edited.Version)
	assert.Contains(t, edited.Content, "x-capsa-derived-from: [1, 2, 3]")
	assert.Equal(t, map[int64][]string{one: {runbookPathDeploy}, two: {runbookPathDeploy}, three: {runbookPathDeploy}}, citedBy(t, svc, "kb", one, two, three))
	detail = auditDetail(t, svc, "concept.edit", runbookPathDeploy)
	assert.Equal(t, []any{float64(three)}, detail["episodes"], "the ids the edit cited, not the file's whole list")

	// A CRLF concept stays CRLF through the merge.
	crlf, _, err := svc.PutConcept(ctx, writer, "kb", "notes/crlf", "---\r\ntype: Note\r\n---\r\nbody\r\n", DerivedFrom([]int64{one}))
	require.NoError(t, err)
	assert.Equal(t, "---\r\ntype: Note\r\nx-capsa-derived-from: [1]\r\n---\r\nbody\r\n", crlf.Content)

	// A later whole-file put that drops the key empties the link rows: the
	// table follows the file.
	_, _, err = svc.PutConcept(ctx, writer, "kb", "notes/crlf", "---\r\ntype: Note\r\n---\r\nbody, rewritten.\r\n")
	require.NoError(t, err)
	assert.NotContains(t, citedBy(t, svc, "kb", one)[one], "notes/crlf", "no key, no links; the runbook that keeps its key keeps its link")
	assert.Len(t, citedBy(t, svc, "kb", one)[one], 1)

	// A foreign id refuses the write and nothing is stored: the concept it
	// would have changed did not change.
	_, _, err = svc.PutConcept(ctx, writer, "kb", runbookPathDeploy, strings.Replace(edited.Content, "Canary first.", "Canary second.", 1), DerivedFrom([]int64{foreign}))
	require.ErrorIs(t, err, store.ErrNotFound)
	current := mustGet(t, svc, writer, "kb", runbookPathDeploy)
	assert.Equal(t, edited.Content, current.Content)
	assert.Equal(t, 2, current.Version)
	_, created, err = svc.PutConcept(ctx, writer, "kb", "notes/never", "---\ntype: Note\n---\n", MustNotExist(), DerivedFrom([]int64{foreign}))
	require.ErrorIs(t, err, store.ErrNotFound)
	assert.False(t, created)
	_, err = svc.GetConcept(ctx, writer, "kb", "notes/never")
	require.ErrorIs(t, err, store.ErrNotFound)

	// Ids that cannot be an episode's; too many; an edit that cites nothing.
	for name, ids := range map[string][]int64{"zero": {0}, "negative": {-1}, "too many": make([]int64, MaxDerivedFrom+1)} {
		_, _, err = svc.PutConcept(ctx, writer, "kb", "notes/bad", "---\ntype: Note\n---\n", DerivedFrom(ids))
		require.ErrorIs(t, err, ErrInvalidDerivedFrom, name)
	}
	_, created, err = svc.PutConcept(ctx, writer, "fresh", "notes/bad", "---\ntype: Note\n---\n", DerivedFrom([]int64{0}))
	require.ErrorIs(t, err, ErrInvalidDerivedFrom)
	assert.False(t, created)
	_, err = svc.bundle(ctx, "fresh")
	require.ErrorIs(t, err, ErrNoBundle, "a refused write creates no bundle")

	// The scope rule holds as for every write: a Skill takes `skills`.
	_, _, err = svc.PutConcept(ctx, writer, "kb", "skills/s", "---\ntype: Skill\nname: s\ndescription: d\n---\n", DerivedFrom([]int64{one}))
	require.ErrorIs(t, err, ErrForbidden)
	_, err = svc.GetConcept(ctx, writer, "kb", "skills/s")
	require.ErrorIs(t, err, store.ErrNotFound)

	// An import follows the file: the ids that are episodes of the bundle
	// are linked, those of another installation are not.
	four := remember(t, svc, writer, "imported", "a note of the bundle an import lands in")
	root := writeFiles(t, map[string]string{fileNameA: "---\ntype: Note\nx-capsa-derived-from: [" + strconv.FormatInt(four, 10) + ", 999999]\n---\nbody\n"})
	_, err = svc.ImportBundle(ctx, "import", root, "imported", false, false)
	require.NoError(t, err)
	assert.Equal(t, map[int64][]string{four: {"a"}}, citedBy(t, svc, "imported", four))
}

// The one hard rule of a consolidation write (design §3.5): it never raises
// a trust tier. Onto a human-reviewed concept a write that cites episodes is
// refused with the way to a task; onto a machine-confirmed one the tier
// drops to unverified, as any edit does; a new concept is unverified; and a
// write token cannot write a `verified` event, with or without episodes.
func TestDerivedFromNeverRaisesATrustTier(t *testing.T) {
	svc := newServiceFixture(t).svc
	ctx := t.Context()
	admin := token(t, svc, store.ScopeAdmin)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	ep := remember(t, svc, writer, "kb", "Порт 8115 занят сервисом runet-ip")
	const (
		verified  = "---\ntype: Playbook\ntitle: t\ngenerated: { by: process:x, at: 2026-01-01T00:00:00Z }\nverified: { by: human:anne, at: 2026-02-01T00:00:00Z }\n---\nBody.\n"
		confirmed = "---\ntype: Playbook\ntitle: t\ngenerated: { by: process:x, at: 2026-01-01T00:00:00Z }\nverified: { by: process:checker, at: 2026-02-01T00:00:00Z }\n---\nBody.\n"
	)
	for path, content := range map[string]string{"runbooks/verified": verified, "runbooks/confirmed": confirmed} {
		_, _, err := svc.PutConcept(ctx, admin, "kb", path, content)
		require.NoError(t, err)
	}
	assert.Equal(t, okf.TrustHumanReviewed, mustGet(t, svc, writer, "kb", "runbooks/verified").TrustTier, "the fixture reads as reviewed")
	assert.Equal(t, okf.TrustMachineConfirmed, mustGet(t, svc, writer, "kb", "runbooks/confirmed").TrustTier)

	// A human-reviewed concept: refused — a put and an edit alike — with
	// the path and the way to the task in the error; the concept stands.
	_, _, err := svc.PutConcept(ctx, writer, "kb", "runbooks/verified", strings.Replace(verified, "Body.", "Body, changed.", 1), DerivedFrom([]int64{ep}))
	require.ErrorIs(t, err, ErrHumanReviewed)
	assert.Contains(t, err.Error(), "runbooks/verified")
	assert.Contains(t, err.Error(), "task_create", "a path to the task")
	assert.NotContains(t, err.Error(), "Порт 8115", "never the episode's text")
	_, _, err = svc.EditConcept(ctx, writer, "kb", "runbooks/verified", &Edit{Section: "More", Append: true, Content: "x"}, DerivedFrom([]int64{ep}))
	require.ErrorIs(t, err, ErrHumanReviewed)
	kept := mustGet(t, svc, writer, "kb", "runbooks/verified")
	assert.Equal(t, 1, kept.Version)
	assert.Equal(t, okf.TrustHumanReviewed, kept.TrustTier)

	// A machine-confirmed concept may be edited; the tier drops, as the
	// trust rule makes it: a machine's confirmation must run again.
	edited, changed, err := svc.EditConcept(ctx, writer, "kb", "runbooks/confirmed", &Edit{Section: "More", Append: true, Content: "Port 8115."}, DerivedFrom([]int64{ep}))
	require.NoError(t, err)
	require.True(t, changed)
	assert.Equal(t, 2, edited.Version)
	assert.Equal(t, okf.TrustUnverified, edited.TrustTier, "never above what it was")

	// A new concept from an episode is a draft, and unverified.
	fresh, created, err := svc.PutConcept(ctx, writer, "kb", "hosts/runet-ip", "---\ntype: Host\nstatus: draft\nx-capsa-derived-from: ["+strconv.FormatInt(ep, 10)+"]\n---\nПорт 8115.\n",
		MustNotExist(), DerivedFrom([]int64{ep}))
	require.NoError(t, err)
	require.True(t, created)
	assert.Equal(t, okf.StatusDraft, fresh.Status)
	assert.Equal(t, okf.TrustUnverified, fresh.TrustTier)

	// And no write of a write token dresses its own text as reviewed.
	_, _, err = svc.PutConcept(ctx, writer, "kb", "hosts/forged", "---\ntype: Host\nverified: { by: human:anne, at: 2026-06-01T00:00:00Z }\n---\nforged.\n",
		MustNotExist(), DerivedFrom([]int64{ep}))
	require.ErrorIs(t, err, ErrForbidden)
	_, err = svc.GetConcept(ctx, writer, "kb", "hosts/forged")
	assert.ErrorIs(t, err, store.ErrNotFound)
}
