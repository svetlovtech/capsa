package okf

import (
	"regexp"
	"strconv"
	"strings"
)

// RuleSecret is the id of the rule that names what looks like a secret
// (CAPSA-W007). It is a warning — an error is non-conformance only, and a
// conformant bundle lints to zero errors however ugly it is — and it needs no
// neighbours, so it runs in LintBundle and in LintContent alike: over every
// Markdown file the linter reads, a line at a time, frontmatter values and
// body alike — index.md and log.md among them, for the import stores the
// root index's description. A fenced block is scanned as any line: a key
// pasted into an example is a key all the same.
//
// Precision over recall. `capsa import` refuses a directory on a finding of
// this rule unless it is told otherwise, so a false positive costs an import,
// while a missed key is a key its owner does not know is stored and sent. So
// a pattern is the shape a key is recognised by — a private key's block, a
// vendor's prefix with the length it documents, a value assigned to a secret's
// name that looks like nothing a person writes — and a placeholder is not a
// finding.
//
// A finding names the line and the kind, never the value: the text of a file
// is the caller's data (Finding), and capsa stores plaintext, so a message
// that quoted the line would carry a key into a report and a log.
const RuleSecret = "CAPSA-W007"

// A finding of the rule begins with secretMessagePrefix and names its kind;
// SecretKind reads the kind back.
const secretMessagePrefix = "this line looks like "

// secretMessage is the message of a finding of the rule for a kind.
func secretMessage(kind string) string {
	return secretMessagePrefix + kind + ": move it out of the bundle — the text is stored as written and sent to the embeddings provider"
}

// SecretKind returns the kind a finding of RuleSecret names, and false for
// any other finding. It is the kind alone — a value never enters a message.
func SecretKind(f *Finding) string {
	if f.Rule != RuleSecret || !strings.HasPrefix(f.Message, secretMessagePrefix) {
		return ""
	}
	kind, _, _ := strings.Cut(strings.TrimPrefix(f.Message, secretMessagePrefix), ": ")
	if kind == secretAssigned {
		return kind
	}
	for _, k := range secretKinds {
		if k.name == kind {
			return kind
		}
	}
	return ""
}

// SecretFinding is one finding of RuleSecret: where the line is, and what it
// looks like. Never the value.
type SecretFinding struct {
	Path string
	Line int
	Kind string
}

// String names the finding the way the import does: the path, the line and
// the kind.
func (f SecretFinding) String() string {
	return f.Path + ":" + strconv.Itoa(f.Line) + " (" + f.Kind + ")"
}

// SecretsOf lists the findings of RuleSecret in the report, in the report's
// order. Nil when there is none.
func SecretsOf(rep *LintReport) []SecretFinding {
	if rep == nil {
		return nil
	}
	var out []SecretFinding
	for _, f := range rep.Findings {
		if kind := SecretKind(&f); kind != "" {
			out = append(out, SecretFinding{Path: f.Path, Line: f.Line, Kind: kind})
		}
	}
	return out
}

// SecretsIn lists what RuleSecret names in one file's bytes — the import's
// gate over the very bytes it is about to store. Nil when there is none.
func SecretsIn(id string, raw []byte) []SecretFinding {
	var out []SecretFinding
	for _, f := range LintContent(id, "", raw, LintOptions{}) {
		if kind := SecretKind(&f); kind != "" {
			out = append(out, SecretFinding{Path: f.Path, Line: f.Line, Kind: kind})
		}
	}
	return out
}

// secretKind is one thing a line can look like. The patterns are the
// vendors' own — the prefix and the length each documents for its key — read
// on 2026-12-08, at the pages named beside it. Where a vendor documents no
// length, twenty characters is ours (a random value that short is no key in
// service today), and `random` asks the key for a digit and both letter
// cases: the shape of nothing a person writes, and of every key these
// prefixes carry. Every pattern has one group — the key — and the kinds are
// tried in order; the first key that stands names the line.
type secretKind struct {
	name string
	re   *regexp.Regexp
	// random tells whether the matched key must still look random.
	random bool
	// bounded tells that the key must end a word (keyEnds): the patterns of
	// a vendor's prefix have it, the block of a private key has none.
	bounded bool
}

