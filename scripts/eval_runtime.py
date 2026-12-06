"""Start the repository's disposable HelixDB graph for an evaluation."""

from contextlib import contextmanager
from pathlib import Path
import re
import subprocess
import time
from urllib.request import urlopen


ROOT = Path(__file__).resolve().parents[1]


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
        except OSError:
            pass
        time.sleep(0.25)
    raise RuntimeError("the server did not answer /readyz within 60 seconds")


@contextmanager
def helix():
    compose = (ROOT / "docker-compose.yml").read_text(encoding="utf-8")
    image = re.search(r"^\s*image:\s*(ghcr\.io/helixdb/helixdb:\S+)", compose, re.M)[1]
    flush = re.search(r"^\s*- HELIX_WAL_FLUSH_INTERVAL_MS=(\d+)", compose, re.M)[1]
    container = run("docker", "run", "-d", "-p", "127.0.0.1::8080",
                    "-e", "HELIX_TELEMETRY_LEVEL=off", "-e", f"HELIX_WAL_FLUSH_INTERVAL_MS={flush}", image)
    try:
        address = run("docker", "port", container, "8080/tcp").splitlines()[0]
        url = f"http://{address}"
        wait_ready(url)
        digest = run("docker", "image", "inspect", "--format", "{{index .RepoDigests 0}}", image)
        yield url, digest, int(flush)
    finally:
        run("docker", "rm", "-f", container)
