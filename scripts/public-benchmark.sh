#!/usr/bin/env bash
# From a clone: run one BEIR arm against a new, disposable graph.
set -euo pipefail
if [[ $# != 4 || ! $1 =~ ^(nfcorpus|scifact)$ || ! $2 =~ ^(fts|vector)$ ]]; then
  echo "usage: bash scripts/public-benchmark.sh DATASET MODE PREPARED_DIR OUTPUT_DIR" >&2
  exit 2
fi
dataset=$1
mode=$2
prepared=$(realpath -- "$3")/$dataset
output=$(realpath -m -- "$4")
test -f "$prepared/questions.json"
mkdir -p "$(dirname "$output")"
mkdir "$output"  # Each invocation keeps its own raw ranking and report.
cd "$(dirname "$0")/.."
image=$(awk '$1 == "image:" && $2 ~ /^ghcr.io\/helixdb\/helixdb:/ {print $2}' docker-compose.yml)
db=$(docker run -d -p 127.0.0.1::8080 -e HELIX_TELEMETRY_LEVEL=off "$image")
trap 'docker rm -f "$db" >/dev/null' EXIT
CAPSA_HELIX_URL="http://$(docker port "$db" 8080/tcp)"
export CAPSA_HELIX_URL
for i in {1..60}; do
  if curl --max-time 2 -fsS "$CAPSA_HELIX_URL/readyz" >/dev/null; then break; fi
  sleep 1
done
curl --max-time 2 -fsS "$CAPSA_HELIX_URL/readyz" >/dev/null
export ENV_FILE=/dev/null CAPSA_FTS_NORM=0 CAPSA_EMBEDDINGS_RECIPE=v1
export CAPSA_RERANK_BASE_URL='' CAPSA_EMBEDDINGS_FALLBACK_URL=''
if [[ $mode == fts ]]; then
  export CAPSA_EMBEDDINGS_BASE_URL='' CAPSA_EMBEDDINGS_API_KEY=''
else
  : "${CAPSA_EMBEDDINGS_BASE_URL:?set the embeddings endpoint for this arm}"
  : "${CAPSA_EMBEDDINGS_MODEL:?set the model name}" "${CAPSA_EMBEDDINGS_DIM:?set the model width}"
fi
docker image inspect --format '{{index .RepoDigests 0}}' "$image" > "$output/helix-image.txt"
git rev-parse HEAD > "$output/commit.txt"
go run ./cmd/capsa eval run --corpus "$prepared/corpus" --questions "$prepared/questions.json" \
  --slug "$dataset" --mode "$mode" --rerank none --limit 50 --out "$output" --raw "$output/raw.json" >/dev/null
python3 - "$output/last.json" "$mode" <<'PY'
import json
import sys
from pathlib import Path

result = json.loads(Path(sys.argv[1]).read_text())
mode = sys.argv[2]
if result["import"]["created"] != result["corpus"]["files"]:
    sys.exit("The import did not store the entire corpus")
if result["arm"]["modes"] != {mode: result["answerable"]}:
    sys.exit("Unexpected fallback or incomplete test-query coverage")
if mode == "vector" and (result["import"]["failed"] or result["corpus"]["pending_chunks"]):
    sys.exit("The vector arm has unindexed chunks")
print(json.dumps(result["metrics"]))
PY
python3 scripts/public_benchmark.py score --dataset-dir "$prepared" --raw "$output/raw.json" --mode "$mode" \
  | tee "$output/ndcg.json"
