package eval

import (
	"errors"
	"fmt"
	"strings"
)

// The price of a session: the bytes of the answers a fixed sequence of calls makes — the start, a search,
// reads, and a task's handshakes for a curator — and the turns it takes. Quality is `eval run`'s; this is
// what an agent pays. The calls are made in process over the MCP server's own chain, every read inspected
// (nothing counted, no row), so the document is comparable between two builds on one stand.

// The session's profiles.
const (
	ProfileReader  = "reader"
	ProfileCurator = "curator"
)

// ParseProfile reads a profile's name.
func ParseProfile(s string) (string, error) {
	switch s {
	case ProfileReader, ProfileCurator:
		return s, nil
	}
	return "", fmt.Errorf("a profile is %s or %s", ProfileReader, ProfileCurator)
}

// A token's bytes, as an estimate: no tokenizer is run — OpenAI's own rule of thumb for English, and the
// figure the Russian text of a corpus of the product weighed. Hundredths, that the arithmetic stay whole.
const (
	bytesPerTokenEnglish = 360 // 3.6 bytes a token
	bytesPerTokenRussian = 220 // 2.2 bytes a token
)

// TokensEnglish estimates the tokens of size bytes of English.
func TokensEnglish(size int) int { return (size*100 + bytesPerTokenEnglish - 1) / bytesPerTokenEnglish }

// TokensRussian estimates the tokens of size bytes of Russian.
func TokensRussian(size int) int { return (size*100 + bytesPerTokenRussian - 1) / bytesPerTokenRussian }

// SessionTokens is the session's bytes in tokens, estimated for a text in English and for one in Russian.
type SessionTokens struct {
	English int `json:"english"`
	Russian int `json:"russian"`
}

// SessionCall is one call of the profile, a turn: the tool, its arguments as text, the outcome — `ok`, or
// the error an answer in error carries — and the bytes of its answer: the JSON a client reads, the first
// content's text, as the byte budget measures an answer.
type SessionCall struct {
	Tool   string `json:"tool"`
	Call   string `json:"call"`
	Status string `json:"status"`
	Bytes  int    `json:"bytes"`
}

// SessionProfile is the document `capsa eval session` writes: the calls in the order the profile makes
// them, the bytes of every answer, their sum, the turns and the tokens.
type SessionProfile struct {
	Profile string        `json:"profile"`
	Slug    string        `json:"slug"`
	Calls   []SessionCall `json:"calls"`
	// Bytes is the sum of the answers' bytes; Turns the calls — a call a turn.
	Bytes   int           `json:"bytes"`
	Turns   int           `json:"turns"`
	Tokens  SessionTokens `json:"tokens"`
	Search  SessionSearch `json:"search"`
	At      string        `json:"at"`
	Version string        `json:"version"`
	Commit  string        `json:"commit"`
	// Configuration is every setting as `capsa config show` prints it, secrets masked.
	Configuration map[string]string `json:"configuration"`
	// Note says what the tokens are: estimates, no tokenizer.
	Note string `json:"note"`
}

// SessionSearch is how the search answered: its mode and, when the vectors did not answer, why the words did.
type SessionSearch struct {
	Mode           string `json:"mode"`
	FallbackReason string `json:"fallback_reason,omitempty"`
}

// SessionNote is the document's note on its tokens.
const SessionNote = "tokens are estimates: the bytes over 3.6 a token for English and 2.2 for Russian — no tokenizer is run"

// ErrSessionNotComparable names a document the compare cannot set against another.
var ErrSessionNotComparable = errors.New("the sessions are not comparable")

// SumSessions sets the sums of a profile from its calls: the bytes, the turns and the tokens. The
// search's line is the caller's: a document stands as its calls make it.
func (p *SessionProfile) Sum() {
	p.Bytes = 0
	for _, c := range p.Calls {
		p.Bytes += c.Bytes
	}
	p.Turns = len(p.Calls)
	p.Tokens = SessionTokens{English: TokensEnglish(p.Bytes), Russian: TokensRussian(p.Bytes)}
	p.Note = SessionNote
}

// SessionDelta is one figure before and after: the two values and the difference in bytes, in calls and
// in per cent — a hundredths of the before's, empty when the before is nought.
type SessionDelta struct {
	Before  int `json:"before"`
	After   int `json:"after"`
	Delta   int `json:"delta"`
	PerCent int `json:"percent"`
}

// delta is the difference of after from before.
func delta(before, after int) SessionDelta {
	return SessionDelta{Before: before, After: after, Delta: after - before, PerCent: perHundred(after-before, before)}
}

// perHundred is delta as hundredths of before, to the nearest — away from nought at a half; 0 when before is.
func perHundred(delta, before int) int {
	if before == 0 {
		return 0
	}
	n := delta * 100
	if n < 0 {
		return -((-n + before/2) / before)
	}
	return (n + before/2) / before
}

