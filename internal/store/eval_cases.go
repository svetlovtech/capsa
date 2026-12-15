package store

import "time"

// The reviewed set: a search miss an editor kept as a regression case of its base, rerun before a retrieval
// change. A case is a row of the database, written from a logged search and never sent by a client as text.

// The audit actions of the reviewed set: an editor's keeping a case and dropping it. Identifiers alone in their
// detail — the case, the logged search it came from and the section — never a question.
const (
	ActionEvalCaseKeep = "eval.case.keep"
	ActionEvalCaseDrop = "eval.case.drop"
)

// EvalCaseResult is how the last run over the reviewed set found a case.
type EvalCaseResult string

const (
	// EvalCaseUnrun: no run over the reviewed set has answered the case.
	EvalCaseUnrun EvalCaseResult = ""
	// EvalCaseSolved: its file is among the first five of the answer, under the right section.
	EvalCaseSolved EvalCaseResult = "solved"
	// EvalCaseNotSolved: its file is not among the first five of the answer, or opens a wrong section.
	EvalCaseNotSolved EvalCaseResult = "not_solved"
	// EvalCaseTargetMissing: the file, or its section, is no longer in the base — apart from a regression.
	EvalCaseTargetMissing EvalCaseResult = "target_missing"
)

// EvalCase is one row of the reviewed set: the base (its id), the question's text, the tool and the mode asked —
// read from the logged search FromEntry names —, the intended file (a path of the base) and its section (a
// heading as the file writes it; empty when none is named), who kept it and when. Result is the last run's and
// ResultAt when it was written — empty and nil when no run answered the case. Regressed is true when the case was
// solved at the run before the last and is not solved at the last.
type EvalCase struct {
	ID        int64          `json:"id"`
	BundleID  string         `json:"-"`
	Query     string         `json:"query"`
	Tool      string         `json:"tool"`
	Mode      string         `json:"mode"`
	Path      string         `json:"path"`
	Section   string         `json:"section,omitempty"`
	FromEntry int64          `json:"from_entry"`
	KeptBy    string         `json:"kept_by"`
	KeptAt    time.Time      `json:"kept_at"`
	Result    EvalCaseResult `json:"result"`
	ResultAt  *time.Time     `json:"result_at,omitempty"`
	Regressed bool           `json:"regressed"`
}

// EvalCaseResultWrite is one case's result of one run over the reviewed set.
type EvalCaseResultWrite struct {
	ID     int64           `json:"id"`
	Result EvalCaseResult `json:"result"`
}
