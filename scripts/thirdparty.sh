#!/usr/bin/env bash
#
# scripts/thirdparty.sh — the licences of what the capsa binary is built from,
# and the NOTICE files that Apache-2.0 §4(d) asks to be reproduced.
#
#   scripts/thirdparty.sh             # the inventory; exit 1 on a problem
#   scripts/thirdparty.sh --notices   # THIRD-PARTY.md, for the release archives
#
# What is inventoried: the direct requirements of go.mod, and every module
# that provides a package to the build of any of the six release targets
# (`go list -deps` over linux, darwin and windows, amd64 and arm64) — the
# modules the binaries bundle, not the module graph: `go list -m all` alone
# names hundreds of modules that capsa never compiles. Each module is read
# from the module cache (`go mod download -json` fetches it when missing).
# For each: the licence file at its root, classified against the signatures
# in licence_of; every NOTICE file under the module, reproduced or not.
#
# Exit 1 when:
#   - a module's licence file matches none of the signatures, or the module
#     keeps none at its root and has no entry in KNOWN: an unknown licence is
#     a decision nobody made;
#   - a NOTICE file is found that is not reproduced byte for byte under
#     docs/licenses/notices/<module path>/<file name>. To clear it: copy the
#     file there. .goreleaser.yml ships docs/licenses/notices/** next to
#     LICENSE, and the Dockerfile copies it into the image.
#
# Adding a licence: a signature in licence_of (a phrase its text always
# holds), and, when its terms ask to travel with binaries, a branch in
# notice_of. Needs go, bash, awk, grep, sed, find, cmp. No jq.
#
# Exits 0 clean, 1 a problem, 2 a usage error.

set -euo pipefail

export GOWORK=off

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
NOTICES_DIR="$ROOT/docs/licenses/notices"

MODE=inventory
case "${1:-}" in
  "" ) ;;
  --notices ) MODE=notices ;;
  -h | --help ) sed -n '2,34p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
  * ) printf 'thirdparty.sh: unknown option: %s\n' "$1" >&2; exit 2 ;;
esac

cd "$ROOT"

# KNOWN names the licence of a module that keeps no licence file at its root,
# with where the text was read and when. A module not listed here and without
# a licence file is a problem, not a guess.
KNOWN() { # KNOWN <module> — prints the SPDX id, or nothing
  case "$1" in
    # <module>) printf '%s\n' '<SPDX id>' ;; # <file read, URL, date>
  esac
}

# licence_of classifies the text of a licence file and prints the SPDX ids it
# matches, joined with " / " when a file names several (alternatives, or one
# per file: the file says which). The text is read as one line, so a phrase
# holds however the file is wrapped.
licence_of() { # licence_of <licence file>
  local f found=() out="" i
  f="$(tr -s '\n\r\t ' ' ' < "$1")"
  has() { grep -qi -- "$1" <<<"$f"; }
  if has 'Apache License' && has 'Version 2\.0'; then found+=("Apache-2.0"); fi
  if has 'Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files'; then
    found+=("MIT")
  fi
  if has 'Permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted'; then
    if has 'permission notice appear in all copies'; then found+=("ISC"); else found+=("0BSD"); fi
  fi
  if has 'Redistribution and use in source and binary forms'; then
    if has 'Neither the name of'; then found+=("BSD-3-Clause"); else found+=("BSD-2-Clause"); fi
  fi
  if has 'Mozilla Public License' && has 'Version 2\.0'; then found+=("MPL-2.0"); fi
  if has 'free and unencumbered software released into the public domain'; then found+=("Unlicense"); fi
  if has 'CC0 1\.0 Universal'; then found+=("CC0-1.0"); fi
  for i in ${found+"${found[@]}"}; do out="${out:+$out / }$i"; done
  printf '%s\n' "$out"
}

