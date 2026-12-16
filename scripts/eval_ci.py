#!/usr/bin/env python3
"""The public set asked of the search on a runner, and the gate of the tree (Python 3.11+).

    python3 scripts/eval_ci.py measure MODEL [MODEL ...]   the candidates on the set: the recall of each and its minutes; no gate is asked
    python3 scripts/eval_ci.py gate                        the set asked under CAPSA_EMBEDDINGS_MODEL and judged against the baseline
    python3 scripts/eval_ci.py baseline [--note TEXT]      the set asked twice on one head, each time on a fresh database: the second against the
                                                            first by the CLI's own gate is the noise of the runs; the first is written as
                                                            the baseline's document — its header, then the run's

SciFact is built by scripts/public_benchmark.py from the archive it pins; the job asks a fixed part of it
(every question with the documents it judges, the other documents by a seed — subset), imported by
`capsa eval run` and asked of the vector search. The model is an open one served by an Ollama at
CAPSA_EMBEDDINGS_BASE_URL: no paid provider and no key. The gate is the CLI's own — `capsa eval compare
--gate` over the baseline and the gate file under eval/ — and this script judges nothing. PostgreSQL
comes from the image EVAL_PG_IMAGE names, as scripts/smoke.sh starts it; a server CAPSA_DATABASE_URL
names is used as it is.
"""

import argparse
import hashlib
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
from datetime import datetime, timezone
import urllib.request
from pathlib import Path

SET = "scifact"
SPLIT = Path("eval/splits") / f"{SET}.json"
GATE = Path("eval/gates") / f"ci-{SET}.json"
BASELINE = Path("eval/baselines") / f"{SET}-vector.json"
MODE = "vector"
DB = "capsa"
# The workflow this script is the job of: its name as `gh run list` takes it.
WORKFLOW = "eval.yml"
# The three extensions are created at the first start of an empty data directory; pg_textsearch must be
# preloaded before a server can create it, so the line goes on the server's command line.
PG_INIT = (
    "CREATE EXTENSION IF NOT EXISTS vector;\n"
    "CREATE EXTENSION IF NOT EXISTS pg_stat_statements;\n"
    "CREATE EXTENSION IF NOT EXISTS pg_textsearch;\n"
)
PG_COMMAND = (
    "printf '" + PG_INIT + "' > /docker-entrypoint-initdb.d/capsa-extensions.sql; "
    "exec docker-entrypoint.sh postgres -c shared_preload_libraries=pg_textsearch,pg_stat_statements"
)

# steps is the job told step by step: a name and the seconds it took, printed and summarized.
steps = []


def step(name, seconds):
    steps.append((name, seconds))
    print(f"{name}: {seconds:.0f} s", flush=True)


def summary(title):
    """The steps as a table in the job's summary, when a runner gives one."""
    path = os.environ.get("GITHUB_STEP_SUMMARY")
    if not path:
        return
    rows = [f"| step | seconds |", "|---|---:|"] + [
        f"| {name} | {seconds:.0f} |" for name, seconds in steps
    ]
    whole = sum(seconds for _, seconds in steps)
    with open(path, "a", encoding="utf-8") as out:
        out.write(
            f"## {title}\n\n"
            + "\n".join(rows)
            + f"\n| **whole** | **{whole:.0f}** |\n\n"
        )


