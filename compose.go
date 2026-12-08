package capsa

import _ "embed"

// The two Compose files as this binary ships them: docker-compose.yml —
// capsa on its own HelixDB server, from the published image — and
// docker-compose.host.yml, used beside it: the server on the host's network,
// so the console answers a browser on the host. They are embedded here
// because a go:embed cannot name a parent directory and cmd/capsa imports
// this package already; `capsa init` writes the two into a home. They are the
// repository's files, not copies of them: compose_test.go reads them as one.
var (
	//go:embed docker-compose.yml
	ComposeYAML string

	//go:embed docker-compose.host.yml
	ComposeHostYAML string
)
