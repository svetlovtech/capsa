module github.com/svetlovtech/capsa

go 1.27.0

toolchain go1.27.4

// v0.1.0 (2026-12-02) ran on a store that is gone and carried a document that
// was removed from the repository; its release and its tag were removed on
// 2026-12-05. The Go module proxy keeps what it has fetched, so it is retracted.
// v0.2.0 and v0.3.0 (2026-12-06 and 2026-12-07) were tagged before the
// repository's history was rewritten on 2026-12-07 — the working documents
// under docs/ left every commit — and their tags now point into the new
// history. The code is 0.3.1's ancestor; the trees the proxy keeps are not
// the repository's, so the two are retracted with the first.
retract (
	v0.3.0
	v0.2.0
	v0.1.0
)

require (
	github.com/google/jsonschema-go v0.4.3
	github.com/helixdb/helix-db/sdks/go v0.5.0
	github.com/joho/godotenv v1.5.1
	github.com/modelcontextprotocol/go-sdk v1.9.0
	github.com/spf13/cobra v1.10.2
	github.com/stretchr/testify v1.12.1
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/term v0.48.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/oauth2 v0.36.0 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/time v0.15.0 // indirect
	golang.org/x/tools v0.48.0 // indirect
)
