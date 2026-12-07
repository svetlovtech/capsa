package service

// The caller of a task tool: what the transport knows of who is calling, and the claimant a claim records

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Caller is what the transport knows of who is calling, for the lease a
// claim takes (P3c): a session, a harness and a machine. The transport puts
// it in the context with WithCaller — the three headers of a remote client,
// the environment a stdio server was given, the entry's own name
// (admin-api, cli) or what the call's parameter passed; the first that is
// not empty wins. An empty one is unknown on the node and in every view.
// It rides a context and is never JSON: every field opts out of the shape
// rule.
type Caller struct {
	Session string `json:"-"`
	Harness string `json:"-"`
	Machine string `json:"-"`
}

type callerKey struct{}

// WithCaller returns ctx carrying c: what the transport knows of its caller.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerOf is the caller the transport named; the zero value when none did.
func CallerOf(ctx context.Context) Caller {
	c, _ := ctx.Value(callerKey{}).(Caller)
	return c
}

// claimant is who takes a lease: the holder, and the three identifiers the
// transport named. A value outside the grammar is dropped here — unknown,
// never a refused claim — because the caller did not choose it: a
// parameter's own value is refused by the transport that read it (P3c's
// report, default 4).
func claimant(ctx context.Context, holder string) store.Claimant {
	c := CallerOf(ctx)
	who := store.Claimant{Holder: holder}
	for _, id := range []struct {
		dst   *string
		value string
	}{{&who.Session, c.Session}, {&who.Harness, c.Harness}, {&who.Machine, c.Machine}} {
		if store.ValidLeaseIdent(id.value) {
			*id.dst = id.value
		}
	}
	return who
}

// known is an identifier for a view: the word when no source named it.
func known(s string) string {
	if s == "" {
		return Unknown
	}
	return s
}