// A key begins at the line's start or after a character that is no key's. A
// look-ahead is nothing Go's regular expressions have, and a tail that
// consumed the character after the key would hide a second key on the line
// (the documented example, then a real one): the end is keyEnds, on the match.
const keyStart = `(?:^|[^A-Za-z0-9])`

// keyEnds tells whether a match that ends at i ends a word: nothing follows,
// or a character that is no key's.
func keyEnds(line string, i int) bool {
	if i >= len(line) {
		return true
	}
	switch c := line[i]; {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '-':
		return false
	}
	return true
}

var secretKinds = []secretKind{
	// A private key's block (RFC 5958 §3: `-----BEGIN PRIVATE KEY-----`,
	// `-----BEGIN ENCRYPTED PRIVATE KEY-----`; RFC 7468 §4 is the grammar).
	{name: "a private key", re: regexp.MustCompile(`(-{5}BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z0-9 ]*-{5})`)},
	// A JWT: three base64url parts, the first two a JSON object — `eyJ` is
	// `{"` encoded — (RFC 7519 §3.1; the signature is empty when the header
	// says alg none, §6).
	{name: "a signed token (a JWT)", re: regexp.MustCompile(keyStart + `(eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]*)`), bounded: true},
	// OpenRouter: `sk-or-v1-` followed by 64 lowercase hexadecimal
	// characters, 73 in total (openrouter.ai/docs/api-reference/authentication).
	{name: "an API key", re: regexp.MustCompile(keyStart + `(sk-or-v1-[0-9a-f]{64})`), bounded: true},
	// Google: the page's example is `AIza` and 35 characters more, 39 in all
	// (cloud.google.com/docs/authentication/api-keys).
	{name: "an API key", re: regexp.MustCompile(keyStart + `(AIza[0-9A-Za-z_-]{35})`), bounded: true},
	// AWS: AKIA is an access key, ASIA a temporary one (IAM reference
	// identifiers); `AKIAIOSFODNN7EXAMPLE` is the page's, 20 in all (IAM,
	// access keys).
	{name: "an API key", re: regexp.MustCompile(keyStart + `((?:AKIA|ASIA)[A-Z0-9]{16})`), bounded: true},
	// Slack: bot tokens begin with xoxb-, user tokens with xoxp-, app-level
	// tokens with xapp-; each section is separated by a dash and the last is
	// the secret; the page's examples are xoxp-111-222-333-<secret> (api.slack.com/
	// docs/token-types, read 2026-12-08). The page shows a bot token's
	// sections for none: the tokens Slack issues carry two numbers before the
	// secret, a user token's three — so the numbers are any count, and the
	// secret is alphanumeric (the page's own is hexadecimal). Twelve is ours:
	// between the six characters of an old token and the forty of a new.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(xox[abp]-[0-9]+-[0-9]+(?:-[0-9]+)*-[0-9A-Za-z]{12,})`), bounded: true},
	{name: "an API key", re: regexp.MustCompile(keyStart + `(xapp-[0-9A-Za-z-]{12,})`), bounded: true},
	// Anthropic: a key is `sk-ant-…` (docs.claude.com, get-api-key); an
	// admin key starts with `sk-ant-admin01-`, a Developer API key with
	// `sk-ant-api01-` (docs.claude.com, admin-api-keys). No length.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(sk-ant-[A-Za-z0-9_-]{20,})`), random: true, bounded: true},
	// GitHub: ghp_ (a classic personal access token), github_pat_ (a
	// fine-grained one), gho_ (OAuth), ghu_ (a GitHub App's user token), ghs_
	// (an installation token), ghr_ (a refresh token) — the table of
	// about-authentication-to-github on docs.github.com. No length.
	{name: "an API key", re: regexp.MustCompile(keyStart + `((?:gh[pousr]_|github_pat_)[A-Za-z0-9_]{20,})`), random: true, bounded: true},
	// GitLab: glpat- (a personal, project or group access token), gloas- (an
	// OAuth application secret), gldt- (a deploy token) — the token table of
	// docs.gitlab.com/security/tokens. No length.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(gl(?:pat|oas|dt)-[A-Za-z0-9_-]{20,})`), random: true, bounded: true},
	// Hugging Face: a user access token is `hf_…` (huggingface.co/docs/hub/
	// security-tokens). No length.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(hf_[A-Za-z0-9_]{20,})`), random: true, bounded: true},
	// OpenAI last, the widest: the vendor's OpenAPI document shows its keys
	// as `sk-…` (openai-openapi, openapi.yaml) and documents no length; every
	// other key of this shape has named the line by now.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(sk-[A-Za-z0-9_-]{20,})`), random: true, bounded: true},
}

