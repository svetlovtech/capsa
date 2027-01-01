# Roles and levels

Who may do what in an installation. A user of the console has a **role** in the installation — `admin` or
`user` — and a member's grant on a base carries a **level** — `read`, `write` or `owner` — and the **tool
groups** they may use there (the last section). The roles below
are three words for what these two properties give; the tables under them say, for each, what is built
and what is not. Nothing here promises a row that says **not built**.

## The three roles

| Role | What it is | What is built |
|---|---|---|
| **admin** | A user whose role is `admin`. The installation is theirs: every base and the routes of the installation. There may be many; the last one who can sign in — an enabled one — is never demoted and never disabled. | All of it. |
| **owner** of a base | A member whose grant on that base is at `owner`. One user is the owner of a base and a reader of another: the level is on the grant, not on the user. | The base is read and stored in, as for a member at `write`, and a token is made for a member of it (the section on a token for an account). The owner's own hand on the members, on the record and on the life of the base is the section of that name. |
| **user** of a base | A member whose grant on that base is at `read` or `write`. | At `read` the base is read; at `write` it is stored in too. |

A grant made before levels were recorded is at `write`: nobody loses what the grant gave. A user of role
`user` is given at least one base; a user whose last base is deleted is closed out at the next request of
a live session of theirs.

A task is addressed to an account that holds a grant on its base, at any level, or to an administrator:
`task_create` and `task_update` with `action: assign` refuse another, naming the login and the base
([tasks.md](tasks.md)).

## Tokens beside them

A token carries scopes — `read`, `write`, `admin` — and, optionally, a restriction to some bases. A scope
does not imply another: `write` is not `read`, and `admin` alone opens no route of `/api/v1`, whose lines
are behind `read` or `write`. The lines of the console alone are on `/api/admin`, behind `read` or `write`
and on `/api/v1` never; a token reaches them with the scope the line names — and with `admin`, as every
route of `/api/admin`.

A session's cookie becomes a token at every request, and it is the request's own:

- **On a route naming a base** (`{slug}` in its path) it is the member's level on that base: `read` at
  `read`; `read` and `write` at `write` and at `owner`; over that base alone. A base the member is not
  given is 404, as an unknown one. A level below the route's need is 403, naming the scope.
- **On a route naming no base** (`GET /api/admin/bundles`, `GET /api/admin/changes`, the search and the
  pulse of `/api/admin`) it is the union of the grants: `read` always, `write` when some grant is at
  `write` or `owner`, over the granted bases alone: the answer names the granted bases and no other.
- **An admin's session** is a token with `admin` over every base, whatever the route names.

The session is read at every request, so a level given, taken or moved is seen at the next one, with no new
login. The MCP door and `/api/v1` read no cookie: a token alone opens them.

## The installation

