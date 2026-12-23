# Plugins

A plugin is a feature the process can run without. Tasks is the first.

## 1. What a plugin is

A plugin is compiled in: nothing is loaded at run time; its package is
`internal/ext/<id>`, compiled with the binary, and the registry
(`internal/plugin`) is the index. An entry names a plugin by a stable,
lower-case `id` — the setting, the console and the store use it — and says
what the plugin owns: a **tool group**, whose tools and routes are the
plugin's, and the console's **section**. Whatever follows the group follows
the plugin:

- its tools, which stand in `tools/list` only while the plugin is on;
- its routes, on `/api/admin` and on `/api/v1` alike;
- the agreement's rule that names one of its tools, which is sent only where
  the tool is in the catalog;
- its section of the console, which leaves the rail while the plugin is off;
- the passes of the worker and the brief of the hook that belong to it.

A plugin that is off is **a feature gone, and its data stays**: nothing is
deleted, and turning the plugin on again brings back every tool, route and
screen over what stood.

A tool group no plugin owns — `memory`, `lint`, `literal` and `core` — is not
a plugin and is never turned off by one. `CAPSA_TOOLS` narrows the groups a
token is shown; a plugin that is off removes its group from every token.

How a plugin is written against the core — its one interface, what the core
offers it, the rule that keeps a capsa update from breaking it and the suite
that proves it — is the builder's page,
[plugins-contract.md](plugins-contract.md).

## 2. The catalogue

### Tasks

`id: tasks` — on by default; the group `tasks`; the section `/board`. Tasks
with a lease, claimed and closed by agents, and the Board that lists them.

| What it gives | Where |
| --- | --- |
| The tools `task_create`, `task_update`, `task_claim`, `task_list`, `task_note` | [tasks.md](tasks.md) §4 |
| The routes under `/bundles/{slug}/tasks`: the listing, the making of a task, `claim`, `claim-next`, `renew`, `complete`, `fail`, `release`, `cancel`, `reopen`, and `notes` — on both doors | [api.md](api.md) |
| The Board | The console, `/board` |
| Two passes of the worker: the leases that ran out are returned to `open`, and the ranks are filled | [tasks.md](tasks.md) §1 |
| The brief of `capsa hook session-start`: the open and the in-progress tasks | [hooks.md](hooks.md) |

## 3. Two sources and one rule

Whether a plugin is on comes from two places, and one rule reads them:

- **The setting** `CAPSA_PLUGINS`. Unset: the console decides. Set: a plugin
  is on if and only if the list names it — the configuration is the whole
  truth — and the console cannot change it.
- **The console**: an administrator turns a plugin ([roles](roles.md)). The
  word stands as it was written, and a plugin the console never set is in its
  default.

The state is read once at the first ask and held by the process; the worker
asks again once a tick, so another process's word is seen within a tick. A
table that cannot be read answers the defaults — every plugin in its default —
and is asked again after a minute. Its protection is the host's
([hardening](hardening.md)).

## 4. What turns off and what stays

**Turns off with the plugin:** its tools (a call to one is an unknown tool,
`-32602`), its routes (`404`, `{"detail": "the tasks plugin is off"}`), its
section of the rail, its passes of the worker, its line in the index of
`/api/v1`.

**Stays, because it is the core's:** the stored concepts of a task are
concepts still, and their versions; the lease rules of the store — a claimed
task is its holder's to write, by any door; the search's exclusion of tasks
from `memory_search` and the default `memory_list`; the import's
`claimed_left`. A lease that ran out is not returned to `open` while the
plugin is off, and is at the next tick after it is on.

## 5. The setting

`CAPSA_PLUGINS` is a comma list of the ids on. Empty: the console decides.
`none`: no plugin. An unknown name is refused at start. With a list the two
routes below answer `409`. `capsa doctor` names the plugins on in its
`plugins` row.

## 6. The two routes

Both are of the admin API alone, behind the `admin` scope, and answer `403`
to a token restricted to bundles: a plugin is the installation's.

| Route | The body | The answer |
| --- | --- | --- |
| `GET /api/admin/plugins` | — | `{"plugins": [the statuses]}`, in the registry's order |
| `PUT /api/admin/plugins/{id}` | `{"enabled": true}` or `{"enabled": false}`; any other shape is `400` | The one status |

A status is the plugin's `id`, `title`, `summary`, `default`, `enabled`,
`fixed`, `changed_at` (`null` when the console never set it), `changed_by`,
`group` and `section`. An id no plugin has is `400`. A write that changes
nothing writes no row. A write that changes something writes one row of the
audit log, `plugin.enable` or `plugin.disable`, whose path is the plugin's id
and whose detail is the id and a boolean; the change feed shows it.

The command line has the same two, where the database is: `capsa plugin list`
prints the statuses and `capsa plugin on ID`, `capsa plugin off ID` turn one
and print its status, with `cli:plugin` as the audit row's actor — an id no
plugin has is a usage error (exit 2), and with `CAPSA_PLUGINS` set the command
refuses (exit 1), naming the setting.
