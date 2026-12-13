# Hooks: the brief before the first message

A host can run a command of capsa at two moments of a session: at its start and before a compaction.
The first prints where the work stood, so the agent reads it without being asked. The second prints
one line that names the checkpoint skill, or with `--summary` the instruction for a compaction summary.
No model is called and nothing is written.

## What each command prints

| Command | Moment | stdout | Exit |
|---|---|---|---|
| `capsa hook session-start` | The start of a session, and the start after a compaction | The brief: at most 40 lines, or one JSON document with `--format json` | 0 |
| `capsa hook pre-compact` | Before a compaction, in a host that shows the line or ignores it | One line: where the checkpoint skill is | 0 |
| `capsa hook pre-compact --summary` | Before a compaction, in a host that makes the stdout the instruction of its summary | At most ten lines: what the summary keeps, then a last line that names the resume skill | 0 |

The brief, in this order:

1. The token: its name, and the bundles it may read.
2. The open and the in-progress tasks of the bundle named: a path, a status, and the time of the last change or of the claim.
3. The last changes of the token's reach, newest first: an age, a kind, a path and the actor.
4. What the agents asked in the last seven days and did not find — when there is one: the counts of the window and the first words of the list, each with how often it was asked. With `--format json` it is the object `unanswered`; nothing when every search found something.
5. The parts that could not be read, each with a class of why.
6. The last line: where the resume skill is ([skills/capsa-resume/SKILL.md](../skills/capsa-resume/SKILL.md)).

Identifiers and times alone — never a body, a note or a title — with the one exception of the words a search asked by: a search that found nothing is in the brief for the agent to store what is missing, and the whole list is `GET /api/v1/queries/misses` ([docs/api.md](api.md)).

| Flag | Default | What it does |
|---|---|---|
| `--bundle SLUG`, `-b` | none | The bundle whose tasks the brief lists. Without it they are left out, and a line says why. |
| `--limit N`, `-n` | 10 | At most N tasks and N changes. 0 is the default, 100 the most. In the text the two lists share the lines the others leave. |
| `--format text\|json`, `-f` | `text` | `json` is the same brief as one document. |

## A failure and its exit code

| What went wrong | stdout | stderr | Exit |
|---|---|---|---|
| `CAPSA_TOKEN` is not set, the configuration cannot be read, the server cannot be reached, the token is not active or has no `read` scope | The last line alone | `capsa hook session-start:` and a reason | 0 |
| One read fails and the others answer | The brief, with a `not read:` line | nothing | 0 |
| `--format` names another format, or `--limit` is outside 0 to 100 | nothing | the usage | 2 |
| `pre-compact` is given an argument or a flag other than `--summary` | nothing | the usage | 2 |

A reason names an identifier or a class, never the server's message. A read that failed is one of
`no such bundle`, `not allowed for this token`, `the server did not answer in time`, `server unreachable` and `failed`.
The reads end after 5 seconds. Both modes of `capsa hook pre-compact` read nothing and exit 0 always.

## The instruction of `--summary`

The text is fixed and written for the model that makes the summary. It asks the summary to keep the task
in progress and the path of its task in capsa, what the session changed last, what is next and the
decisions left open, and to end with the resume skill ([skills/capsa-resume/SKILL.md](../skills/capsa-resume/SKILL.md)),
which finds the thread again after the compaction. It names no tool and no host, and needs no token and no server.

## What a hook needs

- `capsa` on the `PATH` of the host's process.
- `CAPSA_TOKEN`: a token with the `read` scope.
- The configuration as every command reads it: the file `ENV_FILE` names, else a `.env` in the working directory, else the default home's (`~/.config/capsa/.env`, over which the environment wins) ([the setup skill](../skills/capsa-setup/SKILL.md), step 3).

A hook has the environment of the host's process, not of a shell opened beside it. Without any of the
three the first command prints its last line and exits 0: a session goes on.