| Action | An admin's session | A member's session | A token |
|---|---|---|---|
| See every base | yes | the bases they are given, each with their level | a token restricted to some bases: those alone |
| Make a base · delete a base | yes · yes | no (403) · a base they own, under `?confirm=<slug>` (400 without it); a base they are given below `owner` 403, another 404 | `admin` · `admin` |
| Users: make one, disable and enable, the role, a new password, the bases and their levels | yes: the six routes under `/api/admin/users` — the command line's calls over HTTP, with the same refusals and the same audit rows | no (403) | `admin` |
| Make an admin, demote one (never the last who can sign in) | `PUT /api/admin/users/{login}/role`, or `capsa user role` | no (403) | `admin` |
| Plugins: see which are on, turn one | yes: `GET /api/admin/plugins` and `PUT /api/admin/plugins/{id}` — 409 while `CAPSA_PLUGINS` names the plugins, for the configuration is the whole truth ([plugins](plugins.md)) | no (403) | `admin` |
| Tokens of the installation: list, make, revoke | yes | no (403): the token routes answer the session's own account alone (the section on a token for an account) | `admin` |
| A token's webhook: set, change or clear | yes: `PUT /api/admin/tokens/{id}/webhook`; an empty `url` clears | no (403) | `admin` |
| A connection of a base — a folder of a provider followed: see, make, change, drop, sync now | yes: `GET` and `POST /api/admin/bundles/{slug}/connections`, `PATCH` and `DELETE …/connections/{id}`, `POST …/connections/{id}/sync` — the secret in no answer | no (403); a base not given is 404 | `admin` |
| A base's files listed — the rows of its assets, no byte of a file | yes: `GET /api/admin/bundles/{slug}/assets` — a page by the cursor, by `state` and `connection` | no (403); a base not given is 404 | `admin` |
| The server's configuration (embeddings, reranker) | through the files on the server; **not built** in the console | no | — |
| Status, stats, the documents first written over the last days (`GET /recent`), each number of Home beside last week's (`GET /trends`), usage, the query log, the audit log, the update check | yes | no (403) | `admin` |
| What the agents asked and did not find (`GET /api/admin/queries/misses`, `GET /api/v1/queries/misses`) | yes: every base | yes: over the bases they are given | `read`, or `admin`: over the bases the token is given |
| The journal | yes: every row | their own calls and every row of a base they own; `bundle` narrows to one given | the same | the same | `admin`: every row; another scope 403 |
| A search (`/api/admin/search`), the pulse, the freshness of the documents (`GET /pulse/freshness`), the documents that grow fastest (`GET /pulse/growth`) | yes | yes: over the bases they are given | `read`, or `admin` |
| The console | every screen | the rail is drawn by the role and the grants; every screen asks what the session is answered, and a write is offered where the grant gives it. An owner's own hand on a base — its members, its record and its tokens, and its deletion — is the screen **Bases** under Memory (`/base`). A member's own tokens are **not built** in the console as yet — `POST /api/admin/tokens` with their session's cookie makes them (the section on a token for an account) | — |

## A base

| Action on a base | An admin's session | A session at `owner` | A session at `write` | A session at `read` | A token |
|---|---|---|---|---|---|
| Concepts, versions, chunks and the succession of a concept; the trash of the base (`GET /bundles/{slug}/trash`); the lint report; hygiene; the review of the base; tasks; the task's journal; the change feed of the base; the base exported as an archive | yes | yes | yes | yes | `read` |
| Search inside the base | yes (`GET /api/v1/search`, `GET /api/admin/search`) | yes: over the bases they are given | yes: over the bases they are given | yes: over the bases they are given | `read`; on `/api/admin/search` also `admin` |
| Store, edit and deprecate a concept; a file stored as written and its text read as a Document; a stored file read back by its hash; a task's transitions and its notes; the lint's fixes; a base imported from an archive | yes | yes | yes | no (403, naming `write`) | `write` |
| A lease, the map of a base, the board, the form of a task | yes | yes | yes | yes | `read`, or `admin` |
| The move, the edit and the reorder of a task | yes | yes | yes | no (403, naming `write`) | `write`, or `admin` |
| List the members and their levels | yes (`GET /api/admin/users`, or `capsa user list`) | `GET /api/admin/bundles/{slug}/members` | no (403, naming `owner`) | no (403, naming `owner`) | `admin` |
| Add a member, remove one, change a level | `PUT /api/admin/users/{login}/bundles` or `capsa user bundles`, or the two routes of an owner; a base may stand with no owner: it is the installation's | `PUT` and `DELETE /api/admin/bundles/{slug}/members/{login}`: at `read` or at `write`, one grant in one write; never an owner's grant and never themselves | no (403, naming `owner`) | no (403, naming `owner`) | `admin` |
| A token for a member of the base (`read` or `write`, restricted to it): make | yes — `POST /api/admin/tokens` with `for`, or `capsa token create --for` | yes: for a member at `read` or at `write`, never another owner | no (403) | no (403) | — |
| A token of the installation restricted to the base | yes (`capsa token create --bundles`) | no | no | no | — |
| The base's title and description | `PATCH /api/admin/bundles/{slug}`; the slug never changes | `PATCH /api/admin/bundles/{slug}` | no (403, naming `owner`) | no (403, naming `owner`) | `admin` |
| The tokens restricted to the base alone: list | `GET /api/admin/bundles/{slug}/tokens` | the same route; an owner revokes nobody's token | no (403, naming `owner`) | no (403, naming `owner`) | `admin` |
| Delete the base | yes | `DELETE /api/admin/bundles/{slug}?confirm=<slug>`; without it 400 | no (403) | no (403) | `admin` |
| Leave the base | a grant is taken from the command line (`capsa user bundles`) or by the route above | **not built**: a member's own hand; an owner does not take themselves off | **not built** | **not built** | — |

