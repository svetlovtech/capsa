# 013. What five clean branches did to each other (2026-12-03)

## Context

Five agents wrote five branches in parallel, each cut from one commit of
`main`, each green on its own tree (fmt, the lint gate, vet, the suite with
the database, build). The orchestrator merged them into `main` in sequence
with `git merge --no-ff`. Git reported conflicts in four files — the
changelog, `config_test.go`, `internal/store/tokens.go`, `server.go` — and
they were resolved by hand, keeping both sides. Then the gates ran on the
merged tree.

## Decision

Three rules, one per incident below.

1. **After the last merge, build and vet before anything else.** Git sees a
   conflict when two branches change the same lines of one file. It sees
   nothing when two branches add a function of the same name to two files of
   one package — and that is a compile error. This goes into the "Run
   parallel agents" recipe of AGENTS.md.
2. **A test of a security property changes the bytes, not the text.** A
   tampered ciphertext is produced by flipping a bit of the decoded value and
   sealing it again, never by editing a character of its encoding.
3. **A worktree is removed only when its agent's run has ended** — its final
   report is in, or the session list says it is idle. A clean tree proves
   nothing about a running agent: it may be six minutes away from its first
   write.

## Consequence

The gates after a merge are run in the order build → vet → lint → the suite,
and a merge is not called done when its last conflict is resolved but when
they are green. A test that tampers decodes first. The "Run parallel agents"
recipe names the build as the first check and the session as the only proof
that an agent has stopped.

## Case

**Same name, two files.** Symptoms: `go build` failed on a tree that git
called clean — `listOf redeclared in this block` (`okf/okf.go` and
`okf/lint_file.go`), then `taskStatuses redeclared` (`okf/tasks.go` and
`okf/lint.go`), then `undefined: ctxBG` (`cmd/capsa/lint.go`). Root cause:
the audit branch deduplicated the parser's list rule into `listOf` and
removed `ctxBG()` in favour of `cmd.Context()`; the linter branch, written
against the old tree, added its own `listOf` (a different function: the
mappings of a list field), its own copy of the task statuses, and calls to
`ctxBG()`. Neither name existed at the base commit. Fix: the owner of the
domain keeps the name — `listOf` and `IsTaskStatus` — and the linter takes
`mappingsOf` and the exported vocabulary. Evidence: commit `cea2977`; the
third error appeared only after the first two were fixed, one compiler pass
at a time.

**A tampering that was a no-op.** Symptoms:
`TestOpenRefusesWhatItCannotOpen/tampered_ciphertext` failed on the merged
tree — `Box.Open` returned the plaintext and no error — and had passed on
the branch that wrote it. The `Box` was not touched by any merge. Root
cause: the test swapped the last base64 character of the sealed value for
`A`. `Seal` encodes with `RawStdEncoding`, whose last character carries two
bits of the last byte and four zeros; for one tag in four the last byte ends
in `00`, the character is `A` already, and the "tampered" string is the
original. The test was a coin flip with a 3-in-4 chance of passing, and the
author's runs came up heads. Fix: decode, flip one bit of the tag, encode.
Evidence: commit `1d05c58`; the new test passed 300 consecutive runs, the
old one failed in both runs made on the merged tree. The rule is general: a
random nonce is not a randomness in the test (AGENTS.md §5, rule 8) until
an assertion depends on its bits — and this one did, silently.

**A worktree removed under a running agent.** Symptoms: the first agent
assigned the MCP migration had, after thirteen hours, one modified `go.mod`
and nothing else; the orchestrator took it for dead and force-removed its
worktree. Six minutes earlier the agent had begun to write: its uncommitted
work — five files, three of them code — was deleted. Root cause: "clean
tree" was read as "not working". The agent was working — slowly (244 steps
in thirteen hours, each turn minutes long) — and its session was never
idle. The removal command overrode its own dirty check for that one
worktree. Fix: the draft was recovered twice, from the session's log
(`edit.go`, 498 lines, the final version) and from the agent's own handover
after it was told to stop; the core agent ports it. The clone the agent
made under `/tmp` when it found its worktree gone is clean and pushes
nothing. Evidence: the session record in OpenCode's database; the recovery
under `/tmp/opencode/recovery` (outside the repositories, like every scratch
file).

## Evidence

The merges `b8a4e7e`, `5fa623b`, `1c22187`, `c1211fd`, `a7c4507`; the fixes
`cea2977` and `1d05c58`; on `1d05c58` the gates read: `golangci-lint run`
0 issues, the suite `ok` for every package with no skip, `make smoke`
passed.
