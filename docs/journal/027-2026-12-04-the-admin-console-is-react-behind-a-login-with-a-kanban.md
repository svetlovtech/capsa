# 027. The admin console is a React application behind a login, with a Kanban board (2026-12-04)

## Context

The owner's directions of 2026-12-04, in the order they came: «MCP+WebGUI на
Golang пишем. WebGUI давай наверно бандл на react»; «нужна авторизация
какая-нибудь к webgui. Подумай как лучше это сделать, можно в теории на
HelixDB базироваться по auth ну это как вариант»; «Я бы хотел посмотреть
админку только в ней не должно быть доступа сторонним и во вне был доступ»;
«А в админке хотелось бы видеть Kanban удобный и крутой с возможностью
редактировать его».

What was there: one page of HTML, CSS and script without a framework (3,949
lines under `internal/adminui/static/`), served on loopback, with the admin
token pasted into the browser's session storage and sent as a bearer header.
No login, no users, and nothing shown for a task: the console has no view of
them.

Read the same day: React 19.3.1 and Vite 8.4.1 (the npm registry); the MCP
specification 2026-07-28 — authorization is optional, an HTTP server *should*
conform to its OAuth 2.1 flow, and a stdio server *should not*, taking its
credentials from the environment instead; the HelixDB documentation — a
self-hosted server has no authentication and no TLS. Probed on the image
`ghcr.io/helixdb/helixdb:v0.0.21`: six clients creating one key under a
unique index leave one node (five `unique_constraint_violation`); two writers
of one node conflict (38 of 100 sends) and four writers of a counter node too
(58 of 160); OWASP's Password Storage Cheat Sheet gives PBKDF2-HMAC-SHA256 a
work factor of 600,000 iterations.

## Decision

**1. The console is a React application.** Vite builds one bundle; the Go
binary embeds it, and the built bundle is committed, so `go build` and CI
need no Node — only a change to the page does. The Content-Security-Policy
is what it was: no inline script, no inline style. The design tokens and the
rules of `internal/adminui/DESIGN.md` carry over. *Rejected:* the page
without a framework (a board that is dragged, edited and kept current is
where a framework pays for itself); the bundle served apart from the binary
(a second thing to deploy).

**2. A login, and its users and sessions in the same store.** A `User` node
holds a login (unique by index) and a password hash; a session is a
short-lived token of capsa's own, bound to the user, carried in an HttpOnly
cookie that only the admin API accepts — `/mcp` never reads a cookie — and
refused when the request did not come from the console's own origin. The
first user is made from the command line (`capsa user add`). Passwords are
hashed with PBKDF2-HMAC-SHA256 at 600,000 iterations, from Go's standard
library: no new dependency. *Rejected:* one shared password (no name in the
audit log, and nobody to revoke alone); an external identity provider (a
second service to run); the token pasted into the browser, which stays for
scripts and is no way for a person.

**3. Access from outside is the operator's tunnel or the operator's TLS,
never a port of capsa's own.** The server binds loopback. A person reaches
the console through an encrypted tunnel to the machine, or behind a reverse
proxy that terminates TLS — and there the login decides who enters. An
agent's two forms stay as they are: the remote `/mcp`, and `capsa mcp` on
the agent's machine, speaking to the server over a private network.
*Rejected:* capsa terminating TLS itself (a certificate to manage in every
install, for a product that stands on minimum effort).

**4. The console has a Kanban board of the tasks.** The columns are the task
statuses — open, in progress, done, failed, cancelled — so that people and
agents read the same state. A card is a task; moving one is the transition an
agent would make, through the same service methods, under the same lease,
version and audit row. In the open column the ready cards come first and a
blocked card names what it waits for; a claimed card names its holder and
when the lease ends. Cards are created and edited on the board (title, body,
dependencies), and the board is kept current from the change feed. The board
asks two things of the model: a `cancel` and a `reopen` transition, and an
order within a column that `task_claim next` honours — the board's order is
the agents' queue.

## Consequence

**What it gives.** People and agents on one board: a person plans and
reorders, an agent takes the first ready task; the audit log names the person
who moved a card. A console that can be shown from anywhere, to anyone with
an account and nothing to anyone without one.

**What it costs and commits us to.** Node for whoever changes the page, and
a browser-level test of the board. The rules of a session cookie — same site,
secure, the origin check — on the admin API alone. Two transitions more in the
task model and a priority on a task: a store change, and the export carries
it as an `x-capsa-` key. The server's instructions and the task tools change
first, so that an agent reads the board's order as its queue.

Until the new console is built, the 0.2.0 page is what there is: it was
served for the owner on loopback on 2026-12-04, with a token, to be reached
through a tunnel.

## Evidence

