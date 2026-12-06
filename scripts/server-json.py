#!/usr/bin/env python3
"""Validate server.json against the official MCP Registry schema.

    server-json.py --schema URL [--file server.json]    the schema is fetched
    server-json.py --schema-file PATH [--file FILE]     a copy of it, offline

The schema is the one in force, at the URL the workflow names — looked up
the day it was written, for the registry's repository keeps a schema for
every version. The entry must name that URL in its own `$schema`: the
registry reads the version to validate against there. The version is one:
the server's and the tag of an OCI identifier — the release stamps the two
together. An OCI package carries no `version` field of its own: the registry
refuses one at publish time («OCI packages must not have 'version' field -
include version in 'identifier' instead») and the schema does not, so this
gate does; a package of another registry carries the server's version.

The gate proves it can fail: an entry without its `name` must be refused.

Exit codes: 0 valid, 1 invalid, 2 the schema itself could not be used.
Standard library and jsonschema; no secret, no token: the schema is public.
"""

import argparse
import json
import sys
import urllib.request

from jsonschema import Draft7Validator

NAME = "server-json"


def load(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def findings(validator, doc):
    errs = sorted(
        validator.iter_errors(doc),
        key=lambda e: (list(map(str, e.absolute_path)), e.message),
    )
    return [(".".join(map(str, e.absolute_path)) or "<root>", e.message) for e in errs]


def fetch(url):
    # The URL is the workflow's, not a file's: nothing of the repository is
    # read into it.
    with urllib.request.urlopen(url, timeout=30) as r:
        return json.loads(r.read().decode("utf-8"))


def main():
    ap = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    ap.add_argument("--schema", help="the schema's URL, the one in force")
    ap.add_argument("--schema-file", help="a copy of the schema, instead of its URL")
    ap.add_argument(
        "--file",
        default="server.json",
        help="the registry entry (default: server.json)",
    )
    args = ap.parse_args()
    if bool(args.schema) == bool(args.schema_file):
        ap.error("exactly one of --schema and --schema-file")

    entry = load(args.file)
    source = args.schema or args.schema_file

    try:
        schema = fetch(args.schema) if args.schema else load(args.schema_file)
    except (OSError, ValueError) as e:
        print(
            f"::error::{NAME}: the schema at {source} could not be read: {type(e).__name__}"
        )
        return 2
    # What was fetched is the schema at that URL and nothing else (an error
    # page is JSON only by accident): its $id is the URL, and it is draft-07.
    if args.schema and schema.get("$id") != args.schema:
        print(f"::error::{NAME}: {source} answered a schema whose $id is not that URL")
        return 2
    if schema.get("$schema") != "http://json-schema.org/draft-07/schema#":
        print(
            f"::error::{NAME}: {source} is not a draft-07 schema; this script validates draft-07"
        )
        return 2

    bad = []
    declared = entry.get("$schema")
    in_force = args.schema or schema.get("$id")
    if declared != in_force:
        bad.append(
            (
                "$schema",
                f"the entry names {declared!r}; the schema in force is {in_force}",
            )
        )
    version = entry.get("version")
    pkgs = entry.get("packages")
    for i, pkg in enumerate(pkgs if isinstance(pkgs, list) else []):
        if not isinstance(pkg, dict):
            continue
        if pkg.get("registryType") == "oci":
            # The registry refuses a `version` on an OCI package when it is
            # published, and the schema takes it: 0.2.0's publish failed on
            # that field after `mcp-publisher validate` had passed. The tag
            # of the identifier is the package's version.
            if "version" in pkg:
                bad.append(
                    (
                        f"packages[{i}].version",
                        "an OCI package carries no version field: the registry "
                        "refuses it — the version is the tag of the identifier",
                    )
                )
            if not str(pkg.get("identifier", "")).endswith(":" + str(version)):
                bad.append(
                    (
                        f"packages[{i}].identifier",
                        f"{pkg.get('identifier')!r} is not the image at tag {version!r}",
                    )
                )
        elif pkg.get("version") != version:
            bad.append(
                (
                    f"packages[{i}].version",
                    f"{pkg.get('version')!r} is not the server's version {version!r}",
                )
            )

    validator = Draft7Validator(schema)
    bad += findings(validator, entry)

    # The control: the same schema must refuse an entry without its name.
    control = dict(entry)
    control.pop("name", None)
    if not findings(validator, control):
        print(
            f"::error::{NAME}: {source} did not refuse an entry without its name: the gate proves nothing"
        )
        return 2

    for where, message in bad:
        print(f"::error file={args.file}::{NAME}: {where}: {message}")
    if bad:
        print(f"{NAME}: {len(bad)} error(s) in {args.file} against {source}")
        return 1
    print(
        f"{NAME}: valid against {source} (an entry without its name is refused: the gate can fail)"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