def run(args, env=None, stdin_text=None):
    """A command the job stands or falls with: its output is the job's log."""
    return subprocess.run(
        args, check=True, env=env, input=stdin_text, text=True
    ).returncode


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class Database:
    """The server the run writes into: a container of the image, started here, or one CAPSA_DATABASE_URL named."""

    def __init__(self, url, container=None):
        self.url, self.container = url, container

    @classmethod
    def start(cls, image):
        if os.environ.get("CAPSA_DATABASE_URL"):
            return cls(os.environ["CAPSA_DATABASE_URL"])
        if not image:
            sys.exit(
                "EVAL_PG_IMAGE names the database image, or CAPSA_DATABASE_URL a server"
            )
        container = f"capsa-eval-{os.getpid()}"
        port = free_port()
        run(
            [
                "docker",
                "run",
                "-d",
                "--rm",
                "--name",
                container,
                "-p",
                f"127.0.0.1:{port}:5432",
                "-e",
                f"POSTGRES_DB={DB}",
                "-e",
                "POSTGRES_USER=capsa",
                "-e",
                "POSTGRES_PASSWORD=capsa",
                image,
                "/bin/bash",
                "-c",
                PG_COMMAND,
            ]
        )
        ready = [
            "docker",
            "exec",
            container,
            "pg_isready",
            "-U",
            "capsa",
            "-h",
            "127.0.0.1",
        ]
        deadline = time.monotonic() + 120
        while (
            subprocess.run(
                ready, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
            ).returncode
            != 0
        ):
            if time.monotonic() > deadline:
                sys.exit(f"the database container did not answer in 120 s")
            time.sleep(1)
        # The first start runs the init script after the server is first ready and restarts it: one
        # more second, then the extensions are there.
        time.sleep(2)
        return cls(
            f"postgres://capsa:capsa@127.0.0.1:{port}/{DB}?sslmode=disable", container
        )

    def empty(self):
        """A fresh database for the next model: a vector another model made is never ranked."""
        if self.container:
            run(
                [
                    "docker",
                    "exec",
                    self.container,
                    "dropdb",
                    "--if-exists",
                    "-U",
                    "capsa",
                    DB,
                ]
            )
            run(["docker", "exec", self.container, "createdb", "-U", "capsa", DB])
            # The extensions were created in the first database alone: a fresh one gets them again.
            run(
                [
                    "docker",
                    "exec",
                    "-i",
                    self.container,
                    "psql",
                    "-U",
                    "capsa",
                    "-d",
                    DB,
                    "-v",
                    "ON_ERROR_STOP=1",
                    "-q",
                ],
                stdin_text=PG_INIT,
            )

    def sql(self, text):
        """A statement or more read from the server as it is, its messages included; nothing when the server is
        not this job's container."""
        if not self.container:
            return None
        return subprocess.run(
            [
                "docker",
                "exec",
                "-i",
                self.container,
                "psql",
                "-U",
                "capsa",
                "-d",
                DB,
                "-q",
            ],
            input=text,
            text=True,
            capture_output=True,
        )

    def close(self):
        if self.container:
            subprocess.run(
                ["docker", "rm", "-f", self.container],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )


# What the database says of a run that failed in it: how many vectors stand, how wide and how large a component
# is — counts and magnitudes alone, never a text. The second statement is the near pass's key (the mean of a
# concept's vectors) with the sum the pass asks of it: where that sum overflows, the server's message is printed.
DIAGNOSTIC = """
SELECT 'chunks' AS what, count(*) AS n, max(wide) AS widest, max(biggest) AS largest, max(rest) AS restless
FROM (SELECT vector_dims(embedding) AS wide,
             (SELECT max(abs(x)) FROM unnest(embedding::real[]) AS x) AS biggest,
             (SELECT count(*) FROM unnest(embedding::real[]) AS x WHERE x <> x OR x = 'Infinity'::real OR x = '-Infinity'::real) AS rest
      FROM chunks WHERE embedding IS NOT NULL) AS s;
SELECT 'keys' AS what, count(*) AS n, max(biggest) AS largest, max(square) AS largest_square
FROM (SELECT (SELECT max(abs(x)) FROM unnest(avg(k.embedding)::text::vector::real[]) AS x) AS biggest,
             (SELECT sum(x * x) FROM unnest(avg(k.embedding)::text::vector::real[]) AS x) AS square
      FROM chunks k GROUP BY k.concept_id) AS s;
"""


def watched(args, env, db):
    """A command the job stands or falls with, looked at every ten seconds for what its database says of the
    vectors as they land: a failed run leaves no chunk to read after it, so the last look that saw one is
    printed with the failure — the job's answer to a statement the store reports by its SQLSTATE alone. The
    command's exit code is the answer."""
    child = subprocess.Popen(args, env=env)
    last = None
    while True:
        try:
            code = child.wait(timeout=10)
            break
        except subprocess.TimeoutExpired:
            answer = db.sql(DIAGNOSTIC)
            if answer is not None and "| 0 |" not in answer.stdout:
                last = answer
    if code != 0 and last is not None:
        print("== the database as the run failed: the last look that saw a vector (counts and magnitudes)", flush=True)
        print(last.stdout, end="", flush=True)
        if last.stderr:
            print(last.stderr, end="", flush=True)
    return code


def diagnose(db):
    """Read the database after a run failed in it, and print what it says: what stands after the failure."""
    answer = db.sql(DIAGNOSTIC)
    if answer is None:
        return
    print("== the database after the failed run (counts and magnitudes)", flush=True)
    print(answer.stdout, end="", flush=True)
    if answer.stderr:
        print(answer.stderr, end="", flush=True)