`/api/v1` has the rows marked `read` and `write` behind those scopes, for a token alone; its one search
(`GET /api/v1/search`) and its edit and its deprecate of a concept are on that door alone.

## A token for an account

A token may be made for an account, and **it is never above the account's rights, read at each request**.
Who makes a token for whom:

| Action | An admin | The owner of a base | A member at `write` | A member at `read` |
|---|---|---|---|---|
| Tokens: for oneself | yes | yes (their bases, never `admin`) | yes (their bases, their level) | yes (`read` alone) |
| Tokens: for another | any account but an admin; the installation's tokens | the members of their base at `read` or `write` | no | no |

- **For oneself** is `POST /api/admin/tokens` with a session's cookie and no `for`: the token is the
  session's own account's. An administrator's session with no `for` makes the installation's token, and
  naming their own login one bound to the administrator's account.
- **For another** is `for`, the login of the account, in the body of that route — or `--for` on
  `capsa token create`, which is an administrator's and makes the installation's token without it. An
  administrator makes no token for another administrator: equal powers, and an owner makes none for an
  administrator's account. An owner's token for a member is restricted to the bases named, each one the
  owner owns, and carries `read` or `write`, never `admin`, with no tool group the owner lacks — those
  named, or the owner's groups on the bases named where none is; a member who is an owner on one of them
  is refused.
- **Within the account's rights, before anything is written.** A scope, a base or a tool group the account
  does not hold is 403, and an account that holds no base has no token made for it. `write` is held only
  where every base the token names is at `write` or `owner`, for a
  token's scopes reach each base it names; a tool group only where every grant in view gives it. A base that
  is no bundle, or that the maker is not given, is 404, as an unknown one.

**The rights as read now.** At each request the token's scopes, its bases and its tool groups are cut to what
the account holds at that request, in the one read that finds the token: the bases are those of its grants —
the token's own among them, or all of the account's when it names none; `write` stands only where every base
in view is at `write` or `owner`; `admin` is cut always; the tool groups are what the grants in view all
give — a grant narrowed to `core` gives no `memory`, so the token is left with `core` and what else they share.
So **a member removed from a base loses it through every token on the very next request**: a token that named
that base alone is refused as an inactive one; one that named others answers the base lost as an unknown one.
A token of a disabled account is refused as a revoked one. `memory_whoami` answers the rights as read now and
the account's login, so a client sees what was cut.

The token routes — `GET`, `POST` and `DELETE /api/admin/tokens/{id}` — are reached by the session of every
account. **The listing and the revoke:** a session that is not an administrator's lists its own tokens alone
— a token made for a member is the member's, not the maker's — and an account revokes its own; nobody revokes
another's but an administrator. **The installation's tokens, bound to no account, are an administrator's
alone**: the command line's, a bearer of the `admin` scope, and an administrator's session; a bearer that is
not an administrator's reaches no token route. The audit rows `token.create` and `token.revoke` carry the
account's id and, for a token made for another, who made it — identifiers, never a value. **A webhook** is
named at a mint — the `webhook` of `POST /api/admin/tokens`, on any token the session may make — and set,
changed or cleared after by an administrator's session alone; its row is `token.webhook`, and the secret is
shown the once.

