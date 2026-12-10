# capsa: the install page for an agent

capsa is a memory and knowledge base for AI agents, served over the Model Context Protocol. An agent searches it by meaning and by words, reads a concept whole, writes it under a version check and remembers raw notes. A knowledge base is a bundle: a directory of OKF Markdown files.

The text is stored as plaintext and no setting takes a key. Whoever reaches the HelixDB server reads all of it, so the server stays on loopback ([docs/hardening.md](docs/hardening.md)).

One server holds all of it. The graph, search by meaning and search by words are in one HelixDB server, a young database written in Rust. The MCP server, the admin API and the console are one capsa binary. Two processes run: no search engine, no separate graph store, no cache beside them. On a relational database the same is more to run: a vector extension, a search extension for BM25, recursive queries or a graph extension. Each is installed, versioned and backed up on its own. The data can be taken out at any moment: `capsa export` gives back the same files `capsa import` stored, byte for byte.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh
capsa init --docker --bundle <an OKF directory> --slug kb --client opencode --apply
```

`capsa init` starts a HelixDB server and capsa by Docker Compose and makes the console's login and two tokens (`admin` and `agent`, shown once). It imports the directory and hands the agent's token to the client. Its document names `env_file`, which every later command reads.

Without a directory to import, drop `--bundle` and `--slug`. With a server that exists, `--docker` gives way to `--helix URL`. Without Docker and without a server, step 2 of [the setup skill](skills/capsa-setup/SKILL.md) starts one.

Search by meaning needs an embeddings endpoint. Set `CAPSA_EMBEDDINGS_BASE_URL` before `capsa init` runs, and `CAPSA_EMBEDDINGS_API_KEY` for a hosted provider, which sees every text of the bundle. With Docker, `--local-embeddings` starts a local model. Without an endpoint the word search answers.

## Check

```bash
export ENV_FILE=<env_file of the document>
capsa doctor
capsa ready
```

`capsa doctor` answers `ready: true`; a `warn` row leaves it true and names what to run. A command that fails: [docs/troubleshooting.md](docs/troubleshooting.md).

## The client's entry

```bash
capsa token create --name <client>-<user> --scopes read,write --client opencode --apply
```

The answer carries the entry with the token in it, for `opencode`, `claude-code`, `cursor`, `codex` and `claude-desktop`. With `--apply` the client's own command adds it, for `opencode`, `claude-code` and `codex`. The token is in neither the command line nor the file: set it in the client's environment first. `codex` over `--transport stdio` has no reference: there the token is in both. By hand, Cursor, Windsurf and Cline:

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

## Keep it safe

The server has no authentication of its own and capsa serves HTTP. Five lines close an install; [docs/hardening.md](docs/hardening.md) says what each protects and how to reach an agent from another machine.

- `docker compose ps`, `ss -ltn`: 8116 and 6969 on `127.0.0.1` alone; a port elsewhere goes back to loopback or behind the guide's proxy.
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
