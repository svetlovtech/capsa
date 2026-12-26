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
	ID     int64          `json:"id"`
	Result EvalCaseResult `json:"result"`
}

// The ranks of a page of a base's eval — its rows' order: a case that regressed at the last run first, then the
// ones the run did not solve, then a target gone from the base, then the ones no run answered, then the solved;
// each by its id.
const (
	EvalRankRegressed     = 1
	EvalRankNotSolved     = 2
	EvalRankTargetMissing = 3
	EvalRankUnrun         = 4
	EvalRankSolved        = 5
)

// EvalCasesLimit is how many rows one page of a base's eval answers at most.
const EvalCasesLimit = 100

// The two words of a page's filter that name no result a run writes: a case that regressed is one the last run
// did not solve — solved at the run before —, and unrun is the empty result's word in an address.
const (
	EvalFilterRegressed = "regressed"
	EvalFilterUnrun     = "unrun"
)

// EvalRankOf answers the rank a page's filter names and whether it is one of the five words. An empty filter
// names none — every case, in their order — and answers 0.
func EvalRankOf(filter string) (int, bool) {
	switch filter {
	case "":
		return 0, true
	case EvalFilterRegressed:
		return EvalRankRegressed, true
	case string(EvalCaseNotSolved):
		return EvalRankNotSolved, true
	case string(EvalCaseTargetMissing):
		return EvalRankTargetMissing, true
	case EvalFilterUnrun:
		return EvalRankUnrun, true
	case string(EvalCaseSolved):
		return EvalRankSolved, true
	}
	return 0, false
}

// EvalCasesCursor is where a page of a base's eval stopped: the rank of its last row under the page's order and
// that row's id.
type EvalCasesCursor struct {
	Rank int64 `json:"rank"`
	ID   int64 `json:"id"`
}

// EvalCasesQuery is one page of a base's eval asked of the store. BundleID is the base's id. Result filters the
// page — one of the five words EvalRankOf knows; empty is every case. After and Limit page: a limit under one or
// over EvalCasesLimit is EvalCasesLimit. A filter that is not one of the five is refused before anything is read.
type EvalCasesQuery struct {
	BundleID string
	Result   string
	After    EvalCasesCursor
	Limit    int
}

// EvalCaseRow is one row of a page of a base's eval: identifiers, stamps and the last run's mark alone. The
// question's text and the logged search it was kept from are never here.
type EvalCaseRow struct {
	ID        int64          `json:"id"`
	Tool      string         `json:"tool"`
	Mode      string         `json:"mode"`
	Path      string         `json:"path"`
	Section   string         `json:"section,omitempty"`
	KeptBy    string         `json:"kept_by"`
	KeptAt    time.Time      `json:"kept_at"`
	Result    EvalCaseResult `json:"result"`
	ResultAt  *time.Time     `json:"result_at,omitempty"`
	Regressed bool           `json:"regressed"`
}

// EvalFigures are a base's figures as the last run over its reviewed set left them: every case of the base by the
// result it stands at — solved, not solved, a target gone from the base or none a run answered —, the cases that
// regressed at that run, among the ones not solved, and when a run last wrote: the newest result_at of the base's
// rows, absent where no run answered a case.
type EvalFigures struct {
	Cases         int64      `json:"cases"`
	Solved        int64      `json:"solved"`
	NotSolved     int64      `json:"not_solved"`
	TargetMissing int64      `json:"target_missing"`
	Unrun         int64      `json:"unrun"`
	Regressed     int64      `json:"regressed"`
	LastRunAt     *time.Time `json:"last_run_at,omitempty"`
}

// EvalCasesPage is one page of a base's eval: the base's figures — whatever the page's filter —, its rows in the
// page's order, and Next where the next page starts — the zero value on the last page. The rows are never a nil
// list.
type EvalCasesPage struct {
	Figures EvalFigures     `json:"figures"`
	Cases   []EvalCaseRow   `json:"cases"`
	Next    EvalCasesCursor `json:"-"`
}