## The routes

The table of the routes (`internal/api/v1.go`) is walked by a test with a fixed set of callers — the
sessions of an admin, of a member who owns one base, writes in a second and reads a third, of that member
asking for a base they are not given, of a user whose grants are gone; the tokens `read`, `write` and
`admin`; and no credential. Every route is in one of seven classes, and the class says what each session's
cookie is answered on the admin API:

| Class | The sessions | The routes |
|---|---|---|
| The installation | the admin alone | making a base, the status, the usage, the update check, the statistics, the recent documents (`GET /recent`) and their week against the one before (`GET /trends`), the query log, the audit log, the journal, the users' six routes, the plugins' two routes, a token's webhook (`PUT /tokens/{id}/webhook`), the reviewed set's three routes |
| The installation, on a base | the admin alone; a base not given is 404 | deleting a base; the curator's two writes: a document confirmed current (`POST …/verify/{path}`) and the open document merged into the one it duplicates (`POST …/merge/{path}`); a bundle's tree (`GET …/tree`); a base's reads (`GET …/reads`); a base's eval (`GET …/eval`) |
| A base, at read | every member given the base; a base not given is 404 | the concepts, the trash, the versions, the chunks, the succession of a concept, the lint report, the hygiene, the page of duplicates (`GET …/hygiene/duplicates`), the review, the tasks, the journal, an export of a base; the console's: a lease, the map, the board, the form of a task |
| A base, at write | `owner` and `write`; `read` is 403, naming `write`; a base not given is 404 | storing a concept, a file stored as written (`PUT …/files/{path}`), a file uploaded as an asset (`POST …/files`), a stored file by its hash (`GET …/files/{sha256}`), a task's writes, the lint's fixes, the notes, an import of a base; the console's: the move, the edit and the reorder of a task |
| The union | every member given a base | `GET /bundles`, `GET /changes`; the console's: `GET /search`, `GET /pulse`, `GET /pulse/freshness`, `GET /pulse/growth` |
| A token route | every session, a reader's included; one whose grants are gone is closed out (401). What the session may do there is the service's to rule | `GET /tokens`, `POST /tokens`, `DELETE /tokens/{id}` |
| A provider's call | every session, every token and no credential alike: the gate stands nowhere — the line is on `/api/v1` alone and is not loopback-only; the credential is the signature under a connection's secret, which the handler asks the service to verify | Dropbox's webhook: `GET /hooks/dropbox`, `POST /hooks/dropbox` |

The console's lines in the three rows are on `/api/admin` alone, behind `read` or `write`; the others of those
rows are on both APIs. A bearer is held on them to the scope the line names — or to `admin` — and its restriction
by base is the handler's: a base it was not given is 404, as an unknown one.

A route added to the table with no line in the test fails it: the route is ruled here the day it is added.
The two rows on a token for an account are asked cell by cell through the route with the session of each
account, in the same file.

**An inspected GET leaves no row in the journal — a session's alone, and never an export's.** The console's
switch, Inspect, marks every read of its pages with `?inspect=true`; on the admin API the recorder reads it
for a session's GET on every route, and the call is no row. A bearer's call is a row as before, and
`GET /bundles/{slug}/export` is a row for a session too, whatever the parameter says: an export is a read
out of the installation, not a page's look.

**A row of the journal keeps identifiers alone, and a read's keys are the store's own.** A row names the
token, the tool or the route, the slug the call names, the outcome and the wall time. A call that reads a
concept keeps its key — `target`, `slug/path` as the store holds it — and a read of several documents
(`memory_get` with `paths` or `sections`) keeps every key in `targets`, in the order answered, with `target`
the first of them. The GET of one concept on either HTTP door reads one concept per route and keeps `target`
alone, which a page answers as one `targets`. A refused path's text and a bundle the token may not read write
none.

