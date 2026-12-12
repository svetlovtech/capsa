package okf

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// RuleSecret names what looks like a secret. It is a warning (an error is non-conformance only), needs no
// neighbours, and so runs in LintBundle and LintContent alike, over every line of every Markdown file the linter
// reads, a fenced block as any line. Precision over recall: the import refuses a directory on one of its findings,
// so a pattern is the shape a key is recognised by, and a placeholder is not a finding. A finding names the line
// and the kind, never the value: a message that quoted the line would carry a key into a report and a log.
const RuleSecret = "CAPSA-W007"

// A finding of the rule begins with secretMessagePrefix and names its kind; SecretKind reads it back.
const secretMessagePrefix = "this line looks like "

func secretMessage(kind string) string {
	return secretMessagePrefix + kind + ": move it out of the bundle — the text is stored as written and sent to the embeddings provider"
}

// SecretKind returns the kind a finding of RuleSecret names, "" for any other finding. It is the kind alone — a value never enters a message.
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

// SecretFinding is one finding of RuleSecret: where the line is, and what it looks like. Never the value.
type SecretFinding struct {
	Path string
	Line int
	Kind string
}

// String names the finding the way the import does: the path, the line and the kind.
func (f SecretFinding) String() string {
	return f.Path + ":" + strconv.Itoa(f.Line) + " (" + f.Kind + ")"
}

// SecretsOf lists the findings of RuleSecret in the report, in the report's order. Nil when there is none.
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

// SecretsIn lists what RuleSecret names in one file's bytes — the import's gate over the very bytes it is about to store. Nil when there is none.
func SecretsIn(id string, raw []byte) []SecretFinding {
	var out []SecretFinding
	for _, f := range LintContent(id, "", raw, LintOptions{}) {
		if kind := SecretKind(&f); kind != "" {
			out = append(out, SecretFinding{Path: f.Path, Line: f.Line, Kind: kind})
		}
	}
	return out
}

// secretKind is one thing a line can look like. The patterns are the vendors' own — the prefix and the length
// each documents for its key, the page named beside it — and where a vendor documents no length, twenty
// characters is ours. `random` asks the key for a digit and both letter cases, the shape of nothing a person
// writes. Every pattern has one group, the key; the kinds are tried in order and the first key that stands names the line.
type secretKind struct {
	name string
	re   *regexp.Regexp
	// marks are what every key of the kind holds, one of them wherever the pattern has an alternative. A line
	// with none is refused before re runs: the patterns read every line of a bundle, and nearly every line is prose.
	marks []string
	// random tells whether the matched key must still look random.
	random bool
	// bounded tells that the key must end a word (keyEnds): the patterns of a vendor's prefix have it, the block of a private key has none.
	bounded bool
}

// A key begins at the line's start or after a character that is no key's. Go's regular expressions have no
// look-ahead, and a tail that consumed the character after the key would hide a second key on the line: the end is keyEnds, on the match.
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
	// A private key's block (RFC 5958 §3, RFC 7468 §4).
	{name: "a private key", re: regexp.MustCompile(`(-{5}BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z0-9 ]*-{5})`), marks: []string{"PRIVATE KEY"}},
	// A JWT: three base64url parts, the first two a JSON object — `eyJ` is `{"` encoded (RFC 7519 §3.1); the
	// signature is empty when the header says alg none (§6).
	{name: "a signed token (a JWT)", re: regexp.MustCompile(keyStart + `(eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]*)`), bounded: true, marks: []string{".eyJ"}},
	// OpenRouter: `sk-or-v1-` and 64 lowercase hexadecimal characters (openrouter.ai/docs/api-reference/authentication).
	{name: "an API key", re: regexp.MustCompile(keyStart + `(sk-or-v1-[0-9a-f]{64})`), bounded: true, marks: []string{"sk-or-v1-"}},
	// Google: `AIza` and 35 characters more (cloud.google.com/docs/authentication/api-keys).
	{name: "an API key", re: regexp.MustCompile(keyStart + `(AIza[0-9A-Za-z_-]{35})`), bounded: true, marks: []string{"AIza"}},
	// AWS: AKIA is an access key, ASIA a temporary one; 20 in all (IAM, access keys).
	{name: "an API key", re: regexp.MustCompile(keyStart + `((?:AKIA|ASIA)[A-Z0-9]{16})`), bounded: true, marks: []string{"AKIA", "ASIA"}},
	// Slack: bot tokens begin with xoxb-, user tokens with xoxp-, app-level tokens with xapp-; the page's examples
	// are xoxp-111-222-333-<secret> (api.slack.com/docs/token-types). The tokens Slack issues carry two numbers before
	// the secret, a user token's three, and the secret is alphanumeric: so the numbers are any count. Twelve is ours.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(xox[abp]-[0-9]+-[0-9]+(?:-[0-9]+)*-[0-9A-Za-z]{12,})`), bounded: true, marks: []string{"xox"}},
	{name: "an API key", re: regexp.MustCompile(keyStart + `(xapp-[0-9A-Za-z-]{12,})`), bounded: true, marks: []string{"xapp-"}},
	// Anthropic: a key is `sk-ant-…` (docs.claude.com, get-api-key); an admin key starts with `sk-ant-admin01-`,
	// a Developer API key with `sk-ant-api01-` (docs.claude.com, admin-api-keys). No length.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(sk-ant-[A-Za-z0-9_-]{20,})`), random: true, bounded: true, marks: []string{"sk-ant-"}},
	// GitHub: ghp_ (a classic personal access token), github_pat_ (a fine-grained one), gho_ (OAuth), ghu_ (a
	// GitHub App's user token), ghs_ (an installation token), ghr_ (a refresh token) — about-authentication-to-github on docs.github.com. No length.
	{name: "an API key", re: regexp.MustCompile(keyStart + `((?:gh[pousr]_|github_pat_)[A-Za-z0-9_]{20,})`), random: true, bounded: true, marks: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}},
	// GitLab: glpat- (a personal, project or group access token), gloas- (an OAuth application secret), gldt- (a
	// deploy token) — the token table of docs.gitlab.com/security/tokens. No length.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(gl(?:pat|oas|dt)-[A-Za-z0-9_-]{20,})`), random: true, bounded: true, marks: []string{"glpat-", "gloas-", "gldt-"}},
	// Hugging Face: a user access token is `hf_…` (huggingface.co/docs/hub/security-tokens). No length.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(hf_[A-Za-z0-9_]{20,})`), random: true, bounded: true, marks: []string{"hf_"}},
	// OpenAI last, the widest: the vendor's OpenAPI document shows its keys as `sk-…` and documents no length;
	// every other key of this shape has named the line by now.
	{name: "an API key", re: regexp.MustCompile(keyStart + `(sk-[A-Za-z0-9_-]{20,})`), random: true, bounded: true, marks: []string{"sk-"}},
}

