package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// SplitSchema is the version of a split file (scripts/eval_split.py writes 1).
const SplitSchema = 1

// Split is a committed dev/holdout split of a public question set
// (docs/eval/splits): the id of every question of the set once — in Dev or in
// Holdout — ids only, never a question's text, and the seed it was made with.
// The columns say, before any run, which questions a recipe may be tuned on
// (dev) and which ones its number is read on (holdout).
type Split struct {
	Schema   int      `json:"schema"`
	Set      string   `json:"set"`
	Seed     int      `json:"seed"`
	DevShare float64  `json:"dev_share"`
	Strata   []string `json:"strata"`
	Dev      []string `json:"dev"`
	Holdout  []string `json:"holdout"`

	// column is the column of every id.
	column map[string]string
}

// Column is the figures over the answerable questions of one part of a set:
// the recall at four cuts and MRR@10, as the whole set's are. A negative has
// no rank, so it is counted in no column: `negative` and `negative_returned`
// stay figures of the whole set.
type Column struct {
	Answerable int     `json:"answerable"`
	R1         float64 `json:"R@1"`
	R3         float64 `json:"R@3"`
	R5         float64 `json:"R@5"`
	R10        float64 `json:"R@10"`
	MRR10      float64 `json:"MRR@10"`
}

// Columns are a document's figures over dev, over holdout and over the whole
// set. The whole set's are the document's own, as its `metrics` record them:
// they are what the published tables show. The columns need the rank of the
// answerable questions alone — a kept document holds them without its
// answers — and R@5 by category is not among them: a rank says no category.
type Columns struct {
	Set     string `json:"set"`
	Seed    int    `json:"seed"`
	Dev     Column `json:"dev"`
	Holdout Column `json:"holdout"`
	All     Column `json:"all"`
}

// Errors of a split.
var (
	// ErrNotSplit: a file that is not a split, or one that is not whole —
	// an id in both columns, or no question at all.
	ErrNotSplit = errors.New("capsa eval: not a split file")
	// ErrNotInSplit: a document that holds a question the split does not
	// name — another set, or the set as another maker made it.
	ErrNotInSplit = errors.New("capsa eval: a question of the document is in neither column of the split")
	// ErrAnotherSplit: a document split as one set and a file naming another.
	ErrAnotherSplit = errors.New("capsa eval: the document was split as another set")
)

// LoadSplit reads a split file and refuses one that is not whole: an id twice
// — in both columns — or no question at all.
func LoadSplit(path string) (*Split, error) {
	raw, err := os.ReadFile(path) // #nosec G703 -- the operator's file, read-only
	if err != nil {
		return nil, fmt.Errorf("read the split: %w", err)
	}
	var s Split
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotSplit, shapeError(filepath.Base(path), err).Error())
	}
	if s.Schema != SplitSchema {
		return nil, fmt.Errorf("%w: %s (schema %d; this binary reads %d)", ErrNotSplit, filepath.Base(path), s.Schema, SplitSchema)
	}
	s.column = make(map[string]string, len(s.Dev)+len(s.Holdout))
	for _, part := range []struct {
		name string
		ids  []string
	}{{"dev", s.Dev}, {"holdout", s.Holdout}} {
		for _, id := range part.ids {
			if other, ok := s.column[id]; ok {
				return nil, fmt.Errorf("%w: %s is in %s and in %s", ErrNotSplit, id, other, part.name)
			}
			s.column[id] = part.name
		}
	}
	if len(s.column) == 0 {
		return nil, fmt.Errorf("%w: %s names no question", ErrNotSplit, filepath.Base(path))
	}
	return &s, nil
}

// Columns sets the ranks of a document against the split: every ranked id is
// a question of the set, and the figures of each column are computed over its
// questions in the order of their ids — a document carries the set's order
// in no field. Whole is the document's own figures, kept as its All column.
// A document already split as another set is refused.
func (s *Split) Columns(ranks map[string]int, whole Figures, splitAs string) (*Columns, error) {
	if splitAs != "" && splitAs != s.Set {
		return nil, fmt.Errorf("%w: %s, and the file names %s", ErrAnotherSplit, splitAs, s.Set)
	}
	for id := range ranks {
		if _, ok := s.column[id]; !ok {
			return nil, fmt.Errorf("%w: %s, %s", ErrNotInSplit, id, s.Set)
		}
	}
	return &Columns{
		Set: s.Set, Seed: s.Seed,
		Dev:     column(ranks, s.Dev),
		Holdout: column(ranks, s.Holdout),
		All:     Column{Answerable: len(ranks), R1: whole.R1, R3: whole.R3, R5: whole.R5, R10: whole.R10, MRR10: whole.MRR10},
	}, nil
}

// column is the figures over the questions of one column that have a rank.
func column(ranks map[string]int, ids []string) Column {
	var of []int
	reciprocal := 0.0
	for _, id := range slices.Sorted(slices.Values(ids)) {
		r, ok := ranks[id]
		if !ok {
			continue
		}
		of = append(of, r)
		reciprocal += reciprocalRank(r)
	}
	if len(of) == 0 {
		return Column{}
	}
	return Column{
		Answerable: len(of),
		R1:         recall(of, 1), R3: recall(of, 3), R5: recall(of, 5), R10: recall(of, 10),
		MRR10: rounded(reciprocal/float64(len(of)), 3),
	}
}

// OnHoldout is a document reduced to the holdout's questions: its ranks are
// the holdout's and its figures the holdout column's — what a comparison
// gates on. The document's other fields are not carried: it stands in a
// comparison alone.
func OnHoldout(doc *Scored, split *Split, cols *Columns) *Scored {
	ranks := make(map[string]int, len(doc.Rank))
	for id, r := range doc.Rank {
		if split.column[id] == "holdout" {
			ranks[id] = r
		}
	}
	return &Scored{
		Schema: Schema, At: doc.At, Source: doc.Source,
		Answerable: cols.Holdout.Answerable,
		Metrics:    Figures{R1: cols.Holdout.R1, R3: cols.Holdout.R3, R5: cols.Holdout.R5, R10: cols.Holdout.R10, MRR10: cols.Holdout.MRR10},
		Rank:       ranks, column: true,
	}
}

// Text is the columns as a person reads them: one line a column.
func (c *Columns) Text() string {
	return "column   answerable        R@1        R@3        R@5       R@10     MRR@10\n" +
		"dev      " + line(c.Dev) + "\nholdout  " + line(c.Holdout) + "\nall      " + line(c.All) + "\n"
}

// line is one column's figures under Text's headings.
func line(col Column) string {
	return fmt.Sprintf("%11d %10s %10s %10s %10s %10s", col.Answerable,
		figure(col.R1, 1), figure(col.R3, 1), figure(col.R5, 1), figure(col.R10, 1), figure(col.MRR10, 3))
}

// String names the split as its file does: the set, the seed and the strata.
func (s *Split) String() string {
	return fmt.Sprintf("%s (seed %d, strata %s)", s.Set, s.Seed, strings.Join(s.Strata, ", "))
}