## Giving a level

An admin gives and takes any level — from `PUT /api/admin/users/{login}/bundles`, which audits under the
caller (`admin:user:<login>` for a session, `admin:<token name>` for a bearer), or from the command line,
which audits under `cli:user`:

```bash
capsa user add --login NAME --role user --bundles ops:write,docs:read   # a bare slug is at write
capsa user bundles NAME ops:owner,docs:read                            # the list replaces the bases
capsa user bundles NAME                                                 # lists them, each as slug:level
```

The same list with the same levels again moves nothing and writes no row; a level moved writes one. The
audit rows `user.add` and `user.bundles` name the user — by id and by login — and the bases, each as
`slug:level`, or `slug:level:groups` where the grant names some: identifiers alone, never a text.

**The owner's own hand.** The lines are the console's — under `/api/admin` alone, on `/api/v1` never —
and each asks who the caller is on the base: an owner of it or an administrator goes through, a member at
`read` or at `write` is 403 naming `owner`, a session given nothing of the base is 404, and a bearer reaches
them by the `admin` scope alone. The rules each line is held to:

- An owner gives and takes a level on their base — `read` or `write` — and takes a member off it: one grant
  in one write, and the user's other bases stand as they were.
- **`owner` is an administrator's to give**: an owner makes no owner, changes no owner's grant and takes no
  owner off, their own grant included. An administrator does each.
- The last owner of a base is never removed by an owner's hand: an admin's alone. A member taken off keeps
  at least one base (409), under an administrator's hand too.
- An owner's token for a member is restricted to their base and carries `read` or `write`, never `admin`
  (`POST /api/admin/tokens` with `for`). An owner's token for themselves is over their bases, never `admin`.
  An owner lists the tokens restricted to their base alone and revokes nobody's: a token is its account's and
  an administrator's to revoke.
- An owner changes the title and the description of their base — the slug never changes — and deletes it
  under the slug typed again: `DELETE /api/admin/bundles/{slug}?confirm=<slug>`, 400 without it.
- **Not built:** a member leaves a base on their own hand, and an owner does not take themselves off.

The audit rows are `member.set` and `member.remove` (the base and the user), `bundle.update` and
`bundle.delete` (the base), under the name of the caller.

## The tools of a grant

A grant carries, beside the level, the **tool groups** the member may use on its base: `memory`, `tasks`,
`lint`, `core` and `literal` — the installation's five. **A grant that names no group has every group of the
installation**: a grant made before the groups were recorded keeps what it gave, and the column's absence is
the default. A grant may name a group `CAPSA_TOOLS` leaves out; at the door it is as a token's, which is shown
no tool of a group the installation has off.

- **One door decides for a token and for a session.** A route's line in the table of the routes names the
  group it belongs to — `tasks` for the task routes, `lint` for the lint, its fixes, the hygiene and the review, `memory`
  for every other — and the caller's groups, a token's own or the grant's, are held to it on `/api/admin` and on
  `/api/v1`. A route of a group the caller does not hold is 403, naming the group. The scope is asked first.
- **`memory` is never refused** to a token or a grant that holds the base. An administrator's session has every
  group on every route.
- On a route naming a base the session's token carries the grant's groups; on one naming none, what the
  grants share — a grant that names none gives every group and takes nothing from the answer, and where
  every grant names none, every group.
- `GET /api/admin/me` and `GET /api/admin/bundles` answer the groups of each grant, absent where it names
  every group.

A grant is given as `slug:level:groups`, the groups apart by commas; a list is read as it is printed, so a base
that follows a grant with its groups is written `slug:level`. A group outside the five is a usage error before
anything is written:

```bash
capsa user bundles NAME ops:write:tasks,lint      # tasks and lint on ops; every other route of it is 403
capsa user bundles NAME ops:write                  # every group of the installation
```
