# Releases and distribution

How a capsa release is cut and what each system gets. The user-facing summary is the README's [Get it](../README.md#get-it); this page is for the maintainer and for anyone who wants to add a distribution channel.

```mermaid
flowchart LR
  tag["a tag vX.Y.Z on main"] --> gr["GoReleaser<br/>six archives, checksums.txt, an SBOM each,<br/>six Linux packages, the release notes"]
  gr --> rel[("the GitHub Release<br/>+ capsa.json and Casks/capsa.rb<br/>committed back to main")]
  tag --> img["the image job<br/>linux/amd64 and arm64,<br/>provenance, SBOM, THIRD-PARTY.md"]
  img --> ghcr[("ghcr.io/svetlovtech/capsa<br/>X.Y.Z, X.Y, X, latest")]
  tag --> reg["the registry job<br/>server.json, stamped with the version"]
  img --> reg
  reg --> mcp[("the MCP Registry<br/>io.github.svetlovtech/capsa")]
  main["a push to main"] --> edge["the image job again"] --> ghcr2[("the same image, tag edge")]
  main -.->|"a dispatch with the tag: the registry job alone"| reg
```

## What a release contains

A release starts with a tag `vX.Y.Z` on `main`. `.github/workflows/release.yml` then runs its jobs:

| Job | Produces | Where |
| --- | --- | --- |
| GoReleaser | six archives (`capsa_X.Y.Z_{linux,darwin,windows}_{amd64,arm64}`, `.tar.gz` and `.zip` on Windows), each holding `capsa`, `LICENSE`, `README.md`, `THIRD-PARTY.md` and the reproduced `NOTICE` files; `checksums.txt`; an SBOM per archive; six Linux packages (`capsa_X.Y.Z_linux_{amd64,arm64}.{deb,rpm,apk}`, the binary in `/usr/bin` and the docs under `/usr/share/doc/capsa`); the release notes | the GitHub Release; the Scoop manifest (`capsa.json`) and the Homebrew cask (`Casks/capsa.rb`) are committed back into this repository on `main` with `[skip ci]` |
| Image | `ghcr.io/svetlovtech/capsa:X.Y.Z`, `:X.Y`, `:X`, `:latest`, `:sha-<commit>` — linux/amd64 and linux/arm64, with provenance, an SBOM, `THIRD-PARTY.md` under `/usr/share/doc/capsa`, and the label `io.modelcontextprotocol.server.name=io.github.svetlovtech/capsa` | GHCR |
| MCP Registry | `server.json` at the repository root, stamped with the version and the image tag | registry.modelcontextprotocol.io, namespace `io.github.svetlovtech`, authenticated with the workflow's OIDC token (no stored secret) |

`THIRD-PARTY.md` is generated for the tree it is built from ([`scripts/thirdparty.sh`](../scripts/thirdparty.sh) `--notices`): the licence of every module the binary bundles and every `NOTICE` file in full. The same script exits non-zero on a licence it does not know or a `NOTICE` file left unreproduced, so a release cannot ship one unnoticed ([`docs/licenses/`](licenses/README.md)).

**What 0.3.6 ships, on 2026-12-08:** every row of the table above — the same assets as 0.3.5: the six archives with `checksums.txt` and an SBOM an archive, the six Linux packages, `capsa.json` and `Casks/capsa.rb` written back to `main`, the image `:0.3.6`, `:0.3`, `:latest`, the registry entry. No migration from 0.3.5, no vector made again and no index built. The release notes are the curated text of `.goreleaser.yml` (the end of this page).

**What 0.3.5 ships, on 2026-12-08:** every row of the table above — the same assets as 0.3.4: the six archives with `checksums.txt` and an SBOM an archive, the six Linux packages, `capsa.json` and `Casks/capsa.rb` written back to `main`, the image `:0.3.5`, `:0.3`, `:latest`, the registry entry. No migration from 0.3.4, no vector made again and no index built. The release notes are the curated text of `.goreleaser.yml` (the end of this page).

**What 0.3.4 ships, on 2026-12-08:** every row of the table above — the same assets as 0.3.3: the six archives with `checksums.txt` and an SBOM an archive, the six Linux packages, `capsa.json` and `Casks/capsa.rb` written back to `main`, the image `:0.3.4`, `:0.3`, `:latest`, the registry entry. No migration from 0.3.3, no vector made again and no index built. The release notes are the curated text of `.goreleaser.yml` (the end of this page).

**What 0.3.3 ships, on 2026-12-08:** every row of the table above — the same assets as 0.3.2: the six archives with `checksums.txt` and an SBOM an archive, the six Linux packages, `capsa.json` and `Casks/capsa.rb` written back to `main`, the image `:0.3.3`, `:0.3`, `:latest`, the registry entry. No migration from 0.3.2, and no vector made again. The release notes are the curated text of `.goreleaser.yml` (the end of this page).

