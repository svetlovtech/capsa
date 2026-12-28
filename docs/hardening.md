# Protect an installation

For the person who runs capsa and for the agent that installs it. An installation is capsa
and one PostgreSQL 17 server: the compose file starts one, and an existing instance is
prepared by `capsa init`. This page says what they protect as they come, what they do not
protect, and what to add.

## What is protected as it comes

[docker-compose.yml](../docker-compose.yml) publishes every port on `127.0.0.1` alone.

The server's image runs it as distroless `nonroot`. The all-in-one image (`ghcr.io/svetlovtech/capsa-standalone`)
runs the server as an unprivileged user of the image's own — no password, no login shell — and PostgreSQL as
`postgres`, by its image's own entrypoint; the entrypoint alone runs as root, to start the two.

A `.env` in the working directory is read only where the running user owns it and nobody else may write it:
one that is not — another user's, one another may write, or a link — is left unread, the environment and the
home's file stand, and one line on stderr says so. The owner and the write bits are asked on Unix builds; a
build for another system reads a regular file that is no link without them, and the operator keeps the
directory to themselves there. Where the working directory is the home's own (`~/.config/capsa`), its `.env`
is the home's file: one that passes the checks is read as the working directory's, over the environment; one
the checks refuse is read as the home's, under the environment, without the notice.

| Port on the host | What listens | Who gets in |
| --- | --- | --- |
| `8116` (`CAPSA_HTTP_PORT`) | capsa: MCP, the two APIs, the console, the two probes | By route, the table below |
| The database's port | PostgreSQL | What `pg_hba.conf` answers: a password, or `trust` on a host whose local users are trusted already |
| `8081` (`CAPSA_EMBEDDINGS_PORT`, the `local-embeddings` profile only) | The local embeddings model | Whoever reaches it: it takes no key |

On capsa's port, every route:

| Route | What it is | Who gets in |
| --- | --- | --- |
| `/mcp` | The MCP server over Streamable HTTP | A bearer token. It gets the tools its scopes allow of the configured groups (`CAPSA_TOOLS`); with `--bundles`, only those bundles. |
| `/api/v1` | The HTTP API for automations | A bearer token with the least scope that fits the route |
| `/api/admin` | The admin API | An `admin` token, or the session of the console's login: a loopback peer, from the console's own page |
| `/admin`, `/admin/`, `/` | The console and its files; `/` leads to it | A loopback peer under a loopback name in `Host`: 404 from any other |
| `/api/admin/login`, `/api/admin/logout`, `/api/admin/me` | The console's login, logout and session | A loopback peer under a loopback name in `Host`: 404 from any other |
| `/metrics` | The counts of the process, as Prometheus reads them | A loopback peer under a loopback name in `Host`: 404 from any other |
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

- Whoever reaches PostgreSQL with the role's connection string reads every concept, the
  users, the tokens' hashes and the two logs, and writes as the role may. The protection is
  the port's: loopback, the password in `pg_hba.conf`, and the operator's hand on the
  connection string.
- capsa serves HTTP and has no TLS of its own. A bearer token travels in a header as it is
  written. On loopback it stays inside the host. On any other network it is read wherever that
  network is watched, unless the network is a tunnel's or a proxy's.

## The database's port

The compose file publishes it on loopback alone. What the port answers is `pg_hba.conf`'s:
`scram-sha-256` asks the role's password, and `trust` answers whoever reaches the port, with
no password — a line for a host whose local users are trusted already. The file is read at
the server's start and at its reload (`pg_ctl reload` or `pg_reload_conf()`), and its first
matching line is the one applied (PostgreSQL 17 docs, read on 2026-12-10).

capsa's role is the one `capsa init` makes: `LOGIN` and `CREATEDB` and nothing
more (`NOSUPERUSER CREATEDB NOCREATEROLE NOREPLICATION`), a generated
password, the owner of its database, of every base's database it makes and of what it
created in its schema. `CREATEDB` is what a base in a database of its own needs
(`CAPSA_DATABASE_PER_BASE`, on by default), and it opens no way into a database of
another's: on the image the repository pins (PostgreSQL 17.12, measured on 2026-12-13)
the role may neither copy, alter nor drop a database it does not own, and connected to
one it reads no table and creates nothing in it. `CREATE EXTENSION`
is not among its rights: neither extension is a trusted one
([docs/postgresql.md](postgresql.md) §1), and an untrusted extension is a superuser's to
create — done once, by an administrator (read on 2026-12-10). The superuser's address serves
that one preparation and is kept nowhere.

Where the database is on another host, the connection string in `CAPSA_DATABASE_URL` carries
`sslmode=verify-full`, or `verify-ca` over a private CA: `require` encrypts the connection
but does not name the server, so a wrong server answers it too (read on 2026-12-10).
`capsa doctor`'s `transport` row reads it the same way: `verify-full` or `verify-ca` is TLS,
and a public address without one is a `warn` — a warning leaves a healthy server `ready`.