## The hosts

Each row is what the host's own page says, read on 2026-12-09.

| Host | Where the hook is written | What the host does with stdout | Read |
|---|---|---|---|
| Claude Code | `SessionStart` and `PreCompact` in `hooks/hooks.json` of a plugin, or in `.claude/settings.json` of a project | `SessionStart`: the text is added to Claude's context, 10,000 characters at most. `PreCompact`: the text is the instruction of the compaction summary, 10,000 characters at most; Claude does not read it before the compaction. | 2026-12-09 |
| Codex | `hooks.json`: the user's (`$CODEX_HOME/hooks.json`) or a trusted project's (`.codex/hooks.json`); or `[[hooks.SessionStart]]` in `config.toml` | `SessionStart`: the text is added as developer context. `PreCompact`: the text is ignored; a JSON object with `systemMessage` is shown as a warning in the interface or the event stream. | 2026-12-09 |
| OpenCode | The server part of a plugin: a `.ts` file under `.opencode/plugins/`, or an entry of `plugins` in `opencode.json(c)` | No shell hook is configured. `ctx.session.hook("context")` runs before each call of the agent loop and edits the system instructions: the brief's text goes into `event.system` there. `ctx.session.hook("compaction")` runs for the checkpoint summary. | 2026-12-09 |

The pages: Claude Code's [hooks](https://code.claude.com/docs/en/hooks),
[plugin manifest](https://code.claude.com/docs/en/plugins/manifest-reference) and
[marketplace](https://code.claude.com/docs/en/plugin-marketplaces); Codex's [hooks](https://developers.openai.com/codex/hooks);
OpenCode's [plugins](https://opencode.ai/docs/plugins/) and [server part](https://opencode.ai/docs/build/plugins/server).

Claude Code reads `--summary` as the instruction its model gets for the summary. Codex reads neither mode:
its `systemMessage` carries the one line, so its hook calls the command without the flag. None of the three
shows a `PreCompact` text to the agent as a message before the compaction. Claude Code and Codex start the
session again after a compaction (`compact` is the source), and the brief is added then. A checkpoint is
written while the context is still whole: the agent runs the checkpoint skill when the user asks, or before
a session ends ([skills/capsa-checkpoint/SKILL.md](../skills/capsa-checkpoint/SKILL.md)). capsa publishes no
plugin for OpenCode: one would print the brief once a session into `event.system`.

### Claude Code

The plugin is in this repository, in the shape the host's pages give it: a marketplace's file and a
plugin with the two hooks. Each hook calls `capsa hook` on the `PATH`; the `PreCompact` hook calls
`capsa hook pre-compact --summary`.

```bash
claude plugin marketplace add svetlovtech/capsa
claude plugin install capsa@capsa
```

A project that names its bundle writes the hook in its own `.claude/settings.json` instead of installing
the plugin: two hooks would print two briefs.

```json
{
  "hooks": {
    "SessionStart": [{ "matcher": "startup|resume|clear|compact", "hooks": [{ "type": "command", "command": "capsa hook session-start --bundle kb", "timeout": 15 }] }],
    "PreCompact": [{ "hooks": [{ "type": "command", "command": "capsa hook pre-compact --summary", "timeout": 15 }] }]
  }
}
```

### Codex

`.codex/hooks.json` of a trusted project, or `$CODEX_HOME/hooks.json`. Codex runs a hook only after
it is trusted once: `/hooks` lists it.

```json
{
  "hooks": {
    "SessionStart": [{ "matcher": "startup|resume|clear|compact", "hooks": [{ "type": "command", "command": "capsa hook session-start --bundle kb", "timeout": 15 }] }],
    "PreCompact": [{ "hooks": [{ "type": "command", "command": "printf '{\"systemMessage\":\"%s\"}\\n' \"$(capsa hook pre-compact)\"", "timeout": 15 }] }]
  }
}
```
