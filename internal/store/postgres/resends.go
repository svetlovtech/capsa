package postgres

import "github.com/svetlovtech/capsa/internal/store"

// Resends answers zeros: a statement is sent once here, and a transaction that could not commit answers its
// error — nothing is sent again. The status reads the counters as it reads them on the graph.
func (s *Store) Resends() store.ResendStats { return store.ResendStats{} }