The owner's words, in Context. The store it all stands on: `internal/helixdb`
(commit e7d5a6f). The task tools' first step — the sentence in the
instructions, the open work by default, `derived_from` on a task — in the
commit after this entry. The task journal (P3b, 2026-12-05): a note is a
`TaskNote` node behind the task's `HAS_NOTE` edge — **the owner's choice was
open**, PLAN §3's recommendation taken as the default, and the owner may
overturn it with one word — with no counter and no version (the order is the
node's own id); its head rides a claim's own request, so a claim sends no
request more, and a renewal carries none; the count on `task_list` is one
read of the edges that leave the page's tasks, counted in the store
(`internal/store/task_notes.go`, `internal/service/tasks.go`,
`internal/mcp/tasks.go`, `internal/api/admin.go`). Who holds a task (P3c,
2026-12-05): the lease carries a session, a harness and a machine beside the
holder — **the owner's choice was open**, and three defaults were taken: no
hint is kept from one request to the next (capsa's server is stateless), so
the harness is the client's `clientInfo` where the request carries it — the
handshake over stdio, the `_meta` over HTTP under 2026-07-28 — and
`unknown` where it does not; `CAPSA_SESSION`, `CAPSA_HARNESS` and
`CAPSA_MACHINE` are not settings (they name a caller, as the headers do, and
`capsa mcp` alone reads them); and a value the transport gives wins over the
parameters of `task_claim`, which fill what it left empty
(`docs/mcp.md` §6, "Who holds a lease"). The login (P3d, P3e,
2026-12-05): the store of users and sessions in the commits `870b337`,
`18fff46`, `6f1075c` and `7b05577`; the login itself in `98a44a4` (the
service: PBKDF2-HMAC-SHA256 at 600,000, the throttle, the sessions' doors),
`593a6de` (`bearer.WrapAdmin`, the origin check, the loopback rule, the pin
that `/mcp` reads no cookie), `f36bc84` (the three routes, the console on
loopback alone, the janitor) and `ee48793` (`capsa user …`, the doctor's
`users`, one line at start) — on the branch of the console, the hashes stable
under the merge into the stream. **The owner's choice was open**, and the
defaults taken were: a session is twelve hours, absolute, with the `admin`
scope alone and no bundle restriction (`skills` is not implied, as for a
token); `Secure` only when `X-Forwarded-Proto` says https, because behind a
tunnel the cookie must still be sent; a throttled login is 429, not 401;
`capsa user enable` exists beside the four commands planned; the doctor's «no
user» is a warn, since agents reach `/mcp` without a user. Open for the
owner: behind the operator's proxy every browser is one peer to the
throttle. **The console's shell** — the React bundle committed
and embedded, its hash checked by a test; the policy on the built files; the
login form as the gate; the old page at `/admin/legacy/` — in the commit
`cd85f74` (`internal/adminui/`, with the drive of its step: 42 checks against
a stub of the login's routes, then 45 — 0 failures — against a live instance
of them on 2026-12-05, the page of one branch and the routes of another
through a loopback proxy until they are merged; `internal/adminui/DESIGN.md`,
«Checking the page»). The old page — its mount `/admin/legacy/`, its files
and its tests — is removed in `3d1427a`, on the tree where all seven screens
are joined (2026-12-06): a bookmark of the mount answers the application's
page. With the removal: the catalogue's table scrolls inside its pane —
at 390px it widened the page, a defect the drive of the removal found —
in `6fb8f7f`; `internal/adminui/DESIGN.md` is rewritten for the application
in `8c9947e` and `fa801ac` — the words, the tokens as the bundle has them
in both modes, the navigation by the three users' tasks, a paragraph a
screen, every drive with its count, and the slop audit of the built page,
which leaves two findings open (the episode log's Content column at 390px
has no least width; every checkbox is the browser's own blue); the landing
page's dead `seal` registration is cut in `90d9069`. The board: the read and the move in `12b3099`, the
screen in `0c53ab0` with the three defects of its drive against a stub fixed
in `808188a` — 47 checks against the stub, then 52, 0 failures, against a
live instance on 2026-12-06 (a login, four tasks created through the admin
API, an agent over `/mcp`), the drive finding one defect more, the grip's
dots under the 4.5:1 of AA, fixed in `03c793b`; its measures in `0ca1def`
(`docs/design.md`). The card's editor (2026-12-06): the service and the
routes in `665876c`, the screen in `b620934`
(`internal/service/board.go`, `internal/api/board.go`,
`internal/adminui/ui/src/board.jsx`) — one write, `PutConcept`'s, under
journal 021's rule, its row `concept.edit`. The newest note on the card
(2026-12-06): the store and the service in `f439687`, the screen in
`c1e9320` — one bounded read more beside the count's, at most a note a
card, as it is stored. Not built yet: the poll's move to the change feed's
own route, which waits for the feed's screen.
