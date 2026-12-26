package bearer

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// SessionCookie is the name of the cookie a console session rides: HttpOnly, admitted by the admin API alone,
// from the console's own origin over loopback. /mcp keeps Wrap and never reads a cookie.
const SessionCookie = "capsa_session"

// WrapAdmin is the gate of the admin API alone. A bearer goes through Wrap exactly as on /mcp, exempt from the
// origin check. A session cookie is admitted through the sessions given as a token with the admin scope when it comes
// from the console's own origin (SameOrigin; else 403, the session untouched) and from loopback (Loopback): a session
// that ran out or belongs to a disabled user is 401 with the cookie cleared, and a store that fails is 503. A request
// with neither is Wrap's own 401.
//
// The session's token is the request's: it is built with the route's base in view. A route naming a base
// (`{slug}` in its path) gets the member's level on it — no grant: 404, as an unknown base, the session
// standing; a level below the route's scope: 403 naming the scope, as a token's. A route naming none gets the
// union of the member's grants. An admin's session answers the admin scope on every route. The session is read
// at every request, so a level changed is seen at the next one.
func WrapAdmin(tokens authenticator, console sessions, scope string, next http.Handler) http.Handler {
	return WrapAdminAs(tokens, console, scope, scope, next)
}

// WrapAdminAs is WrapAdmin with a scope of the session's own. A bearer is held to scope, as on every route of the
// admin API: a token's routes do not change. A session's cookie is held to sessionScope — the least a token needs
// for that route today, and none at all for the console's own routes — except that a session of an admin answers the
// admin scope, as it always did: nothing changes for it. The refusals are WrapAdmin's.
func WrapAdminAs(tokens authenticator, console sessions, scope, sessionScope string, next http.Handler) http.Handler {
	return sessionGate(console, sessionScope, Wrap(tokens, scope, next), next)
}

// WrapAdminEither is WrapAdminAs for a line of the console alone, which names a scope of its own — read or
// write. A bearer is held to own or to the admin scope, as on every route of the admin API: a token of that
// scope reaches the line, and an administrator's token keeps it. A bearer with neither is refused naming own.
// A session's cookie is held to sessionScope, as there. The refusals are WrapAdmin's.
func WrapAdminEither(tokens authenticator, console sessions, own, sessionScope string, next http.Handler) http.Handler {
	asBearer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := authenticate(tokens, w, r)
		if !ok {
			return
		}
		scope := own
		if tok.HasScope(store.ScopeAdmin) {
			scope = store.ScopeAdmin
		}
		serve(w, r, tok, scope, next)
	})
	return sessionGate(console, sessionScope, asBearer, next)
}

// sessionGate is the gate of the admin API around asBearer — the bearer's own gate, next inside it —: a request
// with an Authorization header, or without a session's cookie, is the bearer's; a cookie is the session's, read
// at the request.
func sessionGate(console sessions, sessionScope string, asBearer, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			asBearer.ServeHTTP(w, r)
			return
		}
		cookie, err := r.Cookie(SessionCookie)
		if err != nil || cookie.Value == "" {
			asBearer.ServeHTTP(w, r)
			return
		}
		if !SameOrigin(r) {
			writeError(w, http.StatusForbidden, "a session cookie is accepted from the console's own origin only")
			return
		}
		if !Loopback(r) {
			writeError(w, http.StatusUnauthorized, "a session cookie is accepted from loopback only")
			return
		}
		tok, sess, err := console.SessionOn(r.Context(), cookie.Value, r.PathValue("slug"))
		switch {
		case err == nil:
		case errors.Is(err, service.ErrNoBundle):
			// A base the member is not given: as an unknown one. The session stands — it is not what failed.
			writeError(w, http.StatusNotFound, err.Error())
			return
		case errors.Is(err, service.ErrNotFound), errors.Is(err, service.ErrUserDisabled):
			ClearSessionCookie(w, r)
			writeError(w, http.StatusUnauthorized, "no session, or the session ran out")
			return
		default:
			slog.Warn("capsa: session store unavailable", "error", err)
			writeError(w, http.StatusServiceUnavailable, "Session storage is unavailable, try again later")
			return
		}
		serve(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)), tok, scopeOfSession(tok, sessionScope), next)
	})
}

