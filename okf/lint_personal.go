package okf

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// RulePersonal names personal data in a concept. It is a warning (an error is non-conformance only), needs no
// neighbours and no network, and so runs in LintBundle and LintContent alike, over every line of every file the
// linter reads — a frontmatter value, a title, a description, a note's body, a fenced block as any line. Four
// patterns, each a shape: a bare run of digits is none of them, so a date, a version, a unix time and an id of
// digits are no finding. A run that matches two is named by the more specific: a card, then a document's number,
// then a phone. An email address under a key the spec gives to an actor (§5.1 sources[].author, §5.2 generated.by
// and verified[].by) is the bundle's own record and no finding. A finding names the line, the frontmatter key
// where there is one and the kind, never the value: a message that quoted it would carry the data into a report.
const RulePersonal = "CAPSA-W011"

// A finding of the rule begins with personalMessagePrefix and names its kind.
const personalMessagePrefix = "personal data: "

const (
	kindEmail    = "email"
	kindPhone    = "phone"
	kindCard     = "card"
	kindPassport = "passport"
)

// personalKind is one pattern: the key a count groups by and the name a finding gives it.
type personalKind struct{ key, name string }

// personalKinds is the registry of the four patterns in the order of precedence.
var personalKinds = []personalKind{
	{key: kindCard, name: "a bank card number"},
	{key: kindPassport, name: "a passport-like number"},
	{key: kindPhone, name: "a phone number"},
	{key: kindEmail, name: "an email address"},
}

// personKeys are the frontmatter keys the spec gives to an actor (§7): an email address there is how a person or
// a tool is named — the bundle's own record, not data to keep out.
var personKeys = map[string]bool{"generated.by": true, "verified.by": true, "sources.author": true}