// secretAssignRe is a value assigned to a secret's name — in YAML, JSON, a
// shell export or a .env line: the name (a word that ends in api_key,
// secret, token, password, …), a colon or an equals sign, and a long value.
// Group 2 is the value.
var secretAssignRe = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])([a-z0-9]+[_-])*(?:api[_-]?key|apikey|secret|token|password|passwd|credential|access[_-]?key|private[_-]?key)\w*["']?\s*(?::=|[:=]|=>|->)\s*["']?([A-Za-z0-9_./+=-]{20,})`)

// The name of the assignment kind.
const secretAssigned = "a secret assigned to a name"

// secretAt returns the kind the line looks like, or "". Every match of a
// search is read: a placeholder before a key on the same line hides nothing.
func secretAt(line string) string {
	for _, k := range secretKinds {
		for _, m := range k.re.FindAllStringSubmatchIndex(line, -1) {
			if k.bounded && !keyEnds(line, m[1]) {
				continue
			}
			v := line[m[2]:m[3]] // the key: the one group
			if k.random && !looksRandom(v) {
				continue
			}
			if isPlaceholder(v) {
				continue
			}
			return k.name
		}
	}
	for _, m := range secretAssignRe.FindAllStringSubmatchIndex(line, -1) {
		if secretValueLooksReal(line[m[4]:m[5]]) {
			return secretAssigned
		}
	}
	return ""
}

// secretValueLooksReal tells whether an assigned value is a secret and not
// prose: random, or a long hexadecimal digest — and never a placeholder.
func secretValueLooksReal(v string) bool {
	return !isPlaceholder(v) && (looksRandom(v) || looksHex(v))
}

// looksRandom asks a value for a digit and both letter cases.
func looksRandom(v string) bool {
	var digit, upper, lower bool
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= 'a' && r <= 'z':
			lower = true
		}
	}
	return digit && upper && lower
}

// looksHex asks whether the whole value is hexadecimal and at least a
// digest's length.
func looksHex(v string) bool {
	if len(v) < 32 {
		return false
	}
	for i := range len(v) {
		if !isHex(v[i]) {
			return false
		}
	}
	return true
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// placeholderWords mark a value that stands for a key — `<your-api-key>`,
// YOUR_API_KEY, replace-me — and not one.
var placeholderWords = []string{"your", "replace", "change_me", "changeme", "placeholder", "dummy", "example", "sample", "xxxx", ".....", "<", ">", "…"}

// isPlaceholder tells whether a matched value is one: `<…>`, `YOUR_…`,
// `xxxx…`, one character repeated — a placeholder is not a finding.
func isPlaceholder(v string) bool {
	lower := strings.ToLower(v)
	for _, w := range placeholderWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	first := v[0]
	for i := 1; i < len(v); i++ {
		if v[i] != first {
			return false
		}
	}
	return true
}

// secrets scans every line of a file the linter reads (CAPSA-W007).
func (l *linter) secrets(d *fileDoc) {
	for i, line := range d.lines {
		if kind := secretAt(line); kind != "" {
			l.emit(RuleSecret, d.path, i+1, secretMessage(kind), "")
		}
	}
}
