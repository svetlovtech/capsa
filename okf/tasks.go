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
	// TaskEntryType is an entry of a task's journal: a concept under the task, whose TaskKey names it.
	TaskEntryType = "TaskEntry"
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

// TaskKey names, in the frontmatter of an entry of a task's journal, the task the entry belongs to: a path,
// as a link names one. It makes the has_note edge and is never mapped (ManifestLinksKey).
const TaskKey = "x-capsa-task"

// EntryTask returns the task an entry's TaskKey names — its concept id, resolved as a link target is, from the
// entry's directory or the bundle root — and whether the key names one. A concept without the key, an empty
// value, a value that is not a string and a value that resolves to nothing inside the bundle name no task.
// Whether what it names is a Task of the bundle is the caller's to say.
func (c *Concept) EntryTask() (string, bool) {
	v, ok := c.Frontmatter[TaskKey].(string)
	if !ok || v == "" {
		return "", false // an empty value is an absent key
	}
	p, ok := ResolvePath(c.Dir, v)
	if !ok {
		return "", false
	}
	return strings.TrimSuffix(p, ".md"), true
}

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
