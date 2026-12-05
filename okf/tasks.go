package okf

import (
	"slices"
	"strings"
)

// Concept types capsa gives a meaning to. OKF registers no types (§4.1: a
// consumer treats an unknown type as a generic concept), so these are capsa's
// own vocabulary, spelled once so that the service, the store and the docs
// agree on it.
const (
	// TaskType marks a task: a unit of work an agent claims with a lease,
	// does, and closes.
	TaskType = "Task"
	// SkillType marks a skill: a concept whose body is the instruction
	// text an agent follows.
	SkillType = "Skill"
)

// Task statuses live in the OKF `status` field. §5.4 keeps the vocabulary
// open: a value outside draft | stable | deprecated is kept raw and is not
// current knowledge, which is what takes tasks out of memory_search and the
// default listing, and gives them a listing of their own.
const (
	TaskOpen       = "open"
	TaskInProgress = "in_progress"
	TaskDone       = "done"
	TaskFailed     = "failed"
	TaskCancelled  = "cancelled"
)

// taskStatuses is the vocabulary above, for IsTaskStatus.
var taskStatuses = []string{TaskOpen, TaskInProgress, TaskDone, TaskFailed, TaskCancelled}

// IsTaskStatus reports whether s is one of the task statuses.
func IsTaskStatus(s string) bool { return slices.Contains(taskStatuses, s) }

// TaskStatusOf maps a raw status value of a Task to its lifecycle status:
// "stable", which is what an absent status reads as, is an open task; any
// other value is returned as written.
func TaskStatusOf(raw string) string {
	if raw == StatusStable {
		return TaskOpen
	}
	return raw
}

// TaskStatus returns the lifecycle status of a task. The parser reads an
// absent `status` as "stable"; for a task that is an open one. A value outside
// the vocabulary is returned raw: it is shown as written and claims nothing.
func (c *Concept) TaskStatus() string {
	if c.Type != TaskType {
		return c.Status
	}
	return TaskStatusOf(c.Status)
}

// DependsOnKey is the extension key that holds a task's dependencies: §4.1
// tells producers to name their own keys `x-<producer>-<name>`, and §12.2
// defers typed relationships until the community agrees on one form. Its value
// is a list of concept ids, bundle-relative, of the tasks this task waits for.
// The reverse relation ("blocks") is never written to a file; Edges computes
// it from this key.
const DependsOnKey = "x-capsa-depends-on"

// RankKey is the extension key that holds a task's place in the board's
// order (journal 027), as capsa writes it on an export: an integer, the
// lowest first. A task whose file carries none takes its creation time as
// its rank — creation order is the order of a board nobody arranged.
const RankKey = "x-capsa-rank"

// TaskRank returns the rank a Task's file names by RankKey: an integer, or
// nil when the key is absent or its value is not an integer (a float, a
// string, a list: the linter warns, and the write leaves the stored rank
// alone). A concept of another type carries none.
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

// DependsOn returns the dependencies named by DependsOnKey: concept ids,
// normalized, in the order written and without repeats. A missing key, a
// null, an empty list and a scalar that is not a string yield none (§11.2
// rules 1–2: one item is a list of one). An entry that does not normalize is
// dropped — it cannot be a concept of the bundle.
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

// NormalizeDependency turns a value of DependsOnKey into a concept id: the
// bundle-relative path without its ".md" suffix. A leading "/", a "./", a
// "#fragment" and percent-encoding are accepted, as for any path field (§6);
// the value is an id, so it resolves from the bundle root whatever directory
// the task is in. A value with a URI scheme, one that escapes the bundle, a
// reserved or hidden file and an empty one is not a dependency (false).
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

// SkillNameKey is the frontmatter key holding a skill's name: the `name` key
// an Agent Skills SKILL.md has, so that a skills directory reads the same
// after an import.
const SkillNameKey = "name"

// SkillName returns the skill's name: the frontmatter `name`, "" when absent.
func (c *Concept) SkillName() string { return str(c.Frontmatter[SkillNameKey]) }

// MaxSkillName is the longest skill name.
const MaxSkillName = 64

// ValidSkillName reports whether name can be a skill's name: 1..64 lower-case
// ASCII letters, digits and hyphens — the name grammar of Agent Skills, and
// one that is safe as a path segment.
func ValidSkillName(name string) bool {
	if name == "" || len(name) > MaxSkillName {
		return false
	}
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			continue
		}
		return false
	}
	return true
}
