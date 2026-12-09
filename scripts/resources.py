#!/usr/bin/env python3
"""Measure a disposable capsa installation through its HTTP MCP endpoint (Python 3.11+)."""

import argparse
from collections import Counter, defaultdict
from concurrent.futures import ThreadPoolExecutor, wait
from datetime import datetime, timezone
import hashlib
import http.client
import json
import math
import os
from pathlib import Path
import platform
import random
import subprocess
import sys
import time
from urllib.parse import urlsplit


SEED = 63021
WORDS = """amber anchor ash basin beacon birch cedar clay cloud cobalt copper
coral creek delta dune elm fern field flint forest frost gate granite grove
harbor hazel hill inlet iris juniper lake larch linen maple marsh meadow moss
oak ocean olive pine pond quartz reed ridge river sand shale shore silver
slate spruce stone stream tide trail valley walnut willow wind zinc""".split()
TOOLS = ("memory_get", "memory_search", "memory_store", "task_create", "task_claim", "task_update")
VERSION = "2026-07-28"


def command(*argv):
    return subprocess.check_output(argv, text=True).strip()


def generate(directory, size):
    directory.mkdir(parents=True, exist_ok=True)
    if any(directory.iterdir()):
        raise ValueError("the corpus directory must be empty")
    rng = random.Random(SEED)
    concepts = directory / "concepts"
    concepts.mkdir()
    for n in range(size):
        title = f"{rng.choice(WORDS).title()} station {n:05}"
        body = f"---\ntype: Service\ntitle: {title}\ndescription: Field notes for {title}.\nstatus: stable\n---\n\n# {title}\n"
        for heading in ("Location", "Equipment", "Maintenance"):
            body += f"\n## {heading}\n\n{title}. {' '.join(rng.choices(WORDS, k=24))}.\n"
        (concepts / f"station-{n:05}.md").write_bytes(body.encode())


def directory_digest(directory):
    digest = hashlib.sha256()
    for path in sorted(directory.rglob("*")):
        if path.is_file() and not path.is_symlink():
            digest.update(path.relative_to(directory).as_posix().encode() + b"\0")
            digest.update(hashlib.sha256(path.read_bytes()).digest())
    return digest.hexdigest()


class CallError(Exception):
    """A reportable category, with no response text or credentials."""


