package bearer

import (
	"net/http"

	"github.com/svetlovtech/capsa/internal/store"
)

// wrapAdmin is WrapAdminAs with the admin scope for the bearer and the session alike: the tests' door to the gate,
// as a route of the admin API that names one scope mounts it. Production goes by WrapAdminAs.
func wrapAdmin(tokens authenticator, console sessions, next http.Handler) http.Handler {
	return WrapAdminAs(tokens, console, store.ScopeAdmin, store.ScopeAdmin, next, nil)
}

// loopbackOnly is refusedOutside with no observer: the tests' door to the gate alone, as MountLoopbackOnly mounts a
// route behind it. It tells nobody of a refusal.
func loopbackOnly(next http.Handler) http.Handler {
	return refusedOutside(nil, "", next)
}
