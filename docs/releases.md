# Releases and distribution

For the maintainer. What a user installs is the README's [Get it](../README.md#get-it).

## What a release contains

A release starts with a tag `vX.Y.Z` on `main`; `.github/workflows/release.yml` then runs its jobs:

| Job | Produces | Where |
| --- | --- | --- |
| GoReleaser | six archives (`capsa_X.Y.Z_{linux,darwin,windows}_{amd64,arm64}`; `.zip` on Windows), each holding `capsa`, `LICENSE`, `README.md`, `THIRD-PARTY.md` and the reproduced `NOTICE` files; `checksums.txt`; an SBOM an archive; six Linux packages (`capsa_X.Y.Z_linux_{amd64,arm64}.{deb,rpm,apk}`: the binary in `/usr/bin`, the docs under `/usr/share/doc/capsa`); the release notes | the GitHub Release; the Scoop manifest (`capsa.json`) and the Homebrew cask (`Casks/capsa.rb`) are committed back to `main` with `[skip ci]` |
| Image | `ghcr.io/svetlovtech/capsa-server:X.Y.Z`, `:X.Y`, `:X`, `:latest`, `:sha-<commit>` — linux/amd64 and linux/arm64, with provenance, an SBOM, `THIRD-PARTY.md` under `/usr/share/doc/capsa` and the label `io.modelcontextprotocol.server.name=io.github.svetlovtech/capsa` | GHCR; a push to `main` publishes the same image as `:edge` |
| All-in-one image | `ghcr.io/svetlovtech/capsa-standalone:X.Y.Z`, `:X.Y`, `:X`, `:latest`, `:sha-<commit>` — the database and the server in one container, linux/amd64 and linux/arm64 | GHCR; the same tag runs the all-in-one image's own workflow, whose legs are built once ([below](#the-all-in-one-image)) |
| MCP Registry | `server.json` at the repository root, stamped with the version and the image tag | registry.modelcontextprotocol.io, namespace `io.github.svetlovtech`, the workflow's OIDC token (no stored secret) |

`THIRD-PARTY.md` is generated for the tree it is built from
([`scripts/thirdparty.sh`](../scripts/thirdparty.sh) `--notices`), which fails
on a licence it does not know or a `NOTICE` file left unreproduced
([`docs/licenses/`](licenses/README.md)).

A pre-release tag (`v1.2.3-rc1`) builds the archives, the packages, the
SBOMs, `checksums.txt` and the image tags `X.Y.Z-rc1` and `sha-<commit>` —
the all-in-one image takes the same rule under its name; the Scoop manifest,
the cask, `:latest` and the registry entry are skipped.

## The database's image

`.github/workflows/db-image.yml` is a workflow of its own, not a job of the
release: it builds `ghcr.io/svetlovtech/capsa-pg` — PostgreSQL 17 with
pgvector and pg_textsearch for linux/amd64 and linux/arm64,
[docs/postgresql.md](postgresql.md) §1 — and
pushes two tags, `sha-<commit>` and `17`, when `Dockerfile.db`, its ignore
file, the NOTICE or the workflow changes on `main`, and by hand. On a pull
request it builds and pushes nothing. The compose file pins the digest; a
release does not move it.

## The all-in-one image

`.github/workflows/standalone-image.yml` builds
`ghcr.io/svetlovtech/capsa-standalone` — the database's image by its digest
and the server's binary in one container ([docs/postgresql.md](postgresql.md)
§1), the server running as an unprivileged user of the image's own and
PostgreSQL as `postgres` by its image's own entrypoint — for linux/amd64 and
linux/arm64, each on the processor it runs on, and proves each leg on its own
runner. Its legs are written once, in that
file.

- **A release publishes its tags.** A `vX.Y.Z` tag runs this workflow beside
  the Release workflow — no job of it: the legs are written once, here — and
  the tags job puts the server's image's tags under this name: `X.Y.Z`,
  `X.Y`, `X`, `latest` and `sha-<commit>`. The same action reads the same
  tag with the same patterns, so a pre-release gets its version alone and
  never `latest`; the binary in the image prints the release's version. Each
  leg pushes its platform by digest, and one command puts every tag on the
  one image once both stand.
