package okf

import (
	"maps"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
)

// The gate of the secret rule: a pattern runs only over a line that holds what every match of it holds. What is
// asserted here is that nothing is lost — a line the ungated search names is named by the gated one. The fixtures
// are invented, as in lint_secret_test.go: a prefix is joined to its tail at run time.

// vendorLines is one line a key of every vendor's every alternative holds.
func vendorLines() map[string]string {
	m := map[string]string{
		"xoxa-111-222-" + strings.Repeat("ab12", 4):     secretKindKey,
		"xoxp-111-222-333-" + strings.Repeat("ab12", 4): secretKindKey,
		"gho_" + fakeTail:   secretKindKey,
		"ghu_" + fakeTail:   secretKindKey,
		"ghs_" + fakeTail:   secretKindKey,
		"ghr_" + fakeTail:   secretKindKey,
		"gloas-" + fakeTail: secretKindKey,
		"gldt-" + fakeTail:  secretKindKey,
	}
	maps.Copy(m, secretLines())
	return m
}

// Every mark is what a key holds: a line of every vendor's every alternative is named, gated as ungated, and
// every pattern that matches a line finds one of its own marks in it.
func TestSecretGateNamesEveryKey(t *testing.T) {
	for line, want := range vendorLines() {
		assert.Equal(t, want, secretIn(line, false), "ungated")
		assert.Equal(t, want, secretAt(line), "gated")
		for _, k := range secretKinds {
			if k.re.MatchString(line) {
				assert.True(t, holdsAny(line, k.marks), "a key of a kind with none of the kind's marks")
			}
		}
	}
	for _, k := range secretKinds {
		assert.NotEmpty(t, k.marks, k.name)
	}
}

// Every spelling of a name with every sign is an assignment, gated as ungated.
func TestSecretGateNamesEveryAssignment(t *testing.T) {
	for _, name := range secretNames {
		for _, sign := range secretOperators {
			line := strings.ToUpper(name) + " " + sign + " " + fakeTail
			assert.Equal(t, secretKindAssign, secretIn(line, false), "%s %s", name, sign)
			assert.Equal(t, secretKindAssign, secretAt(line), "%s %s", name, sign)
		}
	}
	for _, line := range []string{
		`"client_secret": "` + fakeTail + `"`,
		"export MY_TOKEN=" + fakeTail,
		"password := " + fakeTail,
	} {
		assert.Equal(t, secretKindAssign, secretIn(line, false))
		assert.Equal(t, secretKindAssign, secretAt(line))
	}
}

// The expression folds case, and the gate folds the same way: every rune the engine reads as a letter of a name is
// a candidate. A letter's walk under unicode.SimpleFold is what the engine reads it as — the long s for s —
// asked at the letter's place in a name, and after the name of a longer one.
func TestSecretGateFoldsAsTheExpressionFolds(t *testing.T) {
	for _, letter := range "acdeiklnoprstvwy" {
		var name string
		at := -1
		for _, n := range secretNames {
			if at = strings.IndexRune(n, letter); at >= 0 {
				name = n
				break
			}
		}
		if name == "" {
			t.Fatalf("no name holds %c: the test's letters are wrong", letter)
		}
		for m := letter; ; m = unicode.SimpleFold(m) {
			spelled := name[:at] + string(m) + name[at+1:]
			for _, line := range []string{spelled + ": " + fakeTail, "my_" + spelled + " = " + fakeTail} {
				assert.Equal(t, secretKindAssign, secretIn(line, false), "U+%04X read as %c", m, letter)
				assert.Equal(t, secretKindAssign, secretAt(line), "U+%04X read as %c", m, letter)
			}
			if unicode.SimpleFold(m) == letter {
				break
			}
		}
	}
	// The Kelvin sign is a letter to neither: the engine does not read it as k, and the gate names no value.
	assert.False(t, namesAValue("api_ĸey="+fakeTail))
}

// A line of prose is refused: it names nothing, and nothing of it is a mark. What the refusal saves is the
// benchmark's (BenchmarkLintBundle); here stands that an ordinary line is no candidate.
func TestSecretGateRefusesProse(t *testing.T) {
	for _, line := range []string{
		"",
		"The token is sent in the Authorization header, and api_key names the setting in the environment file.",
		"See the run at github.example.org through the client, and ask the api again.",
		"A key, a token and a password are three words of a sentence that assigns nothing to anyone.",
	} {
		assert.Equal(t, "", secretAt(line))
		for _, k := range secretKinds {
			assert.False(t, holdsAny(line, k.marks), "a mark of %s in a line of prose", k.name)
		}
	}
	assert.False(t, namesAValue("A token, a secret and an api walk into a bar"))
	assert.True(t, namesAValue("A token: "+fakeTail))
}

// FuzzSecretGate is one line. The gated search names exactly the lines the ungated one names: a line it refuses is
// a line no pattern could match.
func FuzzSecretGate(f *testing.F) {
	for line := range vendorLines() {
		f.Add(line)
	}
	for _, name := range secretNames {
		f.Add(name + ": " + fakeTail)
		f.Add(strings.ToUpper(name) + "=" + fakeTail)
	}
	for _, line := range []string{
		"",
		"The token is sent in the Authorization header, and api_key names the setting in the environment file.",
		"gh" + strings.Repeat("x", 30),
		"sk-" + strings.Repeat("a", 30),
		"AKIA" + strings.Repeat("AB12", 4) + "x",
		"ey" + "J" + fakeTail + ".ey" + "J" + fakeTail + "." + fakeTail,
		"ſecret: " + fakeTail,
		strings.Repeat("ab12-", 12),
	} {
		f.Add(line)
	}
	f.Fuzz(func(t *testing.T, line string) {
		assert.Equal(t, secretIn(line, false), secretAt(line))
	})
}
