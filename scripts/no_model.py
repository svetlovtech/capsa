"""Count provider requests for BEIR import, retrieval and MCP reads. Python 3.11+."""

import argparse
from collections import Counter
from contextlib import contextmanager
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import tempfile
import threading
import time
from urllib.error import URLError
from urllib.parse import urlsplit
from urllib.request import Request, urlopen

from public_benchmark import DATASETS, prepare


ROOT = Path(__file__).resolve().parents[1]
REVISION = "2026-07-28"  # The revision scripts/smoke.sh exercises.
PHASES = ("startup", "import", "query", "mcp_get")


def route_kind(path):
    route = set(path.lower().split("/"))
    if route & {"completions", "completion", "chat", "responses", "messages", "generate", "generatecontent"}:
        return "generative"
    if "rerank" in route:
        return "reranker"
    if path == "/v1/embeddings":
        return "embeddings"
    return "other"


class Provider(ThreadingHTTPServer):
    def __init__(self, dim):
        super().__init__(("127.0.0.1", 0), ProviderHandler)
        self.dim = dim
        self.phase = "startup"
        self.requests = {phase: Counter() for phase in PHASES}
        self.bytes = {phase: 0 for phase in PHASES}
        self.lock = threading.Lock()

    @property
    def url(self):
        return f"http://127.0.0.1:{self.server_port}/v1"

    def count(self, path, byte_count):
        with self.lock:
            self.requests[self.phase][path] += 1
            self.bytes[self.phase] += byte_count

    def start_phase(self, phase):
        with self.lock:
            self.phase = phase

    def summary(self):
        with self.lock:
            by_phase = {
                phase: Counter({
                    kind: sum(n for path, n in paths.items() if route_kind(path) == kind)
                    for kind in ("generative", "reranker", "embeddings", "other")
                }) for phase, paths in self.requests.items()
            }
            totals = sum(by_phase.values(), Counter())
            return {
                "generative_calls": totals["generative"],
                "embeddings_calls": {phase: counts["embeddings"] for phase, counts in by_phase.items()},
                "reranker_calls": totals["reranker"],
                "other_calls": totals["other"],
                "provider_request_body_bytes": sum(self.bytes.values()),
            }


