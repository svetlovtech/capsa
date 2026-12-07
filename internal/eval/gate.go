package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// GateSchema is the version of a gate file.
const GateSchema = 1

// Gate is a gate written before the run it judges — the metric, the arm, the
// threshold and the decision — so that a number is read by a line drawn
// before it was seen, as a split says before any run which questions it is
// read on. `run --gate FILE` records the file's SHA-256 in the run's JSON,
// read before its import; `compare --gate FILE` refuses an after-document
// that was run under another content of the file, and its exit code is the
// verdict on the holdout's column. The file names a set, an arm and a
// decision: never a question.
type Gate struct {
	Schema int `json:"schema"`
	// Name is the gate's, as a comparison names it.
	Name string `json:"name"`
	// Set is the question set: the split file's set.
	Set string `json:"set"`
	// Metric is the one judged: R@5 or MRR@10.
	Metric string `json:"metric"`
	// Arm is the arm judged, as a run's JSON names it: the door asked and,
	// when a reranker ordered the answers, `+` and the reranker — `fts`,
	// `vector`, `vector+mongodb/rerank-3-lite`.
	Arm string `json:"arm"`
	// MaxDrop is the most the arm may drop of its metric against the
	// before-document over the holdout, in questions.
	MaxDrop float64 `json:"max_drop_questions"`
	// Decision is what is done with either verdict, written before the first
	// run: the comparison prints it after its own.
	Decision string `json:"decision"`

	// path and sum are the file's: where it was read, and its SHA-256.
	path, sum string
}

// GateRecord is what a run's JSON carries of the gate file it was run under:
// the gate as it was read at the start, the file's base name and its SHA-256.
type GateRecord struct {
	Gate
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

// Errors of a gate.
var (
	// ErrNotGate: a file that is not a gate, or one that is not whole — no
	// name, a metric that is not judged, no decision.
	ErrNotGate = errors.New("capsa eval: not a gate file")
	// ErrGateAnother: an after-document that was not run under this content
	// of the gate file — it records another hash, or none.
	ErrGateAnother = errors.New("capsa eval: the after document was not run under this gate file")
	// ErrGateAnotherArm: a gate written for an arm the after-document is not.
	ErrGateAnotherArm = errors.New("capsa eval: the gate judges another arm")
	// ErrGateAnotherSet: a gate written for another question set than the
	// split's.
	ErrGateAnotherSet = errors.New("capsa eval: the gate is written for another set")
)

// LoadGate reads a gate file and refuses one that is not whole. The file is
// hashed as it is read: the sum is what a run records and a comparison
// matches.
func LoadGate(path string) (*Gate, error) {
	raw, err := os.ReadFile(path) // #nosec G703 -- the operator's file, read-only
	if err != nil {
		return nil, fmt.Errorf("read the gate: %w", err)
	}
	var g Gate
	if err := json.Unmarshal(raw, &g); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotGate, shapeError(filepath.Base(path), err).Error())
	}
	sum := sha256.Sum256(raw)
	g.path, g.sum = path, hex.EncodeToString(sum[:])
	if err := g.whole(); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrNotGate, filepath.Base(path), err)
	}
	return &g, nil
}

// whole says whether the gate names everything a verdict needs.
func (g *Gate) whole() error {
	switch {
	case g.Schema != GateSchema:
		return fmt.Errorf("schema %d; this binary reads %d", g.Schema, GateSchema)
	case g.Name == "":
		return errors.New("no name")
	case g.Set == "":
		return errors.New("no set")
	case !judgedMetric(g.Metric):
		return errors.New("the metric is R@5 or MRR@10")
	case g.Arm == "":
		return errors.New("no arm")
	case !countOfQuestions(g.MaxDrop):
		return errors.New("max_drop_questions is a number of questions, 0 or more")
	case strings.TrimSpace(g.Decision) == "":
		return errors.New("no decision")
	}
	return nil
}

// judgedMetric says whether a gate judges by a metric this binary knows: R@5
// or MRR@10.
func judgedMetric(metric string) bool {
	return metric == "R@5" || metric == mrr10Metric
}

// countOfQuestions says whether a gate's max_drop_questions is what it names:
// a number of questions, 0 or more — neither NaN nor infinite.
func countOfQuestions(v float64) bool {
	return v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Record is what a run's JSON carries of the gate as read at its start.
func (g *Gate) Record() *GateRecord {
	return &GateRecord{Gate: *g, File: filepath.Base(g.path), SHA256: g.sum}
}

// Sum is the SHA-256 of the file as it was read.
func (g *Gate) Sum() string { return g.sum }

// armName is an arm as a gate file names it: the door asked and, when a
// reranker ordered the answers, `+` and the reranker.
func armName(a *Arm) string {
	name := a.Mode
	if a.Reranker != "" {
		name += "+" + a.Reranker
	}
	// A fusion arm is named by its fusion, not by the door its legs came
	// in by: a gate written for the vectors judges no fusion.
	if a.Fusion != "" {
		name += "+" + a.Fusion
	}
	return name
}

// GateVerdict is a gate file's judgement of a comparison: the file as the
// after-document recorded it, the drop of its metric over the holdout and the
// verdict.
type GateVerdict struct {
	GateRecord
	// Drop is the metric's drop over the holdout, in questions.
	Drop       float64 `json:"drop_questions"`
	Regression bool    `json:"regression"`
}

// Judge is a gate file's verdict on the comparison's holdout column
// (OnHoldout ran first): the after-document is refused when it was not run
// under this content of the file, when it is another arm than the gate's, and
// when the gate is written for another set than the split's. The gate judges
// its metric alone — a regression when the holdout's drop of it is more than
// the file's threshold — and its threshold is the comparison's from here.
func (c *Comparison) Judge(g *Gate, split *Split, after *Scored) error {
	if c.Holdout == nil {
		return errors.New("capsa eval: a gate judges the holdout's column, and the comparison has none")
	}
	if after.Gate == nil || after.Gate.SHA256 != g.sum {
		recorded := "no gate"
		if after.Gate != nil {
			recorded = "the hash of another content of it"
		}
		return fmt.Errorf("%w: %s records %s", ErrGateAnother, c.After, recorded)
	}
	if g.Set != split.Set {
		return fmt.Errorf("%w: %s, and the split is %s's", ErrGateAnotherSet, g.Set, split.Set)
	}
	if after.Arm == nil || armName(after.Arm) != g.Arm {
		arm := "none"
		if after.Arm != nil {
			arm = armName(after.Arm)
		}
		return fmt.Errorf("%w: %s, and the after document is %s", ErrGateAnotherArm, g.Arm, arm)
	}
	hold := c.Holdout
	drop := float64(hold.Drop.R5)
	if g.Metric == mrr10Metric {
		drop = rounded(hold.Drop.MRR10, 3)
	}
	hold.MaxDrop, hold.Regression = g.MaxDrop, drop > g.MaxDrop
	hold.Judged = &GateVerdict{GateRecord: *g.Record(), Drop: drop, Regression: hold.Regression}
	return nil
}

// gateText is the gate's verdict as a person reads it: its name, the verdict,
// the metric's drop on the holdout, the threshold, and the decision written
// before the run.
func (v *GateVerdict) Text() string {
	state := "no regression"
	if v.Regression {
		state = "REGRESSION"
	}
	return fmt.Sprintf("gate %s: %s — %s dropped %s questions on the holdout, at most %s allowed\n  decision, written before the run: %s\n",
		v.Name, state, v.Metric, strconv.FormatFloat(v.Drop, 'f', -1, 64), strconv.FormatFloat(v.MaxDrop, 'f', -1, 64), v.Decision)
}