# licence_file prints the licence file at the root of a module that exists and
# classifies — the first of the usual names; nothing when there is none.
licence_file() { # licence_file <module directory>
  local dir="$1" name
  for name in LICENSE LICENSE.md LICENSE.txt LICENCE LICENCE.md LICENCE.txt COPYING COPYING.md COPYING.txt COPYRIGHT COPYRIGHT.md COPYRIGHT.txt; do
    if [ -f "$dir/$name" ] && [ -n "$(licence_of "$dir/$name")" ]; then
      printf '%s\n' "$dir/$name"
      return 0
    fi
  done
  return 1
}

# notice_files prints every NOTICE file under a directory: a file called
# NOTICE, with or without a document extension (txt, md, rst, html), any
# case, anywhere in the module. A source file called notice.go is not one.
notice_files() { # notice_files <directory>
  find "$1" -type f \( -iname notice -o -iname 'notice.txt' -o -iname 'notice.md' -o -iname 'notice.rst' -o -iname 'notice.html' -o -iname 'notice.markdown' \) 2>/dev/null | LC_ALL=C sort
}

# notice_of prints the notice of one module for THIRD-PARTY.md: its
# copyright lines, its licence file in full unless the licence is only
# Apache-2.0 (the licence of capsa itself, shipped once as LICENSE), and
# every NOTICE file in full — the reproduction §4(d) asks for.
notice_of() { # notice_of <module> <version> <licence ids> <licence file> <module dir>
  local mod="$1" ver="$2" ids="$3" file="$4" dir="$5" n
  printf '\n## %s %s\n\n' "$mod" "$ver"
  if [ -n "$file" ]; then
    # The copyright statements the licence file opens with, one per line.
    { grep -E '^[[:space:]]*(Copyright|\(c\) [0-9]|©)' "$file" | grep -v '\[yyyy\]' || printf -- '(no copyright statement in %s)\n' "$(basename "$file")"; } | sed 's/^[[:space:]]*/- /'
    printf '\n'
    if [ "$ids" != "Apache-2.0" ]; then
      printf 'The licence as the module states it (%s):\n\n```text\n' "$(basename "$file")"
      sed 's/^/  /' "$file"
      printf '```\n'
    else
      printf 'Licensed under the Apache License, Version 2.0; its text is in the LICENSE file of this distribution.\n'
    fi
  fi
  while IFS= read -r n; do
    [ -n "$n" ] || continue
    printf '\n%s:\n\n```text\n' "$(basename "$n")"
    sed 's/^/  /' "$n"
    printf '```\n'
  done < <(notice_files "$dir")
}

# ---------------------------------------------------------------------------
# The modules
# ---------------------------------------------------------------------------

# The direct requirements of go.mod: its first require block, the one without
# the "// indirect" markers.
direct="$(awk '/^require \(/{if (!seen++) {inblk=1; next}} inblk && /^\)/{inblk=0} inblk {sub(/\/\/.*/, ""); print $1, $2}' go.mod)"

# The modules that provide a package to the build of any release target.
linked="$(for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  GOOS="${t%/*}" GOARCH="${t#*/}" go list -deps -f '{{if .Module}}{{.Module.Path}} {{.Module.Version}}{{end}}' ./cmd/capsa </dev/null
done | grep -v "^$(go list -m -f '{{.Path}}' </dev/null) " | LC_ALL=C sort -u || true)"

# rows: "<direct|indirect> <linked|unlinked> <module> <version>", direct
# first, then by path.
rows="$({
  while read -r mod ver; do
    [ -n "$mod" ] || continue
    if grep -q "^$mod " <<<"$linked"; then printf 'direct linked %s %s\n' "$mod" "$ver"; else printf 'direct unlinked %s %s\n' "$mod" "$ver"; fi
  done <<<"$direct"
  while read -r mod ver; do
    [ -n "$mod" ] || continue
    grep -q "^$mod " <<<"$direct" || printf 'indirect linked %s %s\n' "$mod" "$ver"
  done <<<"$linked"
} | LC_ALL=C sort -k1,1 -k3,3)"