class Client:
    def __init__(self, address, token):
        self.url = urlsplit(address)
        if self.url.scheme not in ("http", "https") or not self.url.hostname or self.url.username:
            raise ValueError("--url must be an HTTP(S) address without credentials")
        conn = http.client.HTTPSConnection if self.url.scheme == "https" else http.client.HTTPConnection
        self.conn = conn(self.url.hostname, self.url.port, timeout=60)
        self.token = token

    def call(self, name, args, method="tools/call"):
        params = {"name": name, "arguments": args} if method == "tools/call" else {}
        params["_meta"] = {
            "io.modelcontextprotocol/protocolVersion": VERSION,
            "io.modelcontextprotocol/clientInfo": {"name": "resources", "version": "1"},
            "io.modelcontextprotocol/clientCapabilities": {},
        }
        message = {"jsonrpc": "2.0", "id": 1, "method": method, "params": params}
        headers = {
            "Authorization": f"Bearer {self.token}", "MCP-Protocol-Version": VERSION,
            "Mcp-Method": method, "Mcp-Name": name, "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        }
        try:
            self.conn.request("POST", self.url.path.rstrip("/") + "/mcp", json.dumps(message), headers)
            with self.conn.getresponse() as response:
                if response.status != 200:
                    self.conn.close()
                    raise CallError(f"HTTP {response.status}")
                data = response.read().decode()
                if response.getheader("Content-Type", "").startswith("text/event-stream"):
                    messages = (json.loads(line[5:]) for line in data.splitlines() if line.startswith("data:"))
                    result = next(item for item in messages if item.get("id") == 1)
                else:
                    result = json.loads(data)
            if "error" in result:
                raise CallError(f"RPC {result['error']['code']}")
            payload = result["result"]
            if method != "tools/call":
                return payload
            if payload.get("isError"):
                raise CallError("tool error")
            return payload["structuredContent"]
        except (OSError, http.client.HTTPException) as exc:
            self.conn.close()
            raise CallError(type(exc).__name__) from None
        except (ValueError, KeyError, TypeError, StopIteration):
            self.conn.close()
            raise CallError("invalid response") from None


def process_id(target):
    if target.startswith("container:"):
        pid = int(command("docker", "inspect", "-f", "{{.State.Pid}}", target.removeprefix("container:")))
    elif target.isdecimal():
        pid = int(target)
    else:
        matches = []
        for entry in Path("/proc").glob("[0-9]*/comm"):
            try:
                if entry.read_text().strip() == target:
                    matches.append(int(entry.parent.name))
            except (FileNotFoundError, ProcessLookupError, PermissionError):
                continue
        if len(matches) != 1:
            raise ValueError(f"found {len(matches)} processes named {target}; give an explicit PID")
        pid = matches[0]
    if pid <= 0:
        raise ValueError("the target process must be running on this Linux host")
    return Path("/proc") / str(pid)


def sample(proc):
    status = (proc / "status").read_text()
    rss = int(next(line.split()[1] for line in status.splitlines() if line.startswith("VmRSS:")))
    # Fields after the parenthesized comm start at 3; utime and stime are 14 and 15.
    fields = (proc / "stat").read_text().rsplit(")", 1)[1].split()
    ticks = int(fields[11]) + int(fields[12])
    return rss, ticks, fields[19]  # starttime identifies a reused PID


def phase(name, targets, data_dir, operation, rows):
    print(name, file=sys.stderr, flush=True)
    start = time.monotonic()
    first = [sample(proc) for proc in targets]
    peaks = [reading[0] for reading in first]
    with ThreadPoolExecutor(max_workers=1) as executor:
        future = executor.submit(operation)
        while True:
            wait([future], timeout=1)
            last = [sample(proc) for proc in targets]
            for i, reading in enumerate(last):
                if reading[2] != first[i][2]:
                    raise RuntimeError("a measured process restarted during the run")
                peaks[i] = max(peaks[i], reading[0])
            if future.done():
                break
        result = future.result()
    elapsed = time.monotonic() - start
    row = [name, f"{elapsed:.1f}"]
    for i, reading in enumerate(last):
        cpu = (reading[1] - first[i][1]) / os.sysconf("SC_CLK_TCK") / elapsed * 100
        row += [f"{reading[0] / 1024:.1f}", f"{peaks[i] / 1024:.1f}", f"{cpu:.1f}"]
    disk = command("du", "-s", "-B1", "--", data_dir).split()[0]
    rows.append(row + [disk])
    return result


def corpus_rows(client, slug):
    args = {"bundle": slug, "fields": ["path", "title"], "limit": 250}
    rows = []
    while True:
        page = client.call("memory_list", args)
        rows.extend(page["concepts"])
        if not page.get("next_cursor"):
            break
        args["cursor"] = page["next_cursor"]
    if not rows:
        raise ValueError("the imported bundle has no searchable concepts")
    return rows


def worker(index, clients, deadline, args, token, rows):
    client = Client(args.url, token)
    rng = random.Random(SEED + clients * 100 + index)
    latencies = defaultdict(list)
    errors = Counter()
    cycle = 0
    try:
        while time.monotonic() < deadline:
            doc = rng.choice(rows)
            key = f"{clients}-{index}-{cycle}"
            task = f"tasks/bench-{key}"
            content = (f"---\ntype: Note\ntitle: Observation {key}\n"
                       f"description: Recorded station observation.\n---\n\nField observation {key}.\n")
            calls = (
                {"path": doc["path"]}, {"query": doc["title"]},
                {"path": f"workload/note-{key}", "content": content, "expected_version": 0},
                {"path": task, "title": f"Inspection {key}"}, {"path": task}, {"path": task, "action": "complete"},
            )
            for name, payload in zip(TOOLS, calls):
                if time.monotonic() >= deadline:
                    break
                started = time.perf_counter()
                try:
                    reply = client.call(name, {"bundle": args.slug, **payload})
                    if name == "memory_search" and reply.get("mode") != args.mode:
                        raise CallError("unexpected search mode")
                    if name == "task_claim" and not reply.get("task"):
                        raise CallError("task unclaimed")
                except CallError as exc:
                    errors[name, str(exc)] += 1
                else:
                    latencies[name].append((time.perf_counter() - started) * 1000)
            cycle += 1
    finally:
        client.conn.close()
    return latencies, errors


def load(clients, args, token, corpus):
    deadline = time.monotonic() + args.seconds
    with ThreadPoolExecutor(max_workers=clients) as pool:
        jobs = [pool.submit(worker, i, clients, deadline, args, token, corpus) for i in range(clients)]
        timings = defaultdict(list)
        errors = Counter()
        for job in jobs:
            samples, failures = job.result()
            for name, values in samples.items():
                timings[name].extend(values)
            errors.update(failures)
    rows = []
    for name in TOOLS:
        values = sorted(timings[name])
        failures = sorted((reason, n) for (tool, reason), n in errors.items() if tool == name)
        nfail = sum(n for _, n in failures)
        quantiles = [f"{values[math.ceil(p * len(values)) - 1]:.2f}" for p in (0.5, 0.95, 0.99)] if values else ["—"] * 3
        rows.append([clients, name, len(values) + nfail, nfail, *quantiles,
                     ", ".join(f"{reason} ({n})" for reason, n in failures) or "—"])
    return rows


def table(header, rows):
    return "\n".join("| " + " | ".join(map(str, row)) + " |" for row in [header, ["---"] * len(header), *rows])


def measure(args):
    cpu_info = Path("/proc/cpuinfo").read_text().splitlines()
    cpu = next((line.split(":", 1)[1].strip() for line in cpu_info if line.startswith("model name")), platform.machine())
    mem = next(line.split()[1] for line in Path("/proc/meminfo").read_text().splitlines() if line.startswith("MemTotal:"))
    targets = [process_id(args.capsa), process_id(args.helix)]
    token = os.environ["CAPSA_TOKEN"]
    client = Client(args.url, token)
    installed = json.loads(command(args.binary, "stats"))
    if installed.get("bundles"):
        raise ValueError("use a disposable installation with no existing bundles")
    tools = client.call("tools/list", {}, "tools/list")["tools"]
    # The server's idle timeout may elapse during the quiet window and import.
    client.conn.close()
    if not set(TOOLS).issubset(item["name"] for item in tools):
        raise ValueError("the token needs read and write scopes and the memory and tasks tool groups")
    started = datetime.now(timezone.utc).isoformat(timespec="seconds")
    footprint = []
    latencies = []
    def record(name, operation):
        return phase(name, targets, args.data_dir, operation, footprint)
    record("Idle", lambda: time.sleep(args.settle))
    def import_bundle():
        result = json.loads(command(args.binary, "import", "--dir", args.bundle, "--slug", args.slug,
                                    f"--index={str(args.mode == 'vector').lower()}"))
        if not result["complete"] or result["created"] != result["concepts"]:
            raise RuntimeError("import did not create the entire corpus in a fresh bundle")
        if args.mode == "vector" and (result.get("failed") or result.get("pending_chunks")):
            raise RuntimeError("the vector corpus still has unindexed chunks")
        return result
    imported = record("Import", import_bundle)
    corpus = corpus_rows(client, args.slug)
    if client.call("memory_search", {"bundle": args.slug, "query": corpus[0]["title"]}).get("mode") != args.mode:
        raise ValueError(f"the preflight search did not return the requested {args.mode} mode")
    client.conn.close()
    for clients in (1, 8, 32):
        label = "1 client" if clients == 1 else f"{clients} clients"
        latencies.extend(record(label, lambda: load(clients, args, token, corpus)))
    record("Recovery", lambda: time.sleep(args.settle))
    host_os = platform.freedesktop_os_release().get("PRETTY_NAME", platform.system())
    digests = []
    for spec, supplied in ((args.capsa, args.capsa_image), (args.helix, args.helix_image)):
        if spec.startswith("container:"):
            supplied = command("docker", "inspect", "-f", "{{.Image}}", spec.removeprefix("container:"))
        digests.append(supplied or "native binary")
    size = imported["concepts"]
    report = [
        f"## {size:,} concepts · {args.mode}", "",
        f"Started {started}. Host: {args.host}. CPU: {cpu}, {len(os.sched_getaffinity(0))} available logical CPUs; "
        f"{int(mem) / 1048576:.2f} GiB RAM. {host_os}, kernel {platform.release()}, {platform.machine()}.",
        f"Docker Engine: {args.docker_version}. Checkout: `{command('git', 'rev-parse', 'HEAD')}`. "
        f"capsa image: `{digests[0]}`. HelixDB image: `{digests[1]}`.",
        f"Corpus SHA-256: `{directory_digest(args.bundle)}`. Imported {size:,} concepts; "
        f"searchable concepts at load start: {len(corpus):,}. "
        + (f"Embedding model: `{args.model}`." if args.mode == "vector" else "Embeddings disabled."),
        f"Idle and recovery: {args.settle:g} s each. Load admission: {args.seconds:g} s per client count.", "",
        table(["Stage", "Wall s", "capsa end MiB", "capsa peak MiB", "capsa CPU %", "Helix end MiB",
               "Helix peak MiB", "Helix CPU %", "Data bytes on disk"], footprint), "",
        table(["Clients", "Tool", "Calls", "Errors", "p50 ms", "p95 ms", "p99 ms", "Error counts"], latencies), "",
    ]
    args.output.write_text("\n".join(report), encoding="utf-8")


def positive(text):
    value = float(text)
    if not math.isfinite(value) or value <= 0:
        raise argparse.ArgumentTypeError("expected a positive number")
    return value


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    subs = parser.add_subparsers(dest="action", required=True)
    gen = subs.add_parser("generate", help="generate a deterministic OKF bundle in an empty directory")
    gen.add_argument("directory", type=Path)
    gen.add_argument("--size", type=int, choices=(1000, 10000), required=True)
    run = subs.add_parser("measure", help="measure an empty, running installation; CAPSA_TOKEN supplies the bearer token")
    run.add_argument("--url", required=True, help="base HTTP address of capsa")
    run.add_argument("--binary", default="capsa", help="local CLI configured to use the same HelixDB")
    run.add_argument("--capsa", required=True, help="server PID, process name, or container:NAME on this host")
    run.add_argument("--helix", required=True, help="server PID, process name, or container:NAME on this host")
    run.add_argument("--bundle", required=True, type=Path)
    run.add_argument("--data-dir", required=True, type=Path, help="HelixDB data directory accessible from this host")
    run.add_argument("--slug", default="resources")
    run.add_argument("--output", required=True, type=Path)
    run.add_argument("--mode", choices=("vector", "fts"), required=True)
    run.add_argument("--model", help="model name for a vector run")
    run.add_argument("--seconds", type=positive, default=300, help="per concurrency level")
    run.add_argument("--settle", type=positive, default=60, help="each quiet window")
    run.add_argument("--host", default=platform.node())
    run.add_argument("--capsa-image")
    run.add_argument("--helix-image")
    run.add_argument("--docker-version", default="not recorded")
    args = parser.parse_args()
    if args.action == "generate":
        generate(args.directory, args.size)
        return
    if args.mode == "vector" and not args.model:
        parser.error("--mode vector requires --model")
    if not os.environ.get("CAPSA_TOKEN"):
        parser.error("set CAPSA_TOKEN to a disposable read/write token")
    measure(args)


if __name__ == "__main__":
    main()
