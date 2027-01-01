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
  `server`. **No server is named `all`**: the word is the hub's own — a call names it to ask every server at once
  ([§8](#8-several-servers-at-once)) — and a file that names a server so is a usage error. A `url` is checked as
  `CAPSA_SERVER_URL` is — a scheme, a host and a port at most. A `token_env` matches `[A-Z][A-Z0-9_]*` and names the
  variable the server's token is read from.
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
which another machine reaches only behind an address of its own: pass `--url`. Without the flag the address
is warned of when it is plain http to a host another machine reaches, as `--url` is — the bearer token
travels to that host in clear: put TLS in front of `/mcp`. The name and the address are checked by the
file's own rules before the token is made — a refused one is exit 2 and mints nothing; a warning refuses
nothing, and the token is minted all the same. A name the file already has is not refused here: the line
is checked by the file's rules and not against the hub's file — usually on another machine — and at its
start the hub refuses a name that stands twice, naming the server; the token stands until it is revoked.
The variable a line names is derived from the name: two lines minted by capsa never share one, a line
written by hand may, and the reader allows a variable shared on purpose. `--hub` goes alone: with
`--client` or `--transport` it is a usage error.

## 2. One door

`capsa hub` opens no database and takes no `CAPSA_SERVER_URL`. The two named together is exit 2 — the
environment's server, or a file's beside the environment's servers file, alike. A database the environment
names is exit 2; a database an env file alone names is no second door (the command opens none). Without
`CAPSA_SERVERS_FILE` anywhere: exit 2 naming it, before stdin is read.

## 3. The routing

Every call of a tool carries `server`: the name of one server of the file.

- With several servers, a call without `server` — to any tool but `memory_search`, which asks every server
  ([§8](#8-several-servers-at-once)) — or with a name the file does not have, is refused before anything is sent: an
  `isError` answer naming what was asked and the file's names.
- With one server alone, `server` is never needed: the call goes to it, and a `server` naming it is accepted.
- **Before the call is sent, `server` is taken out of the arguments: no server sees it.**

What passes is the bridge's ([docs/mcp.md](mcp.md) §7): the request is posted to its server's `/mcp` as the
revision in force says, and the answer is written to stdout as it came — `structuredContent`, `isError` and the
byte budget are the server's. A line of stdin is read under a bound, `MaxRequestBytes` — 4 MiB, the number a
request body is bounded by at the server's door: a line over it is dropped up to its newline, counted with the
lines that are not messages, and the next line is carried. Requests are carried as they come, not one behind
another; stdout has one
writer; `notifications/cancelled` closes that call's stream and its answer is not written — a call asked of several
servers alike: its workers leave their places at once, and an answer of a server that comes after is written never;
`CAPSA_SESSION`,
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
  call, by its name: work, home») — and with several servers adds it to `required`, of every tool but
  `memory_search`: its `server` is described in its two forms and is not required — a search that names none asks
  every server ([§8](#8-several-servers-at-once)). `memory_whoami` and `memory_health` say in their description that
  `all` is taken; `memory_changes` and `memory_list` say it in the description of their `server` — `all` asks every
  server and answers one page ([§9](#9-a-page-across-servers)).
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
- `events/poll` is carried as a call is: to the server it names as `server` — taken out of its params before it
  is posted — and with `server: "all"` answered as one page ([§9](#9-a-page-across-servers)).
- `events/stream`, `events/list`, `resources/*`, `prompts/*`, `logging/*` and `completion/*` — `MethodNotFound`
  (-32601): not built in the hub. A client that wants a stream connects to that server's `/mcp`.

## 6. The start, and `--check`

Before the first byte of stdin is read, one `ping` asks each server, in parallel, whether it is there and its
token is active. A server not reached, or refusing its token: one line on stderr naming the server — and for a
refused token the variable `token_env` names, never its value. **The hub goes on with the servers that
answered; none answered is exit 1.** A server whose ping answered keeps the ping's connection; any other's is ended
at the start, and its next call makes a connection of its own — nothing is posted on a connection the client
library failed.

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

## 8. Several servers at once

Three reads ask every server at once: `memory_search`, `memory_whoami` and `memory_health` take `server: "all"`; and
while the file names several servers **a search that names no `server` asks all** — every server is the search's
default. With one server `all` is that one, and the call is carried as every call is.

- **Each server is asked the same call once**, in parallel, eight at a time at the most: the arguments as they came,
  `server` taken out. The hub posts a call again never.
- **A search answers one list** — the search's own shape, which a client parses as before, with `mode: "federated"`
  and two differences. Every hit carries `server`. And `servers` holds one entry a server asked, in the file's order:
  `{server, mode, hits, low_confidence, truncated?, hits_dropped?, fallback_reason?, fallback?, reranker?, error?}`
  — its own words as it sent them. `hits` is how many it answered, `hits_dropped` how many of its hits the one list
  left out.
- **The order is round-robin**: the first hit of each answering server in the file's order, then the second of each,
  and so on — each server's hits in the order it gave them. No score crosses a server: the models differ, and the hub
  ranks nothing and diversifies nothing.
- The list is cut to the call's `limit` when the call names one — each server answered under it, and the one list is
  cut to it again; with none named the hub cuts nothing, each server having answered its own default — and then to the
  hub's byte budget — `CAPSA_MCP_MAX_RESULT_BYTES`, read as a server reads it, 32 KiB by default: whole hits from the
  end. `truncated` is true then, and the top-level `hits_dropped` counts what the hub dropped. A budget that
  cannot hold the entry of every server with nothing in it refuses the call before any server is asked, naming
  the setting.
- `low_confidence` is true only when every answering server says so.
- **One list, no cursor**: a federated search never answers `next_cursor`, and a server's `memory_search` has none
  to give. The one list is cut to the call's `limit` and to the hub's byte budget; what is left out is had by a
  larger `limit` or a narrower `query`, asked of a server by name.
- **Never a silent server**: one not reached, refusing the call or answering an `isError` is an entry with its error —
  the server's words, or the hub's («not carried», or the outcome unknown: the same two a one-server call answers,
  [§3](#3-the-routing)). One server failing does not fail the call; the call is an `isError` only when every server
  failed, its text naming each. What the failed servers said is in a search's answer whatever the hits, and no
  budget of a server bounds several together: when together they would take the answer over the hub's byte budget,
  each is cut to the same number of bytes — the most the budget holds, `…` for an end — and the hits take what is
  left; the text of the call names the cut words.
- `memory_whoami` and `memory_health` with `all` answer `{servers: [{server, …the server's answer as it came…}]}`
  in the file's order — or `{server, error}` for one that failed; an entry the byte budget took is named under
  `dropped`. Asked of one server by name, both are carried as every call is.

## 9. A page across servers

Three calls answer a page, and each takes `server: "all"`: `memory_changes`, `memory_list` and `events/poll`. Every
server is asked once and the hub answers **one page and one cursor**, which a client walks to its end. With one server
`all` is that one, and the call is carried as every call is.

- **The page is one.** Every row carries `server` beside its other keys, its bytes as the server sent them. The two
  feeds — `memory_changes` and `events/poll` — are merged **by their stamps, the oldest first**; the listing **by its
  own order, the concept's key ascending** across the servers asked; a tie by the file's order. The page is a prefix of
  that order: the first rows that the call's page size and the hub's byte budget hold, whole rows from the end.
- **The page's keys are a server's**, and each page carries `servers` — one entry a server asked, in the file's order:
  `{server, rows, more, error?}` — `rows` how many of its rows the page keeps, `more` whether its walk goes on,
  `error` the server's words, or the hub's, when it failed. `memory_changes` answers `changes`, `next_cursor` and
  `has_more`; `memory_list` answers `concepts` and `next_cursor` alone, as a server does — present while more follows,
  absent at the end; `events/poll` answers `events`, `cursor`, `hasMore`, `truncated` and `nextPollMs` — the last the largest any
  server asked for, and `truncated` true when the page keeps fewer rows than the servers answered: they follow on the
  next page.
- **A page size named is a share a server.** When the call names its size (`limit`, `limit`, `maxEvents`) the hub sends
  each server asked the size rounded up over the servers asked, so the whole pages stand near the call's size, and the
  merged page is cut to the call's size. With none named nothing is narrowed: each server answers its own default, and
  the budget's cut stands. The other arguments go to a server as they came, `server` taken out.
- **The cursor is the hub's** — `next_cursor`, `cursor` for `events/poll`: opaque, the base64url of a JSON object, as a
  server's is made. It names a position a server — the server's own `next_cursor` when every row it answered stands in
  the page, the cursor the call sent it otherwise — and the page size the continuation sends it. **A continuation while
  some server has more is a walk: it asks those alone**, each from its own position; a server that has no more is not
  asked by it, and a server the cursor does not name — added to the file since — is not asked at all: a new call takes
  it in from the start.
- **After a page a server is whole, cut or untouched.** Whole — every row it answered is in the page: asked by a walk
  again only if it said more follows, from its own next, and by a poll from that place. Cut — some of its rows are in
  the page and some stand past the cut: asked
  again from the cursor the call sent it, with the rows this page kept as its page size. Untouched — it answered rows
  and none reached the page: asked again from the cursor the call sent it, with the page size it was asked. **A row may
  repeat once, after a cut; none is ever lost**, and the walk keeps the merged order — a reader that marks its place by
  the last stamp is right.
- **A feed's cursor is a position — a poll.** `memory_changes` and `events/poll` answer their cursor at the end of a
  walk too, with `has_more` (`hasMore`) false: it carries **every server's place** — the servers of the last page by their
  own next, and those that finished on an earlier page by the place they finished at — none with more. A cursor with no
  more is not a promise of more: it is where the walk stands. **The next call with it asks every server from its place**
  and answers what is new since — one page, merged as above, and a new cursor: a poll. **A first call that opens a
  baseline** — no cursor, no `since` — answers the empty page and the cursor of the baselines, every server's head, so
  the next call with it sees every row stored since. A server that fails on a poll keeps the cursor the call sent it,
  with more, and is asked again. The listing keeps the walk's rule alone — a cursor while more stands, none at the end:
  a listing is walked, not polled.
- **A failed server is never silent and never a walk's end.** One not reached, refusing the call or answering an
  `isError` is its entry with its error ([§3](#3-the-routing)), and a continuation asks it again with the cursor and the
  page size the call sent it. The call is an `isError` only when every server failed, its text naming each.
- **The cursor is bound to its call.** The tool's name and the arguments a server's cursor binds — the listing's
  filters, the feed's `bundle` and `path` — are in it. A cursor sent to another tool, with other arguments, or beside
  an opening of its own (`since`, `since_time`, another `cursor`) is refused before any server is asked, never
  reinterpreted. It is not signed: it grants nothing a token could not ask for itself.
- **A budget that cannot hold the page's cursor** — the entry of every server with no row — refuses the call before
  any server is asked, naming the setting.

## 10. What is not built

| Not built | Why |
|---|---|
| A stream of events (`events/stream`) | A stream is one server's; the hub swallows the client's notifications and initialises no server. Connect to that server's `/mcp` for the Events extension. |
| The hub behind a URL | A door others reach needs a token of its own and a say over who reaches what: that is a server, with its rights, not a client's process. |
| A claim across servers | A lease is one server's: a task is claimed where it lives, and no lease spans two. |
| A tool renamed by its server | The union is by name as the server lists it; the hub renames nothing. Two servers that list one name differently are described by the first, and a call to the second is sent as the first described it. |