class ProviderHandler(BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def reply(self, status, payload):
        body = json.dumps(payload, separators=(",", ":")).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def handle_request(self):
        path = urlsplit(self.path).path
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        self.server.count(path, len(body))
        if self.command != "POST" or route_kind(path) != "embeddings":
            self.reply(501, {"error": "only embeddings are served"})
            return
        try:
            inputs = json.loads(body)["input"]
            if isinstance(inputs, str):
                inputs = [inputs]
            if not isinstance(inputs, list) or not inputs or not all(isinstance(x, str) for x in inputs):
                raise ValueError
        except (KeyError, TypeError, ValueError):
            self.reply(400, {"error": "expected embedding input strings"})
            return
        vector = [1] + [0] * (self.server.dim - 1)
        self.reply(200, {"data": [{"index": i, "embedding": vector} for i in range(len(inputs))]})

    do_POST = do_GET = do_HEAD = do_PUT = do_PATCH = do_DELETE = do_OPTIONS = handle_request


def run(*args, env=None):
    return subprocess.check_output(args, cwd=ROOT, env=env, text=True, encoding="utf-8").strip()


def wait_ready(url, process=None):
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        if process is not None and process.poll() is not None:
            raise RuntimeError("capsa serve exited before /readyz")
        try:
            with urlopen(f"{url}/readyz", timeout=2) as response:
                if response.status == 200:
                    return
        except (OSError, URLError):
            pass
        time.sleep(0.25)
    raise RuntimeError("the server did not answer /readyz within 60 seconds")


@contextmanager
def helix():
    compose = (ROOT / "docker-compose.yml").read_text(encoding="utf-8")
    image = re.search(r"^\s*image:\s*(ghcr\.io/helixdb/helixdb:\S+)", compose, re.M)[1]
    container = run("docker", "run", "-d", "-p", "127.0.0.1::8080",
                    "-e", "HELIX_TELEMETRY_LEVEL=off", image)
    try:
        address = run("docker", "port", container, "8080/tcp").splitlines()[0]
        url = f"http://{address}"
        wait_ready(url)
        digest = run("docker", "image", "inspect", "--format", "{{index .RepoDigests 0}}", image)
        yield url, digest
    finally:
        run("docker", "rm", "-f", container)


@contextmanager
def serve(binary, env):
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        address = f"127.0.0.1:{listener.getsockname()[1]}"
    process = subprocess.Popen([binary, "serve"], cwd=ROOT, env=env | {"CAPSA_HTTP_ADDR": address},
                               stdout=subprocess.DEVNULL)
    try:
        url = f"http://{address}"
        wait_ready(url, process)
        yield url
    finally:
        process.terminate()
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


def memory_get(url, token, bundle, path, request_id):
    meta = {
        "io.modelcontextprotocol/protocolVersion": REVISION,
        "io.modelcontextprotocol/clientInfo": {"name": "no-model-eval", "version": "1"},
        "io.modelcontextprotocol/clientCapabilities": {},
    }
    body = {"jsonrpc": "2.0", "id": request_id, "method": "tools/call", "params": {
        "_meta": meta, "name": "memory_get", "arguments": {"bundle": bundle, "path": path},
    }}
    req = Request(f"{url}/mcp", json.dumps(body).encode(), {
        "Authorization": f"Bearer {token}", "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream", "Mcp-Method": "tools/call",
        "Mcp-Name": "memory_get", "MCP-Protocol-Version": REVISION,
    })
    with urlopen(req, timeout=20) as response:
        if response.headers.get_content_type() == "text/event-stream":
            messages = (json.loads(line[5:]) for line in response if line.startswith(b"data:"))
            answer = next((msg for msg in messages if msg.get("id") == request_id), {})
        else:
            answer = json.load(response)
    result = answer.get("result", {})
    if answer.get("id") != request_id or result.get("isError") or not result.get("structuredContent"):
        raise RuntimeError(f"memory_get request {request_id} did not return a structured result")


def measure(args, scratch, provider, report):
    dataset = args.dataset
    prepare(dataset, args.cache, scratch / "data", announce=False)
    data = scratch / "data" / dataset
    binary = args.binary
    if binary is None:
        binary = scratch / ("capsa.exe" if os.name == "nt" else "capsa")
        run("go", "build", "-o", binary, "./cmd/capsa")

    with helix() as (url, digest):
        report["helix_image"] = digest
        # Keep the process isolated from the operator's providers and .env file.
        env = {k: v for k, v in os.environ.items() if not k.startswith("CAPSA_")}
        env.update(ENV_FILE=str(scratch / "no.env"), CAPSA_HELIX_URL=url,
                   CAPSA_EMBEDDINGS_BASE_URL=provider.url, CAPSA_EMBEDDINGS_MODEL="counting-vector",
                   CAPSA_EMBEDDINGS_DIM=str(provider.dim), CAPSA_LOG_LEVEL="warn")
        provider.start_phase("import")
        imported = json.loads(run(binary, "import", "--dir", data / "corpus", "--slug", dataset,
                                  "--wrap", env=env))
        report.update(documents=imported["created"], chunks=imported["embedded"])
        if (not imported["complete"] or imported["created"] != DATASETS[dataset][1]
                or imported.get("failed") or imported["pending_chunks"]):
            raise RuntimeError("import did not store and embed the full corpus")

        provider.start_phase("query")
        result = json.loads(run(binary, "eval", "run", "--corpus", data / "corpus", "--slug", dataset,
                                "--questions", data / "questions.json", "--no-import", "--mode", "vector",
                                "--rerank", "none", "--out", scratch / "eval", env=env))
        report["commit"] = result["binary"]["commit"]
        report["questions"] = result["search_n"]
        if (result["arm"]["modes"] != {"vector": DATASETS[dataset][2]}
                or result["corpus"]["pending_chunks"] or not report["commit"]):
            raise RuntimeError("the run fell back, left pending chunks or has no binary commit")

        provider.start_phase("startup")
        token = json.loads(run(binary, "token", "create", "--name", "counting-read", "--scopes", "read",
                               "--bundles", dataset, env=env))["token"]
        with serve(binary, env) as server:
            provider.start_phase("mcp_get")
            for request_id, doc in enumerate(sorted((data / "corpus").glob("*.md"))[:20], start=1):
                memory_get(server, token, dataset, doc.stem, request_id)
                report["mcp_gets"] = request_id


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dataset", choices=DATASETS, default="nfcorpus")
    parser.add_argument("--cache", type=Path, default=ROOT / ".local" / "beir-cache")
    parser.add_argument("--binary", type=lambda p: Path(p).resolve(), help="use a binary with VCS metadata")
    parser.add_argument("--out", type=Path, default=ROOT / "docs" / "eval" / "no_model_run.json")
    args = parser.parse_args()
    try:
        dim = int(os.environ.get("CAPSA_EMBEDDINGS_DIM", "64"))
    except ValueError:
        parser.error("CAPSA_EMBEDDINGS_DIM must be an integer")
    if not 64 <= dim <= 4096:
        parser.error("CAPSA_EMBEDDINGS_DIM must be between 64 and 4096")
    report = {"started_at": datetime.now(timezone.utc).isoformat(), "corpus": args.dataset,
              "dimensions": dim, "mcp_gets": 0, "complete": False}
    with tempfile.TemporaryDirectory() as scratch, Provider(dim) as provider:
        thread = threading.Thread(target=provider.serve_forever)
        thread.start()
        try:
            measure(args, Path(scratch), provider, report)
            report["complete"] = True
        finally:
            provider.shutdown()
            thread.join()
            report.update(provider.summary())
            output = json.dumps(report, indent=2) + "\n"
            args.out.write_text(output, encoding="utf-8", newline="\n")
            print(output, end="")
    calls = report["embeddings_calls"]
    return int(bool(report["generative_calls"] or report["reranker_calls"] or report["other_calls"]
                    or calls["mcp_get"] or not calls["import"] or not calls["query"]))


if __name__ == "__main__":
    raise SystemExit(main())