## What a proxy on loopback is trusted with

The console, its files and the login answer a loopback peer under a loopback name in `Host`.
An operator's proxy on the loopback is such a peer: it is trusted with the console and the
login and with `/metrics`, and every browser behind it is one peer to capsa — one client of the console, and
one caller to the login's throttle unless `CAPSA_TRUSTED_PROXIES` names the proxy
([below](#the-throttle-behind-a-proxy)). That is the owner's decision, kept as it is. A proxy that is not
to carry the console forwards `/mcp` alone and answers 404 on the rest, as the Caddyfile
[below](#a-tls-proxy-in-front-of-capsas-port) keeps it.

### The throttle behind a proxy

Unset, `CAPSA_TRUSTED_PROXIES` leaves every browser behind a proxy one caller to the login's throttle: after
four failed logins of any of them inside a minute, every attempt of any of them is 429 for the rest of the
minute — and one audit row a window: the first refusal of a key's window writes the row of the reason
`throttled`, and the attempts after it write none until the minute ends, so a caller that keeps trying adds no
row an attempt. Set, it is a comma-separated list of
IP addresses and CIDR ranges — the peers whose `X-Forwarded-For` names the browser:

~~~env
CAPSA_TRUSTED_PROXIES=127.0.0.1
~~~

The header is read for a peer in the list alone, from the right, past every address that is itself trusted: the
first outside the list is the browser, and nothing to the left of it is read. A header that is absent, malformed
or names trusted addresses alone leaves the proxy as the key, as with no list. A hostname is refused at the
start: it would be resolved at every request.

**Name the proxy's address alone, never a network a browser can reach capsa from.** A request from an address
in the list chooses the key it is counted by. The proxy must send the address it saw itself: one that passes a
browser's own header on unchanged lets the browser choose the key too.

The setting moves the throttle's key alone. The console, its files, the login and `/metrics` still answer the
TCP peer under the loopback rule, `/mcp` reads no header of the kind, and the bearer changes nothing.

What the three send by default, read in their documents on 2026-12-12:

- **nginx** sets no `X-Forwarded-For` of its own and passes the request's other headers on: add
  `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`, which sends the request's header with the
  address nginx saw appended ([the module's document](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_set_header)).
- **Caddy** sets `X-Forwarded-For` by default and ignores what the browser sent, unless `trusted_proxies` names
  the peer the request came from ([its document](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)).
- **Traefik** appends the client's address to `X-Forwarded-For` by default and takes the header's earlier
  value from a peer in an entry point's `forwardedHeaders.trustedIPs` alone
  ([its document](https://docs.traefik.io/reference/install-configuration/entrypoints/)).

### Scraping

`GET /metrics` answers the counts of the process as Prometheus reads them: requests and their
latencies by the pattern of the route, the calls of the tools, the searches and their fallbacks,
the asks for vectors, the chunks that wait for one, the leases released, the audit rows written,
the goroutines, the memory and the CPU. It asks for no bearer and reads no cookie: the peer and
the name in `Host` are the whole rule, as for the console and the login — a proxy in front of
capsa never shows it unless it is told to forward it. Scrape it on the host, or through a proxy
that keeps it to its operator: never opened wide. The body is written by capsa itself, with no
client library, and stands under a megabyte whatever the counts.

A label's value is one of a fixed set written in the code — a route's pattern, a tool's name, a
search's mode, the class of a reason. Never a slug, a login, a token, a query or a concept's
text: a value no label declares is refused, and the refusal is counted (`capsa_metrics_undeclared_total`).
The two gauges of the chunks are one count over the chunks each, read at every scrape: their
cost grows with the corpus's chunks, so a scrape's interval is the operator's to keep reasonable.

## Three ways to reach `/mcp` from another machine

As the compose file comes, no other machine reaches `/mcp`. To let an agent's client in, take
one of these three; the database's port stays where its section puts it.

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

## The first start's three things

A server capsa did not start needs three things once. `capsa init --database <the
superuser's address, given once>` does what SQL can and names the rest:

1. The two packages' files in the server: `postgresql-17-pgvector` and
   `postgresql-17-pg-textsearch`, of PostgreSQL's own repository; a managed instance takes
   the provider's way.
2. `pg_textsearch` in `shared_preload_libraries`: capsa writes the line for the server's next
   start, says when it must be started again, and stops; the same command run again finishes.
3. `CREATE EXTENSION` for `vector` and `pg_textsearch` in the database: a superuser's, done
   by the preparation.

The superuser's address is kept nowhere: no file, no log, no error and no summary carries it.
The env file takes the role's connection string.

The image's server preloads two more of PostgreSQL's own, `pg_stat_statements` and
`auto_explain`, which show where the time goes; `capsa init` writes neither.
`pg_stat_statements` is on; `auto_explain` is loaded and off. An administrator who adds
`auto_explain` to a server of their own adds `auto_explain.log_parameter_max_length = 0`
with it, always: the module's default writes every parameter of a statement into the
server's log, and a parameter of capsa's statements is content. A plan that auto_explain
logs carries the values of a custom plan, so it is turned on for a time, by an
administrator, and off again ([docs/postgresql.md](postgresql.md) §1).

## The checklist at the install

Five lines, run once at the end of an install. [The setup skill](../skills/capsa-setup/SKILL.md)
has the same five.

| Run | Right when | When it is not |
| --- | --- | --- |
| `docker compose ps`, then `ss -ltn \| grep '127.0.0.1'` | Every published address is `127.0.0.1`: capsa's, the database's, and under the profile the embeddings' | A local address of `0.0.0.0` or `[::]` is a port every machine reaches: stop it and bind it to loopback, or put the TLS proxy in front. |
| `capsa token create --name <client>-<user> --scopes read,write --client <client> --apply` | A `read,write` token for the client, with `--bundles <slug>` for one base; the `admin` token for administration alone | A token with more than it needs: `capsa token revoke --name <name>`, then create it again with the least scopes. |
| `capsa user list` | The console's login is there | `capsa user add --login NAME`; `--password-stdin` where there is no terminal. |
| `capsa doctor`: its `storage` row | No `warn`: the database's storage answers `fsync` | `fsync` off: the server may lose acknowledged writes at a crash or a power cut. The row names the setting; a server of the operator's own is the operator's to set. |
| `capsa doctor` | `"ready": true`, and no `warn` row | Read the row's `fix`; [docs/troubleshooting.md](troubleshooting.md) has the rest. |

## The file store's bucket

A bundle's assets are bytes in a file store ([docs/files.md](files.md) §2): a
directory on the host, whose protection is the volume's and the permissions',
or one bucket on S3, whose protection is the bucket's policy. The hash in a
key proves the bytes, never who may read them.

- **The policy** gives the bucket to capsa's two credentials alone, for the
  three calls it makes — read, write and delete under the keys — and to
  nobody else: no anonymous access, no public read, no other account. On a
  stand-in of the S3 API the same rule is its own to write. One permission
  more stands on the bucket itself, `s3:ListBucket`: without it the service
  answers the `HEAD` of a missing object with 403 and not 404, and the
  store — which takes a 403 for the refusal it is — ends a new hash's write
  there.
- **The credentials' home** is the env file `capsa init` writes, `0600`, as
  every setting's: `CAPSA_S3_ACCESS_KEY_ID` and `CAPSA_S3_SECRET_ACCESS_KEY`
  beside `CAPSA_S3_BUCKET`. capsa masks both wherever it quotes a setting,
  asks no chain of the SDK's — no profile, no role, no metadata service — and
  carries neither into a log line, an error or an answer. An endpoint
  (`CAPSA_S3_ENDPOINT`) carries no user info: capsa refuses it at the load.
- **A backup** of the bucket is the operator's, with the database's: a row of
  the assets without its object answers 404 at the read door, and nothing in
  capsa notices it before that.

## The database's volume on an encrypted directory

The volume the compose file keeps the database on, or a data directory of an installation of
one's own, can live on a directory that must exist and be yours; the disk under it decides
whether the data is encrypted at rest.

- A disk the provider encrypts: any directory of yours on it.
- LUKS: `sudo cryptsetup open /dev/sdX capsa && sudo mount /dev/mapper/capsa /srv`, and the directory under `/srv`.
- gocryptfs: a directory under the mount gocryptfs opens.

An encrypted disk protects the data when the drive is taken. It hides nothing from the host's
root or from the server's own process.

## Back up the database and restore it

`capsa backup` and `capsa restore` are the binary's own: they read and write the databases
through capsa's own connection, so they run wherever capsa runs — a laptop, a container — and
need no other tool. One file holds every database the configuration names — the database
`CAPSA_DATABASE_URL` names and each one `CAPSA_DATABASES` names — and every base's database the
registry names: a base in a database of its own is backed up with the home, whatever
`CAPSA_DATABASE_PER_BASE` says at the backup. What it holds is everything
the databases hold — the concepts, their chunks with the vectors, the users, the tokens' hashes
and the two logs — so it is as sensitive as the database itself. The file is written with mode
`0600`: whoever can read it reads the store. Keep it as the database's own disk is kept. On
Windows a mode is the read-only attribute alone: there the archive is protected by the access
list of the folder it is written to, and by nothing else — name with `--out` a folder that the
account of capsa alone may read.

~~~bash
capsa backup --out capsa.bak
~~~

Each database is read in one snapshot while capsa serves: nothing stops, nothing blocks, and
the backup writes nothing to the store. A database a restore could not replay is refused by
name, the migration or the table, and nothing is written: a ledger that holds a migration this
capsa does not carry or whose file changed, or a table no migration of the ledger makes. The
command prints the manifest — the capsa that made
the archive, the count of every table and the digest of the data. Without `--out` the file is
`capsa-<UTC stamp>.bak` in the working directory; a file that stands is refused unless `--yes`
replaces it. The answer's `sha256` field is the digest of the archive file over its bytes as written: take it
from the machine that made the archive, keep it apart from the file, encrypt the file with the operator's tool,
and name it at `capsa restore --sha256`, which refuses a file whose bytes differ before anything is read.

To restore, point the configuration at empty databases with the two extensions installed —
`vector` and `pg_textsearch`, which `capsa doctor` checks — and name the file:

~~~bash
capsa restore capsa.bak
~~~

A database that holds a table is refused with nothing written. The schema is made as the
backup's ledger had it, the data is loaded in one transaction per database, and the rows of
every table are counted against the manifest before anything is committed. A file a byte of
which changed, or one cut short, is refused. A backup of an older capsa loads as it stood and
the next start brings its schema to today's; one of a newer capsa is refused, naming the two
versions. A restore writes one row of its own to the audit log, and nothing else.

The registry decides what stands outside the configuration: the bases the home's own snapshot
names in databases of their own, each read after the databases the configuration names. A
restore brings each back where the archive had it — on the home's server, under its name. One
that stands must be empty with the two extensions, as the home must. One the server lacks is
made before anything is loaded, from the template `capsa_template` — stood first as a start
stands it when it is missing — by a role with `CREATEDB`, the right `capsa init` gives the role it
makes; a role made before it is left as it stands until an administrator grants it. One that may
not is refused with what an administrator runs, and nothing is written. An archive that holds a base's database is
refused where `CAPSA_DATABASE_PER_BASE` is `off`, naming the database.

Each database is made whole on its own: its count and its commit are its own, and the databases
are loaded one after the other, as the manifest names them. When the second of two fails, the
first stands restored and the error names both. A retry is refused there, for it is no longer
empty. To try again: drop each database the error names as restored and make it empty with the
two extensions, then run the command once more — it loads every database of the archive anew,
and nothing is merged into a database that stands. A base's database the error names is dropped
as the home's is; the next run makes it from the template again.

`pg_dump` is the engine's own way, and stays beside the two commands. It makes a consistent
dump while capsa serves: nothing stops, nothing blocks, nothing is lost (read on 2026-12-10).
What a dump carries is the whole store where no file store is set — the concepts, the
users, the tokens' hashes, the two logs and the reviewed set's cases — as sensitive as the database itself. Where a file store is set (`CAPSA_FILES_DIR`, `CAPSA_S3_BUCKET`), the bytes of the assets and of the Document sources stand outside the database, and `capsa backup` — not a dump alone — carries them. The plain
format is SQL text; the custom and directory formats are compressed, and compression is not
encryption. A dump is kept encrypted, like the database's own disk.

~~~bash
capsa stats | jq -S . > before.json
pg_dump --format=custom --file=capsa.dump "$CAPSA_DATABASE_URL"
age-keygen -o recovery.key && recipient=$(age-keygen -y recovery.key)
age -r "$recipient" -o capsa.dump.age capsa.dump
rm -- capsa.dump
~~~

To restore, a fresh installation takes the dump: `capsa init` makes the role, the database
and the schema, then the archive is decrypted over it, and a server started on it answers
the same `capsa stats`. The dump is one database; the role and its password are the
preparation's, or a cluster's move carries them with `pg_dumpall --globals-only`.

~~~bash
age -d -i recovery.key capsa.dump.age > capsa.dump
capsa init --database <the superuser's address, given once>
pg_restore --clean --dbname="$CAPSA_DATABASE_URL" capsa.dump
rm -- capsa.dump
~~~

The upstream references were read on 2026-12-10:
[pg_hba.conf](https://www.postgresql.org/docs/17/auth-pg-hba-conf.html),
[libpq's SSL modes](https://www.postgresql.org/docs/17/libpq-ssl.html),
[CREATE EXTENSION](https://www.postgresql.org/docs/17/sql-createextension.html),
[pg_dump](https://www.postgresql.org/docs/17/app-pgdump.html);
and on 2026-12-09: the [Caddy path matcher](https://caddyserver.com/docs/caddyfile/matchers#path),
Caddy's image with its tag and its digest on Docker Hub, and the two private networks above
name their day.
