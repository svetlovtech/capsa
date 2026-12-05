package mcp

import (
	"context"
	"fmt"
	"net/http"
	"os"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A lease names who holds a task beside the holder: a session, a harness and
// a machine (P3c). They are identifiers — never content — and each comes
// from the first source that names it: a remote client's three headers, the
// environment a stdio server (capsa mcp) was given, the client the transport
// introduces itself as, and last the call's own parameters.
const (
	// HeaderSession, HeaderHarness and HeaderMachine are what a remote
	// client sends on every request (a static header of its configuration).
	// A static value is the same for every session of that client: one per
	// session is the harness's own to send.
	HeaderSession = "X-Capsa-Session"
	HeaderHarness = "X-Capsa-Harness"
	HeaderMachine = "X-Capsa-Machine"
)

// headerCaller is the three headers of a remote client's request.
func headerCaller(r *http.Request) service.Caller {
	return service.Caller{
		Session: r.Header.Get(HeaderSession),
		Harness: r.Header.Get(HeaderHarness),
		Machine: r.Header.Get(HeaderMachine),
	}
}

// envCaller is the environment a stdio server was given: it is a process of
// the harness's, so CAPSA_SESSION, CAPSA_HARNESS and CAPSA_MACHINE are
// whatever the harness's configuration or its shell holds. Not settings of
// the server: they name a caller, and capsa serve never reads them.
func envCaller() service.Caller {
	return service.Caller{
		Session: os.Getenv("CAPSA_SESSION"),
		Harness: os.Getenv("CAPSA_HARNESS"),
		Machine: os.Getenv("CAPSA_MACHINE"),
	}
}

// namedHarness is how the client introduced itself: name@version. Over stdio
// that is the handshake's clientInfo; over the stateless HTTP transport a
// request carries no session of its own, and it is the clientInfo the
// revision puts in the request's _meta (2026-07-28, SEP-2575) — unknown when
// the client sends none. Nothing is guessed from another request.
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

// caller is the context of a claim carrying who is calling: what the
// transport knows (the context — the headers — then the environment of a
// stdio server, then the client's own name), and what the call names of what
// the transport left empty. Only a parameter's own value is refused: one
// outside the grammar is invalid, for the caller chose it.
func (s *Server) caller(ctx context.Context, req *gomcp.CallToolRequest, in *taskClaimInput) (context.Context, error) {
	c := service.CallerOf(ctx)
	s.mu.Lock()
	env := s.env
	s.mu.Unlock()
	if c.Session == "" {
		c.Session = env.Session
	}
	if c.Machine == "" {
		c.Machine = env.Machine
	}
	if c.Harness == "" {
		c.Harness = env.Harness
	}
	if c.Harness == "" {
		c.Harness = namedHarness(req)
	}
	for _, id := range []struct {
		name, value string
		dst         *string
	}{
		{"session", in.Session, &c.Session},
		{"harness", in.Harness, &c.Harness},
		{"machine", in.Machine, &c.Machine},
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