- **`main` keeps `sha-<commit>` and `17`**, when the image's own files change
  there or the server does, and by hand. A release does not move them.
- **A pull request** builds each leg, proves it and pushes nothing.

The all-in-one image is not in the registry job's `needs`: an entry of the
server's is not held back by it. A release publishes `latest` under this
name — `v0.6.0` was the first that did — and the install commands here and
in the README name `latest`.

## The two names, and the two they had first

The server's image is `ghcr.io/svetlovtech/capsa-server` and the database's
is `ghcr.io/svetlovtech/capsa-pg`. Each had a name before —
`ghcr.io/svetlovtech/capsa` and `ghcr.io/svetlovtech/capsa-db` — and that name
stays its **alias**: the release workflow puts every tag of the server's image
on both names, and the database's workflow joins the same two digests under
the same two tags for both. An alias is the same image under another name,
never a build of its own, and the workflows alone publish it — on a pull
request nothing is pushed.

The aliases stay until a release says they are gone. The documents, the tests
and CI name the new names alone, and `docker-compose.yml` and
`scripts/smoke.sh` pin the database's digest under `capsa-pg`.

## The two ways to install

A user installs capsa one of two ways, and the way decides whether the
database's image is theirs to have. The all-in-one image
([above](#the-all-in-one-image)) is the shortest road — one container, for a
laptop, a demonstration and a branch's tests — and what it holds is
[docs/postgresql.md](postgresql.md) §1.

- The compose file: `docker compose up -d` starts the database and capsa
  together, both images the repository publishes, the database's pinned by
  its digest. One command, and one thing to give it: the file reads the database's password, `CAPSA_DATABASE_PASSWORD`, from the environment or the `.env` beside it, and refuses to start without it (`capsa init --docker` makes one and writes it there).
- A binary (an archive, a package, `go install`) against a PostgreSQL 17
  server that stands already: the two extensions' packages and the preload
  line are the server administrator's ([docs/postgresql.md](postgresql.md)
  §1), `capsa init` prepares the database and names what is missing, and
  `CAPSA_DATABASE_URL` takes the role's connection string.

## What each system gets

| System | Command | Notes |
| --- | --- | --- |
| Linux, macOS (script) | `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh \| sh` | Detects the OS and the architecture and verifies the archive. `--version vX.Y.Z`, `--prefix DIR`, `--dry-run`; exit 0 / 1 / 2. |
| Debian, Ubuntu | `sudo apt install ./capsa_X.Y.Z_linux_amd64.deb` | `/usr/bin/capsa`; the README and `THIRD-PARTY.md` under `/usr/share/doc/capsa` |
| RHEL, Fedora | `sudo dnf install ./capsa_X.Y.Z_linux_amd64.rpm` | same layout |
| Alpine | `sudo apk add --allow-untrusted ./capsa_X.Y.Z_linux_amd64.apk` | the package is not signed with an Alpine key |
| Windows | `scoop bucket add capsa https://github.com/svetlovtech/capsa` then `scoop install capsa/capsa` | Scoop reads `capsa.json` from this repository; amd64 and arm64; the `.zip` from the release works without Scoop |
| macOS | `brew install --cask https://raw.githubusercontent.com/svetlovtech/capsa/main/Casks/capsa.rb` | a cask installed from a URL is not upgraded by `brew upgrade`: re-run the command; the binary is not signed with an Apple Developer ID, and the cask clears the quarantine flag |
| Anywhere with Docker | `docker run … ghcr.io/svetlovtech/capsa-server:X.Y.Z` | `docker compose up` of the compose file alone is the first setup, with `CAPSA_DATABASE_PASSWORD` in the environment or the `.env` beside it: the file refuses to start without it |
| Anywhere with Docker, all in one | `docker run -d --name capsa -p 127.0.0.1:8116:8116 -e POSTGRES_PASSWORD=<a password> -e CAPSA_ADMIN_PASSWORD=<a password> -v capsa-data:/var/lib/postgresql/data --stop-timeout 60 ghcr.io/svetlovtech/capsa-standalone:latest` | The database and capsa in one container, the cluster on the volume; the two passwords are the operator's. The console answers on the host's network alone (`--network host`; `PGPORT` when the host has a PostgreSQL on `5432`) |
| From source | `go install github.com/svetlovtech/capsa/cmd/capsa@X.Y.Z` | Go 1.27 |

## Not built, and what it takes

| Channel | What it takes |
| --- | --- |
| A Homebrew tap | a public repository `svetlovtech/homebrew-capsa` and a token with the right to write to it (the secret `HOMEBREW_TAP_TOKEN`), both named in `.goreleaser.yml`; the workflow's default `GITHUB_TOKEN` reaches this repository only |
| winget | a pull request to `microsoft/winget-pkgs` after each release — by hand, or from a fork with a personal access token |
| Signed archives and packages | a signing key for GoReleaser's `cosign` or `goreleaser` pipe; a PGP key for the Debian and RPM packages. A user verifies `checksums.txt` and the SBOMs |
| macOS notarization | an Apple Developer ID ($99/year) |

## Cutting a release

~~~bash
# 1. everything on main is green (CI), the working tree is clean
# 2. the release's pull request, CI green on it: the changelog ([Unreleased]
#    under a new [X.Y.Z] - YYYY-MM-DD heading), the notes (release.header of
#    .goreleaser.yml), the version of server.json and the compose file's
#    default tag
# 3. the tag, annotated, pushed
git tag -a vX.Y.Z -m "capsa X.Y.Z — one line about what is in it"
git push origin main vX.Y.Z
# 4. watch: GoReleaser, the image, the registry — then the all-in-one image's
#    run on the same tag: its two legs and its tags
gh run watch --workflow Release
gh run watch --workflow "All-in-one image"
# 5. verify like a user: the script, a package, the two images, the registry entry
curl "https://registry.modelcontextprotocol.io/v0.1/servers/io.github.svetlovtech%2Fcapsa/versions/X.Y.Z"
go install github.com/svetlovtech/capsa/cmd/capsa@X.Y.Z && capsa version
docker pull ghcr.io/svetlovtech/capsa-standalone:X.Y.Z
~~~

The registry path has the server's slash as `%2F`, as the registry's
OpenAPI document lists it (read on 2026-12-07).

The release notes are `release.header` and `release.footer` of
`.goreleaser.yml`; its `changelog` is disabled. `goreleaser release --snapshot
--clean --skip=publish` builds everything into `dist/` and publishes nothing.

## The registry entry

`server.json` is the one hand-written file in the chain. The workflow stamps
the version into the entry's `version` and into the tag of the package's
`identifier`, never into a package `version`: an OCI package carries its
version in the identifier alone, the registry refuses the field, and neither
the schema nor `mcp-publisher validate` catches it. `scripts/server-json.py`
refuses the field on every CI run (the `registry-entry` job); the stamp
removes it. The entry describes the bridge (`capsa mcp`,
[`docs/mcp.md`](mcp.md) §7); the image's entry is `serve`.

A release whose registry job failed is published by a dispatch once its cause
is on `main`: the registry job alone runs, from `main`, and refuses unless
`main`'s `server.json` names the tag's version:

~~~bash
gh workflow run release.yml --ref main -f tag=v0.2.0
~~~

Before anything is stamped, the registry job reads the image of that version
under the name, as a client logged in to nothing. When the registry has none
— a release whose image was pushed under the alias alone — the job stops with
the copy to make, a command a tag; a package that is not public stops it the
same way. The copy leaves the alias in place:

~~~bash
docker buildx imagetools create -t ghcr.io/svetlovtech/capsa-server:<tag> ghcr.io/svetlovtech/capsa:<tag>
~~~