problems=0
inventory=()
notices=()

if [ "$MODE" = notices ]; then
  printf '# Third-party notices\n\n'
  printf 'capsa is licensed under the Apache License, Version 2.0 (the LICENSE file of this distribution). '
  printf 'The Go modules below are compiled into the capsa binary; each is licensed under the licence named here, '
  printf 'and its notice is reproduced as that licence asks. '
  # shellcheck disable=SC2016  # the backticks are Markdown's code span in the output, not a command substitution
  printf 'Generated by `scripts/thirdparty.sh --notices` '
  printf 'from go.mod and the packages of the six release targets.\n'
fi

while IFS= read -r row; do
  [ -n "$row" ] || continue
  read -r kind link mod ver <<<"$row"
  dir="$(go mod download -json "$mod@$ver" </dev/null | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",\{0,1\}$/\1/p')"
  if [ -z "$dir" ] || [ ! -d "$dir" ]; then
    printf 'thirdparty: %s %s: the module source is not in the cache and could not be fetched\n' "$mod" "$ver" >&2
    problems=$((problems + 1))
    continue
  fi
  file=""
  ids=""
  if file="$(licence_file "$dir")"; then
    ids="$(licence_of "$file")"
  elif ids="$(KNOWN "$mod")"; [ -n "$ids" ]; then
    file="" # a licence named from the table: no text to reproduce
    printf 'thirdparty: %s: %s, named in the table of the script (no licence file at the module root)\n' "$mod" "$ids" >&2
  else
    printf 'thirdparty: %s %s: no licence file at the module root matches a known licence; add a signature or a KNOWN entry\n' "$mod" "$ver" >&2
    problems=$((problems + 1))
    continue
  fi
  # A NOTICE file travels with the release, or the job fails.
  notice=""
  while IFS= read -r n; do
    [ -n "$n" ] || continue
    rel="${n#"$dir"/}"
    copy="$NOTICES_DIR/$mod/$rel"
    if [ -f "$copy" ] && cmp -s "$n" "$copy"; then
      notice="$notice $rel (reproduced)"
    else
      printf 'thirdparty: %s %s: NOTICE file not reproduced: %s\n' "$mod" "$ver" "$n" >&2
      printf '  copy it to %s (keeping its name); .goreleaser.yml ships docs/licenses/notices/**\n' "$copy" >&2
      problems=$((problems + 1))
      notice="$notice $rel (NOT reproduced)"
    fi
  done < <(notice_files "$dir")
  inventory+=("$(printf '%-8s %-8s %-46s %-12s %-28s %-14s %s' "$kind" "$link" "$mod" "$ver" "${ids:-?}" "${file:+$(basename "$file")}" "${notice:- -}")")
  # The notices file speaks of what the binary bundles; an unlinked direct
  # requirement (a test dependency) is in the inventory only.
  [ "$MODE" = notices ] && [ "$link" = linked ] && notices+=("$(notice_of "$mod" "$ver" "$ids" "$file" "$dir")")
done <<<"$rows"

if [ "$MODE" = notices ]; then
  printf '%s\n' ${notices+"${notices[@]}"}
  if [ "$problems" -gt 0 ]; then
    printf 'thirdparty: %d problem(s); see the lines above\n' "$problems" >&2
    exit 1
  fi
  exit 0
fi

printf '%-8s %-8s %-46s %-12s %-28s %-14s %s\n' kind linked module version licence file NOTICE
printf '%s\n' ${inventory+"${inventory[@]}"}
if [ "$problems" -gt 0 ]; then
  printf 'thirdparty: %d problem(s); see the lines above\n' "$problems" >&2
  exit 1
fi
printf 'thirdparty: %d modules, every licence known, no NOTICE file unreproduced\n' "${#inventory[@]}"