def ollama(method, path, body=None, timeout=1800):
    """A call of Ollama's own API: the base URL without its `/v1`."""
    base = os.environ.get("CAPSA_EMBEDDINGS_BASE_URL", "").rstrip("/")
    if not base:
        sys.exit("CAPSA_EMBEDDINGS_BASE_URL names the Ollama that serves the model")
    base = base[:-3] if base.endswith("/v1") else base
    data = json.dumps(body).encode() if body is not None else None
    request = urllib.request.Request(
        base + path,
        data=data,
        method=method,
        headers={"Content-Type": "application/json"},
    )
    with urllib.request.urlopen(request, timeout=timeout) as response:
        return json.loads(response.read() or b"{}")


def wait_for_ollama():
    deadline = time.monotonic() + 300
    while True:
        try:
            ollama("GET", "/api/tags", timeout=10)
            return
        except (urllib.error.URLError, OSError, ValueError):
            if time.monotonic() > deadline:
                sys.exit("Ollama did not answer in 300 s")
            time.sleep(2)


def pull(model):
    answer = ollama("POST", "/api/pull", {"model": model, "stream": False})
    if isinstance(answer, dict) and answer.get("error"):
        sys.exit(f"pull {model}: {answer['error']}")


def width(model):
    """How wide the model's vectors are, as Ollama says of the model it serves. The client asks the provider
    for that width and no other (CAPSA_EMBEDDINGS_DIM): its own default is another model's, and a model
    asked for a wider vector than it has refuses every text."""
    answer = ollama("POST", "/api/show", {"model": model}, timeout=60)
    info = answer.get("model_info") if isinstance(answer, dict) else None
    info = info if isinstance(info, dict) else {}
    for key, value in info.items():
        if key == "embedding_length" or key.endswith(".embedding_length"):
            if isinstance(value, int) and value > 0:
                return value
    sys.exit(f"{model}: Ollama does not say how wide its vectors are")


def prepare(work):
    run(
        [
            sys.executable,
            "scripts/public_benchmark.py",
            "prepare",
            "--out",
            str(work / "set"),
            "--dataset",
            SET,
            "--cache",
            str(work / "archives"),
        ]
    )


# The job asks a fixed part of SciFact: every question with the documents it judges, and of the other documents
# as many as bring the count to SUBSET_DOCUMENTS — chosen once, by SUBSET_SEED over a document's name, and never
# again: the baseline and a run ask the same documents. The whole set takes a small model the better part of an
# hour on the runner's CPU, and this part stands under ten minutes. The part's recall is the gate's figure
# alone — it names its part, its model and its day — and is no figure of the benchmark.
PART = f"{SET}-part"
SUBSET_SEED = "capsa-eval-scifact"
SUBSET_DOCUMENTS = 1200
# ENTRY is a document's line in the bundle's index: the path is what the line links to.
ENTRY = re.compile(r"\]\((doc-[^)]+\.md)\)")


def subset(work):
    """The part of the set the job asks, from what prepare wrote: a directory beside the set's, with the documents
    the questions judge, the others the seed names, the bundle's index over them alone and the questions as
    they are. It answers how many documents the part has."""
    whole = work / "set" / SET
    questions = json.loads((whole / "questions.json").read_text(encoding="utf-8"))
    judged = {Path(gold).name for question in questions for gold in question["gold"]}
    corpus = whole / "corpus"
    rest = sorted(path.name for path in corpus.glob("doc-*.md") if path.name not in judged)

    def rank(name):
        """A document's place in the sample: the seed's hash of its name, the same on every machine."""
        return hashlib.sha256(f"{SUBSET_SEED}/{name}".encode("utf-8")).hexdigest()

    rest.sort(key=rank)
    kept = judged | set(rest[: max(0, SUBSET_DOCUMENTS - len(judged))])
    part = asked(work)
    if part.exists():
        shutil.rmtree(part)
    (part / "corpus").mkdir(parents=True)
    for name in sorted(kept):
        shutil.copyfile(corpus / name, part / "corpus" / name)
    lines = (corpus / "index.md").read_text(encoding="utf-8").splitlines()
    entries = [
        line
        for line in lines
        if (entry := ENTRY.search(line)) is None or entry.group(1) in kept
    ]
    (part / "corpus" / "index.md").write_text(
        "\n".join(entries) + "\n", encoding="utf-8", newline="\n"
    )
    shutil.copyfile(whole / "questions.json", part / "questions.json")
    return len(kept)


