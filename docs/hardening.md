# Protect an installation

For the person who runs capsa and for the agent that installs it. An installation is two
processes, capsa and one HelixDB server. This page says what they protect as they come, what
they do not protect, and what to add.

## What is protected as it comes

[docker-compose.yml](../docker-compose.yml) publishes every port on `127.0.0.1` alone.

| Port on the host | What listens | Who gets in |
| --- | --- | --- |
| `8116` (`CAPSA_HTTP_PORT`) | capsa: MCP, the two APIs, the console, the two probes | By route, the table below |
| `6969` (`CAPSA_HELIX_PORT`) | The HelixDB server | Whoever reaches it: the server has no authentication of its own |
| `8081` (`CAPSA_EMBEDDINGS_PORT`, the `local-embeddings` profile only) | The local embeddings model | Whoever reaches it: it takes no key |

On capsa's port, every route:

| Route | What it is | Who gets in |
| --- | --- | --- |
| `/mcp` | The MCP server over Streamable HTTP | A bearer token. It gets the tools its scopes allow of the configured groups (`CAPSA_TOOLS`); with `--bundles`, only those bundles. |
| `/api/v1` | The HTTP API for automations | A bearer token with the least scope that fits the route |
| `/api/admin` | The admin API | An `admin` token, or the session of the console's login: a loopback peer, from the console's own page |
| `/admin`, `/admin/`, `/` | The console and its files; `/` leads to it | A loopback peer under a loopback name in `Host`: 404 from any other |
| `/api/admin/login`, `/api/admin/logout`, `/api/admin/me` | The console's login, logout and session | A loopback peer under a loopback name in `Host`: 404 from any other |
| `/healthz` | `status: ok`, `service: capsa` and the running version | Whoever reaches the port |
| `/readyz` | `status: ready`, or 503 `database is not answering` | Whoever reaches the port |

The two probes say nothing of the content. `/healthz` names the release that runs.

A loopback peer is a request that comes from the host itself over loopback. Behind the port
the compose file publishes, a browser on the host is not one: its request comes from the Docker
bridge's address, and the console answers 404. [docker-compose.host.yml](../docker-compose.host.yml) beside the first file
puts capsa on the host's network, where the browser is a loopback peer. `capsa init --docker`
uses both files. The name in `Host` must be loopback's too (`localhost` or a loopback address): a proxy on the
loopback sends a loopback `Host`.

## What is not protected

- The HelixDB server has no authentication of its own. Whoever reaches its port reads all of it
  and writes to it: the knowledge, the users, the tokens' hashes and the two logs. Its port is
  the operator's to keep: loopback, or the proxy of [the next section](#the-servers-own-port).
- capsa serves HTTP and has no TLS of its own. A bearer token travels in a header as it is
  written. On loopback it stays inside the host. On any other network it is read wherever that
  network is watched, unless the network is a tunnel's or a proxy's.

## The server's own port

Loopback, or a TLS proxy that answers 401 without the bearer and strips it before forwarding.
Where the server is not on capsa's host, the proxy is the way:
`CAPSA_HELIX_API_KEY=<key> capsa init --helix https://db.example.test:8443`.

| What | How |
| --- | --- |
| The certificate | Issued for the server's DNS name; the CA certificate goes to the clients over a trusted channel, the keys stay in the server's secret store |
| The data volume | An encrypted filesystem |
| A backup | An archive of the stopped server, encrypted with `age` to a public key; the recovery key in a separate protected location |
| An object store behind the server | A private bucket with versioning and default encryption, the server's identity scoped to it; an HTTPS endpoint across hosts |
| Telemetry | The compose file sets `HELIX_TELEMETRY_LEVEL=off` |
| The engine's network | `db` holds the engine and capsa alone; the embeddings service has `tools`, which it shares with capsa. A service added to the compose file is given `tools` alone: it reaches capsa and every other service given `tools`, never the engine; given `db`, it reaches the engine as capsa does |

`capsa doctor` warns of an HTTP address that may be public — it reads the configured hostname,
with no DNS lookup — and a warning leaves a healthy server `ready`.

### A TLS proxy that checks the bearer

Caddy joins the client's network and the database's; nothing else does. The client carries
`CAPSA_HELIX_URL`, `CAPSA_HELIX_API_KEY` and the CA certificate (`SSL_CERT_FILE`).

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

## Three ways to reach `/mcp` from another machine

As the compose file comes, no other machine reaches `/mcp`. To let an agent's client in, take
one of these three; the server's own port stays where its section puts it.

### Not exposed: an SSH tunnel

~~~bash
ssh -N -L 8116:127.0.0.1:8116 user@host
~~~

The client's entry names `http://127.0.0.1:8116/mcp`, with its token. Nothing is published:
SSH carries each request to the host, and capsa sees it come from loopback. When the port is
taken on the other machine, forward another one and name it in the entry:
`-L 18116:127.0.0.1:8116` and `http://127.0.0.1:18116/mcp`.

