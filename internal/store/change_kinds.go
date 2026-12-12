package store

import "slices"

// changeActions are the actions the change feed shows: what changed the
// knowledge. Not the tokens', not a bundle's creation (empty: its first
// concept is the change), not a lint run's summary (each fixed concept is a
// concept.put).
//
// `bundle.migrate` is a base's move out of the home into a database of its
// own. Its row stands in both logs under one number — the home's next — and
// carries identifiers and counts alone.
//
// `skill.put`, `skill.replace_files` and `bundle.import_skills` are of the
// Skill feature, which left capsa: no write records them any more. The three
// names stay so that a row of a past build is a change in the feed, never an
// error.
//
// `episode.consolidate` is not among them. The episode log left capsa, and a
// mark's row named an episode — a thing no request reads any more — not a
// path: the row stays in the database, out of the feed.
var changeActions = []string{
	"concept.put", "concept.edit", "concept.deprecate", "concept.delete",
	"task.create", "task.claim", "task.complete", "task.fail", "task.release",
	"task.cancel", "task.reopen", "task.reorder",
	"skill.put", "skill.replace_files",
	"bundle.import", "bundle.import_skills", "bundle.delete", "bundle.migrate",
}

// ChangeKinds is the feed's kinds, in the feed's own order: the order the
// console stacks them in.
func ChangeKinds() []string { return slices.Clone(changeActions) }
