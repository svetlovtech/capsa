package capsa

import _ "embed"

// The two Compose files as this binary ships them, embedded here because the
// directive go:embed cannot name a parent directory. They are the repository's
// files, not copies: compose_test.go reads them as one.
var (
	//go:embed docker-compose.yml
	ComposeYAML string

	//go:embed docker-compose.host.yml
	ComposeHostYAML string
)
