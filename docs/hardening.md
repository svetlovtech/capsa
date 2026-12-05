# Protect a self-hosted HelixDB

HelixDB holds the graph in plaintext. Keep its port private. Give remote capsa
clients an HTTPS endpoint that checks a bearer on every request. These examples
use separate Docker networks for the client and database on one disposable
Linux host. Only Caddy joins both networks. Use an encrypted filesystem for
the database volume, object-store cache and any temporary sensitive files.

## Observed on 2026-12-05

The [Ubuntu 24.04 rehearsal](https://github.com/svetlovtech/capsa/actions/runs/47547393235/job/145759009131)
used the image digests in the setup below and a freshly built capsa image
with ID `sha256:b8ee544aef4e6bcff4703a02209cf2e994410299e5f4c37f4880a366cfead398`.

| Check | Observed output |
| --- | --- |
| Request with no bearer, then with the wrong bearer | `HTTP 401` for each |
| Authorized doctor through TLS, directory writer and S3 writer | `.ready` was `true` for both |
| New server after an encrypted cold backup | `cmp` exited 0 for the full stats reports. The restored bundle was `{"slug":"example","concepts":3}`. |
| Bucket versioning and default encryption | `Enabled` and `AES256` |
| Data object written by HelixDB | `{"encryption":"AES256","versioned":true}` |
| Compose with both capability sets dropped, privilege escalation disabled and a read-only capsa root | Docker copied a bundle to `/tmp/guide`. The import counted three concepts and the doctor returned ready. |

## Put a TLS proxy in front of the writer

Start in a fresh capsa checkout with Bash, Docker, curl, jq, OpenSSL and age
installed. Run the blocks in order in one shell. The randomly named resources
and credentials belong to this exercise. Use a certificate issued for the
server's DNS name and distribute its CA over a trusted channel on separate
hosts. The certificate and example hostname below exercise that trust locally.

~~~bash
set -euo pipefail
umask 077
fixture=$(realpath testdata/smoke)
lab=$(mktemp -d)
name="capsa-$(openssl rand -hex 5)"
dbnet="$name-db"; front="$name-client"; writer="$name-writer"; proxy="$name-proxy"
helix_image=ghcr.io/helixdb/helixdb:v0.0.21@sha256:fad31d89f5d5b9236cca1bd7ede69a0dc55212679d87b14968efc45a252d77d3
caddy_image=caddy:2.10.2-alpine@sha256:4c6e91c6ed0e2fa03efd5b44747b625fec79bc9cd06ac5235a779726618e530d
tar_image=busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
store_image=ghcr.io/chrislusf/seaweedfs:4.56@sha256:01e431db4f26c46be5c9a038e52931e7a067066b4d1fa3cbf08f720481f8466d
aws_image=amazon/aws-cli:2.32.0@sha256:bb82c6ce5c78cd8aad48d0003ab097c858cda14f9ce389c2345c50cce0104efd
client_image="$name-client:local"
docker build -q -t "$client_image" .
for image in "$helix_image" "$caddy_image" "$tar_image" "$store_image" "$aws_image"; do
  docker pull -q "$image"
  docker image inspect --format '{{index .RepoDigests 0}}' "$image"
done
docker network create --internal "$dbnet"
docker network create "$front"
cd "$lab"
export CAPSA_HELIX_API_KEY="$(openssl rand -hex 32)"
export CAPSA_HELIX_URL=https://db.example.test:8443
openssl req -x509 -newkey rsa:3072 -sha256 -days 2 -nodes \
  -keyout tls.key -out tls.crt -subj '/CN=db.example.test' \
  -addext 'subjectAltName=DNS:db.example.test'
chmod 644 tls.crt
cat > Caddyfile <<'CADDY'
{
  admin off
  persist_config off
  auto_https disable_redirects
}
https://db.example.test:8443 {
  tls /cert/tls.crt /cert/tls.key
  @authorized header Authorization "Bearer {$CAPSA_HELIX_API_KEY}"
  handle @authorized {
    reverse_proxy helix:8080 {
      header_up -Authorization
    }
  }
  handle {
    respond 401
  }
}
CADDY
docker run -d --name "$proxy" --network "$front" --network-alias db.example.test \
  -p 127.0.0.1:8443:8443 -e CAPSA_HELIX_API_KEY \
  -v "$lab/Caddyfile:/etc/caddy/Caddyfile:ro" \
  -v "$lab/tls.crt:/cert/tls.crt:ro" -v "$lab/tls.key:/cert/tls.key:ro" "$caddy_image"
