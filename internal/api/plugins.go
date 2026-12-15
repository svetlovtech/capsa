package api

import (
	"encoding/json"
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
)

// The plugins, of the admin API alone (docs/plugins.md): what is on, and turning one. Both are of the
// whole installation — 403 to a bundle-restricted token — and both take the admin scope, as every
// route of the admin API does: an administrator turns a plugin.

// pluginsView is GET /plugins' answer: every plugin's status, in the registry's order.
type pluginsView struct {
	Plugins []service.PluginStatus `json:"plugins"`
}

// pluginBody is what PUT /plugins/{id} takes: whether the plugin is on. Absent is not a shape.
type pluginBody struct {
	Enabled *bool `json:"enabled"`
}

// pluginBodyMax bounds the body of a PUT: a boolean is a few bytes.
const pluginBodyMax = 4096

// listPlugins answers the plugins' statuses.
func (h *Handler) listPlugins(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	statuses, err := h.svc.Plugins(r.Context())
	respond(w, pluginsView{Plugins: statuses}, err)
}

// setPlugin turns a plugin by the console's hand and answers its status. The body is
// {"enabled": true} or {"enabled": false}; any other shape is 400, before the service is asked.
func (h *Handler) setPlugin(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var body pluginBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, pluginBodyMax))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Enabled == nil {
		httpx.WriteError(w, http.StatusBadRequest, `the body is {"enabled": true} or {"enabled": false}`)
		return
	}
	status, err := h.svc.SetPlugin(r.Context(), adminActor(r), r.PathValue("id"), *body.Enabled)
	respond(w, status, err)
}

// pluginOff answers the plugin that owns a tool group when it is off: the group's routes are gone
// while it is. A group no plugin owns is never off.
func (h *Handler) pluginOff(group string) (plugin.Info, bool) {
	if h.svc == nil {
		return plugin.Info{}, false
	}
	owner, ok := h.svc.PluginOfGroup(group)
	if !ok || h.svc.PluginOn(owner.ID) {
		return plugin.Info{}, false
	}
	return owner, true
}

// pluginsDoor is the door of the plugins: a line whose group belongs to a plugin that is off
// answers 404 naming the plugin — the feature is gone, as a route that never was. It stands inside
// the recorder, so the refused call is a row of the journal, and before the door of the groups:
// 403 is the group's, 404 is the plugin's.
func (h *Handler) pluginsDoor(group string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if owner, off := h.pluginOff(group); off { //nolint:contextcheck // the plugins' state is held in memory: no table is read for a request
			httpx.WriteError(w, http.StatusNotFound, "the "+owner.ID+" plugin is off")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// pluginsOn is the ids of the plugins that are on, in the registry's order: what a session of the
// console is told its sections stand on.
func (h *Handler) pluginsOn() []string {
	on := []string{}
	for _, p := range plugin.All {
		if h.svc.PluginOn(p.ID) {
			on = append(on, p.ID)
		}
	}
	return on
}
