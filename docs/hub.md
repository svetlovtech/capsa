# The hub — several servers behind one door

`capsa mcp` is the bridge of ONE server: stdio carried to its `/mcp`, as one token ([docs/mcp.md](mcp.md) §7).
A client that reaches several capsa servers adds each `/mcp` as an entry of its own — N entries, N catalogs
of the same tools. **`capsa hub` is one door to several servers**: a call names its server, the hub carries the
call there alone, and the server's answer is written as it came. Nothing is hosted: the hub is a process on the
client's machine, as the bridge is.

## 1. The file

`CAPSA_SERVERS_FILE` names a JSON file:

```json
{"servers": [
  {"name": "work", "url": "https://capsa.example.com", "token_env": "CAPSA_TOKEN_WORK"},
  {"name": "home", "url": "http://127.0.0.1:8116", "token_env": "CAPSA_TOKEN_HOME"}
]}
```

- One to sixteen servers. A `name` matches `[a-z][a-z0-9-]{0,31}` and stands once: it is what a call names as
  `server`. A `url` is checked as `CAPSA_SERVER_URL` is — a scheme, a host and a port at most. A `token_env`
  matches `[A-Z][A-Z0-9_]*` and names the variable the server's token is read from.
- **A token is never in the file.** A key the file does not know — `token` among them — is refused with the
  key named; the value is never printed.
