#!/usr/bin/env bash
# capsa-standalone: PostgreSQL and the server in one container. The image's
# ENTRYPOINT. With no argument the two run under it and it stays PID 1; with
# arguments the CLI runs instead, under the server's defaults — what
# `docker exec` needs, the database's address never on a command line:
#
#   docker exec capsa /usr/local/bin/standalone-entrypoint.sh token create --name agent
#
# PostgreSQL is started through the image's own entrypoint, which makes the
# cluster on a first start (POSTGRES_PASSWORD, POSTGRES_USER, POSTGRES_DB) and
# finds it on the next; pg_textsearch must be preloaded before it can be
# created, so it is on the server's command line. The cluster is $PGDATA.
set -euo pipefail

readonly CAPSA=/capsa
readonly POSTGRES_ENTRYPOINT=/usr/local/bin/docker-entrypoint.sh
# Seconds: the wait for PostgreSQL to answer, and the wait for it to stop.
readonly START_BOUND=30
readonly STOP_BOUND=30
# Seconds the server is given to end once it is asked; its own bound is ten.
readonly SERVER_BOUND=15

# The two processes: the postmaster and the server, as the entrypoint started them.
pg_pid=''
cap_pid=''
stopping=0

say() { printf 'capsa-standalone: %s\n' "$*" >&2; }

alive() { kill -0 "$1" 2> /dev/null; }

