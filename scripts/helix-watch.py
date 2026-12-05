#!/usr/bin/env python3
"""Compare the pinned HelixDB image with GHCR and maintain its upgrade issue."""

import json
import os
import re
import subprocess
from pathlib import Path
from urllib.parse import urljoin, urlsplit
from urllib.request import Request, urlopen


REGISTRY = "https://ghcr.io"
IMAGE = "helixdb/helixdb"
TAG_PATH = f"/v2/{IMAGE}/tags/list"
VERSION = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
MARKER = "<!-- capsa:helix-image-watch -->"
END_HEADER = "<!-- end helix-image-watch header -->"
LABELS = ["area: helixdb", "dependencies"]
CHECKLIST = """
- [ ] Update the pin in `docker-compose.yml` and its assertion in `compose_test.go`.
- [ ] Update `internal/testdb/testdb.go`, `.github/workflows/ci.yml` and `scripts/smoke.sh`.
- [ ] Update the image references in the README and related documentation.
- [ ] Run `go test -race ./...` with the new server binary and the live tests against a fresh server of the new image.
- [ ] Run `make smoke` with the new image.
"""


def version(tag):
    match = VERSION.fullmatch(tag)
    if not match:
        raise ValueError(f"expected a stable vN.N.N image tag, got {tag!r}")
    return tuple(map(int, match.groups()))


def latest_tag():
    # GHCR's anonymous pull token and paginated tag listing checked 2026-12-05.
    with urlopen(f"{REGISTRY}/token?service=ghcr.io&scope=repository:{IMAGE}:pull", timeout=30) as response:
        token = json.load(response)["token"]
    url = f"{REGISTRY}{TAG_PATH}?n=100"
    stable = []
    while url:
        parts = urlsplit(url)
        if (parts.scheme, parts.netloc, parts.path) != ("https", "ghcr.io", TAG_PATH):
            raise ValueError("unexpected registry pagination link")
        request = Request(url)
        request.add_unredirected_header("Authorization", f"Bearer {token}")
        with urlopen(request, timeout=30) as response:
            stable.extend(tag for tag in json.load(response)["tags"] if VERSION.fullmatch(tag))
            link = re.search(r'<([^>]+)>\s*;\s*rel="next"', response.headers.get("Link", ""))
        url = urljoin(url, link[1]) if link else None
    if not stable:
        raise ValueError("GHCR returned no stable HelixDB image tags")
    return max(stable, key=version)


def pinned_tag():
    compose = Path("docker-compose.yml").read_text(encoding="utf-8")
    pin, = re.findall(r"(?m)^\s*image:\s+ghcr\.io/helixdb/helixdb:(\S+)[ \t]*(?:#.*)?$", compose)
    return pin


def github(endpoint, *options, payload=None):
    cmd = ["gh", "api", endpoint, *options]
    data = None
    if payload is not None:
        cmd.extend(["--input", "-"])
        data = json.dumps(payload)
    return json.loads(subprocess.check_output(cmd, input=data, text=True, encoding="utf-8"))


def watch(pinned, found, forced):
    if version(found) <= version(pinned):
        print(f"Candidate {found}, pin {pinned}. No upgrade.")
        return
    endpoint = f"repos/{os.environ['GITHUB_REPOSITORY']}/issues"
    pages = github(endpoint + "?state=open&per_page=100", "--paginate", "--slurp")
    existing = next((issue for page in pages for issue in page
                     if "pull_request" not in issue and issue["user"]["login"] == "github-actions[bot]"
                     and MARKER in (issue["body"] or "")), None)
    title = f"HelixDB {found} is out: move the pin"
    header = (f"{MARKER}\nPinned in Compose: `{pinned}`. Candidate: `{found}`.\n\n"
              "[HelixDB release notes](https://github.com/HelixDB/helix-db/releases)")
    if forced:
        header += "\n\nManual test: the candidate comes from the dispatch input `expect`."
    checklist = "\n\n## Upgrade checklist\n" + CHECKLIST
    labels = LABELS
    if existing:
        # Keep maintainer notes. A different candidate needs fresh verification.
        old_header, separator, previous = existing["body"].partition(END_HEADER)
        if separator:
            checklist = previous
            if f"Candidate: `{found}`." not in old_header:
                checklist = re.sub(r"(?m)^- \[[xX]\]", "- [ ]", checklist)
        labels = sorted(set(LABELS).union(item["name"] for item in existing["labels"]))
    payload = {"title": title, "body": header + "\n\n" + END_HEADER + checklist, "labels": labels}
    if existing:
        result = github(f"{endpoint}/{existing['number']}", "--method", "PATCH", payload=payload)
        print(f"Updated {result['html_url']}")
    else:
        result = github(endpoint, "--method", "POST", payload=payload)
        print(f"Opened {result['html_url']}")


if __name__ == "__main__":
    override = os.environ.get("EXPECT", "")
    watch(pinned_tag(), override or latest_tag(), bool(override))