def asked(work):
    """The part of the set the job asks: its directory under the work directory."""
    return work / "set" / PART


def doctor(capsa, env):
    run([capsa, "doctor", "--fix"], env=env)


def ask(capsa, env, work, model, db=None):
    """One run of the set under the model: the report of `capsa eval run`, under the split and the gate file.
    While it runs the database is looked at (watched): a run that fails raises as a command does."""
    out = work / "out" / model
    began = time.monotonic()
    args = [
        capsa,
        "eval",
        "run",
        "--corpus",
        str(asked(work) / "corpus"),
        "--questions",
        str(asked(work) / "questions.json"),
        "--slug",
        SET,
        "--mode",
        MODE,
        "--rerank",
        "none",
        "--split",
        str(SPLIT),
        "--gate",
        str(GATE),
        "-o",
        str(out),
    ]
    code = watched(args, env, db) if db is not None else run(args, env=env)
    if code != 0:
        raise subprocess.CalledProcessError(code, args)
    step(f"ask ({model})", time.monotonic() - began)
    return json.loads((out / "last.json").read_text(encoding="utf-8"))


def figures(report):
    whole, hold = report["metrics"], report["split"]["holdout"]
    imp, corpus = report["import"], report["corpus"]
    return (
        f"R@5 {whole['R@5']:.3f}, MRR@10 {whole['MRR@10']:.3f}; holdout R@5 {hold['R@5']:.3f}, MRR@10 {hold['MRR@10']:.3f}; "
        f"{corpus['files']} files, {corpus['concepts']} concepts, {imp['embedded']} chunks embedded, "
        f"{imp['failed']} failed, {corpus['pending_chunks']} pending; import {imp['wall_s']:.0f} s; "
        f"search p50 {report['search_p50_ms']:.0f} ms"
    )


def environment(db, model, wide):
    """The process's settings for one model: the server, the model and its width — a vector's identity
    carries its width, and the indexes are built at it."""
    env = dict(
        os.environ,
        CAPSA_DATABASE_URL=db.url,
        CAPSA_EMBEDDINGS_MODEL=model,
        CAPSA_EMBEDDINGS_DIM=str(wide),
        CAPSA_EMBEDDINGS_QUERY_INSTRUCTION="",
    )
    env.pop("ENV_FILE", None)
    return env


def noise(comparison):
    """What the gate said of the second run against the first: the questions the second lost of the gate's metric
    over the holdout (negative: it gained), and the questions whose rank moved at all."""
    verdict = comparison["holdout"]["gate"]
    return verdict["drop_questions"], comparison["holdout"]["rank_changed"]


def compare(capsa, env, before, after):
    """`capsa eval compare --split --gate --json` of one run's document against another's: the comparison as the
    CLI wrote it, and its exit code — the gate's verdict."""
    began = time.monotonic()
    done = subprocess.run(
        [
            capsa,
            "eval",
            "compare",
            str(before),
            str(after),
            "--split",
            str(SPLIT),
            "--gate",
            str(GATE),
            "--json",
        ],
        env=env,
        capture_output=True,
        text=True,
    )
    if done.stderr:
        print(done.stderr, end="", flush=True)
    step("compare", time.monotonic() - began)
    document = json.loads(done.stdout) if done.stdout.strip() else None
    return document, done.returncode


def header(report, note, wide, heard):
    """What the baseline is: the set and the part of it the job asks — its seed, its documents, its chunks and
    its questions —, the model, the day, the runner, the job's time and the noise of two runs on one head beside
    the gate's bound — a gate's figures, never the benchmark's."""
    cpus = os.cpu_count()
    lost, moved = heard
    return {
        "set": SET,
        "subset": {
            "seed": SUBSET_SEED,
            "documents": report["corpus"]["files"],
            "chunks": report["import"]["embedded"],
            "questions": report["search_n"],
        },
        "arm": MODE,
        "model": report["arm"]["configuration"].get("CAPSA_EMBEDDINGS_MODEL"),
        "width": wide,
        "noise_questions": lost,
        "ranks_moved": moved,
        "bound_questions": json.loads(GATE.read_text(encoding="utf-8"))[
            "max_drop_questions"
        ],
        "day": report["at"][:10],
        "runner": f"{os.environ.get('RUNNER_LABEL') or 'a local host'} ({cpus} CPUs)",
        "job_seconds": round(sum(seconds for _, seconds in steps)),
        "note": note,
    }


