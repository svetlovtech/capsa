package store

import (
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The store's tests take a server from testdb: this stops it when they end.
// Every test package that uses testdb has this TestMain — without it the
// server dies with the binary (Linux) but its working directory stays.
func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }
