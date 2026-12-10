---
name: capsa-setup
description: Install and configure capsa — a memory and knowledge base for AI agents — as an MCP server for this user, around capsa init. Use when the user asks to set up capsa, install capsa, add persistent memory to an agent (Claude Code, Cursor, Cline, OpenCode, Claude Desktop), connect capsa MCP, import an OKF knowledge bundle into capsa, use one capsa database from another machine, or troubleshoot a capsa server.
---

# capsa setup

A checklist around `capsa init`, the one command from nothing to a working capsa: the env file,
a server, the console's login, two tokens, an import and a client's entry. capsa keeps OKF markdown
bundles in one HelixDB server — a graph database with a vector index and BM25 over the text — and
serves them over MCP. At the end the user has a server on loopback, a token in their MCP client and
their knowledge searchable.

Tick a box when its command ran and its output was read. Ask the user only where a box says so.

## 1. Preflight

- [ ] `uname -s -m` — Linux or macOS, amd64 or arm64 (Windows: Scoop, or the `.zip`).
- [ ] `docker info >/dev/null 2>&1 && echo docker:yes || echo docker:no` — `yes`: `capsa init --docker` starts the server too; `no`: a HelixDB server is needed first (step 2, the third box).
- [ ] `capsa version` — the binary is on `PATH`. Without it,
  `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh`
  (it reads the current release from `releases/latest` itself; `--prefix DIR`, `--version vX.Y.Z`),
  or `go install github.com/svetlovtech/capsa/cmd/capsa@latest` (Go 1.27). The current release is
  [the latest one](https://github.com/svetlovtech/capsa/releases/latest) — no document of capsa names its number; to pin one, `@v<the release you read this at>`.
- [ ] The ports, 8116 and 6969: Linux `ss -ltn | grep -E ':(8116|6969) '`, macOS `lsof -nP -iTCP:8116 -iTCP:6969 -sTCP:LISTEN` —
  a line: taken (`--http-port` or `--helix-port` in step 2); none: free; neither command there: not checked — say so.
- [ ] An embeddings endpoint — optional; without it a search answers by words alone.
  Ask which: hosted (the provider sees every text of a bundle) or local. `CAPSA_EMBEDDINGS_BASE_URL`,
  `CAPSA_EMBEDDINGS_API_KEY` and `CAPSA_EMBEDDINGS_MODEL` in the environment when `capsa init` runs are
  written into its env file; with Docker, `--local-embeddings` keeps the text on the machine.
- [ ] Say that `capsa serve` asks GitHub once a day whether a newer release is out — the running version in its `User-Agent`, nothing else; `CAPSA_UPDATE_CHECK=off` in the env file turns it off.
- [ ] A price for the providers' tokens — optional: `CAPSA_EMBEDDINGS_USD_PER_MTOK` and `CAPSA_RERANK_USD_PER_MTOK`, the operator's figures in USD per million tokens — capsa knows no provider's price; with one set, `/api/admin/usage` estimates the dollars beside the tokens it counted; unset, the tokens stand alone.
- [ ] Other databases of the installation — optional: `CAPSA_HELIX_DATABASES` names each, `name=address` apart by commas (a name is `a-z`, `0-9`, `-` and `_`, never `home`; an address is `http(s)://host[:port]`) — the server `CAPSA_HELIX_URL` names is the home, with the tokens and the users. A database behind an authenticating proxy takes a key of its own, `CAPSA_HELIX_API_KEY_<NAME>` — the name in upper case, `-` as `_`. Nothing is stored in or read from one yet; `capsa config check` asks each of them and builds their indexes.

## 2. Install — `capsa init`

The flags, one a line:

- `--docker` — Compose starts capsa and a HelixDB server from the embedded compose files (the default when
  `docker` is on the PATH and its daemon answers). `--data-dir DIR`: the server's data on an existing directory of the user's, on an encrypted disk by choice.
- `--helix URL` — a server that already exists: nothing is started, and a systemd user unit is written (not enabled).
- `--home DIR`, `--http-port N`, `--helix-port N` — the home (default `~/.config/capsa`), and the two ports, 8116 and 6969 on `127.0.0.1`.
- `--local-embeddings` — also start the local embeddings model (a 5 GB image is pulled).
- `--login NAME` — the console's login, the OS user's name by default; `--password-stdin` reads the
  password from the first line of the input, without it a terminal asks twice.
- `--bundle DIR --slug SLUG` — import this OKF bundle too (`--exclude` and the gate: step 4).
- `--client NAME [--transport stdio] --apply` — the agent token's entry for a client, added by the
  client's own command (step 5).
- `--yes` — a rerun over a home that holds an env file: the old one is a backup, and the login and
  the tokens that exist are kept.

- [ ] With Docker: `capsa init --docker`
- [ ] A server that exists: `capsa init --helix http://127.0.0.1:6969`
- [ ] No container runtime and no server: capsa cannot start a server there. The engine's own way is Docker
  Compose (docs.helix-db.com). Run one where Docker is, then the box above. With a runtime but no Compose the server can be
  native: the image's binary, taken out once (Linux amd64 and arm64) — it listens on every interface by default and has no
  authentication of its own, so the line binds loopback; it runs in the foreground, and a service unit keeps it running — ask first.

  ```bash
  cid=$(docker create ghcr.io/helixdb/helixdb:v0.0.21)
  mkdir -p ~/.local/bin ~/.local/share/helix
  docker cp "$cid":/bin/helix-server ~/.local/bin/helix-server && docker rm "$cid"
  HELIX_HTTP_ADDR=127.0.0.1:6969 HELIX_GRPC_ADDR=127.0.0.1:8081 HELIX_DATA_DIR="$HOME/.local/share/helix" HELIX_WAL_FLUSH_INTERVAL_MS=5 HELIX_TELEMETRY_LEVEL=off DO_NOT_TRACK=1 ~/.local/bin/helix-server
  ```

- [ ] The document on stdout names the home, `env_file`, `server.url`, `server.console_url` and
  `tokens` — `admin` and `agent`, shown once: to the user's password manager now, never to a file
  others read. `stopped: <step>` names where a run that exited 1 stopped: the same command with `--yes` takes it
  on — every option repeated (`--helix`, `--bundle`, the rest); an entry made and lost is made again in step 5.

## 3. Verify

- [ ] `export ENV_FILE=<env_file of the document>` (the default home's is `~/.config/capsa/.env`) — every later
  capsa command on this host reads it; the steps below leave it out.
- [ ] With `--helix` capsa itself is not started: Linux with systemd, `systemctl --user link <server.unit> &&
  systemctl --user enable --now capsa`; elsewhere run it in the foreground, `capsa serve`, or ask before a service.
- [ ] `capsa doctor` — `"ready": true` (a `"status": "warn"` row leaves it true: read its `fix`); `capsa ready` — `ok`.
- [ ] The console: `server.console_url` of the document (`/admin/`) opens the login in a browser on the host
  alone — it answers a loopback peer under a loopback name in `Host` (`localhost`, `127.0.0.1`, `::1`) and no other.
- [ ] The agent's first call, with the `agent` token in `CAPSA_TOKEN`, at that address's host and port (8116 unless `--http-port` named another):

  ```bash
  curl -s http://127.0.0.1:8116/mcp -H "Authorization: Bearer $CAPSA_TOKEN" \
    -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
  ```

  A `read,write` token sees fifteen tools on by default — `CAPSA_TOOLS` narrows the installation's
  groups, `token create --tools` a token's own.

## 4. Bring the knowledge in

A bundle is a directory of markdown: each concept carries YAML frontmatter with a `type:`, and links to other concepts by path; plain markdown becomes concepts with `--wrap`. Ask the user first: one bundle for all their memory, or work apart from personal? [How many bundles](../../README.md#how-many-bundles) says what each costs.

- [ ] `capsa lint --dir ~/notes/kb` — 54 rules against OKF v0.3; an error means not conformant, a warning does not block the import.
- [ ] `capsa import --dir ~/notes/kb --slug kb` — the import refuses the directory while a line looks like a secret (exit 1, `path:line (the kind)`, never the value): the line goes out of the bundle, or the file stays out — `capsa import --dir ~/notes/kb --slug kb -e secrets.md` (`--exclude`, repeatable: a name at any depth, a folder with its tree); `--allow-secrets` stores it as written — only when the bundle's owner says so.
- [ ] `capsa stats` — `pending_chunks` and `near_waiting` reach 0 once an endpoint embeds the chunks; `capsa index` does
  both now (exit 1 while no endpoint is set). `export -v` moves a bundle with its vectors when both ends rank the same identity. A bundle's manifest (`x-capsa-links`, `x-capsa-write` in the frontmatter of its root `index.md`) travels with the files: an import keeps it, an export writes it back. A field `x-capsa-links` maps is an edge of that kind: `about: ./x.md` under `about: about` is an `about` edge to `x`, made at the import. `CAPSA-W009` names a value that is no concept of the bundle. `x-capsa-write: read_only` in that manifest makes the bundle read-only for every token: only `capsa import` writes it.
- [ ] The import's document says `lint: {errors, warnings, top_rules}` — the five rules most of its
  findings come from; `capsa lint --dir` prints them all, `capsa lint --rules` their meaning.

## 5. Connect a client

- [ ] `capsa token create --name <client>-<user> --scopes read,write --client opencode --apply` — also `claude-code` and `codex`; `--transport stdio` is the local form (`capsa mcp` as a process; `claude-desktop` takes it alone).
  The entry names `CAPSA_TOKEN` where the token goes: set it in the client's environment, as the answer's `applied.env` says.
  `applied: null` — the client is not on `PATH` or could not start: add the answer's `client_config` by hand.
- [ ] Give the agent three skills with this one: [capsa-resume](../capsa-resume/SKILL.md) at the start of a session, [capsa-checkpoint](../capsa-checkpoint/SKILL.md) before its context ends, [capsa-curate](../capsa-curate/SKILL.md) when a bundle needs tidying; a host's hook runs `capsa hook session-start` by itself ([docs/hooks.md](../../docs/hooks.md)).
- [ ] The client lists the tools and a search answers. `--bundles kb` limits a token to those bundles (import them first, step 4); a `read,write` token writes concepts and tasks, `read` alone does not. capsa is the store: a concept, a task and a task's note go into it with its tools, never a file to import later — `capsa import` is a way in once and `capsa export` a way out. The answer of step 4 sets the tokens: one bundle, and no token names `--bundles`; work apart from personal, and each agent's token names its own bundle with `--bundles`.

## 6. Keep it safe

| Run | Right when | When it is not |
|---|---|---|
| `docker compose ps`, then `ss -ltn \| grep -E ':(8116\|6969) '` | `127.0.0.1:8116->8116/tcp` and `127.0.0.1:6969->8080/tcp`; on `ss`, `127.0.0.1` as the local address of each | A local address of `[::]`, a star, or any but `127.0.0.1` is a port other machines reach: the server stops and binds loopback (`HELIX_HTTP_ADDR=127.0.0.1:6969`), or goes behind the proxy that checks the bearer; capsa goes behind TLS — [docs/hardening.md](../../docs/hardening.md). |
| `capsa token create --name <client>-<user> --scopes read,write --client <client> --apply` | A `read,write` token for the client, `--bundles <slug>` for one knowledge base, the `admin` token for administration alone | A token with more than it needs: `capsa token revoke --name <name>`, then create it again with the least scopes. |
| `capsa user list` | The console's login is there | `capsa user add --login NAME`. |
| `capsa doctor`: its `storage` row | No `warn`: the server keeps its data on a volume | All is lost at the server's stop: give it `HELIX_DATA_DIR`, and back it up under a key ([the guide](../../docs/hardening.md)). |
| `capsa doctor`, then `capsa ready` | `"ready": true`, no `warn` row; `ok` | Read the row's `fix`; [docs/troubleshooting.md](../../docs/troubleshooting.md) has the rest. |

## 7. Hand over

- [ ] A short report: what was installed and where; the server's and the console's address; where the tokens are stored (not their values); what protects the content — loopback, the server's data directory, encrypted backups; which embeddings option is active and who sees the text; what was imported; and the one command to check it is alive: `capsa ready`.
- [ ] A second machine on the same server: `capsa config export --out FILE` here (the server's address and the keys: mode `0600`, never into a repository). There the file's `CAPSA_HELIX_URL` is a loopback address: make it reachable — a tunnel (`ssh -L 6969:127.0.0.1:6969`) or an authenticating proxy, never a published port — and edit it; then `ENV_FILE=FILE capsa config check`, and `ENV_FILE=FILE capsa token create --client <name>` with `--url` of a reachable address, or `--transport stdio` (the `capsa mcp` process there).

## 8. When something fails

Each in one line; the cause and the rest of the fix are in [docs/troubleshooting.md](../../docs/troubleshooting.md).

| What you see | What to do |
|---|---|
| `404` from `/admin/` | The console answers a loopback peer under a loopback name in `Host` alone: open `server.console_url` on the host itself, through a tunnel to it, or a proxy on the same host that sends a loopback `Host` — one that passes the browser's name on gets 404. |
| `401` from `/mcp` | `Authorization: Bearer <token>` exactly; a revoked or unknown token: `capsa token create` again. |
| Search finds nothing, `"mode": "fts"` | No embeddings endpoint, or chunks still pending: `capsa stats` shows `pending`; set the endpoint in the env file, restart, `capsa index`. |
| The import's gate: `the directory holds what looks like a secret` | Move the line out of the bundle or `-e FILE`; `--allow-secrets` only when the owner says so. |
| `"claimed_left": N`, `"conflicts": N` or `"kept_native": N` in the import's document | A claimed task is its holder's to write, and an import stores nothing over what capsa changed since its last import; `--prune` takes back only what an import gave. Bring a file to what capsa holds, or import with `--yes`. |
| `address already in use` | 8116 is taken: `capsa init --http-port <port>`, or `CAPSA_HTTP_PORT` in the env file. |
| `capsa ready` is not `ok`, doctor's `server` says `failed` | The server is down, still loading, or the address is wrong: read the reason after the colon, then `capsa doctor` again. |
| `capsa token create --transport stdio` exits 2: no env file in use | `capsa config export --out FILE`, then the command again with `ENV_FILE=FILE`. |
| `429` from the login | Four failures inside a minute: wait a minute (`Retry-After: 60`) and sign in again. |
| `unknown tool` from a client | The client's list of tools is out of date — the server was upgraded or `CAPSA_TOOLS` edited: `tools/list` again. |

## Rules for the agent

- Never write a token, a provider's key, a proxy's key or a server address that carries a password into a repository, a commit message or a log you share — or into any file others can read.
- Never set or ask for a content key: capsa has none.
- Never publish the server's port: a HelixDB server has no authentication of its own — loopback or a private network, an authenticating proxy where it must leave the host.
- Default to loopback and to least privilege: a `read,write` token for the client, the `admin` token for administration alone, `--bundles` when the user names one knowledge base.
- Verify each box's output before the next; when a command fails, show the user its exact message and the row that holds it, not a guess.
