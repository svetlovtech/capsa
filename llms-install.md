# capsa: the install page for an agent

capsa is a memory and knowledge base for AI agents, served over the Model Context Protocol. An agent searches it by meaning and by words, reads a concept whole, writes it under a version check and remembers raw notes. A knowledge base is a bundle: a directory of OKF Markdown files.

Whoever reaches the database as capsa's role reads all of it, so its port stays on loopback ([docs/hardening.md](docs/hardening.md)).

One database holds all of it. The tables, search by meaning (pgvector) and search by words (pg_textsearch's BM25) are in one PostgreSQL 17 database, named by `CAPSA_DATABASE_URL`. The MCP server, the admin API and the console are one capsa binary. Two processes run: no search engine, no second store, no cache beside them. The data can be taken out at any moment: `capsa export` gives back the same files `capsa import` stored, byte for byte.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh
capsa init --docker --bundle <an OKF directory> --slug kb --client opencode --apply
```

`capsa init` starts the database and capsa by Docker Compose and makes the console's login and two tokens (`admin` and `agent`, shown once). It imports the directory and hands the agent's token to the client. The flags are for an agent: at a terminal, `capsa init` with neither `--docker` nor `--database` asks a person the way first, on stderr, and stdout stays the document alone.

The questions cover the database, the embeddings, a reranker, the clients found (`claude`, `opencode`, `codex`): yes writes the client's entry, Claude Code's token into its settings (mode 0600), its plugin too.

Without a directory to import, drop `--bundle` and `--slug`. With a database that exists, `--docker` gives way to `--database URL`. Without Docker and without a database, step 2 of [the setup skill](skills/capsa-setup/SKILL.md) starts one.

Search by meaning needs an embeddings endpoint. Set `CAPSA_EMBEDDINGS_BASE_URL` before `capsa init` runs, and `CAPSA_EMBEDDINGS_API_KEY` for a hosted provider, which sees every text of the bundle. With Docker, `--local-embeddings` starts a local model. Without an endpoint the word search answers.

## Check

```bash
capsa doctor
capsa ready
```

Commands read the default home's env file (`~/.config/capsa/.env`) with no `ENV_FILE`; with `--home` elsewhere, begin each with `ENV_FILE=<env_file of the document>`.

`capsa doctor` answers `ready: true`; a `warn` row leaves it true and names what to run. A command that fails: [docs/troubleshooting.md](docs/troubleshooting.md).

## The client's entry

```bash
capsa token create --name <client>-<user> --scopes read,write --client opencode --apply
```

The answer carries the entry with the token in it, for `opencode`, `claude-code`, `cursor`, `codex` and `claude-desktop`. With `--apply` the client's own command adds it, for `opencode`, `claude-code` and `codex`. The token is in neither the command line nor the file: set it in the client's environment first. `codex` over `--transport stdio` has no reference: there the token is in both. On macOS and Windows the binary is a client: `capsa mcp` with `CAPSA_SERVER_URL` and `CAPSA_TOKEN` bridges stdio to a server, and `capsa import` and `capsa export` carry a bundle the same way. By hand, Cursor, Windsurf and Cline:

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

The database answers to its own authentication and capsa serves HTTP. Five lines close an install; [docs/hardening.md](docs/hardening.md) says what each protects and how to reach an agent from another machine.

- `docker compose ps`, `ss -ltn`: the console's port and the database's published one on `127.0.0.1` alone; a port elsewhere goes back to loopback or behind the guide's proxy.
- `capsa token create --name <client>-<user> --scopes read,write --client <client> --apply`: the least scopes, `--bundles` for one knowledge base.
- `capsa user list`: the console's login; without one, `capsa user add`.
- `capsa doctor`: `storage` without a `warn` — the data is on a volume, backed up as the guide says.
- `capsa doctor`: `"ready": true`, no `warn` row.

## The first five minutes

```bash
capsa lint --dir ~/notes/kb
capsa import --dir ~/notes/kb --slug kb
capsa stats
```

It becomes the bundle `kb`. `pending_chunks` in `capsa stats` reaches 0 once an embeddings endpoint embeds the chunks; `capsa index` embeds them now. Through the client: `memory_search` before a guess and `memory_store` for a decision — a draft when its place is unsure.

## The tools

- `memory_search` (`read`): finds by meaning or by words.
- `memory_get` (`read`): returns a concept whole.
- `memory_list` (`read`): lists a bundle's concepts.
- `memory_changes` (`read`): the feed of every write.
- `memory_health` (`read`): the hygiene of a bundle.
- `okf_lint` (`read`): checks against OKF; `fix: "apply"` writes.
- `task_list` (`read`): lists a bundle's tasks.
- `memory_grep` (`read`): a literal search, off by default.
- `memory_whoami` (any token): the token's own scopes.
- `memory_store` (`write`): stores a concept.
- `memory_edit` (`write`): edits one section.
- `memory_deprecate` (`write`): retires a concept.
- `task_create` (`write`): creates a task.
- `task_claim` (`write`): claims a task under a lease.
- `task_update` (`write`): closes or reopens a task.
- `task_note` (`write`): adds a note to a task.

## The skills

- [skills/capsa-setup/SKILL.md](skills/capsa-setup/SKILL.md)
- [skills/capsa-resume/SKILL.md](skills/capsa-resume/SKILL.md), [skills/capsa-checkpoint/SKILL.md](skills/capsa-checkpoint/SKILL.md)
- [skills/capsa-curate/SKILL.md](skills/capsa-curate/SKILL.md)

## The contract

Every input, every answer's shape and the byte budget: [docs/mcp.md](docs/mcp.md).
