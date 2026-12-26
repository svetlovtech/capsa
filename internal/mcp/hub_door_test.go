package mcp

// The hub against the real door: the server's own handler under the bearer on an httptest.Server,
// the fixture stored. These need the test server; the hub's tests without one, which run on the
// three systems, are in the hub's package (internal/mcp/hub/hub_test.go); this starts the hub by the harness
// of stdio_test.go.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The hub's own tools/list to a server carries what a client of the revision sends — the protocol
// version in _meta — which the door asks of every request: without it the door answers -32602, and
// the catalog would be empty. With one server every tool is the door's own, as it came.
func TestHubCatalogIsTheDoors(t *testing.T) {
	f := newFixture(t)
	direct, address := f.door(t, f.plain[tokenWriter])
	status, listed := direct.request("tools/list", "")
	require.Equal(t, http.StatusOK, status)
	var door struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(listed), &door))
	require.NotEmpty(t, door.Result.Tools)

	s := startHub(t, HubServer{Name: "work", URL: address, Token: f.plain[tokenWriter]})
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var hub struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(s.out.await(t, 1)[0]), &hub))
	assert.Equal(t, door.Result.Tools, hub.Result.Tools, "every tool as the door listed it")
	require.NoError(t, s.end())
}