The token is made on the host, for that client:
`capsa token create --name <client>-<user> --scopes read,write --client <client>`.

### A TLS proxy in front of capsa's port

Caddy ends TLS and passes `/mcp` alone: the token is inside the encrypted connection, and
every other route on the port is 404 at the proxy. The proxy is a loopback peer to capsa. Caddy passes the
browser's `Host` on, and the console answers a loopback name in `Host` alone, so capsa answers it 404 too: the
Caddyfile is what keeps the console out before capsa is asked.

~~~Caddyfile
{
  admin off
  persist_config off
  auto_https disable_redirects
}
https://capsa.example.test:8443 {
  tls /cert/tls.crt /cert/tls.key
  handle /mcp {
    reverse_proxy 127.0.0.1:8116
  }
  handle {
    respond 404
  }
}
~~~

~~~bash
docker run -d --name capsa-proxy --network host \
  -v "$PWD/Caddyfile:/etc/caddy/Caddyfile:ro" \
  -v "$PWD/tls.crt:/cert/tls.crt:ro" -v "$PWD/tls.key:/cert/tls.key:ro" \
  caddy:2.10.2-alpine@sha256:4c6e91c6ed0e2fa03efd5b44747b625fec79bc9cd06ac5235a779726618e530d
~~~

The certificate is issued for the DNS name. Its CA goes to the client's machine; the keys stay
on the host. The client's entry names `https://capsa.example.test:8443/mcp`. The host's firewall
lets in the machines that need it. An automation gets `/api/v1` the same way: one more `handle`,
for `/api/v1/*`, with the same `reverse_proxy`.

### A private network

- WireGuard ([wireguard.com](https://www.wireguard.com/), read on 2026-12-09): each machine
  gets a key pair and an address on a network that encrypts the traffic between them. The
  client's entry names the host's address on that network.
- Tailscale ([tailscale.com](https://tailscale.com/), read on 2026-12-09): a WireGuard network
  built on identities: a machine signs in and reaches the others of its network, wherever each
  of them runs.

The token is still HTTP inside such a network: it is as safe as the network's own encryption.
A cloud's private subnet alone has none, so the proxy above goes on it there. The compose file
publishes capsa's port on `127.0.0.1` alone; to publish it on the network's address, an
override file resets `ports`, as [docker-compose.host.yml](../docker-compose.host.yml) does.

## The checklist at the install

Five lines, run once at the end of an install. [The setup skill](../skills/capsa-setup/SKILL.md)
has the same five.

| Run | Right when | When it is not |
| --- | --- | --- |
| `docker compose ps`, then `ss -ltn \| grep -E ':(8116\|6969) '` | `127.0.0.1:8116->8116/tcp` and `127.0.0.1:6969->8080/tcp`; on `ss`, `127.0.0.1:8116` and `127.0.0.1:6969` as the local addresses | A local address of `0.0.0.0` or `[::]` is a port every machine reaches. The server: stop it and bind it to loopback (`HELIX_HTTP_ADDR=127.0.0.1:6969`), or put the proxy that checks the bearer in front. capsa: loopback, or the TLS proxy. |
| `capsa token create --name <client>-<user> --scopes read,write --client <client> --apply` | A `read,write` token for the client, with `--bundles <slug>` for one knowledge base; the `admin` token for administration alone | A token with more than it needs: `capsa token revoke --name <name>`, then create it again with the least scopes. |
| `capsa user list` | The console's login is there | `capsa user add --login NAME`; `--password-stdin` where there is no terminal. |
| `capsa doctor`: its `storage` row | No `warn`: the server keeps its data on a volume | The server keeps everything in memory and loses it at its stop: give it `HELIX_DATA_DIR` and [back it up](#back-up-the-stopped-server-and-restore-into-a-fresh-volume). |
| `capsa doctor` | `"ready": true`, and no `warn` row | Read the row's `fix`; [docs/troubleshooting.md](troubleshooting.md) has the rest. |

## The data on an encrypted directory

`capsa init --docker --data-dir /srv/capsa-data` puts the server's volume on a directory that
must exist and be yours; the summary says whether its disk is encrypted: `yes`, `no` or
`unknown`.

- A disk the provider encrypts: any directory of yours on it.
- LUKS: `sudo cryptsetup open /dev/sdX capsa && sudo mount /dev/mapper/capsa /srv`, and the directory under `/srv`.
- gocryptfs: a directory under the mount gocryptfs opens.

An encrypted disk protects the data when the drive is taken. It hides nothing from the host's
root or from the server's own process, which read it in the clear.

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
[S3 bucket encryption](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutBucketEncryption.html),
and on 2026-12-09: the [Caddy path matcher](https://caddyserver.com/docs/caddyfile/matchers#path),
Caddy's image with its tag and its digest on Docker Hub, and the two pages above name their day.
