# Releases and distribution

How a capsa release is cut and what each system gets. The user-facing summary
is the README's "Quick start"; this page is for the maintainer and for anyone
who wants to add a distribution channel.

## What a release contains

A release starts with a tag `vX.Y.Z` on `main`. `.github/workflows/release.yml`
then runs three jobs in order:

| Job | Produces | Where |
| --- | --- | --- |
| GoReleaser | six archives (`capsa_X.Y.Z_{linux,darwin,windows}_{amd64,arm64}`, `.zip` on Windows), `checksums.txt`, an SBOM per archive, six Linux packages (`capsa_X.Y.Z_linux_{amd64,arm64}.{deb,rpm,apk}`), a Scoop manifest, a Homebrew cask, the release notes | the GitHub Release; the Scoop manifest (`capsa.json`) and the cask (`Casks/capsa.rb`) are committed back into this repository on `main` with `[skip ci]` |
| Image | `ghcr.io/svetlovtech/capsa:X.Y.Z`, `:X.Y`, `:X`, `:latest`, `sha-<commit>` — linux/amd64 and linux/arm64, with provenance, SBOM and the label `io.modelcontextprotocol.server.name=io.github.svetlovtech/capsa` | GHCR |
| MCP Registry | `server.json` at the repository root, stamped with the version and the image tag | registry.modelcontextprotocol.io, namespace `io.github.svetlovtech`, authenticated with the workflow's OIDC token (no stored secret) |

A tag with a pre-release suffix (`v1.2.3-rc1`) publishes a pre-release: the
cask and the registry entry are skipped, everything else is built.

## What each system gets

| System | Command | Notes |
| --- | --- | --- |
| Linux, macOS (script) | `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh \| sh` | Detects the OS and the architecture, downloads the archive and `checksums.txt`, verifies the SHA-256, installs to `/usr/local/bin` when writable else `~/.local/bin`. `--version vX.Y.Z`, `--prefix DIR`, `--dry-run`. Exit 0 / 1 / 2. |
| Debian, Ubuntu | `sudo apt install ./capsa_X.Y.Z_linux_amd64.deb` | `/usr/bin/capsa`, README under `/usr/share/doc/capsa`. |
| RHEL, Fedora | `sudo dnf install ./capsa_X.Y.Z_linux_amd64.rpm` | same layout |
| Alpine | `sudo apk add --allow-untrusted ./capsa_X.Y.Z_linux_amd64.apk` | the package is not signed with an Alpine key; `--allow-untrusted` is needed |
| Windows | `scoop bucket add capsa https://github.com/svetlovtech/capsa` then `scoop install capsa/capsa` | The bucket is this repository: Scoop reads `capsa.json` from its root. amd64 and arm64. The `.zip` from the release works without Scoop. |
| macOS | `brew install --cask https://raw.githubusercontent.com/svetlovtech/capsa/main/Casks/capsa.rb` | A cask installed from a URL is not upgraded by `brew upgrade`: re-run the command to update. The binary is not signed with an Apple Developer ID; the cask clears the quarantine flag on install. |
| Anywhere with Docker | `docker run … ghcr.io/svetlovtech/capsa:X.Y.Z` | `docker compose up` in a clone is the easiest first setup. |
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
gh run watch --workflow Release
# 5. verify like a user: the script, a package, the image, the registry entry
curl "https://registry.modelcontextprotocol.io/v0.1/servers/io.github.svetlovtech/capsa"
```

The Scoop and Homebrew commits land on `main` a few minutes after the tag; the
next release overwrites them. Never edit `capsa.json` or `Casks/capsa.rb` by
hand — they are generated.

`server.json` is the one hand-written file in the chain: the workflow stamps
the version and the image tag into it before publishing, so the committed copy
carries the version of the release it was written for.
