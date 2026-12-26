package okf

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// kindsOf lists the kinds a line looks like, in the order of the line.
func kindsOf(line string) []string {
	ms := personalIn(line)
	if len(ms) == 0 {
		return nil
	}
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.kind)
	}
	return out
}

// A table by pattern: what each shape names, and what it leaves alone — a date, a version, a unix time, an id and
// an ordinal. The shapes are made up; a check digit is computed by the detector and holds or fails as said.
func TestPersonalPatterns(t *testing.T) {
	tests := []struct {
		name string
		line string
		want []string
	}{
		{"an address", "Write to ops@example.org and wait.", []string{kindEmail}},
		{"an address ends a sentence", "Ask ops@example.org.", []string{kindEmail}},
		{"an address under a subdomain, a plus in its local part", "a.b+c@mail.co.uk is the inbox", []string{kindEmail}},
		{"a decorator is no address", "@app.route", nil},
		{"a word at a word is no address", "at @home", nil},
		{"a mobile with a plus", "+7 999 123-45-67", []string{kindPhone}},
		{"a mobile with an eight and brackets", "8 (999) 123-45-67", []string{kindPhone}},
		{"a number of North America", "+1 415 555 0132", []string{kindPhone}},
		{"a mobile with a plus and no separator", "+79991234567", []string{kindPhone}},
		{"a mobile with an eight and dashes", "8-926-123-45-67", []string{kindPhone}},
		{"a bare run is no phone", "89991234567", nil},
		{"a sum in thousands is no phone", "8 000 000 000 roubles", nil},
		{"a date and an hour are no phone", "17.12.2026 10", nil},
		{"a card of sixteen", "pay 4111 1111 1111 1111 today", []string{kindCard}},
		{"a card of thirteen, bare", "4222222222222", []string{kindCard}},
		{"a card of sixteen, bare", "4111111111111111", []string{kindCard}},
		{"a card of fifteen", "3782 8224 6310 005", []string{kindCard}},
		{"a number whose Luhn check fails", "4111 1111 1111 1112", nil},
		{"twelve digits are no card", "4111 1111 1111", nil},
		{"a Russian passport", "паспорт 4515 123456", []string{kindPassport}},
		{"an INN of ten", "ИНН 7707083893", []string{kindPassport}},
		{"an INN of twelve", "ИНН 500100732259", []string{kindPassport}},
		{"an INN whose check digit fails", "ИНН 7707083894", nil},
		{"a SNILS in its shape", "СНИЛС 112-233-445 95", []string{kindPassport}},
		{"a SNILS in its shape with four dashes", "112-233-445-95", []string{kindPassport}},
		{"a SNILS bare", "11223344595", []string{kindPassport}},
		{"a SNILS bare whose check fails", "11223344596", nil},
		{"a foreign passport, two and seven", "passport 45 1234567", []string{kindPassport}},
		{"a foreign passport, nine beside the word", "Passport № 123456789", []string{kindPassport}},
		{"nine digits without the word", "№ 123456789", nil},
		{"a unix time", "expires at 1797523444", nil},
		{"a unix time in milliseconds", "1797523444000", nil},
		{"a version", "v1.2.3, then 2.20261217.4", nil},
		{"a date-time", "2026-12-17T10:00:00Z", nil},
		{"an id behind a dash", "issue-1234567890", nil},
		{"an ordinal", "the 123456789th file", nil},
		{"an identifier", "build2026121710", nil},
		{"a SNILS shape that reads as a phone is the document", "899-912-345-67", []string{kindPassport}},
		{"two apart are two, in the order of the line", "mail a@b.co about 4111 1111 1111 1111", []string{kindEmail, kindCard}},
		{"a line with neither a digit nor an at", "No number and no address here.", nil},
		{"an empty line", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, kindsOf(tt.line))
			for _, m := range personalIn(tt.line) {
				assert.True(t, strings.HasPrefix(m.name, kindName(m.kind)), "%q names the kind %s", m.name, m.kind)
				assert.False(t, strings.Contains(personalMessage(m.name, ""), tt.line[m.start:m.end]), "the message quotes the value")
			}
		})
	}
}

