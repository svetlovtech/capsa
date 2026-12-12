"""The registry entry's gate. Run python3 scripts/test_server_json.py.

scripts/server-json.py refuses what the registry refuses at publish time and
the schema alone does not: a `version` field on an OCI package (the registry
rejected 0.2.0's publish on it). The schema here is the least one the script
takes, under the real schema's `$id` so that the committed file names it: the
real one is the CI job's, fetched there — a unit test needs no network. The
stamp of a release is the workflow's jq filter: the test reads it from the
workflow, so the file a release publishes is checked too.
"""

import json
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
from unittest import TestCase, main, skipUnless

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts" / "server-json.py"
WORKFLOW = ROOT / ".github" / "workflows" / "release.yml"
ENTRY = ROOT / "server.json"
VERSION = "1.2.3"

SCHEMA = {
    "$schema": "http://json-schema.org/draft-07/schema#",
    "$id": "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json",
    "type": "object",
    "required": ["name"],
    "properties": {"name": {"type": "string"}},
}


def entry(**fields):
    """A server with one OCI package at the server's version; `fields` are
    written over the package."""
    pkg = {
        "registryType": "oci",
        "identifier": f"ghcr.io/example/server:{VERSION}",
        "transport": {"type": "stdio"},
    }
    pkg.update(fields)
    return {
        "$schema": SCHEMA["$id"],
        "name": "io.github.example/server",
        "version": VERSION,
        "packages": [pkg],
    }


def run(*args, stdin=None):
    return subprocess.run(
        args, input=stdin, capture_output=True, text=True, check=False
    )


class Gate(TestCase):
    def gate(self, doc, schema=None):
        """The script on `doc`, as the CI job runs it: the exit code, the output."""
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            (tmp / "schema.json").write_text(
                json.dumps(SCHEMA if schema is None else schema), encoding="utf-8"
            )
            (tmp / "entry.json").write_text(json.dumps(doc), encoding="utf-8")
            p = run(
                sys.executable,
                str(SCRIPT),
                "--schema-file",
                str(tmp / "schema.json"),
                "--file",
                str(tmp / "entry.json"),
            )
        return p.returncode, p.stdout

    def test_an_oci_package_at_its_tag_with_no_version_is_valid(self):
        code, out = self.gate(entry())
        self.assertEqual(code, 0, out)

    def test_an_oci_package_with_a_version_field_is_refused(self):
        # What 0.2.0 published: the schema takes the field, the registry did not.
        code, out = self.gate(entry(version=VERSION))
        self.assertEqual(code, 1, out)
        self.assertIn("packages[0].version", out)
        self.assertIn("an OCI package carries no version field", out)

    def test_an_oci_package_at_another_tag_is_refused(self):
        # Another version, a moving tag, no tag at all.
        for identifier in (
            "ghcr.io/example/server:1.2.2",
            "ghcr.io/example/server:latest",
            "ghcr.io/example/server",
        ):
            with self.subTest(identifier=identifier):
                code, out = self.gate(entry(identifier=identifier))
                self.assertEqual(code, 1, out)
                self.assertIn("packages[0].identifier", out)

    def test_a_package_of_another_registry_carries_the_servers_version(self):
        npm = {"registryType": "npm", "identifier": "@example/server"}
        code, out = self.gate(entry(**npm, version=VERSION))
        self.assertEqual(code, 0, out)
        code, out = self.gate(entry(**npm, version="1.2.2"))
        self.assertEqual(code, 1, out)
        self.assertIn("packages[0].version", out)

    def test_an_entry_without_its_name_is_refused(self):
        doc = entry()
        del doc["name"]
        code, out = self.gate(doc)
        self.assertEqual(code, 1, out)
        self.assertIn("name", out)

    def test_a_schema_that_refuses_nothing_ends_the_gate(self):
        loose = {key: value for key, value in SCHEMA.items() if key != "required"}
        code, out = self.gate(entry(), loose)
        self.assertEqual(code, 2, out)
        self.assertIn("did not refuse", out)

    def test_an_entry_naming_another_schema_is_refused(self):
        doc = entry()
        doc["$schema"] = SCHEMA["$id"].replace("server", "other")
        code, out = self.gate(doc)
        self.assertEqual(code, 1, out)
        self.assertIn("$schema", out)


@skipUnless(shutil.which("jq"), "jq is not on this machine")
class Stamp(TestCase):
    """What a release publishes: the registry job's jq filter on server.json."""

    def test_the_stamped_file_carries_no_version_on_the_oci_package(self):
        text = WORKFLOW.read_text(encoding="utf-8")
        found = re.search(
            r'jq --arg v "\$version" \\\n(.*?)\n\s*server\.json > server\.tmp\.json',
            text,
            re.S,
        )
        self.assertIsNotNone(found, "the registry job's stamp is not read here")
        filter_ = " ".join(line.strip() for line in found.group(1).splitlines())
        filter_ = filter_.rstrip("\\").strip()
        # The filter stands in single quotes in the step: the shell's, not jq's.
        self.assertTrue(filter_.startswith("'") and filter_.endswith("'"), filter_)
        filter_ = filter_[1:-1]
        committed = json.loads(ENTRY.read_text(encoding="utf-8"))
        version = committed["version"]

        # The file as committed, and the file of a tag cut before the field
        # was removed: the stamp leaves no `version` on the package either way.
        stamped_before = json.loads(json.dumps(committed))
        stamped_before["packages"][0]["version"] = version
        for name, doc in (("committed", committed), ("with the field", stamped_before)):
            with self.subTest(file=name):
                p = run("jq", "--arg", "v", version, filter_, stdin=json.dumps(doc))
                self.assertEqual(p.returncode, 0, p.stderr)
                stamped = json.loads(p.stdout)
                self.assertEqual(stamped["version"], version)
                pkg = stamped["packages"][0]
                self.assertNotIn("version", pkg)
                self.assertEqual(
                    pkg["identifier"], "ghcr.io/svetlovtech/capsa-server:" + version
                )
                # And the gate takes what the stamp wrote.
                code, out = Gate().gate(stamped)
                self.assertEqual(code, 0, out)


if __name__ == "__main__":
    main()
