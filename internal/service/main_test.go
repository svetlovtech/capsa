package service

import (
	"os"
	"testing"

	"github.com/svetlovtech/capsa/internal/testdb"
)

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }
