# 015. The configuration travels as one file (2026-12-03)

## Context

The owner has one database and wants to use it from several machines: "the
configuration must be transferable to another machine quickly". The only way
was to copy a `.env` by hand. The settings were scattered over the
environment, `ENV_FILE` and the defaults, with no command to say what was in
effect; nothing wrote a file a second machine could use; and `capsa token
create` printed a token with no client configuration. One rule of the brief
shaped everything: the content key is printed into the export file and
nowhere else.

## Decision

**One table of settings, three scopes.** `configSettings` in
`cmd/capsa/config.go` lists every `CAPSA_*` the server reads in the order of
`.env.example`, with a function for the value in effect. `shared` is what
must be the same for the same database to behave the same: the URL, the
content key, the embeddings block, the reranker block, `CAPSA_TOOLS`,
`CAPSA_MCP_MAX_RESULT_BYTES`, `CAPSA_TASK_LEASE_SECONDS`,
`CAPSA_INDEX_INTERVAL_SECONDS`. `local` is the machine's own —
`CAPSA_HTTP_ADDR`, the two log settings, the key file's path — and
`READINESS_ADDR` is named with them. `byFile` is `CAPSA_INSTRUCTIONS_FILE`,
a path the other machine may not have: written commented out. A default is
written like a set value: an explicit value travels, a default can change.

**Export by writing a file, never stdout.** Without `--redact`, `--out` is a
usage error away: the file holds the key, the database password and the API
keys in clear. It is written through a temporary file and a rename, so it
is never half-written and is always `0600` — even when `--force` replaces
one that was wider. An existing file is refused without `--force`. With
`--redact` the placeholders (`<set>`, `<empty>`, `<password>`, in angle
brackets so that a server handed one fails to start) may go to stdout, and
the summary is a diagnostic on stderr.

**A stdio entry carries the configuration by reference.** `token create
--client X --transport stdio` puts `ENV_FILE=<absolute path>` and the token
in the entry's environment, not the shared keys one by one. Inlining them
was rejected twice over: the content key would be printed outside the
export file, and "what a stdio server needs" is a list that rots — the
CLI's `wire` today passes the service neither the reranker nor the task
lease that `serve` does. A key file by path was rejected too: a path the
other machine may not have. The entry names the env file this process
loaded from, by absolute path, because the client starts the server from
its own working directory. An env file that sets `CAPSA_TOKEN` is refused,
since the file wins over the environment and the server would run as that
token; without an env file the command is a usage error that says how to
make one.

**`client_config` in the stdout document, not on stderr.** One JSON
document stays the rule: a script reads the token and its entry in one
place, and stderr keeps being for diagnostics. Everything that can fail is
settled before the token is minted, so no token is made for an entry that
cannot be printed.

**Shapes looked up, never recalled.** Each vendor's documentation was read
on 2026-12-03 (`opencode.ai/docs/mcp-servers`, `code.claude.com/docs/en/mcp`,
`modelcontextprotocol.io` "Connect to local MCP servers" for Claude Desktop,
`cursor.com/docs/context/mcp`, `developers.openai.com/codex/mcp` and
`/codex/cli/reference` for Codex). Claude Desktop got no HTTP shape: a
remote server there is a connector added in its settings. `codex mcp add`
takes the bearer by the name of a variable (`--bearer-token-env-var`), so
Codex's entry hands the token over as the environment to set, with the TOML
that carries it inline.

## Consequence

A second machine is three commands: carry the export, `ENV_FILE=<file>
capsa config check`, `ENV_FILE=<file> capsa token create --client …`. The
key, the model and the policy settings travel; the listen address and the
log format do not. `config check` proves the key and the database and only
*warns* about the embedding model: the database does not record which model
made its vectors (`docs/design.md` §8; not built). A stdio entry is minted
where the client runs and depends on a file at a path; the export is that
file, since it names none. Every client shape is a claim with a date on it.

## Case

*`opencode mcp add` and `oauth: false`.* OpenCode 2.4.1, run in an isolated
root (its own `HOME` and `XDG_*`), wrote `{"type": "remote", "url": …,
"headers": {"Authorization": "Bearer …"}}` with no `oauth: false`, and the
server showed `connected`; with `"oauth": false` added by hand it connected
too. The entry capsa prints keeps `oauth: false`: the documentation asks it
for a server that takes a header credential only, and it says "no OAuth"
without depending on a default. The stdio entry capsa prints —
`{"type": "local", "command": ["/path/capsa", "mcp"], "environment":
{"ENV_FILE": …, "CAPSA_TOKEN": …}}` — was written by that command too and
connected, the `capsa mcp` process visible as the client's child.

*A value an env file cannot carry.* godotenv v1.5.1 ends a quoted value at
the first quote not preceded by a backslash, so a value that ends with a
backslash escapes its own closing quote and swallows the next line. Every
other value round-trips through the loader's parser exactly (the test runs
the hostile ones through `godotenv.Parse`, and the whole configuration
through `LoadConfig`). The export refuses such a value and names
`--format json`.

*`opencode mcp list --standalone`* printed "No MCP servers configured" in
2.4.1 while `opencode debug config --standalone` listed both entries; the
connection state was read from a private `opencode serve` (`/api/mcp`).

*Found and not fixed.* `.env.example` gives `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION`
unquoted with a literal `\n`; unquoted values do not expand escapes, so the
template sends the model `…the query\nQuery:` with a backslash and an `n`
where the built-in default has a newline. The value is its owner's to change.

## Evidence

`cmd/capsa/config_test.go`: `TestSettingsTableMatchesEnvExample` (the table
is `.env.example`, once, under one scope), `TestConfigExportWritesAPrivateFile`
(`0600`, the summary, the refusal, and the export alone loading to the same
`capsa.Config` as the environment did), `TestConfigExportRedacted` (a marker
secret absent from stdout and from the file), `TestConfigCheck` (every
state of the content and of the key), `TestEnvQuoteAndDSN`,
`TestConfigExportValueAnEnvFileCannotCarry`. `cmd/capsa/token_test.go`:
`TestTokenCreateClientHTTP`, `TestTokenCreateClientStdio` (every client's
entry: the token in it, the content key out of it), `TestTokenCreateClientUsage`
(a usage error before any configuration is read), `TestMCPAddress`,
`TestStdioEnvFile`.
