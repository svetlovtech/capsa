package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The users of the console over the admin API: the command line's six calls in their HTTP form, for the console's
// screen. Each is one call of the service — the audit rows and the refusals are the command line's, decided
// once, in the service — and each is the installation's: an administrator's session or a bearer of the admin
// scope over the whole installation — one restricted to a base is refused before anything is read, as on every
// route of the whole installation — and nobody else (docs/roles.md). A password is read from the body and reaches no log line, no error and
// no answer: the journal keeps a route's pattern and a status, never a body.

// userView is a user as the routes answer them — never a hash. The bases are the user's grants, each with its
// level and the tool groups it names, as GET /me answers them: absent where it names every group.
type userView struct {
	Login      string          `json:"login"`
	Role       string          `json:"role"`
	Bases      []service.Grant `json:"bases"`
	CreatedAt  time.Time       `json:"created_at"`
	DisabledAt *time.Time      `json:"disabled_at,omitempty"`
}

func viewOfUser(u *store.User) userView {
	v := userView{Login: u.Login, Role: u.Role, Bases: []service.Grant{}, CreatedAt: u.CreatedAt, DisabledAt: u.DisabledAt}
	for _, g := range u.Bundles {
		v.Bases = append(v.Bases, service.Grant{Slug: g.Slug, Level: g.Level, Groups: g.Groups})
	}
	return v
}

// usersView is the listing's answer.
type usersView struct {
	Users []userView `json:"users"`
}

// userCreateBody is the body that makes a user: a login, a password, a role and the bases they are given, each
// as the command line takes it — a slug, `slug:level` or `slug:level:groups`.
type userCreateBody struct {
	Login    string   `json:"login"`
	Password string   `json:"password"`
	Role     string   `json:"role"`
	Bundles  []string `json:"bundles"`
}

// userPasswordBody is the body that replaces a password.
type userPasswordBody struct {
	Password string `json:"password"`
}

// userPasswordView is the password route's answer: what changed and how many sessions ended — never the password.
type userPasswordView struct {
	Login         string `json:"login"`
	Password      string `json:"password"`
	SessionsEnded int    `json:"sessions_ended"`
}

// userRoleBody is the body that sets a role.
type userRoleBody struct {
	Role string `json:"role"`
}

// userBundlesBody is the body that replaces the bases a user is given.
type userBundlesBody struct {
	Bundles []string `json:"bundles"`
}

// userDisabledBody is the door: true closes it, false opens it.
type userDisabledBody struct {
	Disabled bool `json:"disabled"`
}

// userDoorView is the door's answer: the user's login, the state set and — on closing — how many sessions went.
type userDoorView struct {
	Login         string `json:"login"`
	Disabled      bool   `json:"disabled"`
	SessionsEnded int    `json:"sessions_ended,omitempty"`
}

// userRoleView is the role route's answer: the user's login and the role set.
type userRoleView struct {
	Login string `json:"login"`
	Role  string `json:"role"`
}

// userBundlesView is the bundles route's answer: the user's login and the list as stored, in slug order.
type userBundlesView struct {
	Login   string   `json:"login"`
	Bundles []string `json:"bundles"`
}

// listUsers answers every user, in login order.
func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	users, err := h.svc.Console().ListUsers(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	out := make([]userView, 0, len(users))
	for i := range users {
		out = append(out, viewOfUser(&users[i]))
	}
	respond(w, usersView{Users: out}, nil)
}

// createUser makes a user; 201. A password outside its bounds is refused before it is hashed, and the answer
// never carries it.
func (h *Handler) createUser(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req userCreateBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	u, err := h.svc.Console().AddUserAs(r.Context(), adminActor(r), req.Login, req.Password, req.Role, req.Bundles)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, viewOfUser(u))
}

// userPassword replaces a user's password and ends their sessions, as `capsa user passwd` does.
func (h *Handler) userPassword(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req userPasswordBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	login := r.PathValue(keyLogin)
	n, err := h.svc.Console().SetUserPassword(r.Context(), adminActor(r), login, req.Password, false)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, userPasswordView{Login: typedLogin(login), Password: "replaced", SessionsEnded: n})
}

// userRole sets a user's role: the last admin who can sign in is never demoted, and a user is made only where a
// base is given — the service's refusals.
func (h *Handler) userRole(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req userRoleBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	login := r.PathValue(keyLogin)
	if err := h.svc.Console().SetUserRole(r.Context(), adminActor(r), login, req.Role); err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, userRoleView{Login: typedLogin(login), Role: req.Role})
}

// userBundles replaces the bases a user is given, each at a level and with the tool groups they may use there,
// as `capsa user bundles` does; the answer is the list as stored, in slug order.
func (h *Handler) userBundles(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req userBundlesBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	login := r.PathValue(keyLogin)
	if err := h.svc.Console().SetUserBundles(r.Context(), adminActor(r), login, req.Bundles); err != nil {
		respond(w, nil, err)
		return
	}
	grants, err := h.svc.Console().UserGrants(r.Context(), login)
	if err != nil {
		respond(w, nil, err)
		return
	}
	names := make([]string, 0, len(grants))
	for _, g := range grants {
		names = append(names, g.String())
	}
	httpx.WriteJSON(w, http.StatusOK, userBundlesView{Login: typedLogin(login), Bundles: names})
}

// userDisabled closes a user's door — their sessions go in the same call — or opens it again. The door of the
// last admin who can sign in is never closed: the service's refusal.
func (h *Handler) userDisabled(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req userDisabledBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	login := r.PathValue(keyLogin)
	n, err := h.svc.Console().SetUserDisabled(r.Context(), adminActor(r), login, req.Disabled)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, userDoorView{Login: typedLogin(login), Disabled: req.Disabled, SessionsEnded: n})
}

// typedLogin is the login as the service stores it and the answers name it.
func typedLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }
