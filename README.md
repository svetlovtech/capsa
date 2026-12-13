# ![capsa — project memory for your AI assistant](docs/media/capsa-cover.png)

Start a new chat and pick up where you left off. Ask your assistant to save a project decision in capsa. Tomorrow, even a different assistant connected to the project can find that decision and show you the note it came from.

New here? [QUICKSTART.md](QUICKSTART.md): ten minutes from the install to the first answer.

> **Which cover did we choose for the hiking guide?**
>
> The green cover with the mountain photograph. The title goes in white above the ridgeline. [Open the saved decision](site/example/guide-cover.md).

**[Get capsa](#get-capsa)** · [Try the example in your browser](https://svetlovtech.github.io/capsa/)

## What capsa is

**capsa** is a personal memory and knowledge base for AI agents, over one PostgreSQL database you run yourself: nothing is hosted but the database. It is for one person or a small team and their agents, not a service for many. An agent searches it by meaning and by words, reads a concept whole, writes it under a version check and stores what it learns while the session lives. All of it goes over the Model Context Protocol: Streamable HTTP at `/mcp`, or stdio through `capsa mcp`. The components are drawn in [docs/design.md](docs/design.md#the-components).

The terms are in [the glossary](docs/glossary.md).

[![CI](https://github.com/svetlovtech/capsa/actions/workflows/ci.yml/badge.svg)](https://github.com/svetlovtech/capsa/actions/workflows/ci.yml) [![Release](https://img.shields.io/github/v/release/svetlovtech/capsa)](https://github.com/svetlovtech/capsa/releases) [![License](https://img.shields.io/github/license/svetlovtech/capsa)](LICENSE) [![Go](https://img.shields.io/github/go-mod/go-version/svetlovtech/capsa)](https://go.dev/) [![Go Reference](https://pkg.go.dev/badge/github.com/svetlovtech/capsa.svg)](https://pkg.go.dev/github.com/svetlovtech/capsa) [![Codecov](https://codecov.io/gh/svetlovtech/capsa/graph/badge.svg)](https://codecov.io/gh/svetlovtech/capsa)

[![ghcr.io/svetlovtech/capsa-server:edge](https://img.shields.io/badge/ghcr.io-svetlovtech%2Fcapsa-server%3Aedge-333333?logo=docker&labelColor=555)](https://github.com/svetlovtech/capsa/pkgs/container/capsa-server) [![MCP 2026-07-28](https://img.shields.io/badge/MCP-2026--07--28-333333)](https://modelcontextprotocol.io/specification/2026-07-28/) [![PRs welcome](https://img.shields.io/badge/PRs-welcome-00675a)](CONTRIBUTING.md)

## Why capsa

Four things a reader can check:

- **Files.** A knowledge base is a directory of [OKF](https://okf.md) Markdown: typed concepts with YAML frontmatter and links. `capsa import` takes the directory in, and `capsa export` gives the same files back, byte for byte. Each concept's file comes back as it was stored; `index.md` is made again from the bundle's record, without the prose an imported one may have had, and `log.md` is not written. **capsa is the store**: an agent writes a concept, a task and a task's note into it with its tools, and never a file to import later; `capsa import` is a way in once and `capsa export` a way out.
- **No model in retrieval.** A search costs one embeddings call and a sort. A raw note becomes a concept by the agent's own work and its own tokens. No model stands between a note and its store; capsa records the decision.
- **One binary, one database.** OKF Markdown bundles live in one PostgreSQL database — the concepts, the vectors and the words in it, where others run one store for each. `docker compose up -d` runs both, `capsa init` or the setup skill installs them, and one token connects an agent.
- **Discipline.** Typed concepts and a linter of 56 rules. An audit feed lists every write (`memory_changes`), and no answer is larger than its budget (`CAPSA_MCP_MAX_RESULT_BYTES`).


An agent's first steps are in the skills under [`skills/`](skills/). `capsa-setup` installs capsa. `capsa-resume` says where the work stood at the start of a session; `capsa-checkpoint` writes where it stands into the bundle while the session lives; [`capsa-curate`](skills/capsa-curate/SKILL.md) tidies a bundle, its plan first and a write after the user's yes.

To have an agent install capsa, give it [llms-install.md](llms-install.md): one page, from the install to the first search. A web chat that fetches the repository starts at [llms.txt](llms.txt): what capsa is, and what it is not.

capsa decides nothing for an agent, forgets nothing by itself (`stale_after` is the author's to write) and keeps no user profile. It takes text by choice: Markdown goes in. A PDF, an image or a binary is read by the agent with its own tools, and the agent stores what it learned. What is measured is retrieval ([the benchmark](docs/benchmark.md)), not how well a conversation is answered.

A PDF, a scan or an image is not an exception to wait for. Text extraction differs too much from one production to the next — a scanned invoice, a slide deck and a photographed whiteboard are each their own problem, and a team picks the engine that solves its own — for one built into capsa to serve many: it would make capsa heavier and retrieval no better. So the reading stays outside, and the doors are open. A tool of yours — an OCR engine, a PDF-to-Markdown converter, a pipeline of both — writes Markdown, and capsa takes it as it takes any concept. A file with OKF frontmatter goes in as it is; a plain one gets its frontmatter from an import with `--wrap` (the route's `wrap`). A directory goes in at once with `capsa import --dir` or `POST /api/v1/bundles/{slug}/import`; one file with `memory_store` over MCP or `PUT /api/v1/bundles/{slug}/concepts/{path}`. The file itself is not stored: keep it where it is and name its place in the concept.

capsa beside mem0, Zep and Basic Memory — each as its own documents state it, every fact with its link and the day it was read — is in [docs/compare.md](docs/compare.md).

## Get capsa

You can give the [setup guide](skills/capsa-setup/SKILL.md) to a coding assistant that has terminal access to your computer. To set it up yourself, you need Docker Compose and a binary of a release ([Get it](#get-it)). These three commands install it, write a small example bundle — three fictional concepts — and start capsa and its database with that bundle imported:

```bash
curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh
capsa example --dir ~/kb
capsa init --docker --bundle ~/kb --slug kb --client opencode --apply
```

`capsa init` makes the console's login and two tokens (`admin` and `agent`, shown once), imports the directory and hands the agent's token to the client — `opencode` above; [the other clients](#connect-an-mcp-client) take the same flags. Word search works immediately; an [embeddings endpoint](#embeddings) adds search by meaning. OpenCode reads the token from its environment: set `CAPSA_TOKEN` to the agent's token before you ask. Ask your assistant something the example holds. To save a new decision, ask it to store it. Notes live as Markdown files in your own database.

From the sources the way is a clone: the same two services, and the [weekend field guide](site/example/), a larger example bundle. The compose file reads the database's password, `CAPSA_DATABASE_PASSWORD`, from the shell's environment or the clone's `.env` and refuses to start without it.

```bash
git clone https://github.com/svetlovtech/capsa.git
cd capsa
docker compose up -d --wait        # the published image; nothing is built
docker compose cp site/example/. capsa:/tmp/guide
docker compose exec capsa /capsa import --dir /tmp/guide --slug guide
docker compose exec capsa /capsa token create --name guide-agent --scopes read,write --bundles guide --client claude-code
```

Then run the `claude mcp add` command printed in `client_config.command` and ask your assistant something the guide holds.

| To explore | Start here |
| --- | --- |
| What an agent can find | [How search works](#how-a-search-answers), [the benchmark](docs/benchmark.md) |
| What an agent can change | [MCP tool reference](docs/mcp.md), [tasks](docs/tasks.md) |
| What you run | [Install options](#get-it), [configuration](#configuration), [the security model](SECURITY.md) |

## Get it

**`capsa init`** makes a working capsa from nothing, and a person at a terminal is asked the way (what it asks, below). The clients found on this machine — `claude`, `opencode`, `codex` — are offered by name: on a yes the entry of each chosen one is written by the client's own command — for Claude Code its token goes into the `env` of its settings, a file mode 0600, so nothing is left to set — and Claude Code's plugin is asked after. The end says what was made, where the home lies and the sentence to say to the agent; the binary comes from a row below, and the flags are for an agent.

The current release is on [`releases/latest`](https://github.com/svetlovtech/capsa/releases/latest). To pin one, name its tag where a command takes `@latest`, `:latest` or the install script, which reads the page itself. From one release to the next the binary or the image is replaced and nothing else: a missing index is built at every start. [docs/releases.md](docs/releases.md) says what a release contains; [the changelog](CHANGELOG.md) says what changed.

| Way | Command | What you get |
| --- | --- | --- |
| One command | `capsa init` — from a binary of the rows below | The home `~/.config/capsa` (`--home` names another) with its env file, the console's login and two tokens, `admin` and `agent` (shown once). `--docker` starts the compose file's two services and waits for them; without it a systemd user unit is written where systemd answers (Linux alone), and `--database URL` prepares an existing PostgreSQL instance — the superuser's address, given once, and the same command run again when it names a restart. `--bundle DIR --slug SLUG` imports a directory; `--client NAME` hands the agent token to a client, and `--apply` runs its command. One JSON document on stdout; stderr names the next command. |
| Docker Compose | `curl -fsSL -o compose.yaml https://raw.githubusercontent.com/svetlovtech/capsa/main/docker-compose.yml && docker compose up -d` | PostgreSQL 17 with pgvector and pg_textsearch (the repository's image `ghcr.io/svetlovtech/capsa-pg`, for linux/amd64 and linux/arm64, pinned by its digest, the data on a named volume) and capsa on `http://127.0.0.1:8116`, its database on `127.0.0.1:5432` (`CAPSA_DATABASE_PORT` names another), from the published image `ghcr.io/svetlovtech/capsa-server:latest`. The names the two images had first, `capsa` and `capsa-db`, are their aliases. The compose file reads the database's password, `CAPSA_DATABASE_PASSWORD`, from the shell's environment or the `.env` beside it, and refuses to start without it. `CAPSA_HTTP_PORT` names another port, `CAPSA_IMAGE_TAG` another tag, and the settings reach capsa from a `.env` next to the compose file. The CLI is the image's own: `docker compose exec capsa /capsa <command>`, or `docker compose cp capsa:/capsa ./capsa` with `CAPSA_DATABASE_URL` naming the compose file's database. |
| The same, with a local embeddings model | `COMPOSE_PROFILES=local-embeddings docker compose up -d` | The password as in the row above. One service more: Text Embeddings Inference (Apache-2.0, `cpu-1.10.1`) serving `BAAI/bge-m3` (MIT) on the CPU — no key, and no text leaves the machine while every endpoint capsa is given is local. The model is 1024 wide: capsa refuses to start on a database that holds vectors of another width. With an endpoint of your own, name `CAPSA_EMBEDDINGS_MODEL` and `CAPSA_EMBEDDINGS_DIM` too: unset, they take the profile's. Name the profile through `COMPOSE_PROFILES`, not `--profile`, which does not reach the settings that point capsa at it. The model holds 4.1 GB of memory; the first start pulls 240 MB and downloads the model, 2.3 GB, kept on a volume. On a 4-vCPU host with 7.7 GB (2026-12-06) the import of an 898-concept corpus took 2 h 12 min on the CPU, against 4.5 min hosted. |
| `go install` | `go install github.com/svetlovtech/capsa/cmd/capsa@latest` (Go 1.27; `@vX.Y.Z` for the release you read this at) | The binary in `$(go env GOPATH)/bin`; `capsa version` prints the release's number for `@vX.Y.Z`. It needs one PostgreSQL database, named by `CAPSA_DATABASE_URL`; `capsa init --database` prepares an existing instance. |
| Linux package | `sudo apt install ./capsa_<version>_linux_amd64.deb` — the `.rpm` and the `.apk` likewise, from the release | `/usr/bin/capsa`, the README and `THIRD-PARTY.md` under `/usr/share/doc/capsa`. amd64 and arm64. |
| Linux, macOS (script) | `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh \| sh` | The archive of the latest release, which the script reads from `releases/latest` itself, checked against `checksums.txt`, installed to `/usr/local/bin` or `~/.local/bin` (`--prefix DIR`, `--version vX.Y.Z`). |
| Windows, macOS | `scoop bucket add capsa https://github.com/svetlovtech/capsa && scoop install capsa/capsa`; `brew install --cask https://raw.githubusercontent.com/svetlovtech/capsa/main/Casks/capsa.rb` | The Scoop manifest and the Homebrew cask are written back to this repository by the release. The binary is a client of a server, which runs on Linux: `capsa mcp` with `CAPSA_SERVER_URL` and `CAPSA_TOKEN` carries stdio to it ([MCP](#mcp-tools)). |
| Container image | `docker run -d --name capsa -p 127.0.0.1:8116:8116 -e CAPSA_DATABASE_URL=postgres://… ghcr.io/svetlovtech/capsa-server:latest` and `docker exec capsa /capsa doctor`, against a database of your own | The distroless image: `:latest`, the tag of its minor series, and `edge` from a push to `main`. `ghcr.io/svetlovtech/capsa` is its alias, until a release says it is gone. Its CLI is `docker exec capsa /capsa <command>`, and the embeddings settings go in as `-e`. The compose file is the way that starts the database too. |
| All in one | `docker run -d --name capsa -p 127.0.0.1:8116:8116 -e POSTGRES_PASSWORD=<a password> -e CAPSA_ADMIN_PASSWORD=<a password> -v capsa-data:/var/lib/postgresql/data --stop-timeout 60 ghcr.io/svetlovtech/capsa-standalone:latest` | PostgreSQL 17 with pgvector and pg_textsearch and capsa in one container, `ghcr.io/svetlovtech/capsa-standalone` for linux/amd64 and linux/arm64 — the shortest road to a running capsa, for a laptop, a demonstration and a branch's tests; a server that matters stays on the compose file. `POSTGRES_PASSWORD` is required (the database's superuser); `POSTGRES_USER` is `postgres` and `POSTGRES_DB` is `capsa` unless named. The cluster is on the volume, made with the two extensions on the first start; the server answers on `8116` of the container, the port yours to publish, at the database's address built from the three variables; every other `CAPSA_*` setting goes in as `-e`, and `CAPSA_ADMIN_PASSWORD` makes the console's administrator. The CLI is the entrypoint's: `docker exec capsa /usr/local/bin/standalone-entrypoint.sh …`. `docker stop` ends the server and then PostgreSQL cleanly; `--stop-timeout 60` is the time the two are given: the server is bounded at fifteen seconds, PostgreSQL at thirty. The console answers a loopback peer alone: `--network host` with `-e CAPSA_HTTP_ADDR=127.0.0.1:8116` (`PGPORT` when the host has a PostgreSQL on `5432`), or a reverse proxy ([docs/postgresql.md](docs/postgresql.md) §1). |

The console answers a loopback peer under a loopback name in `Host` alone, so behind a compose file's published port `/admin/` is 404. The second file puts capsa on the host's network. Put `curl -fsSL -o docker-compose.host.yml https://raw.githubusercontent.com/svetlovtech/capsa/main/docker-compose.host.yml` beside the first, then run `docker compose -f compose.yaml -f docker-compose.host.yml up -d`. Nothing is published: capsa answers on `127.0.0.1:8116` of the host alone.

The database is PostgreSQL 17 with pgvector and pg_textsearch, both extensions under the PostgreSQL Licence, like the database itself — why the word search is pg_textsearch's and not ParadeDB's `pg_search` is in [docs/design.md](docs/design.md), §7. [docs/postgresql.md](docs/postgresql.md) is the store's contract. The compose file starts one from the repository's image, and an existing instance is prepared by `capsa init`. Its server preloads `pg_stat_statements` and `auto_explain` too — where the time goes: `pg_stat_statements` is on, and `auto_explain` is loaded and off ([docs/postgresql.md](docs/postgresql.md) §1); `capsa init` adds neither to an existing instance: an administrator sets them there by hand. The connection string goes in `CAPSA_DATABASE_URL`, and the database's port is on loopback alone: whoever holds the role's connection string reads the store, and [docs/hardening.md](docs/hardening.md) says what to add. capsa links its database driver pgx (MIT, [docs/licenses/README.md](docs/licenses/README.md)) and neither links nor ships the server.

From a binary, `capsa init` does the setup in one command ([the CLI reference](#cli-reference)). A person at a terminal runs `capsa init` alone and is asked the way: the database, each port when the one named is taken (capsa's own, and the database's where Compose is the way), a home that already holds an env file, and then the embeddings — a hosted provider, the local model through Docker, an OpenAI-compatible server that already runs on this machine, or none for now — and whether to add a reranker; last, which of the clients found on this machine (`claude`, `opencode`, `codex`) should reach capsa — the entry of a chosen one is the bridge's, `capsa mcp` to this machine's server, written by the client's own command on a yes and printed otherwise; where no client is chosen, the document carries the entry of the `agent` token for the client found first on this machine, to add by hand. Claude Code's token is put into the `env` of its settings file (`~/.claude/settings.json`, mode 0600: plain text, the owner's alone), so its entry leaves nothing to set; OpenCode's `CAPSA_TOKEN` is left to set once. A provider chosen is tried once before it is kept, and a key typed goes to the env file alone. A saved `CAPSA_EMBEDDINGS_INPUT_TYPE` the service refuses is asked on or off and replaced by the answer; one exported in the shell stops the setup with nothing written, and without a terminal the run stops the same way (exit 2). An agent passes the flags; the block below is for it:

```bash
# the env file, a server on 127.0.0.1:8116, the console's login, two tokens (shown once), an import, the client's entry
capsa init --docker --bundle <an OKF directory> --slug kb --client opencode --apply
# that it works: reached, ready, its indexes built (the default home's env file is read with no ENV_FILE)
capsa doctor
```

The same by hand, each step a command:

```bash
# one PostgreSQL 17 database with pgvector and pg_textsearch: the compose file starts one,
# and an existing instance takes `capsa init --database <the superuser's address, given once>`
export CAPSA_DATABASE_URL=postgres://…/capsa                   # the role's connection string
capsa doctor                                                  # reached, ready: the two extensions, the ledger
# an embeddings endpoint — what search by meaning runs on. Hosted: one model by default (pplx-embed-v2), no model to name
export CAPSA_EMBEDDINGS_BASE_URL=https://openrouter.ai/api/v1 CAPSA_EMBEDDINGS_API_KEY=sk-or-…   # every text of the bundle reaches that provider
#    or a local model — no key, and nothing leaves the host:
# export CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1 CAPSA_EMBEDDINGS_MODEL=bge-m3   # a local Ollama
# the server: /mcp, /api/admin, /admin/, /healthz, /readyz, /metrics (loopback alone)
capsa serve &
# a token for an agent (the secret is shown once), then some knowledge
capsa token create --name agent --scopes read,write
capsa import --dir testdata/smoke --slug smoke && capsa stats   # pending_chunks reaches 0
```

Chunks left pending wait for an embeddings endpoint (`capsa stats` counts them). Near edges come after the vectors: once a concept's chunks all carry the configured model's vectors, the worker makes its three nearest concepts of the bundle into edges, found by those vectors alone — no provider and no model is asked. `capsa index` makes them to their end, and `capsa stats` counts what waits as `near_waiting`. The setup as a checklist for an agent is [skills/capsa-setup/SKILL.md](skills/capsa-setup/SKILL.md); a command that fails is in [docs/troubleshooting.md](docs/troubleshooting.md), with its cause and its fix.

### Connect an MCP client

The URL is `http://127.0.0.1:8116/mcp`, the header `Authorization: Bearer sk-capsa-…`. Claude Code:

```bash
claude mcp add --transport http capsa http://127.0.0.1:8116/mcp --header "Authorization: Bearer sk-capsa-…"
```

`capsa token create --client NAME` prints the entry with the token in it — `opencode`, `claude-code`, `cursor`, `codex` and `claude-desktop` ([the CLI reference](#cli-reference)). Claude Desktop adds a remote server as a connector in its settings, so for it the command prints the local form below. `--apply` runs the client's own command instead — `opencode`, `claude-code`, `codex` — with a reference to `CAPSA_TOKEN` where the token goes. The token is in neither the command line nor the file: set it in the client's environment first. The answer's `applied` says what ran; a client that is not on `PATH` runs nothing. The entry is printed in every case, to be added by hand.

Cursor, Windsurf, Cline: a JSON entry under `mcpServers`:

```json
{
  "mcpServers": {
    "capsa": {
      "type": "http",
      "url": "http://127.0.0.1:8116/mcp",
      "headers": { "Authorization": "Bearer sk-capsa-…" }
    }
  }
}
```

OpenCode keeps its servers under `mcp.servers`:

```json
{
  "mcp": {
    "servers": {
      "capsa": {
        "type": "remote",
        "url": "http://127.0.0.1:8116/mcp",
        "oauth": false,
        "headers": { "Authorization": "Bearer {env:CAPSA_TOKEN}" }
      }
    }
  }
}
```

`oauth: false` because capsa takes a static bearer token, not an OAuth flow; `{env:CAPSA_TOKEN}` because OpenCode does not expand `$CAPSA_TOKEN`. Then, in the agent's words: *search the memory before you guess.* The tools answer JSON.

A client can also run a process of capsa: `capsa mcp` is the bridge — the stdio binding on the client's streams, carried to the `/mcp` of the server `CAPSA_SERVER_URL` names, every call as the one token in `CAPSA_TOKEN` and with `CAPSA_SESSION`, `CAPSA_HARNESS` and `CAPSA_MACHINE` of its environment as the headers of who is working. The command opens no database: where the database is, the server runs ([docs/mcp.md](docs/mcp.md) §7). `capsa init` writes the entry for a client it finds, and `capsa token create --client <name> --transport stdio` prints it; by hand, OpenCode's local form:

```json
{
  "mcp": {
    "servers": {
      "capsa": {
        "type": "local",
        "command": ["/usr/local/bin/capsa", "mcp"],
        "environment": { "CAPSA_SERVER_URL": "http://127.0.0.1:8116", "CAPSA_TOKEN": "{env:CAPSA_TOKEN}", "CAPSA_DATABASE_URL": "" }
      }
    }
  }
}
```

The token is in the process's environment, so every process that client spawns can read it. Give a stdio server the least token that suffices. `{env:CAPSA_TOKEN}` keeps it out of the file: the client expands it there. That entry is the one the MCP Registry publishes ([`server.json`](server.json)).

`capsa import` and `capsa export` walk the same way, and read the door as the bridge does: the process's environment comes before any file, the first source that names a server decides, and the token is read from where the server is. With a server named they carry a bundle through the server's `/api/v1` — the same flags, the same document, a token of `read,write` — and a database that an env file names beside the environment's server is no second door. With no server named anywhere they open the database. Nothing else of capsa is needed on the machine that runs the client, and a client that reaches a URL needs nothing of it there. The address and the token belong together: the token is sent to that address, so give the bridge an `https` address — the loopback address of a tunnel is as good.

### Hooks

A host's hook puts the brief before the agent without being asked: `capsa hook session-start` prints where the work stood — the open and the held tasks of a bundle, the last changes, identifiers alone, and what the agents asked in the last seven days and did not find, with their words — and `capsa hook pre-compact` prints the line that names the checkpoint skill, or with `--summary` the instruction for a compaction summary.
Both fail open: without a token or a server they exit 0 and the session goes on. Claude Code installs the plugin with `claude plugin marketplace add svetlovtech/capsa` and `claude plugin install capsa@capsa`; Codex and OpenCode are configured as [docs/hooks.md](docs/hooks.md) says.

## How a search answers

One `memory_search`, and no model on the path. Absent `mode`, the search is the hybrid: both legs below run at once under the same filter, and a chunk's score is its reciprocal-rank share — `1 / (60 + rank)` summed over the legs that found it. `mode: "vector"` and `mode: "word"` ask one leg.

- **By words** (`mode: "word"`; the answer names it `fts`) is always on. The query is asked of a chunk's normalised words — lower case, `ё` → `е`, a Russian or an English word reduced to its stem, a word of another language left as it is but for an identifier's boundaries — `memoryList` is `memory list`, `bge3` is `bge 3` — on the BM25 index pg_textsearch keeps over every chunk: no prefix, and a word in another case or form is found. The setting is the database's: alike on every process that writes into it. A chunk written with the setting off is found by the word search of a process with it on after that process asks again — within thirty seconds, at its next search — and then through its text as it was written until the worker of `capsa serve` has made its normalised words; every process finds what it writes itself from the write. A base made before an identifier was cut, or before an English word was stemmed, is made again the same way, and is read through its text until then. A question in one language does not find an answer written in another. When the words find no chunk — in the hybrid, when neither leg does — the chunks nearest to the query by trigram similarity answer, at most twenty, and the answer says so in `fallback: "similar"`: a query one letter off a word, which found nothing before. On seventy-five queries of one word with one letter dropped or doubled (2026-12-12) sixty-nine got an answer where six did, and the right concept stood within five on 7.1 % — against 12.9 % for the same terms spelled right, which is what one word finds at best ([the benchmark](docs/benchmark.md)).
- **By meaning** (`mode: "vector"`) needs an embeddings endpoint. The query is embedded and searched over the chunks' vectors, and only a chunk whose vector the configured model made is ranked. Without an endpoint, or when it fails, the word search answers and the answer says why in `fallback_reason`.

A query longer than 8,192 characters is cut to its first 8,192, on `memory_search` and on both HTTP routes, and the answer names `query_runes` when it happened. Nothing longer than the bound reaches the embeddings endpoint; a query of nothing but space is refused (400 over HTTP).

The reranker is off by default. With `CAPSA_RERANK_BASE_URL` set, a cross-encoder re-orders the best chunk of each of the first twenty concepts in the answers of the modes it is on for: on for the word search, off for the vector search and the hybrid — `CAPSA_RERANK_WORDS` and `CAPSA_RERANK_VECTOR` decide, and the admin route's `rerank=on` or `rerank=off` chooses for one search ([reranking](#reranking-optional)). When it fails, the search's own order stands. Over the vectors alone, a term of the query found in a chunk adds to its score: 0.02 a term, 0.06 at most; a fused order takes no lexical pass. Every mode keeps one chunk of a concept among the first eight hits. A page of eight then holds eight distinct files whenever the answer has them. Alone, the word search finds 59 % of the same questions; every figure of the modes, with its day, is in [the benchmark](docs/benchmark.md).

The answer is JSON: `mode`, `hits`, `fallback_reason`, `fallback` and `low_confidence`, which is advisory. Each hit carries `bundle`, `path`, `type`, `title`, `description`, `status`, `trust_tier`, `stale`, `heading`, `text`, `score` and `version`. `fields` projects each hit: `["path", "score"]`, then `memory_get` the concepts wanted. `memory_get` answers a whole file, one section (`section`, by its heading) or the file of an earlier version (`version`). Every input and every answer is in [docs/mcp.md](docs/mcp.md). `path_prefix` keeps only the concepts under a path and `stale` only the stale ones (`only`) or only the rest (`exclude`), in every mode. `created_after` and `created_before` keep only the concepts first written between two times, each a stamp with its offset or a full date. `memory_grep` takes all four.

## A concept

A concept is a Markdown file with YAML frontmatter. Only `type` is required. This file imports as the concept `harbor-lighthouse` of its bundle:

```markdown
---
type: Service
title: Harbor Lighthouse
description: "The beacon service that keeps the registry of every deployed instance."
status: stable
tags: [harbor, beacon]
generated:
  by: process:deploy-bot
  at: 2026-11-01T10:00:00Z
---

# Harbor Lighthouse

Every deployed instance registers with the lighthouse once a minute.
See [the telemetry pipeline](telemetry-pipeline.md) for who reads the registry.
```

A directory of such files is a bundle:

```bash
capsa lint --dir ~/notes/kb                      # 56 rules against OKF v0.3; an error means not conformant
capsa import --dir ~/notes/kb --slug kb          # every .md with a type under the directory
capsa export --slug kb --dir /tmp/kb             # the same files back, plus a generated index.md
capsa export --slug kb --dir /tmp/kb -v -y       # the same, and the bundle's vectors beside the files
```
capsa watch --dir ~/notes/kb --slug kb           # the folder's Markdown into the store as the folder changes
```

An import of a directory that changed nothing writes no row in the change feed; a stored file, the bundle's own record or a link that became an edge makes the run a change.

`capsa watch --dir ~/notes/kb --slug kb` keeps a folder's Markdown in the store as the folder changes. It is a client where the folder is — over `CAPSA_SERVER_URL`, as the import is — and `capsa serve` grows no thread, no folder and no token of its own. At the start, and after each quiet spell of the folder's events, the folder goes in as one archive through the import's door and the door stores what differs; a walk comes at least every `--interval` (2 s), so a dropped event costs one interval. The state stands in capsa's home, in `watch/<slug>.json`, never in the folder. A file removed from the folder deprecates nothing without `--prune`; `--once` is one pass, the way of a cron; `--dry-run` reports and sends nothing. A server not reached is asked again, with a backoff to 60 s; a token the server refuses stops the watch, exit 1, and keeps the state. The bundle stands before the watch — the door makes none: a slug the store does not hold is refused (404), and the line names what to run. `--from obsidian` takes an Obsidian vault: it is converted where the folder is, as `capsa import --from obsidian` converts it where the database is, and a note the conversion cannot read is left out and its path said ([docs/obsidian.md](docs/obsidian.md)). The store comes back in the same pass: the change feed is read first, since the cursor the state keeps, and when it names the bundle one export since the cursor is unpacked a file at a time — a file whose bytes differ is written as an editor saves; a concept deleted in the store keeps its file, and with `--prune` takes it to `.trash/`, never erased; a file changed on both sides is a conflict: the store's version goes to `name.conflict.md` beside, saying whose change it was, and the folder's goes to the store — your file is as you left it. A file the import's door keeps — the import takes from an archive a file only over what the last import wrote, so a concept an agent changed since, and one the watch sent through the concept's door after a conflict, is kept — goes through the concept's door in the same pass, and the line says so. With no state file the first pass is a whole export, compared file by file — and so is a pass after the base moved into a database of its own (`capsa migrate-bases`): the export's door refuses every cursor below the move, and the watch asks the export whole. In the Obsidian way a note that stands is never written over, since no note comes back from the store as it was written: a concept the vault lacks is written, a file the watch itself wrote is written over when the store changes it, and a note the store changed is left and counted.

`-v` (`--vectors`) also writes `.capsa/vectors.jsonl.gz`: the vectors the configured embeddings model made, a concept a line, about 4.1 KiB a vector at the width 1024. The next `capsa import` of that directory stores a vector only when the same model, recipe and width are configured there. It takes one only where its hashes equal the bytes it stored; the rest stays pending. The document of either command says under `vectors` what was written or taken. The files are as without the flag, byte for byte, and the sidecar is a dot-path that the scan, the lint and the secret gate never read.

The HTTP API carries a bundle too, when the server is not on the machine the directory is: `POST /api/v1/bundles/{slug}/import` takes a tar archive in gzip and `GET /api/v1/bundles/{slug}/export` answers one — the same import, the same files byte for byte ([docs/api.md](docs/api.md)).

A bundle says what it is in the frontmatter of its root `index.md`, under capsa's prefix: `x-capsa-links` maps a frontmatter field to the kind of the edge it makes, and `x-capsa-write` is `read_only` or `writable`. `capsa import` keeps both in the bundle's settings and `capsa export` writes them into the `index.md` it makes, so a bundle carries its manifest through export and import. A bundle never imported with them maps nothing and is writable. The store says what the last import's file said: an import without the keys takes them away, and a value of the wrong shape (`CAPSA-W008`) stores nothing.

A field `x-capsa-links` maps is an edge, as a link is. With `x-capsa-links: { about: about, classes: instance_of }` in the root `index.md`, a concept whose frontmatter says `about: ./runbook.md` gets an `about` edge to the `runbook` concept. A concept that says `classes: [service, /how-to/roll-back.md]` gets an `instance_of` edge to each of the two. A value names a concept as a link does; a list names many. The import, a write and the relink pass make these edges, the map and `memory_get` answer them with their kinds, and `CAPSA-W009` names a value that is not a concept of the bundle.

`status` absent means `stable`. `draft` and `stable` are current knowledge and are searched; `deprecated` is kept for links and history. The trust tier comes from `verified` events: a `human:` verifier makes `human-reviewed`, anything else `machine-confirmed`, and adding or changing one takes the `admin` scope. Links between concepts become the bundle's link graph, which `memory_get` returns as neighbours. Unknown keys and types are kept as written, and a file without frontmatter comes in with `--wrap`. An Obsidian vault comes in with `--from obsidian`, converted once: a `[[wikilink]]` to a note of the vault becomes a link, a `#tag` of the body goes into the frontmatter and a note without a type is a `Document` — the vault is a way in, never a second format of storage. A bundle goes in as files and comes back out as the same files. An Obsidian vault works both ways: [docs/obsidian.md](docs/obsidian.md) is the one page.

### How many bundles

A bundle is a boundary. Who may read: a token with `--bundles` sees its bundles, and a console user of role `user` the bundles they are given ([the console behind a login](#the-console-behind-a-login)). What travels as a copy: `capsa export`, one bundle file for file. What connects: a link resolves inside its bundle, never across two.

Keep one person's memory in one bundle. Areas are folders, tags and types in it: `work/aurora` and `personal/travel` link.

Split only where an agent must not read the other part, as work from personal. The two have no link, and tasks each. Each agent's token names its bundle (`capsa token create --bundles work`); an unrestricted token searches both.

To join two (a second `index.md` fails the lint):

```bash
capsa export --slug personal --dir ~/joined
capsa export --slug work --dir ~/joined/work
rm ~/joined/work/index.md
capsa import --dir ~/joined --slug memory
capsa token create --name memory-agent --bundles memory
capsa token revoke --name work-agent       # each old token
```

### From Basic Memory

Export a Basic Memory project into a new directory outside the project, then import that directory into capsa. With both CLIs installed and capsa connected to its database, these commands bring in the project named `workshop`:

```sh
bm okf export ./workshop-okf --project workshop
capsa import --dir ./workshop-okf --slug workshop
```

capsa keeps the links in the Markdown and skips the files that are not Markdown, such as images and PDFs: keep the export for attachments. A note flagged by `OKF-W006` — a status of its own — is stored and left out of the default search. Open it by path with `memory_get`, or give it a current status (`draft` or `stable`) and import again. [testdata/okf-v0.2/](testdata/okf-v0.2/) is an example of the [exporter's format](https://docs.basicmemory.com/reference/cli-reference#okf-export-commands). The two programs exchange Markdown files and keep their own licences, [AGPL-3.0-or-later for Basic Memory](https://pypi.org/project/basic-memory/) and [Apache-2.0 for capsa](LICENSE).

## Tasks and where memory goes

A **task** is a concept of `type: Task`: its lifecycle is in the OKF `status` field and its dependencies in `x-capsa-depends-on`. Two agents that claim the same task get one winner. A lease (`CAPSA_TASK_LEASE_SECONDS`, 900 by default) is renewed by `task_claim`. When its holder stops, the task returns to `open`; while the lease is live, no write path changes the task but its holder's. A task is not current knowledge: `memory_search` and the default `memory_list` leave tasks out, and `task_list` shows them. [docs/tasks.md](docs/tasks.md) has the model.

**capsa is the store.** An agent writes a concept, a task and a task's note into it with its tools while the session lives, and never a file to import later; `capsa import` is a way in once and `capsa export` a way out. What has no place yet is a concept with `status: draft`, found from its write and tidied later. The procedure is the skill [skills/capsa-checkpoint/SKILL.md](skills/capsa-checkpoint/SKILL.md).

## MCP tools

Fifteen tools on by default — three groups (`CAPSA_TOOLS`) and `memory_whoami` — over Streamable HTTP at `/mcp` and over stdio (`capsa mcp`), protocol revision [2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/). A client that opens with the legacy `initialize` handshake is answered 2025-11-25: the SDK keeps it compatible, on the same URL ([docs/mcp.md](docs/mcp.md) §1). [docs/mcp.md](docs/mcp.md) is the contract: every input schema, every answer's shape and the byte budget. `memory_search` asks its search by `mode`: `hybrid`, the default, runs the vector and the word search at once and fuses them by reciprocal rank (k = 60); `vector` and `word` ask one leg.

| Group (`CAPSA_TOOLS`) | Tools | Scope |
| --- | --- | --- |
| `memory` — always on | `memory_search`, `memory_get`, `memory_list`, `memory_changes` | `read` |
| | `memory_store`, `memory_edit`, `memory_deprecate` | `write` |
| `tasks` | `task_list`, `task_create`, `task_claim`, `task_update`, `task_note` | `read`, `write` |
| `lint` | `okf_lint` (`write` for `fix: "apply"`), `memory_health` — a bundle's hygiene in counts, and with `review` the concepts to look at first, ranked by reason | `read` |
| `literal` — off by default | `memory_grep` | `read` |
| `core` — the short list for one agent (`CAPSA_TOOLS=core`, or a token's own: `token create --tools core`) | `memory_search`, `memory_get`, `memory_store`, `memory_edit` | `read`, `write` |
| in no group | `memory_whoami` | any valid token |

What a token sees in `tools/list` is the groups the configuration enables met with its scopes. With fifteen tools on by default and a sixteenth, `memory_grep`, opt-in, a `read` token sees 8 tools, `read` + `write` 15, every scope 15. A tool of a disabled group is unknown; a tool the scopes leave out answers with the scope it needs. No answer is larger than `CAPSA_MCP_MAX_RESULT_BYTES` (32 KiB by default). A file comes back as a window with `truncated`; a page is cut with a cursor.

`memory_store` is the tool for knowledge an agent must find later; at the end of a session it takes up to 16 concepts in one call (`items`), all or nothing — each under its own `expected_version`, and a refused item stores none. A new path's answer carries `near`, the concepts of the bundle nearest to the new one, so a writer updates instead of writing beside. `memory_get` with `near: true` adds `near`, a concept's three nearest of its bundle by their vectors, the nearest first; it answers `near_pending: true` until they are made. Every write carries its audit row or does not happen. A bundle whose manifest says `x-capsa-write: read_only` is written by `capsa import` alone: every tool that writes into it answers an error naming the policy and the way ([docs/mcp.md](docs/mcp.md) §6). Each takes `expected_version`: absent is no check, `0` creates only, `n` must be the stored version. `memory_changes` is the feed of that log: identifiers and versions only, since a cursor or a time; `path` narrows it to one concept. A client that wants each change as it is written opens an event stream over the same feed; [docs/mcp.md](docs/mcp.md) §6a says how. Paths are OKF concept ids — the bundle-relative file path without `.md` (`services/chat`).

A concept's **reads** are counts of use, kept for the agent that curates: how many times a search's answer showed it — by the vector or the word leg, and with its place — and how many times it was opened directly. `memory_get` answers them and `memory_list` sorts and filters by them: `sort` by `use`, `opened`, `shown` or `last_read`, and `unopened`, `unshown`. They rank nothing: no search reads them, and `use` is a key to sort by, never a verdict. The lists find the super-useful (asked for and opened again and again), the irrelevant (shown and never opened) and the stale (not read for long); what to do about each is the agent's call, and a rare read is a question, never a deletion ([`capsa-curate`](skills/capsa-curate/SKILL.md)).
## Quality and cost

[The benchmark](docs/benchmark.md#what-these-figures-are) holds each figure with its day and its conditions.

One private corpus, measured on PostgreSQL through the product — one `memory_search` a question with `limit: 50`, no embeddings endpoint, no reranker — on 2026-12-11 with `CAPSA_FTS_NORM=0` and on 2026-12-12 under the default: 75 questions over an OKF bundle of 898 concepts and 5,758 chunks. There are 70 answerable questions, each with one gold file, and 5 unanswerable. The corpus and the question set are not published: they reference private documents. The figures are the authors' own, and nobody outside has reproduced them. The method and every figure: [the benchmark](docs/benchmark.md). R@k: the gold file among the first k hits; MRR@10: the mean of the reciprocal ranks, to ten.

| Search | R@1 | R@3 | R@5 | R@10 | MRR@10 |
| --- | --- | --- | --- | --- | --- |
| By words with `CAPSA_FTS_NORM=0`: BM25 over a chunk's text as it was written | 25.7 % | 42.9 % | 52.9 % | 62.9 % | 0.375 |
| By words, the default: BM25 over the normalised words, an English word reduced to its stem | 30.0 % | 52.9 % | 60.0 % | 64.3 % | 0.427 |

No figure of the vector search or of the hybrid, the default, stands in the benchmark on this store yet: each is added when it is measured through the product.

capsa ships with one model, `pplx-embed-v2` at 1024 wide under recipe `v2`, and no reranker. An installation keeps the model, width and recipe it was built with (`CAPSA_EMBEDDINGS_MODEL`, `CAPSA_EMBEDDINGS_DIM`, `CAPSA_EMBEDDINGS_RECIPE`); to switch, change the setting and run `capsa index`.

By words a search asks no provider. By meaning it pays the query's embedding: with a local embeddings endpoint nothing is billed, with a hosted one the query's embedding is — and a repeated query reuses a cached vector.

What the two providers are asked is counted: every call to the embeddings endpoint and to the reranker leaves its calls, errors, texts and the tokens the provider's answer reported on a row a day, and `GET /api/admin/usage` answers them ([the admin API](#admin-page-and-admin-api)). capsa estimates no token and knows no price: the dollars are an estimate at the price the operator names (`CAPSA_EMBEDDINGS_USD_PER_MTOK`, `CAPSA_RERANK_USD_PER_MTOK`); unset, the tokens stand alone.

## Security

capsa is as safe as the one PostgreSQL database that holds it. The concepts with their chunks and vectors, the tokens' hashes and the two logs are the database's data. Whoever reaches the database as capsa's role reads all of it. The protection is the host's — the rules below, and the recipes in [docs/hardening.md](docs/hardening.md). [SECURITY.md](SECURITY.md) has the threat model, the exact property lists and how to report a vulnerability.

### The database's protection

Each of these is a setting of the database's or of its host's; [docker-compose.yml](docker-compose.yml) is the smallest example.

- **Loopback or a private network** for the database: the compose file publishes its port on loopback alone, and on a server of the operator's own `pg_hba.conf` asks the role's password. capsa's own `CAPSA_HTTP_ADDR` is loopback by default.
- **TLS where the database leaves the host**: `sslmode=verify-full` in `CAPSA_DATABASE_URL`, or `verify-ca` over a private CA. The connection carries the knowledge.
- **Durable storage** — the database's own. `capsa doctor` warns when its storage has fsync off: acknowledged writes may be lost at a crash or a power cut.
- **An encrypted volume** for the database's data — LUKS, or a provider's disk encryption — and **encrypted backups**. The first protects the drives when they are stolen; it does nothing while the file system is mounted.

The guide for an agent that installs is [docs/hardening.md](docs/hardening.md): what the compose file protects as it comes, the two limits — the database keeps its content behind its port, and capsa serves HTTP with no TLS of its own — and three ways to reach `/mcp` from another machine, with the recipes: an encrypted directory for the database's volume, and a backup and its restore — `capsa backup` and `capsa restore`, and `pg_dump` as the engine's own way.

### A copy of the data

A backup is one command, `capsa backup`: one file with every database the configuration names and every base's database the registry names, each read in one snapshot while capsa serves. It holds everything the databases hold — the concepts with their chunks and vectors, the tokens and the users with their hashes, and the two logs — and is written with mode `0600`: whoever reads the file reads the whole store, so keep it as the database's own disk is kept. `capsa restore` loads it into empty databases — a base's database the server lacks is made from the template first — and counts every table against the backup's manifest before it commits. `capsa export` carries the concepts alone; a token or a log line has no export. In the [compose file](docker-compose.yml) the data is the database's named volume. Keep the configuration beside the backup (`capsa config export`). After a restore, a vector made under another model, recipe or width stays pending until `capsa index` makes it again. The backup and the restore, command by command, are in [docs/hardening.md](docs/hardening.md).

### The model

| Who or what | What it sees or holds |
| --- | --- |
| The structure | Paths, types, tags, statuses, bundle titles and the link graph, readable to whoever reaches the database. |
| The vectors | A function of the text: embedding inversion reconstructs part of a chunk's text (the measured rates are in [SECURITY.md](SECURITY.md)). Treat a stored vector as the text it came from. |
| The capsa process | Holds the knowledge in memory: anyone who can run code as that user reads it and reaches the server as capsa. |
| The embeddings provider | Sees the text of every chunk and every query — the first endpoint and the fallback alike; the reranker, when on, sees the query and the best chunk of each of its candidates. `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` is a request to the providers, not a guarantee. A local endpoint keeps the text on your host. |
| A model | Is called by capsa nowhere — not in retrieval, not on a write. |
| A token | Is the access control: anyone with a valid one reads the knowledge. A token is `sk-capsa-` plus 32 random base64url characters (41 characters in all), shown once and stored as a hash; no default token exists, the first is made with the CLI. A token of the earlier `mem_` shape keeps authenticating. A token may carry a life (`--expires`, the admin API's `expires_at`): from its moment on it is refused as a revoked one is. |
| A scope | `read`, `write` or `admin`, with an optional bundle restriction that holds in every search mode and on every read and write: a foreign bundle answers as an unknown one on every read and on every write (`not found` over MCP, 404 on the HTTP API). The routes of the whole installation answer 403 to a bundle-restricted admin token. Under a restriction the vector scan's bound stands: the filter is behind the index in the plan, so when the tuples nearest the query belong to other bundles a token restricted to a small bundle answers short, or none — the bound counts the tuples the scan visits and is no recall bound under a restriction ([docs/postgresql.md](docs/postgresql.md)). |
| The console's session | A token's equal on the admin API alone: the `admin` scope, no bundle restriction, loopback alone. |
| The server | Speaks plain HTTP on loopback and has no TLS of its own, by choice: TLS is what the reverse proxy in front of capsa speaks, so expose it only behind one. JSON bodies are capped at 4 MiB; the rate limiting of the HTTP routes is the proxy's or the gateway's — capsa rate limits the console's login alone. |

## Configuration

Settings come from the environment with the `CAPSA_` prefix and from an env file, in this order: the one `ENV_FILE` names, else `.env` in the working directory — each, when it stands, wins over the environment —, else the default home's (`~/.config/capsa/.env`, which `capsa init` makes), over which the environment wins: a variable exported for one command does what it says. So no `ENV_FILE` is needed after `capsa init` made the default home; it is for a home made with `--home` elsewhere and for the file of another machine (`capsa config export`). `capsa config show` names the file that was read and its rule. Validation is at load: a wrong value is an error at start, not a silent fallback. The table is [`.env.example`](.env.example) with the reasoning; `capsa config show` prints every setting in effect, secrets masked.

| Variable | Default | Meaning |
| --- | --- | --- |
| `CAPSA_DATABASE_URL` | none (required unless `CAPSA_SERVER_URL` names a server) | The database: a PostgreSQL connection string in the URL form, `postgres://role:password@host:port/database` — the compose file's database is the local one. When the database is on another host, put `sslmode=verify-full` in the string or tunnel ([docs/hardening.md](docs/hardening.md)). Masked wherever capsa quotes it — the string carries the role's password. |
| `CAPSA_SERVER_URL` | *(empty)* | When set, this binary is a client of that server — `https://capsa.example.com`: a scheme, a host and a port at most; no path, no query, no user information. `capsa mcp` needs it: the command is its bridge, the stdio binding carried to the server's `/mcp` as the token in `CAPSA_TOKEN`; `capsa import` and `capsa export` walk through the server's `/api/v1` the same way, and open the database when no server is named. With both named, the three commands refuse. The three read the door alike: a server in the process's environment comes before any file, the token is read from where the server is, and a database that an env file names is then no second door. |
| `CAPSA_ADMIN_LOGIN` | `admin` | The login of the first administrator. With `CAPSA_ADMIN_PASSWORD` set, every start asserts the account against the settings — it exists, it is an enabled admin, and its password is the setting's — and no hand changes it while the settings name it: `capsa user add`, `user passwd`, `user role` and `user disable` refuse on that login, naming the setting, and `user enable` succeeds as a no-op. An unset password asserts nothing: `capsa user add` makes the first account, and every hand may change it. |
| `CAPSA_ADMIN_PASSWORD` | *(empty)* | The password of the first administrator, 8 to 1024 bytes; a secret like `CAPSA_EMBEDDINGS_API_KEY`: masked by `capsa config show`, a placeholder in a redacted `config export`, never in a log line ([SECURITY.md](SECURITY.md)). |
| `CAPSA_HTTP_ADDR` | `127.0.0.1:8116` | Where the server listens. Loopback by default: expose it deliberately, behind TLS. |
| `CAPSA_DATABASES` | *(empty)* | Other databases of the installation: `name=address`, apart by commas (`work=postgres://10.0.0.2/capsa,notes=postgres://notes.internal/capsa`), an address a connection string in the URL form. The database `CAPSA_DATABASE_URL` names is the home — it holds the installation. A name is 1 to 32 of `a-z`, `0-9`, `-` and `_`, never `home`. Unset or empty: no other database. `capsa config check` asks each of them after the home, and `config show` and `config export` carry the table. |
| `CAPSA_DATABASE_PER_BASE` | `off` | Whether a base made from now on lives in a database of its own in the same PostgreSQL instance. `off`: every base lives in the database `CAPSA_DATABASE_URL` names — the home, which holds the installation: the accounts, the tokens and the registry of bases. `on`: the home keeps the installation and the registry, a base's row in it names the base's database, capsa makes the base from the template database `capsa_template` — at the head of the migrations, made at the start when the role may — and drops the database when the base is deleted; the role needs `CREATEDB` ([docs/postgresql.md](docs/postgresql.md)). An installation that turns it on moves the bases it already has once, with `capsa migrate-bases` — after every `capsa serve` is restarted with the setting on. |
| `CAPSA_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `CAPSA_LOG_FORMAT` | `text` | `text` for a terminal, `json` for a log pipeline. |
| `CAPSA_TRUSTED_PROXIES` | *(empty: no header is read)* | The proxies — IP addresses and CIDR ranges, comma-separated — whose `X-Forwarded-For` names the browser to the login's throttle, read from the right past the trusted addresses, so that two browsers behind one proxy are throttled apart. The proxy's address alone, never a network a browser can reach capsa from: a request from a trusted address chooses the key it is counted by. The setting moves that key alone — the console and `/mcp` keep the TCP peer. An entry that is neither an address nor a range is refused at the start ([docs/hardening.md](docs/hardening.md)). |
| `CAPSA_EMBEDDINGS_BASE_URL` | *(empty)* | An OpenAI-compatible `/embeddings` base, any provider ([embeddings](#embeddings)). **Empty turns vector search off: the words alone answer** (`mode: fts`). |
| `CAPSA_EMBEDDINGS_API_KEY` | *(empty)* | Bearer key for a hosted provider; empty for a local endpoint. |
| `CAPSA_EMBEDDINGS_MODEL` | `perplexity/pplx-embed-v2-context-0.6b` | The model, whatever the endpoint is; set it for a local provider. Recorded per chunk: a switch is this variable changed and `capsa index` run. |
| `CAPSA_EMBEDDINGS_DIM` | `1024` | The width of the model's vectors, from `64` to `2000`: what the provider is asked for and the width the vectors are stored at. A width past 2,000 is refused when the configuration is read — pgvector's index over `vector` takes up to 2,000 dimensions (its README at v0.8.7, read 2026-12-11), so ask the model for fewer. A change of the width is like a change of the model: set it here, restart every running `capsa serve` — a server keeps the width it started with, and its worker makes the vectors again at the old one — and run `capsa index`: it makes every vector again at the new width, and nothing is cleared by hand. |
| `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` | *what the named model needs* | Unset: a model of the Qwen3-Embedding family gets Qwen's instruction before every query, any other model none. An explicit value is sent as written; an explicitly empty one sends none. |
| `CAPSA_EMBEDDINGS_DOC_PREFIX` | *(empty)* | Put before every document text (e5 wants `passage:`). |
| `CAPSA_EMBEDDINGS_INPUT_TYPE` | `true` | Sends `input_type: query\|document` with each request; set `false` for a provider that rejects the field. |
| `CAPSA_EMBEDDINGS_FALLBACK_URL` | *(empty)* | A second `/embeddings` base, asked once when the first fails in a way that can change (a connection error, a timeout, a rate limit, a server error; a 4xx is final). It must serve the same model: it is sent the first one's model name, dimensions and prefixes. |
| `CAPSA_EMBEDDINGS_FALLBACK_API_KEY` | *(empty)* | The fallback endpoint's key; empty for a local one. |
| `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` | `30` | How long one embeddings request gets, in seconds; at least 1, both endpoints. A request that runs out of it is split in halves down to one text. |
| `CAPSA_EMBEDDINGS_DATA_COLLECTION` | *(empty)* | `deny` sends `provider.data_collection: deny` with every embeddings call — OpenRouter only, which then routes the text only to providers that do not collect user data. A request to the providers, not a guarantee. The field goes to a fallback endpoint too: it must accept it. |
| `CAPSA_EMBEDDINGS_RECIPE` | `v2` | What text a chunk is embedded as: `v2`, the default, is the concept's title before the chunk's text; `v1` is the section's breadcrumb and the chunk's text. A switch makes every vector again at the next index pass ([the benchmark](docs/benchmark.md) has both measured). |
| `CAPSA_EMBEDDINGS_USD_PER_MTOK` | *(empty)* | The price the embeddings' tokens are counted at, in USD per million. Unset, `/api/admin/usage` answers the tokens alone. An operator's figure — capsa knows no provider's price — and the dollars the route shows are an estimate at it; the tokens are the provider's own count. |
| `CAPSA_FTS_NORM` | `on` | The word search's normalisation. `1`, the default: a chunk's heading and text are stored normalised — lower case, `ё` → `е`, a Russian or an English word reduced to its stem, a word of another language left as it is but for an identifier's boundaries — `memoryList` is `memory list`, `bge3` is `bge 3` — under a BM25 index of its own, and the word search asks of it. `0`: the BM25 index pg_textsearch keeps over the text, its tokeniser under `simple`; a word is matched whole, in the form it was written. After an upgrade the worker of `capsa serve` gives a stored base its normalised words, page by page, and until the last chunk has them the search reads the text: nothing is found less than before, the setting alike on every process that writes into the database. A process with it on finds a chunk written with it off within thirty seconds, at its next search, and then through its text until the pass has made its normalised words. |
| `CAPSA_FILE_MAX_MB` | `50` | The largest file the store takes, in megabytes: 1 to 1024. A file over it is refused by its count — the error says the size and the bound — before a byte is written, and never cut. A blob's bytes are stored as written, not compressed by capsa. |
| `CAPSA_TEXT_PDF_COMMAND` | unset | The program that reads a PDF's text when a file is stored through the API: its words apart, never a shell — `pdftotext -layout - -` is the advice. Unset, a PDF is stored as written and its text is not read; the answer says so. |
| `CAPSA_INDEX_BUILD_MEM` | unset | The memory the build of the vector index takes for itself alone, in the transaction of the build and nowhere else: a size with its unit — `64MB`, `512mb`, `1GB`; a unit is read in any case. The index is built at a start after a big import or a change of the model; when its graph does not fit the memory, the build is slower and a `warn` line at the start names this setting. Unset, the server's own `maintenance_work_mem` stands (64MB on a default server). [docs/postgresql.md](docs/postgresql.md) holds the measured table and the engine's guidance; give no more than the server can spare, and with Docker a container's shared memory at least this size (`--shm-size`). |
| `CAPSA_INDEX_INTERVAL_SECONDS` | `120` | How often the worker embeds the chunks left pending, makes a page of near edges, and returns `in_progress` tasks whose lease ran out to `open`. |
| `CAPSA_TASK_LEASE_SECONDS` | `900` | How long a claim holds a task; must be greater than 0. The server's clock decides when a lease has run out. |
| `CAPSA_QUERYLOG_RETENTION_DAYS` | `30` | How long the query log keeps a logged search; `0` keeps every row, at most 3650. A row no fold of the statistics counted is never deleted. |
| `CAPSA_JOURNAL_RETENTION_DAYS` | `90` | How long the journal keeps a call of a tool or of the API; `0` keeps every row, at most 3650. |
| `CAPSA_INSTRUCTIONS_FILE` | *(empty)* | A file with the house's own rules, sent after the MCP server's instructions — the agreement, five rules every client reads. Empty, or an empty file: the agreement alone. At most 16 KiB. |
| `CAPSA_MCP_MAX_RESULT_BYTES` | `32768` | No MCP answer is larger than this as JSON; a longer one is cut and says so. At least 1024. |
| `CAPSA_TOOLS` | *(empty: all three)* | The MCP tool groups on, comma-separated: `memory`, `tasks`, `lint`, and `core` — the five tools every agent needs, which narrows `memory` to them. `memory` is always on unless the list names `core`; an unknown name is refused at start, and a removed one (`consolidate`, `skills`) as removed. The fifth group, `literal` (`memory_grep`), is off by default: a list names it to turn it on. |
| `CAPSA_UPDATE_CHECK` | `on` | Whether `capsa serve` asks GitHub whether a newer release is out: one request to `api.github.com` a minute after the start and then once every 24 hours, and when `POST /api/admin/update/check` is called, at most once a minute. The request carries the running version in its `User-Agent` and nothing else of the installation ([SECURITY.md](SECURITY.md)). `off` turns it off: nothing is asked, and the admin API answers `state: off`. |
| `CAPSA_RERANK_BASE_URL` | *(empty)* | Optional reranker endpoint, any provider with an HTTP `/rerank` route. Empty: no reranking ([reranking](#reranking-optional)). |
| `CAPSA_RERANK_API_KEY` | *(empty)* | Key for a hosted reranker; empty for a local one. |
| `CAPSA_RERANK_MODEL` | *(empty)* | The reranker's model name, as the provider spells it. |
| `CAPSA_RERANK_API` | *inferred from the host* | Request shape: `generic`, `voyage` or `cohere`. Inferred: OpenRouter, Jina, vLLM and TEI become `generic`; `api.voyageai.com` `voyage`; `api.cohere.com` `cohere`. |
| `CAPSA_RERANK_WORDS` | `on` | Whether a configured reranker orders the answer of the word search: `on` or `off`. Read only while `CAPSA_RERANK_BASE_URL` is set. |
| `CAPSA_RERANK_VECTOR` | `off` | Whether a configured reranker orders the answer of the vector search and of the hybrid: `on` or `off`. Read only while `CAPSA_RERANK_BASE_URL` is set. |
| `CAPSA_RERANK_TIMEOUT_SECONDS` | `30` | How long one reranker call gets, in seconds; at least 1. A call that runs out of it is a failing reranker: the search's own order stands. |
| `CAPSA_RERANK_CANDIDATES` | `20` | How many concepts the reranker sees: the best chunk of each. |
| `CAPSA_RERANK_MIN_SCORE` | `0` (off) | Drop reranked candidates below this relevance; `0` keeps everything the provider scored. |
| `CAPSA_RERANK_USD_PER_MTOK` | *(empty)* | The price the reranker's tokens are counted at, in USD per million — an estimate at the operator's figure, as `CAPSA_EMBEDDINGS_USD_PER_MTOK`. |

Three more variables, not server settings: `ENV_FILE` (an env file named in place of `.env` and of the default home's), `READINESS_ADDR` (what `capsa ready` probes) and `CAPSA_TOKEN` (the token `capsa mcp` acts as). The tests find their database through `DATABASE_URL`, `PG_BIN` or `PG_IMAGE` instead ([development](#development)).

### Embeddings

Any OpenAI-compatible `/embeddings` endpoint works; the model must produce vectors of the configured width (`CAPSA_EMBEDDINGS_DIM`, 1024 by default). The `dimensions` parameter is sent. An endpoint that ignores it and answers with the model's own width is refused by name: then set `CAPSA_EMBEDDINGS_DIM` to that width. `bge-m3` and `qwen3-embedding:0.6b` are 1024; whether Ollama honours `dimensions` is not verified.

| Provider | `CAPSA_EMBEDDINGS_BASE_URL` | `CAPSA_EMBEDDINGS_MODEL` | Key |
| --- | --- | --- | --- |
| OpenRouter | `https://openrouter.ai/api/v1` | `perplexity/pplx-embed-v2-context-0.6b` (the default) | yes |
| Ollama, native or Docker | `http://127.0.0.1:11434/v1` with native capsa; `http://host.docker.internal:11434/v1` on Docker Desktop; `http://ollama:11434/v1` for a service named `ollama` given `tools`, capsa's network in the Compose file. `bge-m3` or `qwen3-embedding:0.6b` | no |
| Text Embeddings Inference | `http://127.0.0.1:8080/v1` | whatever TEI serves | no |
| OpenAI | `https://api.openai.com/v1` | `text-embedding-3-small` or `-large` | yes |

### Reranking (optional)

With `CAPSA_RERANK_BASE_URL` set, the switch of the mode that answers decides whether the reranker runs: `CAPSA_RERANK_WORDS` is on by default and `CAPSA_RERANK_VECTOR` off. What each is worth is measured, with its day, in [the benchmark](docs/benchmark.md). `memory_search` takes the mode's default; the admin route's `rerank=on` or `rerank=off` chooses for one search. An answer says what ordered it ([how a search answers](#how-a-search-answers)): `mode` carries `+rerank`, and `reranker` names the model, only when it ran. A reranker that fails, or runs out of `CAPSA_RERANK_TIMEOUT_SECONDS` (30 s by default; a local model on a CPU may need more), changes nothing: the search's own order stands. Ollama has no rerank endpoint: a local reranker is TEI or vLLM.

## CLI reference

Every command reads the `CAPSA_*` settings and prints indented JSON on stdout, its diagnostics on stderr. It exits `0` on success, `1` on failure, `2` on a usage error. Every command that opens the store applies the schema's ledger first, so `import` works before the server has ever started.

| Command | Flags | What it does |
| --- | --- | --- |
| `capsa` | none | Prints help. |
| `capsa serve` | none | `start` starts the server of this home in a session of its own — it outlives the shell that started it — from the home's env file, its output to `serve.log` in the home (at most 4 MiB a file, and one file before), waits until it answers and says its pid, its address and the log; a server that runs already is said so, exit 0; a port another process holds is named with `CAPSA_HTTP_PORT`, exit 1. `stop` ends it in order and takes `serve.pid` away; a pid file that names no server of this home is stale: taken away, and its pid is signalled never. Neither is built on Windows: one line, exit 1. With no subcommand: the server — `/mcp`, `/api/admin`, `/admin/`, `/healthz`, `/readyz`, and `/metrics` (the counts as Prometheus reads them: loopback alone, [docs/hardening.md](docs/hardening.md), Scraping) — and the worker: it returns tasks whose lease ran out, and when there is an embeddings provider it embeds the chunks left pending and makes a page of near edges, at start and every `CAPSA_INDEX_INTERVAL_SECONDS`. |
| `capsa ready` | none | Probes `/readyz` of a running server; the container healthcheck. Loopback only (`READINESS_ADDR` overrides). |
| `capsa doctor` | `--fix` (accepted; changes nothing) | The database reached and ready: its version, the two extensions, the preload line, the schema's ledger, the role's right in its schema, its storage, and its own diagnostics. `warn` names what to run and keeps `ready` true; a database that does not answer, or an index of another definition, exits 1. |
| `capsa init` | `--home` (default `~/.config/capsa`), `--docker`, `--database URL` (an existing instance: the superuser's address, given once), `--http-port` (default 8116), `--local-embeddings`, `--login`/`-l`, `--password-stdin`/`-p`, `--client`/`-c`, `--transport`/`-t`, `--apply`/`-a`, `--bundle`/`-b DIR`, `--slug`/`-s`, `--exclude`/`-e PATTERN` (repeatable), `--wrap`/`-w`, `--allow-secrets`, `--yes`/`-y` | Sets up capsa on a host (in a container: exit 2): the home's env file, a database, the console's login, two tokens (`admin`, `agent`) shown once, an import and a client's entry. `--docker` runs the compose files the binary carries; `--database URL` prepares an existing PostgreSQL instance — the preload line for the server's next start, the role with a generated password, its database and the two extensions — and names what SQL cannot do (the packages' files, the restart); where a systemd user instance answers a unit is written, not enabled, and where none answers the server is started as `capsa serve start` does — the document names its pid and the two commands (`capsa serve stop`, `capsa serve start` after a reboot); the same command run again finishes. The document names the step it stopped at (exit 1, everything before it standing). An env file already in the home is refused (exit 1) unless `--yes`. With the default home, the end names a `.env` of the working directory when one stands and no `ENV_FILE` names a file: every command run from there reads it first, not the home's env file. |
| `capsa token create` | `--name`/`-n`, `--scopes`/`-s` (default `read`), `--bundles`/`-b` (slugs; empty = all), `--client`/`-c`, `--transport`/`-t` (`http`, the default; `stdio`), `--url`/`-u`, `--tools`/`-g`, `--expires`/`-e`, `--for`/`-f` (a login), `--apply`/`-a` | Creates a token; the secret is shown once. `--for LOGIN` makes the token for that account, within what it holds — never `admin`, never for another administrator — so it loses a base the moment the account does ([a token for an account](#the-console-behind-a-login)); the answer names the account by its id and its login. A name is free again once the token that held it is revoked: the next token may take it, and `id` tells two tokens of one name apart. `--tools` narrows the catalog this token is shown to the groups it names (`core` is the five tools every agent needs), at creation alone: revoke and create again to change them. `--expires 30d` gives the token a life — a number and one of the clock's units `d`, `h`, `m`, `s`; from its moment on the token is refused as a revoked one is, and the listing and `memory_whoami` say when it ran out. An expiry is never edited either: revoke and create again. With `--client` the answer carries the client's entry ([connect an MCP client](#connect-an-mcp-client)); with `--apply` the client's own command adds it. |
| `capsa token revoke` | `--name`/`-n` | Revokes the token with that name; the name is free again. A token revoked under that name already is a success that writes nothing; a token that ran out is revoked as a live one is; a name no token ever had is not found (exit 1). |
| `capsa token list` | none | Every token, the revoked ones included, newest first, as one JSON array: `name` (what it was called, live or revoked), `id`, `scopes`, `bundles` (the ids, or `all`), `tool_groups`, `created_at`, `last_used_at`, `revoked_at`, `expires_at`, `user_id` and `user_login` — the last three absent until they have a value, and the account's two on the installation's token. No hash and no prefix. |
| `capsa user add` | `--login`/`-l` (required; 1 to 64 bytes of letters, digits, `.`, `_`, `@` and `-`, stored in lowercase), `--role`/`-r` (`admin`, the default: the whole installation; `user`: the bundles they are given, at least one), `--bundles`/`-b` (slugs apart by commas, each `slug`, `slug:level` — `read`, `write` or `owner` — or `slug:level:groups`, the tool groups they may use there; a bare slug is at `write` with every group), `--password-stdin`/`-p` | Makes a user of the console with a role and the bases they are given, each at its level. An unknown slug is refused (exit 1) before anything is written; a tool group outside the five is a usage error (exit 2). The password (8 to 1024 bytes) is asked twice at a terminal or read from stdin with `-p`; it rides no flag and reaches no output. The server is reached before the password is asked. |
| `capsa user list` | none | Every user: the login, the role, the bases they are given — each as `slug:level`, or `slug:level:groups` where the grant names some — and their dates, never a hash. |
| `capsa user passwd` | `LOGIN`, `--password-stdin`/`-p`, `--keep-sessions`/`-k` | Replaces the password and ends the user's sessions, in one transaction; the answer counts them. `--keep-sessions` keeps the sessions, for a rotation by a script. |
| `capsa user role` | `LOGIN`, `admin` or `user` | Sets the role. A `user` is made only where a bundle is given, and the last admin is never demoted: both are refused (exit 1) before anything is written. |
| `capsa user bundles` | `LOGIN`, `[a:level:groups,b]` (each a slug, `slug:level` or `slug:level:groups`; the list replaces the user's) | Sets the bases a user is given, each at its level and with the tool groups they may use there; without a list, lists them, each as a command writes it. A list is read as it is printed: a base that follows a grant with its groups is written `slug:level`. A level outside the three, or a tool group outside the five, is a usage error; an unknown slug is refused (exit 1) before anything is written; a `user` keeps at least one — an empty list clears an `admin`'s. The same list at the same levels writes nothing. A live session of theirs sees the change at its next request. |
| `capsa user disable` | `LOGIN` | Closes the door to the user; the answer counts the sessions deleted in the same call. |
| `capsa user enable` | `LOGIN` | Opens it again. |
| `capsa example` | `--dir`/`-d` (required) | Writes a small OKF bundle to try capsa with: `index.md` and three fictional concepts of a monitoring stack — a starter project that lints to nothing, so its first import prints no finding. The directory is made when it is not there; one that holds anything is refused (exit 1) with nothing written, and there is no `--yes`: no file is written over. No database and no server is needed. The document names the next command: `capsa import --dir DIR --slug kb` where the settings name a database or a server, `capsa init --docker --bundle DIR --slug kb` where they name neither; where the settings name no embeddings endpoint, it says in one line how search by meaning is added (`embeddings`). |
| `capsa import` | `--dir`/`-d` and `--slug`/`-s` (required), `--index`/`-i` (default true: embed the chunks left pending, then make the near edges), `--prune`/`-p` (remove the concepts the directory no longer holds when an import gave them), `--wrap`/`-w` (plain markdown becomes concepts with synthesized frontmatter), `--from obsidian` (an Obsidian vault, converted once), `--exclude`/`-e PATTERN` (repeatable), `--yes`/`-y`, `--allow-secrets`, `--dry-run` | Stores a bundle directory, keeping the manifest of its `index.md` (`x-capsa-links`, `x-capsa-write`) in the bundle's settings. A file is stored over what capsa holds only when the last import wrote what capsa holds: a concept changed in capsa stands when its file did not change (`kept`), and when both changed the file is a conflict, left alone and named on stderr, which `--yes` takes. The linter's `errors`, `warnings` and `top_rules` are in the document and never block the import. `--prune` removes what the directory no longer holds when an import gave it; what was written in capsa since stays, counted `kept_native` and named on stderr. Without `--yes` it deletes at most a tenth of what an import gave. Above it the files are stored, nothing is deleted, the document says `prune: {would_delete, of, deleted: 0, needs_yes: true}` and the command exits 1 naming the paths; `--yes` deletes them. `--exclude` beside `--prune` needs `--yes`. A line that looks like a secret refuses the import (exit 1, the value never printed) unless `--allow-secrets`. `--dry-run` answers what the import would change and writes nothing: no concept, no chunk, no audit row, no prune, no request to the embeddings endpoint. The document is the import's with `dry_run: true`, `record` when the bundle's own title, description, version or manifest would change, and under `paths` the files by what the import does with them — `created`, `updated`, `unchanged`, `kept`, `conflicts`, `claimed_left`, and with `--prune` `pruned`, `refused` and `kept_native` — each at most twenty paths, `more` counting the rest. It exits 0 when nothing would change and 1 when something would: a concept created, updated or pruned, the bundle's own record, or a prune the tenth refuses. A file kept or in conflict is no change — the import writes nothing for it. The plan relinks nothing and embeds nothing, so `edges` and `pending_chunks` are the bundle's as it stands. A `.capsa/vectors.jsonl.gz` in the directory stores its vectors before the indexing step when the configured model, recipe and width made them; `vectors` in the document counts them or says why none was taken. An import that created or updated a concept ends with `ANALYZE` of the tables the searches' plans read, whatever a later step of the command does, and the document says `analyzed`; a role that may not run it is one line on stderr and `analyzed: false`, which changes nothing in the exit status: the exit is the import's own (a prune refused above the line is exit 1 with `analyzed: false` in the document). `--from obsidian` stores an Obsidian vault, converted once at the door: a `[[wikilink]]` to a note of the vault becomes a link to its path — by name, without regard to case; an ambiguous name goes to the shortest path and is counted, an unresolved one stays as written and is no edge — a `#tag` of the body goes into the frontmatter's `tags`, a note without `type` is a `Document` and a file without frontmatter is wrapped as `--wrap` wraps it; `.obsidian/` and a file that is not Markdown are never stored. The linter's rules do not move and the secrets gate stands. The document's `obsidian` counts what was done, identifiers alone. The same vault imported again changes nothing, and so does what an export wrote. Imported without the flag, a directory that holds `.obsidian/` is stored as it is read and the document names the flag. Over the HTTP API the same import is `POST /api/v1/bundles/{slug}/import`, the archive in the body. Against a server — one named as `capsa mcp` names it, the environment before any file — the same command walks through that route: the same flags, the same document, with `indexing: "server"` (the pending chunks are the server's worker's, nothing is embedded here) and `analyzed: false`; the sidecar's vectors are not carried, and a symbolic link in the directory refuses the import (exit 1) before anything is sent. `--from obsidian` is refused there (exit 2): the conversion runs where the database is. |
| `capsa export` | `--slug`/`-s` and `--dir`/`-d` (required), `--yes`/`-y`, `--since`/`-c CURSOR`, `--vectors`/`-v` | Writes a bundle back as the files it imported, plus `index.md` with the bundle's manifest in its frontmatter, and prints the change feed's `cursor`. A non-empty directory is refused (exit 1) unless `--yes`. With `--since CURSOR`, an earlier export's `cursor`, only what changed since is written, with `changed`, `written` and `removed` in the document; of a base that moved into a database of its own after that cursor it is refused (exit 1), naming the remedy — a whole export of the base once, into an empty directory; over the HTTP API the same export is refused with 409. With `--vectors`, also `.capsa/vectors.jsonl.gz` beside the files: the vectors the configured embeddings model made, which the document counts under `vectors` (exit 2 without one). Over the HTTP API the same files are `GET /api/v1/bundles/{slug}/export`, as a tar archive in gzip. Against a server — one named as `capsa mcp` names it, the environment before any file — the same command walks through that route: the same flags, the same document, the numbers its own; `--vectors` is refused (exit 2), the route carrying files alone. |
| `capsa lint` | `--dir`/`-d` or `--slug`/`-s` (one of them), `--format`/`-f` (`text`, the default; `json`; `sarif`), `--rules`/`-r`, `--strict`, `--fix`, `--yes`/`-y`, `--exclude`/`-e PATTERN` (with `--dir`; repeatable) | Checks a directory (no server needed) or a stored bundle against OKF v0.3, the Task model and capsa's hygiene: 56 rules, an error being non-conformance only (`--rules` prints them). `--fix` without `--yes` is a dry run that exits 1 when something would change; the report ends with the bundle's hygiene. [docs/lint.md](docs/lint.md). |
| `capsa index` | none | Embeds every pending chunk, then makes the near edges of the concepts whose vectors are all made, and prints `{"embedded": M, "near_edges": N}` (`near_edges` when any was made), with `failed: K` when the provider refused some and `at_another_width: W` when some took the place of a vector at another width — a change of the width under one model. Exits 1 while any chunk is refused, or without an embeddings endpoint. |
| `capsa stats` | none | Bundles with their indexing state (`pending_chunks`, `stale_embeddings`, `near_waiting`), query-log aggregates per tool, the token count, and this process's write counters under `resends`. |
| `capsa mcp` | `CAPSA_SERVER_URL` (required), `CAPSA_TOKEN` (required) | The bridge: the stdio binding of this process carried to the server's `/mcp`, every call made as that token. Exit 2 without `CAPSA_SERVER_URL` — a database named alone, or nothing named at all, alike; exit 2 with `CAPSA_DATABASE_URL` named too (one door a command — a database the home's env file alone names beside the environment's server is none); exit 1 when the server is not reached or refuses the token. Only the protocol reaches stdout ([docs/mcp.md](docs/mcp.md) §7). |
| `capsa hook` | `session-start`: `--bundle`/`-b SLUG`, `--limit`/`-n` (0 to 100; 0 is 10), `--format`/`-f` (`text`, the default; `json`); `pre-compact`: `--summary` | For a host's hook. `session-start` prints where the work stood — the token, the open and the held tasks of the bundle named, the last changes, and the searches of the last seven days that found nothing — as at most 40 lines or one JSON document; `pre-compact` prints the line that names the checkpoint skill, or with `--summary` the instruction for a compaction summary. Both exit 0 whatever they meet, 2 on a usage error ([docs/hooks.md](docs/hooks.md)). |
| `capsa config show` | `--json`/`-j` | Every `CAPSA_*` setting with the value in effect — a table or one JSON document — secrets masked. No server. |
| `capsa config export` | `--out`/`-o`, `--format`/`-f` (`env`, the default; `json`), `--redact`/`-r`, `--force` | The shared settings as one `0600` env file for another machine. The file holds the keys themselves, so without `--redact` `--out` is required. |
| `capsa config check` | none | On the other machine, with `ENV_FILE` naming the export: the database reached and ready — reached, the two extensions, the preload library, no pending migration — and the embedding model this machine would use. Exits 1 when the database could not be reached. Every database of `CAPSA_DATABASES` is asked after the home and named with what it answered; the exit is 1 when any of them is not ready. |
| `capsa backup` | `--out`/`-o`, `--yes`/`-y` | Writes one file with every database the configuration names — the database `CAPSA_DATABASE_URL` names and each of `CAPSA_DATABASES` — and every base's database the registry names, each read in one snapshot, and prints the manifest: the capsa that made it, the count of every table of every database and the digest of the data. The file is `capsa-<UTC stamp>.bak` in the working directory, mode `0600`; a file that stands is refused (exit 1) unless `--yes`. A backup writes nothing to the store. |
| `capsa restore` | `FILE` | Loads a backup into the databases the configuration names, one for each database of the archive. Each must be empty, with the two extensions installed: one that holds a table is refused (exit 1) with nothing written. A base's database the archive holds is brought back on the home's server under its name; one the server lacks is made from the template before anything is loaded, by a role with `CREATEDB`. An archive that holds a base's database is refused where `CAPSA_DATABASE_PER_BASE` is `off`, naming the database. The rows of every table are counted against the backup's manifest before anything is committed; a file a byte of which changed, or one cut short, is refused. Prints the manifest. |
| `capsa migrate-bases` | `--slug`/`-s`, `--dry-run`, `--yes`/`-y` | Moves the bases an older installation keeps in the home database into a database of their own, one at a time, with every row they have — the concepts, the chunks with their vectors, the versions, the links, the notes, the leases and the audit rows; the OKF export is the same bytes before and after. Run it once, in this order: `CAPSA_DATABASE_PER_BASE=on` in the env file, every `capsa serve` restarted with it, and only then `capsa migrate-bases --yes` — a server still running with the setting off reads the home, where a moved base's rows no longer stand; the dry run and the applied run print one line that says so. With the setting off the command refuses (exit 1), naming it. Without `--yes` it is a dry run (exit 0): what would move — a base, its rows by table, the database it would take — and nothing is written. `--slug` names bases; absent, every base of the home that has no database of its own, and one that has is named and left. A move is one request: the rows are counted equal in the new database before the home forgets them, and the audit row `bundle.migrate` stands in both logs under one number, so a change feed's cursor held before the move resumes right after it ([docs/postgresql.md](docs/postgresql.md)). Prints its document as JSON; a run that fails after it moved a base answers `complete: false`. A database of the name a base would take that no move of it made is never dropped: the run stops at the base, the document names it under `stopped`, exit 1. |
| `capsa eval` | `run`, `score`, `compare` | Measures retrieval through the product and sets one run against another with a gate ([measure](#measure)). |
| `capsa version` | none | Prints the version. |

## Measure

`capsa eval` measures retrieval through the product — the call `memory_search` makes — and scores it: file-level R@1/3/5/10, MRR@10 and R@5 by category ([scripts/recompute_agentops.py](scripts/recompute_agentops.py)). The method, the splits and the gate: [the benchmark](docs/benchmark.md). What a question set is, and how to measure on a corpus of your own: [measure on your own corpus](docs/benchmark.md#measure-on-your-own-corpus). A question set may reference private documents: it is passed by path and never written to the tree. A result on a corpus of your own is welcome as an issue with the label `benchmark` — aggregates alone, with the corpus's size, the model, the day and the conditions.

- `capsa eval run --corpus DIR --questions SET.json [flags: --slug NAME, --mode vector\|fts, --limit N, --rerank MODEL\|none, --no-import, --restrict, --baseline, --arm, --prior, --split FILE, --gate FILE, -o DIR]` imports the corpus under the slug, `eval-<the directory's name>` when none is named. `--wrap` and `--allow-secrets` are as for an import, whose secret gate stands here too. It then asks every question (`--limit` hits each, 50 by default) and writes `<UTC time>-<mode>.json` and `last.json` under `--out`: aggregates and ids only. `--rerank MODEL` asks the reranker on every question, whatever `CAPSA_RERANK_VECTOR` says. The report's `arm.reranker` names a model only when it ordered an answer; a run where it ordered none exits 1 and writes nothing. The answers only with `--raw FILE`, mode `0600`. `--restrict` asks every search as a token of the bundle `--slug` names is asked over `/mcp`, with every other bundle stored beside it: the report's `arm` says `restricted: true`, and the word search measured that way loses nothing beside a foreign bundle ([the benchmark](docs/benchmark.md), "The words beside another bundle").
- `capsa eval score --questions SET.json HITS.json [--split FILE] [-o FILE.json]` scores a kept answer into the same document.
- `capsa eval compare BEFORE.json [AFTER.json] [--split FILE] [--gate FILE] [--json] [--max-drop-r5 N]` sets one scored document against another and exits 1 when R@5 or MRR@10 dropped by more than N questions (1 by default). `AFTER` defaults to `last.json` beside `BEFORE`.

`--arm`, `--prior` and `--baseline` are flags of measurement, off the product's path: nothing in the search changes. `score` and `compare` read files alone: no server, no configuration.

## Admin page and admin API

The admin page, `/admin/`, is a React application the binary serves. Its rail has seven sections: Today, Search, Memory, Tasks, Activity, System, API. Today shows the accessible bundles, recent changes, open tasks and indexing progress. A card on Today shows what the agents asked and did not find — the searches that returned nothing or a weak answer — and Search holds the whole list under its hits, each row a way to run its words. In Memory, filter bundles by name, slug or description. Open Galaxy to explore a bundle as stars, follow Markdown links or switch to Near for vector neighbours. Drag to rotate the galaxy, Shift-drag to pan and scroll to zoom. Fit resets the view. You can pause motion or open the galaxy in full screen. The Map layout remains available. Use Find in the top bar (Ctrl+K or ⌘K) to jump to a screen or concept.
Under Activity, the replay plays a bundle's writes and searches over time, and the journal shows the calls — the screen reads the same route as [below](#admin-page-and-admin-api), the last hundred rows with their filters, live while the tab is shown. Its sources are in `internal/adminui/ui/`; `npm run build` there writes the bundle the binary embeds, so `go build` and CI need no Node. The page loads nothing from another origin and runs no inline script.

The admin API is under `/api/admin`. A route of the whole installation — the status, the statistics, the usage, the query log, the audit log, the update check, the tokens, the users, making a bundle — needs a bearer token with the `admin` scope or, on the admin API alone, the session cookie of an administrator ([below](#the-console-behind-a-login)). Nine routes are the console's own and take `read` or `write`: the search (`GET /api/admin/search`) and the pulse (`GET /api/admin/pulse`: the change feed by day, and the searches by weekday and hour and — as three lists, `days`, `bundles` and `tokens` under `queries` — by day, by bundle and by token) behind `read`, over the bases the caller is given; a base's map (`GET /api/admin/bundles/{slug}/graph`), a task's lease (`…/lease/{path}`), the board (`…/tasks/board`) and a task's form (`GET …/tasks/edit`) behind `read`; and a task's move, edit and reorder (`POST …/tasks/move`, `…/tasks/edit`, `…/tasks/reorder`) behind `write`. A session of a `user` reaches them at their level on the base; a bearer with that scope, or with `admin`, reaches them in the bundles it may, a base outside its restriction being 404 as an unknown one. They are on `/api/v1` never. Seven lines more are the console's own: six are an owner's over a base they own — the members (`GET /api/admin/bundles/{slug}/members`, `PUT` and `DELETE …/members/{login}`: one grant in one write, at `read` or at `write`), the record (`PATCH /api/admin/bundles/{slug}`; the slug never changes), the deletion under the slug typed again (`DELETE /api/admin/bundles/{slug}?confirm=<slug>`) and the tokens restricted to it (`GET …/tokens`) — and an administrator reaches them as an owner does, a member below `owner` being 403 and a bearer needing `admin`. [docs/roles.md](docs/roles.md) is the matrix of who may do what. A write is audited as `admin:<token name>`; made from the console, under a session's cookie, the name is `user:<login>`. `GET /api/admin/usage?days=N` answers what the providers were asked over the last N days (30 by default, 366 at most): a row a day, role, kind, model and host with its calls, errors, texts and tokens, the sums per role and kind, and the dollars at the operator's prices where they are set ([quality and cost](#quality-and-cost)). [docs/api.md](docs/api.md) is the contract — every route, its parameters and its answers, generated from the code.

`GET /api/admin/journal` is the journal of use: one row a call of an MCP tool and a call of a route of `/api/v1` or `/api/admin` — the token's id and name, the tool's name or the method and the route's pattern, the slug the call names, the outcome and the wall time. The slug is what the call sent as `bundle` — an argument or a `{slug}` of the path: the one argument a row keeps, a refused call's too, and only when it is spelled as a slug. Never a query, a body, another argument, a concept's path or a token's value. `since` is a cursor (absent: a baseline at the head; `0`: the beginning, the rows oldest first) with `limit`, `kind` (`tool`, `api`), `token` (a token's id) and `bundle`; the answer is a page with `next` and `has_more`. A bearer reads it by the `admin` scope alone, as the audit log; a session reads the rows it may — its own calls, and every row of a base it owns, a member's calls on it among them — and `bundle` narrows to one given, another being 404. Its own call writes no row. The rows are kept `CAPSA_JOURNAL_RETENTION_DAYS` (90 by default).

`GET /api/admin/update` says whether a newer release is out: the running version, the latest release GitHub names and whether it is a greater one — a `dev` build is never told it is behind. `POST /api/admin/update/check` asks again, at most once a minute: inside the minute it is 429 with `Retry-After`. `capsa serve` asks on its own, once a day, unless `CAPSA_UPDATE_CHECK` is `off`.

Errors are JSON `{"detail": "…"}`. 401 is no credentials, 403 a missing scope, 404 an unknown bundle or concept — or one outside a restricted token's bundles, 400 an invalid input, 409 a version or a name taken.

### The console behind a login

A person signs in with a login and a password, and the admin API answers with a session in a cookie. The console, its files, the routes of the login and the root answer 404 to a peer that is not loopback (`127.0.0.0/8`, `::1`) and to a loopback peer whose `Host` is not `localhost` or a loopback address, with or without its port: the mux's own 404, as an unknown path gets. Every refusal is one line in the log: the peer's address and the route's name. From another machine, reach the console through a tunnel to the loopback port or a proxy on that machine, never through a port of capsa's. A reverse proxy on the same host must send `Host` as the loopback name of the upstream: one that passes the browser's name on gets 404, and the log's line says the `Host` is not loopback's. nginx does it by default (`proxy_set_header Host $proxy_host;`, the upstream's name and port); `proxy_set_header Host $host;` sends the browser's name on and is the wrong line here. Caddy passes `Host` through by default: its `reverse_proxy` block needs `header_up Host {upstream_hostport}` (both read in the proxies' documents on 2026-12-10). `X-Forwarded-Proto: https` makes the cookie `Secure`. Behind a proxy every browser is one peer to the login's throttle, until the proxy's address alone is named in `CAPSA_TRUSTED_PROXIES`: then its `X-Forwarded-For` tells the browsers apart, and nothing else reads the header ([docs/hardening.md](docs/hardening.md)).

The users are made from the command line ([the CLI reference](#cli-reference)) or, by an administrator, over the admin API — `GET` and `POST /api/admin/users`, and `PUT /api/admin/users/{login}/password`, `/role`, `/bundles` and `/disabled`: each is one call of the service, with the command line's refusals and audit rows, and a session of a `user` is refused by all six. A password sent to them reaches no log line, no error and no answer. `capsa doctor` warns while none exists. The first administrator can also be named by the settings: with `CAPSA_ADMIN_LOGIN` and `CAPSA_ADMIN_PASSWORD` set, every start asserts that account — it exists, is an enabled admin, and its password is the setting's — and while the settings name it, no hand changes it: `capsa user add` on that login, and `user passwd`, `user role` and `user disable` on it, are refused naming the setting, and `user enable` succeeds as a no-op. An unset password asserts nothing, and the account is an ordinary administrator. The audit rows of the assertion carry the actor `env:admin`. The cookie, `capsa_session`, is `HttpOnly`, `SameSite=Strict`, twelve hours absolute. The admin API alone reads it, only from the console's own origin; `/mcp` never reads a cookie. The store holds a hash of the session's token, so nothing stored opens a session. A password changed with `capsa user passwd` ends every session of that user — the console answers 401 to its old cookie and the person signs in again — unless `--keep-sessions` is given. An unknown login answers as a wrong password does. After four failures of one login, or from one peer, inside a minute, the fifth is refused with 429 until the minute has passed. Behind a proxy every browser is one peer to the throttle, unless the proxy is named in `CAPSA_TRUSTED_PROXIES`.

A user has a role, `admin` or `user`, and a grant on a bundle carries a level — `read`, `write` or `owner` (`capsa user add --role user --bundles work:write,docs:read`, or `capsa user bundles` later; a bare slug is at `write`). A grant names too the **tool groups** the member may use on that base — `work:write:tasks,lint,docs:read`, where `docs:read` follows a grant with its groups and is written with its level — and a grant that names none has every group of the installation. One door holds a caller's groups, a token's own or a grant's, to every route of the admin API and of `/api/v1`: a route of a group they do not hold is 403 naming the group, `memory` is never refused, and an admin's session has every group. An **admin** sees the whole installation: every bundle, and the routes of the installation. A **user** works in the bundles they are given, each at their level: a bundle they are not given is 404, as an unknown one, and every route of the whole installation is 403. Their session is a token built at each request with the route's base in view, so a level given, taken or moved is seen at the next request, with no new login. `GET /api/admin/me` answers the login, the role and the bases with their levels; `GET /api/admin/bundles` answers each base with the caller's level. Who may do what — the roles, the tokens beside them, the routes and what is not built — is in [docs/roles.md](docs/roles.md).

The console knows who is signed in. An **administrator** sees every screen, and under System the screen **Users** (`/users`): the users of the installation and, for each, the password, the role, the bases at their levels and with the tool groups, and the door; a user is made there, with the first one by the command line. A base is made on Tokens, and every empty screen leads an administrator to that form. A **user**'s rail holds the sections in which they work — Today, Search, Memory, Tasks, Activity — and never the Administration: a route of it takes them to their first screen. Their screens ask only what their session is answered and say in a line what they leave out. A write is offered where their grant is at `write` or at `owner` and gives the screen's tool group — a reader's board and reader are read alone — and a base they are not given is never asked. Under Memory the screen **Bases** (`/base`) holds the bases they own and, on one of them, the owner's own hand: the members and their levels, the title and the description, the tokens restricted to the base and a token for a member at `read` or at `write`, and the deletion under the slug typed again — `owner` is an administrator's to give, and an owner's hand moves no owner's grant and takes none off. A member's own tokens are not shown in the console: `POST /api/admin/tokens` with their session's cookie makes them. Under Memory the screen **Review** (`/review`) shows, a bundle at a time, what is stale, doubled or broken in it: the concepts a rule of the lifecycle names, by reason, each a way to its concept in the catalogue — the days since a concept was last written are a figure, never a verdict, and the edits stay on Hygiene. The session is read again when the page is shown and when a route answers 403 or 404, so a role or a grant that moved is drawn at the next request and nobody signs in again.

A token may be made for an account, and **it is never above the account's rights, read at each request**. `POST /api/admin/tokens` with a session's cookie and no `for` makes one for that account, within what it holds — an administrator's session with no `for` makes the installation's token, bound to no account, which stands when that account is disabled, and names their own login for one bound to it; with `for`, the login of another account, an owner of a base makes one for a member of it at `read` or at `write`, restricted to that base, with no tool group the owner lacks and never for an administrator's account, and never `admin`; an administrator names any account but another administrator — and `capsa token create --for LOGIN` is the administrator's. At each request the token's scopes, its bases and its tool groups are cut to what the account holds then, in the same read that finds the token: a member removed from a base loses it through every token on the very next request, and `memory_whoami` answers the rights as read and the account's login. A session lists and revokes its own tokens; the installation's tokens, bound to no account, are an administrator's alone.

## An HTTP API for automations

A script, a CI job or a cron calls `/api/v1` with a `read,write` token: the admin API's routes behind the least scope that fits each. `GET /api/v1` answers every route the token may call. [docs/api.md](docs/api.md) has every route, its parameters and an example of each answer. `GET /api/v1/queries/misses` is what the agents asked and did not find: the searches whose newest ask in the window found nothing or weakly, the empty first, with the counts of the window — of searches: `empty` and `weak` are the searches behind the list's lines and `words` its lines — over the bases the token is given, by `days` (1 to 31), `limit`, `cursor` and `bundle`; the window is `from` to `until`, and a cursor lives a day.

The server answers the API's own OpenAPI document: `GET /api/openapi.yaml` and `GET /api/openapi.json` answer it to any active token and to a signed-in session of the console. The console's page **API** (`/admin/api`) renders that document as the server serves it — a block a group of routes, its parameters and the schema of its body and its answers — and sends a call with the session; a write or a delete asks first.

## Development

```bash
make setup                         # a fresh clone: the modules, the database image the compose file pins, the binary
go build ./... && go vet ./...
golangci-lint fmt --diff ./...     # gofmt + goimports: exits 1 on a file it would rewrite
golangci-lint run ./...            # .golangci.yml; the CI gate (new code is linted against origin/main)
scripts/thirdparty.sh              # the licences of what the binary bundles; non-zero on a problem

# four kinds of tests (AGENTS.md §5, rule 8). Unit: nothing to start. With the test server: DATABASE_URL adopts one,
# PG_BIN starts a child process, PG_IMAGE a container (the pinned image, pulled once); without one of the three
# they skip, and say so — a skip is not a pass
go test -race -shuffle=on -count=1 ./...
go test -race ./okf/ ./internal/embed/ ./internal/rerank/ ./internal/httpx/ ./internal/adminui/ ./internal/mcp/   # the unit packages alone
PG_IMAGE=ghcr.io/svetlovtech/capsa-pg:17 go test -race -count=1 -p 1 ./internal/store/postgres/   # the store's tests on PostgreSQL
make cover                         # the same with a profile: the coverage of every package and the total
make smoke                         # end-to-end: build, doctor, serve, import, MCP search, export
```

The fourth kind runs over private material and skips without it, on purpose. The packages that need no server — `cmd/capsa`, the root package, `internal/adminui`, `okf`, `internal/embed`, `internal/rerank`, `internal/httpx` and `internal/mcp` — are tested in CI on Windows, macOS and Linux too, built as the release builds them (`cli-platforms` in `ci.yml`; what needs a server, or what cannot stand on that system's filesystem, skips there and is counted, never passed: `scripts/test-counts.py`). Before a change is reported: `golangci-lint fmt`, `golangci-lint run` (0 issues), `go vet`, `go build`. Then the suite with a server configured, the skips counted. These are the gates of AGENTS.md §7, which CI runs too. [CONTRIBUTING.md](CONTRIBUTING.md) has the conventions; [AGENTS.md](AGENTS.md) says the same for coding agents. [docs/design.md](docs/design.md) has the architecture and every decision: one process over one database, `internal/store/postgres` the only package that speaks to it. [docs/releases.md](docs/releases.md) is how a release is cut.

## Roadmap

None of it dated:

1. Files and assets — not planned, by choice: capsa takes Markdown, and the agent reads a PDF, an image or a binary with its own tools and stores what it learned. An OCR or a PDF tool of the operator's does the same through the doors every writer uses ([Why capsa](#why-capsa)).
2. Restoring an old version — not planned, by choice: `memory_get` reads a version (`version`), and a write stores what was read.
3. Skills as the standard MCP extension (`io.modelcontextprotocol/skills`), if anyone asks for them.

**Decided:** push is the Events extension's stream — a subscription the client opens, since the official Go SDK cannot send a server notification outside one; no private protocol is built ([docs/mcp.md](docs/mcp.md) §6a).

## License

[Apache-2.0](LICENSE). Every release carries `THIRD-PARTY.md` with the licences and notices of the modules it bundles ([`scripts/thirdparty.sh`](scripts/thirdparty.sh), [docs/licenses/](docs/licenses/README.md)). The landing page's fonts are under the SIL Open Font License 1.1.
