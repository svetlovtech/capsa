package api

import (
	"errors"
	"net/http"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The console's login: three routes outside the bearer — the way a person comes in. They answer a
// loopback peer under a loopback name in Host alone (404 to any other: access from outside is the
// operator's tunnel or proxy, never a port of capsa's) and the console's own origin alone (403 to any
// other: a cross-site page cannot spend a password, and a cookie is never read on a request another
// site made). The rest of the admin API admits a session cookie beside the bearer, through
// bearer.WrapAdmin.

// loginRequest is the body of POST /api/admin/login.
type loginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

// registerLogin mounts the routes of the login, outside the bearer. Each
// answer carries the JSON doors' two headers (httpx.NoStore), a refusal
// included, as on every route of the two APIs.
func (h *Handler) registerLogin(mux *http.ServeMux) {
	// The routes are mounted from the bearer's one list of loopback-only
	// routes: each goes behind LoopbackOnly with the twin of its pattern,
	// so from outside every method answers as an unknown path does — and
	// each refusal is the server's to log.
	bearer.MountLoopbackOnly(mux, bearer.RouteLogin, h.wrapped(httpx.NoStore(fromConsoleOrigin(h.login))), h.onRefusal)
	// The console's own two routes are behind no scope for a session: any live one, whatever the user's role.
	bearer.MountLoopbackOnly(mux, bearer.RouteLogout, h.wrapped(httpx.NoStore(bearer.WrapAdminAs(h.svc.Tokens(), h.svc.Console(), store.ScopeAdmin, "", http.HandlerFunc(h.logout), h.log()))), h.onRefusal)
	bearer.MountLoopbackOnly(mux, bearer.RouteMe, h.wrapped(httpx.NoStore(bearer.WrapAdminAs(h.svc.Tokens(), h.svc.Console(), store.ScopeAdmin, "", http.HandlerFunc(h.me), h.log()))), h.onRefusal)
}

// Trusting names the proxies whose X-Forwarded-For names the client to the login's throttle
// (CAPSA_TRUSTED_PROXIES). It is set before Register; a handler told nothing trusts nobody.
func (h *Handler) Trusting(trusted httpx.TrustedProxies) *Handler {
	h.trusted = trusted
	return h
}

// fromConsoleOrigin refuses a request that is not from the console's own
// origin: 403, and nothing is read, hashed or written.
func fromConsoleOrigin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !bearer.SameOrigin(r) {
			httpx.WriteError(w, http.StatusForbidden, "the login is accepted from the console's own origin only")
			return
		}
		next(w, r)
	})
}

// login signs a person in: 204 and the session's cookie. A login that does
// not open is 401 — the login unknown, the password wrong and the user
// disabled are one answer — and one that has spent its failures is 429: the
// user who mistyped four times is told to wait, not told the password is
// wrong. A user of role user given no bundle is 403, and the answer says so:
// the password was right, and the throttle counts nothing. The throttle counts
// the caller by bearer.ClientAddr: the peer of RemoteAddr, or — behind a proxy
// named in CAPSA_TRUSTED_PROXIES — the address its X-Forwarded-For names.
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	token, _, err := h.svc.Console().Login(r.Context(), req.Login, req.Password, bearer.ClientAddr(r, h.trusted))
	switch {
	case err == nil:
		bearer.SetSessionCookie(w, r, token, service.DefaultSessionTTL)
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, service.ErrLoginThrottled):
		w.Header().Set("Retry-After", "60")
		httpx.WriteError(w, http.StatusTooManyRequests, "too many failed logins; try again in a minute")
	case errors.Is(err, service.ErrBadLogin):
		httpx.WriteError(w, http.StatusUnauthorized, "the login or the password is wrong")
	case errors.Is(err, service.ErrUserNoBundle):
		// The password was right: the user is given no bundle, and the refusal names the cause and the way out.
		httpx.WriteError(w, http.StatusForbidden, err.Error())
	default:
		respond(w, nil, err)
	}
}

// logout ends the session the cookie carries — with its audit row — and
// clears the cookie: 204. A request with no session cookie (a bearer's) is
// 204 with the cookie cleared and nothing asked of the store. A store that
// fails answers 503 and the cookie stays: a session that may live on must
// not be forgotten by the browser.
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(bearer.SessionCookie)
	if err == nil && cookie.Value != "" {
		if err := h.svc.Console().Logout(r.Context(), cookie.Value); err != nil {
			if !errors.Is(err, service.ErrNotFound) {
				h.log().Warn("capsa: ending a session", "error", err)
				httpx.WriteError(w, http.StatusServiceUnavailable, "Session storage is unavailable, try again later")
				return
			}
		}
	}
	bearer.ClearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// meView is who the session belongs to: the console asks it first. The bases are the user's grants, each with
// its level on it — absent under one who holds none. The bases the session may see are GET /api/admin/bundles,
// which answers a member their bases alone, each with the caller's level.
type meView struct {
	Login string          `json:"login"`
	Role  string          `json:"role"`
	Bases []service.Grant `json:"bases,omitempty"`
	// Plugins is the ids of the plugins that are on, in the registry's order: the console draws a
	// section only when its plugin is among them.
	Plugins []string `json:"plugins"`
}

// me answers the login and the role of the session the cookie carries, a user's as an admin's. A bearer
// is not a login: 401 — the console's gate asks this route with the cookie alone.
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(bearer.SessionCookie)
	if err != nil || cookie.Value == "" {
		httpx.WriteError(w, http.StatusUnauthorized, "no session: a bearer token is not a login")
		return
	}
	u, err := h.svc.Console().UserOfSession(r.Context(), cookie.Value)
	switch {
	case err == nil:
	case errors.Is(err, service.ErrNotFound), errors.Is(err, service.ErrUserDisabled):
		// The session ended between the gate and here: as the gate answers.
		bearer.ClearSessionCookie(w, r)
		httpx.WriteError(w, http.StatusUnauthorized, "no session, or the session ran out")
	default:
		h.log().Warn("capsa: reading a session", "error", err)
		httpx.WriteError(w, http.StatusServiceUnavailable, "Session storage is unavailable, try again later")
	}
	if err != nil {
		return
	}
	bases := make([]service.Grant, 0, len(u.Bundles))
	for _, g := range u.Bundles {
		bases = append(bases, service.Grant{Slug: g.Slug, Level: g.Level, Groups: g.Groups})
	}
	httpx.WriteJSON(w, http.StatusOK, meView{Login: u.Login, Role: u.Role, Bases: bases, Plugins: h.pluginsOn()}) //nolint:contextcheck // the plugins' state is held in memory: no table is read for a request
}
