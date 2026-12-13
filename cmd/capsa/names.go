package main

// The names the commands share: the product's, the bridge's, a client entry's transports and the loopback's.

const serverName = "capsa"

const mcpCommand = "mcp"

const (
	transportHTTP  = "http"
	transportStdio = "stdio"
)

// httpScheme and httpsScheme are the schemes of a server's address.
const (
	httpScheme  = "http"
	httpsScheme = "https"
)

// loopbackHost is what a wildcard bound reads as in an address handed out.
const loopbackHost = "127.0.0.1"
