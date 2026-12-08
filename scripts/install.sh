#!/bin/sh
# capsa installer: downloads the right archive from a GitHub Release, checks
# it against checksums.txt, and puts the binary on the PATH. Linux and macOS,
# amd64 and arm64. Windows has Scoop (and the .zip); see docs/releases.md.
#
#   curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh
#   sh install.sh --version vX.Y.Z --prefix "$HOME/.local/bin" --dry-run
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
  # fetch URL -> stdout; a status of the server or a connection that failed
  # ends it (what went wrong: http_status, explain)
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO- "$1"
  else
    fail "need curl or wget"
  fi
}

# fetch_status URL FILE -> the status the server answered for this very
# request, 000 when none did; the body goes to FILE. curl reports it; wget
# does not, and its failed request is asked once more (http_status).
fetch_status() {
  if command -v curl >/dev/null 2>&1; then
    status="$(curl -sSL -o "$2" -w '%{http_code}' "$1" 2>/dev/null)" || status=000
    printf '%s' "${status:-000}"
  elif command -v wget >/dev/null 2>&1; then
    if wget -q -O "$2" "$1" 2>/dev/null; then printf '200'; else printf '%s' "$(http_status "$1")"; fi
  else
    printf '000'
  fi
}

# http_status URL -> the status the server answered last, 000 when none did.
# A redirect is followed: the download of a release answers 302 before its file.
http_status() {
  if command -v curl >/dev/null 2>&1; then
    status="$(curl -sSL -o /dev/null -w '%{http_code}' "$1" 2>/dev/null)" || status=000
    printf '%s' "$status"
  elif command -v wget >/dev/null 2>&1; then
    wget -q --server-response --spider "$1" 2>&1 | sed -n 's/.*HTTP[^ ]* [0-9.]* *\([0-9][0-9][0-9]\).*/\1/p' | sed -n '$p'
  else
    printf '000'
  fi
}

# explain URL -> why a request of it failed: the status the server answered
# on a second request (wget alone: its first is not reported).
explain() {
  explain_status "$(http_status "$1")"
}

# explain_status STATUS -> the words of a status.
explain_status() {
  case "${1:-000}" in
    404) printf 'the server answered 404: does the release exist? pass --version vX.Y.Z' ;;
    403) printf 'the server answered 403: a limit on requests without an account; wait, or pass --version vX.Y.Z' ;;
    000) printf 'no answer: the network or a proxy; try again' ;;
    *) printf 'the server answered %s' "$status" ;;
  esac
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
  LATEST="https://api.github.com/repos/$REPO/releases/latest"
  body="$(fetch "$LATEST" 2>/dev/null)" || fail "could not read the latest release ($LATEST) — $(explain "$LATEST")"
  VERSION="$(printf '%s' "$body" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  [ -n "$VERSION" ] || fail "could not read the latest release tag from $LATEST: no tag in its answer — pass --version vX.Y.Z"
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
status="$(fetch_status "$BASE/$ARCHIVE" "$tmp/$ARCHIVE")"
[ "$status" = 200 ] || fail "download failed: $BASE/$ARCHIVE — $(explain_status "$status")"
status="$(fetch_status "$BASE/checksums.txt" "$tmp/checksums.txt")"
[ "$status" = 200 ] || fail "download failed: $BASE/checksums.txt — $(explain_status "$status")"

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
