package bearer

import (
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

// The console's session. A person signs in on the
// admin API and gets a session in an HttpOnly cookie; the admin API alone
// admits that cookie, and only to a request from the console's own origin
// over loopback. /mcp keeps Wrap and never reads a cookie: a test pins it.

// SessionCookie is the name of the cookie a console session rides.
const SessionCookie = "capsa_session"

// WrapAdmin is the gate of the admin API alone. A request that carries an
// Authorization header goes through Wrap exactly as on /mcp — a bearer is
// exempt from the origin check, since it rides no cookie. A request with no
// Authorization header that carries the session cookie is admitted through
// svc.SessionToken as a token with the admin scope, when it comes from the
// console's own origin (SameOrigin; else 403, the session untouched) and
// from loopback (Loopback): a session that ran out, or one of a disabled
// user, is 401 with the cookie cleared; a store that fails is 503, as for a
// token. A request with neither is Wrap's own 401. The scope is asked of a
// session as of a token.
func WrapAdmin(svc *service.Service, scope string, next http.Handler) http.Handler {
	asBearer := Wrap(svc, scope, next)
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
		tok, err := svc.SessionToken(r.Context(), cookie.Value)
		switch {
		case err == nil:
		case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrUserDisabled):
			ClearSessionCookie(w, r)
			writeError(w, http.StatusUnauthorized, "no session, or the session ran out")
			return
		default:
			slog.Warn("capsa: session store unavailable", "error", err)
			writeError(w, http.StatusServiceUnavailable, "Session storage is unavailable, try again later")
			return
		}
		serve(w, r, tok, scope, next)
	})
}

// SameOrigin tells whether r comes from the console's own origin. A browser
// names its site on every request that carries one: `Sec-Fetch-Site` is
// `same-origin`, or `none` — an address typed, a bookmark, no site at all.
// A request without that header is judged by `Origin`: its host must be the
// console's (`Host`). Anything else — `cross-site`, `same-site` (a sibling
// on the same registrable domain, which SameSite=Strict does not stop), a
// foreign Origin, `null`, or no header at all, which is not a browser — is
// refused: a script has no origin, and scripts have bearer tokens.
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

// Loopback tells whether the request's peer is loopback: 127.0.0.0/8 or
// ::1. The peer is the TCP peer and nothing a header says: behind the
// operator's proxy every request is the proxy's, from loopback. An address
// that is not an IP — a unix socket, nothing — is not loopback.
func Loopback(r *http.Request) bool {
	addr, err := netip.ParseAddr(Peer(r))
	return err == nil && addr.IsLoopback()
}

// Peer is the host of the request's peer: the TCP peer, never a header —
// a forwarded address is whoever sent it. The login's throttle counts a
// caller by it; behind the operator's proxy every browser is the proxy's,
// one peer.
func Peer(r *http.Request) string {
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host
}

// LoopbackOnly answers 404 to a peer that is not loopback, before next runs:
// the console, its files and the routes of the login are nobody's from
// outside. capsa binds loopback by default; bound wider by mistake, these
// are still not reached. The answer is the mux's own not-found — the same
// status, body and Content-Type an unknown path gets — so a peer from
// outside cannot tell a hidden route from one that is not there. The route
// is mounted with MountLoopbackOnly, whose twin puts the other methods
// behind this gate too. LoopbackOnly tells nobody of a refusal;
// MountLoopbackOnly is given the server's Observer (RefusalLog).
func LoopbackOnly(next http.Handler) http.Handler {
	return refusedOutside(nil, "", next)
}

// refusedOutside is the gate of the loopback-only routes, telling onRefusal
// — when it is not nil — of each refusal with the route's name, after the
// answer is written.
func refusedOutside(onRefusal Observer, route string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !Loopback(r) {
			http.NotFound(w, r)
			if onRefusal != nil {
				onRefusal(Refusal{Peer: Peer(r), Route: route})
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// SetSessionCookie writes the session's token into the cookie: HttpOnly,
// SameSite=Strict, Path=/, for ttl — absolute, not renewed by use. Secure
// is set when the request says it came over TLS (`X-Forwarded-Proto:
// https`, the operator's proxy on loopback) and not otherwise: behind a
// tunnel that does not say it, the cookie must still be sent.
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

// overTLS reads what the proxy in front of capsa says of the request's
// scheme: the first of the list is the client's own.
func overTLS(r *http.Request) bool {
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}
