#!/bin/sh
# capsa installer: downloads the right archive from a GitHub Release, checks
# it against checksums.txt, and puts the binary on the PATH. Linux and macOS,
# amd64 and arm64. Windows has Scoop (and the .zip); see docs/releases.md.
#
#   curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh
#   sh install.sh --version v0.2.0 --prefix "$HOME/.local/bin" --dry-run
#
# Options:  --version vX.Y.Z   a release tag (default: the latest release)
#           --prefix DIR       where the binary goes (default: /usr/local/bin
#                             when writable, else ~/.local/bin)
#           --dry-run          print what would happen, change nothing
# Exits 0 on success, 1 on failure, 2 on a usage error. Needs curl or wget,
# tar, and sha256sum or shasum.

set -eu

REPO="svetlovtech/capsa"
VERSION=""
PREFIX=""
DRY_RUN=0

usage() {
  sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:-}"; shift 2 ;;
    --version=*) VERSION="${1#--version=}"; shift ;;
    --prefix) PREFIX="${2:-}"; shift 2 ;;
    --prefix=*) PREFIX="${1#--prefix=}"; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h | --help) usage; exit 0 ;;
    *) printf 'install.sh: unknown option: %s\n\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

fail() {
  printf 'install.sh: %s\n' "$1" >&2
  exit 1
}

log() {
  printf '%s\n' "$1"
}

case "$VERSION" in
  "" | v[0-9]*) ;;
  *) fail "--version takes a release tag like v0.2.0, got '$VERSION'" ;;
esac

# --- tools -------------------------------------------------------------------
fetch() {
  # fetch URL -> stdout
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO- "$1"
  else
    fail "need curl or wget"
  fi
}

command -v tar >/dev/null 2>&1 || fail "need tar"
if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 | cut -d' ' -f1; }
else
  fail "need sha256sum or shasum"
fi

# --- platform ----------------------------------------------------------------
os="$(uname -s)"
arch="$(uname -m)"
case "$os" in
  Linux) goos="linux" ;;
  Darwin) goos="darwin" ;;
  *) fail "unsupported OS: $os (use the .zip on Windows, or build from source)" ;;
esac
case "$arch" in
  x86_64 | amd64) goarch="amd64" ;;
  aarch64 | arm64) goarch="arm64" ;;
  *) fail "unsupported architecture: $arch" ;;
esac

# --- version -----------------------------------------------------------------
if [ -z "$VERSION" ]; then
  VERSION="$(fetch "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  [ -n "$VERSION" ] || fail "could not read the latest release tag from GitHub (no release yet, or a rate limit: pass --version)"
fi
ver="${VERSION#v}"

# --- destination -------------------------------------------------------------
if [ -z "$PREFIX" ]; then
  if [ -w /usr/local/bin ]; then
    PREFIX="/usr/local/bin"
  else
    PREFIX="$HOME/.local/bin"
  fi
fi

ARCHIVE="capsa_${ver}_${goos}_${goarch}.tar.gz"
BASE="https://github.com/$REPO/releases/download/$VERSION"
DEST="$PREFIX/capsa"

log "capsa $VERSION for $goos/$goarch -> $DEST"
if [ "$DRY_RUN" -eq 1 ]; then
  log "dry run: would download $BASE/$ARCHIVE, verify it against checksums.txt, extract capsa to $DEST"
  case ":$PATH:" in
    *":$PREFIX:"*) ;;
    *) log "note: $PREFIX is not on your PATH" ;;
  esac
  exit 0
fi

# --- download and verify -----------------------------------------------------
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

log "downloading $ARCHIVE"
fetch "$BASE/$ARCHIVE" >"$tmp/$ARCHIVE" || fail "download failed: $BASE/$ARCHIVE (does the release exist?)"
fetch "$BASE/checksums.txt" >"$tmp/checksums.txt" || fail "download failed: $BASE/checksums.txt"

want="$(grep " $ARCHIVE\$" "$tmp/checksums.txt" | cut -d' ' -f1)"
[ -n "$want" ] || fail "$ARCHIVE is not listed in checksums.txt"
got="$(sha256 <"$tmp/$ARCHIVE")"
[ "$want" = "$got" ] || fail "checksum mismatch for $ARCHIVE: expected $want, got $got"

tar -xzf "$tmp/$ARCHIVE" -C "$tmp" capsa || fail "the archive does not contain a capsa binary"
chmod 0755 "$tmp/capsa"

# --- install -----------------------------------------------------------------
mkdir -p "$PREFIX" 2>/dev/null || fail "cannot create $PREFIX (pass --prefix to a directory you can write)"
if ! mv "$tmp/capsa" "$DEST" 2>/dev/null; then
  fail "cannot write $DEST (pass --prefix to a directory you can write, or run with sudo)"
fi
log "installed $DEST"

case ":$PATH:" in
  *":$PREFIX:"*) ;;
  *) log "note: $PREFIX is not on your PATH — add it: export PATH=\"$PREFIX:\$PATH\"" ;;
esac

if "$DEST" version >/dev/null 2>&1; then
  log "capsa $("$DEST" version) runs"
else
  fail "the installed binary does not run on this machine"
fi
log "next: capsa doctor --fix   (CAPSA_HELIX_URL names a HelixDB server; settings are CAPSA_* variables)"
