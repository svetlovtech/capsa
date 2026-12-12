package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A base under an owner's hand: the lines of /api/admin alone by which an owner of a base manages it — its
// record, its deletion, its members and the tokens restricted to it. Each is a console's line whose bearer's
// scope is the admin scope, and inside the gate stands the door owning: who the caller is on the base. The bounds
// are the service's, each decided before anything is written (internal/service/members.go); the answers are
// objects of identifiers alone — never a hash, a token's value or a password.

// standingKey carries, from the door owning to the handler, who the caller is on the base the route names.
type standingKey struct{}

// owning is the door of an owner's line, inside the gate: an owner of the base the route names or an
// administrator — a bearer of the admin scope, an administrator's session — goes through, and the standing goes
// to the handler with the request; a member at read or at write is 403, naming the level the line asks for. A
// session's cookie was held to the base by the gate, which answers 404 for one the member is not given; a
// bearer's base is asked here: unknown, or outside a restricted token's list, is 404, as on every line.
func (h *Handler) owning(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slug := r.PathValue("slug")
		by := service.StandingOf(adminToken(r), bearer.SessionOf(r.Context()), slug)
		if by == service.BelowOwner {
			httpx.WriteError(w, http.StatusForbidden, fmt.Sprintf("the management of a base is an owner's and an administrator's: this caller is a member of it below %q", service.LevelOwner))
			return
		}
		if by == service.Administrator {
			if err := h.existingBundle(r, slug); err != nil {
				respond(w, nil, err)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), standingKey{}, by)))
	})
}

// standingOf answers who the caller was found to be on the base the route names: the door owning's answer. On a
// line without that door nobody was asked, and it is BelowOwner: the service refuses the management there.
func standingOf(r *http.Request) service.Standing {
	by, _ := r.Context().Value(standingKey{}).(service.Standing)
	return by
}

// membersView is the listing of a base's members.
type membersView struct {
	Members []store.Member `json:"members"`
}

// bundleMembers answers the members of the base — every user given it, with the level and the tool groups of the
// grant — in login order.
func (h *Handler) bundleMembers(w http.ResponseWriter, r *http.Request) {
	members, err := h.svc.BundleMembers(r.Context(), r.PathValue("slug"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	if members == nil {
		members = []store.Member{} // an empty list, never a null one
	}
	respond(w, membersView{Members: members}, nil)
}

// memberBody is the body that gives or changes a member's grant: the level, and the tool groups where the grant
// does not name every group.
type memberBody struct {
	Level  string   `json:"level"`
	Groups []string `json:"groups"`
}

// putMember gives or changes the grant of one user on the base — at read or at write under an owner's hand, at
// owner under an administrator's — and answers the member as stored.
func (h *Handler) putMember(w http.ResponseWriter, r *http.Request) {
	var req memberBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	member, err := h.svc.SetMemberGrant(r.Context(), adminActor(r), r.PathValue("slug"), r.PathValue(keyLogin), req.Level, req.Groups, standingOf(r))
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, member, nil)
}

// memberRemovedView is the answer of a take-off: the user and the base.
type memberRemovedView struct {
	Login   string `json:"login"`
	Removed string `json:"removed"`
}

// removeMember takes one user off the base.
func (h *Handler) removeMember(w http.ResponseWriter, r *http.Request) {
	login, slug := r.PathValue(keyLogin), r.PathValue("slug")
	if err := h.svc.RemoveMember(r.Context(), adminActor(r), slug, login, standingOf(r)); err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, memberRemovedView{Login: typedLogin(login), Removed: slug}, nil)
}

// bundlePatchBody is the body that changes a base's record: the title and the description, each left as it
// stands where absent. The slug is never changed: it is the record's key.
type bundlePatchBody struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
}

// bundleRecordView is a base's record, as the change answers it.
type bundleRecordView struct {
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// patchBundle changes the title and the description of the base as they are given.
func (h *Handler) patchBundle(w http.ResponseWriter, r *http.Request) {
	var req bundlePatchBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	b, err := h.svc.UpdateBundle(r.Context(), adminActor(r), r.PathValue("slug"), req.Title, req.Description, standingOf(r))
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, bundleRecordView{Slug: b.Slug, Title: b.Title, Description: b.Description}, nil)
}

// bundleTokensView is the listing of the tokens restricted to one base alone.
type bundleTokensView struct {
	Tokens []tokenView `json:"tokens"`
}

// bundleTokens answers the live tokens restricted to the base alone, in name order, as GET /tokens shows a token.
// An owner revokes nobody's token: a token is its account's and an administrator's to revoke (DELETE /tokens/{id}).
func (h *Handler) bundleTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := h.svc.BundleTokens(r.Context(), r.PathValue("slug"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, bundleTokensView{Tokens: tokenViews(tokens)}, nil)
}
