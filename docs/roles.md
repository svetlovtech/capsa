# Roles and levels

Who may do what in an installation. A user of the console has a **role** in the installation — `admin` or
`user` — and a member's grant on a base carries a **level** — `read`, `write` or `owner` — and the **tool
groups** they may use there (the last section). The roles below
are three words for what these two properties give; the tables under them say, for each, what is built
and what is not. Nothing here promises a row that says **not built**.

## The three roles

| Role | What it is | What is built |
|---|---|---|
| **admin** | A user whose role is `admin`. The installation is theirs: every base and the routes of the installation. There may be many; the last one is never demoted. | All of it. |
| **owner** of a base | A member whose grant on that base is at `owner`. One user is the owner of a base and a reader of another: the level is on the grant, not on the user. | The base is read and stored in, as for a member at `write`. The owner's own hand — the members, the tokens and the name of the base — is **not built**. |
| **user** of a base | A member whose grant on that base is at `read` or `write`. | At `read` the base is read; at `write` it is stored in too. |

A grant made before levels were recorded is at `write`: nobody loses what the grant gave. A user of role
`user` is given at least one base; a user whose last base is deleted is closed out at the next request of
a live session of theirs.

## Tokens beside them

A token carries scopes — `read`, `write`, `admin` — and, optionally, a restriction to some bases. A scope
does not imply another: `write` is not `read`, and `admin` alone opens no route of `/api/v1`, whose lines
are behind `read` or `write`.

A session's cookie becomes a token at every request, and it is the request's own:

- **On a route naming a base** (`{slug}` in its path) it is the member's level on that base: `read` at
  `read`; `read` and `write` at `write` and at `owner`; over that base alone. A base the member is not
  given is 404, as an unknown one. A level below the route's need is 403, naming the scope.
- **On a route naming no base** (`GET /api/admin/bundles`, `GET /api/admin/changes`) it is the union of
  the grants: `read` always, `write` when some grant is at `write` or `owner`, over the granted bases
  alone. The admin API's search (`GET /api/admin/search`) is the admin's alone: a member's search is
  **not built**.
- **An admin's session** is a token with `admin` over every base, whatever the route names.

The session is read at every request, so a level given, taken or moved is seen at the next one, with no new
login. The MCP door and `/api/v1` read no cookie: a token alone opens them.

## The installation

| Action | An admin's session | A member's session | A token |
|---|---|---|---|
| See every base | yes | the bases they are given, each with their level | a token restricted to some bases: those alone |
| Make a base · delete a base | yes · yes | no (403) · no: 403 on a base they are given, 404 on another | `admin` · `admin` |
| Users: make one, disable and enable, the role, a new password, the bases and their levels | not built on a route: the command line (`capsa user …`), which holds no token of its own | no | — |
| Make an admin, demote one (never the last) | the command line (`capsa user role`) | no | — |
| Tokens of the installation: list, make, revoke | yes | no (403) | `admin` |
| The server's configuration (embeddings, reranker) | through the files on the server; **not built** in the console | no | — |
| Status, stats, usage, the query log, the audit log, the journal, the update check | yes | no (403) | `admin` |
| A search (`/api/admin/search`), the pulse | yes | **not built** (403) | `admin` |
| The console | every screen | the screens are an admin's as yet: **not built** for a member | — |

## A base

| Action on a base | An admin's session | A session at `owner` | A session at `write` | A session at `read` | A token |
|---|---|---|---|---|---|
| Concepts, versions and chunks; the lint report; hygiene; tasks; the task's journal; the change feed of the base; the base exported as an archive | yes | yes | yes | yes | `read` |
| Search inside the base | yes (`GET /api/admin/search`) | **not built** (403) | **not built** (403) | **not built** (403) | `GET /api/v1/search`: `read`; `GET /api/admin/search`: `admin` |
| Store, edit and deprecate a concept; a task's transitions and its notes; the lint's fixes; a base imported from an archive | yes | yes | yes | no (403, naming `write`) | `write` |
| A lease, the map of a base, the board, the move, the form and the edit of a task, the reorder | yes | no (403) | no (403) | no (403) | `admin` |
| List the members and their levels | the command line (`capsa user list`) | **not built** | — | — | — |
| Add a member, remove one, change a level | the command line (`capsa user bundles`); a base may stand with no owner: it is the installation's | **not built** | no | no | — |
| Tokens of the base (`read` or `write`, restricted to it): make, list, revoke | yes — a token of the installation restricted to the base (`capsa token create`); no route of a session's | **not built** | no | no | — |
| The base's title and description | **not built** on a route | **not built** | no | no | — |
| Delete the base | yes | no (403) | no (403) | no (403) | `admin` |
| Leave the base | a grant is taken from the command line (`capsa user bundles`) | **not built**: a member's own hand | **not built** | **not built** | — |

`/api/v1` has the rows marked `read` and `write` behind those scopes, for a token alone; its one search
(`GET /api/v1/search`) and its edit and its deprecate of a concept are on that door alone.

## The routes

The table of the routes (`internal/api/v1.go`) is walked by a test with a fixed set of callers — the
sessions of an admin, of a member who owns one base, writes in a second and reads a third, of that member
asking for a base they are not given, of a user whose grants are gone; the tokens `read`, `write` and
`admin`; and no credential. Every route is in one of five classes, and the class says what each session's
cookie is answered on the admin API:

| Class | The sessions | The routes |
|---|---|---|
| The installation | the admin alone | making a base, the tokens, the status, the usage, the update check, the statistics, the query log, the audit log, the journal, the admin API's search, the pulse |
| The installation, on a base | the admin alone; a base not given is 404 | deleting a base, a lease, the map, the board, the move, the form and the edit, the reorder |
| A base, at read | every member given the base; a base not given is 404 | the concepts, the versions, the chunks, the lint report, the hygiene, the tasks, the journal, an export of the base |
| A base, at write | `owner` and `write`; `read` is 403, naming `write`; a base not given is 404 | storing a concept, a task's writes, the lint's fixes, the notes, an import of a base |
| The union | every member given a base | `GET /bundles`, `GET /changes` |

A route added to the table with no line in the test fails it: the route is ruled here the day it is added.

## Giving a level

An admin gives and takes any level — today from the command line, which audits under `cli:user`:

```bash
capsa user add --login NAME --role user --bundles ops:write,docs:read   # a bare slug is at write
capsa user bundles NAME ops:owner,docs:read                            # the list replaces the bases
capsa user bundles NAME                                                 # lists them, each as slug:level
```

The same list with the same levels again moves nothing and writes no row; a level moved writes one. The
audit rows `user.add` and `user.bundles` name the user — by id and by login — and the bases, each as
`slug:level`, or `slug:level:groups` where the grant names some: identifiers alone, never a text.

**Not built: the owner's own hand.** These are the rules it will be held to, and none of them is a route today:

- An owner gives and takes levels on their base, and makes another owner; an owner takes nothing from
  another owner but their own grant.
- The last owner of a base is never removed by an owner's hand: an admin's alone.
- An owner's tokens are restricted to their base and carry `read` or `write`, never `admin`. A token that
  spans bases is the admin's.
- An owner does not delete a base: it holds other members' work. Deleting is the admin's.
- A member leaves a base; an owner leaves it when another owner remains.

## The tools of a grant

A grant carries, beside the level, the **tool groups** the member may use on its base: `memory`, `tasks`,
`lint`, `core` and `literal` — the installation's five. **A grant that names no group has every group of the
installation**: a grant made before the groups were recorded keeps what it gave, and the column's absence is
the default. A grant may name a group `CAPSA_TOOLS` leaves out; at the door it is as a token's, which is shown
no tool of a group the installation has off.

- **One door decides for a token and for a session.** A route's line in the table of the routes names the
  group it belongs to — `tasks` for the task routes, `lint` for the lint, its fixes and the hygiene, `memory`
  for every other — and the caller's groups, a token's own or the grant's, are held to it on `/api/admin` and on
  `/api/v1`. A route of a group the caller does not hold is 403, naming the group. The scope is asked first.
- **`memory` is never refused** to a token or a grant that holds the base. An administrator's session has every
  group on every route.
- On a route naming a base the session's token carries the grant's groups; on one naming none, what the
  grants share — and where any grant names none, every group.
- `GET /api/admin/me` and `GET /api/admin/bundles` answer the groups of each grant, absent where it names
  every group.

A grant is given as `slug:level:groups`, the groups apart by commas; a list is read as it is printed, so a base
that follows a grant with its groups is written `slug:level`. A group outside the five is a usage error before
anything is written:

```bash
capsa user bundles NAME ops:write:tasks,lint      # tasks and lint on ops; every other route of it is 403
capsa user bundles NAME ops:write                  # every group of the installation
```