- The file is read once, at the start: from the process's environment first, else from the env file the
  configuration reads (the one `ENV_FILE` names, else `.env` of the working directory, else the default
  home's) — as the bridge finds its server. The variables `token_env` names are read the same way. Any defect
  is a usage error (exit 2) naming the server and its field; a `token_env` whose variable is empty is one.
- The order of the file is the hub's order: of the instructions, of the catalog, of a call that asks several.

Mint a token where each server runs: `capsa token create --name agent --scopes read,write`. The hub's process
holds every token in its environment, which each child process of the client reads: give the hub the least
token that suffices on each server.

**A server's line.** Where the server runs, `capsa token create --name hub-work --scopes read,write --hub work
--url <the address the hub reaches this server at>` — a name `capsa init` has not taken, and an address another
machine can reach — mints the token as every `token create` does, and its document carries the line to
paste under `servers`:

```json
{"name": "work", "url": "https://capsa.example.com", "token_env": "CAPSA_TOKEN_WORK"}
```

Set the variable it names to the token — `CAPSA_TOKEN_WORK` here, derived from the name: `my-lab` gives
`CAPSA_TOKEN_MY_LAB` — and paste the line into the file: the note of the document says both. The line carries
no token. Its `url` is `--url`'s — a base address, as the file wants it; a trailing `/mcp` is taken off
the path alone — and without the flag the address of this machine's server as `CAPSA_HTTP_ADDR` names it,
which another machine reaches only behind an address of its own: pass `--url`. The name and the address are
checked by the file's own rules before the token is made — a refused one is exit 2 and mints nothing.
`--hub` goes alone: with `--client` or `--transport` it is a usage error.

## 2. One door

`capsa hub` opens no database and takes no `CAPSA_SERVER_URL`. The two named together is exit 2 — the
environment's server, or a file's beside the environment's servers file, alike. A database the environment
names is exit 2; a database an env file alone names is no second door (the command opens none). Without
`CAPSA_SERVERS_FILE` anywhere: exit 2 naming it, before stdin is read.

## 3. The routing

Every call of a tool carries `server`: the name of one server of the file.

- With several servers, a call without `server` — or with a name the file does not have — is refused before
  anything is sent: an `isError` answer naming what was asked and the file's names.
- With one server alone, `server` is never needed: the call goes to it, and a `server` naming it is accepted.
- **Before the call is sent, `server` is taken out of the arguments: no server sees it.**

What passes is the bridge's ([docs/mcp.md](mcp.md) §7): the request is posted to its server's `/mcp` as the
revision in force says, and the answer is written to stdout as it came — `structuredContent`, `isError` and the
byte budget are the server's. Requests are carried as they come, not one behind another; stdout has one
writer; `notifications/cancelled` closes that call's stream and its answer is not written; `CAPSA_SESSION`,
`CAPSA_HARNESS` and `CAPSA_MACHINE` of the environment go to every server as the headers of who is working.

**A server not reached answers its calls with an `isError` naming it** — the hub's own text, the one answer of
one server that is not the server's — and the next call tries again: a connection that could not be made is
made again. A call the server refused at its door — a status of the fourth hundred and no message of the
protocol, a token it refuses mid-run among them — answers the same way, with one line on stderr naming the
variable `token_env` named, never its value. **A posting that failed after its request left answers the call as a
connection that ends does — an `isError` naming the server: the call's outcome is unknown**: the connection
ended before the answer came, or the server answered a status of the fifth hundred and no message of the
protocol — a read may be sent again by the client, the outcome of a write stays unknown — and the hub posts no
call again. A call of the revision, whose `_meta` names the protocol version, is answered by the client
library itself, an error for its id, and that answer is written as it came.

## 4. The catalog

`tools/list` is the hub's own answer: every server is asked for its catalog at the request, in parallel, a
server's pages followed until its list is whole.

- The union is by tool name: the first server of the file that lists a tool gives its description, its input
  and output schemas and its annotations; the order is the first server's, then what only the others have, in
  their order.
- To every tool's `inputSchema` the hub adds the property `server` — a string, described («The server of this
  call, by its name: work, home») — and with several servers adds it to `required`.
- **With one server the catalog is the server's own**: `{"tools": […]}` with every tool exactly as the server
  listed it, no tool re-described and no `server` added.
- A server that does not answer contributes nothing and is named nowhere; with one server that does not
  answer the catalog is `{"tools":[]}`.
- One page: `nextCursor` is never answered.

## 5. The hub's own methods

- `initialize` — the protocol version the client names when the hub speaks it, else the SDK's latest;
  `capabilities` — `tools`, `listChanged: false`; `serverInfo` — `capsa-hub` and the binary's version;
  `instructions` — a short text naming every server of the file in its order and the rule of `server`.
- `ping` — the hub's own.
- The client's notifications are swallowed: no server is initialized by the hub (`/mcp` is stateless).
- `events/*`, `resources/*`, `prompts/*`, `logging/*` and `completion/*` — `MethodNotFound` (-32601): not
  built in the hub. A client that wants the Events extension connects to that server's `/mcp`.

## 6. The start, and `--check`

Before the first byte of stdin is read, one `ping` asks each server, in parallel, whether it is there and its
token is active. A server not reached, or refusing its token: one line on stderr naming the server — and for a
refused token the variable `token_env` names, never its value. **The hub goes on with the servers that
answered; none answered is exit 1.**

`capsa hub --check` makes the same probes and reads no stdin: one JSON object a server on stdout, in the
file's order —

```json
{"name":"work","url":"https://capsa.example.com","reached":true,"token":"active"}
{"name":"home","url":"http://127.0.0.1:8116","reached":false,"token":"unknown"}
```

`reached` is true for a ping's answer alone: `token` is then `active` or `refused` — a 401 or a 403 is the token's
refusal, not a silent server: reached, its token refused. A ping answered with any other status that is not 2xx,
with nothing, with an error or with a body that is cut leaves `reached: false` and `token: unknown`. Exit 0 when
every server answered with its token active; 1 when one did not answer or refused its token, naming each group
by its word.

## 7. The end

The end of stdin ends the hub (exit 0): what is in flight is dropped. The hub sets no timeout of its own.
Diagnostics go to stderr; nothing of the protocol, no token and no content reaches them.

## 8. What is not built

| Not built | Why |
|---|---|
| A stream of events (`events/stream`) | A stream is one server's; the hub swallows the client's notifications and initialises no server. Connect to that server's `/mcp` for the Events extension. |
| A page across servers | A cursor is one server's: a list that pages over several is a design of its own, not this slice. |
| The hub behind a URL | A door others reach needs a token of its own and a say over who reaches what: that is a server, with its rights, not a client's process. |
| A claim across servers | A lease is one server's: a task is claimed where it lives, and no lease spans two. |
| A tool renamed by its server | The union is by name as the server lists it; the hub renames nothing. Two servers that list one name differently are described by the first, and a call to the second is sent as the first described it. |
