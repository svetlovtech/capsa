package hub

// What the door keeps by name: the byte budget's default and its fitting of rows, and the three
// headers of who is working. Each is declared here, read by the hub and the bridge, and
// internal/mcp holds it under the same name — a const, a forwarder and consts of its own over these.
//
// The measure of the budget is the encoded size, because encoding grows a text: a newline is two
// bytes as JSON, a quote two, and <, > and & become six.

import "github.com/svetlovtech/capsa/sdk"

const (
	// DefaultMaxResultBytes is the byte budget of an answer when CAPSA_MCP_MAX_RESULT_BYTES is not set.
	DefaultMaxResultBytes = 32 << 10

	// MaxRequestBytes is the largest line of stdin the bridge and the hub read. It is the door's
	// own bound for a request body: a message the server would refuse is refused here, in the
	// hub's words, and a line over it is dropped up to its newline, never buffered whole.
	// internal/mcp keeps the number under its own name, as it keeps DefaultMaxResultBytes.
	MaxRequestBytes = 4 << 20

	// HeaderSession, HeaderHarness and HeaderMachine are sent on every request: by a remote client
	// (a static header of its configuration), and by the bridge, from CAPSA_SESSION, CAPSA_HARNESS
	// and CAPSA_MACHINE. A static value is the same for every session of that client: one per
	// session is the harness's own to send.
	HeaderSession = "X-Capsa-Session"
	HeaderHarness = "X-Capsa-Harness"
	HeaderMachine = "X-Capsa-Machine"
)

// jsonBytes is the size of v as the JSON an answer carries — sdk.JSONBytes, the one definition: a value
// that does not encode fits nothing, under every budget a configuration permits.
func jsonBytes(v any) int { return sdk.JSONBytes(v) }

// FitRowsTo is the fitting of rows under a byte budget given — the hub's is not a Server's, and a plugin's handler has the
// budget through the Door and no server. Nothing else is read of the budget: a caller with one and no server
// fits its rows here. The rows are fitted, never the envelope: an answer whose empty build is over maxBytes
// is returned empty, and the caller refuses that case before it fits — naming the budget.
func FitRowsTo[T any](maxBytes int, rows []T, build func([]T) any) []T {
	fits := func(v any) bool { return sdk.FitsBudget(v, maxBytes) }
	if fits(build(rows)) {
		return rows
	}
	lo, hi := 0, len(rows) // the answer only grows with the row count
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fits(build(rows[:mid])) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return rows[:lo]
}
