package storetest

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// rowsFromEightWriters makes audit rows the way the counter is tried: eight
// writers at once, each writing a token with its row, twenty-five times. A
// write that did not land fails the test.
func rowsFromEightWriters(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	const writers, each = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	start := make(chan struct{})
	for w := range writers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			for i := range each {
				_, err := r.CreateToken(ctx, fmt.Sprintf("agent-%d-%d", w, i), fmt.Sprintf("hash-%d-%d", w, i), "mem_",
					[]string{store.ScopeRead}, nil, &store.AuditRow{Actor: actorAnn, Action: actionConceptPut, Extra: map[string]any{"changed": true}})
				if err != nil {
					errs <- err
				}
			}
		}(w)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}
