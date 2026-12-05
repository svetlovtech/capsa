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
CAPSA_EMBEDDINGS_BASE_URL='' bash scripts/resources.sh 1000 resources-1000-fts.md
CAPSA_EMBEDDINGS_BASE_URL='' bash scripts/resources.sh 10000 resources-10000-fts.md
```

An empty `CAPSA_EMBEDDINGS_BASE_URL` measures the word search. For vectors,
run the same commands with an OpenAI-compatible endpoint,
`CAPSA_EMBEDDINGS_MODEL` and `CAPSA_EMBEDDINGS_DIM` set for that model. The
endpoint must be reachable by both processes. The import indexes the entire
corpus before the vector load. The benchmark checks which mode actually
answered each search. `RESOURCES_HOST_LABEL` optionally names the host in the
output.

The vector runs used Ollama 0.40.21 on CPU with `all-minilm:22m` at 384
dimensions. Start the local provider once, then run either size independently.

```sh
docker run --rm -d --name capsa-resources-ollama -p 127.0.0.1:11434:11434 ollama/ollama:0.40.21
docker exec capsa-resources-ollama ollama pull all-minilm:22m
export CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1
export CAPSA_EMBEDDINGS_MODEL=all-minilm:22m CAPSA_EMBEDDINGS_DIM=384
bash scripts/resources.sh 1000 resources-1000-vector.md
bash scripts/resources.sh 10000 resources-10000-vector.md
docker stop capsa-resources-ollama
```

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

## Word-search measurements on 2026-12-05

[Linux runner and both original word-search reports](https://github.com/svetlovtech/capsa/actions/runs/47534943555/job/145720171259)

## 1,000 concepts · fts

Started 2026-12-05T15:14:17+00:00. Host: GitHub Actions ubuntu-24.04 (single x86_64 VM). CPU: AMD EPYC 7763 64-Core Processor, 4 available logical CPUs; 15.61 GiB RAM. Ubuntu 24.04.5 LTS, kernel 7.0.0-1020-azure, x86_64.
Docker Engine: 28.0.4. Checkout: `a6cb119037f53b784852601faac0fc01bed8003b`. capsa image: `sha256:290aee34917fa5a077031e0f68fc6e1f9de2a9300c585e70994468057d64a0bb`. HelixDB image: `ghcr.io/helixdb/helixdb@sha256:fad31d89f5d5b9236cca1bd7ede69a0dc55212679d87b14968efc45a252d77d3`.
Corpus SHA-256: `b8d17a0cfa93942b6d5d7a12a6d1f9ec12f47b62cdd524d7ccde0f944d8354d1`. Imported 1,000 concepts; searchable concepts at load start: 1,000. Embeddings disabled.
Idle and recovery: 60 s each. Load admission: 300 s per client count.

| Stage | Wall s | capsa end MiB | capsa peak MiB | capsa CPU % | Helix end MiB | Helix peak MiB | Helix CPU % | Data bytes on disk |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Idle | 60.0 | 16.2 | 16.2 | 0.0 | 76.3 | 76.3 | 0.1 | 536576 |
| Import | 5.9 | 16.2 | 16.2 | 0.0 | 109.6 | 159.1 | 62.7 | 11436032 |
| 1 client | 300.0 | 19.5 | 19.8 | 8.2 | 185.9 | 206.6 | 12.1 | 32878592 |
| 8 clients | 300.2 | 21.3 | 25.0 | 83.3 | 364.6 | 372.3 | 220.2 | 91525120 |
| 32 clients | 301.0 | 22.4 | 37.2 | 73.0 | 400.3 | 522.5 | 321.8 | 154128384 |
| Recovery | 60.0 | 22.4 | 22.4 | 0.0 | 364.8 | 402.3 | 0.1 | 154128384 |

| Clients | Tool | Calls | Errors | p50 ms | p95 ms | p99 ms | Error counts |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | memory_get | 424 | 0 | 2.78 | 3.48 | 3.88 | — |
| 1 | memory_search | 424 | 0 | 98.66 | 99.74 | 100.59 | — |
| 1 | memory_put | 424 | 0 | 122.37 | 127.92 | 130.45 | — |
| 1 | task_create | 424 | 0 | 100.07 | 102.49 | 104.82 | — |
| 1 | task_claim | 424 | 0 | 182.11 | 187.83 | 188.63 | — |
| 1 | task_update | 424 | 0 | 201.59 | 202.82 | 203.87 | — |
| 8 | memory_get | 2076 | 0 | 10.04 | 20.44 | 28.31 | — |
| 8 | memory_search | 2076 | 0 | 100.81 | 200.65 | 284.35 | — |
| 8 | memory_put | 2076 | 0 | 316.21 | 525.20 | 565.80 | — |
| 8 | task_create | 2071 | 0 | 303.11 | 501.00 | 536.28 | — |
| 8 | task_claim | 2068 | 0 | 177.52 | 263.09 | 339.02 | — |
| 8 | task_update | 2068 | 0 | 200.24 | 204.14 | 207.08 | — |
| 32 | memory_get | 1264 | 0 | 26.09 | 49.01 | 66.26 | — |
| 32 | memory_search | 1264 | 0 | 688.81 | 1189.96 | 1394.79 | — |
| 32 | memory_put | 1260 | 0 | 1651.72 | 2584.19 | 3949.44 | — |
| 32 | task_create | 1259 | 0 | 1604.92 | 2444.38 | 3461.49 | — |
| 32 | task_claim | 1235 | 47 | 1970.12 | 9552.75 | 12712.37 | tool error (47) |
| 32 | task_update | 1234 | 47 | 207.07 | 310.34 | 408.88 | tool error (47) |

## 10,000 concepts · fts

Started 2026-12-05T15:31:36+00:00. Host: GitHub Actions ubuntu-24.04 (single x86_64 VM). CPU: AMD EPYC 7763 64-Core Processor, 4 available logical CPUs; 15.61 GiB RAM. Ubuntu 24.04.5 LTS, kernel 7.0.0-1020-azure, x86_64.
Docker Engine: 28.0.4. Checkout: `a6cb119037f53b784852601faac0fc01bed8003b`. capsa image: `sha256:290aee34917fa5a077031e0f68fc6e1f9de2a9300c585e70994468057d64a0bb`. HelixDB image: `ghcr.io/helixdb/helixdb@sha256:fad31d89f5d5b9236cca1bd7ede69a0dc55212679d87b14968efc45a252d77d3`.
Corpus SHA-256: `06ffb86f17482fed321fb5ab990b2fde20dddfc746f8fd1a21c9df0477f6119e`. Imported 10,000 concepts; searchable concepts at load start: 10,000. Embeddings disabled.
Idle and recovery: 60 s each. Load admission: 300 s per client count.

| Stage | Wall s | capsa end MiB | capsa peak MiB | capsa CPU % | Helix end MiB | Helix peak MiB | Helix CPU % | Data bytes on disk |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Idle | 60.0 | 16.4 | 16.4 | 0.0 | 72.5 | 72.5 | 0.1 | 532480 |
| Import | 56.1 | 16.4 | 16.4 | 0.0 | 267.4 | 382.8 | 77.0 | 156782592 |
| 1 client | 300.0 | 19.8 | 19.8 | 16.2 | 433.3 | 440.9 | 47.2 | 173146112 |
| 8 clients | 300.9 | 20.8 | 24.9 | 82.8 | 406.2 | 531.1 | 295.7 | 133091328 |
| 32 clients | 302.9 | 21.8 | 29.2 | 65.6 | 458.9 | 575.9 | 329.4 | 158175232 |
| Recovery | 60.0 | 21.7 | 21.8 | 0.0 | 413.8 | 458.9 | 0.2 | 158175232 |

| Clients | Tool | Calls | Errors | p50 ms | p95 ms | p99 ms | Error counts |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | memory_get | 297 | 0 | 3.17 | 4.79 | 5.29 | — |
| 1 | memory_search | 297 | 0 | 199.33 | 200.56 | 300.36 | — |
| 1 | memory_put | 297 | 0 | 256.45 | 264.33 | 273.86 | — |
| 1 | task_create | 296 | 0 | 199.01 | 203.42 | 209.31 | — |
| 1 | task_claim | 296 | 0 | 151.30 | 155.82 | 158.24 | — |
| 1 | task_update | 296 | 0 | 201.64 | 203.11 | 204.46 | — |
| 8 | memory_get | 897 | 0 | 12.47 | 24.03 | 30.68 | — |
| 8 | memory_search | 897 | 0 | 491.38 | 697.30 | 708.09 | — |
| 8 | memory_put | 897 | 0 | 698.05 | 1394.44 | 1451.47 | — |
| 8 | task_create | 895 | 0 | 666.01 | 1319.11 | 1374.15 | — |
| 8 | task_claim | 889 | 0 | 196.33 | 282.81 | 320.20 | — |
| 8 | task_update | 889 | 0 | 200.01 | 205.74 | 208.84 | — |
| 32 | memory_get | 666 | 0 | 19.12 | 39.29 | 68.43 | — |
| 32 | memory_search | 666 | 0 | 2515.87 | 3840.98 | 4128.07 | — |
| 32 | memory_put | 658 | 0 | 5803.99 | 6629.80 | 7198.88 | — |
| 32 | task_create | 642 | 0 | 5729.00 | 6676.13 | 7020.97 | — |
| 32 | task_claim | 635 | 0 | 426.82 | 1234.85 | 1806.12 | — |
| 32 | task_update | 634 | 0 | 200.59 | 298.13 | 306.21 | — |