// scopeOfSession is the scope a session's cookie is held to on a route: an admin's is the admin scope alone, as
// on every route; any other session takes the route's own.
func scopeOfSession(tok *store.Token, own string) string {
	if tok.HasScope(store.ScopeAdmin) {
		return store.ScopeAdmin
	}
	return own
}

// SameOrigin tells whether r comes from the console's own origin: `Sec-Fetch-Site` is `same-origin` or `none`, or
// a request without that header has `Origin` whose host is the console's (`Host`). Anything else is refused: `same-site`
// is a sibling on the same registrable domain, which SameSite=Strict does not stop; no header at all is not a browser,
// and scripts have bearer tokens.
func SameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// Loopback tells whether the request's peer is loopback (127.0.0.0/8, ::1): the TCP peer and nothing a header says,
// so behind the operator's proxy every request is the proxy's. An address that is not an IP is not loopback.
func Loopback(r *http.Request) bool {
	addr, err := netip.ParseAddr(Peer(r))
	return err == nil && addr.IsLoopback()
}

// LoopbackName tells whether a host names loopback: `localhost` in any case, or an address net.ParseIP says is
// loopback (127.0.0.0/8, ::1, and the IPv4 that ::ffff:127.0.0.1 carries). It is the one definition of a loopback
// name: the gate of the loopback-only routes, the server's line at its start and the warning of `capsa token
// create` stand on it. The host comes without its port.
func LoopbackName(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// LoopbackHost tells whether the request's Host names loopback: LoopbackName on the host without its port. No Host,
// or one that does not parse, does not. The routes that answer a loopback peer alone answer it under a loopback host
// alone too: a site on another name that resolves to loopback would be served the console, and the login's origin
// check compares that name with itself.
func LoopbackHost(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return LoopbackName(host)
}

// Peer is the host of the request's peer: the TCP peer, never a header, since a forwarded address is whoever sent
// it. The login's throttle counts a caller by ClientAddr: this, or behind a trusted proxy the address its
// X-Forwarded-For names.
func Peer(r *http.Request) string {
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host
}

// LoopbackOnly answers 404 to a peer that is not loopback and to a loopback peer that names another host, before
// next runs: the console, its files and the routes of the login are nobody's from outside, nor under another site's
// name. The answer is the mux's own not-found, so a peer from outside cannot tell a hidden route from one that is not
// there. The route is mounted with MountLoopbackOnly, whose twin puts the other methods behind this gate too;
// LoopbackOnly itself tells nobody of a refusal.
func LoopbackOnly(next http.Handler) http.Handler {
	return refusedOutside(nil, "", next)
}

// refusedOutside is the gate of every loopback-only route: the peer, then the host the request names.
func refusedOutside(onRefusal Observer, route string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if Loopback(r) && LoopbackHost(r) {
			next.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
		if onRefusal != nil {
			onRefusal(Refusal{Peer: Peer(r), Route: route, ByHost: Loopback(r)})
		}
	})
}

// SetSessionCookie writes the session's token into the cookie: HttpOnly, SameSite=Strict, Path=/, for ttl, which is
// absolute and not renewed by use. Secure is set only when the request says it came over TLS (X-Forwarded-Proto:
// https): behind a tunnel that does not say it, the cookie must still be sent.
func SetSessionCookie(w http.ResponseWriter, r *http.Request, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is the proxy's word (X-Forwarded-Proto), not a constant: behind a tunnel that does not say it the cookie must still be sent
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(ttl / time.Second),
		HttpOnly: true,
		Secure:   overTLS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

// ClearSessionCookie tells the browser to drop the cookie.
func ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is the proxy's word (X-Forwarded-Proto), not a constant: behind a tunnel that does not say it the cookie must still be sent
		Name:     SessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   overTLS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

// overTLS reads what the proxy says of the request's scheme; the first of the list is the client's own.
func overTLS(r *http.Request) bool {
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}
