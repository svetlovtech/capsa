#!/usr/bin/env bash
# Reproduce one resource table on a Linux Docker host. Each run owns its graph.
set -euo pipefail

if [[ $# -lt 2 || ! $1 =~ ^(1000|10000)$ ]]; then
  echo "usage: bash scripts/resources.sh {1000|10000} OUTPUT.md [--seconds N --settle N]" >&2
  exit 2
fi
size=$1
output=$(realpath -m -- "$2")
shift 2
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
capsa_pid=''
helix_pid=''
extract_id=''
cleanup() {
  if [[ -n $capsa_pid ]]; then kill "$capsa_pid" 2>/dev/null || true; wait "$capsa_pid" 2>/dev/null || true; fi
  if [[ -n $helix_pid ]]; then kill "$helix_pid" 2>/dev/null || true; wait "$helix_pid" 2>/dev/null || true; fi
  if [[ -n $extract_id ]]; then docker rm "$extract_id" >/dev/null || true; fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

extract() {
  extract_id=$(docker create "$1")
  docker cp "$extract_id:$2" "$3"
  docker rm "$extract_id" >/dev/null
  extract_id=''
  chmod 755 "$3"
}

ready() {
  local address=$1 pid=$2
  for _ in {1..60}; do
    if curl --silent --fail --max-time 2 "$address/readyz" >/dev/null; then return 0; fi
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    sleep 1
  done
  echo "server did not become ready at $address" >&2
  return 1
}

helix_ref=$(awk '$1 == "image:" && $2 ~ /^ghcr.io\/helixdb\/helixdb:/ {print $2}' docker-compose.yml)
docker pull "$helix_ref" >/dev/null
helix_digest=$(docker image inspect -f '{{index .RepoDigests 0}}' "$helix_ref")
docker build --iidfile "$tmp/image.id" . >&2
capsa_image=$(cat "$tmp/image.id")
extract "$helix_ref" /bin/helix-server "$tmp/helix-server"
extract "$capsa_image" /capsa "$tmp/capsa"
python3 scripts/resources.py generate "$tmp/bundle" --size "$size"
mkdir "$tmp/data"

# Select three different loopback ports while the sockets are held together.
read -r http grpc api < <(python3 - <<'PY'
import socket
sockets = [socket.socket() for _ in range(3)]
for sock in sockets:
    sock.bind(("127.0.0.1", 0))
print(*(sock.getsockname()[1] for sock in sockets))
PY
)
export CAPSA_HELIX_URL="http://127.0.0.1:$http" CAPSA_HTTP_ADDR="127.0.0.1:$api"
export ENV_FILE="$tmp/empty.env" CAPSA_TOOLS=memory,tasks CAPSA_RERANK_BASE_URL=''
touch "$ENV_FILE"
HELIX_HTTP_ADDR="127.0.0.1:$http" HELIX_GRPC_ADDR="127.0.0.1:$grpc" \
  HELIX_DATA_DIR="$tmp/data" HELIX_TELEMETRY_LEVEL=off DO_NOT_TRACK=1 \
  "$tmp/helix-server" >"$tmp/helix.log" 2>&1 &
helix_pid=$!
ready "$CAPSA_HELIX_URL" "$helix_pid"
"$tmp/capsa" serve >"$tmp/capsa.log" 2>&1 &
capsa_pid=$!
ready "http://$CAPSA_HTTP_ADDR" "$capsa_pid"
CAPSA_TOKEN=$("$tmp/capsa" token create --name resources --scopes read,write | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
export CAPSA_TOKEN

mode=(--mode fts)
if [[ -n ${CAPSA_EMBEDDINGS_BASE_URL:-} ]]; then
  mode=(--mode vector --model "${CAPSA_EMBEDDINGS_MODEL:?set the model used for the vector run}")
fi
python3 scripts/resources.py measure \
  --url "http://$CAPSA_HTTP_ADDR" --binary "$tmp/capsa" --bundle "$tmp/bundle" \
  --capsa "$capsa_pid" --helix "$helix_pid" --data-dir "$tmp/data" \
  --capsa-image "$capsa_image" --helix-image "$helix_digest" \
  --docker-version "$(docker version --format '{{.Server.Version}}')" \
  --host "${RESOURCES_HOST_LABEL:-$(hostname)}" "${mode[@]}" --output "$output" "$@"