# A run that judges keeps its verdict — the gate's word on the head, its model, its figures and its day — as the
# artifact a pull request's check reads when the job stands over ten minutes and moves to the night: the artifact's
# name, the document's name in it, and how long a verdict stands (a day and two hours: the cron's hour may slip).
VERDICT_ARTIFACT = "eval-verdict"
VERDICT_FILE = "verdict.json"
NIGHT_SECONDS = 26 * 3600


def verdict(report, model, code, comparison):
    """What a run that judged keeps: a gate's figures under its model and its day, never the benchmark's."""
    return {
        "schema": 1,
        "verdict": "green" if code == 0 else "red",
        "head": os.environ.get("GITHUB_SHA", ""),
        "model": model,
        "at": report["at"],
        "figures": figures(report),
        "drop_questions": comparison["holdout"]["gate"]["drop_questions"]
        if comparison
        else None,
        "ranks_moved": comparison["holdout"]["rank_changed"] if comparison else None,
        "job_seconds": round(sum(seconds for _, seconds in steps)),
    }


def night(work, now=None):
    """The last night's verdict, as a pull request's check reads it: the newest of the workflow's finished runs
    that kept one. Exits 0 when it is green and younger than a night, 1 when it is red or stale, and 3 when none
    stands — the pull request then asks the set itself. The workflow's runs are read with the job's own token,
    which reads and pushes nothing."""
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if not token:
        sys.exit("GH_TOKEN names the job's token, which reads the workflow's artifacts")
    env = dict(os.environ, GH_TOKEN=token)
    listing = subprocess.run(
        [
            "gh",
            "run",
            "list",
            "--workflow",
            WORKFLOW,
            "--status",
            "completed",
            "--limit",
            "20",
            "--json",
            "databaseId,event",
        ],
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    for run in json.loads(listing.stdout):
        if run["event"] == "pull_request":
            continue
        into = work / "night" / str(run["databaseId"])
        taken = subprocess.run(
            [
                "gh",
                "run",
                "download",
                str(run["databaseId"]),
                "-n",
                VERDICT_ARTIFACT,
                "-D",
                str(into),
            ],
            env=env,
            capture_output=True,
            text=True,
        )
        if taken.returncode != 0:
            # A run that kept no verdict: a candidate measured, a baseline written.
            continue
        document = json.loads((into / VERDICT_FILE).read_text(encoding="utf-8"))
        then = datetime.fromisoformat(document["at"].replace("Z", "+00:00"))
        age = ((now or datetime.now(timezone.utc)) - then).total_seconds()
        stood = document["verdict"] == "green" and age <= NIGHT_SECONDS
        print(
            f"== the last verdict of a night: {document['verdict']} on {document['head'][:8]} under "
            f"{document['model']} ({document['figures']}); {age / 3600:.1f} hours old — "
            + ("it stands" if stood else "it does not stand"),
            flush=True,
        )
        sys.exit(0 if stood else 1)
    print(
        "== no verdict of a night stands: the pull request asks the set itself",
        flush=True,
    )
    sys.exit(3)


def main():
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    commands = parser.add_subparsers(dest="command", required=True)
    candidates = commands.add_parser(
        "measure", help="the candidates measured on the set; no gate is asked"
    )
    candidates.add_argument("models", nargs="+", metavar="MODEL")
    gate = commands.add_parser(
        "gate", help="the set judged against the baseline by the CLI's gate"
    )
    base = commands.add_parser(
        "baseline", help="the run written as the baseline's document"
    )
    base.add_argument(
        "--note",
        default="",
        help="the bound's reason: the noise measured and the bound taken",
    )
    dark = commands.add_parser(
        "night", help="the last night's verdict, as a pull request's check reads it"
    )
    dark.add_argument(
        "--work",
        type=Path,
        default=Path(tempfile.gettempdir()) / "capsa-eval-ci",
        help="where the verdicts are downloaded",
    )
    for command in (candidates, gate, base):
        command.add_argument(
            "--bin",
            default=os.environ.get("CAPSA_BIN", "capsa"),
            help="the capsa binary",
        )
        command.add_argument(
            "--work",
            type=Path,
            default=Path(tempfile.gettempdir()) / "capsa-eval-ci",
            help="where the set and the runs are written (the set's archive is kept there)",
        )
    args = parser.parse_args()
    work = args.work
    work.mkdir(parents=True, exist_ok=True)
    if args.command == "night":
        night(work)
    capsa = args.bin

    began = time.monotonic()
    db = Database.start(os.environ.get("EVAL_PG_IMAGE"))
    try:
        step("database", time.monotonic() - began)
        began = time.monotonic()
        wait_for_ollama()
        step("Ollama ready", time.monotonic() - began)
        began = time.monotonic()
        prepare(work)
        step("the set built", time.monotonic() - began)
        began = time.monotonic()
        documents = subset(work)
        step("the part chosen", time.monotonic() - began)
        print(
            f"== the part of {SET} the job asks: {documents} documents, every question kept",
            flush=True,
        )

        if args.command == "measure":
            for model in args.models:
                began = time.monotonic()
                pull(model)
                step(f"pull ({model})", time.monotonic() - began)
                env = environment(db, model, width(model))
                db.empty()
                began = time.monotonic()
                doctor(capsa, env)
                step(f"doctor ({model})", time.monotonic() - began)
                try:
                    report = ask(capsa, env, work, model, db)
                except subprocess.CalledProcessError as err:
                    # The provider's refusal is a measure too: a model that cannot take the set's
                    # chunks whole is no candidate. The next one is asked on a fresh database.
                    print(f"== {model}: the run failed ({err.returncode})", flush=True)
                    diagnose(db)
                    continue
                print(f"== {model}: {figures(report)}", flush=True)
            summary(f"The candidates on {SET}")
            return

        model = os.environ.get("CAPSA_EMBEDDINGS_MODEL")
        if not model:
            sys.exit("CAPSA_EMBEDDINGS_MODEL names the model the gate asks under")
        began = time.monotonic()
        pull(model)
        step(f"pull ({model})", time.monotonic() - began)
        wide = width(model)
        env = environment(db, model, wide)
        began = time.monotonic()
        doctor(capsa, env)
        step("doctor", time.monotonic() - began)
        try:
            report = ask(capsa, env, work, model, db)
        except subprocess.CalledProcessError:
            diagnose(db)
            raise
        print(f"== {model}: {figures(report)}", flush=True)
        if report["corpus"]["pending_chunks"] or report["import"]["failed"]:
            sys.exit("chunks are without a vector: the run measures nothing")
        if args.command == "baseline":
            # The job runs twice on one head, the second time on a fresh database, so that every vector is
            # made again: the difference of the two is the noise of a run, and the CLI's own gate says
            # whether the second stands within the bound against the first — above it, no baseline is
            # written: the gate file's threshold is raised first.
            first = work / "out" / model / "first.json"
            shutil.copyfile(work / "out" / model / "last.json", first)
            db.empty()
            began = time.monotonic()
            doctor(capsa, env)
            step("doctor again", time.monotonic() - began)
            again = ask(capsa, env, work, model, db)
            if again["corpus"]["pending_chunks"] or again["import"]["failed"]:
                sys.exit(
                    "chunks are without a vector in the second run: it measures nothing"
                )
            print(f"== the second run: {figures(again)}", flush=True)
            comparison, code = compare(
                capsa, env, first, work / "out" / model / "last.json"
            )
            heard = noise(comparison)
            print(
                f"== the noise of two runs on one head: {heard[0]:g} question(s) lost of the gate's metric "
                f"over the holdout, {heard[1]} rank(s) moved",
                flush=True,
            )
            if code != 0:
                sys.exit(
                    f"the second run does not stand within the gate's bound against the first (compare exited {code}): "
                    "no baseline is written — the threshold is read again"
                )
            summary(f"The baseline of {SET}: two runs")
            document = {
                "schema": report["schema"],
                "baseline": header(report, args.note, wide, heard),
                **{k: v for k, v in report.items() if k != "schema"},
            }
            BASELINE.parent.mkdir(parents=True, exist_ok=True)
            BASELINE.write_text(
                json.dumps(document, indent=2, ensure_ascii=False) + "\n",
                encoding="utf-8",
            )
            print(f"== the baseline written: {BASELINE}")
            return
        comparison, code = compare(capsa, env, BASELINE, work / "out" / model / "last.json")
        summary(f"{SET} asked of the {MODE} search ({model})")
        kept = Path(tempfile.gettempdir()) / "capsa-eval-verdict.json"
        kept.write_text(json.dumps(verdict(report, model, code, comparison), indent=2) + "\n", encoding="utf-8")
        print(f"== the verdict kept: {kept}")
        sys.exit(code)
    finally:
        db.close()


if __name__ == "__main__":
    main()
