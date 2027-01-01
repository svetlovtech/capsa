package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/sdk"
)

// waitingStore is a store that waits for its context's end and answers the context's error: a statement
// that waits — a share held against a move — for as long as its caller is held. The methods the bounded
// paths ask are here; every other is the nil Store's.
type waitingStore struct {
	store.Store
}

// wait is the waiting statement.
func (waitingStore) wait(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (w waitingStore) ReleaseTaskLease(ctx context.Context, _ string, _ int64, _ string) (bool, error) {
	return false, w.wait(ctx)
}

func (w waitingStore) GetBundle(ctx context.Context, _ string) (*store.Bundle, error) {
	return nil, w.wait(ctx)
}

func (w waitingStore) Audit(ctx context.Context, _, _, _, _, _ string, _ json.RawMessage) error {
	return w.wait(ctx)
}

func (w waitingStore) BundleDatabases(ctx context.Context, _ []string, _ string, _ int) ([]store.BundleDatabase, string, error) {
	return nil, "", w.wait(ctx)
}

// caught is a handler that keeps each record's message and the text of its `error` attribute.
type caught struct {
	msgs []string
	errs []string
}

func (*caught) Enabled(context.Context, slog.Level) bool { return true }

func (h *caught) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // the interface's signature (slog.Handler)
	h.msgs = append(h.msgs, r.Message)
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "error" {
			h.errs = append(h.errs, a.Value.String())
		}
		return true
	})
	return nil
}

func (h *caught) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *caught) WithGroup(string) slog.Handler      { return h }

// The seven contexts that take no cancellation from the caller are bounded in time: a store that waits
// holds each of them this long at most, and the deadline is the error each answers — returned, or said in
// the one warning line of the path — on a context the caller's end does not reach.
func TestTheUncancelledContextsAreBounded(t *testing.T) {
	lease, journal := leaseReleaseTimeout, journalWriteTimeout
	leaseReleaseTimeout, journalWriteTimeout = 30*time.Millisecond, 30*time.Millisecond
	t.Cleanup(func() { leaseReleaseTimeout, journalWriteTimeout = lease, journal })

	tok := &store.Token{ID: "tok", Name: "agent"}
	base := &store.Bundle{ID: "base", Slug: "kb", Database: "own"}
	// The same base once a write stored it: no draft.
	stored := *base
	stored.CreatedAt = time.Unix(0, 0)
	plugin := sdk.Caller{ID: "tok", Name: "plugin"}
	// A request that has ended: its cancellation reaches none of the seven.
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	for _, tc := range []struct {
		name     string
		run      func(s *Service) (bool, error)
		warn     string
		errLines int
		errBack  bool
	}{
		{"undoClaim", func(s *Service) (bool, error) {
			s.undoClaim(ended, waitingStore{}, base, 7, "tasks/one", tok)
			return false, nil
		}, "capsa: task claim not written, its lease stays until it expires", 1, false},
		{"releaseQuietly", func(s *Service) (bool, error) {
			s.releaseQuietly(ended, waitingStore{}, base, &store.Concept{ID: 7, Path: "tasks/one"}, tok, "done")
			return false, nil
		}, "capsa: task written, its lease stays until it expires", 1, false},
		{"releaseMoved", func(s *Service) (bool, error) {
			return s.releaseMoved(ended, base, 7, tok)
		}, "", 0, true},
		{"auditNote", func(s *Service) (bool, error) {
			s.auditNote(ended, waitingStore{}, "tok", "agent", "probe.run", "base", "probe/one", nil)
			return false, nil
		}, "capsa: audit row not written; the write stands", 1, false},
		{"Audit", func(s *Service) (bool, error) {
			s.Audit(ended, plugin, "probe.run", "base", "probe/one", nil)
			return false, nil
		}, "capsa: audit row not written; the bundle's database was not reached", 0, false},
		// An import's row, failed or complete: the base a draft stood for is read back under the same context.
		{"recordFailure of a draft", func(s *Service) (bool, error) {
			r := &importRun{s: s, slug: base.Slug, repo: waitingStore{}, bundle: base, st: &ImportStats{Created: 1}}
			_, err := r.recordFailure(ended, errors.New("the run failed"))
			return false, err
		}, "", 0, true},
		{"recordFailure", func(s *Service) (bool, error) {
			r := &importRun{s: s, slug: base.Slug, repo: waitingStore{}, bundle: &stored, st: &ImportStats{Created: 1}}
			_, err := r.recordFailure(ended, errors.New("the run failed"))
			return false, err
		}, "", 0, true},
		{"writeRow", func(s *Service) (bool, error) {
			r := &importRun{s: s, slug: base.Slug, repo: waitingStore{}, bundle: &stored, st: &ImportStats{Created: 1}}
			_, err := r.writeRow(ended)
			return false, err
		}, "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &caught{}
			// The setting names a base's database: Audit reads the destination before the row, as it does there.
			svc := New(waitingStore{}, nil, slog.New(h), Config{DatabasePerBase: true,
				OpenDatabase: func(context.Context, string) (store.Store, error) { return waitingStore{}, nil }})
			type answer struct {
				gone bool
				err  error
			}
			start := time.Now()
			done := make(chan answer, 1)
			go func() {
				gone, err := tc.run(svc)
				done <- answer{gone, err}
			}()
			var got answer
			select {
			case got = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the path is not bounded: a store that waits holds it")
			}
			require.Less(t, time.Since(start), 2*time.Second, "the path answers within its bound")
			if tc.warn != "" {
				require.Equal(t, []string{tc.warn}, h.msgs, "the failure is said in one warning, as it is to-day")
			} else {
				require.Empty(t, h.msgs)
			}
			require.Len(t, h.errs, tc.errLines, "the line carries the error's text when the path has one")
			for _, text := range h.errs {
				require.Equal(t, context.DeadlineExceeded.Error(), text, "the error the line says is the bound's")
			}
			if tc.errBack {
				require.ErrorIs(t, got.err, context.DeadlineExceeded, "the answer is the bound's error")
			}
			require.False(t, got.gone)
		})
	}
}

// The bounds in production: the lease's release is the house's five seconds, the audit row's the journal's two.
func TestTheBoundsOfTheUncancelledContexts(t *testing.T) {
	require.Equal(t, 5*time.Second, leaseReleaseTimeout)
	require.Equal(t, 2*time.Second, journalWriteTimeout)
}
