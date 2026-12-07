package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gateBody is a gate of schema 1, written before a run for the made-up set:
// the words may not drop one question of R@5 on the holdout.
const gateBody = `{"schema":1,"name":"the words hold","set":"made","metric":"R@5","arm":"fts","max_drop_questions":0,` +
	`"decision":"a pass: nothing changes; a fail: the arm is not proposed"}`

const (
	fieldSchema = "schema"
	fieldArm    = "arm"
	fieldSet    = "set"
)

// gateFile writes a gate to the test's directory.
func gateFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gate.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

// runUnder is an after-document as a run writes it under a gate: its arm and
// the record of the gate as read at its start.
func runUnder(t *testing.T, g *Gate) *Scored {
	t.Helper()
	return &Scored{
		Schema: Schema, At: time.Unix(0, 0).UTC(), Answerable: 5,
		Metrics: afterFig, Rank: afterRanks,
		Arm:  &Arm{Mode: ModeFTS, Limit: DefaultLimit, Modes: map[string]int{"fts": 6}},
		Gate: g.Record(),
	}
}

// A gate file is read whole and hashed: a run under it records its SHA-256
// with the gate as it was, and one reader takes the document back with it.
func TestGateIsRecordedInARun(t *testing.T) {
	g, err := LoadGate(gateFile(t, gateBody))
	require.NoError(t, err)
	assert.Equal(t, "made", g.Set)
	assert.Len(t, g.Sum(), 64)
	rec := g.Record()
	assert.Equal(t, "gate.json", rec.File)
	assert.Equal(t, g.Sum(), rec.SHA256)

	qs, before, _ := moved(t)
	a, err := ScoreKept(qs, before, "before.json", time.Unix(0, 0).UTC())
	require.NoError(t, err)
	dir := t.TempDir()
	_, err = Write(dir, &Report{
		Schema: Schema, At: time.Unix(0, 0).UTC(),
		Arm:        Arm{Mode: ModeFTS, Limit: DefaultLimit, Modes: map[string]int{"fts": 6}},
		Answerable: a.Answerable, Negative: a.Negative, Metrics: a.Metrics, Rank: a.Rank, Gate: rec,
	})
	require.NoError(t, err)
	got, err := LoadScored(filepath.Join(dir, LastFile))
	require.NoError(t, err)
	require.NotNil(t, got.Gate)
	asRead, err := json.Marshal(rec.Gate)
	require.NoError(t, err)
	asKept, err := json.Marshal(got.Gate.Gate)
	require.NoError(t, err)
	assert.JSONEq(t, string(asRead), string(asKept), "the gate as read at the start")
	assert.Equal(t, rec.File, got.Gate.File)
	assert.Equal(t, "fts", armName(got.Arm))
	assert.Equal(t, "vector+x", armName(&Arm{Mode: ModeVector, Reranker: "x"}), "a reranker is named after the door")
}

