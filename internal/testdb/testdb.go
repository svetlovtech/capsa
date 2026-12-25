// Package testdb gives the tests a PostgreSQL server, and the store of one database of it.
//
// One server serves a whole test binary, started at the first NewPG and stopped by Main; every test binary that
// uses the package has `func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }`. Every test takes a database on
// it and drops it when the test ends, in the background; under internal/testlock; never t.Parallel() with it.
// Where that server comes from, in order:
//
//   - DATABASE_URL names one, adopted, in the URL form (postgres://host:port/database): the role must be a
//     superuser, the server must have pgvector and pg_textsearch installed, and pg_textsearch must be preloaded
//     (shared_preload_libraries).
//   - A server of one's own runs as a child process: PG_BIN names its postgres binary, with initdb beside it.
//   - One container per test binary, of PG_IMAGE or the default ghcr.io/svetlovtech/capsa-pg:17. It needs Docker.
//   - None of these is possible: the test is skipped, and the message names the three ways. A skip is not a pass.
//
// Every test's database is a copy of one template, made once for the binary from nothing: both extensions are in
// it, and what OnTemplate names stands on the head of the migrations — internal/teststore names the store's open
// for the binaries that import it. A copy carries all of it, so a test's store opens without a migration. A test
// about what a store's open or an extension's creation leaves in a database takes BarePG's, made from nothing.
//
// A started server takes its port from the loopback, asks no password and loads three libraries:
// pg_textsearch, which the tests need — the template stands both extensions — and
// pg_stat_statements and auto_explain: the first is on, the second is loaded and off
// (auto_explain.log_min_duration = -1), as every start of the image's server has them.
// auto_explain never comes without auto_explain.log_parameter_max_length = 0: its default writes every
// parameter of a statement into the server's log, and a parameter of capsa's is content.
// A started server is the tests' own throwaway: nothing it writes is synced to disk and its log is bounded
// (pgEphemeral); a server adopted by DATABASE_URL keeps its own settings.
// PG.ServerLog gives a test that log; an adopted server's is not read.
package testdb

import (
	"os"
	"os/signal"
	"testing"
)

// Main wraps a test binary's TestMain: the server the tests started is stopped when they end, and on an
// interrupt. It answers m.Run's code, which TestMain hands to os.Exit: vet refuses a TestMain that returns one.
//
//	func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }
func Main(m *testing.M) int {
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	go func() {
		<-interrupt
		stopPG(false)
		// 128 + SIGINT, what the shell reports for a ^C.
		os.Exit(130) //nolint:revive // deep-exit: an interrupt ends the test binary here, after its server was stopped
	}()
	code := m.Run()
	signal.Stop(interrupt)
	stopPG(true)
	return code
}
