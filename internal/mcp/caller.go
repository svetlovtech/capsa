package mcp

import (
	"context"
	"fmt"
	"net/http"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"

	"github.com/svetlovtech/capsa/internal/mcp/hub"
)

// A lease names who holds a task beside the holder: a session, a harness and
// a machine. They are identifiers — never content — and each comes from the
// first source that names it: the three headers of a request — a remote
// client's own, or the bridge's, set from the environment `capsa mcp` was
// given —, the client the transport introduces itself as, and last the call's
// own parameters.
const (
	// HeaderSession, HeaderHarness and HeaderMachine are sent on every
	// request: by a remote client (a static header of its configuration), and
	// by the bridge, from CAPSA_SESSION, CAPSA_HARNESS and CAPSA_MACHINE.
	// A static value is the same for every session of that client: one per
	// session is the harness's own to send.
	HeaderSession = hub.HeaderSession
	HeaderHarness = hub.HeaderHarness
	HeaderMachine = hub.HeaderMachine
)

// headerCaller is the three headers of a request: a remote client's, or the
// bridge's.
func headerCaller(r *http.Request) service.Caller {
	return service.Caller{
		Session: r.Header.Get(HeaderSession),
		Harness: r.Header.Get(HeaderHarness),
		Machine: r.Header.Get(HeaderMachine),
	}
}

// namedHarness is how the client introduced itself: name@version — the handshake's clientInfo over stdio,
// and over the stateless HTTP transport the clientInfo the revision puts in the request's _meta
// (2026-07-28, SEP-2575); unknown when the client sends none. Nothing is guessed from another request.
func namedHarness(req *gomcp.CallToolRequest) string {
	ss, _ := req.GetSession().(*gomcp.ServerSession)
	if ss == nil {
		return ""
	}
	init := ss.InitializeParams()
	if init == nil || init.ClientInfo == nil || init.ClientInfo.Name == "" {
		return ""
	}
	name := init.ClientInfo.Name
	if v := init.ClientInfo.Version; v != "" {
		name += "@" + v
	}
	return name
}

// caller is the context of a claim carrying who is calling: what the transport knows (the headers,
// then the client's own name), and what the call names of what the transport
// left empty. Only a parameter's own value is refused: one outside the grammar is invalid,
// for the caller chose it.
func (s *Server) caller(ctx context.Context, req *gomcp.CallToolRequest, session, harness, machine string) (context.Context, error) {
	c := service.CallerOf(ctx)
	if c.Harness == "" {
		c.Harness = namedHarness(req)
	}
	for _, id := range []struct {
		name, value string
		dst         *string
	}{
		{"session", session, &c.Session},
		{"harness", harness, &c.Harness},
		{"machine", machine, &c.Machine},
	} {
		if id.value == "" {
			continue
		}
		if !store.ValidLeaseIdent(id.value) {
			return ctx, fmt.Errorf("%s is an identifier: 1 to 100 characters of letters, digits, . _ @ : -", id.name)
		}
		if *id.dst == "" {
			*id.dst = id.value
		}
	}
	return service.WithCaller(ctx, c), nil
}
