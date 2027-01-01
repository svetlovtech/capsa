package postgres

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// A pool either opener makes opens at most maxOpenConns connections at once: with that many held, the next waits
// for one to end — and ends here by a deadline of its own, since nothing is released under it. The suite's server
// is asked for the connections; the deadline is on what must not happen, so no machine is too slow for it.
func TestAPoolOpensAtMostItsBound(t *testing.T) {
	p := testdb.NewPG(t)
	for name, open := range map[string]func(string) (*sql.DB, error){"Open": Open,
		"OpenWithNotices": func(dsn string) (*sql.DB, error) { return OpenWithNotices(dsn, nil) }} {
		t.Run(name, func(t *testing.T) {
			db, err := open(p.URL)
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			ctx := t.Context()
			held := make([]*sql.Conn, 0, maxOpenConns)
			for range maxOpenConns {
				conn, err := db.Conn(ctx)
				require.NoError(t, err)
				held = append(held, conn)
			}
			defer func() {
				for _, conn := range held {
					_ = conn.Close()
				}
			}()
			short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()
			_, err = db.Conn(short)
			require.ErrorIs(t, err, context.DeadlineExceeded, "the bound holds the next connection back")
		})
	}
}