**What 0.3.2 ships, on 2026-12-07:** every row of the table above — the same assets as 0.3.1: the six archives with `checksums.txt` and an SBOM an archive, the six Linux packages, `capsa.json` and `Casks/capsa.rb` written back to `main`, the image `:0.3.2`, `:0.3`, `:latest`, the registry entry. The release notes are the curated text of `.goreleaser.yml` (the end of this page).

**What 0.3.1 ships, on 2026-12-07:** every row of the table above — the same assets as 0.3.0: the six archives with `checksums.txt` and an SBOM an archive, the six Linux packages, `capsa.json` and `Casks/capsa.rb` written back to `main`, the image `:0.3.1`, `:0.3`, `:latest`, the registry entry. It is the first release on the rewritten history: the tags `v0.2.0` and `v0.3.0` point at the rewritten commits of that day, and `go.mod` retracts the two versions — their code is this release's ancestor, and the trees the Go module proxy keeps for them are not the repository's. The release notes are the curated text of `.goreleaser.yml` (the end of this page).

**What 0.3.0 ships, on 2026-12-07:** every row of the table above — the same assets as 0.2.0: the six archives with `checksums.txt` and an SBOM an archive, the six Linux packages, `capsa.json` and `Casks/capsa.rb` written back to `main`, the image `:0.3.0`, `:0.3`, `:latest`, the registry entry. It is the first release cut since Skills left and since the registry's package was fixed: the entry's version is in the image's tag alone. The release notes are the curated text of `.goreleaser.yml` (the end of this page).

**What 0.2.0 ships, on 2026-12-06:** every row of the table above — the first release cut from this configuration. The six archives hold `capsa`, `LICENSE`, `README.md`, `THIRD-PARTY.md` and the reproduced `NOTICE` files, with `checksums.txt` and an SBOM an archive; the six Linux packages; `capsa.json` and `Casks/capsa.rb` written back to `main`; the image `:0.2.0`, `:0.2`, `:latest`; the registry entry. The release notes are the curated text of `.goreleaser.yml` (the end of this page).

**What 0.1.0 shipped, on 2026-12-02:** the six archives, an SBOM per archive and `checksums.txt` — thirteen assets, each archive holding `capsa`, `LICENSE` and `README.md`. The Linux packages, the Scoop manifest, the Homebrew cask, the install script's first use and `THIRD-PARTY.md` are built by the release chain that landed the next day: the first release cut from this configuration is the first to carry them.

**A tag with a pre-release suffix** (`v1.2.3-rc1`) publishes a pre-release. The archives, the packages, the SBOMs, `checksums.txt` and the image tags `X.Y.Z-rc1` and `sha-<commit>` are built; what is skipped: the Scoop manifest and the Homebrew cask (`skip_upload: auto` in `.goreleaser.yml`, so the stable channels do not move), the `:latest` image tag, and the MCP Registry job.

## What each system gets

| System | Command | Notes |
| --- | --- | --- |
| Linux, macOS (script) | `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh \| sh` | Detects the OS and the architecture, downloads the archive and `checksums.txt`, verifies the SHA-256, installs to `/usr/local/bin` when writable else `~/.local/bin`. `--version vX.Y.Z`, `--prefix DIR`, `--dry-run`. Exit 0 / 1 / 2. Works against the assets of 0.1.0 (verified on 2026-12-03: a dry run, a scratch install, the usage errors). |
| Debian, Ubuntu | `sudo apt install ./capsa_X.Y.Z_linux_amd64.deb` | `/usr/bin/capsa`, the README and `THIRD-PARTY.md` under `/usr/share/doc/capsa`. Since 0.2.0. |
| RHEL, Fedora | `sudo dnf install ./capsa_X.Y.Z_linux_amd64.rpm` | same layout |
| Alpine | `sudo apk add --allow-untrusted ./capsa_X.Y.Z_linux_amd64.apk` | the package is not signed with an Alpine key; `--allow-untrusted` is needed |
| Windows | `scoop bucket add capsa https://github.com/svetlovtech/capsa` then `scoop install capsa/capsa` | The bucket is this repository: Scoop reads `capsa.json` from its root, which GoReleaser writes back to this repository at each release — 0.2.0 is the first. amd64 and arm64. The `.zip` from the release works without Scoop. |
| macOS | `brew install --cask https://raw.githubusercontent.com/svetlovtech/capsa/main/Casks/capsa.rb` | A cask installed from a URL is not upgraded by `brew upgrade`: re-run the command to update. The binary is not signed with an Apple Developer ID; the cask clears the quarantine flag on install. The file exists since 0.2.0. |
| Anywhere with Docker | `docker run … ghcr.io/svetlovtech/capsa:X.Y.Z` | `docker compose up` of the compose file alone is the easiest first setup (the published image; nothing is built). |
| From source | `go install github.com/svetlovtech/capsa/cmd/capsa@X.Y.Z` | Go 1.27. |

