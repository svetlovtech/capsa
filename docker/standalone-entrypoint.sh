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
# The entrypoint starts as root and each of the two runs as its own user:
# PostgreSQL as postgres, by its image's entrypoint; the server as the
# image's capsa user, through gosu — or as the container's user, where the
# container was not started as root. The CLI of `docker exec` and of the
# healthcheck runs as the server runs: through gosu as the capsa user where
# the entrypoint is root, as the container's user where it is not.
set -euo pipefail

readonly CAPSA=/capsa
readonly POSTGRES_ENTRYPOINT=/usr/local/bin/docker-entrypoint.sh
# Seconds: the wait for PostgreSQL to answer, and the wait for it to stop.
readonly START_BOUND=30
readonly STOP_BOUND=30
# Seconds the server is given to end once it is asked; its own bound is ten.
readonly SERVER_BOUND=15
# Seconds at most between two tests of a stop while the two live.
readonly WAIT_TICK=1

# The user the server runs as when the entrypoint runs as root, its home —
# the server keeps its data under .config/capsa there — and gosu, the base
# image's: it execs a program as a user with the environment as it stands.
# The image makes the two (docker/standalone/Dockerfile).
readonly CAPSA_USER=capsa
readonly CAPSA_USER_HOME=/home/capsa
readonly GOSU=/usr/local/bin/gosu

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
		# One piece by one simple command. Three command substitutions in one
		# word ended the shell with 2 when a stop came while two of them
		# were still to run: the pieces are made apart and joined in an
		# assignment alone, so a stop lands between simple commands.
		local user password database
		user="$(urlencode "$POSTGRES_USER")"
		password="$(urlencode "$POSTGRES_PASSWORD")"
		database="$(urlencode "$POSTGRES_DB")"
		CAPSA_DATABASE_URL="postgres://${user}:${password}@127.0.0.1:${PGPORT:-5432}/${database}"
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

# The server is asked to stop and waited for as long as SERVER_BOUND.
stop_server() {
	[ -n "$cap_pid" ] || return 0
	alive "$cap_pid" || return 0
	reap_server
}

# Waits for the server as long as SERVER_BOUND and asks it again while it
# lives: a TERM lost in the instant of the launch — the shell forked for the
# server has the trap for a moment before it execs — is followed by another.
# It is killed when the bound runs out: the stop of PostgreSQL behind it
# never waits without end. `wait` is not what waits: a signal that comes for
# this shell ends a `wait` with 128 and the signal's number while the server
# lives, which is not its end. It is asked for the code once the server is
# gone, and answers at once.
reap_server() {
	for ((i = 0; i < SERVER_BOUND * 4; i++)); do
		alive "$cap_pid" || return 0
		kill -TERM "$cap_pid" 2> /dev/null || :
		sleep 0.25
	done
	alive "$cap_pid" || return 0
	say "the server did not stop in ${SERVER_BOUND} seconds"
	kill -KILL "$cap_pid" 2> /dev/null || :
}

# A stop is marked and nothing else: the work it asks for is the main flow's
# — the server is asked by reap_server — and the EXIT trap's. The handler is
# one simple command wherever the signal finds the shell, and it ends well:
# under `set -e` a handler's status is the shell's own.
on_signal() {
	stopping=1
	return 0
}

# Whether the entrypoint runs as root: only then is it the entrypoint's to
# choose the user the server runs as. Otherwise the server is the container's
# user's, as a run with a user option or an orchestrator's security context
# made it.
is_root() { [ "$(id -u)" = 0 ]; }

# The home is made the user's where it is root's — a directory mounted from
# the host brings root's ownership — the directory and what stands under it.
# A home of another owner's is left as it is and named: the server reads
# there as that owner allows. A link of root's is changed as a link, never
# its target: find tests a link as itself, and chown without -h dereferences
# it. The walk stays on the home's filesystem: a mount under the home is
# another owner's.
own_home() {
	local owner
	owner="$(stat -c %U "$CAPSA_USER_HOME" 2> /dev/null || printf '?')"
	if [ "$owner" != root ] && [ "$owner" != "$CAPSA_USER" ]; then
		say "the home $CAPSA_USER_HOME is owned by $owner: left as it is"
	fi
	find "$CAPSA_USER_HOME" -xdev -user 0 -exec chown -h "$CAPSA_USER:$CAPSA_USER" {} + \
		|| say "what is root's under $CAPSA_USER_HOME could not all be made $CAPSA_USER's"
}

main() {
	if [ -z "${POSTGRES_PASSWORD:-}" ]; then
		say "POSTGRES_PASSWORD is required: the database's superuser has no password without it"
		return 1
	fi
	if is_root; then
		say "the server runs as $CAPSA_USER"
	else
		say "the server runs as the container's user"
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
	# A stop that came while the defaults were made is answered here: the
	# server is never launched for a stop, and 0 is the code of a stop.
	if [ "$stopping" = 1 ]; then
		say "stopped before the server ran"
		return 0
	fi
	# As root: the home is made the user's, and the server is started as that
	# user through gosu, which execs — the pid is the server's, the exported
	# settings stand as they are, and HOME is the user's. Otherwise the server
	# starts as the container's user, as it stands.
	if is_root; then
		own_home
		"$GOSU" "$CAPSA_USER" "$CAPSA" serve &
	else
		"$CAPSA" serve &
	fi
	cap_pid=$!

	# The loop ends when one of the two is gone. A stop asked: the server is
	# asked by reap_server — again when its first TERM was lost in the
	# launch — and its code is the container's. Otherwise, whichever ended,
	# the container ends with 1: never a container where one lives alone.
	local code=0 sleeper=''
	while alive "$pg_pid" && alive "$cap_pid"; do
		if [ "$stopping" = 1 ]; then
			reap_server
			{ wait "$cap_pid"; } 2> /dev/null && code=0 || code=$?
			break
		fi
		# A stop recorded before the wait began is a signal handled already:
		# it ends no wait. A sleeper is made for every wait and never asked for
		# life and kept: made right before its wait, it ends WAIT_TICK after it
		# was forked, and the wait ends with it — the test above is asked again.
		# The one of the wait before ended by itself and was reaped with it. A
		# child's end and a signal still end the wait at once.
		sleep "$WAIT_TICK" & sleeper=$!
		{ wait -n; } 2> /dev/null || :
	done
	[ -z "$sleeper" ] || kill "$sleeper" 2> /dev/null || :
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
# Where the entrypoint runs as root the CLI runs as the image's capsa user —
# the server's way: the home is made the user's and the exec goes through
# gosu, so the CLI's home and files are the server's. Where the entrypoint
# does not run as root, the CLI runs as the container's user, as it stands.
# The defaults are made before either exec: the exported settings stand as
# they are when gosu execs.
if [ "$#" -gt 0 ]; then
	if is_root; then
		say "the CLI runs as $CAPSA_USER"
		own_home
	else
		say "the CLI runs as the container's user"
	fi
	: "${POSTGRES_USER:=postgres}"
	: "${POSTGRES_DB:=capsa}"
	defaults
	if is_root; then
		exec "$GOSU" "$CAPSA_USER" "$CAPSA" "$@"
	else
		exec "$CAPSA" "$@"
	fi
fi

# Whatever way the entrypoint ends, PostgreSQL is stopped cleanly if it lives.
trap 'stop_postgres' EXIT
main
