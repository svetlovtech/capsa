// The stdio bindings' names, kept at the door: `capsa mcp` (the bridge, one server) and `capsa hub`
// (several) are the package internal/mcp/hub, and every caller — the CLI, the tests — reads them here
// under the names it always did. A type is an alias, the error a var of the same value, a function a
// var over the hub's: nothing here is a second definition.

package mcp

import "github.com/svetlovtech/capsa/internal/mcp/hub"

// ServersFileEnv is the setting that names the hub's file of servers.
const ServersFileEnv = hub.ServersFileEnv

// ErrTokenRefused: the server refused the token in CAPSA_TOKEN — the bridge's own error, the same
// value, so errors.Is holds. The five functions are the hub's and the bridge's: called as before,
// they answer as before.
var (
	ErrTokenRefused = hub.ErrTokenRefused
	Hub             = hub.Hub
	Check           = hub.Check
	ReadHubServers  = hub.ReadHubServers
	NewHubLine      = hub.NewHubLine
	Bridge          = hub.Bridge
)

// The hub's types and the bridge's options as the door kept them: an alias is the same type.
type (
	HubOptions    = hub.HubOptions
	HubCheck      = hub.HubCheck
	HubFileError  = hub.HubFileError
	HubServer     = hub.HubServer
	HubLine       = hub.HubLine
	BridgeOptions = hub.BridgeOptions
)