// SessionComparison sets one profile against another: the calls two by two, the sums, and whether the
// bytes grew over the gate.
type SessionComparison struct {
	Before  string             `json:"before"`
	After   string             `json:"after"`
	Profile string             `json:"profile"`
	Slug    string             `json:"slug"`
	Calls   []SessionCallDelta `json:"calls"`
	Bytes   SessionDelta       `json:"bytes"`
	Turns   SessionDelta       `json:"turns"`
	Tokens  SessionTokensDelta `json:"tokens"`
	// Growth: the bytes grew by more than SessionGrowthPerCent of the before's. The exit code.
	Growth bool `json:"growth"`
}

// SessionCallDelta is one call's bytes before and after.
type SessionCallDelta struct {
	Tool    string `json:"tool"`
	Call    string `json:"call"`
	Before  int    `json:"before"`
	After   int    `json:"after"`
	Delta   int    `json:"delta"`
	PerCent int    `json:"percent"`
}

// SessionTokensDelta is the tokens' estimates before and after.
type SessionTokensDelta struct {
	English SessionDelta `json:"english"`
	Russian SessionDelta `json:"russian"`
}

// SessionGrowthPerCent is the most a session's bytes may grow by: a tenth.
const SessionGrowthPerCent = 10

// CompareSessions sets after against before. The two are one profile of one bundle, call for call — a
// sequence another build's command made is not set against this one's: ErrSessionNotComparable names
// the first difference.
func CompareSessions(before, after *SessionProfile) (*SessionComparison, error) {
	cmp := &SessionComparison{Profile: before.Profile, Slug: before.Slug}
	switch {
	case before.Profile != after.Profile:
		return nil, fmt.Errorf("%w: %s and %s", ErrSessionNotComparable, before.Profile, after.Profile)
	case before.Slug != after.Slug:
		return nil, fmt.Errorf("%w: the bundles %s and %s", ErrSessionNotComparable, before.Slug, after.Slug)
	case len(before.Calls) != len(after.Calls):
		return nil, fmt.Errorf("%w: %d calls and %d", ErrSessionNotComparable, len(before.Calls), len(after.Calls))
	}
	for i, b := range before.Calls {
		a := after.Calls[i]
		if b.Tool != a.Tool || b.Call != a.Call {
			return nil, fmt.Errorf("%w: call %d is %s %s and %s %s", ErrSessionNotComparable, i+1, b.Tool, b.Call, a.Tool, a.Call)
		}
		d := delta(b.Bytes, a.Bytes)
		cmp.Calls = append(cmp.Calls, SessionCallDelta{Tool: b.Tool, Call: b.Call, Before: d.Before, After: d.After, Delta: d.Delta, PerCent: d.PerCent})
	}
	cmp.Bytes = delta(before.Bytes, after.Bytes)
	cmp.Turns = delta(before.Turns, after.Turns)
	cmp.Tokens = SessionTokensDelta{English: delta(before.Tokens.English, after.Tokens.English), Russian: delta(before.Tokens.Russian, after.Tokens.Russian)}
	cmp.Growth = grew(before.Bytes, after.Bytes)
	return cmp, nil
}

// grew says whether after is over before by more than SessionGrowthPerCent: a nought before grows on any byte.
func grew(before, after int) bool {
	if before == 0 {
		return after > 0
	}
	return after*100 > before*(100+SessionGrowthPerCent)
}

// Text is the comparison as lines: the sums, then a call a line; the last line is the verdict.
func (c *SessionComparison) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s session of %s: before %s, after %s\n", c.Profile, c.Slug, c.Before, c.After)
	writeDelta(&b, "bytes", c.Bytes)
	fmt.Fprintf(&b, "turns %d -> %d (%+d)\n", c.Turns.Before, c.Turns.After, c.Turns.Delta)
	fmt.Fprintf(&b, "tokens (estimates) english %d -> %d (%+d), russian %d -> %d (%+d)\n",
		c.Tokens.English.Before, c.Tokens.English.After, c.Tokens.English.Delta, c.Tokens.Russian.Before, c.Tokens.Russian.After, c.Tokens.Russian.Delta)
	for _, call := range c.Calls {
		fmt.Fprintf(&b, "  %s %s: ", call.Tool, call.Call)
		writeDelta(&b, "", delta(call.Before, call.After))
	}
	if c.Growth {
		fmt.Fprintf(&b, "REGRESSED: the session's bytes grew by more than %d per cent\n", SessionGrowthPerCent)
	} else {
		fmt.Fprintf(&b, "ok: the session's bytes grew by at most %d per cent\n", SessionGrowthPerCent)
	}
	return b.String()
}

func writeDelta(b *strings.Builder, name string, d SessionDelta) {
	if name != "" {
		b.WriteString(name + " ")
	}
	if d.Before > 0 {
		fmt.Fprintf(b, "%d -> %d (%+d, %+d%%)\n", d.Before, d.After, d.Delta, d.PerCent)
		return
	}
	fmt.Fprintf(b, "%d -> %d (%+d)\n", d.Before, d.After, d.Delta)
}