// secretAssignRe is a value assigned to a secret's name — in YAML, JSON, a shell export or a .env line: the name
// (a word that ends in api_key, secret, token, password, …), a colon or an equals sign, and a long value. Group 2 is the value.
var secretAssignRe = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])([a-z0-9]+[_-])*(?:api[_-]?key|apikey|secret|token|password|passwd|credential|access[_-]?key|private[_-]?key)\w*["']?\s*(?::=|[:=]|=>|->)\s*["']?([A-Za-z0-9_./+=-]{20,})`)

// The name of the assignment kind.
const secretAssigned = "a secret assigned to a name"

// secretAt returns the kind the line looks like, or "".
func secretAt(line string) string { return secretIn(line, true) }

// secretIn is the rule's search over one line. Gated, a pattern runs only over a line that holds what every match of
// it holds — a kind's marks, a name the assignment reads — so nearly every line costs a few comparisons of literals.
// The fuzzer runs it ungated and asks that the gated search names every line the ungated one names. Every match of
// a search is read: a placeholder before a key on the same line hides nothing.
func secretIn(line string, gated bool) string {
	for _, k := range secretKinds {
		if gated && !holdsAny(line, k.marks) {
			continue
		}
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
	if gated && !namesAValue(line) {
		return ""
	}
	for _, m := range secretAssignRe.FindAllStringSubmatchIndex(line, -1) {
		if secretValueLooksReal(line[m[4]:m[5]]) {
			return secretAssigned
		}
	}
	return ""
}

func holdsAny(line string, marks []string) bool {
	for _, m := range marks {
		if strings.Contains(line, m) {
			return true
		}
	}
	return false
}

// secretNames are the names secretAssignRe reads, in each spelling it takes them, and secretOperators the signs it
// reads after one: a line is refused before the expression runs when it holds no name or no sign. The names stand
// folded as namesAValue folds a line.
var (
	secretNames       = []string{"apikey", "api_key", "api-key", "secret", "token", "password", "passwd", "credential", "accesskey", "access_key", "access-key", "privatekey", "private_key", "private-key"}
	secretOperators   = []string{":", "=", "->"}
	secretNamesFolded = foldNames(secretNames)
	asciiFolded       = foldASCII()
)

// namesAValue tells whether the line can hold what secretAssignRe names: a sign, and a name in a line folded the
// way the engine folds it — the sign is asked first, for most lines have none and are not folded at all.
func namesAValue(line string) bool {
	return holdsAny(line, secretOperators) && holdsAny(strings.Map(gateFold, line), secretNamesFolded)
}

func foldNames(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strings.Map(gateFold, n)
	}
	return out
}

func foldASCII() [128]rune {
	var out [128]rune
	for r := range out {
		out[r] = leastOfWalk(rune(r))
	}
	return out
}

// gateFold is a rune's class under the fold of a case-insensitive expression. The engine reads a rune as one of a
// pattern's runes when the pattern's rune leads to it under unicode.SimpleFold; so the class is the least rune of
// the walk from a rune until a rune comes again: every rune of the walk has one class, and a rune that only leads
// into a walk shares the class of the walk it reaches. A class is then never narrower than what the engine reads.
func gateFold(r rune) rune {
	if r >= 0 && r < rune(len(asciiFolded)) {
		return asciiFolded[r]
	}
	return leastOfWalk(r)
}

func leastOfWalk(r rune) rune {
	least := r
	seen := []rune{r}
	for f := unicode.SimpleFold(r); !slices.Contains(seen, f); f = unicode.SimpleFold(f) {
		seen = append(seen, f)
		if f < least {
			least = f
		}
	}
	return least
}

// secretValueLooksReal tells whether an assigned value is a secret and not prose: random, or a long hexadecimal digest — and never a placeholder.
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

// looksHex asks whether the whole value is hexadecimal and at least a digest's length.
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

// placeholderWords mark a value that stands for a key — `<your-api-key>`, YOUR_API_KEY, replace-me — and not one.
var placeholderWords = []string{"your", "replace", "change_me", "changeme", "placeholder", "dummy", "example", "sample", "xxxx", ".....", "<", ">", "…"}

// isPlaceholder tells whether a matched value is one: `<…>`, `YOUR_…`, `xxxx…`, one character repeated — a placeholder is not a finding.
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

func (l *linter) secrets(d *fileDoc) {
	for i, line := range d.lines {
		if kind := secretAt(line); kind != "" {
			l.emit(RuleSecret, d.path, i+1, secretMessage(kind), "")
		}
	}
}
