#!/usr/bin/env bash
# Run one LoCoMo shape and arm. Each candidate set gets a fresh HelixDB.
set -euo pipefail
if [[ $# != 4 || ! $1 =~ ^(groups|pooled)$ || ! $2 =~ ^(grep|fts|vector|rerank)$ ]]; then
  echo "usage: bash scripts/locomo-run.sh groups|pooled grep|fts|vector|rerank PREPARED OUTPUT" >&2
  exit 2
fi
shape=$1 arm=$2
prepared=$(realpath -- "$3")
output=$(realpath -m -- "$4")
cd "$(dirname "$0")/.."
test -f "$prepared/manifest.json"
mkdir -p "$(dirname "$output")"
mkdir "$output"
scratch=$(mktemp -d)
db=''
cleanup() {
  if [[ -n $db ]]; then docker rm -f "$db" >/dev/null; fi
  rm -rf -- "$scratch"
}
trap cleanup EXIT
go build -o "$scratch/capsa" ./cmd/capsa
git rev-parse HEAD > "$output/commit.txt"
export ENV_FILE=/dev/null CAPSA_FTS_NORM=0 CAPSA_EMBEDDINGS_RECIPE=v1
export CAPSA_EMBEDDINGS_FALLBACK_URL='' CAPSA_RERANK_API=generic
if [[ $arm == vector || $arm == rerank ]]; then
  : "${CAPSA_EMBEDDINGS_BASE_URL:?set the local embeddings endpoint}"
  : "${CAPSA_EMBEDDINGS_MODEL:?set the model}" "${CAPSA_EMBEDDINGS_DIM:?set its width}"
else
  export CAPSA_EMBEDDINGS_BASE_URL=''
fi
ranker=none
mode=$arm
if [[ $arm == rerank ]]; then
  : "${CAPSA_RERANK_BASE_URL:?set the rerank endpoint}"
  ranker=${CAPSA_RERANK_MODEL:?set the cross-encoder model}
  mode=vector
else
  export CAPSA_RERANK_BASE_URL=''
fi
corpora=("$prepared/pooled")
if [[ $shape == groups ]]; then corpora=("$prepared/groups/"*); fi
raw=()
for corpus in "${corpora[@]}"; do
  name=$(basename "$corpus")
  out="$output/$name"
  mkdir "$out"
  echo "$name: $shape $arm"
  if [[ $arm == grep ]]; then
    python3 scripts/locomo.py grep --corpus "$corpus/corpus" --questions "$corpus/questions.json" --out "$out/raw.json"
  else
    image=$(awk '$1 == "image:" && $2 ~ /^ghcr.io\/helixdb\/helixdb:/ {print $2}' docker-compose.yml)
    db=$(docker run -d -p 127.0.0.1::8080 -e HELIX_TELEMETRY_LEVEL=off "$image")
    CAPSA_HELIX_URL="http://$(docker port "$db" 8080/tcp)"
    export CAPSA_HELIX_URL
    for _ in {1..60}; do
      if curl --max-time 2 -fsS "$CAPSA_HELIX_URL/readyz" >/dev/null; then break; fi
      sleep 1
    done
    curl --max-time 2 -fsS "$CAPSA_HELIX_URL/readyz" >/dev/null
    docker image inspect --format '{{index .RepoDigests 0}}' "$image" > "$output/helix-image.txt"
    "$scratch/capsa" eval run --corpus "$corpus/corpus" --questions "$corpus/questions.json" \
      --slug locomo --mode "$mode" --rerank "$ranker" --limit 50 --wrap=false \
      --out "$out" --raw "$out/raw.json" > /dev/null
    python3 - "$out/last.json" "$arm" <<'PY'
import json
import sys
from pathlib import Path
r = json.loads(Path(sys.argv[1]).read_bytes())
arm = sys.argv[2]
mode = "vector+rerank" if arm == "rerank" else arm
if r["arm"]["modes"] != {mode: r["answerable"] + r["negative"]}:
    sys.exit(f"unexpected fallback or missing queries: {r['arm']['modes']}")
if r["import"]["created"] != r["corpus"]["files"] or r["corpus"]["concepts"] != r["corpus"]["files"]:
    sys.exit("incomplete import")
if arm != "fts" and (r["import"]["failed"] or r["corpus"]["pending_chunks"]):
    sys.exit("incomplete vector index")
PY
    docker rm -f "$db" > /dev/null
    db=''
  fi
  raw+=("$out/raw.json")
done
python3 scripts/locomo.py summarize --prepared "$prepared" --out "$output/score" --capsa "$scratch/capsa" "${raw[@]}"
