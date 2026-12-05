# Memory, CPU, disk and mixed-client latency

These runs use a fresh persistent HelixDB graph and a synthetic OKF bundle.
The inputs contain no private material. Each corpus starts from an empty graph
so the 10,000-concept run does not inherit the smaller run's writes or caches.

## Reproduce

From the clone on a native Linux Docker host with Python 3.11+, Bash, curl and
GNU coreutils, run each command separately. Docker builds capsa from the
checkout and supplies the HelixDB image pinned in Compose. The launcher runs
the two image binaries as ordinary processes on loopback, records their image
identities and removes its temporary processes and data when it exits.

```sh
bash scripts/resources.sh 1000 resources-1000.md
bash scripts/resources.sh 10000 resources-10000.md
```

An empty `CAPSA_EMBEDDINGS_BASE_URL` measures the word search. For vectors,
run the same commands with an OpenAI-compatible endpoint,
`CAPSA_EMBEDDINGS_MODEL` and `CAPSA_EMBEDDINGS_DIM` set for that model. The
endpoint must be reachable by both processes. The import indexes the entire
corpus before the vector load. The benchmark checks which mode actually
answered each search. `RESOURCES_HOST_LABEL` optionally names the host in the
output.

To use a running installation, provide an empty, disposable graph. Point the
local CLI at the same graph with `CAPSA_HELIX_URL`, and supply the MCP bearer
in `CAPSA_TOKEN` (read and write scopes, memory and tasks groups enabled).
`--capsa` and `--helix` each accept a PID, an unambiguous process name or
`container:NAME` on the same Linux host. The data directory must be accessible
to the sampler. The input can also be an existing OKF bundle of searchable
concepts in a directory readable by the CLI.

```sh
python3 scripts/resources.py generate bundle --size 1000
python3 scripts/resources.py measure --url http://127.0.0.1:8116 \
  --capsa capsa --helix helix-server --data-dir "$HELIX_DATA_DIR" \
  --bundle bundle --mode fts --output resources.md
```

## What the tables measure

- The generator uses seed 63021, a fixed vocabulary and three sections per
  concept. The report identifies the exact bundle by hashing the relative
  paths and file contents. Each phase uses the same running processes. capsa
  stores the knowledge in plaintext in HelixDB.
- After readiness, token creation and a catalog check, the processes idle
  for 60 seconds. The import is the regular `capsa import` CLI. After the
  import snapshot, the driver reads the searchable paths and titles and
  issues one search to verify the mode.
- Each client uses one persistent HTTP connection to `/mcp`. It reads a
  seeded random concept, searches for its title, writes a new observation,
  creates a task, claims it and completes it. Each client owns its write
  paths. Later levels include the preceding levels' new documents, task
  revisions and audit rows. One read/write token is shared by all clients.
- Clients admit calls for five minutes per level, in order at 1, 8 and 32
  clients. An admitted request can finish after the deadline. The reported
  wall time includes that drain. The recovery row follows 60 quiet seconds.
  p50, p95 and p99 are nearest-rank wall times for successful calls, including
  the HTTP round trip. Calls include failures. Errors count HTTP, transport,
  RPC, tool and unexpected search-mode responses. No retry is performed by
  the driver.
- RSS is the server process's `VmRSS` sampled once per second and at phase
  boundaries. The peak is the highest observed sample. CPU is user plus
  system time divided by the actual phase wall time (100% = one logical CPU).
  Both exclude the client, import CLI and any embeddings provider. Data bytes
  are allocated bytes in the HelixDB directory at the end of the phase
  (`du -s -B1`). capsa has no separate persistent data directory.