// A finding names the place — the frontmatter's key or the line — and the kind. An address under a key the spec
// gives to an actor is the bundle's own record; under a title, a description or a note's body it is a finding.
func TestPersonalFindingNamesThePlaceAndNoValue(t *testing.T) {
	raw := "---\n" +
		"type: Note\n" +
		"title: Call 8 999 123-45-67\n" +
		"description: Write to ops@example.org.\n" +
		"tags: [7707083893]\n" +
		"generated:\n" +
		"  by: person@example.org\n" +
		"sources:\n" +
		"  - id: s1\n" +
		"    author: person@example.org\n" +
		"verified:\n" +
		"  - at: 2026-01-01T00:00:00Z\n" +
		"    by: tool@example.org\n" +
		"---\n" +
		"# Heading\n" +
		"\n" +
		"The card is 4111 1111 1111 1111.\n"
	findings := LintContent("notes/x", "notes", []byte(raw), LintOptions{})
	var got, kinds []string
	for _, f := range findings {
		if f.Rule == RulePersonal {
			require.Equal(t, SeverityWarning, f.Severity)
			require.Empty(t, f.Fix)
			kinds = append(kinds, personalKindOf(&f))
			got = append(got, fmt.Sprintf("%d: %s", f.Line, f.Message))
		}
	}
	assert.Equal(t, []string{kindPhone, kindEmail, kindPassport, kindCard}, kinds)
	assert.Equal(t, "", personalKindOf(&Finding{Rule: RuleSecret, Message: "this line looks like a JWT"}))
	require.Len(t, got, 4)
	assert.Contains(t, got[0], "3: ")
	assert.Contains(t, got[0], "`title` looks like a phone number")
	assert.Contains(t, got[1], "4: ")
	assert.Contains(t, got[1], "`description` looks like an email address")
	assert.Contains(t, got[2], "5: ")
	assert.Contains(t, got[2], "`tags` looks like a passport-like number (an INN)")
	assert.Contains(t, got[3], "17: ")
	assert.Contains(t, got[3], "this line looks like a bank card number")
	whole := strings.Join(got, "\n")
	for _, value := range []string{"123-45-67", "999", "example.org", "4111", "7707083893"} {
		assert.NotContains(t, whole, value)
	}
}

// A phone under a key the spec gives to an actor is a finding still: only an address is how an actor is named.
func TestPersonalPhoneUnderAnActorKeyIsAFinding(t *testing.T) {
	raw := "---\ntype: Note\ngenerated:\n  by: 8 999 123-45-67\n---\nBody.\n"
	var got []string
	for _, f := range LintContent("n", "n", []byte(raw), LintOptions{}) {
		if f.Rule == RulePersonal {
			got = append(got, f.Message)
		}
	}
	require.Len(t, got, 1)
	assert.Contains(t, got[0], "`generated.by` looks like a phone number")
}

// FuzzPersonal is one line: the detector panics on nothing, and no message names the value it matched.
func FuzzPersonal(f *testing.F) {
	for _, line := range []string{
		"", "Write to ops@example.org and wait.", "+7 999 123-45-67", "8 (999) 123-45-67",
		"pay 4111 1111 1111 1111 today", "4222222222222", "паспорт 4515 123456", "ИНН 500100732259",
		"112-233-445-95", "passport 45 1234567", "1797523444000", "8 000 000 000", "a.b+c@mail.co.uk",
		strings.Repeat("12 ", 40), strings.Repeat("-", 30) + "4111 1111 1111 1111",
	} {
		f.Add(line)
	}
	f.Fuzz(func(t *testing.T, line string) {
		for _, m := range personalIn(line) {
			assert.False(t, strings.Contains(personalMessage(m.name, ""), line[m.start:m.end]), "the message quotes the value")
		}
	})
}