## Not done yet, and what it takes

- **A Homebrew tap** (`brew install svetlovtech/capsa/capsa`, upgraded by `brew upgrade`). It needs a second public repository named `svetlovtech/homebrew-capsa` and a token that can write to it: the workflow's default `GITHUB_TOKEN` only reaches this repository. Steps: create the repository; create a fine-grained personal access token with *Contents: read and write* on it and add it as the repository secret `HOMEBREW_TAP_TOKEN`; change `homebrew_casks.repository.name` to `homebrew-capsa` in `.goreleaser.yml`, add `token: "{{ .Env.HOMEBREW_TAP_TOKEN }}"` under it, and pass the secret to the GoReleaser step in `release.yml`.
- **winget** (`winget install capsa`). The usual automation opens a pull request against `microsoft/winget-pkgs` from a fork, which needs a personal access token; the manual way is a pull request to that repository after each release.
- **Signing.** The archives and packages are not signed (`checksums.txt` and the SBOMs are what a user can verify today). GoReleaser's `cosign` and `goreleaser` signing pipes need a key; the Debian/RPM packages need a PGP key. Both are a key away from the same workflow.
- **macOS notarization** needs an Apple Developer ID ($99/year); until then the cask clears the quarantine flag.

## Cutting a release

```bash
# 1. everything on main is green (CI), the working tree is clean
# 2. the changelog: move [Unreleased] under a new [X.Y.Z] - YYYY-MM-DD heading
git add CHANGELOG.md && git commit -m "docs: changelog for X.Y.Z"
# 3. the tag, annotated, pushed
git tag -a vX.Y.Z -m "capsa X.Y.Z — one line about what is in it"
git push origin main vX.Y.Z
# 4. watch: GoReleaser (archives, packages, cask, manifest), the image, the registry
#    the registry job failed and its cause is fixed on main: gh workflow run release.yml --ref main -f tag=vX.Y.Z
gh run watch --workflow Release
# 5. verify like a user: the script, a package, the image, the registry entry
#    (the server's name is one path segment, so its slash is %2F — the path as the
#    registry's OpenAPI document lists it, read on 2026-12-07)
curl "https://registry.modelcontextprotocol.io/v0.1/servers/io.github.svetlovtech%2Fcapsa/versions/X.Y.Z"
# and an install by module: the build info says the tag, `capsa version` prints it without its v
go install github.com/svetlovtech/capsa/cmd/capsa@X.Y.Z && capsa version
```

The Scoop and Homebrew commits land on `main` a few minutes after the tag; the
next release overwrites them. Never edit `capsa.json` or `Casks/capsa.rb` by
hand — they are generated.

`server.json` is the one hand-written file in the chain: the workflow stamps
the version and the image tag into it before publishing, so the committed copy
carries the version of the release it was written for. The version is stamped
in two places — the entry's `version` and the tag of the package's
`identifier` — and in no package `version`: an OCI package carries its version
in the identifier alone, and the registry refuses a `version` field on it
(«OCI packages must not have 'version' field - include version in 'identifier'
instead» — the registry's own validator,
`internal/validators/registries/oci.go` of its repository, read on
2026-12-06). The schema accepts the field, so neither the schema nor
`mcp-publisher validate` catches it: 0.2.0's publish failed on it after both
had passed. `scripts/server-json.py` refuses the field: it validates the
committed file on every CI run (the `registry-entry` job), and the release's
stamp removes the field. The entry describes the
package as the stdio server (`capsa mcp`, [`docs/mcp.md`](mcp.md) §7): the
image's entry is `serve`, the registry entry runs `mcp` with
`CAPSA_HELIX_URL` and `CAPSA_TOKEN` in the environment.

**An entry published without a new tag.** When the registry job of a release
fails and its cause is fixed on `main` afterwards, the tag's own `server.json`
still carries the defect: a re-run of the job fails again. The Release
workflow takes a dispatch with one input, the tag:

```bash
gh workflow run release.yml --ref main -f tag=v0.2.0
```

On a dispatch the registry job alone runs — nothing is built or pushed. It
reads `main`, refuses unless `main`'s `server.json` says the version the input
names (with or without its `v`), and publishes as the push of a tag does. On a
push of a tag the job is as it was: after the archives and the image, from the
tag's tree.

The release notes are the curated text of `.goreleaser.yml` — `release.header`
and `release.footer`: what the release is, what to read before running it, and
the install table. Its `changelog` is disabled: the generator lists the commits
since the previous release, and `v0.1.0` was removed with its tag, so there is
none to count from. `goreleaser release --snapshot --clean --skip=publish`
builds everything into `dist/` and publishes nothing. CHANGELOG.md stays the
record a reader
trusts; the notes are written for one release, and the next one rewrites them.