// A gate file that is not whole is refused by name, without quoting its
// content: another schema, a metric that is not judged, a negative threshold,
// no decision, and one that is not JSON at all.
func TestLoadGateRefuses(t *testing.T) {
	whole := func(field, value string) string {
		return strings.Replace(gateBody, `"`+field+`":`+map[string]string{
			fieldSchema: "1", "metric": `"R@5"`, fieldArm: `"fts"`, fieldSet: `"made"`, "max_drop_questions": "0", "decision": `"a pass: nothing changes; a fail: the arm is not proposed"`,
		}[field], `"`+field+`":`+value, 1)
	}
	for _, tc := range []struct{ field, value, says string }{
		{fieldSchema, "2", "gate.json: schema 2; this binary reads 1"},
		{"metric", `"nDCG@10"`, "the metric is R@5 or MRR@10"},
		{fieldArm, `""`, "no arm"},
		{fieldSet, `""`, "no set"},
		{"max_drop_questions", "-1", "max_drop_questions is a number of questions, 0 or more"},
		{"decision", `" "`, "no decision"},
	} {
		_, err := LoadGate(gateFile(t, whole(tc.field, tc.value)))
		require.ErrorIs(t, err, ErrNotGate, tc.field)
		assert.Contains(t, err.Error(), tc.says)
	}
	_, err := LoadGate(gateFile(t, `{"name": "PRIVATE MATERIAL`))
	require.ErrorIs(t, err, ErrNotGate)
	assert.Contains(t, err.Error(), "gate.json: not valid JSON")
	assert.NotContains(t, err.Error(), "PRIVATE MATERIAL")

	_, err = LoadGate(filepath.Join(t.TempDir(), "absent.json"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read the gate")
}

// judged is the made-up comparison over a split whose holdout holds the
// question that dropped (q3: rank 4, then 6), with the gate file's verdict.
func judged(t *testing.T, body string) (*Comparison, *Gate, *Scored) {
	t.Helper()
	s, err := LoadSplit(splitFile(t, []string{"q1", "q2", "n1"}, []string{"q3", "q4", "q5"}))
	require.NoError(t, err)
	g, err := LoadGate(gateFile(t, body))
	require.NoError(t, err)
	before := &Scored{Schema: Schema, Answerable: 5, Metrics: beforeFig, Rank: beforeRanks}
	after := runUnder(t, g)
	c, err := Compare(before, after, "before.json", "after.json")
	require.NoError(t, err)
	require.NoError(t, c.OnHoldout(s, before, after, DefaultMaxDrop))
	require.NoError(t, c.Judge(g, s, after))
	return c, g, after
}

// The gate file's verdict is on the holdout's column and on its metric
// alone: one question dropped there is a regression at 0 allowed and none at
// 1 — where the command line's gate would have said otherwise.
func TestCompareJudgedByAGateFile(t *testing.T) {
	c, _, _ := judged(t, gateBody)
	hold := c.Holdout
	require.NotNil(t, hold.Judged)
	assert.True(t, hold.Regression)
	assert.InDelta(t, 0.0, hold.MaxDrop, 1e-9, "the file's threshold is the gate's, not the command line's 1")
	assert.Equal(t, "the words hold", hold.Judged.Name)
	assert.InDelta(t, 1.0, hold.Judged.Drop, 1e-9)
	assert.Equal(t, "gate the words hold: REGRESSION — R@5 dropped 1 questions on the holdout, at most 0 allowed\n"+
		"  decision, written before the run: a pass: nothing changes; a fail: the arm is not proposed\n", c.Verdict())
	assert.Contains(t, c.Text(), "the gate is on the holdout")
	raw, err := json.Marshal(c)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"gate":{"schema":1,"name":"the words hold"`)

	one := strings.Replace(gateBody, `"max_drop_questions":0`, `"max_drop_questions":1`, 1)
	c, _, _ = judged(t, one)
	assert.False(t, c.Holdout.Regression, "one question is allowed by the file")
	assert.Contains(t, c.Verdict(), "no regression — R@5 dropped 1 questions")

	// MRR@10 lost a quarter minus a sixth: 0.083 — more than 0, less than 1.
	mrr := strings.Replace(gateBody, `"metric":"R@5"`, `"metric":"MRR@10"`, 1)
	c, _, _ = judged(t, mrr)
	assert.True(t, c.Holdout.Regression)
	assert.InDelta(t, 0.083, c.Holdout.Judged.Drop, 1e-9)
	mrr = strings.Replace(mrr, `"max_drop_questions":0`, `"max_drop_questions":0.5`, 1)
	c, _, _ = judged(t, mrr)
	assert.False(t, c.Holdout.Regression)
}

// An after-document run under another content of the gate file, under no
// gate, under another arm, and a gate written for another set are refused.
func TestCompareRefusesWhatTheGateDoesNotJudge(t *testing.T) {
	c, g, after := judged(t, gateBody)
	s, err := LoadSplit(splitFile(t, []string{"q1", "q2", "n1"}, []string{"q3", "q4", "q5"}))
	require.NoError(t, err)
	require.NotNil(t, c.Holdout)

	// No holdout's comparison: nothing to judge.
	bare := &Comparison{}
	require.Error(t, bare.Judge(g, s, after))

	edited, err := LoadGate(gateFile(t, strings.Replace(gateBody, `"max_drop_questions":0`, `"max_drop_questions":1`, 1)))
	require.NoError(t, err)
	err = c.Judge(edited, s, after)
	require.ErrorIs(t, err, ErrGateAnother)
	assert.Contains(t, err.Error(), "after.json records the hash of another content of it")

	none := *after
	none.Gate = nil
	err = c.Judge(g, s, &none)
	require.ErrorIs(t, err, ErrGateAnother)
	assert.Contains(t, err.Error(), "after.json records no gate")

	otherArm := *after
	otherArm.Arm = &Arm{Mode: ModeVector}
	err = c.Judge(g, s, &otherArm)
	require.ErrorIs(t, err, ErrGateAnotherArm)
	assert.Contains(t, err.Error(), "the gate judges another arm: fts, and the after document is vector")

	vector, err := LoadGate(gateFile(t, strings.Replace(gateBody, `"arm":"fts"`, `"arm":"vector+x"`, 1)))
	require.NoError(t, err)
	reranked := *after
	reranked.Arm, reranked.Gate = &Arm{Mode: ModeVector, Reranker: "x"}, vector.Record()
	require.NoError(t, c.Judge(vector, s, &reranked))

	otherSet, err := LoadGate(gateFile(t, strings.Replace(gateBody, `"set":"made"`, `"set":"another"`, 1)))
	require.NoError(t, err)
	reranked.Gate = otherSet.Record()
	err = c.Judge(otherSet, s, &reranked)
	require.ErrorIs(t, err, ErrGateAnotherSet)
	assert.Contains(t, err.Error(), "the gate is written for another set: another, and the split is made's")
}
