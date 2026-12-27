package store

import "slices"

// The actions of the audit log, each one constant and spelled nowhere else. A write names its row by one of
// them, and the lists that read the log — the feed's kinds, the kinds of a whole bundle — read the same names:
// a name misspelt at a write does not build. A value is what a stored row carries, so it never changes.
const (
	ActionConceptPut       = "concept.put"
	ActionConceptEdit      = "concept.edit"
	ActionConceptDeprecate = "concept.deprecate"
	ActionConceptDelete    = "concept.delete"
	ActionConceptRestore   = "concept.restore"
	ActionConceptMove      = "concept.move"
	ActionConceptMerge     = "concept.merge"
	ActionConceptVerify    = "concept.verify"
	ActionConceptPurge     = "concept.purge"

	ActionTaskCreate   = "task.create"
	ActionTaskClaim    = "task.claim"
	ActionTaskComplete = "task.complete"
	ActionTaskFail     = "task.fail"
	ActionTaskRelease  = "task.release"
	ActionTaskCancel   = "task.cancel"
	ActionTaskReopen   = "task.reopen"
	ActionTaskAssign   = "task.assign"
	// ActionTaskReceipt is the addressee's answer to an assign — seen, or declined with a reason the file keeps.
	ActionTaskReceipt = "task.receipt"
	// ActionTaskLeaseSoon is the janitor's announcement that a live lease has a third of its length or less left,
	// once a lease. It stands in the feed — a webhook's pass posts it as any change — and is no write of the Task.
	ActionTaskLeaseSoon = "task.lease_soon"
	// task.reorder is ActionTaskReorder and task.note is ActionTaskNote, beside their families.

	ActionSkillPut          = "skill.put"
	ActionSkillReplaceFiles = "skill.replace_files"

	ActionBundleImport       = "bundle.import"
	ActionBundleImportSkills = "bundle.import_skills"
	ActionBundleDelete       = "bundle.delete"
	ActionBundleMigrate      = "bundle.migrate"
	ActionBundleCreate       = "bundle.create"
	ActionBundleUpdate       = "bundle.update"
	ActionBundleLintFix      = "bundle.lint_fix"

	ActionPluginEnable  = "plugin.enable"
	ActionPluginDisable = "plugin.disable"

	ActionTokenCreate = "token.create"
	ActionTokenRevoke = "token.revoke"
	// ActionTokenWebhook is a token's webhook set, changed or cleared — the host of the address in the detail,
	// never the address whole and never the secret. Like the tokens' other actions it is an audit row and not a
	// change of the feed.
	ActionTokenWebhook = "token.webhook"

	ActionSessionLogin  = "session.login"
	ActionSessionLogout = "session.logout"
	ActionSessionDelete = "session.delete"

	ActionUserAdd     = "user.add"
	ActionUserRole    = "user.role"
	ActionUserBundles = "user.bundles"
	ActionUserPasswd  = "user.passwd"
	ActionUserEnable  = "user.enable"
	ActionUserDisable = "user.disable"

	ActionMemberSet    = "member.set"
	ActionMemberRemove = "member.remove"

	ActionBlobPut = "blob.put"

	// ActionFilePut is a file attached to a bundle as an asset — the concept's own write, the row of the assets
	// beside it and the bytes in a file store. The detail carries the path and the hash.
	ActionFilePut = "file.put"
	// ActionFileFetch is a file fetched from its connection on demand: the asset's id and the hash.
	ActionFileFetch = "file.fetch"
	// ActionAssetUpsert is the concept's own write of a change a connection's pass found: the asset's id and its
	// state, never a file's name.
	ActionAssetUpsert = "asset.upsert"

	// ActionConnectionCreate, ActionConnectionUpdate, ActionConnectionDelete and ActionConnectionSync are a
	// connection's — made, changed, dropped, and a pass that kept a cursor after changes stood. The detail carries
	// the connection's id and the counts; never a credential, a root or a file's name.
	ActionConnectionCreate = "connection.create"
	ActionConnectionUpdate = "connection.update"
	ActionConnectionDelete = "connection.delete"
	ActionConnectionSync   = "connection.sync"
)

