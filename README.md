# ![capsa — project memory for your AI assistant](docs/media/capsa-cover.png)

Start a new chat and pick up where you left off. Ask your assistant to save a project decision in capsa. Tomorrow, even a different assistant connected to the project can find that decision and show you the note it came from.

> **Which cover did we choose for the hiking guide?**
>
> The green cover with the mountain photograph. The title goes in white above the ridgeline. [Open the saved decision](site/example/guide-cover.md).

**[Get capsa](#get-capsa)** · [Try the example in your browser](https://svetlovtech.github.io/capsa/)

Word search works as soon as you save a note. A local embedding model adds search by meaning. You run the memory yourself and can export your project as linked Markdown files.

## Get capsa

You can give the [setup guide](skills/capsa-setup/SKILL.md) to a coding assistant that has terminal access to your computer. To set it up yourself, start with Git and Docker Compose. These commands start capsa and its database, then add the [weekend field guide](site/example/) from the example above.

```bash
git clone https://github.com/svetlovtech/capsa.git
cd capsa
docker compose up -d --wait        # the published image; nothing is built
docker compose cp site/example/. capsa:/tmp/guide
docker compose exec capsa /capsa import --dir /tmp/guide --slug guide
```

Connect your assistant so it can read and update the guide. For Claude Code, run the command below. Then run the `claude mcp add` command printed in `client_config.command`. [Other supported clients](#connect-an-mcp-client) can use the same library.

```bash
docker compose exec capsa /capsa token create --name guide-agent --scopes read,write --bundles guide --client claude-code
```

Ask the cover question from the example. To save a new decision, ask your assistant to update the guide. Notes live as plaintext Markdown in your own HelixDB. capsa serves them over the Model Context Protocol (MCP). Word search works immediately, and an [embeddings endpoint](#embeddings) adds search by meaning.

| To explore | Start here |
| --- | --- |
| What an agent can find | [How search works](#how-a-search-answers) · [The benchmark](docs/benchmark.md) |
| What an agent can change | [MCP tool reference](docs/mcp.md) · [Tasks](docs/tasks.md) |
| What you run | [Install options](#get-it) · [Configuration](#configuration) · [Security model](SECURITY.md) |

## Technical overview

[![CI](https://github.com/svetlovtech/capsa/actions/workflows/ci.yml/badge.svg)](https://github.com/svetlovtech/capsa/actions/workflows/ci.yml) [![Release](https://img.shields.io/github/v/release/svetlovtech/capsa)](https://github.com/svetlovtech/capsa/releases) [![License](https://img.shields.io/github/license/svetlovtech/capsa)](LICENSE) [![Go](https://img.shields.io/github/go-mod/go-version/svetlovtech/capsa)](https://go.dev/) [![Go Reference](https://pkg.go.dev/badge/github.com/svetlovtech/capsa.svg)](https://pkg.go.dev/github.com/svetlovtech/capsa) [![Codecov](https://codecov.io/gh/svetlovtech/capsa/graph/badge.svg)](https://codecov.io/gh/svetlovtech/capsa)

[![ghcr.io/svetlovtech/capsa:edge](https://img.shields.io/badge/ghcr.io-svetlovtech%2Fcapsa%3Aedge-333333?logo=docker&labelColor=555)](https://github.com/svetlovtech/capsa/pkgs/container/capsa) [![MCP 2026-07-28](https://img.shields.io/badge/MCP-2026--07--28-333333)](https://modelcontextprotocol.io/specification/2026-07-28/) [![PRs welcome](https://img.shields.io/badge/PRs-welcome-00675a)](CONTRIBUTING.md)

**capsa** is a memory and knowledge base for AI agents over a HelixDB server you run yourself. It stores [OKF](https://okf.md) (Open Knowledge Format) markdown bundles — typed concepts with YAML frontmatter and links — that an agent **searches by meaning and by words**, reads whole, writes under a version check, remembers raw notes into and consolidates into knowledge, all over MCP (Streamable HTTP at `/mcp`, or stdio through `capsa mcp`). **capsa calls no model:** a search is an embedding and a sort, and what a remembered note becomes is the agent's decision — capsa records it. It stores plaintext; there is no encryption setting. Nothing is hosted but the database. Landing page: [svetlovtech.github.io/capsa](https://svetlovtech.github.io/capsa/).

## Three pillars

A quality search with the least effort and the lowest possible cost — the owner's words of 2026-12-04. Every choice below serves one of them.

- **Retrieval quality.** What an agent finds, measured through the product: on the benchmark corpus the vectors put the gold file among the first five hits for 80 % of the 70 answerable questions, and the optional reranker for 90 % ([the benchmark](docs/benchmark.md), 2026-12-05).
- **Minimum effort.** One binary over one server; `docker compose up -d` runs both; one token connects an agent; the knowledge is a directory of markdown files that goes in and comes back out unchanged.
- **The lowest possible cost.** No generation model in the path: one embeddings call for the query and a sort over the graph's index. A local embeddings endpoint keeps the running cost at the host's ([quality and cost](#quality-and-cost)).

Two consequences. **OKF is the format:** a knowledge base is a directory of typed markdown — readable by agents, diffable by people, exportable 1:1 with `capsa export` — and capsa is a consumer of it, not a lock-in. **No LLM is inside:** an agent decides what becomes knowledge; capsa lists the queue, records the decision, and calls no model to make it.

**Nothing smaller is inside either.** A write chunks, embeds and indexes: there is not even a named-entity recognition on it, where the nearest neighbours have one — cognee extracts a graph with a local GLiNER model when no LLM key is configured, and mem0 offers spaCy's entity extraction as an extra (both read in their READMEs on 2026-12-05). And the form is not capsa's invention or capsa's alone: memU, which began with a model extracting the memories, now keeps «the judgment and synthesis stay inside the agent» — its server makes no LLM calls (its README, read 2026-12-05). What a note becomes is the reading agent's decision; the entities are the ones its links name.

## Who it is for

Four readers get the whole of it:

- **A person who works through agents** — coding agents, research agents — and months later asks how a past task was solved, what was done and decided, and why. What an agent writes is kept as it was written, but for the whitespace at its two ends, which `memory_remember` trims: `memory_remember` appends the note to a log nothing searches. An agent digests it into concepts that name the episodes they come from (`derived_from`), and a later agent finds those concepts by meaning and by words (`memory_search`). `memory_inbox` lists what waits — each note beside the concepts it is nearest to, the clusters and their candidates being a vector step: without an embeddings endpoint the notes come in time order and the agent searches for the concepts itself. When is answered by the dates a write names: an episode's `happened_at` (the clock's, at the write), a concept's `generated.at` (the author's — unless a `memory_edit` changed the body of a concept carrying a `verified` event: then the time of that edit), the time on every row of `memory_changes`. The digest is the agent's own work and its own tokens: capsa calls no generation model on the way (an embeddings model is asked, when an endpoint is configured, for the vectors of a changed concept — as on every write), and how well the search then answers over a person's digested notes is not a number this page has — what is measured is retrieval over files ([quality and cost](#quality-and-cost); [the episode queue](#tasks-and-the-episode-queue)).
- **A team of coding agents** — OpenCode, Claude Code — over a base of markdown that exists already: runbooks, decisions, conventions. They share one search, tasks with a lease (two agents never take one task), and a change feed no write skips ([tasks and the episode queue](#tasks-and-the-episode-queue)).
- **The owner of a closed corpus** — Russian or English — whose text may reach neither a vendor nor a model's provider: a local embeddings endpoint keeps every text on the host and bills nothing, and the word search answers with no model at all — while `CAPSA_EMBEDDINGS_FALLBACK_URL` and `CAPSA_RERANK_BASE_URL` stay empty: a fallback endpoint is sent what the first one could not take, a reranker the query and the best chunk of each of its candidates, by words as by vectors ([what each provider sees](#security-model-in-ten-lines)). The weak side, said plainly: the 80 % and the 90 % were measured with a hosted model, and the local `bge-m3` has not been run on that corpus.
- **A builder who wants a memory that behaves like a wiki agents edit and a person confirms**: a version check on every write that names the version it read (`expected_version`; absent is no check), an audit row or no write, `human-reviewed` as a lock no derived write opens, and a linter of 51 rules.

It is not for everyone, and these are honest refusals:

- **A personal assistant's memory out of the box.** capsa decides nothing for the agent, forgets nothing by itself (`stale_after` is the author's to write, and a concept past it comes back flagged `stale`), keeps no user profile and takes text alone — for profiles and forgetting, mem0, Supermemory, Honcho and Zep are built for that. A question about «when» is not refused, it is bounded: no tool takes a date as a filter, and the answer is the dates a write names.
- **Documents that are not text**: PDF, OCR, connectors to a drive or a mailbox, SSO, a support contract. Markdown goes in; PDF and OCR are a non-goal.
- **A proven answer quality on a memory benchmark today.** What is measured through the product is retrieval — file-level recall, on a private corpus and in public on two sets of BEIR and on LoCoMo ([the benchmark](docs/benchmark.md)) — never how well a conversation is answered.

## Get it

**Status (2026-12-08).** The current release is on [`releases/latest`](https://github.com/svetlovtech/capsa/releases/latest): this README names no release's number, so a stale copy of it cannot install an old one. A tag publishes the six archives (linux, macOS and Windows, amd64 and arm64: `capsa`, `LICENSE`, `README.md`, `THIRD-PARTY.md` and the reproduced `NOTICE` files), `checksums.txt`, an SBOM an archive, the six Linux packages, the image `ghcr.io/svetlovtech/capsa:<the tag>`, the Scoop manifest, the Homebrew cask and the entry of the MCP Registry. To pin one, name its tag where a command below takes `@latest`, `:latest` or the install script — which reads the page itself. What each release shipped, and what it asked of an upgrade, is [docs/releases.md](docs/releases.md) and [the changelog](CHANGELOG.md): from one release of this build to the next, the binary or the image is replaced and nothing else — no migration, no vector made again, no index built. There are no migrations on the graph: a missing index is built at every start, and an index that exists with another definition is refused, never dropped — `capsa doctor` names it. The first release, of the store before this one, is retracted; a store of it comes over through its files ([the changelog](CHANGELOG.md)). The ways to get it:

| Way | Command | What you get |
| --- | --- | --- |
| One command | `capsa init` — from a binary of the rows below; `--docker` where Docker is, `--helix URL` for a server that exists | The home `~/.config/capsa` (`--home` names another): its env file, `0600` — every later command on the host is given `ENV_FILE=<home>/.env` —, a server started by Compose from the two compose files the binary embeds and waited for, or none started and a systemd user unit written; the console's login and two tokens, `admin` and `agent` (shown once); an import when `--bundle DIR --slug SLUG` is given; a client handed the agent token when `--client` is (`--apply` runs its own command). The `CAPSA_EMBEDDINGS_*` settings of the shell reach the env file as they are — none set, search is by words alone and the summary says how an endpoint is added. One JSON document on stdout; stderr names the next command. |
| Docker Compose | `curl -fsSL -o compose.yaml https://raw.githubusercontent.com/svetlovtech/capsa/main/docker-compose.yml && docker compose up -d` | HelixDB 3.9.0 (the image `ghcr.io/helixdb/helixdb:v0.0.21`, its graph on a named volume) and capsa on `http://127.0.0.1:8116` (`CAPSA_HTTP_PORT` names another port) — the published image, `ghcr.io/svetlovtech/capsa:latest`: one file and no clone, nothing built. The file's default tag is the release's — the release gate checks it — and its number is written there alone. `CAPSA_IMAGE_TAG` names another tag, and an update is a change of the tag and `docker compose up -d`; from the source it is `docker build -t ghcr.io/svetlovtech/capsa:local .` in a clone, then `CAPSA_IMAGE_TAG=local`. The CLI is the image's own binary: `docker compose cp capsa:/capsa ./capsa` puts it on the host — `./capsa version` prints the image's — and `CAPSA_HELIX_URL=http://127.0.0.1:6969` points it at the same server; inside the container it is `docker compose exec capsa /capsa <command>`. The container does not see the host's paths: an `import --dir` takes the host CLI against `127.0.0.1:6969`, or `docker compose cp` first. The embeddings settings and `CAPSA_TOOLS` reach it from a `.env` next to the compose file. **The console answers a loopback peer alone**, and behind the published port a browser on the host is the Docker bridge's gateway — `/admin/` is 404: the second file, `docker-compose.host.yml`, puts capsa on the host's network (`curl -fsSL -o docker-compose.host.yml https://raw.githubusercontent.com/svetlovtech/capsa/main/docker-compose.host.yml` beside the first, then `docker compose -f compose.yaml -f docker-compose.host.yml up -d`: nothing published, bound to `127.0.0.1:8116`). |
| Docker Compose, with a local embeddings model | from the same file, `COMPOSE_PROFILES=local-embeddings docker compose up -d` | The row above and one service more, opt-in: Text Embeddings Inference (Apache-2.0, pinned to `cpu-1.10.1`) serving `BAAI/bge-m3` (MIT) on the CPU — no key, and no text leaves the machine while every endpoint capsa is given is local — from the shell's environment or from the `.env`, either: a hosted fallback endpoint (`CAPSA_EMBEDDINGS_FALLBACK_URL`) or a hosted reranker set in one of them stays active — with capsa pointed at it: the model, its own width (1024), no query instruction. **Not on a graph that holds vectors of another width**: the profile's is 1024 — the shipped width since the default model of 2026-12-06 — and capsa refuses to start on a graph built at the 512 of the day before, converting nothing (`CAPSA_EMBEDDINGS_DIM` in the configuration table: a fresh graph, or one at 1024, is fine). The three settings are decided one by one: an operator's own `CAPSA_EMBEDDINGS_BASE_URL` keeps its endpoint, and an unset model or width takes the profile's — an endpoint of the operator's under the profile names its `CAPSA_EMBEDDINGS_MODEL` and `CAPSA_EMBEDDINGS_DIM` too, or it is asked for `BAAI/bge-m3`, 1024 wide. The profile is named through `COMPOSE_PROFILES` and not through `--profile`, which does not reach the interpolation that points capsa (with the flag the server starts and capsa is not pointed at it). The first start pulls 240 MB and downloads the model, 2.3 GB, kept on a volume; the model holds 4.1 GB of memory. Measured 2026-12-06 on a 4-vCPU host with 7.7 GB, under load: ready 121 s after `up`, the first vector search 345 s after it (209 s of that an import of three concepts on a host at its memory trough), a search after it 10 ms at the median. Its recall through the product (the same day: 75 questions, recipe `v2`, no reranker): R@5 82.9 % against the hosted default of that day's 88.6 % (`qwen3-embedding-8b`) in the same run — the line-up's run holds the same two figures beside the default model's 84.3 % ([the benchmark](docs/benchmark.md)). Its price is time: the import of the 898-concept corpus took 2 h 12 min on that host (4.5 min hosted, at 0.02 USD). |
| `go install` | `go install github.com/svetlovtech/capsa/cmd/capsa@latest` (Go 1.27; `@vX.Y.Z` for the release you read this at) | The binary in `$(go env GOPATH)/bin`, built from the tag: `capsa version` prints the module's version from the build info, without its `v` — the release's number for `@vX.Y.Z`; a pseudo-version from `@main` and for a build of a clone (the commit's), and `dev` from a build with `-buildvcs=false`. It needs a HelixDB server, named by `CAPSA_HELIX_URL`. |
| Linux package | `sudo apt install ./capsa_<version>_linux_amd64.deb` — the `.rpm` and the `.apk` likewise, from the release | `/usr/bin/capsa`, the README and `THIRD-PARTY.md` under `/usr/share/doc/capsa`. amd64 and arm64. |
| Linux, macOS (script) | `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh \| sh` | The archive of the latest release, which the script reads from `releases/latest` itself, checked against `checksums.txt`, installed to `/usr/local/bin` or `~/.local/bin` (`--prefix DIR`, `--version vX.Y.Z`). |
| Windows, macOS | `scoop bucket add capsa https://github.com/svetlovtech/capsa && scoop install capsa/capsa`; `brew install --cask https://raw.githubusercontent.com/svetlovtech/capsa/main/Casks/capsa.rb` | The Scoop manifest and the Homebrew cask are written back to this repository by the release. |
| Container image | `docker network create capsa`; a HelixDB container on it (`docker run -d --name helix --network capsa -v helixdata:/var/lib/helix -e HELIX_DATA_DIR=/var/lib/helix -e HELIX_TELEMETRY_LEVEL=off ghcr.io/helixdb/helixdb:v0.0.21`); then `docker run -d --name capsa --network capsa -p 127.0.0.1:8116:8116 -e CAPSA_HELIX_URL=http://helix:8080 ghcr.io/svetlovtech/capsa:latest` and `docker exec capsa /capsa doctor` | The distroless image the Release workflow publishes from a tag (`:latest`, and the tag of its minor series; a push to `main` publishes the same image as `edge`). Its CLI is `docker exec capsa /capsa <command>`, and the embeddings settings go in as `-e`. A server on the host's loopback is not reachable from a container, so the two run on one Docker network — `docker compose up -d` (the first row) does the same for you. |

The archives, the packages, `checksums.txt` and an SBOM an archive are on the releases page; the MCP Registry carries the server as `io.github.svetlovtech/capsa`. [docs/releases.md](docs/releases.md) has every system, what a release contains and how one is cut.

You need **a HelixDB server — HelixDB 3.9.0 is what capsa is tested on.** `docker compose up -d helix` runs one on a loopback port, its graph on a volume. A server has no authentication of its own: keep it on loopback or behind a proxy you trust, turn its telemetry off (`HELIX_TELEMETRY_LEVEL=off`), and give it a `HELIX_DATA_DIR` — without one it keeps its graph in memory and loses it at every stop — and `HELIX_WAL_FLUSH_INTERVAL_MS=5` (the compose file does): an awaited write returns at the next flush of the write-ahead log, and the engine's default, 100 ms, is what every put costs beyond its own work ([docs/helixdb.md](docs/helixdb.md), section 6). `capsa doctor` says whether the server is reached and ready, whether its indexes are built and whether it keeps its data in memory only. capsa stores plaintext.

**Licence note.** The HelixDB server is a separate program: capsa links its Go client (Apache-2.0, [docs/licenses/README.md](docs/licenses/README.md)) and neither links nor ships the server.

### The five-minute path

Three commands, with `capsa init` ([the CLI reference](#cli-reference)):

```bash
# 1. everything: the env file, a server on 127.0.0.1:8116 (Docker Compose: capsa and its HelixDB server), the console's
#    login, the tokens admin and agent (shown once), an import — and the client's entry, applied
capsa init --docker --bundle <an OKF directory> --slug kb --client opencode --apply
# 2. that it works: reached, ready, its indexes built
ENV_FILE=~/.config/capsa/.env capsa doctor
# 3. the agent: open the client — its entry is in its configuration; by hand, the token is in init's document
```

The same by hand, each step a command:

```bash
# 0. a HelixDB server: the compose file alone ("Get it"), `docker compose up -d helix` runs one on 127.0.0.1:6969
export CAPSA_HELIX_URL=http://127.0.0.1:6969
capsa doctor                                                  # reached, ready, its indexes built
# 1. an embeddings endpoint — what search by meaning runs on. Hosted: one model by default (pplx-embed-v2), no model to name
export CAPSA_EMBEDDINGS_BASE_URL=https://openrouter.ai/api/v1 CAPSA_EMBEDDINGS_API_KEY=sk-or-…   # every text of the bundle reaches that provider
#    or a local model — no key, and nothing leaves the host:
# export CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1 CAPSA_EMBEDDINGS_MODEL=bge-m3   # a local Ollama
# 2. the server: /mcp, /api/admin, /admin/, /healthz, /readyz
capsa serve &
# 3. a token for an agent (the secret is shown once), then some knowledge
capsa token create --name agent --scopes read,write
capsa import --dir testdata/smoke --slug smoke && capsa stats   # pending_chunks reaches 0
```

Every setting can also live in a `.env` file in the working directory (copy [.env.example](.env.example)); **the file wins over the environment.** Without an embeddings endpoint the server starts too, and a search answers on the words alone — a fallback, not a peer: 59 % against the vectors' 80 % R@5 on the benchmark ([quality and cost](#quality-and-cost)). Chunks left pending wait for an endpoint (`capsa stats` counts them), and a chunk the model cannot take does not hold the others back. The default model, [`pplx-embed-v2`](https://huggingface.co/perplexity-ai/pplx-embed-v2-context-0.6b), has its weights open under MIT — 1024 wide, unnormalised int8-quantized vectors compared by cosine, the card read on 2026-12-06 — and is hosted at [OpenRouter](https://openrouter.ai/perplexity/pplx-embed-v2-context-0.6b): nothing to name on the hosted path. Hand the whole setup to the agent that will use the memory with [skills/capsa-setup/SKILL.md](skills/capsa-setup/SKILL.md): a checklist around `capsa init` — preflight, the install in its three cases, verify, the knowledge, a client, the hand-over. A command that fails: [docs/troubleshooting.md](docs/troubleshooting.md) has every message with its cause and its fix.

### Connect an MCP client

The URL is `http://127.0.0.1:8116/mcp`, the header `Authorization: Bearer mem_…`. Claude Code:

```bash
claude mcp add --transport http capsa http://127.0.0.1:8116/mcp --header "Authorization: Bearer mem_…"
```

`capsa token create --client opencode` prints this entry with the token in it — also `--client claude-code`, `cursor` and `codex`, and `--transport stdio` for the local form below ([the CLI reference](#cli-reference)). `claude-desktop` has the local form alone: its configuration file documents local servers, and a remote one is a connector added in its settings, so `--client claude-desktop` takes the local form by itself — without `--transport` it prints the stdio entry and exits 0 — and `--transport http` with it is the usage error. `--apply` hands the entry to the client's own command instead of leaving it to be pasted: `capsa token create --name agent --client opencode --apply` runs `opencode mcp add` — also `--client claude-code` and `--client codex` — with a reference to `CAPSA_TOKEN` where the token goes (`{env:CAPSA_TOKEN}` for OpenCode, `${CAPSA_TOKEN}` for Claude Code, `--bearer-token-env-var CAPSA_TOKEN` for Codex; read on 2026-12-08), so the token is in neither the command line nor the file (Codex over stdio takes it in the command's arguments, and the answer's note says so): set it to this token in the client's environment before the client runs. The answer's `applied` says what ran and how it ended, beside the entry: a client that is not on `PATH`, or that cannot start, runs nothing (`applied: null`, exit 1), one that exits non-zero shows its last lines (exit 1), and an interrupt (Ctrl-C) stops the client's command with the token and `applied` still printed (exit 1; a child of the client's that holds its output open holds the print no longer than two seconds) — the entry is printed in every case, to be added by hand.

Cursor, Windsurf, Cline: a JSON entry under `mcpServers`. Clients call the transport `http` or `streamable-http`; some take `url` alone. Claude Desktop is not among them: for a remote server its settings add the URL as a connector (MCP's "Connect to remote MCP servers", read on 2026-12-06), so there capsa is the local form below.

```json
{
  "mcpServers": {
    "capsa": {
      "type": "http",
      "url": "http://127.0.0.1:8116/mcp",
      "headers": { "Authorization": "Bearer mem_…" }
    }
  }
}
```

OpenCode V2 keeps its servers under `mcp.servers`:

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

A client on the same host can also run the server as a process: `capsa mcp` speaks the same tools over stdio, every call made as the one token in `CAPSA_TOKEN`. It reads the service's configuration like every command — a `.env`, or the file `ENV_FILE` names — so a client's entry carries the configuration by reference and none of its secrets. OpenCode's local form, as `capsa token create --client opencode --transport stdio` prints it:

```json
{
  "mcp": {
    "servers": {
      "capsa": {
        "type": "local",
        "command": ["/usr/local/bin/capsa", "mcp"],
        "environment": { "ENV_FILE": "/home/me/.config/capsa.env", "CAPSA_TOKEN": "mem_…" }
      }
    }
  }
}
```

The token is in the process's environment, so every process that client spawns can read it: give a stdio server the least token that suffices (`{env:CAPSA_TOKEN}` keeps it out of the file, where the client expands it). That entry is the one the MCP Registry publishes ([`server.json`](server.json)).

## How a search answers

One `memory_search`, from the query to the answer. No LLM anywhere on the path; the dashed edge is the fallback when no embedding provider is configured or it fails.

```mermaid
flowchart LR
  Q["query"] --> E["embed the query"]
  E --> V["vector search over the graph's chunk index<br/>the engine's own; the model that made each vector is checked"]
  E -. "no provider, or it failed" .-> F["the word search, mode fts<br/>BM25 on the engine's own index: the query's words, any of them"]
  V --> R{"reranker configured?"}
  F --> R
  R -- yes --> X["cross-encoder re-orders 20 concepts, one chunk each"]
  R -- no --> K["key-term boost, vectors only: +0.02 per term, cap +0.06"]
  X --> D
  K --> D["one chunk per concept in the first 8 hits"]
  D --> A["answer: JSON"]
```

A configured reranker is asked first, on the hits of either mode, before anything is cut: its order replaces the search's. Without one the vectors keep their order under a key-term boost, and both modes take the per-concept cap: one chunk of a concept among the first eight hits, so a page of eight holds eight distinct files whenever the answer has them — the answer is of files, and the whole file is a `memory_get` away. The filter — bundle, type, tags, current concepts only and the token's bundle restriction — is one prefilter both modes share. In vector mode only the chunks whose vector the configured model made are ranked (the model is recorded per chunk; another model's vector is pending until `capsa index` makes it again). The word search matches a word whole, with no stemming and no prefix, on an index of the whole installation; a question in one language does not find an answer written in another.

The answer is JSON: `mode`, `hits` — each with `bundle`, `path`, `type`, `title`, `description`, `status`, `trust_tier`, `stale`, `heading`, `text`, `score` and `version` — `low_confidence` (advisory: nothing abstains on a score), and `fallback_reason` when the fallback answered. `fields` projects each hit: `["path", "score"]` is the search-then-get pattern — search, then `memory_get` the concepts wanted. A search is logged (query text, mode, latency, result count, top score). The contract — every input schema, every answer's shape, the byte budget — is [docs/mcp.md](docs/mcp.md).

An answer by words — no embeddings endpoint — to the query `how does the harbor monitoring stack deploy instances and read their telemetry`, over the three concepts of `testdata/smoke` alone on a server of their own, captured on 2026-12-06 on HelixDB 3.9.0. The scores are BM25's over that one index: on an installation that holds more, the same query scores other numbers. The first hit's text is trimmed and the other two are cut to some of their keys (`…`); every key and its order is the tool's:

```json
{
  "fallback_reason": "no embedding provider configured",
  "hits": [
    {"bundle": "smoke", "description": "The beacon service of the Harbor stack that keeps the registry of every deployed instance.", "heading": "Harbor Lighthouse", "path": "concepts/harbor-lighthouse", "score": 4.5731177, "stale": false, "status": "stable", "text": "The lighthouse is the beacon service of the Harbor monitoring stack. …", "title": "Harbor Lighthouse", "trust_tier": "human-reviewed", "type": "Service", "version": 1},
    {"bundle": "smoke", "path": "concepts/deploys", "score": 3.473119, "status": "stable", "title": "Deploys", "type": "Convention", "version": 1, …},
    {"bundle": "smoke", "path": "concepts/telemetry-pipeline", "score": 0.87192196, "status": "draft", "title": "Telemetry pipeline", "type": "Playbook", "version": 1, …}
  ],
  "low_confidence": false,
  "mode": "fts"
}
```

The same search with `fields: ["path", "score"]` is 258 bytes of JSON. By vectors — an embeddings endpoint set — the same query answers `mode: "vector"`, without `fallback_reason`, in the vectors' own order — not the word search's.

## OKF in 15 lines

A concept is a markdown file with YAML frontmatter. Only `type` is required; the rest is what capsa reads into filters and the reader. This file imports as the concept `harbor-lighthouse` of its bundle:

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

```bash
capsa lint --dir ~/notes/kb                      # 51 rules against OKF v0.3; an error means not conformant
capsa import --dir ~/notes/kb --slug kb          # every .md with a type under the directory; --exclude PATTERN leaves the rest out
capsa import --dir ~/notes/kb --slug kb --allow-secrets   # a line that looks like a secret refuses the import unless the flag is given
capsa export --slug kb --dir /tmp/kb             # the same files back, plus a generated index.md
capsa export --slug kb --dir /tmp/kb -c CURSOR -y # after changes: only what the change feed changed since the printed cursor
capsa export --slug kb --dir /tmp/kb -v -y       # … and the vectors beside the files (.capsa/vectors.jsonl.gz): an import takes them
```

Links in the generated index encode paths as OKF URI references. The concept filenames and contents keep their original bytes.

`capsa export --vectors` (`-v`) writes, beside the files, `.capsa/vectors.jsonl.gz`: the vectors the configured embeddings model made — the model, the recipe and the width are their identity. A concept is a line, with the hash of its file as the export writes it and, a chunk, the hash of the text it was embedded as. `capsa import` reads the sidecar before its indexing step and stores a vector only where the identity is its own and both hashes equal the very bytes it stored; the rest stays pending. The document's `vectors` says what was taken, kept, found stale or refused, or why nothing was (`skipped`). The files are as they were, byte for byte. The sidecar is a dot-path, which the scan, the lint and the secret gate never read, and an export without the flag keeps one that is there. A vector is 4 KB at the width 1024, about 5.5 KB in base64 before gzip. A model switch is still `capsa index`: another identity's sidecar is skipped.

`status` absent means `stable`; `draft` and `stable` are current knowledge and searchable, `deprecated` is kept for links and history. The trust tier comes from `verified` events (`human:` verifiers make `human-reviewed`, anything else `machine-confirmed`); a `verified` event that is added or changed takes the `admin` scope. Links between concepts become a graph that `memory_get` returns as neighbours. Unknown keys and types are kept as written. Plain markdown without frontmatter comes in with `--wrap`. A bundle goes in as files and comes back out as the same files: what the graph keeps is a projection — parsed properties to filter on, chunks to search, the edges between concepts, and the file verbatim to export.

### From Basic Memory

Export a local Basic Memory project into a new directory outside the project, then import that directory directly into capsa. With both CLIs installed and capsa connected to HelixDB, these commands bring in the project named `workshop`:

```sh
bm okf export ./workshop-okf --project workshop
capsa import --dir ./workshop-okf --slug workshop
```

The [handwritten OKF v0.2 example](testdata/okf-v0.2/) follows the [exporter's format](https://docs.basicmemory.com/reference/cli-reference#okf-export-commands). Searching for `sidelight` finds the footbridge reading. Its link opens the canvas hood note in another folder. All five concept files round-trip byte for byte, including the original relation types under `bm.okf_export`. capsa rebuilds the root index from the stored concepts and omits the folder indexes and the source journal. The v0.3 linter reports the older version and absent optional metadata as informational findings. A [run on 2026-12-05](https://github.com/svetlovtech/capsa/actions/runs/47546677668/job/145756751562) also imported an unmodified directory produced by Basic Memory 1.0.0. The two programs exchange Markdown files and keep their own licences, [AGPL-3.0-or-later for Basic Memory](https://pypi.org/project/basic-memory/) and [Apache-2.0 for capsa](LICENSE).

Keep the Basic Memory export for attachments. capsa preserves links in the Markdown and skips non-Markdown files such as images and PDFs. Run `capsa lint --dir ./workshop-okf` to check custom note statuses. A note flagged by `OKF-W006` is stored and omitted from default search. Open it by path with `memory_get`, or give it a current status (`draft` or `stable`) and import again to make it searchable by default.

## Tasks and the episode queue

Two things carry a meaning beyond a document ([docs/tasks.md](docs/tasks.md) has the model).

A **task** is `type: Task` with its lifecycle in the OKF `status` field and its dependencies in the extension key `x-capsa-depends-on`. Two agents that claim the same task get exactly one winner; a task never stays `in_progress` because a worker died — the lease lasts `CAPSA_TASK_LEASE_SECONDS` (900 by default), is renewed by calling `task_claim` again, and the server returns a task whose lease ran out to `open`; `task_update` closes a task as `done` or `failed`, and it also `cancel`s an open task — a claimed one by its holder alone — and `reopen`s a closed one. The board has an order: a task's `rank` is the `x-capsa-rank` of its file, or its creation's instant, and `task_claim next` takes the lowest first. A task's rank travels in its file on an export and an import, and its notes do not — a note is a node behind the task, not a part of its file ([docs/tasks.md](docs/tasks.md)). A worker says where it stopped in `task_note`; the journal's head rides the claim's answer and its count is on `task_list`. With `context: true`, `task_claim` also answers what the memory holds on the task — the concepts nearest to its title and its dependencies, at the cost of one search and no model. A lease names who holds it — a session, a harness and a machine, from the transport where they are sent; and while a lease is live, no write path changes the task but its holder's. Tasks are not current knowledge: `memory_search` and the default `memory_list` leave them out, `task_list` shows them.

The **episode queue** is what an agent remembers. `memory_remember` appends a raw note to an append-only log that nothing searches. `memory_inbox` lists the notes that wait, in groups of like ones, each next to the concepts it is nearest to — suggestions, not decisions. With `q`, `memory_inbox` finds the waiting notes by their words — BM25 over each note's text, nothing embedded for it, one page — and `memory_search` does not search the log. An agent consolidates: a write with `derived_from` citing the notes, then `memory_consolidate` marks them handled. The procedure is the skill [skills/capsa-consolidate/SKILL.md](skills/capsa-consolidate/SKILL.md); a consolidation never edits a `human-reviewed` concept and never deprecates.

### Where was I

An agent that begins a session reads where the work stood, and one that is about to lose its context writes it down: the first is the skill [skills/capsa-resume/SKILL.md](skills/capsa-resume/SKILL.md), the second [skills/capsa-checkpoint/SKILL.md](skills/capsa-checkpoint/SKILL.md).

## MCP tools

Eighteen tools on by default — four groups (`CAPSA_TOOLS`) and `memory_whoami` —, `memory_grep` in a fifth group, `literal`, when it is opted in, and `core` a name a group list holds; over Streamable HTTP at `/mcp` and over stdio (`capsa mcp`), protocol revision [2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/): a stateless core with no sessions, every answer one JSON object in `structuredContent` and as the text, with an output schema; a tool's error is an `isError` answer naming the tool and the cause. A client that opens with the legacy `initialize` handshake is answered 2025-11-25 — the SDK's backward compatibility, on the same URL — while the header and `_meta` carry 2026-07-28 ([docs/mcp.md](docs/mcp.md) §1). [docs/mcp.md](docs/mcp.md) is the contract.

| Group (`CAPSA_TOOLS`) | Tools | Scope |
| --- | --- | --- |
| `memory` — always on | `memory_search`, `memory_get`, `memory_list`, `memory_changes` | `read` |
| | `memory_store`, `memory_edit`, `memory_deprecate`, `memory_remember` | `write` |
| `consolidate` | `memory_inbox` · `memory_consolidate` | `read` · `write` |
| `tasks` | `task_list` · `task_create`, `task_claim`, `task_update`, `task_note` | `read` · `write` |
| `lint` | `okf_lint` — `write` for `fix: "apply"`, `memory_health` | `read` |
| `literal` — off by default | `memory_grep` | `read` |
| `core` — the tools every agent needs (`CAPSA_TOOLS=core`, or a token's own: `token create --tools core`) | `memory_search`, `memory_get` · `memory_store`, `memory_edit` | `read` · `write` |
| in no group | `memory_whoami` | any valid token |

What a token sees in `tools/list` is the groups the configuration enables intersected with the token's scopes: with every group on, a `read` token sees 9 tools, `read` + `write` 18, every scope 18. A Code Mode client prints the catalog into the model's context on every turn — 30 KB with every scope, 12 KB for a `read,write` token with `memory` alone ([docs/mcp.md](docs/mcp.md) §3) — so `CAPSA_TOOLS` is the lever for a memory server that is only a memory server, and a token's own groups are the lever for one agent: `capsa token create --tools core` gives a token the five tools every agent needs — `memory_search`, `memory_get`, `memory_store`, `memory_edit` and `memory_whoami` — at 4.1 KB for a `read` token and 7.6 KB for `read` + `write`, against 16.8 and 29.8 KB with every group ([docs/mcp.md](docs/mcp.md) §3a). The catalog a token sees is the installation's groups met with its own and its scopes; a token created without `--tools` sees the installation's groups, as before, and `core` is no default. A tool of a disabled group — or of one a token's own groups leave out — is unknown; a tool the scopes leave out answers with the scope it needs, and `write` does not imply `read`. No answer is larger than `CAPSA_MCP_MAX_RESULT_BYTES` (32 KiB by default): a file comes back as a window with `truncated` and `next_offset`, a search shortens the chunk texts, a page is cut with a cursor; `memory_list` with neither `limit` nor `fields` carries `path`, `type`, `title`, `status`, `version` a row on a page of over 50 rows and says `slim: true` — the other keys by `fields`, the whole row by `limit`. Paths are OKF concept ids — the bundle-relative file path without `.md` (`services/chat`).

`memory_store` is the tool for knowledge an agent must find later — named `memory_put` until 2026-12-05, a name that answers for one release with a hint to move. A new path's answer carries `near` — up to three concepts of the bundle nearest to the new one, one search of its title and description, so a writer updates instead of writing beside ([docs/mcp.md](docs/mcp.md) §6). Every write takes `expected_version` — absent is no check, `0` creates only, `n` must be the stored version. A retried write of unchanged content is a no-op success, never a conflict — but not the retry of a `0`: the concept is there by then, and the refusal is a version conflict that names the version, so the client reads it and goes on. Several agents write to one memory and every client caches what it reads; capsa sends no push. `memory_changes` is the feed: the audit log's rows since a cursor — or since a time (`since_time`, for a client that kept no cursor) — that changed a concept, a task or a bundle — fifteen kinds, listed in [docs/mcp.md](docs/mcp.md) §6 — identifiers and versions only, oldest first; a `memory_remember` and a `task_note` are rows of the audit log and not of the feed. Every write carries its audit row or does not happen. [docs/mcp.md](docs/mcp.md) §6a has the evaluation of push and the automation that works today; §6b, the consolidation.

## Quality and cost

One corpus, measured through the product (`memory_search`) on HelixDB 3.9.0 on 2026-12-05: 75 blind questions over a real OKF bundle of 898 concepts and 5,758 chunks — 70 answerable, each with one gold file, and 5 unanswerable. The metric is file-level recall (a gold file among the top-k hits) and MRR over ranks 1 to 10. The question set is not published: it references private documents. The method, the caveats and the rows of the store before the graph that each arm is set against are in [the benchmark](docs/benchmark.md).

| The product's row on the graph | R@1 | R@3 | R@5 | R@10 | MRR@10 | A call at the store, p50 | Date |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Search by words: BM25 on the engine's own index, no embeddings endpoint | 30 % | 50 % | 59 % | 67 % | 0.419 | 55 ms | 2026-12-05, [the benchmark](docs/benchmark.md) |
| Vectors, `qwen3-embedding-8b` (the default until 2026-12-06), recipe `v1` at 1024 wide — not the shipped values (`cheap`, below) — no reranker | 51 % | 74 % | 80 % | 86 % | 0.641 | 293 ms | the same |
| The same with the cross-encoder `rerank-3-lite` (opt-in) | 64 % | 89 % | 90 % | 90 % | 0.761 | 293 ms, plus the reranker's call | the same |

Also at the store, on a server keeping its graph in memory ([the benchmark](docs/benchmark.md), "The cost of one call at the store"): a page of 20 concepts 3.0 ms at p50; a write 101 ms awaited — the engine's flush interval, paid once by a request that waits for it — and 1.1 ms unawaited. Through the product, the providers' calls included, a search by vectors took 829 ms at p50 (the slowest call of that morning: 46 s, a hosted embeddings provider), reranked 1 434 ms, by words 116 ms; the vector arm is slower than it was on the store before the graph — a difference that is measured and not explained. On that store (2026-12-04) the same three rows found 80 %, 89 % and 56 % at R@5: no arm finds less on the graph ([the benchmark](docs/benchmark.md), «The store before the graph»).

**What it weighs.** The memory, CPU and disk of both servers and the latency of every tool under 1, 8 and 32 concurrent clients are in [the benchmark](docs/benchmark.md) (2026-12-05, one GitHub Actions runner, synthetic bundles of 1,000 and 10,000 concepts): capsa 16 to 37 MiB from idle to the 32-client stage, HelixDB 68 to 831 MiB; a search by words at p95 1.2 s on 1,000 concepts and 3.8 s on 10,000 under 32 clients, and a write awaited seconds at that load.

**In public.** Two test sets of BEIR, through the product on HelixDB 3.9.0 (2026-12-05; [the benchmark](docs/benchmark.md)): on NFCorpus the word search reaches nDCG@10 0.297 against the published BM25's 0.325, on SciFact 0.642 against 0.665; a small local model, `all-minilm:22m` 384 wide, reaches 0.325 and 0.671. By R@5: 61.6 % and 72.7 % by words, 64.4 % and 75.3 % by vectors. `qwen3-embedding-8b`, the default until 2026-12-06, reaches 0.411 and 0.767, the default model reaches 0.379 and 0.755, and `bge-m3` 0.333 and 0.607 (2026-12-06). They are English retrieval sets, not memory: they say where the search stands among retrieval systems, not how well it answers an agent.

**What a search costs.** No generation model is called per query: one embeddings call for the query's vector (a repeated query reuses a cached one) and a sort. With a local endpoint nothing leaves the host and nothing is billed; with a hosted one that call is — 0.003 to 0.033 USD per 1,000 queries for `qwen3-embedding-8b`, the default until 2026-12-06, in two runs that differ ten times for a reason not measured ([docs/design.md](docs/design.md)). The optional reranker adds about $0.00014 a query with `rerank-3-lite` ([the benchmark](docs/benchmark.md), 2026-12-04, on the store before the graph). Embedding the benchmark's 5,758 chunks once cost 0.006–0.033 USD through a hosted provider that day; a local embeddings endpoint keeps every text on the host, and a hosted one sees every chunk, every waiting episode and every query in plaintext.

**The presets — quality × price × latency.** A preset is a named choice of an embedding recipe, a model and its width, and a reranker or none. On the graph, the same 75 questions — [the benchmark](docs/benchmark.md), 2026-12-05, every number there with its run:

| Preset | What it is | R@5 / MRR@10 on the graph | USD per 1,000 searches | p50 / p95 |
| --- | --- | --- | --- | --- |
| `local` | a local model; nothing leaves the host, nothing is billed | not measured through the product | 0 | not measured |
| `cheap` | recipe `v2` (the default), the default model (`pplx-embed-v2`) at 1024 wide — the default — no reranker | 84.3 % / 0.701 | 0.04 | 0.68 s / 0.91 s |
| `best` | recipe `v1` of the former default `qwen3-embedding-8b` with `rerank-3-lite` — measured on that model; the reranker is not measured over the default model | 90.0 % / 0.761 | 0.14, plus the query's embedding | 1.4 s / 9.5 s |

`best` is the highest recall measured, whatever it costs — an arm with the cross-encoder, which is not adopted: it stays opt-in and off by default. `cheap` is the default's arm, and its rule is read among the first eight distinct files of an answer: the arm that finds within one question of the best measured cut, 64 of 70 against 65, at the lowest latency of the line-up (679 ms at p50), with weights small enough to run on a CPU. Among the first five the default is three questions behind (59 against 62). The page the tool answers by default is eight distinct files whenever the answer has them — one chunk of a concept among its first eight hits — the cuts of the table are read from answers of fifty hits, whose pool (`limit × 4`) is wider than a page of eight asks and is re-scored on its own, so the default page's own figures are not measured: its cut at eight is neither the table's nor bounded by it; under the rule before it such a page held as few as three distinct files, and was not measured either. It is not the least expensive arm a token: `qwen3-embedding-8b` lists at 0.01 USD per 1M against 0.02. **The values capsa ships with are `cheap`'s.** The recipe is `v2` since this change: a stored installation runs `capsa index` once — until then every stored vector is another identity's and is not ranked, and `capsa doctor` names the count. **Among the first eight distinct files the rule is met**: among the first five the default finds R@5 84.3 % and MRR@10 0.701 where `qwen3-embedding-8b` finds 88.6 % and 0.739 — one question won and four lost of 70 — and the owner's ruling of 2026-12-07 keeps it: at that cut no measured arm is ahead of it by more than one question ([the benchmark](docs/benchmark.md), «The first eight distinct files»). An installation stored under another model, width or recipe opens under the ones it was built with (`CAPSA_EMBEDDINGS_MODEL`, `CAPSA_EMBEDDINGS_DIM`, `CAPSA_EMBEDDINGS_RECIPE`), and `capsa index` makes its vectors again. A vector's identity carries no width at 1024 (the page says why). The table's figures for `qwen3-embedding-8b` are measured at 1024 wide. What the narrower width moves, measured on `qwen3-embedding-8b`: a vector is half the bytes — 11.8 MB for the benchmark's 5,758 chunks against 23.6 MB — and the store's search answers 28 % faster at p50; the resource benchmark ran at 1024. Measured for no preset but one number since: the price per 1M tokens written (0.0108 USD for `qwen3-embedding-8b` and 0.020 for `pplx-embed-v2`, [the benchmark](docs/benchmark.md); before that an import of those chunks cost 0.006–0.033 USD) and the latency of `v2` at 512.

**The embedding model.** The line-up of 2026-12-05 through the product, seven models on the graph, each on a server of its own ([the benchmark](docs/benchmark.md)): `qwen3-embedding-8b`, the default until 2026-12-06, found most on every cut (88.6 % at R@5, MRR@10 0.739) and no model gained a question over it; the alternatives are `google/gemini-embedding-2` (85.7 %, twenty times the price per 1M tokens), `perplexity/pplx-embed-v2-context-0.6b` (84.3 %, twice the price, the fastest arm of the day: 165 s for the corpus against 350 s, 679 ms against 891 ms at p50) and `bge-m3`, the open reference (82.9 %, `qwen3-embedding-8b`'s price). **The default is `pplx-embed-v2` since 2026-12-06**, by the owner's decision of 2026-12-06: its weights are open under MIT, so the same model runs on a host of one's own and nothing leaves it — the hosted service and the local weights give the same vectors to a cosine of 0.997 at the median and miss the same six of nine questions of the probe; through OpenRouter a query costs 0.68 s at the median, and a million tokens about 0.02 USD. **One configuration is recommended — the shipped values, nothing to set**: the default model at 1024 wide, the model's own, under recipe `v2`. The width stands on three corpora: on the benchmark at 512 no cut finds more — the first place is lost on seven questions of 70 and won on none; in public, 1024 against 512, nDCG@10 is 0.379 against 0.369 on NFCorpus and 0.755 against 0.756 on SciFact — where the two widths do not differ. A search is about a fifth faster at 512, at the same price a token. On this benchmark it finds 84.3 % at R@5 and MRR@10 0.701 against the former default's 88.6 % and 0.739 — one question won and four lost of 70. A hosted endpoint sees every text in plaintext: `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` is a request to the providers, not a guarantee (SECURITY.md).

**The price in four units.** The units a buyer can set beside a billing page. capsa's column is its own client's usage, each figure with its run; the other is what Supermemory's billing page says it meters, read on 2026-12-05 — its claim, not a measurement ([supermemory.ai/docs/overview/billing](https://supermemory.ai/docs/overview/billing)). List prices, USD.

| The unit | capsa, measured | Supermemory, as its page bills |
| --- | --- | --- |
| 1M tokens written | **0.010–0.040**: the embeddings' bill and nothing else — 218 tokens a chunk under recipe `v1`, 1.26 M for the benchmark's 5,758 chunks, 0.0126 at the cheapest route (2026-12-05, through one hosted router: 0.010 USD per 1M on three providers, 0.040 on a fourth). **0** with a local endpoint. | **5** for text, **10** for rich content — a model reads the document and extracts the memories; **1** and **2** on its «SuperRAG» path, which only chunks, embeds and indexes. |
| 1,000 searches | **0.003–0.033** in two runs that differ ten times for a reason not measured ([docs/design.md](docs/design.md)); **0.0005** is the arithmetic of a measured query — 52 tokens at 0.010 USD per 1M (2026-12-05). **0** with a local endpoint. | **0.005** — the page read again on 2026-12-06 |
| 1,000 operations | A rerank is opt-in: **0.14** with `rerank-3-lite` ([the benchmark](docs/benchmark.md), 2026-12-04, on the store before the graph). A consolidation pass is the agent's bill, not capsa's: **52** per 1,000 episodes at list price — one completed pass, Claude Code on sonnet-4-5 over the 29 episodes of a conversation of LoCoMo 10, 389 s and 56 calls for 1.52 USD (2026-12-05) — and what that pass bought the search was not shown. | **0.10**: an instant extraction, a query rewrite, a rerank, an aggregation. |
| The same write again | **0**, of an import already indexed: an unchanged concept is not written and nothing is embedded — the 58 files of this documentation imported a second time: 58 unchanged, 0 embedded (2026-12-05). A second import still embeds what the first left pending, once an endpoint is set (`--index`, on by default). | **0** for an identical document under the same `id`; a new `id` is a new document, billed whole. |

The path without a model is a fifth of the price there — 1 USD against 5 per 1M tokens — and the only path here. A search is priced alike: Supermemory's 0.005 USD per 1,000 sits inside capsa's spread. The difference is in the write, and in what a write does there. **The comparison is honest for a write and says nothing of the rest:** what their memory path does to a document — facts, a profile, a graph — nobody does here at any price of capsa's; an agent that wants it does it in its own context, for its own tokens (the row of the operations). And a write is paid in time as well: a memory that runs a model on every write pays seconds for it — Helixir documents 12 s an `add_memory` (34.7 s before its v0.2.2; `doc/design-rationale.md` §3.10 in its repository, read on 2026-12-05) — where a `memory_store` is 22 ms awaited at p50 with the flush interval the compose file sets (70 ms at the engine's default; [docs/helixdb.md](docs/helixdb.md), section 6 — a put and its flush, through `/mcp`; the record names no embeddings endpoint), and no generation model is called on any path. An embeddings model is: with an endpoint configured, a changed concept has its chunks embedded inside the write, which waits for that call — and stands when it fails, the chunks left pending.

## Security

capsa stores plaintext, and **is as safe as the one HelixDB server that holds it.** The concepts, their chunks and vectors, the episodes, the tokens' hashes and the two logs are that server's data, in the clear: anyone who can reach the server reads everything. The encryption in play is the disk's and the backups'. [SECURITY.md](SECURITY.md) has the threat model, the exact property lists and how to report a vulnerability.

### The server's protection

Each of these is a setting of the server's or of its host's; [docker-compose.yml](docker-compose.yml) is the smallest example.

- **Loopback or a private network** for the server: reachable from the host capsa runs on and nowhere else. It has no authentication of its own — never expose it. capsa's own `CAPSA_HTTP_ADDR` is loopback by default.
- **An authenticating proxy** where the server must leave the host: its bearer key is `CAPSA_HELIX_API_KEY`, with TLS between capsa and the server — the connection carries the knowledge in the clear.
- **A data directory that persists** — `HELIX_DATA_DIR`, a volume. A server without one loses everything at its stop; `capsa doctor` warns while it sees one.
- **An encrypted volume** for that directory — LUKS, or a provider's disk encryption. It protects the drives when they are stolen; it does nothing while the file system is mounted.
- **Encrypted backups.** A copy of the data directory is the knowledge base itself, in the clear. `capsa export` writes a bundle as plaintext markdown — treat the directory as you treat the server's data.
- **Telemetry off** (`HELIX_TELEMETRY_LEVEL=off`, as the compose file has it).

[Run the hardening recipes](docs/hardening.md) to configure an authenticating TLS proxy, check a versioned and encrypted S3 bucket, and restore an encrypted backup into a fresh server — each one run as written on 2026-12-05, with what it printed.

### A copy of the data

The engine has no backup of its own. **A copy of the server's data directory is the knowledge base** — everything the one server holds: the concepts with their chunks and vectors, the episodes, the tokens, the users and the sessions of the console's login, and the two logs. `capsa export` carries the concepts alone; an episode, a token or a log line has no export. In the [compose file](docker-compose.yml) the data is the named volume `helixdata` of the `helix` service (`<project>_helixdata` to Docker — `docker volume ls` names it). A copy is the stopped writer and one archive:

```bash
docker compose stop helix        # everything the server holds is on the volume once it has stopped
(umask 077 && rm -f helixdata.tgz.new && docker run --rm -v <project>_helixdata:/data alpine tar -C /data -czf - . > helixdata.tgz.new) && mv helixdata.tgz.new helixdata.tgz
docker compose start helix       # the archive is the knowledge base in the clear: keep it encrypted
```

The archive is written by the host's shell under a restrictive umask: `0600`, the operator's own. Made inside the container it comes out `0644` and root's, and every other local user reads the whole knowledge base off it (both measured on 2026-12-06, on a scratch volume). It is made under a new name and moved over the old one only when the run has succeeded: a run that fails leaves the previous archive as it was and a partial `helixdata.tgz.new`, which the next run removes first.

A restore is the same stop, the archive read through first, the volume emptied with the archive unpacked into it, and the start. The read comes before the removal on purpose: an archive that is missing or damaged stops the chain there, and the volume is left as it is. The start hangs on the restore's exit status: an unpacking that fails after the removal — a volume that ran out of room — leaves the server stopped on a volume that holds part of the archive, never serving it. The archive is still there: free the cause and run the line again, or take [the route of a fresh volume](docs/hardening.md).

```bash
docker compose stop helix
docker run --rm -v <project>_helixdata:/data -v "$PWD":/backup alpine sh -c 'tar -tzf /backup/helixdata.tgz > /dev/null && cd /data && find . -mindepth 1 -delete && tar -xzf /backup/helixdata.tgz' && docker compose start helix       # then `capsa stats`: the bundles are back; and search for something you know is in there
```

**A copy does not hold the configuration.** The embeddings endpoint, the model, the recipe and the width (`CAPSA_EMBEDDINGS_RECIPE`, `CAPSA_EMBEDDINGS_DIM`) and the reranker are capsa's settings, not the server's data — and so is every token's secret: the copy carries its hash, the client carries the secret. Keep the settings beside the archive (`capsa config export`) and bring the model, the recipe and the width back with it — under Compose by writing them into the `.env` next to the compose file, which passes all three to the container. And **a restored copy answers by meaning only under the identity its vectors were made with — the model, the recipe and the width**: a chunk records the identity of its vector, a vector of another identity is never ranked, and it waits as pending until `capsa index` makes it again — the word search needs no model and answers at once. The model's name alone is not the identity: a graph stored `v1` and 1024 wide and restored under a new installation's defaults (`v2`, 1024) has its vectors of another recipe, unranked until `capsa index` makes them again; a graph stored at another width has its vector index, built at another width, refused at start and never dropped — it opens under the model and the width it was built with ([`CAPSA_EMBEDDINGS_DIM`](#configuration)). [The hardened recipe](docs/hardening.md) does the same with an encrypted archive and a fresh volume.

Run on 2026-12-05, in two halves. The archive-and-restore lines, with a scratch volume in place of `<project>_helixdata`: 392 files back identical, the owner of every one kept. The round on the pinned server, run as a process with its data directory named — not through compose: a public bundle of 58 files imported, its ten questions answered and kept, the server stopped and its data copied, the bundle deleted over the admin API, the server stopped again and the copy put in place of its data. `capsa stats` gave the bundle back with its 536 chunks indexed and its token counted; the ten questions answered the same, and `capsa eval compare` against the kept answers exited 0 with no rank changed — by vectors and by words.

The two lines changed after a review — the archive made by the host's shell, the archive read before the restore removes anything — were run again on 2026-12-06 on a scratch volume holding four entries: the archive `0600`; with no archive and with a truncated one the chain stopped at the read and the four entries stayed; with the good one, on an emptied volume, the four came back with their modes and their owners. Changed once more after a review — the archive under a new name, moved over the old one when the run has succeeded; the start hanging on the restore's exit status — and run again on 2026-12-06: a run that failed left the previous archive as it was and the partial new one `0600`; a truncated archive stopped the chain at the read with the four entries in place; a volume too small for its archive stopped it at the unpacking, the start not reached; the good archive brought the four back and reached the start.

That is the whole of it: no key, nothing to rotate — and every backup is the knowledge base in the clear unless its cipher is on.

### Security model in ten lines

1. **As safe as the one HelixDB server that holds it.** capsa stores plaintext and has no encryption. Harden the server and encrypt the backups ([the recipe](#the-servers-protection)).
2. The structure is in the clear — paths, types, tags, statuses, bundle titles and the link graph.
3. The vectors are plaintext: a function of the text. Embedding inversion reconstructs part of a chunk's text (the measured rates are in [SECURITY.md](SECURITY.md); nothing has been measured on `bge-m3`, Qwen3-Embedding or Russian). Treat a stored vector as the text it came from.
4. The capsa process works with plaintext in memory: anyone who can run code as that user reads the knowledge and reaches the server as capsa.
5. The embeddings provider sees every chunk, every episode while it waits and every query in plaintext — the first endpoint and the fallback alike; the reranker, when on, sees the query and the best chunk of each of its candidates. `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` is a request to the providers, not a guarantee. A local endpoint keeps the text on your host.
6. capsa calls no model — not in retrieval, not in consolidation. A consolidation never deprecates and never edits a `human-reviewed` concept: a write that cites episodes onto one is refused. A `verified` event is an admin's to write.
7. Anyone with a valid token reads plaintext: tokens are the access control. A token is `mem_` plus 32 random base64url characters, shown once and stored as a hash; no default token exists — the first is minted with the CLI.
8. Scopes are `read`, `write` and `admin`, with an optional bundle restriction that holds in every search mode and on every read and write: a foreign bundle answers 404 on reads, 403 on writes. A bundle-restricted admin token sees its bundles only — the routes of the whole installation answer 403. The console's session cookie is a token's equal on the admin API alone — the `admin` scope, no bundle restriction, a loopback peer — and `/mcp` reads no cookie.
9. The server speaks plain HTTP on loopback and has no TLS: expose it only behind a TLS reverse proxy. JSON bodies are capped at 4 MiB; nothing is rate limited but the console's login (four failures of one login or one peer in a minute: 429 for the rest of it).
10. No setting takes a key — there is none to give: every copy of the data is the knowledge base in the clear unless its cipher is on.

## Configuration

Settings come from the environment with the `CAPSA_` prefix and, when it exists, from a `.env` file in the working directory: **the file wins** (`ENV_FILE` names another file). Validation is at load: a wrong value is an error at start, not a silent fallback. The table is [`.env.example`](.env.example) with the reasoning; `capsa config show` prints every setting in effect, secrets masked.

| Variable | Default | Meaning |
| --- | --- | --- |
| `CAPSA_HELIX_URL` | none (required) | The HelixDB server capsa talks to, `http://127.0.0.1:6969` for the one the compose file runs. It holds the whole knowledge base in plaintext: when capsa and the server are not on one host, put TLS in front of it or tunnel the connection. Masked wherever capsa quotes it: an address may carry a password. |
| `CAPSA_HELIX_API_KEY` | *(empty)* | The bearer key of an authenticating proxy in front of the server; empty for a server reached directly. |
| `CAPSA_HTTP_ADDR` | `127.0.0.1:8116` | Where the server listens. Loopback by default: expose it deliberately, behind TLS. |
| `CAPSA_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `CAPSA_LOG_FORMAT` | `text` | `text` for a terminal, `json` for a log pipeline. |
| `CAPSA_EMBEDDINGS_BASE_URL` | *(empty)* | An OpenAI-compatible `/embeddings` base, any provider ([embeddings](#embeddings)). **Empty turns vector search off: the words alone answer** (`mode: fts`). |
| `CAPSA_EMBEDDINGS_API_KEY` | *(empty)* | Bearer key for a hosted provider; empty for a local endpoint. |
| `CAPSA_EMBEDDINGS_MODEL` | `perplexity/pplx-embed-v2-context-0.6b` | The default whatever the endpoint is: set it for a local provider, or to reopen a graph stored under another model — it opens under the model it was built with, and `capsa index` makes its vectors again. Recorded **per chunk** with every vector: a model switch is this variable changed and `capsa index` run, and a vector of another model is never ranked. |
| `CAPSA_EMBEDDINGS_DIM` | `1024` | The width of the model's vectors, from `64` to `4096`: what the provider is asked for and the width the vector index is built at — the default model's own. Set it to reopen a graph stored at another width: it opens under the width it was built with, and `capsa index` makes its vectors again. A vector's identity is the model, the recipe **and** the width — none at 1024, the width every graph had before this was a setting. **A graph that holds vectors cannot take an index of another definition**: one built at another width or by another model opens under `CAPSA_EMBEDDINGS_MODEL` and `CAPSA_EMBEDDINGS_DIM` as it was built, or starts again on a fresh graph and `capsa import` — the start's refusal names both. A fresh server, or one whose vectors are the configured width, is fine. |
| `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` | *what the named model needs* | Unset: a model of the Qwen3-Embedding family gets Qwen's instruction before every query, any other model gets none — `bge-m3` needs nothing set, and the default model needs nothing either: it adds its own. An explicit value is sent as written; an explicitly empty one sends none. |
| `CAPSA_EMBEDDINGS_DOC_PREFIX` | *(empty)* | Put before every document text (e5 wants `passage:`). |
| `CAPSA_EMBEDDINGS_INPUT_TYPE` | `true` | Sends `input_type: query\|document` with each request; set `false` for a provider that rejects the field. |
| `CAPSA_EMBEDDINGS_FALLBACK_URL` | *(empty)* | A second `/embeddings` base, asked once when the first fails in a way that can change (a connection error, a timeout, a rate limit, a server error; a 4xx is final). It must serve **the same model** — it is sent the first one's model name, dimensions and prefixes — under its own key. It sees every text the first one does, in plaintext. |
| `CAPSA_EMBEDDINGS_FALLBACK_API_KEY` | *(empty)* | The fallback endpoint's key; empty for a local one. |
| `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` | `30` | How long one embeddings request gets, in seconds; at least 1, both endpoints. A request that runs out of it is split in halves down to one text — a local model on a CPU answers a few chunks where it cannot answer a batch of 64. |
| `CAPSA_EMBEDDINGS_DATA_COLLECTION` | *(empty)* | `deny` sends `provider.data_collection: deny` with every embeddings call — OpenRouter only, which then routes the text only to providers that do not collect user data. **A request to the providers, not a guarantee.** Empty for any other endpoint; with a fallback endpoint set, the second must accept the field too. |
| `CAPSA_EMBEDDINGS_RECIPE` | `v2` | What text a chunk is embedded as. The default is `v2`: the concept's title before the chunk's text. `v1` is the section's breadcrumb and the chunk's text — set it to reopen a graph stored under `v1`: it opens under the recipe it was built with, and `capsa index` makes its vectors again. A vector's identity is the model **and** the recipe — switching it makes every vector again at the next index pass, and the old ones are not ranked meanwhile. Measured on the graph, `v2` finds 88.6 % R@5 against 80.0 % ([the benchmark](docs/benchmark.md)). |
| `CAPSA_FTS_NORM` | `0` | The word search's opt-in normalisation. `1`: a chunk's heading and text are stored normalised — lower case, `ё` → `е`, a Russian word reduced to its stem, an identifier as it is — under a BM25 index of its own, and `mode: fts` reads it, the query made the same way. A chunk stored before it was turned on gets its normalised text from `capsa index`. `0`: the engine's own index over the text. |
| `CAPSA_INDEX_INTERVAL_SECONDS` | `120` | How often the worker embeds the chunks and the episodes left pending and returns `in_progress` tasks whose lease ran out to `open`. |
| `CAPSA_TASK_LEASE_SECONDS` | `900` | How long a claim holds a task; must be greater than 0. The server's clock decides when a lease has run out. |
| `CAPSA_QUERYLOG_RETENTION_DAYS` | `30` | How long the query log keeps a logged search. The server's worker folds the log into the statistics' counters — a page of 1,000 rows each pass, at start and every `CAPSA_INDEX_INTERVAL_SECONDS` — and deletes the folded rows older than this, at start and then about once an hour; the statistics keep what was counted, and a row no fold counted is never deleted. `0` keeps every row (the fold still runs); at most 3650. |
| `CAPSA_INSTRUCTIONS_FILE` | *(empty)* | A file whose text replaces the MCP server's built-in instructions. Empty: the built-in text. At most 16 KiB. |
| `CAPSA_MCP_MAX_RESULT_BYTES` | `32768` | No MCP answer is larger than this as JSON; a longer one is cut and says so. At least 1024. |
| `CAPSA_TOOLS` | *(empty: all four)* | The MCP tool groups exposed, comma-separated: `memory`, `consolidate`, `tasks`, `lint`, and `core` — the five tools every agent needs, which narrows `memory` to them. `memory` is always on unless the list names `core`; an unknown name is refused at start. A token's own groups (`token create --tools`) are met with these. The fifth group, `literal` — `memory_grep`, a literal search: the lines that hold a string as written — is off by default: an empty list is every group but it, and a list names it (`memory,consolidate,literal`) to turn it on. |
| `CAPSA_RERANK_BASE_URL` | *(empty)* | Optional reranker endpoint, any provider with an HTTP `/rerank` route. Empty: no reranking ([reranking](#reranking-optional)). |
| `CAPSA_RERANK_API_KEY` | *(empty)* | Key for a hosted reranker; empty for a local one. |
| `CAPSA_RERANK_MODEL` | *(empty)* | The reranker's model name, as the provider spells it. |
| `CAPSA_RERANK_API` | *inferred from the host* | Request shape: `generic`, `voyage` or `cohere`. Inferred: OpenRouter, Jina, vLLM and TEI become `generic`; `api.voyageai.com` `voyage`; `api.cohere.com` `cohere`. |
| `CAPSA_RERANK_CANDIDATES` | `20` | How many concepts the reranker sees: the best chunk of each. |
| `CAPSA_RERANK_MIN_SCORE` | `0` (off) | Drop reranked candidates below this relevance; `0` keeps everything the provider scored. |

Three more variables, not server settings: `ENV_FILE` (another env file than `.env`), `READINESS_ADDR` (what `capsa ready` probes) and `CAPSA_TOKEN` (the token `capsa mcp` acts as). No `CAPSA_*` variable takes a key: there is none to give. The tests find their server through `HELIX_URL` and `HELIX_BIN` instead ([development](#development)).

### Embeddings

Any OpenAI-compatible `/embeddings` endpoint works; the model must produce vectors of the configured width (`CAPSA_EMBEDDINGS_DIM`, 1024 by default). The `dimensions` parameter is sent; an endpoint that ignores it and answers with the model's own width is refused by name — then set `CAPSA_EMBEDDINGS_DIM` to that width (`bge-m3` and `qwen3-embedding:0.6b` are 1024; whether Ollama honours `dimensions` is not verified).

| Provider | `CAPSA_EMBEDDINGS_BASE_URL` | `CAPSA_EMBEDDINGS_MODEL` | Key |
| --- | --- | --- | --- |
| OpenRouter | `https://openrouter.ai/api/v1` | `perplexity/pplx-embed-v2-context-0.6b` (the default) | yes |
| Ollama, native or Docker | `http://127.0.0.1:11434/v1` with native capsa. Use `http://host.docker.internal:11434/v1` for Ollama on the Docker Desktop host, or `http://ollama:11434/v1` for an Ollama service named `ollama` on the same Compose network. [Docker networking](https://docs.docker.com/compose/how-tos/networking/), checked 2026-12-06. | `bge-m3` or `qwen3-embedding:0.6b` | no |
| Text Embeddings Inference | `http://127.0.0.1:8080/v1` | whatever TEI serves | no |
| OpenAI | `https://api.openai.com/v1` | `text-embedding-3-small` or `-large` | yes |

A local endpoint keeps every chunk text, every waiting episode and every query on your host; a hosted one sees them — both endpoints, when a fallback is configured.

### Reranking (optional)

With `CAPSA_RERANK_BASE_URL` set, `memory_search` sends the best chunk of each of its first `CAPSA_RERANK_CANDIDATES` concepts to a cross-encoder, which scores each against the query, and returns them in its order — over the vectors (`mode: vector+rerank`) or over the word search (`mode: fts+rerank`): the reranker re-orders whichever mode answered. `CAPSA_RERANK_MIN_SCORE` drops the candidates scored below it. A failing reranker never fails the search: the answer keeps its own mode's order, and `fallback_reason` names the failure. **Ollama has no rerank endpoint**: a local reranker is TEI or vLLM. On the benchmark it takes the vectors from 80 % to 90 % R@5 ([quality and cost](#quality-and-cost)); it is a second provider that sees the query and the candidate texts in plaintext.

## CLI reference

Cobra: flags take two dashes, with a one-letter shorthand where listed. Every command reads the `CAPSA_*` settings. Output is indented JSON on stdout; diagnostics go to stderr. Exit codes: `0` success, `1` failure, `2` usage error. Every command that opens the store ensures the graph's indexes first — a missing one is built — so `import` works before the server has ever started.

| Command | Flags | What it does |
| --- | --- | --- |
| `capsa` | none | Prints help. |
| `capsa serve` | none | The server: the graph's indexes ensured, then `/mcp`, `/api/admin`, `/admin/`, `/healthz`, `/readyz`, and the worker — at start and every `CAPSA_INDEX_INTERVAL_SECONDS`: the lease janitor and the query log's fold always — its retention prunes it at start and then once an hour —, the pending chunks and the waiting episodes when there is an embeddings provider. |
| `capsa ready` | none | Probes `/readyz` of a running server; the container healthcheck. Loopback only (`READINESS_ADDR` overrides). |
| `capsa doctor` | `--fix` (accepted; adds nothing — a missing index is built with or without it) | The HelixDB server as every process of capsa will use it: reached and ready, its mode, its storage, the graph's indexes and what its own diagnostics report. A `warn` status leaves `ready` true and names what to run — a server that keeps every write in memory only, a query without its index. A query shape of the server's diagnostics that read a whole label is `ok` when it is one of capsa's own listed reads, with its reason, and a `warn` that keeps the engine's lines otherwise. A filter the engine names as scanning without an index is a `warn` that keeps the engine's lines too: one whose label and property the contract indexes names the index and what builds it, any other names nothing to run. A server that does not answer, or an index with another definition (refused, never dropped), makes `ready` false and exits 1. |
| `capsa init` | `--home` (default `~/.config/capsa`), `--docker`, `--helix URL`, `--http-port` (default 8116), `--helix-port` (default 6969), `--local-embeddings`, `--login`/`-l`, `--password-stdin`/`-p`, `--client`/`-c`, `--transport`/`-t`, `--apply`/`-a`, `--bundle`/`-b DIR`, `--slug`/`-s`, `--exclude`/`-e PATTERN` (repeatable), `--wrap`/`-w`, `--allow-secrets`, `--yes`/`-y` | From nothing to a working capsa, on a host (in a container: exit 2). The home's env file (`.env`, mode `0600`) is written first — every later command on the host is given `ENV_FILE=<home>/.env` — with the addresses it needs and the `CAPSA_EMBEDDINGS_*` settings of init's own environment as they were: a key reaches no flag and no output. `--docker` (the default when `docker` is on the PATH and its daemon answers; neither possible is a usage error naming the two flags) writes the two compose files out of the binary and runs `docker compose -p <the home's project — its name and eight hex digits of its path, `server.project` in the document> -f compose.yaml -f docker-compose.host.yml up -d`, then waits for `/readyz` on loopback — `ready`'s own probe, bounded at two minutes, a line every ten seconds. `--helix URL` starts nothing: the server is waited for through the configuration, and a systemd user unit for `capsa serve` is written — enabled by nobody, the summary names the commands. Then, through the service: the console's login (`--login`, default the OS user's name; the password read with `-p`, typed twice at a terminal, or generated without one — shown once) and two tokens, `admin` (`admin`) and `agent` (`read,write`), shown once; `--client` hands the agent token's entry to the client ([connect an MCP client](#connect-an-mcp-client); a stdio entry points it at the home's env file), `--apply` runs the client's own command; `--bundle` and `--slug` import a directory through `capsa import`'s door — the excludes, the lint's five rules, the secret gate (`--allow-secrets`). One JSON document: the home, the server, the login, the tokens, the client's entry, the import, and the step it stopped at when one fails (exit 1, everything before it standing); on stderr, for a person: the console, the login, what is not there yet, and the next command. A home that holds an env file is refused (exit 1) unless `--yes`: the file is kept as `.env.<the moment>.bak` and written again, `up -d` runs, and the login and the tokens that exist are kept — the document says so —, a setting that stood in the old file alone (an endpoint, a server's key) is written again, and a compose file or a user unit that is no longer the binary's is written over — it is kept otherwise, and named in the document (`server.kept`). The import runs before the client's step; the address of a server is printed without its password. |
| `capsa token create` | `--name`/`-n`, `--scopes`/`-s` (default `read`), `--bundles`/`-b` (slugs; empty = all), `--client`/`-c`, `--transport`/`-t` (`http`, the default; `stdio`), `--url`/`-u`, `--tools`/`-g` (the token's own tool groups: `core`, `memory`, `consolidate`, `tasks`, `lint`, `literal`), `--apply`/`-a` (with `--client`: run the client's own command to add the entry) | Creates a token; the secret is shown once. `--tools` narrows the catalog this token is shown to the groups it names, met with the server's `CAPSA_TOOLS` — `--tools core` is the five tools every agent needs, 4.1 KB for a `read` token; without it the token sees the server's groups. The groups are answered at creation and carried by the tokens listing (`tool_groups`); they are set at creation alone — revoke and create again to change them. With `--client` the answer also carries the client's entry for this token ([connect an MCP client](#connect-an-mcp-client)); a stdio entry needs an env file in use (`ENV_FILE`). With `--apply` and `--client opencode`, `claude-code` or `codex` the client's own command adds the entry, the token kept out of the command line and of the file behind a reference to `CAPSA_TOKEN` (Codex over stdio takes it in the command's arguments, and the answer's note says so); the answer carries `applied` — the command as run, its exit code, the variable to set — and exits 1 when the client is not on `PATH` or fails, the entry still printed. |
| `capsa token revoke` | `--name`/`-n` | Revokes the token with that name. |
| `capsa user add` | `--login`/`-l` (required; 1 to 64 bytes of letters, digits, `.`, `_`, `@` and `-`, stored in lowercase), `--password-stdin`/`-p` | Makes a user of the console. The password (8 to 1024 bytes) is asked twice from the terminal with no echo, or read from the first line of the standard input with `-p`; it rides no flag and reaches no output. A standard input that is not a terminal is refused with the way out. The server is reached before the password is asked. The answer carries the login and, for the first user, a `note` with the console's address. Audited as `cli:user`. |
| `capsa user list` | none | The logins and their dates, never a hash. With no user one line on stderr says how the first is made. |
| `capsa user passwd` | `LOGIN`, `--password-stdin`/`-p` | Replaces the password; the user's sessions live on. |
| `capsa user disable` | `LOGIN` | Closes the door to the user; the answer counts the sessions deleted in the same call. |
| `capsa user enable` | `LOGIN` | Opens it again. |
| `capsa import` | `--dir`/`-d` and `--slug`/`-s` (required), `--index`/`-i` (default true: embed the chunks left pending), `--prune`/`-p` (remove the concepts the directory no longer holds), `--wrap`/`-w` (plain markdown becomes concepts with synthesized frontmatter), `--exclude`/`-e PATTERN` (repeatable), `--yes`/`-y`, `--allow-secrets` | Stores a bundle directory. The directory's sidecar (`.capsa/vectors.jsonl.gz`, from `capsa export --vectors`) is taken before the indexing step when its identity is the configured one: the document's `vectors` carries `taken`, `kept`, `stale` and `refused`, or `skipped` with the reason. Unchanged concepts are left alone, and **a claimed task is left alone** (`claimed_left` in the document, exit 0). One JSON document: the counts and the linter's — `errors`, `warnings` and `top_rules`, the five rules most of the findings come from — which never block the import; after it one line on stderr says the same (`lint: … errors, … warnings — they do not block the import; the five rules with the most: …; capsa lint --dir prints them all`), and a clean import prints nothing there. A chunk the model cannot take stays pending and is counted `failed`. **`--exclude`** leaves what its patterns name out of the directory as capsa reads it — a name at any depth, a directory with its tree, `*` not crossing `/`; an excluded file is never linted and never stored, and the document counts the files as `excluded`. **With `--prune` it needs `--yes`**: an excluded path is not in the directory as capsa reads it, and prune would delete its concepts — exit 2 without `--yes`, with it they are pruned. **A line that looks like a secret refuses the import** (`CAPSA-W007`: a key by its vendor's prefix, a private key, a JWT, a value assigned to a secret's name): exit 1 before anything is written, each finding on stderr as `path:line (the kind)`, never the value — capsa stores plaintext and sends the text to the embeddings provider. `--allow-secrets` stores the directory as written and the document counts the findings it let through (`secrets_allowed` — in plain Markdown too, which is stored only with `--wrap`). |
| `capsa export` | `--slug`/`-s` and `--dir`/`-d` (required), `--yes`/`-y`, `--since`/`-c CURSOR`, `--vectors`/`-v` | Writes a bundle back as the files it imported, plus a generated `index.md`, and prints `cursor` — the head of the change feed, read before the files. A non-empty directory is refused — exit 1, nothing written — unless `--yes`. The files are plaintext. With `--since CURSOR` — the `cursor` of an earlier export — the directory of that export gets only what the change feed changed since (that directory is never empty, so it takes `--yes`): each concept as it is stored now, a file already there with the same bytes left alone, a deleted concept's file removed, `index.md` made again; the document prints the new `cursor` with `changed`, `written` and `removed`. Measured on the eval corpus (898 concepts, 7.0 MB; 2026-12-06): after ten changes `--since` wrote 10 files, 75 KB, in 0.13 s — a whole export of the same bundle took 0.95 s — and the folder came out byte for byte as a whole export's. With `--vectors`, also the sidecar `.capsa/vectors.jsonl.gz` beside the files — whole, even with `--since`: the vectors the configured identity made; the document's `vectors` says how many it wrote. Without an embeddings model the flag is a usage error (exit 2) naming the setting. |
| `capsa lint` | `--dir`/`-d` or `--slug`/`-s` (one of them), `--format`/`-f` (`text`, the default; `json`; `sarif`), `--rules`/`-r`, `--strict`, `--fix`, `--yes`/`-y`, `--exclude`/`-e PATTERN` (with `--dir`; repeatable) | Checks an OKF bundle — a directory, no server needed, or a stored bundle — against OKF v0.3, the Task model and capsa's hygiene: 51 rules, an error being non-conformance only (`capsa lint --rules` prints them). `--fix` without `--yes` is a dry run that exits 1 when something would change; with `--yes` it writes. The text report of either ends with its hygiene — the counts, the same by folder, type and writer, the unknown keys most used and the most wanted targets; a stored bundle's adds the backlog, a directory's says there is none — and the JSON carries them under `hygiene`. **`--exclude`** leaves what its patterns name out of a directory — the lint and its hygiene read the same scan, and a `--fix` offers nothing for an excluded file; the patterns are `capsa import`'s, and with `--slug` the flag is a usage error (a stored bundle has no directory). [docs/lint.md](docs/lint.md). |
| `capsa index` | none | Embeds every pending chunk — one a write left, or one whose vector another model made. Prints `{"embedded": M}` — and `failed: K` beside it when the provider refused some — and exits 1 while any chunk is still refused, or without an embeddings endpoint. |
| `capsa stats` | none | Bundles with their indexing state (`pending_chunks`, `stale_embeddings`), query-log aggregates per tool, token count, and `resends` — this process's write sender: `writes` (the requests it took), `resends` (the sends that followed a transaction conflict with another writer, mostly on the one audit counter) and `exhausted` (the writes that came back as an error after their last send); a counter of the process, zeroed at a start. |
| `capsa mcp` | none; the token from `CAPSA_TOKEN` | The MCP server over stdio: the same tools as `/mcp`, every call made as that token. Exit 2 without it, exit 1 for a token that is not active. Only the protocol reaches stdout. |
| `capsa config show` | `--json`/`-j` | Every `CAPSA_*` setting with the value in effect — a table or one JSON document — secrets masked. No server. |
| `capsa config export` | `--out`/`-o`, `--format`/`-f` (`env`, the default; `json`), `--redact`/`-r`, `--force` | The **shared** settings as one `0600` env file for another machine: the server's address and key, the embeddings block, the reranker block, `CAPSA_TOOLS` and the policy settings; the machine's own (`CAPSA_HTTP_ADDR`, the log settings) are left out and named in the header. The file holds secrets in clear, so without `--redact` `--out` is required. |
| `capsa config check` | none | On the other machine, with `ENV_FILE` naming the export: the server reached and ready, its indexes built, the embedding model this machine would use. Exits 1 when the server could not be reached. |
| `capsa eval` | `run`, `score`, `compare` | Measures retrieval through the product and sets one run against another with a gate ([measure](#measure)). |
| `capsa version` | none | Prints the version. |

## Measure

`capsa eval` measures retrieval through the product — the call `memory_search` makes, in process — and scores it by the definitions of [scripts/recompute_agentops.py](scripts/recompute_agentops.py): file-level R@1/3/5/10, MRR@10 and R@5 by category. The method and the gate: [the benchmark](docs/benchmark.md). A question set is a JSON list of `{id, question, category, gold}`: `gold` is the list of the files that answer the question, each written `<bundle>/<path>.md` — the bundle is dropped at the scoring and `.md` is not matched — and empty for a question no file answers. It references private documents: it is passed by path and never written to the tree.

- `capsa eval run --corpus DIR --questions SET.json [--slug NAME] [--mode vector\|fts] [--limit N] [--rerank MODEL\|none] [--no-import] [--baseline no-memory\|full-context] [--arm ARMS] [--prior PRIORS] [--split FILE] [--gate FILE] [-o DIR]` imports the corpus (under the slug, `eval-<the directory's name>` when none is named; `--wrap`/`-w` as for an import, and `--allow-secrets` when a line of the corpus looks like a secret — the import's gate stands here too), asks every question (`--limit` hits each, 50 by default) and writes `<UTC time>-<mode>.json` and `last.json` under `--out` — aggregates and ids only; the answers only with `--raw FILE`, mode `0600`.
- `capsa eval score --questions SET.json HITS.json [--split FILE] [-o FILE.json]` scores a kept answer in the runner's shape into the same document.
- `capsa eval compare BEFORE.json [AFTER.json] [--split FILE] [--gate FILE] [--json] [--max-drop-r5 N]` sets one scored document against another and exits 1 when R@5 or MRR@10 dropped by more than N questions (1 by default; 0 for a gate on one import). `AFTER` defaults to `last.json` beside `BEFORE`.

The arms a search could take (`--arm`: fusion, PPR, the shape of the answer, a literal lookup), the priors (`--prior`) and the baselines are flags of measurement, off the product's path: nothing in the search changes. The splits and the gate: [the benchmark](docs/benchmark.md), «The method».

`score` and `compare` read files alone: no server, no configuration.

### Search this documentation through capsa

The same search runs over these pages. `capsa import --dir docs --slug capsa-docs --wrap` stores the markdown files under `docs/` as a bundle — 59 on this tree, 58 when the ten questions below were measured — and an agent whose token sees that bundle asks `memory_search` about capsa instead of paging through the README. Measured once through `capsa eval run` (2026-12-05), on ten questions written for this paragraph, each with one gold page: by vectors **R@5 100 %** — R@1 70 %, MRR@10 0.85: seven gold pages first and three second — with `Qwen/Qwen3-Embedding-8B`, 1024 wide, recipe `v2`, a hosted endpoint; by words, with no model, **R@5 90 %** — R@1 60 %, MRR@10 0.75. Ten questions say the page was found for these ten; they do not say how the search does on a question nobody wrote for it.

## Admin page and admin API

The admin page at `/admin/` is a React application served by the binary. Its sources are in `internal/adminui/ui/`; `npm run build` there writes the bundle into `internal/adminui/static/`, which is committed and embedded, and the hash of the sources beside it — a test fails on a bundle that does not match its sources, so `go build` and CI need no Node and only a change to the page does. The Content-Security-Policy is what it was: no inline script, no inline style, nothing loaded from another origin. The first screen is the login (a user and a password, a session in an HttpOnly cookie: `POST /api/admin/login`, `POST /api/admin/logout`, `GET /api/admin/me`; a user is made with `capsa user add`), and a 401 on any route returns to it. The navigation is by task: seven sections in the rail — Today, Search, Memory, Tasks, Notes, Activity, System — and a screen a route each under `/admin/`, which the server answers with the page, so a link to a screen survives a reload.

Seven sections in the rail — Today, Search, Memory, Tasks, Notes, Activity, System — and eleven screens, a route each: a section of more screens than one carries a switcher of its links under its lede (**Catalogue · Map · Hygiene**, **The feed · Pulse**, **State · Tokens**), the current one marked, and no route moved. **The palette** reaches any of them, and any concept of any bundle — deprecated or a task — whatever a page's filter hides: Ctrl+K (⌘K on a Mac) anywhere, `/` where no text control has the focus, or «Find…» in the rail; one field finds by path, title and description, in the query's other writings too (the look-alikes of a path, the other keyboard's layout), and a choice opens the screen or the reader. **Today** (`/admin`, the first screen) is a page of cards: the knowledge index — the share of the chunks with a vector, and the health in one sentence —, the totals, the bundles, the newest changes and the newest remembered notes, each row a way into the screen that holds it. **Search** (`/admin/search`) runs a query leg by leg — vector and word, one table a leg, never merged — with each hit's score and source and the search's latency; the reranker's control is on the form only while the status names one. **Memory, the catalogue — Browse** (`/admin/browse`) lists a bundle whole — its concepts and its tasks, each with its chip, a task's its lifecycle in words, with «Current only» as the filter, and its prefix and its type in the route (`/admin/browse/<slug>?prefix=<folder>/` — a folder's or a type's row on Hygiene opens it filtered) —, reads one with its chunks, its versions and its lease (a body that opens with its title as a heading does not say it twice), and edits it behind the editor's version guard (a 409 keeps the text in the editor and offers two ways out, each confirmed once: load the stored version, or overwrite it as a new version — the replaced one stays in the history). **Tasks — Board** (`/admin/board`) is every bundle's board — a bundle that holds a task is a group, ten cards a column, its name and «all N» the ways to the bundle's own board at `/admin/board/<slug>` —: who holds which task, until when, what is blocked by what and where a worker stopped, and moves a card by the transition an agent would make — under the same lease, version and audit row; a claimed card is its holder's to write. **Notes** (`/admin/queue`) is the episode log as the list — what an agent remembered, to read and to triage: a row a note with its text on the row (two lines, the whole in the dialog), its age and its actor, under a bar that keeps a window (a day, a week, a month, all), an actor, a text and «waiting only»; the tick is on the row, and the mark takes one of three outcomes — written into a concept, no change, review — each with a line of help. The head says how many wait and how long the oldest has; what waits by age — under a day, a day to a week, a week to a month, over a month — and what the marks took out, by outcome and by day, are keys that filter the list, with their charts and tables behind them. Under the log, «Nearby» holds the notes grouped by likeness with each group's candidates, as the agent's `memory_inbox` sees them — by time and without candidates when no embeddings provider is configured. The screen consolidates nothing itself and calls no generative model — with an embeddings provider configured, opening a bundle's notes gives the provider the text of the notes that have no vector yet, as every `memory_inbox` does. **System — State** (`/admin/state`) carries the figures of the instance — each with its own age, and under a wrong one its issue said once: the cause, the setting to give and the command to run after, a command named only where it can do it — the indexing a row a bundle and the process's own memory. **Activity — Logs** (`/admin/logs`) opens with a head of figures over the last 30 days — the writes, the share of the searches that came back empty, the latency's p50 and p95, and the change feed as a timeline —, then the change feed — live while the tab is shown, filtered by kind, bundle and actor —, what the agents asked (the query log's one home; «Run again» opens Search with the query run as it was logged), and the audit rows with their detail. **System — Tokens** (`/admin/tokens`) mints a token (shown once; a preset of scopes above its checkboxes, tool groups of its own a field after Bundles — empty is the server's —, and a name already taken said at its field), revokes one, and makes and deletes a bundle — its slug typed to confirm the deletion. **Memory — Map** (`/admin/map`) draws a bundle's concepts as stars and its links as lines: zoom and pan, a star's title and path under the pointer without a request, a click opening the concept in the reader, a search that lights the matching stars, and the same data as a list. **Memory — Hygiene** (`/admin/hygiene`) shows where the mess of a bundle is — every bundle's islands, unknown keys, giants, missing targets, lint errors and warnings and waiting episodes at a glance, then a bundle's counts as figures and the same by folder, by type and by writer, each beside its concepts, the unknown keys most used and the missing targets most wanted: counts and identifiers in the tables, and under them the lint's findings — fifty a page, a filter by rule, each row a way to its concept — with the safe fixes in one button behind a confirm; `capsa lint --slug` or `okf_lint` answer the same report. **Activity — Pulse** (`/admin/pulse`) draws the last 7, 30 or 90 days: the change feed as a lane a kind and a column a day with who wrote, the query log as a heat map of weekday × hour where the share that came back empty is drawn in the danger ink, and the latency's p50 and p95 an hour of the day — identifiers and counters, never a query's text. The page as it was before — one page behind a token pasted into the browser tab, at `/admin/legacy/` — is gone: every section of it has a screen, and a bookmark of it opens the application. Every stamp on every screen is an age — «just now» under a minute, then «2 min ago», «3 weeks ago» — with the full stamp in the browser's zone under the pointer; an age is read as the page renders, and no timer redraws it.

All routes are under `/api/admin` and need a bearer token with the `admin` scope — or, on the admin API alone, the session cookie of a login, admitted as a token with that scope ([below](#the-console-behind-a-login)); a write is audited as `admin:<token name>`.

| Resource | Routes |
| --- | --- |
| bundles | `GET` and `POST /bundles` — the listing answers a bundle's `concepts`, `chunks`, `indexed` (with a vector of the configured identity) and `pending_chunks` in one request; `DELETE /bundles/{slug}` |
| concepts | `GET /bundles/{slug}/concepts` (`?prefix=`, `?include_deprecated=`), `GET` and `PUT /bundles/{slug}/concepts/{path...}` — the whole file as `memory_store` would; 409 at another version. `GET /bundles/{slug}/versions/{path...}` (`?limit=`, `?before=`) lists a concept's versions newest first — `version`, `actor`, `created_at`, `size`, `content_hash`, never the content; `GET …/version/{n}/{path...}` answers one as it was written; `GET …/chunks/{path...}` (`?limit=`, `?after=`) a chunk's `ord`, `heading`, `size`, `hash`, `embedding_model` and `pending` — never its text; `GET …/lease/{path...}` the lease on a task as data (`holder`, `claimed_at`, `expires_at`, `live`; never the token's id) |
| episodes | `GET /bundles/{slug}/episodes` (`?limit=`; `?since=`, `?until=` — a window of the notes by when they happened, both inclusive, each on its own) — the log; `GET /bundles/{slug}/episodes/inbox` (`?after=`, `?limit=`), or `?q=` for the waiting episodes found by their words — the consolidation queue as the agent's `memory_inbox` sees it: the waiting episodes in groups, a group's suggestion (a heuristic) and its candidate concepts best first, or in the order they came without an embeddings endpoint; `GET /bundles/{slug}/episodes/{id}` — one waiting episode, 4 KiB at a time; `POST /bundles/{slug}/episodes/consolidate` |
| tasks | `GET` and `POST /bundles/{slug}/tasks`, `POST /bundles/{slug}/tasks/claim`, `…/claim-next`, `…/renew`, `…/complete`, `…/fail`, `…/release`, `…/cancel`, `…/reopen`; `POST …/tasks/reorder` (`{"path", "rank"}` or `{"path", "before"}` — the board's order, the one `task_claim next` follows; no version, 409 under another token's lease); `GET …/tasks/board?limit=` (every column in one read: the counts, the first cards in the board's order with what each waits for and who holds it, and `next`, the first ready card of Open); `POST …/tasks/move` (`{"path", "to"}` — the transition the move means; a refused move answers the reason and the card as it is); `GET …/tasks/edit?path=` and `POST …/tasks/edit` (`{"path"`, then any of `title`, `description`, `depends_on`, `body` — a field absent stays as it is, and the path, the status and the rank stay as written — the rank as the file names it: a card a reorder moved carries the board's rank, not its file's, and the next write of its file, an edit included, puts the file's back; `expected_version` is optional: given, it is the version the form read — 409 when it moved; absent, the edit is made to the task as it stands, so a field it names replaces what another write left there a moment before; 403 under another token's lease either way — an edit that leaves the file as it stands is the exception, as it is for every write: a no-op that answers success (`changed: false`) under any lease and at a stale `expected_version`, its audit row written; one audit row, `concept.edit`, with the fields' names — and, when `depends_on` is given, the dependencies' paths — never a title, a description or a body); `GET` and `POST …/tasks/notes` — a task's journal, newest first, a page on `?before=` |
| lint | `GET /bundles/{slug}/lint`, `POST /bundles/{slug}/lint/fix`; `GET /bundles/{slug}/hygiene` — where the mess of a stored bundle is: the counts by folder, type and writer, identifiers only |
| search | `GET /search` (`?q=`, `?bundle=`, `?limit=`, `?mode=vector\|word` — empty is the server's choice —, `?rerank=on\|off`) — the `memory_search` answer with `latency_ms`, a hit's `source`, `ord` and `embedding_model`, and `agent_answer` with `agent_bytes`: the same answer as `memory_search` shapes it, before the tool's byte budget; logged like any search |
| the views | `GET /bundles/{slug}/graph?limit=` — a bundle as stars and lines in one read: every current and deprecated concept with its counts (chunks, links in and out, the waiting episodes that cite it, the time of its version) and the links between them, ranked by degree when the bundle is over the limit (`left_out`, `truncated`; a task is counted, not drawn); `GET /pulse?days=` (0: thirty days, a year at most) — the change feed by day and kind with who wrote, and the query log by weekday and hour, how many searches came back empty, the latency's p50 and p95 an hour of the day and over the window whole (over the searches counted — the newest alone when the window holds more than capsa read), as identifiers and counters; `GET /bundles/{slug}/episodes/funnel?days=` — what waits and what came out of a bundle's consolidation queue: the waiting episodes by age, and the episodes the marks took out, by outcome and by day |
| the installation | `GET /status` — with `chunks_indexed` of `chunks_total` and the process's memory, and `provider_error` when the provider refused something in the last indexing pass of this process — a batch or one chunk, the pass itself failing or not: the class of the first refusal (`unauthorized`, `timeout`, `unreachable`, `refused`, `other`), a class and never a message; `?rows=1` adds the indexing a row a bundle (the listing walks every chunk: a console asks it on a refresh, not on a poll); `GET /stats` — with `resends`, the writes sent again after a transaction conflict; `GET /queries` — paged newest first below `before=`, filtered by `tool=` and `mode=`, one row by its id —, `GET /audit` — with a cursor: `since=` is the page after it —, `GET /changes` — the change feed `memory_changes` reads, from its cursor, under the token's bundle restriction |
| tokens | `GET` and `POST /tokens`, `DELETE /tokens/{id}` — the plaintext shown once, never the hash; `POST` takes `tools`, the token's own tool groups (`core` among them), and answers them, the listing carries `tool_groups`, and a name that is no group's is 400 |

Errors are JSON `{"detail": "…"}`: 401 no header; 403 an invalid or revoked token, a missing scope, or a bundle-restricted token on a route of the whole installation; 404 an unknown bundle or concept (a bundle outside a restricted token's list reads the same way); 400 an invalid concept, path, scope or query; 409 a taken slug, a claimed task or a version conflict; 413 a body over 4 MiB; 422 a malformed body. The first token cannot come from the API: mint it with `capsa token create --name admin --scopes admin`.

### The console behind a login

A person signs in with a login and a password, and the admin API answers with a session in a cookie. Nothing of capsa's is reached from outside: `/admin/`, its files, the three routes of the login and the root answer 404 to a peer that is not loopback (`127.0.0.0/8`, `::1`) — whatever the method, read as an unknown path is — and every refusal is one line in the log at `warn`: the peer's address and the route's name, nothing of the request, at most one line a minute. So a 404 from the console behind a container's published port or a proxy leaves its reason in the log, where before it left none. From loopback `GET /` answers 302 to `/admin/`. The server binds `127.0.0.1:8116` by default; from another machine the console is reached through the operator's own tunnel or proxy on that machine, never through a port of capsa's. When `CAPSA_HTTP_ADDR` binds an address whose host is not loopback's (`:8116`, the compose file's bind), one line at `info` at start says the console and the login answer a loopback peer alone.

```bash
capsa user add --login NAME   # the password is asked twice, with no echo; --password-stdin reads the first line of stdin instead
capsa user list               # the logins and their dates, never a hash
capsa user passwd NAME        # replaces the password; the user's sessions live on
capsa user disable NAME       # closes the door: the user's sessions are deleted in the same call
capsa user enable NAME        # opens it again
```

The first user cannot come from the API either: `capsa user add --login NAME` makes it, and `capsa doctor` warns while no user exists. The console at `/admin/` opens on this login — no token is pasted or stored in the browser tab — and a 401 on any route returns to it ([above](#admin-page-and-admin-api)). The root leads there from loopback: `GET /` answers 302 to `/admin/`, and from any other peer the bare 404 of an unknown path.

**The tunnel or the proxy.** A tunnel to the loopback port needs nothing more: the browser's requests arrive from loopback. A container's published port is the case that is not one: behind `-p 8116:8116` the request reaches capsa from the Docker bridge's gateway, which is not loopback, and the console answers 404 — the line in the log names that cause; `docker-compose.host.yml`, which runs capsa on the host's network, is the way out, or a proxy on the host's loopback in front of it. A reverse proxy on the same host must pass `Host` unchanged — the origin check compares the `Origin` the browser sends with the `Host` capsa receives — and should set `X-Forwarded-Proto: https` when the browser reaches it over TLS, which is what makes the cookie `Secure`. Behind a proxy every browser is **one peer** for the throttle: four failures inside a minute from anyone who reaches it close the login for everybody through it for the rest of the minute.

**The cookie.** `capsa_session` is `HttpOnly`, `SameSite=Strict`, `Path=/`, twelve hours absolute, not renewed by use. It is read by the admin API alone, and only on a request from the console's own origin (`Sec-Fetch-Site: same-origin` or `none`, or an `Origin` whose host is `Host`) — `/mcp` never reads a cookie, and a test pins it. The store holds the SHA-256 of a 32-byte random token, so nothing stored opens a session.

**The wait.** A login is one PBKDF2-HMAC-SHA256 at 600,000 iterations: 342 ms on the 4-vCPU virtual machine that measured it (`BenchmarkPasswordHash`, one run without `-race`, 2026-12-05). An unknown login costs the same work and answers the same 401 as a wrong password — the audit log alone tells them apart (`session.login` with `reason: password`, `disabled` or `throttled`; identifiers only, never a password). After four failed logins of one login, or from one peer, inside a minute, the fifth is refused with 429 until the minute has passed, its password not hashed at all.

**The requests.** Counted by the engine's own diagnostics (2026-12-05): a login that opens is two requests (the user, the session with its audit row) and a refused one two (the read, the audit row); under a session the gate costs one read before any route — `/me` is three in all, one page of the admin API two — and the logout four.

## An HTTP API for automations

An automation — a script, a CI job, a cron — has a door of its own beside `/mcp`: **`/api/v1`**. The admin API's handlers are mounted there a second time, each behind **the least scope that fits it**: `read` for a read, `write` for a write — and three writes the door has alone, behind `write`: an episode remembered, a section edited and a concept deprecated, as `memory_remember`, `memory_edit` and `memory_deprecate` make them. The door takes a bearer token alone — a session cookie is the console's — and the token's bundle restriction holds on every route, as it does on `/mcp`: a bundle outside the token's list answers 404 on a read and 403 on a write. A write is audited as `api:<token name>`. What it has: a search, the bundles and their concepts (listed, read, stored whole, edited by a section, deprecated), a concept's versions and chunks, the episode log (a note remembered, listed, marked), the linter, its fixes and a bundle's hygiene, the tasks (created, claimed, completed, failed, released, cancelled, reopened, with their notes) and the change feed. What stays under `/api/admin` behind `admin`: the installation's — tokens, the login, status, stats, the query and audit logs, the pulse, the graph, the task board — and the creating and the deleting of a bundle. The reference is [`docs/api.md`](docs/api.md); the contract is [`docs/api/openapi.yaml`](docs/api/openapi.yaml), generated from the handlers' own types and kept true by a test.

`GET /api/v1` answers the index — for the calling token, every route it may call, a method, a path and a scope each — so an automation finds its way without the document. A token of the least scope is made once:

```bash
capsa token create --name automation --scopes read,write   # stores a concept and claims a task; never reaches /api/admin
export CAPSA_TOKEN=mem_…                                    # shown once, at creation
```

A search, a concept stored, a note remembered, the next task claimed — run by hand against a scratch server with `testdata/smoke` imported as the bundle `smoke`, and answered as follows (no embeddings endpoint was configured, so the search ran on words):

```bash
curl -s -H "Authorization: Bearer $CAPSA_TOKEN" \
  'http://127.0.0.1:8116/api/v1/search?q=beacon&bundle=smoke&limit=1' \
  | jq '{mode, fallback_reason, hits: [.hits[] | {path, title, score}]}'
```

```json
{
  "mode": "fts",
  "fallback_reason": "no embedding provider configured",
  "hits": [
    {
      "path": "concepts/harbor-lighthouse",
      "title": "Harbor Lighthouse",
      "score": 1.4877304
    }
  ]
}
```

`PUT` stores a concept's whole file, and answers **201** when it was created. `expected_version` is the check `memory_put` has: absent is no check, `0` creates only, another number must match — 409 when it does not.

```bash
curl -s -X PUT -H "Authorization: Bearer $CAPSA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"content":"---\ntype: How-to\n---\nDeploy\nOne step.\n","expected_version":0}' \
  'http://127.0.0.1:8116/api/v1/bundles/smoke/concepts/howto/ship' | jq .
```

```json
{
  "bundle": "smoke",
  "path": "howto/ship",
  "version": 1,
  "created": true,
  "status": "stable",
  "trust_tier": "unverified"
}
```

`PATCH` on the same path edits the concept by a section — `section`, `content`, `append`, `delete`, `rename`, as `memory_edit` names them — and `DELETE` deprecates it, with `superseded_by` and `expected_version` in the query; `expected_version` is the check above, and a deprecated concept stays readable. A note is remembered as `memory_remember` does it: **201** with the episode's id, committed at once — it waits in the queue for an agent, not for a write:

```bash
curl -s -X POST -H "Authorization: Bearer $CAPSA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"text":"The beacon was relit on the north pier after the storm."}' \
  'http://127.0.0.1:8116/api/v1/bundles/smoke/episodes' | jq .
```

```json
{
  "episode_id": 1
}
```

A task is created as `task_create` makes one and claimed with `claim-next`; the lease is the holder's until `lease_expires_at`, and `renew` extends it:

```bash
curl -s -X POST -H "Authorization: Bearer $CAPSA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"title":"Write the runbook"}' 'http://127.0.0.1:8116/api/v1/bundles/smoke/tasks' | jq .
```

```json
{
  "bundle": "smoke",
  "path": "tasks/write-the-runbook",
  "title": "Write the runbook",
  "status": "open",
  "version": 1
}
```

```bash
curl -s -X POST -H "Authorization: Bearer $CAPSA_TOKEN" \
  'http://127.0.0.1:8116/api/v1/bundles/smoke/tasks/claim-next' | jq .
```

```json
{
  "task": {
    "bundle": "smoke",
    "path": "tasks/write-the-runbook",
    "type": "Task",
    "title": "Write the runbook",
    "description": "",
    "status": "in_progress",
    "trust_tier": "unverified",
    "stale": false,
    "version": 2,
    "content": "---\ntype: Task\ntitle: Write the runbook\nstatus: in_progress\n---\n",
    "changed": true,
    "holder": "api:automation",
    "session": "unknown",
    "harness": "http-api",
    "machine": "unknown",
    "claimed_at": "2026-12-07T01:02:17.595Z",
    "lease_expires_at": "2026-12-07T01:17:17.595Z"
  }
}
```

## Development

```bash
go build ./... && go vet ./...
golangci-lint fmt --diff ./...     # gofmt + goimports: exits 1 on a file it would rewrite
golangci-lint run ./...            # .golangci.yml; the CI gate (new code is linted against origin/main)
scripts/thirdparty.sh              # the licences of what the binary bundles; non-zero on a problem

# four kinds of tests (AGENTS.md §5, rule 8). Unit: nothing to start. With the test server: the pinned image is
# copied out once (Docker), or HELIX_BIN names a binary or HELIX_URL a server that keeps its graph in memory;
# without any of the three they skip, and say so — a skip is not a pass
go test -race -shuffle=on -count=1 ./...
go test -race ./okf/ ./internal/embed/ ./internal/rerank/ ./internal/httpx/ ./internal/adminui/   # the unit packages alone
HELIX_URL=http://127.0.0.1:6969 go test -race -count=1 ./internal/helixdb/ -run '^TestLive'      # the live tests: a throwaway server that is already running
make cover                         # the same with a profile: the coverage of every package and the total
make smoke                         # end-to-end: build, doctor, serve, import, MCP search, export
```

The fourth kind runs over private material and skips without it, on purpose. Before a change is reported: `golangci-lint fmt`, `golangci-lint run` (0 issues), `go vet`, the suite with a server configured and the skips counted, `go build` — the gates of AGENTS.md §7, which CI runs too. [CONTRIBUTING.md](CONTRIBUTING.md) has the conventions; [AGENTS.md](AGENTS.md) says the same for coding agents; [docs/design.md](docs/design.md) has the architecture — one process over one server, `internal/store` the only package that reads or writes content — and every decision. [docs/releases.md](docs/releases.md) is how a release is cut.

## Roadmap

**Done, on `main`** — by pillar:

- **Quality:** vectors with the model recorded per chunk; search by words as BM25 on the engine's own index; the opt-in cross-encoder reranker; the opt-in recipe v2 and Russian normalisation; `capsa eval run | score | compare`, the measurement through the product.
- **Effort:** one binary over one server; `docker compose up`; `capsa mcp` over stdio and `token create --client` for five clients; `capsa config show | export | check`; the MCP server on the official SDK as revision 2026-07-28, with eighteen tools on by default and a nineteenth, `memory_grep`, opt-in; the admin console, behind a login (`capsa user`).
- **Cost:** no generation model per query — one embeddings call, local or hosted; a same-model fallback; the query-vector cache; `CAPSA_TOOLS` to keep the catalog small.

**Next** — none of it dated:

1. Files and assets: content-addressed blobs, text extraction, upload — no binary file has a door yet.
2. Consolidation's second slice: restoring an old version and reopening an episode — no tool does either today; and the built-in worker behind an opt-in setting, a second caller of the same service methods, whose paragraph goes into [docs/design.md](docs/design.md) and SECURITY.md before any of its code.
3. Skills as the standard MCP extension (`io.modelcontextprotocol/skills`), if anyone asks for them — the implementation capsa had left on 2026-12-06; the admin console as a React application with a Kanban board.
4. The presets measured on the graph: which model, width and reranker earn their price.

**Decided, not built:** push — the official Go SDK cannot send a server notification yet, so the feed and the automation carry it, and no private protocol is built ([docs/mcp.md](docs/mcp.md) §6a).

## License

[Apache-2.0](LICENSE). Every release carries `THIRD-PARTY.md` with the licences and notices of the modules it bundles ([`scripts/thirdparty.sh`](scripts/thirdparty.sh), [docs/licenses/](docs/licenses/README.md)); the landing page's fonts are under the SIL Open Font License 1.1.
