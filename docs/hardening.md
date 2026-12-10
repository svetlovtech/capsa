# Protect a self-hosted HelixDB

## Three protections

Each is a command of the host's: none is inside capsa, and none hides the data from the host's root or from
the server's own process, which read it in the clear.

1. The data on an encrypted directory. It must exist and be yours; the summary says whether its disk is
   encrypted: `yes`, `no` or `unknown`.

   ~~~bash
   capsa init --docker --data-dir /srv/capsa-data
   ~~~

   - A disk the provider encrypts: any directory of yours on it.
   - LUKS: `sudo cryptsetup open /dev/sdX capsa && sudo mount /dev/mapper/capsa /srv`, and the directory under `/srv`.
   - gocryptfs: a directory under the mount gocryptfs opens.

2. TLS and a bearer in front of the server, with the proxy of the next section.

   ~~~bash
   CAPSA_HELIX_API_KEY=<key> capsa init --helix https://db.example.test:8443
   ~~~

3. A backup under a key, after a clean stop of the server.

   ~~~bash
   tar -C /srv/capsa-data -cf - . | age -r "$recipient" -o graph.tar.age
   ~~~

The sections below are the record of each, run in a lab.

The HelixDB server has no authentication of its own: its port is the
operator's. Keep it on loopback, or behind a proxy that checks a bearer on
every request. Keep its volume, the object-store cache and the backups on
encrypted storage.

| What | How |
| --- | --- |
| The server's port | Loopback, or a TLS proxy that answers 401 without the bearer and strips it before forwarding |
| The certificate | Issued for the server's DNS name; the CA certificate goes to the clients over a trusted channel, the keys stay in the server's secret store |
| The data volume | An encrypted filesystem |
| A backup | An archive of the stopped server, encrypted with `age` to a public key; the recovery key in a separate protected location |
| An object store behind the server | A private bucket with versioning and default encryption, the server's identity scoped to it; an HTTPS endpoint across hosts |
| Telemetry | The compose file sets `HELIX_TELEMETRY_LEVEL=off` |
| The engine's network | `db` holds the engine and capsa alone; the embeddings service has `tools`, which it shares with capsa. A service added to the compose file is given `tools` alone: it reaches capsa and every other service given `tools`, never the engine; given `db`, it reaches the engine as capsa does |

`capsa doctor` warns of an HTTP address that may be public — it reads the
configured hostname, with no DNS lookup — and a warning leaves a healthy
server `ready`.

## A TLS proxy that checks the bearer

Caddy joins the client's network and the database's; nothing else does. The
client carries `CAPSA_HELIX_URL`, `CAPSA_HELIX_API_KEY` and the CA certificate
(`SSL_CERT_FILE`).

~~~Caddyfile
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
~~~

~~~bash
docker run -d --name proxy --network front --network-alias db.example.test \
  -p 127.0.0.1:8443:8443 -e CAPSA_HELIX_API_KEY \
  -v "$PWD/Caddyfile:/etc/caddy/Caddyfile:ro" \
  -v "$PWD/tls.crt:/cert/tls.crt:ro" -v "$PWD/tls.key:/cert/tls.key:ro" caddy:2.10.2-alpine@sha256:4c6e91c6ed0e2fa03efd5b44747b625fec79bc9cd06ac5235a779726618e530d
docker network connect dbnet proxy
docker run -d --name helix --network dbnet --network-alias helix \
  --cap-drop ALL --security-opt no-new-privileges --ulimit nofile=65536:65536 \
  -e HELIX_TELEMETRY_LEVEL=off -e HELIX_DATA_DIR=/var/lib/helix \
  -v helix-data:/var/lib/helix ghcr.io/helixdb/helixdb:v0.0.21@sha256:fad31d89f5d5b9236cca1bd7ede69a0dc55212679d87b14968efc45a252d77d3
~~~

## Back up the stopped server and restore into a fresh volume

Capture after a clean shutdown. The archive streams from the volume into
`age`; a backup job needs only the recipient's public key.

~~~bash
capsa stats | jq -S . > before.json
docker stop --time 120 helix && docker rm helix
age-keygen -o recovery.key && recipient=$(age-keygen -y recovery.key)
docker run --rm --user 65532:65532 -v helix-data:/data:ro busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec \
  tar -C /data -cf - . | age -r "$recipient" -o graph.tar.age
~~~

To restore, a volume takes the image's ownership (a container that is never
started), the archive is unpacked into it, and a server started on it answers
the same `capsa stats`.

~~~bash
docker create --name init -v helix-restored:/var/lib/helix ghcr.io/helixdb/helixdb:v0.0.21@sha256:fad31d89f5d5b9236cca1bd7ede69a0dc55212679d87b14968efc45a252d77d3 && docker rm init
age -d -i recovery.key graph.tar.age | docker run -i --rm --user 65532:65532 \
  -v helix-restored:/data busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec tar -C /data -xf -
~~~

## An S3 bucket with versioning and default encryption

Versioning and default encryption are on before the first write, and the
server's identity reaches that bucket alone. Across hosts the endpoint is
HTTPS with a trusted certificate; `AWS_ALLOW_HTTP=true` is for a private
Docker network only. The disk cache (`HELIX_DISK_CACHE_DIR`) gets a volume of
its own, on encrypted storage.

~~~bash
aws s3api create-bucket --bucket "$bucket"
aws s3api put-bucket-versioning --bucket "$bucket" --versioning-configuration Status=Enabled
aws s3api put-bucket-encryption --bucket "$bucket" --server-side-encryption-configuration \
  '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"}}]}'
~~~

The server takes `S3_BUCKET`, `S3_REGION`, `AWS_ACCESS_KEY_ID`,
`AWS_SECRET_ACCESS_KEY`, `AWS_ENDPOINT` and `HELIX_DISK_CACHE_DIR=/var/cache/helix`
in the place of `HELIX_DATA_DIR` above.

The upstream references were read on 2026-12-05:
[HelixDB local server](https://docs.helix-db.com/database/helix-db/start-here/local-development/local-server),
[Caddy header matcher](https://caddyserver.com/docs/caddyfile/matchers#header),
[SeaweedFS encryption](https://github.com/seaweedfs/seaweedfs/wiki/Server-Side-Encryption),
[S3 bucket encryption](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutBucketEncryption.html).
