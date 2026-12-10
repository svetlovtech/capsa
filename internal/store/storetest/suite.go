// Package storetest holds the store's suite: black-box tests over store.Store,
// one function by family. A test seeds the store through its public methods
// alone and asserts through its answers alone, so every implementation runs
// the same functions from a test file of its own.
package storetest

import (
	"testing"

	"github.com/svetlovtech/capsa/internal/store"
)

// Factory gives a test an empty store with every index built. The store is
// the test's alone: a subtest asks for its own.
type Factory func(testing.TB) store.Store
