# capsa: the install page for an agent

capsa is a memory and knowledge base for AI agents. An agent searches it by meaning and by words, reads a concept whole, writes under a version check and remembers raw notes. A bundle is a directory of OKF Markdown files.

Whoever reaches the database as capsa's role reads all, so its port stays on loopback ([docs/hardening.md](docs/hardening.md)).

The tables, search by meaning (pgvector) and by words (pg_textsearch's BM25) are in one PostgreSQL 17 instance, its home database named by `CAPSA_DATABASE_URL`. The MCP server, the admin API and the console are one binary. `capsa export` gives back the files `capsa import` stored, byte for byte.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh
capsa example --dir ~/kb
capsa init --docker --bundle ~/kb --slug kb --client opencode --apply
```

`capsa example` writes three fictional concepts; `capsa init` starts the database and capsa by Docker Compose, makes the console's login and two tokens (`admin`, `agent`, shown once). It imports the directory and hands the client the token; where 5432 is taken, `--database-port` names one.

All in one, `docker run -d --name capsa -p 127.0.0.1:8116:8116 -e POSTGRES_PASSWORD=<a password> -e CAPSA_ADMIN_PASSWORD=<a password> -v capsa-data:/var/lib/postgresql/data --stop-timeout 60 ghcr.io/svetlovtech/capsa-standalone:latest` — the database and capsa in one container: no binary, no `capsa init`; the client's address is `http://127.0.0.1:8116/mcp`; its commands run through `docker exec capsa /usr/local/bin/standalone-entrypoint.sh …`.

The questions cover the database, the embeddings, a reranker, the clients found (`claude`, `opencode`, `codex`): yes writes the client's entry, Claude Code's token into its settings (mode 0600), its plugin too.

An existing database takes `--database URL`; `capsa serve start` runs its server, `capsa serve stop` ends it.

Search by meaning needs an embeddings endpoint: `CAPSA_EMBEDDINGS_BASE_URL`, set before `capsa init`; `CAPSA_EMBEDDINGS_API_KEY` for a hosted provider, which sees the bundle's every text. `--local-embeddings` starts a local model, with `--docker` alone. Without an endpoint the word search answers.

## Check

```bash
capsa doctor
capsa ready
```

Commands read the default home's env file (`~/.config/capsa/.env`) with no `ENV_FILE`; under `--home`, begin each with `ENV_FILE=<env_file of the document>`.

`capsa doctor` answers `ready: true`; a `warn` row leaves it true and names what to run. A command that fails: [docs/troubleshooting.md](docs/troubleshooting.md).

## The client's entry

```bash
capsa token create --name <client>-<user> --scopes read,write --client opencode --apply
```

The answer carries the entry with its token, for `opencode`, `claude-code`, `cursor`, `codex` and `claude-desktop`. `--apply` adds it to `opencode`, `claude-code` and `codex`. The token is in no command line or file: set it in the environment. All in one, `--apply` finds no client: `client_config` goes in by hand. `codex` over `--transport stdio` has no reference: the token is in both. As a server's client, `capsa mcp` (`CAPSA_SERVER_URL`, `CAPSA_TOKEN`) bridges stdio to it; `capsa import` and `capsa export` carry a bundle. By hand: Cursor, Windsurf, Cline.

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

## Keep it safe

Four lines close an install; [docs/hardening.md](docs/hardening.md) says what each protects and how to reach it remotely.

- `docker compose ps`, `ss -ltn`: the console's port and the database's published one on `127.0.0.1` alone; a port elsewhere goes back to loopback or behind the guide's proxy.
- `capsa token create --name <client>-<user> --scopes read,write --client <client> --apply`: the least scopes, `--bundles` for one base.
- `capsa user list`: the console's login; without one, `capsa user add`.
- `capsa doctor`: `storage` without a `warn`.

## The first five minutes

```bash
capsa lint --dir ~/notes/kb
capsa import --dir ~/notes/kb --slug kb
capsa stats
```

It becomes bundle `kb`, stored in the database. `pending_chunks` reaches 0 once an endpoint embeds the chunks; `capsa index` does, a changed model too. Through the client: `memory_search` before a guess, `memory_store` for a decision — a draft when its place is unsure.

## The tools

- `memory_search` (`read`): finds by meaning or words; a listing.
- `memory_context` (`read`): hits and passages.
- `memory_read` (`read`): each document's nearest passage.
- `memory_get` (`read`): a concept, `outline`, `paths`, `sections`, `frontmatter`, `keys`.
- `memory_file` (`read`): a stored file's text.
- `memory_links` (`read`): a concept's links, both ways.
- `memory_list` (`read`): lists bundle concepts.
- `memory_map` (`read`): bundle folders.
- `memory_changes` (`read`): every write's feed.
- `memory_digest` (`read`): changes sized.
- `memory_diff` (`read`): two versions' difference.
- `memory_health` (`read`): bundle hygiene; `fix: "apply"` writes.
- `okf_lint` (`read`): checks against OKF; `fix: "apply"` writes.
- `task_list` (`read`): lists a bundle's tasks.
- `memory_grep` (`read`): literal search.
- `memory_whoami` (any token): its scopes.
- `memory_start` (`read`): session start.
- `memory_store` (`write`): stores; warns of near-duplicates; refuses lint errors.
- `memory_edit` (`write`): edits sections or batches.
- `memory_deprecate` (`write`): retires a concept.
- `memory_restore` (`write`): back from the trash.
- `memory_move` (`write`): renames a document, links carried.
- `memory_merge` (`write`): joins two documents, links carried.
- `memory_attach` (`write`): a file becomes a Document.
- `task_create` (`write`): creates a task.
- `task_claim` (`write`): claims a task.
- `task_update` (`write`): closes or reopens a task.
- `task_note` (`write`): notes a task.

## The skills

- [skills/capsa-setup/SKILL.md](skills/capsa-setup/SKILL.md)
- [skills/capsa-resume/SKILL.md](skills/capsa-resume/SKILL.md), [skills/capsa-checkpoint/SKILL.md](skills/capsa-checkpoint/SKILL.md)
- [skills/capsa-curate/SKILL.md](skills/capsa-curate/SKILL.md)

## The contract

Every input, every answer and the byte budget: [docs/mcp.md](docs/mcp.md).