// emailRe is an address: a local part, @, a domain of labels, and a top label of letters. The digits are read by
// hand (digitRuns): the linter reads every line of a bundle, and a regular expression over each of them cost more
// than the lint itself.
var emailRe = regexp.MustCompile(`(?:^|[^A-Za-z0-9._%+-])[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)

// personalMatch is one thing a line looks like: the kind, the name a finding gives it, and where it stands in
// the line — for the precedence alone.
type personalMatch struct {
	kind, name string
	start, end int
}

// personalKindOf returns the kind a finding of RulePersonal names, "" for any other finding.
func personalKindOf(f *Finding) string {
	if f == nil || f.Rule != RulePersonal || !strings.HasPrefix(f.Message, personalMessagePrefix) {
		return ""
	}
	for _, k := range personalKinds {
		if strings.Contains(f.Message, " looks like "+k.name) {
			return k.key
		}
	}
	return ""
}

// personalMessage is the finding's sentence: the kind and the place — the frontmatter's key, or the line.
func personalMessage(name, key string) string {
	place := "this line"
	if key != "" {
		place = "`" + key + "`"
	}
	return personalMessagePrefix + place + " looks like " + name + ": keep it out of the bundle — the text is stored as written and sent to the embeddings provider"
}

// personal reports what every line of the file looks like. A frontmatter line is placed by its key, read from
// the YAML tree; a block that did not read places none, and every line of it is a line.
func (l *linter) personal(d *fileDoc) {
	keys := map[int]string{}
	if d.root != nil {
		keyLines(d.root, "", keys)
	}
	for i, line := range d.lines {
		for _, m := range personalIn(line) {
			key := ""
			if d.hasFrontmatter && i <= d.close {
				key = keys[i+1]
			}
			if m.kind == kindEmail && personKeys[key] {
				continue
			}
			l.emit(RulePersonal, d.path, i+1, personalMessage(m.name, key), "")
		}
	}
}

// keyLines maps every file line a scalar of the frontmatter stands on to the key it is the value of: a path
// through mappings (`generated.by`), a sequence read as its key (`tags`).
func keyLines(n *yaml.Node, path string, into map[int]string) {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			keyLines(c, path, into)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			if path != "" {
				k = path + "." + k
			}
			keyLines(n.Content[i+1], k, into)
		}
	case yaml.SequenceNode:
		for _, c := range n.Content {
			keyLines(c, path, into)
		}
	case yaml.ScalarNode, yaml.AliasNode:
		if path != "" {
			for ln := n.Line + 1; ln <= n.Line+1+strings.Count(n.Value, "\n"); ln++ {
				into[ln] = path
			}
		}
	}
}

// personalIn lists what a line looks like — at most one of a kind, and of two that overlap the more specific.
func personalIn(line string) []personalMatch {
	var byKind [][]personalMatch
	if strings.ContainsAny(line, "0123456789") {
		cards, passes, phones := digitMatches(line)
		byKind = append(byKind, cards, passes, phones)
	}
	if strings.Contains(line, "@") {
		byKind = append(byKind, emailsIn(line))
	}
	var kept []personalMatch
	seen := map[string]bool{}
	for _, ms := range byKind {
		for _, m := range ms {
			if seen[m.kind] || overlaps(kept, m) {
				continue
			}
			kept = append(kept, m)
			seen[m.kind] = true
		}
	}
	slices.SortFunc(kept, func(a, b personalMatch) int { return a.start - b.start })
	return kept
}

func overlaps(kept []personalMatch, m personalMatch) bool {
	for _, k := range kept {
		if m.start < k.end && k.start < m.end {
			return true
		}
	}
	return false
}

func kindName(kind string) string {
	for _, k := range personalKinds {
		if k.key == kind {
			return k.name
		}
	}
	return ""
}

func isASCIIAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isSep is what may stand between two digits of one number.
func isSep(c byte) bool { return c == ' ' || c == '.' || c == '(' || c == ')' || c == '-' }

// glued tells whether a letter of ASCII or an underscore stands just before a run: the digits are part of an
// identifier, not a number apart.
func glued(line string, at int) bool {
	if at == 0 {
		return false
	}
	c := line[at-1]
	return isASCIIAlnum(c) && !isDigit(c) || c == '_'
}

// digitRun is a run of digits: where it starts in the line, its text with the separators, and its digits.
type digitRun struct {
	at     int
	text   string
	digits int
}

// digitRuns scans a line for numbers: a digit, or a + and a digit, then digits each behind at most two
// separators. A longer gap, a letter or any other character ends the run.
func digitRuns(line string) []digitRun {
	var out []digitRun
	for i := 0; i < len(line); {
		if !isDigit(line[i]) && !(line[i] == '+' && i+1 < len(line) && isDigit(line[i+1])) {
			i++
			continue
		}
		start, n := i, 0
		if line[i] == '+' {
			i++
		}
		for i < len(line) && isDigit(line[i]) {
			i++
			n++
		}
		for {
			k, seps := i, 0
			for k < len(line) && seps < 2 && isSep(line[k]) {
				k++
				seps++
			}
			if k >= len(line) || !isDigit(line[k]) {
				break
			}
			for k < len(line) && isDigit(line[k]) {
				k++
				n++
			}
			i = k
		}
		out = append(out, digitRun{at: start, text: line[start:i], digits: n})
	}
	return out
}

// digitGroup is a run's digits without the separators.
type digitGroup struct {
	at     int
	digits string
}

func groupsOf(run string, base int) []digitGroup {
	var out []digitGroup
	for i := 0; i < len(run); {
		if !isDigit(run[i]) {
			i++
			continue
		}
		j := i
		for j < len(run) && isDigit(run[j]) {
			j++
		}
		out = append(out, digitGroup{at: base + i, digits: run[i:j]})
		i = j
	}
	return out
}

// joinedBy is the one character between two groups of a run, 0 when there is more than one.
func joinedBy(line string, a, b digitGroup) byte {
	if b.at-len(a.digits)-a.at != 1 {
		return 0
	}
	return line[a.at+len(a.digits)]
}

// emailsIn finds email addresses.
func emailsIn(line string) []personalMatch {
	var out []personalMatch
	for _, m := range emailRe.FindAllStringIndex(line, -1) {
		if wordEnds(line, m[1]) {
			out = append(out, personalMatch{kind: kindEmail, name: kindName(kindEmail), start: m[0], end: m[1]})
		}
	}
	return out
}

// wordEnds tells whether a match that ends at i ends a word: no letter, digit, `_`, `%`, `+` or `-` follows; a
// dot ends it unless a letter or a digit follows — the dot of a sentence.
func wordEnds(line string, i int) bool {
	if i >= len(line) {
		return true
	}
	c := line[i]
	switch {
	case isASCIIAlnum(c) || c == '_' || c == '%' || c == '+' || c == '-':
		return false
	case c == '.':
		return i+1 >= len(line) || !isASCIIAlnum(line[i+1])
	}
	return true
}

// digitMatches finds what the numbers of a line look like — a card, a document's number, a phone — each in the
// order of the line. A run of fewer than nine digits, or one glued to a word, is none of them.
func digitMatches(line string) (cards, passes, phones []personalMatch) {
	for _, r := range digitRuns(line) {
		if r.digits < 9 || glued(line, r.at) {
			continue
		}
		gs := groupsOf(r.text, r.at)
		cards = append(cards, cardsOf(line, gs)...)
		passes = append(passes, passportsOf(line, r, gs)...)
		phones = append(phones, phonesOf(line, r, gs)...)
	}
	return cards, passes, phones
}

// cardsOf finds bank card numbers: thirteen to nineteen digits joined by one space or a dash, or by nothing,
// whose Luhn check holds.
func cardsOf(line string, gs []digitGroup) []personalMatch {
	var out []personalMatch
	for i := 0; i < len(gs); {
		moved := false
		n, digits := 0, ""
		for j := i; j < len(gs); j++ {
			if j > i {
				if c := joinedBy(line, gs[j-1], gs[j]); c != ' ' && c != '-' {
					break
				}
			}
			n += len(gs[j].digits)
			if n > 19 {
				break
			}
			digits += gs[j].digits
			if n >= 13 && luhnHolds(digits) {
				out = append(out, personalMatch{kind: kindCard, name: kindName(kindCard), start: gs[i].at, end: gs[j].at + len(gs[j].digits)})
				i, moved = j+1, true
				break
			}
		}
		if !moved {
			i++
		}
	}
	return out
}

// luhnHolds is the Luhn check over digits.
func luhnHolds(digits string) bool {
	sum, double := 0, false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// phonesOf finds phone numbers: a leading + and ten or eleven digits, or a leading 8 and ten more with a
// separator — a bare run of digits is no phone by itself.
func phonesOf(line string, r digitRun, gs []digitGroup) []personalMatch {
	var out []personalMatch
	plus := r.text[0] == '+'
	for i := 0; i < len(gs); {
		moved := false
		n := 0
		for j := i; j < len(gs) && n <= 11; j++ {
			n += len(gs[j].digits)
			if n < 10 || n > 11 {
				continue
			}
			start := gs[i].at
			if plus && i == 0 {
				start = r.at
			}
			end := gs[j].at + len(gs[j].digits)
			byEight := gs[i].digits[0] == '8' && n == 11 && strings.ContainsAny(line[start:end], " .()-")
			if byEight || plus && i == 0 {
				out = append(out, personalMatch{kind: kindPhone, name: kindName(kindPhone), start: start, end: end})
				i, moved = j+1, true
				break
			}
		}
		if !moved {
			i++
		}
	}
	return out
}

// passportsOf finds the shaped numbers of documents among the groups of a run: a Russian passport (four digits,
// a space, six), a SNILS (XXX-XXX-XXX YY), a foreign passport's number (nine digits, or two, a space, seven)
// beside its word, and a bare nine to twelve alone — an INN by its check digit, a SNILS by its check.
func passportsOf(line string, r digitRun, gs []digitGroup) []personalMatch {
	var out []personalMatch
	plus := r.text[0] == '+'
	wordKnown, word := false, false
	hasWord := func() bool {
		if !wordKnown {
			word, wordKnown = hasPassportWord(line), true
		}
		return word
	}
	for k, a := range gs {
		if len(a.digits) == 4 && k+1 < len(gs) && len(gs[k+1].digits) == 6 && joinedBy(line, a, gs[k+1]) == ' ' {
			out = append(out, personalMatch{kind: kindPassport, name: "a passport-like number (a Russian passport)", start: a.at, end: gs[k+1].at + 6})
		}
		if len(a.digits) == 2 && k+1 < len(gs) && len(gs[k+1].digits) == 7 && joinedBy(line, a, gs[k+1]) == ' ' && hasWord() {
			out = append(out, personalMatch{kind: kindPassport, name: "a passport-like number (a foreign passport)", start: a.at, end: gs[k+1].at + 7})
		}
		if k+3 < len(gs) && len(a.digits) == 3 && len(gs[k+1].digits) == 3 && len(gs[k+2].digits) == 3 && len(gs[k+3].digits) == 2 &&
			joinedBy(line, a, gs[k+1]) == '-' && joinedBy(line, gs[k+1], gs[k+2]) == '-' &&
			(joinedBy(line, gs[k+2], gs[k+3]) == '-' || joinedBy(line, gs[k+2], gs[k+3]) == ' ') {
			out = append(out, personalMatch{kind: kindPassport, name: "a passport-like number (a SNILS)", start: a.at, end: gs[k+3].at + 2})
		}
		if len(a.digits) < 9 || len(a.digits) > 12 {
			continue
		}
		// A bare number stands alone: no digit, letter, dot, slash, underscore or dash beside it — the dot that
		// ends a sentence aside.
		end := a.at + len(a.digits)
		before, after := !plus && bareSide(line, r.at-1, false), bareSide(line, end, true)
		if k > 0 {
			before = bareSide(line, a.at-1, false)
		}
		if k+1 == len(gs) {
			after = bareSide(line, r.at+len(r.text), true)
		}
		if !before || !after {
			continue
		}
		var name string
		switch d := a.digits; {
		case len(d) == 10 && innCheck(d, inn10):
			name = "a passport-like number (an INN)"
		case len(d) == 12 && innCheck(d, inn11) && innCheck(d, inn12):
			name = "a passport-like number (an INN)"
		case len(d) == 11 && snilsCheck(d):
			name = "a passport-like number (a SNILS)"
		case len(d) == 9 && hasWord():
			name = "a passport-like number (a foreign passport)"
		}
		if name != "" {
			out = append(out, personalMatch{kind: kindPassport, name: name, start: a.at, end: end})
		}
	}
	return out
}

// bareSide tells whether a bare number may end at the character at: nothing of an identifier, a version or a
// date stands there. After the number a dot ends a sentence when no digit follows it.
func bareSide(line string, at int, after bool) bool {
	if at < 0 || at >= len(line) {
		return true
	}
	c := line[at]
	switch {
	case isASCIIAlnum(c) || c == '_' || c == '/' || c == '-':
		return false
	case c == '.':
		return after && (at+1 >= len(line) || !isDigit(line[at+1]))
	}
	return true
}

// hasPassportWord tells whether the word for a passport — in English or in Russian, in any case — stands on the line.
func hasPassportWord(line string) bool {
	return strings.Contains(line, "assport") || strings.Contains(line, "ASSPORT") ||
		strings.Contains(line, "аспорт") || strings.Contains(line, "АСПОРТ")
}

// The weights of an INN's check digits: ten digits by inn10; twelve by inn11 for the eleventh and inn12 for the twelfth.
var (
	inn10 = []int{2, 4, 10, 3, 5, 9, 4, 6, 8}
	inn11 = []int{7, 2, 4, 10, 3, 5, 9, 4, 6, 8}
	inn12 = []int{3, 7, 2, 4, 10, 3, 5, 9, 4, 6, 8}
)

// innCheck tells whether the digit after the weights is the check digit of the digits before it.
func innCheck(digits string, w []int) bool {
	sum := 0
	for i, weight := range w {
		sum += int(digits[i]-'0') * weight
	}
	return sum%11%10 == int(digits[len(w)]-'0')
}

// snilsCheck tells whether the last two of eleven digits are the check of the first nine.
func snilsCheck(digits string) bool {
	if len(digits) != 11 {
		return false
	}
	sum := 0
	for i := 0; i < 9; i++ {
		sum += int(digits[i]-'0') * (9 - i)
	}
	check := 0
	switch {
	case sum < 100:
		check = sum
	case sum == 100 || sum == 101:
		check = 0
	default:
		if r := sum % 101; r < 100 {
			check = r
		}
	}
	want, _ := strconv.Atoi(digits[9:])
	return check == want
}
