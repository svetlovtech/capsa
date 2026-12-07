# A project note at compaction

From a capsa clone, install the plugin for your client. Both adapters need Node.js and a capsa MCP connection with write access to the intended bundle.

| Client | Install |
| --- | --- |
| Claude Code | `claude plugin install capsa-episode --marketplace ./plugins` (CLI 2.1.292 or later). For an older CLI, load the local plugin for one session with `claude --plugin-dir ./plugins/episode`. |
| OpenCode | `node plugins/install-opencode.mjs`. The installer places a loader in the user's OpenCode plugin directory. Keep the clone at its installed location and restart the client. |

Set `CAPSA_EPISODE_BUNDLE` to the intended bundle slug in the environment of the client process. Unset it and restart the client to turn capture off. An empty or invalid slug also disables it. The plugin uses the client's existing capsa connection.

At a compaction boundary the agent receives one question about project decisions, lessons and unfinished work. It can call `memory_remember` once when there is a note worth keeping. A session closed before its first compaction gets no reminder.

- Claude Code delivers the question to the working agent through `SessionStart` with matcher `compact`. The actual `SessionEnd` event has no continuation for a tool call. [Claude Code hooks](https://code.claude.com/docs/en/hooks) and [local marketplace installation](https://code.claude.com/docs/en/discover-plugins), checked 2026-12-07.
- OpenCode 2 queues the question on the same session from its `compaction` hook. OpenCode 1 queues it through `session.promptAsync` when it receives `session.compacted`. [OpenCode plugin lifecycle](https://opencode.ai/docs/build/plugins/server/) and [v1 SDK source](https://github.com/anomalyco/opencode/tree/v1.4.2/packages/sdk/js), checked 2026-12-07.

An exclusive empty marker per client and session prevents duplicate prompts on repeated compaction, concurrency or restart. Markers live under `$XDG_STATE_HOME/capsa/episode-hooks` (default `~/.local/state/capsa/episode-hooks`). A failed delivery consumes the prompt for that session. The plugin never opens a transcript or calls a model. The agent's normal token usage and tool permissions apply.

Run the adapter tests with `node --test plugins/episode.test.mjs`.
