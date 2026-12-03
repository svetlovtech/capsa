# 009. Every system gets a package (2026-12-02)

## Context

Releases already produced six archives (linux, darwin, windows × amd64, arm64)
with checksums and SBOMs, the GHCR image and a GitHub Release. The owner asked
for releases "on Windows, Linux and Mac" in a form people install from. An
archive a user unpacks by hand is a release, not a distribution: nobody
updates it, and Windows and macOS users expect a package manager.

## Decision

Add the channels that need nothing beyond what the repository already has,
and write down exactly what the others need:

- **Linux packages** (`.deb`, `.rpm`, `.apk`; amd64 and arm64) through
  GoReleaser's `nfpms`: `/usr/bin/capsa`, README under `/usr/share/doc/capsa`.
- **An install script** (`scripts/install.sh`) for Linux and macOS: detects
  the OS and the architecture, downloads the archive and `checksums.txt`,
  verifies the SHA-256 before it writes anything, installs to `/usr/local/bin`
  when writable, else `~/.local/bin`. Exit 0 / 1 / 2 like the CLI.
- **Scoop** from *this* repository: Scoop reads a bucket's manifests from the
  root of any Git repository, and the workflow's default `GITHUB_TOKEN` can
  commit to this repository. `scoop bucket add capsa https://github.com/svetlovtech/capsa`.
- **Homebrew** as a cask (the form Homebrew wants for pre-built binaries),
  committed to this repository under `Casks/` and installed from its raw URL.
- **The MCP Registry**: `server.json` at the repository root, published from
  the release workflow with its OIDC token — the namespace `io.github.svetlovtech`
  is proven by the token, so there is no stored secret. The package is the
  GHCR image over stdio (`capsa mcp`), which is what a self-hosted server can
  honestly offer: there is no public remote URL to list.

Rejected: a Homebrew *tap* and winget automation — both need a second
repository and a token that can write to it, which only the owner can create
(`docs/releases.md` lists the steps); MSI/MSIX — needs a code-signing
certificate whose subject is the publisher; Chocolatey — needs an API key.

## Consequence

A release now commits two generated files back to `main` (`capsa.json`,
`Casks/capsa.rb`, with `[skip ci]`) and publishes one registry entry. A
pre-release tag moves neither the cask, the manifest, nor the registry
(`skip_upload: auto`; the registry job skips tags with a `-`). The cask is
installed from a URL, so `brew upgrade` does not update it — documented, and
removed the day the tap exists. The image carries
`io.modelcontextprotocol.server.name`, which the registry checks.

## Case

Symptoms: the first draft of the release notes named the RPM
`capsa-0.2.0-1.x86_64.rpm`, the name every RPM tutorial shows. The snapshot
run wrote `capsa_0.1.1-next_linux_amd64.rpm`. Root cause: GoReleaser applies
one `file_name_template` to every nFPM format, and its default is the
archive-style name, not the conventional one (`{{ .ConventionalFileName }}`
is opt-in). Fix: read the names from `dist/` after a
`goreleaser release --snapshot`, then write the notes. The same run showed
that `test` is not a key of `homebrew_casks` (`goreleaser check` refuses the
file) — the documentation page for casks has no such field; the formula page
does. Evidence: `goreleaser check` passes, the snapshot produces 6 archives,
6 packages, `Casks/capsa.rb`, `capsa.json`; `install.sh --version v0.1.0
--prefix /tmp/x` downloaded, verified and ran the real 0.1.0 binary; a wrong
version exits 1, an unknown option exits 2; `mcp-publisher validate` accepts
`server.json` (v1.8.21).

## Evidence

`.goreleaser.yml` (nfpms, scoops, homebrew_casks), `.github/workflows/release.yml`
(image label, the `registry` job), `scripts/install.sh`, `server.json`,
`docs/releases.md`, `skills/capsa-setup/SKILL.md` (Path B table).
