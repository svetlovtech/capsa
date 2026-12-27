package okf

import (
	"slices"
	"strings"
)

// Concept types capsa gives a meaning to. OKF registers no types (§4.1: a consumer treats an
// unknown type as a generic concept), so this is capsa's own vocabulary, spelled once.
const (
	// TaskType is a task: a unit of work an agent claims with a lease, does, and closes.
	TaskType = "Task"
)

// Task statuses live in the OKF `status` field, which keeps its vocabulary open: a value outside
// draft | stable | deprecated is not current knowledge, which gives tasks a listing of their own.
const (
	TaskOpen       = "open"
	TaskInProgress = "in_progress"
	TaskDone       = "done"
	TaskFailed     = "failed"
	TaskCancelled  = "cancelled"
)

var taskStatuses = []string{TaskOpen, TaskInProgress, TaskDone, TaskFailed, TaskCancelled}

// IsTaskStatus reports whether s is one of the task statuses.
func IsTaskStatus(s string) bool { return slices.Contains(taskStatuses, s) }

// TaskStatusOf maps a raw status to its lifecycle status: "stable", which an absent status reads
// as, is an open task; any other value is returned as written.
func TaskStatusOf(raw string) string {
	if raw == StatusStable {
		return TaskOpen
	}
	return raw
}

// TaskStatus returns the lifecycle status of a task. The parser reads an absent `status` as
// "stable", which is an open task; a value outside the vocabulary is returned raw.
func (c *Concept) TaskStatus() string {
	if c.Type != TaskType {
		return c.Status
	}
	return TaskStatusOf(c.Status)
}

// DependsOnKey holds a task's dependencies: concept ids, bundle-relative, of the tasks this task
// waits for. The reverse relation is never written to a file; Edges computes it from this key.
const DependsOnKey = "x-capsa-depends-on"

// RankKey holds a task's place in the board's order: an integer, the lowest first. A file that
// carries none takes its creation time as its rank, the order of a board nobody arranged.
const RankKey = "x-capsa-rank"

// TaskRank returns the rank the file names by RankKey: nil when the key is absent or its value is
// not an integer (the linter warns, and a write leaves the stored rank alone). Another type carries none.
func (c *Concept) TaskRank() *int64 {
	if c.Type != TaskType {
		return nil
	}
	switch v := c.Frontmatter[RankKey].(type) {
	case int:
		r := int64(v)
		return &r
	case int64:
		return &v
	}
	return nil
}

// AssignKey holds a task's addressee: ONE login, as the accounts of the installation are named. A task that
// carries none, or an empty value, is addressed to nobody: whoever asks may claim it.
const AssignKey = "x-capsa-assign"

// loginMaxBytes is the longest login an account of an installation has.
const loginMaxBytes = 64

// ValidLogin reports whether login is a login as the accounts of an installation are named: one byte to
// loginMaxBytes, each a lower-case Latin letter, a digit or one of ".", "_", "@" and "-". The value is judged as
// written — nothing is trimmed and no letter is folded to a lower case: a Task's file carries the login as the
// accounts are named (TaskAssignMalformed asks this), and the service folds what a caller sends before it asks.
// The grammar is defined here once; the service's ValidLogin is built on it.
func ValidLogin(login string) bool {
	if login == "" || len(login) > loginMaxBytes {
		return false
	}
	for i := range len(login) {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789._@-", rune(login[i])) {
			return false
		}
	}
	return true
}

// TaskAssign returns the addressee the file names by AssignKey, as written: empty when the key is absent, empty or
// blank, and when its value is not one login as the accounts are named (TaskAssignMalformed says so). Another type
// carries none. Whether an installation has the account is the write's to judge: the linter reads a directory,
// never a base.
func (c *Concept) TaskAssign() string {
	if c.Type != TaskType || c.TaskAssignMalformed() {
		return ""
	}
	s, _ := c.Frontmatter[AssignKey].(string)
	return strings.TrimSpace(s)
}

// TaskAssignMalformed reports whether the file carries AssignKey in a form that is not one login as the accounts
// are named: a value of another type — a list, a mapping —, or a string outside the grammar of ValidLogin (a
// second line, a space, an upper-case letter, another character, past its length). The linter warns (CAPSA-W013)
// and a write refuses the file. An absent key, a null, an empty and a blank value are well formed: no addressee.
func (c *Concept) TaskAssignMalformed() bool {
	if c.Type != TaskType {
		return false
	}
	v, ok := c.Frontmatter[AssignKey]
	if !ok || v == nil {
		return false
	}
	s, isString := v.(string)
	return !isString || (strings.TrimSpace(s) != "" && !ValidLogin(s))
}

// DependsOn returns the dependencies as concept ids, normalized, in the order written and without
// repeats; a scalar counts as a list of one (§11.2). An entry that does not normalize is dropped:
// it cannot be a concept of the bundle.
func (c *Concept) DependsOn() []string {
	var raw []string
	switch v := c.Frontmatter[DependsOnKey].(type) {
	case []any:
		for _, it := range v {
			if s, ok := it.(string); ok {
				raw = append(raw, s)
			}
		}
	case string:
		raw = []string{v}
	}
	var out []string
	for _, r := range raw {
		p, ok := NormalizeDependency(r)
		if ok && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// NormalizeDependency turns a value of DependsOnKey into a concept id: the bundle-relative path
// without ".md", resolved from the bundle root whatever directory the task is in. A URI, a path
// that escapes the bundle, a reserved or hidden file and an empty value are not dependencies.
func NormalizeDependency(target string) (string, bool) {
	p, ok := ResolvePath("", target)
	if !ok {
		return "", false
	}
	p = strings.TrimSuffix(p, ".md")
	if p == "" || !IsConceptFile(p+".md") {
		return "", false
	}
	return p, true
}

// ReceiptKey holds a task's receipt: the addressee's answer to an assign, "seen" or "declined" (ReceiptSeen,
// ReceiptDeclined). It is not a status: a task with a receipt stays what its status says — a declined one is open
// until its assigner reassigns or cancels it. Only the addressee writes it, and only a write replaces it: the last
// answer stands in the file, the earlier ones are the versions' history.
const ReceiptKey = "x-capsa-receipt"

// ReceiptReasonKey holds why the addressee declined, one line beside ReceiptKey's "declined"; it stands with a
// decline alone. The reason is the file's, as every value is, and reaches no audit row, no log line and no error.
const ReceiptReasonKey = "x-capsa-receipt-reason"

// The two receipts.
const (
	ReceiptSeen     = "seen"
	ReceiptDeclined = "declined"
)

// TaskReceipt returns the receipt the file names by ReceiptKey and, with a decline, its reason as written; empty
// when the key is absent, is not one of the two receipts, or the concept is no task. The reason is returned with a
// decline alone, and only as a string: a value of another type reads as no reason.
func (c *Concept) TaskReceipt() (kind, reason string) {
	if c.Type != TaskType {
		return "", ""
	}
	k, _ := c.Frontmatter[ReceiptKey].(string)
	if k != ReceiptSeen && k != ReceiptDeclined {
		return "", ""
	}
	if k == ReceiptDeclined {
		reason, _ = c.Frontmatter[ReceiptReasonKey].(string)
	}
	return k, reason
}
