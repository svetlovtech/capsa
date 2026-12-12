#!/usr/bin/env bash
# The minimum of a stop that lands while a function makes a word of command
# substitutions, under the trap of a signal: the shape of the entrypoint's
# `defaults` and of its handler. A handler is one simple command, and a word
# that needs several pieces has each made by a simple command of its own.
# Three command substitutions in one word ended bash 5.2 with 2 when the stop
# came between two of them — 6 runs of 6 (2026-12-12) — with the line `trap:
# line 2: unexpected EOF while looking for matching ')'`. The entrypoint's
# test runs this file with a hold in the first piece and a stop sent there.
set -euo pipefail

on_signal() {
	stopping=1
	return 0
}
trap on_signal TERM

urlencode() {
	printf '%s' "$1"
}

defaults() {
	local user password database
	user="$(urlencode user)"
	password="$(urlencode password)"
	database="$(urlencode database)"
	CAPSA_DATABASE_URL="postgres://${user}:${password}@127.0.0.1:5432/${database}"
	export CAPSA_DATABASE_URL
	printf '%s\n' "$CAPSA_DATABASE_URL"
}

defaults
printf 'stopping=%s\n' "$stopping"
