package postgres_test

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store/storetest"
)

func TestSuiteTrash(t *testing.T) {
	storetest.Trash(t, newEmptyStore)
}