docker network connect "$dbnet" "$proxy"
local_writer() {
  docker run -d --name "$writer" --network "$dbnet" --network-alias helix \
    --cap-drop ALL --security-opt no-new-privileges --ulimit nofile=65536:65536 \
    -e HELIX_TELEMETRY_LEVEL=off -e HELIX_DATA_DIR=/var/lib/helix \
    -v "$1:/var/lib/helix" "$helix_image"
}
capsa() {
  docker run --rm --network "$front" --cap-drop ALL --security-opt no-new-privileges \
    --read-only -v "$lab/tls.crt:/cert/ca.crt:ro" -e SSL_CERT_FILE=/cert/ca.crt \
    -v "$fixture:/bundle:ro" -e CAPSA_HELIX_API_KEY -e CAPSA_HELIX_URL "$client_image" "$@"
}
probe() {
  curl --silent --show-error --max-time 5 --noproxy '*' --cacert tls.crt \
    --resolve db.example.test:8443:127.0.0.1 "$@" "$CAPSA_HELIX_URL/healthz"
}
wait_writer() {
  for ((attempt=0; attempt<90; attempt++)); do
    if probe --fail -H "Authorization: Bearer $CAPSA_HELIX_API_KEY" 2>/dev/null |
        jq -e '.ready == true' >/dev/null; then return; fi
    sleep 1
  done
  return 1
}
local_writer "$name-original"
wait_writer
for header in 'Accept: application/json' 'Authorization: Bearer deliberately-invalid'; do
  code=$(probe -o /dev/null -w '%{http_code}' -H "$header")
  echo "HTTP $code"; test "$code" = 401
done
capsa doctor | jq -e '.ready'
capsa import --dir /bundle --slug example | jq -e '.concepts == 3'
~~~

For another machine, publish only the proxy port on the intended interface,
restrict ingress to the capsa hosts, and set the client's CAPSA_HELIX_URL and
CAPSA_HELIX_API_KEY. The proxy strips the bearer before forwarding requests
to the writer. Keep the key and TLS private key in the server's secret store.
Only the public CA certificate belongs with clients. The doctor reports a
transport warning for HTTP to a potentially public address. It classifies the
configured hostname without a DNS lookup. A warning leaves a healthy writer ready.

## Back up the stopped writer and restore into a fresh volume

The capture point is after a clean shutdown. The archive streams directly
from the read-only volume into age. A production backup job only needs the
recipient's public key. Keep the recovery identity in a separate protected
location. Here it is generated locally for the restore rehearsal.

~~~bash
capsa stats | jq -S . > before.json
docker stop --time 120 "$writer"
test "$(docker inspect --format '{{.State.ExitCode}}' "$writer")" = 0
docker rm "$writer"
age-keygen -o recovery.key
recipient=$(age-keygen -y recovery.key)
docker run --rm --user 65532:65532 -v "$name-original:/data:ro" "$tar_image" \
  tar -C /data -cf - . | age -r "$recipient" -o graph.tar.age
test -s graph.tar.age
# Initialize ownership using the image, without starting the new writer.
docker create --name "$name-init" -v "$name-restored:/var/lib/helix" "$helix_image"
docker rm "$name-init"
age -d -i recovery.key graph.tar.age | docker run -i --rm --user 65532:65532 \
  -v "$name-restored:/data" "$tar_image" tar -C /data -xf -
local_writer "$name-restored"
wait_writer
capsa stats | jq -S . > restored.json
cmp before.json restored.json
jq -ce '.bundles[] | select(.slug == "example" and .concepts == 3) | {slug,concepts}' restored.json
docker stop --time 120 "$writer"
docker rm "$writer"
~~~

## Use a versioned S3 bucket with server-side encryption

The same proxy and client now address a fresh writer backed by an
S3-compatible bucket. This isolated test uses SeaweedFS on the private
Docker network, with a new bucket, S3 credentials and a separate encryption
key. The object store publishes no ports. For an existing service, provision
a private bucket, enable versioning and default encryption before any writes,
and give the writer an identity scoped to that bucket. For AWS S3 use the
regional HTTPS endpoint and workload credentials. Across hosts, configure an
HTTPS object-store endpoint with a trusted certificate. The HTTP opt-in below
is only for the same-host Docker network. The local disk cache can contain
readable content, so put its volume on encrypted storage.

~~~bash
export AWS_ACCESS_KEY_ID="$(openssl rand -hex 12)"
export AWS_SECRET_ACCESS_KEY="$(openssl rand -hex 32)"
export WEED_S3_SSE_KEK="$(openssl rand -hex 32)"
export AWS_DEFAULT_REGION=us-east-1
bucket="$name-graph"
jq -n '{identities:[{name:"exercise",credentials:[{accessKey:env.AWS_ACCESS_KEY_ID,
  secretKey:env.AWS_SECRET_ACCESS_KEY}],actions:["Admin","Read","List","Tagging","Write"]}]}' > s3.json
# The parent directory is 0700. The one file mounted into the container
# must also be readable by the unprivileged SeaweedFS process.
chmod 644 s3.json
docker run -d --name "$name-objects" --network "$dbnet" --network-alias objects \
  -v "$lab/s3.json:/config/s3.json:ro" -v "$name-objects:/data" -e WEED_S3_SSE_KEK \
  "$store_image" mini -dir=/data -s3.config=/config/s3.json -master.telemetry=false \
  -admin.ui=false -webdav=false -s3.port.iceberg=0 -s3.port.lance=0
s3() {
  docker run --rm --network "$dbnet" -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY \
    -e AWS_DEFAULT_REGION "$aws_image" --endpoint-url http://objects:8333 s3api "$@"
}
for ((attempt=0; attempt<30; attempt++)); do
  if s3 list-buckets >/dev/null 2>&1; then break; fi
  sleep 2
done
s3 create-bucket --bucket "$bucket"
s3 put-bucket-versioning --bucket "$bucket" --versioning-configuration Status=Enabled
s3 put-bucket-encryption --bucket "$bucket" --server-side-encryption-configuration \
  '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"}}]}'
s3 get-bucket-versioning --bucket "$bucket" | jq -er '.Status | select(. == "Enabled")'
s3 get-bucket-encryption --bucket "$bucket" | jq -er \
  '.ServerSideEncryptionConfiguration.Rules[0].ApplyServerSideEncryptionByDefault.SSEAlgorithm | select(. == "AES256")'
docker run -d --name "$writer" --network "$dbnet" --network-alias helix \
  --cap-drop ALL --security-opt no-new-privileges --ulimit nofile=65536:65536 \
  -e HELIX_TELEMETRY_LEVEL=off -e S3_BUCKET="$bucket" -e S3_REGION="$AWS_DEFAULT_REGION" \
  -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_ENDPOINT=http://objects:8333 \
  -e AWS_ALLOW_HTTP=true -e HELIX_DISK_CACHE_DIR=/var/cache/helix \
  -v "$name-cache:/var/cache/helix" "$helix_image"
wait_writer
capsa doctor | jq -e '.ready'
capsa import --dir /bundle --slug example | jq -e '.concepts == 3'
capsa stats | jq -ce '.bundles[] | select(.slug == "example" and .concepts == 3) | {slug,concepts}'
docker stop --time 120 "$writer"
object=$(s3 list-object-versions --bucket "$bucket" | jq -ce \
  'first(.Versions[] | select(.IsLatest and (.VersionId | strings | length > 0) and .VersionId != "null"))')
key=$(jq -r .Key <<< "$object")
version=$(jq -r .VersionId <<< "$object")
s3 head-object --bucket "$bucket" --key "$key" --version-id "$version" | jq -ce --arg version "$version" \
  'select(.ServerSideEncryption == "AES256" and .VersionId == $version) |
   {encryption:.ServerSideEncryption, versioned:true}'
~~~

For teardown, remove the three exercise containers (the S3 writer is already
stopped), then the networks and volumes created under the random prefix.
Retain the encrypted backup and its recovery key according to your backup
policy. The disposable exercise directory also contains the proxy credentials
and S3 configuration.

~~~bash
docker rm "$writer"
docker stop "$proxy" "$name-objects"
docker rm -v "$proxy" "$name-objects"
docker network rm "$front" "$dbnet"
docker volume rm "$name-original" "$name-restored" "$name-cache" "$name-objects"
~~~

The upstream configuration and API references were checked on 2026-12-05.
[HelixDB local server](https://docs.helix-db.com/database/helix-db/start-here/local-development/local-server),
[Caddy header matcher](https://caddyserver.com/docs/caddyfile/matchers#header),
[SeaweedFS encryption](https://github.com/seaweedfs/seaweedfs/wiki/Server-Side-Encryption),
[S3 bucket encryption](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutBucketEncryption.html).