// changeActions are the actions the change feed shows: what changed the
// knowledge. Not the tokens', not a bundle's creation (empty: its first
// concept is the change), not a lint run's summary (each fixed concept is a
// concept.put).
//
// `plugin.enable` and `plugin.disable` are a plugin turned by a hand: the
// feature is gone or back for every agent of the installation, and its data
// stays — a change an agent reading the feed is told of.
//
// `concept.restore` is a concept brought back from the trash. The feed shows
// it as it shows the delete: a client that took the delete away fetches the
// concept again, and an export since a cursor writes its file.
//
// `concept.purge` is the worker's: a concept older than the trash's days is
// deleted for good, with everything of it. It is not among them — the
// delete's row said the change already — and the feed never shows it; the
// audit log keeps the row.
//
// `bundle.migrate` is a base's move out of the home into a database of its
// own. Its row stands in both logs under one number — the home's next — and
// carries identifiers and counts alone.
//
// `concept.move` is a document renamed: the concept at its new path and every document that named the old path, written
// to name the new one — a row each — and the move's own row with `complete`, false when the run stopped after it changed
// something. The old path's row to the trash is the delete's.
//
// `concept.merge` is two documents joined: the kept one written with the dropped one's blocks, every document that
// named the dropped path written to name the kept one — the move's rows — and the dropped one deprecated. The merge's own
// row carries `complete`, false when the run stopped after it changed something. A frontmatter is never merged.
//
// `concept.verify` is a person confirming a document current from the console: a `verified` event written into its
// frontmatter, and `stale_after` a year ahead where the document was stale. Its row carries the verifier alone.
//
// `asset.upsert` is a connection's pass writing the concept of a file the folder holds — a new one pending, a
// changed one pending anew, or one gone before the pass trashes it. It is a concept's own write, as `file.put` is.
//
// `file.fetch` and the four of a connection — `connection.create`, `connection.update`, `connection.delete` and
// `connection.sync` — are the files' changes an agent reading the feed is told of: a file's bytes fetched on
// demand, and a connection made, changed, dropped, and a pass that kept a cursor after changes stood. A connection's
// row names the connection by its id where a concept's names its path, and no version.
//
// // `skill.put`, `skill.replace_files` and `bundle.import_skills` are of the
// Skill feature, which left capsa: no write records them any more. The three
// names stay so that a row of a past build is a change in the feed, never an
// error.
//
// `episode.consolidate` is not among them. The episode log left capsa, and a
// mark's row named an episode — a thing no request reads any more — not a
// path: the row stays in the database, out of the feed.
var changeActions = []string{
	ActionConceptPut, ActionConceptEdit, ActionConceptDeprecate, ActionConceptDelete, ActionConceptRestore,
	ActionConceptMove, ActionConceptMerge, ActionConceptVerify, ActionFilePut, ActionAssetUpsert,
	ActionFileFetch, ActionConnectionCreate, ActionConnectionUpdate, ActionConnectionDelete, ActionConnectionSync,
	ActionTaskCreate, ActionTaskClaim, ActionTaskComplete, ActionTaskFail, ActionTaskRelease,
	ActionTaskCancel, ActionTaskReopen, ActionTaskAssign, ActionTaskReceipt, ActionTaskReorder, ActionTaskLeaseSoon,
	ActionSkillPut, ActionSkillReplaceFiles,
	ActionBundleImport, ActionBundleImportSkills, ActionBundleDelete, ActionBundleMigrate,
	ActionPluginEnable, ActionPluginDisable,
}

// ChangeKinds is the feed's kinds, in the feed's own order: the order the
// console stacks them in.
func ChangeKinds() []string { return slices.Clone(changeActions) }
