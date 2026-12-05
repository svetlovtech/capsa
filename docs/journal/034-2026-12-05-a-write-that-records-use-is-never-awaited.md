# 034. A search waits for no flush: a write that records use is never awaited (2026-12-05)

## Context

On the graph a write is awaited by default: the request returns once its write
is in the flushed write-ahead log (the rule of `internal/store/doc.go`, "A
sequence of requests"; journal 028 — a sequence ends with ONE awaited write).
The engine flushes every 100 ms by default, and `docker-compose.yml` named no
interval, so the shipped server ran at that. A search ended with two writes that
are not knowledge: a row of the query log, sent unawaited, and the token's
`last_used_at` touch, sent awaited. The rule made the touch wait for a flush,
and every search with it — 78.5 ms p50 against 17.4 at a 1 ms interval,
measured 2026-12-05 on a durable server. `memory_inbox` ended the same way.
Found by the audit of how capsa uses the engine (H1a); the owner ruled.

## Decision

Both writes are never awaited. The rule gets one exception, in `doc.go` and
`repo.go`, in these words: *a write that records use — a query-log row, a
token's touch — is never awaited.* A sequence's knowledge is durable before its
caller is told so, as before.

The recipe names the interval: `HELIX_WAL_FLUSH_INTERVAL_MS=5` in the compose
file, and in `docs/helixdb.md` and the setup skill for an operator who runs
`helix-server` as a plain process. capsa does not set an engine's variable on a
server it does not start.

Rejected:

- **A throttle on the touch**, once a minute per token. It saves one request of
  a search's four or five and nothing else measured: under eight parallel
  clients sharing one token the touch is no contention the clock sees (p50
  18.9 ms shared against 19.0 ms apart, at 1 ms), and with the touch gone the
  row is the request sent alone — awaited, it costs the same flush.
- **No exception, and the compose file alone naming the interval.** A search
  still waits one flush (20.0 ms p50 at 5 ms), and only where the compose file
  names the interval: a server run by hand stays at 100.

## Consequence

A search answers in 13.8 ms p50 at 5 ms and in 13.3 at 100 ms; a put still
awaits, and the interval is what it costs beyond its own work (70.3 → 22.3 ms
p50 from 100 ms to 5). What the exception gives up: a server killed inside one
interval after a search loses that search's row and that touch — rows of
statistics and a timestamp. What reads them is `QueryStats` and the console's
listings; no tool and no write path does. The rule is a comment and a test,
not a type: a new write path that records use follows the two, and one that
writes knowledge ends awaited.

The interval at 5 ms costs the server a quarter more CPU under a sustained
load of writes (30.1 → 38.1 ms a put) and 1.8 % of a core against 0.4 % when
idle.

## Evidence

- `TestSearchAndInboxSendNoAwaitedWrite` (`internal/service`): a search and an
  inbox call send no awaited request, read off `X-Helix-Await-Durable` by a
  transport of the test's own; a put still ends awaited.
- `TestTouchTokenIsNeverAwaited` (`internal/store`).
- Measured 2026-12-05 through `/mcp`, 100 calls each, p50 / p95 in ms, on
  `ghcr.io/helixdb/helixdb:v0.0.21` with `HELIX_DATA_DIR` on an ext4 volume of
  one Linux host (the host was busy — a load average of 1.3 to 4.9 — so rows
  that differ by less than 5 ms are the same row):

  | interval | a search before | a search after | a put before | a put after |
  |---|---|---|---|---|
  | 1 ms | 17.4 / 22.5 | — | 19.9 / 25.9 | — |
  | 5 ms | 20.0 / 25.4 | 13.8 / 21.4 | 22.3 / 28.9 | 21.5 / 31.4 |
  | 100 ms | 78.5 / 85.1 | 13.3 / 19.1 | 70.3 / 80.1 | 77.3 / 84.7 |

  The flush's own cost at 1, 5, 10, 20 and 100 ms — the server's CPU a put,
  its CPU when idle, the log's growth — is the table of
  `docs/helixdb.md`, section 6. Not measured: another disk, a load other than
  ten puts a second, a clean stop with unawaited writes behind it.