# A value in a connection string's URL form: every byte but the unreserved
# ones of RFC 3986 is percent-encoded, as a password may hold any character.
urlencode() {
	local hex byte value char out=''
	hex="$(printf '%s' "$1" | od -An -tx1 -v | tr -d ' \n' | tr 'a-f' 'A-F')"
	for ((i = 0; i < ${#hex}; i += 2)); do
		byte="${hex:i:2}"
		value=$((16#$byte))
		if [ "$value" -eq 45 ] || [ "$value" -eq 46 ] || [ "$value" -eq 95 ] || [ "$value" -eq 126 ] \
			|| { [ "$value" -ge 48 ] && [ "$value" -le 57 ]; } \
			|| { [ "$value" -ge 65 ] && [ "$value" -le 90 ]; } \
			|| { [ "$value" -ge 97 ] && [ "$value" -le 122 ]; }; then
			printf -v char '%b' "\\x$byte"
			out+="$char"
		else
			out+="%$byte"
		fi
	done
	printf '%s' "$out"
}

# The server's defaults in the container, made when the environment names
# none; every other setting passes as given. The address is the database's
# own, built from the three variables — the superuser's, because the server
# needs CREATEDB — and PostgreSQL is on the loopback of the container. The
# port is the operator's to publish: a wildcard bind, since a loopback bind
# the port's address is given to it. A wildcard bind is probed on the loopback;
# any other address as written — a server on `[::1]` alone is not on
# 127.0.0.1 — and `capsa ready` refuses one that is not loopback.
probe_host() {
	case "$CAPSA_HTTP_ADDR" in
	':'* | 0.0.0.0:* | \[::\]:*) printf '127.0.0.1' ;;
	*) printf '%s' "${CAPSA_HTTP_ADDR%:*}" ;;
	esac
}

defaults() {
	: "${CAPSA_HTTP_ADDR:=0.0.0.0:8116}"
	export CAPSA_HTTP_ADDR
	if [ -z "${CAPSA_DATABASE_URL:-}" ]; then
		CAPSA_DATABASE_URL="postgres://$(urlencode "$POSTGRES_USER"):$(urlencode "$POSTGRES_PASSWORD")@127.0.0.1:${PGPORT:-5432}/$(urlencode "$POSTGRES_DB")"
		export CAPSA_DATABASE_URL
	fi
	: "${READINESS_ADDR:=http://$(probe_host):${CAPSA_HTTP_ADDR##*:}/readyz}"
	export READINESS_ADDR
}

# A fast shutdown of PostgreSQL — the sessions end and every transaction is
# written — and a bounded wait for it. One line when it is still up.
stop_postgres() {
	[ -n "$pg_pid" ] || return 0
	alive "$pg_pid" || return 0
	kill -INT "$pg_pid" 2> /dev/null || :
	for ((i = 0; i < STOP_BOUND; i++)); do
		alive "$pg_pid" || return 0
		sleep 1
	done
	say "PostgreSQL did not stop in ${STOP_BOUND} seconds"
}

# The server is asked to stop, and waited for as long as SERVER_BOUND.
stop_server() {
	[ -n "$cap_pid" ] || return 0
	alive "$cap_pid" || return 0
	kill -TERM "$cap_pid" 2> /dev/null || :
	reap_server
}

# Waits for the server, its stop already asked, as long as SERVER_BOUND, and
# kills it when the bound runs out: the stop of PostgreSQL behind it never
# waits without end. `wait` is not what waits: a signal that comes for this
# shell ends a `wait` with 128 and the signal's number while the server
# lives, which is not its end. It is asked for the code once the server is
# gone, and answers at once.
reap_server() {
	for ((i = 0; i < SERVER_BOUND * 4; i++)); do
		alive "$cap_pid" || return 0
		sleep 0.25
	done
	say "the server did not stop in ${SERVER_BOUND} seconds"
	kill -KILL "$cap_pid" 2> /dev/null || :
}

# It ends well whatever it finds: under `set -e` a handler's status is the
# shell's own.
on_signal() {
	stopping=1
	if [ -n "$cap_pid" ]; then
		kill -TERM "$cap_pid" 2> /dev/null || :
	fi
	return 0
}

main() {
	if [ -z "${POSTGRES_PASSWORD:-}" ]; then
		say "POSTGRES_PASSWORD is required: the database's superuser has no password without it"
		return 1
	fi
	: "${POSTGRES_USER:=postgres}"
	: "${POSTGRES_DB:=capsa}"
	export POSTGRES_USER POSTGRES_DB

	trap on_signal TERM INT
	"$POSTGRES_ENTRYPOINT" postgres \
		-c shared_preload_libraries=pg_textsearch -c listen_addresses=127.0.0.1 &
	pg_pid=$!

	# The wait is on the loopback, not on the socket: on a first start the
	# image's entrypoint runs a temporary server on the socket alone to make
	# the cluster, and stops it before this one. The server's lines go to
	# the container's stderr as it writes them — the last of them stand above
	# the one that says it never answered. A stop asked while the cluster is
	# being made is answered when the server is up: it is stopped cleanly then.
	ready=''
	for ((i = 0; i < START_BOUND * 4; i++)); do
		if pg_isready -h 127.0.0.1 -p "${PGPORT:-5432}" -U "$POSTGRES_USER" -d "$POSTGRES_DB" -q > /dev/null 2>&1; then
			ready=1
			break
		fi
		alive "$pg_pid" || break
		sleep 0.25
	done
	if [ -z "$ready" ]; then
		say "PostgreSQL did not answer on 127.0.0.1 in ${START_BOUND} seconds"
		return 1
	fi
	if [ "$stopping" = 1 ]; then
		say "stopped before the server ran"
		return 0
	fi

	# As the superuser, once a start: neither extension is a trusted one.
	if ! PGPASSWORD="$POSTGRES_PASSWORD" psql -h 127.0.0.1 -p "${PGPORT:-5432}" -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
		-v ON_ERROR_STOP=1 -q -c 'CREATE EXTENSION IF NOT EXISTS vector' -c 'CREATE EXTENSION IF NOT EXISTS pg_textsearch'; then
		say "the extensions could not be created in $POSTGRES_DB"
		return 1
	fi

	# A stop that came while they were made is answered here: the server is
	# never started, and 0 is the code of a stop.
	if [ "$stopping" = 1 ]; then
		say "stopped before the server ran"
		return 0
	fi

	defaults
	"$CAPSA" serve &
	cap_pid=$!
	# A stop that came between the test above and this line found no server
	# to signal: it is forwarded, or the loop below would wait without end.
	if [ "$stopping" = 1 ]; then
		kill -TERM "$cap_pid" 2> /dev/null || :
	fi

	# The loop ends when one of the two is gone. A stop asked: the server ends
	# first and its code is the container's. Otherwise, whichever ended, the
	# container ends with 1: never a container where one lives alone.
	local code=0
	while alive "$pg_pid" && alive "$cap_pid"; do
		if [ "$stopping" = 1 ]; then
			reap_server
			{ wait "$cap_pid"; } 2> /dev/null && code=0 || code=$?
			break
		fi
		{ wait -n; } 2> /dev/null || :
	done
	if ! alive "$pg_pid"; then
		say "PostgreSQL ended: the container stops"
		stop_server
		return 1
	fi
	if [ "$stopping" != 1 ]; then
		say "the server ended: the container stops"
		return 1
	fi
	return "$code"
}

# The CLI, with the server's defaults: `docker exec` and the healthcheck.
if [ "$#" -gt 0 ]; then
	: "${POSTGRES_USER:=postgres}"
	: "${POSTGRES_DB:=capsa}"
	defaults
	exec "$CAPSA" "$@"
fi

# Whatever way the entrypoint ends, PostgreSQL is stopped cleanly if it lives.
trap 'stop_postgres' EXIT
main
