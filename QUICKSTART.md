# capsa in ten minutes

From an empty machine to the first answer. You need Linux or macOS, Docker Compose and OpenCode, the assistant you will ask; [other clients](README.md#connect-an-mcp-client) take the same flags. On Windows the database needs Docker Desktop or WSL2: neither pgvector nor pg_textsearch publishes a Windows build. Under every command is what it printed. To let an agent install capsa, give it [llms-install.md](llms-install.md).

## 1. Install

```bash
curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh
```

```text
capsa vX.Y.Z for linux/amd64 -> ~/.local/bin/capsa
downloading capsa_X.Y.Z_linux_amd64.tar.gz
installed ~/.local/bin/capsa
note: ~/.local/bin is not on your PATH — add it: export PATH="~/.local/bin:$PATH"
capsa X.Y.Z runs
next: capsa doctor --fix   (CAPSA_DATABASE_URL names the database; settings are CAPSA_* variables)
```

`X.Y.Z`, `linux` and `amd64` are whatever the release and your system say; the binary goes to `/usr/local/bin` where you may write it; a `note:` line names the `export` to run when `~/.local/bin` is not on your PATH.

## 2. Write a small example

```bash
capsa example --dir ~/kb
```

```text
  "files": 4,
  "next": "capsa init --docker --bundle /home/<you>/kb --slug kb",
```

Look into `~/kb`: `index.md` and three notes, each a concept; together they are a bundle.

## 3. Start capsa with it

```bash
capsa init --docker --bundle ~/kb --slug kb --client opencode --apply
```

Docker Compose prints its lines, then a document on stdout; these of its lines are the ones to read (the rest is settings and counts):

```text
    "console_url": "http://127.0.0.1:8116/admin/",
  "login": "<your user name>",
  "password": "<the console's password, shown once>",
      "name": "agent",
      "token": "<the agent's token, shown once>",
        "concepts": 3,
        "created": 3,
```

and on stderr:

```text
tokens: shown once, in the document
left: OpenCode's entry reads CAPSA_TOKEN from its environment - set it once to the agent token, in the document on stdout (tokens), before the client runs
```

The document holds two tokens, `admin` and `agent`, and the password: keep all three now, for none is shown again.

## 4. Ask the first question

```bash
export CAPSA_TOKEN=<the agent token, kept in step 3>
opencode
```

The first line gives OpenCode the token. Start it in this directory, where step 3 wrote its entry to `opencode.json`, and ask:

> Search your capsa memory: what does Harbor Lighthouse do?

It calls `memory_search` and answers from its first hit, `concepts/harbor-lighthouse`: *Harbor Lighthouse*.

## 5. See where the answer came from

```bash
capsa stats
```

```text
      "slug": "kb",
      "title": "Harbor: a starter project",
      "concepts": 3,
  "queries": [
      "tool": "memory_search",
      "calls": 1,
```

The same in a browser: open `http://127.0.0.1:8116/admin/` and sign in with the login and the password of step 3.

## Next

- To stop capsa: the `docker compose ... stop` command that step 3 printed.
- Search by meaning: [an embeddings endpoint](README.md#embeddings).
- Your own notes in place of the example, and every other way to install: [the setup guide](skills/capsa-setup/SKILL.md).
- A command that fails: [docs/troubleshooting.md](docs/troubleshooting.md).
