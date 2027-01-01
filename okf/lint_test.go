package okf

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var lintNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// lintFiles lays out a bundle, scans it leniently and lints it.
func lintFiles(t *testing.T, files map[string]string, opts LintOptions) *LintReport {
	t.Helper()
	b, err := ScanBundleWith(writeBundle(t, files), ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	rep, err := LintBundle(b, opts)
	require.NoError(t, err)
	return rep
}

// key is a finding as the tables write it: "path:line:rule".
func key(f *Finding) string { return f.Path + ":" + strconv.Itoa(f.Line) + ":" + f.Rule }

// keysOf lists the findings of the given files, and of the bundle itself, in report order; every finding when no file is named.
func keysOf(rep *LintReport, paths ...string) []string {
	var out []string
	for _, f := range rep.Findings {
		if len(paths) == 0 || f.Path == "" || slices.Contains(paths, f.Path) {
			out = append(out, key(&f))
		}
	}
	return out
}

func hasRule(rep *LintReport, id string) bool {
	for _, f := range rep.Findings {
		if f.Rule == id {
			return true
		}
	}
	return false
}

// concept is a file: frontmatter lines, a closing delimiter, a body.
func concept(fm, body string) string { return fmOpen + fm + fmOpen + body }

// cleanFM is a concept that lints to nothing, the hygiene rules included.
const cleanFM = `type: Playbook
title: Deploy the playbook
description: How to deploy.
tags: [deploy]
generated: { by: human:alice, at: "2026-06-20T00:00:00Z" }
verified: { by: process:nightly, at: "2026-06-21T00:00:00Z" }
`

// baseBundle is conformant and clean. The hub in refs/ links to c.md, so that c.md is no island whatever a case
// writes into its body.
func baseBundle() map[string]string {
	return map[string]string{
		indexName:       "---\nokf_version: \"0.3\"\n---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n",
		cName:           concept(cleanFM, "# Deploy\n\nRun the playbook.\n"),
		"refs/index.md": "# Refs\n\n- [The playbook hub](hub.md) - Where the playbook is kept.\n",
		"refs/hub.md": concept(`type: Playbook
title: The playbook hub
description: Where the playbook is kept.
generated: { by: human:alice, at: "2026-06-20T00:00:00Z" }
verified: { by: process:nightly, at: "2026-06-21T00:00:00Z" }
`, "# The playbook hub\n\nSee [the playbook](/c.md).\n"),
	}
}

// titled is cleanFM under another title: two concepts of one bundle that both carry cleanFM would share a title (CAPSA-I017).
func titled(title string) string { return strings.Replace(cleanFM, "Deploy the playbook", title, 1) }

// retired is a deprecated concept under a title of its own that names successor: status on line 8, superseded_by on line 9.
func retired(title, successor string) string {
	return titled(title) + "status: deprecated\nsuperseded_by: " + successor + "\n"
}

// bare is what a concept with a type and nothing else gets: no generated (line 1), no title and no description
// (the line of `type:`), then extra, in report order.
func bare(p string, extra ...string) []string {
	out := append([]string{p + ".md:1:OKF-I003", p + ".md:2:OKF-I001", p + ".md:2:OKF-I002"}, extra...)
	slices.SortFunc(out, func(a, b string) int {
		ka, kb := strings.SplitN(a, ":", 3), strings.SplitN(b, ":", 3)
		la, _ := strconv.Atoi(ka[1])
		lb, _ := strconv.Atoi(kb[1])
		if la != lb {
			return la - lb
		}
		return strings.Compare(ka[2], kb[2])
	})
	return out
}

// A table per rule: every rule fires on its positive case at the exact line, and the negative case next to it does not.
func TestLintRules(t *testing.T) {
	cases := []struct {
		name   string
		files  map[string]string // added to, or replacing, the base bundle
		want   []string          // "path:line:rule", for the case's files and the bundle
		noWant []string          // rule ids that must not fire anywhere
		fix    map[string]string // "path:line:rule" → the Fix of that finding
		// caseOnly: the case's files differ by case alone, which a filesystem may keep one of.
		caseOnly bool
	}{
		// ---- errors: the bundle is not conformant, or a file cannot be read ----
		{name: "frontmatter never closes", files: map[string]string{uName: "---\ntype: x\n"},
			want: []string{"u.md:1:OKF-E001"}},
		{name: "frontmatter is not YAML", files: map[string]string{uName: fmBadType},
			want: []string{findUE001}},
		{name: "frontmatter is a sequence", files: map[string]string{uName: "---\n- a\n- b\n---\n"},
			want: []string{findUE001}},
		{name: "frontmatter is a scalar", files: map[string]string{uName: "---\njust text\n---\n"},
			want: []string{findUE001}},
		{name: "frontmatter repeats a key", files: map[string]string{uName: "---\ntype: x\ntitle: a\ntype: y\n---\n"},
			want: []string{"u.md:4:OKF-E002"}},
		{name: "file is not UTF-8", files: map[string]string{uName: "---\ntype: x\n---\n\xff\xfe\n"},
			want: []string{"u.md:1:OKF-E003"}},
		{name: "log.md has frontmatter", files: map[string]string{logName: "---\ntitle: x\n---\n# Log\n"},
			want: []string{"log.md:1:OKF-E004"}},
		{name: "a sub-directory index.md has frontmatter", files: map[string]string{"sub/index.md": "---\ntitle: x\n---\n# Sub\n"},
			want: []string{"sub/index.md:1:OKF-E004"}},
		{name: "log.md date heading", files: map[string]string{logName: "# Log\n\n## 2026-05-22\n\n## May 1\n"},
			want: []string{"log.md:5:OKF-E005"}},
		{name: "log.md with an impossible date", files: map[string]string{logName: "# Log\n\n## 2026-13-45\n"},
			want: []string{"log.md:3:OKF-E005"}},
		{name: "a valid log.md", files: map[string]string{logName: "# Log\n\n## 2026-05-22\n* **Update**: x\n"},
			want: nil},
		{name: "a root index.md may have frontmatter", files: nil, want: nil},

		// ---- warnings: a SHOULD is violated, or an agent will trip on it ----
		{name: "frontmatter without a type", files: map[string]string{uName: "---\ntitle: x\n---\n"},
			want: []string{"u.md:1:OKF-W001"}, noWant: []string{"OKF-E001", "OKF-I014"}},
		{name: "an empty type", files: map[string]string{uName: "---\ntype: \"\"\n---\n"},
			want: []string{"u.md:2:OKF-W001"}},
		{name: "timestamp without an offset", files: map[string]string{cName: concept("type: x\ngenerated: { by: human:a, at: 2026-06-20T00:00:00 }\n", "# T\n")},
			want: []string{findCI001, findCI002, "c.md:3:OKF-W002"}},
		{name: "a native timestamp is accepted", files: map[string]string{cName: concept("type: x\ngenerated: { by: human:a, at: 2026-06-20T00:00:00Z }\n", "# T\n")},
			want: []string{findCI001, findCI002}, noWant: []string{"OKF-W002"}},
		{name: "a date-only timestamp is accepted", files: map[string]string{cName: concept("type: x\nstale_after: 2027-01-01\n", "# T\n")},
			want: bare("c"), noWant: []string{"OKF-W002", "OKF-W003", "OKF-I005"}},
		{name: "stale_after does not parse", files: map[string]string{cName: concept("type: x\nstale_after: soon\n", "# T\n")},
			want: bare("c", "c.md:3:OKF-W003")},
		{name: "generated without by", files: map[string]string{cName: concept("type: x\ngenerated: { at: 2026-06-20T00:00:00Z }\n", "# T\n")},
			want: []string{findCI001, findCI002, "c.md:3:OKF-W004"}},
		{name: "verified entry without at", files: map[string]string{cName: concept("type: x\nverified:\n  - by: human:a\n  - { by: human:b, at: 2026-06-21T00:00:00Z }\n", "# T\n")},
			want: bare("c", "c.md:4:OKF-W004")},
		{name: "sources entry without resource", files: map[string]string{cName: concept("type: x\nsources:\n  - { title: no resource }\n  - { resource: ./c.md, id: r1 }\n", "# T\n")},
			want: bare("c", "c.md:4:OKF-W004")},
		{name: "parameters entry without type", files: map[string]string{cName: concept("type: Attested Computation\nruntime: bigquery\nparameters:\n  - { name: year }\n  - { name: q, type: string }\n", "# Computation\n\n```sql\nSELECT 1\n```\n")},
			want: bare("c", "c.md:5:OKF-W004")},
		{name: "actor forms", files: map[string]string{cName: concept("type: x\ngenerated: { by: Jane Doe, at: 2026-06-20T00:00:00Z }\nverified:\n  - { by: bob, at: 2026-06-21T00:00:00Z }\nsources:\n  - { resource: https://x.y, author: Team A }\n", "# T\n")},
			want: []string{findCI001, findCI002, "c.md:3:OKF-W005", "c.md:5:OKF-W005", "c.md:7:OKF-W005"}},
		{name: "valid actors", files: map[string]string{cName: concept("type: x\ngenerated: { by: reference_agent/gemini-2.5-pro, at: 2026-06-20T00:00:00Z }\nverified:\n  - { by: \"team:finance-fpa\", at: 2026-06-21T00:00:00Z }\nsources:\n  - { resource: https://x.y, author: \"process:nightly\" }\n", "# T\n")},
			want: []string{findCI001, findCI002}, noWant: []string{"OKF-W005"}},
		{name: "unknown status", files: map[string]string{cName: concept("type: x\nstatus: Active\n", "# T\n")},
			want: bare("c", "c.md:3:OKF-W006")},
		{name: "the three statuses", files: map[string]string{aName: concept(titled("A draft of the playbook")+"status: draft\n", "# T\n"), bName: concept(titled("The playbook, retired")+"status: deprecated\nsuperseded_by: /c.md\n", "# T\n")},
			want: []string{"a.md:0:CAPSA-I015"}, noWant: []string{ruleW006, ruleW007, "OKF-I006", "CAPSA-I017"}},
		{name: "superseded_by on a stable concept", files: map[string]string{cName: concept("type: x\nsuperseded_by: /c.md\n", "# T\n")},
			want: bare("c", "c.md:3:OKF-W007")},
		{name: "deprecated with a successor", files: map[string]string{cName: concept("type: x\nstatus: deprecated\nsuperseded_by: /d.md\n", "# T\n"), dName: concept(cleanFM, "# T\n")},
			want: append(bare("c"), "d.md:0:CAPSA-I015"), noWant: []string{ruleW007, "OKF-I006", ruleW008}},
		{name: "deprecated without a successor", files: map[string]string{cName: concept("type: x\nstatus: deprecated\n", "# T\n")},
			want: bare("c", "c.md:3:OKF-I006")},
		{name: "superseded_by names a missing concept", files: map[string]string{cName: concept("type: x\nstatus: deprecated\nsuperseded_by: /gone.md\n", "# T\n")},
			want: bare("c", "c.md:4:OKF-W008")},
		{name: "superseded_by names a file that is not a concept", files: map[string]string{cName: concept("type: x\nstatus: deprecated\nsuperseded_by: /log.md\n", "# T\n"), logName: logBody},
			want: bare("c", "c.md:4:OKF-W008")},
		{name: "computation names a missing file", files: map[string]string{cName: concept("type: Attested Computation\nruntime: bigquery\ncomputation: /references/revenue.sql\n", "# T\n")},
			want: bare("c", "c.md:4:OKF-W008")},
		{name: "executor resource names a missing file", files: map[string]string{cName: concept("type: Attested Computation\nruntime: bigquery\nexecutor:\n  resource: /references/run.py\n  receipt: [job_id]\n", "# Computation\n\n```sql\nSELECT 1\n```\n")},
			want: bare("c", "c.md:5:OKF-W008")},
		{name: "path fields that resolve", files: map[string]string{cName: concept("type: Attested Computation\nruntime: bigquery\nresource: /c.md\ncomputation: /d.md\nattester:\n  resource: /d.md\nsources:\n  - resource: ./c.md\n", "# T\n"), dName: concept(cleanFM, "# T\n")},
			want: append(bare("c"), "d.md:0:CAPSA-I015"), noWant: []string{ruleW008}},
		{name: "an external resource is not a path", files: map[string]string{cName: concept("type: x\nresource: https://console.example.com/t\ngenerated: { by: human:a, at: 2026-06-20T00:00:00Z }\nsources:\n  - resource: all queries in project X\n", "# T\n")},
			want: []string{findCI001, findCI002}, noWant: []string{ruleW008, "OKF-W019"}},
		{name: "wikilink", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\nSee [[joy]] now.\n")},
			want: []string{"c.md:11:OKF-W009"}},
		{name: "link target with a space", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\nSee [a](my file.md).\n")},
			want: []string{"c.md:11:OKF-W010"}},
		{name: "link target with a bad escape", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\nSee [a](a%zz.md).\n")},
			want: []string{"c.md:11:OKF-W010"}},
		{name: "an encoded space is fine", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\nSee [a](my%20file.md).\n")},
			want: []string{"c.md:11:OKF-I007"}},
		{name: "paths that differ only by case", caseOnly: true, files: map[string]string{"a/Foo.md": concept(titled("Foo, in capitals"), "# T\n"), "a/foo.md": concept(titled("foo, in small letters"), "# T\n")},
			want: []string{":0:OKF-W011", "a/Foo.md:0:CAPSA-I015", "a/foo.md:0:CAPSA-I015"}},
		{name: "footnote without a source", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\nA claim.[^nope] Another.[^nope]\n")},
			want: []string{"c.md:11:OKF-W012"}},
		{name: "footnote with a source", files: map[string]string{cName: concept("type: x\nsources:\n  - id: runbook\n    resource: https://x.y\n", "# T\n\nA claim.[^runbook]\n")},
			want: bare("c"), noWant: []string{"OKF-W012"}},
		{name: "unbalanced code fence", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\n```bash\nls\n# not a heading\n")},
			want: []string{"c.md:11:OKF-W013"}},
		{name: "code fence that closes", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\n```bash\nls\n```\n\n## After\n")},
			want: nil},
		{name: "a longer fence needs a longer close", files: map[string]string{cName: concept(cleanFM, "# D\n\n````\n```\nstill code\n")},
			want: []string{"c.md:11:OKF-W013"}},
		{name: "empty body", files: map[string]string{cName: concept(cleanFM, "")},
			want: []string{"c.md:8:OKF-W014"}},
		{name: "index entry to a missing file", files: map[string]string{indexName: "---\nokf_version: \"0.3\"\n---\n# KB\n\n- [Gone](gone.md)\n"},
			want: []string{findIndexI008, "index.md:6:OKF-W015"}},
		{name: "index entry to a subdirectory", files: map[string]string{"sub/x.md": concept(titled("A concept below"), "# T\n"), indexName: "---\nokf_version: \"0.3\"\n---\n# KB\n\n- [Sub](sub/)\n- [Deploy](c.md) - How to deploy.\n"},
			want: []string{"sub/x.md:0:CAPSA-I015"}},
		{name: "citations section", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\n## Citations\n\n- a\n")},
			want: []string{"c.md:11:OKF-W016"}},
		{name: "attested computation without runtime", files: map[string]string{cName: concept("type: Attested Computation\n", "# Computation\n\n```sql\nSELECT 1\n```\n")},
			want: bare("c", "c.md:2:OKF-W017")},
		{name: "okf_version newer than known", files: map[string]string{indexName: "---\nokf_version: \"1.0\"\n---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n"},
			want: []string{"index.md:2:OKF-W018"}},
		{name: "okf_version malformed", files: map[string]string{indexName: "---\nokf_version: v0.3\n---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n"},
			want: []string{"index.md:2:OKF-W018"}},
		{name: "path that escapes the bundle", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\nSee [a](../../up.md).\n")},
			want: []string{"c.md:11:OKF-W019"}, noWant: []string{"OKF-I007"}},
		{name: "path field that escapes the bundle", files: map[string]string{cName: concept("type: x\nstatus: deprecated\nsuperseded_by: ../../etc/passwd\n", "# T\n")},
			want: bare("c", "c.md:4:OKF-W019")},
		{name: "okf_version unquoted", files: map[string]string{indexName: "---\nokf_version: 0.3\n---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n"},
			want: []string{findIndexW020}, fix: map[string]string{findIndexW020: "quote okf_version"}},
		{name: "tags as a scalar", files: map[string]string{cName: concept("type: x\ntags: deploy, ansible\n", "# T\n")},
			want: bare("c", "c.md:3:OKF-W021")},
		{name: "source id used twice", files: map[string]string{cName: concept("type: x\nsources:\n  - { id: a, resource: https://x.y/1 }\n  - { id: a, resource: https://x.y/2 }\n", "# T\n")},
			want: bare("c", "c.md:5:OKF-W022")},
		{name: "computation missing", files: map[string]string{cName: concept("type: Attested Computation\nruntime: bigquery\n", "# Computation\n\nNo fence here.\n")},
			want: bare("c", "c.md:2:OKF-W023")},

		// ---- info: worth knowing ----
		{name: "no title, with a heading", files: map[string]string{cName: concept(fmTypeX, "# Heading\n\nText.\n")},
			want: bare("c"), fix: map[string]string{findCI001: "add title from the first heading"}},
		{name: "no title, no heading", files: map[string]string{cName: concept(fmTypeX, "Text.\n")},
			want: bare("c", "c.md:4:OKF-I012"), fix: map[string]string{findCI001: "add title from the filename"}},
		{name: "no description, no prose", files: map[string]string{cName: concept("type: x\ntitle: T\n", "# H\n\n| a |\n|---|\n| 1 |\n")},
			want: []string{findCI003, findCI002, "c.md:3:CAPSA-I016"}, fix: map[string]string{findCI002: ""}},
		{name: "verification older than the change", files: map[string]string{cName: concept("type: x\ntitle: T\ndescription: D\ngenerated: { by: human:a, at: 2026-06-20T00:00:00Z }\nverified: { by: human:b, at: 2026-06-19T00:00:00Z }\n", "# T\n")},
			want: []string{"c.md:3:CAPSA-I016", "c.md:6:OKF-I004"}},
		{name: "verification at the same instant is current", files: map[string]string{cName: concept("type: x\ntitle: T\ndescription: D\ngenerated: { by: human:a, at: 2026-06-20T00:00:00Z }\nverified: { by: human:b, at: 2026-06-20T00:00:00Z }\n", "# T\n")},
			want: []string{"c.md:3:CAPSA-I016"}},
		{name: "stale", files: map[string]string{cName: concept("type: x\ntitle: T\ndescription: D\nstale_after: \"2026-01-01T00:00:00Z\"\n", "# T\n")},
			want: []string{findCI003, "c.md:3:CAPSA-I016", "c.md:5:OKF-I005"}},
		{name: "fresh", files: map[string]string{cName: concept("type: x\ntitle: T\ndescription: D\nstale_after: \"2027-01-01T00:00:00Z\"\n", "# T\n")},
			want: []string{findCI003, "c.md:3:CAPSA-I016"}},
		{name: "broken link", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\nSee [gone](/gone.md) and [gone again](/gone.md).\n")},
			want: []string{"c.md:11:OKF-I007"}},
		{name: "a plain readme is not a concept", files: map[string]string{readmeName: "# Readme\n"},
			want: []string{"README.md:1:OKF-I014"}},
		{name: "concept missing from the index", files: map[string]string{indexName: "---\nokf_version: \"0.3\"\n---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n", dName: concept(titled("Not in the index"), "# T\n")},
			want: []string{"d.md:0:CAPSA-I015", findIndexI008}},
		{name: "index entry without a description", files: map[string]string{indexName: "---\nokf_version: \"0.3\"\n---\n# KB\n\n- [Deploy](c.md)\n"},
			want: []string{"index.md:6:OKF-I009"}},
		{name: "byte order mark", files: map[string]string{cName: "\ufeff" + concept(cleanFM, "# Deploy\n\nRun.\n")},
			want: []string{"c.md:1:OKF-I010"}},
		{name: "CRLF line endings", files: map[string]string{cName: strings.ReplaceAll(concept(cleanFM, "# Deploy\n\nRun.\n"), "\n", "\r\n")},
			want: []string{"c.md:1:OKF-I010"}},
		{name: "heading levels skip", files: map[string]string{cName: concept(cleanFM, "# Deploy\n\n### Deep\n\n#### Deeper\n")},
			want: []string{"c.md:11:OKF-I011"}},
		{name: "body without a heading", files: map[string]string{cName: concept(cleanFM, "Just text.\n")},
			want: []string{"c.md:9:OKF-I012"}},
		{name: "no root index", files: map[string]string{indexName: ""},
			want: []string{findI013}, noWant: []string{"OKF-W018"}},
		{name: "a v0.2 bundle", files: map[string]string{indexName: "---\nokf_version: \"0.2\"\n---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n"},
			want: []string{"index.md:2:OKF-I013"}},
		{name: "a root index without frontmatter", files: map[string]string{indexName: "# KB\n\n- [Deploy](c.md) - How to deploy.\n"},
			want: []string{findI013}},

		// ---- the capsa Task model ----
		// A type capsa gives no meaning is an ordinary concept: a stored `type: Skill` file lints by the spec's rules and
		// the hygiene rules alone, so its `name` is a key nobody knows and its title is one word.
		{name: "a type capsa gives no meaning (a stored Skill)", files: map[string]string{sName: concept("type: Skill\nname: deploy\ntitle: Deploy\ndescription: How to deploy.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n", "# Deploy\n\nRun.\n")},
			want: []string{"s.md:0:CAPSA-I015", "s.md:3:CAPSA-W005", "s.md:4:CAPSA-I016"}},
		{name: "the same file without a description: the spec's rule and the hygiene's, never a retired one", files: map[string]string{sName: concept("type: Skill\nname: deploy\ntitle: Deploy\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n", "# Deploy\n\nRun.\n")},
			want: []string{"s.md:0:CAPSA-I015", "s.md:2:OKF-I002", "s.md:3:CAPSA-W005", "s.md:4:CAPSA-I016"}, noWant: []string{"CAPSA-E001", "CAPSA-W001"}},
		{name: "task status outside the five", files: map[string]string{tName: concept("type: Task\nstatus: stable\n", "# T\n")},
			want: bare("t", "t.md:3:CAPSA-W002"), noWant: []string{ruleW006}},
		{name: "task with a status of the model", files: map[string]string{tName: concept("type: Task\nstatus: in_progress\n", "# T\n")},
			want: bare("t")},
		{name: "task depends on a missing concept", files: map[string]string{tName: concept("type: Task\nx-capsa-depends-on: [nope]\n", "# T\n")},
			want: bare("t", "t.md:3:CAPSA-W003")},
		{name: "task depends on a non-task", files: map[string]string{tName: concept("type: Task\nx-capsa-depends-on: [c]\n", "# T\n")},
			want: bare("t", "t.md:3:CAPSA-W003")},
		{name: "task depends on a task", files: map[string]string{tName: concept("type: Task\nx-capsa-depends-on: [u, tasks/v]\n", "# T\n"),
			uName: concept(strings.Replace(titled("A task upstream"), "type: Playbook", "type: Task", 1), "# T\n"), "tasks/v.md": concept(strings.Replace(titled("A task downstream"), "type: Playbook", "type: Task", 1), "# T\n")},
			want: bare("t"), noWant: []string{"CAPSA-W003"}},
		{name: "task rank that is not an integer", files: map[string]string{tName: concept(strings.Replace(titled("A task with a bad rank"), "type: Playbook", "type: Task", 1)+"x-capsa-rank: five\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W004"}},
		{name: "task rank that is an integer", files: map[string]string{tName: concept(strings.Replace(titled("A task with a rank"), "type: Playbook", "type: Task", 1)+"x-capsa-rank: 5\n", "# T\n")},
			want: nil, noWant: []string{ruleCapsaW004}},
		{name: "task without a rank", files: map[string]string{tName: concept(strings.Replace(titled("A task without a rank"), "type: Playbook", "type: Task", 1), "# T\n")},
			want: nil, noWant: []string{ruleCapsaW004}},
		{name: "task addressee that is a list", files: map[string]string{tName: concept(strings.Replace(titled("A task with two addressees"), "type: Playbook", "type: Task", 1)+"x-capsa-assign: [alice, bob]\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W013"}},
		{name: "task addressee on a second line", files: map[string]string{tName: concept(strings.Replace(titled("A task with a folded addressee"), "type: Playbook", "type: Task", 1)+"x-capsa-assign: |\n  alice\n  bob\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W013"}},
		{name: "task addressee with an upper-case letter", files: map[string]string{tName: concept(strings.Replace(titled("A task with an addressee in upper case"), "type: Playbook", "type: Task", 1)+"x-capsa-assign: Alice\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W013"}},
		{name: "task addressee with a space", files: map[string]string{tName: concept(strings.Replace(titled("A task with two addressees on one line"), "type: Playbook", "type: Task", 1)+"x-capsa-assign: alice bob\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W013"}},
		{name: "task addressee past the grammar's length", files: map[string]string{tName: concept(strings.Replace(titled("A task with a long addressee"), "type: Playbook", "type: Task", 1)+"x-capsa-assign: "+strings.Repeat("a", 65)+"\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W013"}},
		{name: "task addressee that is one login", files: map[string]string{tName: concept(strings.Replace(titled("A task with an addressee"), "type: Playbook", "type: Task", 1)+"x-capsa-assign: alice\n", "# T\n")},
			want: nil, noWant: []string{ruleCapsaW013}},
		{name: "task addressee that is empty", files: map[string]string{tName: concept(strings.Replace(titled("A task with no addressee"), "type: Playbook", "type: Task", 1)+"x-capsa-assign:\n", "# T\n")},
			want: nil, noWant: []string{ruleCapsaW013}},
		{name: "an addressee on a concept that is not a task", files: map[string]string{tName: concept(titled("A playbook with addressees")+"x-capsa-assign: [alice, bob]\n", "# T\n")},
			want: []string{"t.md:0:CAPSA-I015"}, noWant: []string{ruleCapsaW013}},
		{name: "a rank on a concept that is not a task", files: map[string]string{tName: concept(titled("A playbook with a rank")+"x-capsa-rank: five\n", "# T\n")},
			want: []string{"t.md:0:CAPSA-I015"}, noWant: []string{ruleCapsaW004}},
		{name: "task receipt that is neither seen nor declined", files: map[string]string{tName: concept(strings.Replace(titled("A task with a strange receipt"), "type: Playbook", "type: Task", 1)+"x-capsa-receipt: banana\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W014"}},
		{name: "task receipt that is a list", files: map[string]string{tName: concept(strings.Replace(titled("A task with a receipt as a list"), "type: Playbook", "type: Task", 1)+"x-capsa-receipt: [seen]\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W014"}},
		{name: "task receipt that is empty", files: map[string]string{tName: concept(strings.Replace(titled("A task with an empty receipt"), "type: Playbook", "type: Task", 1)+"x-capsa-receipt:\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W014"}},
		{name: "a declined receipt with no reason", files: map[string]string{tName: concept(strings.Replace(titled("A task that declines without a word"), "type: Playbook", "type: Task", 1)+"x-capsa-receipt: declined\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W014"}},
		{name: "a reason beside a seen receipt", files: map[string]string{tName: concept(strings.Replace(titled("A task that saw and explains"), "type: Playbook", "type: Task", 1)+"x-capsa-receipt: seen\nx-capsa-receipt-reason: not mine\n", "# T\n")},
			want: []string{"t.md:9:CAPSA-W014"}},
		{name: "a reason with no receipt at all", files: map[string]string{tName: concept(strings.Replace(titled("A task with a stray reason"), "type: Playbook", "type: Task", 1)+"x-capsa-receipt-reason: gone\n", "# T\n")},
			want: []string{"t.md:8:CAPSA-W014"}},
		{name: "a receipt that was seen", files: map[string]string{tName: concept(strings.Replace(titled("A task that was seen"), "type: Playbook", "type: Task", 1)+"x-capsa-receipt: seen\n", "# T\n")},
			want: nil, noWant: []string{"CAPSA-W014"}},
		{name: "a declined receipt with its reason", files: map[string]string{tName: concept(strings.Replace(titled("A task that declines and says why"), "type: Playbook", "type: Task", 1)+"x-capsa-receipt: declined\nx-capsa-receipt-reason: the assignee is gone\n", "# T\n")},
			want: nil, noWant: []string{"CAPSA-W014"}},
		{name: "a task with no receipt", files: map[string]string{tName: concept(strings.Replace(titled("A task without a receipt"), "type: Playbook", "type: Task", 1), "# T\n")},
			want: nil, noWant: []string{"CAPSA-W014"}},
		{name: "a receipt on a concept that is not a task", files: map[string]string{tName: concept(titled("A playbook with a receipt")+"x-capsa-receipt: banana\n", "# T\n")},
			want: []string{"t.md:0:CAPSA-I015"}, noWant: []string{"CAPSA-W014"}},

		// ---- hygiene: what capsa knows of a bundle the spec is silent about ----
		{name: "a key nobody knows", files: map[string]string{cName: concept("type: x\nkind: fact\nowner: team\nx-acme-owner: team-a\n", "# T\n")},
			want: bare("c", "c.md:3:CAPSA-W005", "c.md:4:CAPSA-W005")},
		{name: "the vocabulary and x- keys are known", files: map[string]string{cName: concept("type: x\ntitle: Two words here\ndescription: D\nresource: https://x.y\ntags: [a]\nusage_window: { from: \"2026-06-01T00:00:00Z\", to: \"2026-06-30T00:00:00Z\" }\ntimestamp: 2026-06-01\nx-acme-owner: team-a\n", "# T\n")},
			want: []string{findCI003}, noWant: []string{"CAPSA-W005"}},
		{name: "a body at the budget", files: map[string]string{cName: concept(cleanFM, "# T\n\n"+strings.Repeat("a", GiantBodyBytes-6)+"\n")},
			want: nil},
		{name: "a body one byte over the budget", files: map[string]string{cName: concept(cleanFM, "# T\n\n"+strings.Repeat("a", GiantBodyBytes-5)+"\n")},
			want: []string{"c.md:9:CAPSA-W006"}},
		{name: "an island", files: map[string]string{dName: concept(titled("A lone concept"), "# T\n")},
			want: []string{"d.md:0:CAPSA-I015"}},
		{name: "a path field makes no edge: still an island", files: map[string]string{dName: concept(titled("A lone concept")+"resource: /refs/hub.md\n", "# T\n")},
			want: []string{"d.md:0:CAPSA-I015"}, noWant: []string{ruleW008}},
		{name: "a self-link is no neighbour", files: map[string]string{dName: concept(titled("A lone concept"), "# T\n\nItself, [again](d.md).\n")},
			want: []string{"d.md:0:CAPSA-I015"}},
		{name: "a link out to a target nobody wrote is no edge either", files: map[string]string{dName: concept(titled("A lone concept"), "# T\n\nSee [gone](/gone.md).\n")},
			want: []string{"d.md:0:CAPSA-I015", "d.md:11:OKF-I007"}},
		{name: "a link in is enough", files: map[string]string{dName: concept(titled("The other concept"), "# T\n"), cName: concept(cleanFM, "# Deploy\n\nSee [the other](/d.md).\n")},
			want: nil, noWant: []string{"CAPSA-I015"}},
		{name: "a deprecated concept is no island", files: map[string]string{dName: concept(cleanFM+"status: deprecated\n", "# T\n")},
			want: []string{"d.md:8:OKF-I006"}, noWant: []string{"CAPSA-I015", "CAPSA-I017"}},
		{name: "a title of one word", files: map[string]string{cName: concept("type: x\ntitle:   Deploy \n", "# T\n")},
			want: []string{findCI003, findCI002, "c.md:3:CAPSA-I016"}},
		{name: "a title shared, case and whitespace aside", files: map[string]string{
			aName: concept("type: Playbook\ntitle: Roll out the fleet\ndescription: A.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n", "# A\n\nSee [b](b.md).\n"),
			bName: concept("type: Playbook\ntitle: roll   OUT the Fleet\ndescription: B.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n", "# B\n")},
			want: []string{"a.md:3:CAPSA-I017", "b.md:3:CAPSA-I017"}},
		{name: "a title shared with a deprecated concept is not shared", files: map[string]string{
			aName: concept("type: Playbook\ntitle: Roll out the fleet\ndescription: A.\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n", "# A\n\nSee [b](b.md).\n"),
			bName: concept("type: Playbook\ntitle: Roll out the fleet\ndescription: B.\nstatus: deprecated\ngenerated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n", "# B\n")},
			want: []string{"a.md:9:OKF-I015", "b.md:5:OKF-I006"}, noWant: []string{"CAPSA-I017", "CAPSA-I015"}},

		// ---- a supersession that reaches no current concept, and a link to a deprecated concept ----
		{name: "a supersession loop of two", files: map[string]string{aName: concept(retired("A retired note", "b.md"), "# T\n"), bName: concept(retired("Another retired note", "a.md"), "# T\n")},
			want: []string{"a.md:9:OKF-W024", "b.md:9:OKF-W024"}, noWant: []string{"OKF-I006", ruleW008}},
		{name: "a concept that supersedes itself", files: map[string]string{aName: concept(retired("A retired note", "a.md"), "# T\n")},
			want: []string{"a.md:9:OKF-W024"}},
		{name: "a supersession loop of three", files: map[string]string{
			aName: concept(retired("A retired note", "b.md"), "# T\n"), bName: concept(retired("Another retired note", "d.md"), "# T\n"), dName: concept(retired("A third retired note", "a.md"), "# T\n")},
			want: []string{"a.md:9:OKF-W024", "b.md:9:OKF-W024", "d.md:9:OKF-W024"}},
		{name: "a chain that leads into a loop", files: map[string]string{
			aName: concept(retired("A retired note", "b.md"), "# T\n"), bName: concept(retired("Another retired note", "d.md"), "# T\n"), dName: concept(retired("A third retired note", "b.md"), "# T\n")},
			want: []string{"a.md:9:OKF-W024", "b.md:9:OKF-W024", "d.md:9:OKF-W024"}},
		{name: "a chain that ends in a current concept", files: map[string]string{aName: concept(retired("A retired note", "b.md"), "# T\n"), bName: concept(retired("Another retired note", "c.md"), "# T\n")},
			want: nil, noWant: []string{"OKF-W024", "OKF-I006", "CAPSA-I015", "CAPSA-I017"}},
		{name: "a current concept links to a deprecated one", files: map[string]string{aName: concept(retired("A retired note", "c.md"), "# T\n"), dName: concept(titled("The other concept"), "# T\n\nSee [the old](a.md).\n")},
			want: []string{"d.md:11:OKF-I015"}, noWant: []string{"CAPSA-I015", "OKF-W024"}},
		{name: "a deprecated concept's own links are no findings", files: map[string]string{
			aName: concept(retired("A retired note", "c.md"), "# T\n\nSee [another](b.md).\n"), bName: concept(retired("Another retired note", "c.md"), "# T\n")},
			want: nil, noWant: []string{"OKF-I015", "OKF-W024"}},
		{name: "a mapped field points at a deprecated concept", files: map[string]string{
			indexName: "---\nokf_version: \"0.3\"\nx-capsa-links: { about: about }\n---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n- [A note apart](u.md) - A note that stands apart.\n",
			uName:     concept(titled("A note apart")+"about: a\n", "# Note\n\nText.\n"), aName: concept(retired("A retired note", "c.md"), "# T\n")},
			want: []string{"index.md:0:OKF-I008", "u.md:8:OKF-I015"}, noWant: []string{"CAPSA-I015", "CAPSA-W009"}},

		// ---- the Task model ----
		{name: "task depends on a deprecated task", files: map[string]string{
			tName: concept("type: Task\nx-capsa-depends-on: [u]\n", "# T\n"), uName: concept(strings.Replace(titled("A task upstream"), "type: Playbook", "type: Task", 1)+"status: deprecated\n", "# T\n")},
			want: append(bare("t"), "t.md:3:CAPSA-W003", "u.md:8:CAPSA-W002", "u.md:8:OKF-I006")},
		{name: "task depends on a done task", files: map[string]string{
			tName: concept("type: Task\nx-capsa-depends-on: [u]\n", "# T\n"), uName: concept(strings.Replace(titled("A task upstream"), "type: Playbook", "type: Task", 1)+"status: done\n", "# T\n")},
			want: bare("t"), noWant: []string{"CAPSA-W003"}},
		{name: "task depends on a deprecated concept that is not a Task", files: map[string]string{
			tName: concept("type: Task\nx-capsa-depends-on: [a]\n", "# T\n"), aName: concept(retired("A retired note", "c.md"), "# T\n")},
			want: bare("t", "t.md:3:CAPSA-W003")},
		// ---- the manifest: capsa's keys in the bundle root's index.md ----
		{name: "a manifest in the root index.md", files: map[string]string{indexName: string(index("okf_version: \"0.3\"\nx-capsa-links: { resource: supports }\nx-capsa-write: read_only\n"))},
			want: nil, noWant: []string{"CAPSA-W008", "CAPSA-I018"}},
		{name: "a manifest key of the wrong shape", files: map[string]string{indexName: string(index("okf_version: \"0.3\"\nx-capsa-links: related\nx-capsa-write: readonly\n"))},
			want: []string{"index.md:3:CAPSA-W008", "index.md:4:CAPSA-W008"}},
		{name: "a manifest entry of the wrong shape", files: map[string]string{indexName: string(index("okf_version: \"0.3\"\nx-capsa-links:\n  resource: supports\n  owner: 3\n"))},
			want: []string{"index.md:5:CAPSA-W008"}},
		{name: "a manifest key capsa does not know", files: map[string]string{indexName: string(index("okf_version: \"0.3\"\nx-capsa-vectors: dense\n"))},
			want: []string{"index.md:3:CAPSA-I018"}, noWant: []string{"CAPSA-W008"}},
		{name: "a concept lacks a field its type requires", files: map[string]string{
			indexName: string(index("okf_version: \"0.3\"\nx-capsa-required: { x: [owner] }\n")),
			cName:     concept("type: x\n", "# T\n")},
			want: bare("c", "c.md:2:CAPSA-W012")},
		{name: "a concept carries the field its type requires", files: map[string]string{
			indexName: string(index("okf_version: \"0.3\"\nx-capsa-required: { x: [owner] }\n")),
			cName:     concept("type: x\nowner: refs/hub\n", "# T\n")},
			want: bare("c", "c.md:3:CAPSA-W005"), noWant: []string{"CAPSA-W012"}},
		{name: "a manifest of the wrong shape requires nothing", files: map[string]string{
			indexName: string(index("okf_version: \"0.3\"\nx-capsa-required: { x: owner }\n")),
			cName:     concept("type: x\n", "# T\n")},
			want: append(bare("c"), "index.md:3:CAPSA-W008"), noWant: []string{"CAPSA-W012"}},

		// ---- a field the manifest maps: an edge, or a warning ----
		{name: "the manifest maps the dependency key", files: map[string]string{indexName: string(index("okf_version: \"0.3\"\nx-capsa-links: { x-capsa-depends-on: waits_for }\n"))},
			want: []string{"index.md:3:CAPSA-W008"}},
		{name: "a manifest of the wrong shape maps no field", files: map[string]string{
			indexName: string(index("okf_version: \"0.3\"\nx-capsa-links:\n  about: about\n  owner: 3\n")),
			cName:     concept("type: x\nabout: /nope.md\n", "# T\n")},
			want: append(bare("c", "c.md:3:CAPSA-W005"), "index.md:5:CAPSA-W008"), noWant: []string{"CAPSA-W009"}},
		{name: "a mapped field names a concept that is not in the bundle", files: map[string]string{
			indexName: string(index("okf_version: \"0.3\"\nx-capsa-links: { about: about }\n")),
			cName:     concept("type: x\nabout: /nope.md\n", "# T\n")},
			want: bare("c", "c.md:3:CAPSA-W009"), noWant: []string{"CAPSA-W005"}},
		{name: "a mapped field names a file that is no concept", files: map[string]string{
			indexName: string(index("okf_version: \"0.3\"\nx-capsa-links: { about: about }\n")),
			cName:     concept("type: x\nabout:\n  - https://x.y\n  - refs/index.md\n  - refs/hub\n", "# T\n")},
			want: bare("c", "c.md:4:CAPSA-W009", "c.md:5:CAPSA-W009"), noWant: []string{"OKF-W019", "OKF-W010"}},
		{name: "a field makes an edge only when the manifest maps it", files: map[string]string{
			uName: concept(titled("A note apart")+"about: refs/hub\n", "# Note\n\nText.\n")},
			want: []string{"u.md:0:CAPSA-I015", "u.md:8:CAPSA-W005"}},
		{name: "a mapped field joins a concept to the bundle", files: map[string]string{
			indexName: "---\nokf_version: \"0.3\"\nx-capsa-links: { about: about }\n---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n- [A note apart](u.md) - A note that stands apart.\n",
			uName:     concept(titled("A note apart")+"about: refs/hub\n", "# Note\n\nText.\n")},
			want: nil, noWant: []string{"CAPSA-I015", "CAPSA-W005", "CAPSA-W009"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.caseOnly {
				requireCaseSensitive(t)
			}
			files := baseBundle()
			var paths []string
			for p, c := range tc.files {
				if c == "" {
					delete(files, p)
					continue
				}
				files[p] = c
				paths = append(paths, p)
			}
			if len(paths) == 0 {
				paths = []string{cName, indexName}
			}
			rep := lintFiles(t, files, LintOptions{Now: lintNow})
			assert.Equal(t, tc.want, keysOf(rep, paths...), "findings of the case's files, as path:line:rule")
			for _, id := range tc.noWant {
				assert.False(t, hasRule(rep, id), "%s must not fire", id)
			}
			for _, f := range rep.Findings {
				if r, ok := RuleByID(f.Rule); ok {
					assert.Equal(t, r.Severity, f.Severity, "%s: the finding carries the severity of its rule", f.Rule)
				}
				if want, ok := tc.fix[key(&f)]; ok {
					assert.Equal(t, want, f.Fix, "fix of %s", key(&f))
				}
			}
		})
	}
}

// A shared title is reported on each concept that carries it, and the group is named once: the finding on the
// first concept of the group in path order names the others, and every other finding of the group names the title
// and the count of the other concepts alone. A finding that named the rest of its group would write the group
// once a concept.
func TestLintSharedTitleNamesTheGroupOnce(t *testing.T) {
	const tail = ": a title shared is not distinctive in search and the console"
	note := func(title string) string { return concept(titled(title), "# T\n") }
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  []string // "path:line:rule → message", in report order
	}{
		{name: "two concepts: the second's finding counts, it names nobody",
			files: map[string]string{aName: note("Roll out the fleet"), bName: note("Roll out the fleet")},
			want: []string{
				`a.md:3:CAPSA-I017 → the title "Roll out the fleet" is also the title of "b.md"` + tail,
				`b.md:3:CAPSA-I017 → the title "Roll out the fleet" is also the title of 1 other concept` + tail}},
		{name: "three concepts: the first's finding names the other two, in path order",
			files: map[string]string{bName: note("roll   OUT the Fleet"), dName: note("Roll out the fleet"), aName: note("Roll out the fleet")},
			want: []string{
				`a.md:3:CAPSA-I017 → the title "Roll out the fleet" is also the title of "b.md" and "d.md"` + tail,
				`b.md:3:CAPSA-I017 → the title "roll   OUT the Fleet" is also the title of 2 other concepts` + tail,
				`d.md:3:CAPSA-I017 → the title "Roll out the fleet" is also the title of 2 other concepts` + tail}},
		{name: "two groups name their own alone",
			files: map[string]string{aName: note("Fleet"), bName: note("Harbor"), cName: note("fleet"), dName: note("harbor")},
			want: []string{
				`a.md:3:CAPSA-I017 → the title "Fleet" is also the title of "c.md"` + tail,
				`b.md:3:CAPSA-I017 → the title "Harbor" is also the title of "d.md"` + tail,
				`c.md:3:CAPSA-I017 → the title "fleet" is also the title of 1 other concept` + tail,
				`d.md:3:CAPSA-I017 → the title "harbor" is also the title of 1 other concept` + tail}},
		// "a" sorts before "a-", its id's prefix; "a.md" sorts after "a-.md", a hyphen being under a dot. The group
		// follows the paths the report sorts by, which is where its first concept is read.
		{name: "a prefix and a hyphen: the group is in path order, not in id order",
			files: map[string]string{aName: note("Roll out the fleet"), "a-.md": note("Roll out the fleet")},
			want: []string{
				`a-.md:3:CAPSA-I017 → the title "Roll out the fleet" is also the title of "a.md"` + tail,
				`a.md:3:CAPSA-I017 → the title "Roll out the fleet" is also the title of 1 other concept` + tail}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range lintFiles(t, tc.files, LintOptions{Now: lintNow}).Findings {
				if f.Rule == ruleSharedTitle {
					got = append(got, key(&f)+" → "+f.Message)
				}
			}
			assert.Equal(t, tc.want, got, "the rule's findings, their path, line, rule and message")
		})
	}
}

// sharedTitlePath is the path of concept i of the bundle sharedTitleFindings lints.
func sharedTitlePath(i int) string { return fmt.Sprintf("notes/n%04d.md", i) }

// sharedTitleFindings lints a bundle built in memory — k current concepts under one title, no link — and gives
// the findings of CAPSA-I017 alone, in report order.
func sharedTitleFindings(t *testing.T, k int) []Finding {
	t.Helper()
	b := &Bundle{Version: KnownVersion}
	for i := range k {
		c, err := ParseConcept(strings.TrimSuffix(sharedTitlePath(i), ".md"), "notes", []byte(concept("type: Note\ntitle: Note\n", "# Note\n\nText.\n")))
		require.NoError(t, err)
		b.Concepts = append(b.Concepts, c)
	}
	rep, err := LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	var out []Finding
	for _, f := range rep.Findings {
		if f.Rule == ruleSharedTitle {
			out = append(out, f)
		}
	}
	return out
}

// The messages of a group grow with the group, not with its square: each concept has its finding, the group is
// named once, and the sum of the messages' lengths stands under a bound linear in the count of concepts. The
// measure is bytes, never a timing.
func TestLintSharedTitleMessagesAreLinear(t *testing.T) {
	const (
		shared = 1000
		// perConcept is what a concept costs the rule's messages: its finding — a sentence with a title and a
		// count — and its path, written once, in the finding that names the group.
		perConcept = 256
	)
	findings := sharedTitleFindings(t, shared)
	require.Len(t, findings, shared, "a finding on each concept of the group")
	paths, sum := make([]string, len(findings)), 0
	var named []int // the findings, by their place, that name a concept
	for i, f := range findings {
		paths[i] = f.Path
		assert.Equal(t, 3, f.Line, "%s: the finding stands on the title's line", f.Path)
		if strings.Contains(f.Message, `.md"`) {
			named = append(named, i)
		}
		sum += len(f.Message)
	}
	want := make([]string, shared)
	for i := range want {
		want[i] = sharedTitlePath(i)
	}
	assert.Equal(t, want, paths, "each concept named by its own finding, in path order")
	assert.Equal(t, []int{0}, named, "the group is named by its first finding alone")
	assert.Equal(t, shared-1, strings.Count(findings[0].Message, `.md"`), "the first finding names every other concept once")
	assert.LessOrEqual(t, sum, shared*perConcept, "the bytes of the rule's messages together")
}

// A chain into one current concept is walked once through: a walk ends on a concept already known to close
// nothing. The count is of the successors followed, one a deprecated concept, and never a timing.
func TestSupersessionWalkIsLinear(t *testing.T) {
	const chain = 2000
	for _, tc := range []struct {
		name    string
		reverse bool
	}{
		{name: "the concept nearest the current one is walked first"},
		{name: "the farthest one is walked first", reverse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLinter(LintOptions{Now: lintNow}, "0.3")
			l.concepts["z"] = &conceptSummary{id: "z", current: true}
			for i := range chain {
				id, toward := fmt.Sprintf("a%05d", i), i-1
				if tc.reverse {
					toward = i + 1
				}
				next := "z"
				if 0 <= toward && toward < chain {
					next = fmt.Sprintf("a%05d", toward)
				}
				l.concepts[id] = &conceptSummary{id: id, deprecated: true, successor: next}
			}
			l.supersessionLoops()
			assert.Empty(t, l.findings, "a chain that ends in a current concept is no finding")
			assert.Equal(t, chain, l.steps, "the successors followed, one a deprecated concept")
		})
	}
}

// A bundle may be ugly and still conformant: warnings and infos never add up to an error.
func TestLintConformantButUgly(t *testing.T) {
	rep := lintFiles(t, map[string]string{
		cName: concept("type: x\nstatus: Active\ntags: a, b\nsuperseded_by: /nope.md\nstale_after: soon\ngenerated: { by: Jane, at: 2026-01-01T00:00:00 }\nverified: { by: bob }\nsources:\n  - { title: no resource }\n",
			"Just [[text]] with [a](my file.md), [gone](/gone.md) and [up](../../up.md).\n\n## Citations\n\n```go\nnever closed\n"),
		readmeName: "# readme\n",
		"NOTES.md": "---\ntitle: no type\n---\n",
		logName:    logBody,
	}, LintOptions{Now: lintNow})
	assert.Zero(t, rep.Errors, "conformant")
	assert.Greater(t, rep.Warnings, 10, "ugly")
	assert.Positive(t, rep.Infos)
}

// The report is deterministic: ordered by path, line and rule, and equal from one run to the next.
func TestLintReportOrder(t *testing.T) {
	requireCaseSensitive(t)
	files := map[string]string{
		indexName:  "---\nokf_version: 0.3\n---\n# KB\n- [Deploy](c.md)\n- [Gone](gone.md)\n",
		cName:      concept("type: x\nstatus: Active\n", "# T\n\n[[w]] [gone](gone.md) [up](../../x.md)\n"),
		dName:      concept(fmTypeX, "# T\n"),
		"a/Foo.md": concept(fmTypeX, "# T\n"),
		"a/foo.md": concept(fmTypeX, "# T\n"),
	}
	rep := lintFiles(t, files, LintOptions{Now: lintNow})
	assert.Equal(t, rep, lintFiles(t, files, LintOptions{Now: lintNow}))
	assert.True(t, slices.IsSortedFunc(rep.Findings, func(a, b Finding) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Rule, b.Rule)
	}), "path, line, rule")
	keys := keysOf(rep)
	assert.Equal(t, []string{":0:OKF-W011", "a/Foo.md:0:CAPSA-I015", "a/Foo.md:1:OKF-I003", "a/Foo.md:2:OKF-I001"}, keys[:4])
	assert.Equal(t, []string{findIndexI008, findIndexW020, "index.md:5:OKF-I009", "index.md:6:OKF-W015"}, keys[len(keys)-4:])
	assert.Equal(t, []string{"c.md:7:OKF-I007", "c.md:7:OKF-W009", "c.md:7:OKF-W019"}, keysOf(lintFiles(t, map[string]string{cName: files[cName]}, LintOptions{Now: lintNow}), cName)[5:8])
	assert.Len(t, rep.Findings, rep.Errors+rep.Warnings+rep.Infos)
	assert.Equal(t, 5, rep.Files, "four concepts and the index")
	assert.Len(t, rep.Fixable(), 6, "the version, a title for each concept without one, and one description")

	// The JSON shape is what the MCP tool and the admin API return.
	raw, err := json.Marshal(Finding{Rule: ruleW006, Severity: SeverityWarning, Path: cName, Line: 3, Message: "m"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"rule":"OKF-W006","severity":"warning","path":"c.md","line":3,"message":"m"}`, string(raw), "no fix key without a fix")
}

// LintContent is the check before a memory_store: the rules of the file run, the rules that need the neighbours do not.
func TestLintContent(t *testing.T) {
	findings := LintContent("concepts/deploy", "concepts", []byte(concept("type: x\nstatus: Active\nsuperseded_by: /gone.md\n",
		"# T\n\nSee [gone](./gone.md) and [up](../../x.md).\n")), LintOptions{Now: lintNow})
	got := make([]string, 0, len(findings))
	for _, f := range findings {
		got = append(got, f.Rule)
	}
	assert.ElementsMatch(t, []string{ruleW006, ruleW007, "OKF-W019", ruleI001, ruleI002, "OKF-I003"}, got)
	assert.Equal(t, "concepts/deploy.md", findings[0].Path)
	assert.NotContains(t, got, "OKF-I007", "no bundle: a relative link is not known to be broken")
	assert.NotContains(t, got, ruleW008, "no bundle: the successor is not known to be missing")

	got = got[:0]
	for _, f := range LintContent("old", "", []byte(concept(retired("A retired note", "old.md"), "# T\n\nSee [it](it.md).\n")), LintOptions{}) {
		got = append(got, f.Rule)
	}
	assert.NotContains(t, got, "OKF-W024", "no bundle: one concept alone cannot show a chain")
	assert.NotContains(t, got, "OKF-I015", "no bundle: a link's target is not known to be deprecated")

	got = make([]string, 0, 1)
	for _, f := range LintContent("readme", "", []byte("# Readme\n"), LintOptions{}) {
		got = append(got, f.Rule)
	}
	assert.Equal(t, []string{"OKF-I014"}, got)
}

// A bundle of stored concepts has no root, no reserved files and no assets: it lints with what it lists, and the
// recorded version stands in for the root index.md.
func TestLintStoredBundle(t *testing.T) {
	parse := func(p, c string) *Concept {
		t.Helper()
		cpt, err := ParseConcept(p, "", []byte(c))
		require.NoError(t, err)
		return cpt
	}
	a := parse("a", concept(cleanFM, "# A\n\nSee [b](/b.md), [pic](/pic.png) and [gone](/gone.md).\n"))
	b := parse("b", concept(titled("The other side"), "# B\n"))
	rep, err := LintBundle(&Bundle{Version: "0.3", Concepts: []*Concept{a, b}}, LintOptions{Now: lintNow})
	require.NoError(t, err)
	assert.Equal(t, []string{findAI007, findAI007}, keysOf(rep, aName), "the asset is not stored, so its link reads as broken")
	assert.Equal(t, []MissingTarget{
		{Target: "gone.md", References: 1, From: []LinkPlace{{Path: "a", Line: 11}}},
		{Target: "pic.png", References: 1, From: []LinkPlace{{Path: "a", Line: 11}}},
	}, rep.MissingTargets, "a tie in target order: the asset is a target nobody wrote too; each names the concept and the line its link stands on")
	assert.Equal(t, 2, rep.Files)

	rep, err = LintBundle(&Bundle{Concepts: []*Concept{a, b}}, LintOptions{Now: lintNow, OKFVersion: "0.2"})
	require.NoError(t, err)
	assert.Equal(t, []string{findI013, findAI007, findAI007}, keysOf(rep), "an override version is read like a declared one")

	_, err = LintBundle(nil, LintOptions{})
	assert.Error(t, err)
}

// ScanBundle fails on a file it cannot read; a lenient scan collects it with its content; both keep the reserved files with theirs.
func TestScanBundleLenient(t *testing.T) {
	files := map[string]string{
		indexName: "---\nokf_version: \"0.3\"\n---\n# KB\n",
		logName:   logBody,
		"bad.md":  fmBadType,
		"ok.md":   concept(fmTypeX, "b\n"),
	}
	root := writeBundle(t, files)
	_, err := ScanBundle(root)
	require.Error(t, err, "the strict scan still fails")
	assert.Contains(t, err.Error(), "bad.md")

	b, err := ScanBundleWith(root, ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	require.Len(t, b.Concepts, 1)
	assert.Equal(t, "ok", b.Concepts[0].ID)
	require.Len(t, b.FileErrors, 1)
	assert.Equal(t, "bad.md", b.FileErrors[0].Path)
	require.Error(t, b.FileErrors[0].Err)
	assert.Equal(t, files["bad.md"], string(b.FileErrors[0].Content))
	require.Len(t, b.Reserved, 2)
	assert.Equal(t, []string{indexName, logName}, []string{b.Reserved[0].Path, b.Reserved[1].Path})
	assert.Equal(t, files[logName], string(b.Reserved[1].Content))
	assert.Equal(t, "0.3", b.Version, "the lenient scan reads the metadata too")

	strict, err := ScanBundle(writeBundle(t, map[string]string{"a/x.md": concept(fmTypeX, ""), "a/index.md": "# A\n"}))
	require.NoError(t, err)
	require.Len(t, strict.Reserved, 1)
	assert.Equal(t, "a/index.md", strict.Reserved[0].Path)
}

// The missing targets are what OKF-I007 reports one finding at a time, counted per resolved path, the most
// wanted first and a tie in target order; nothing when every link resolves.
func TestLintMissingTargets(t *testing.T) {
	files := map[string]string{
		indexName: "---\nokf_version: \"0.3\"\n---\n# KB\n",
		cName:     concept(cleanFM, "# Deploy\n\nSee [gone](/gone.md) and [gone again](gone.md).\n"),
		dName:     concept(titled("A lonely concept"), "# T\n\nItself, [again](d.md): no edge. See [wants](/wants.md) and [pic](/pic.png).\n"),
	}
	rep := lintFiles(t, files, LintOptions{Now: lintNow})
	assert.Equal(t, []MissingTarget{
		{Target: "gone.md", References: 2, From: []LinkPlace{{Path: "c", Line: 11}, {Path: "c", Line: 11}}},
		{Target: "pic.png", References: 1, From: []LinkPlace{{Path: "d", Line: 11}}},
		{Target: "wants.md", References: 1, From: []LinkPlace{{Path: "d", Line: 11}}},
	}, rep.MissingTargets, "a link a place: two links on one line are two references at one place")
	assert.Equal(t, 4, countRule(rep, "OKF-I007"), "one finding a link, as before")
	assert.Equal(t, []string{"d.md:0:CAPSA-I015", "d.md:11:OKF-I007", "d.md:11:OKF-I007"}, keysOf(rep, dName),
		"a link out to a target nobody wrote leaves the concept an island")

	rep = lintFiles(t, baseBundle(), LintOptions{Now: lintNow})
	assert.Empty(t, rep.MissingTargets, "every link resolves")

	raw, err := json.Marshal(rep)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "missing_targets", "absent, never null, when there is none")

	// Each target names where its links stand: a target more links than MostLinkPlaces point at names
	// the first of them, in path and line order, and References counts them all.
	files = map[string]string{indexName: "---\nokf_version: \"0.3\"\n---\n# KB\n"}
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		files[id+".md"] = concept(titled(strings.ToUpper(id)), "# "+strings.ToUpper(id)+"\n\nSee [gone](/gone.md).\n")
	}
	rep = lintFiles(t, files, LintOptions{Now: lintNow})
	assert.Equal(t, []MissingTarget{{Target: "gone.md", References: 7, From: []LinkPlace{
		{Path: "a", Line: 11}, {Path: "b", Line: 11}, {Path: "c", Line: 11}, {Path: "d", Line: 11}, {Path: "e", Line: 11},
	}}}, rep.MissingTargets)
}

// A broken link's finding says where the link resolves from and to — the path the missing targets name — and,
// when the link as written names a file of the bundle read from its root, the link from the root to write
// instead: a link is read from the concept's own folder, and one that starts with / from the root. A concept at
// the root keeps the short wording.
func TestLintBrokenLinkSaysWhereItResolves(t *testing.T) {
	const root = "---\nokf_version: \"0.3\"\n---\n# KB\n"
	files := map[string]string{
		indexName:            root,
		"readme.md":          concept(titled("Read me"), "# Read me\n\nSee [gone](gone.md).\n"),
		"coffee/roasting.md": concept(titled("Roasting coffee"), "# Roasting\n\n Beans.\n"),
		"tea/cup.md":         concept(titled("A cup of tea"), "# Cup\n\n Tea.\n"),
		"coffee/brew.md": concept(titled("Brewing coffee"), "# Brew\n\n"+
			"See [a](coffee/roasting.md), [b](../gone/deep.md), [c](grind.md), [d](coffee/), [e](tea/cup.md) and [f](roasting.md).\n"),
	}
	rep := lintFiles(t, files, LintOptions{Now: lintNow})
	messages := func(p string) []string {
		var out []string
		for _, f := range rep.Findings {
			if f.Path == p && f.Rule == "OKF-I007" {
				out = append(out, f.Message)
			}
		}
		return out
	}
	assert.Equal(t, []string{`the link target "gone.md" is not in the bundle: knowledge that nobody has written yet (§6.1)`}, messages("readme.md"),
		"a concept at the root: the link is the path")
	assert.Equal(t, []string{
		`the link target "coffee/roasting.md" resolves from coffee/ to "coffee/coffee/roasting.md", which is not in the bundle: knowledge that nobody has written yet (§6.1); ` +
			`"coffee/roasting.md" is in the bundle: a link is read from the concept's own folder, so write "/coffee/roasting.md" — one that starts with / is read from the bundle's root`,
		`the link target "../gone/deep.md" resolves from coffee/ to "gone/deep.md", which is not in the bundle: knowledge that nobody has written yet (§6.1)`,
		`the link target "grind.md" resolves from coffee/ to "coffee/grind.md", which is not in the bundle: knowledge that nobody has written yet (§6.1)`,
		`the link target "coffee/" resolves from coffee/ to "coffee/coffee", which is not in the bundle: knowledge that nobody has written yet (§6.1); ` +
			`"coffee/" is in the bundle: a link is read from the concept's own folder, so write "/coffee/" — one that starts with / is read from the bundle's root`,
		`the link target "tea/cup.md" resolves from coffee/ to "coffee/tea/cup.md", which is not in the bundle: knowledge that nobody has written yet (§6.1); ` +
			`"tea/cup.md" is in the bundle: a link is read from the concept's own folder, so write "/tea/cup.md" — one that starts with / is read from the bundle's root`,
	}, messages("coffee/brew.md"), "in the order of the links: each with the path it resolves to, and the link from the root to write where the one written names a file of the bundle")
	targets := make([]string, 0, len(rep.MissingTargets))
	for _, m := range rep.MissingTargets {
		targets = append(targets, m.Target)
	}
	assert.Equal(t, []string{"coffee/coffee", "coffee/coffee/roasting.md", "coffee/grind.md", "coffee/tea/cup.md", "gone.md", "gone/deep.md"}, targets,
		"the paths the findings name are the targets the report ranks")
}

// Hygiene is never an error: a bundle may be a mess and still conformant.
func TestLintHygieneIsNeverAnError(t *testing.T) {
	rep := lintFiles(t, map[string]string{
		cName: concept("type: x\nkind: fact\ntitle: Mess\n", "# T\n\n"+strings.Repeat("a", GiantBodyBytes)+"\nSee [gone](/gone.md).\n"),
	}, LintOptions{Now: lintNow})
	assert.Zero(t, rep.Errors, "conformant")
	assert.Equal(t, 2, rep.Warnings, "a key nobody knows and a giant body")
	assert.Equal(t, []string{findI013, "c.md:0:CAPSA-I015", "c.md:1:OKF-I003", "c.md:2:OKF-I002", "c.md:3:CAPSA-W005", "c.md:4:CAPSA-I016", "c.md:6:CAPSA-W006", "c.md:9:OKF-I007"},
		keysOf(rep), "an island too: a link to a target nobody wrote is no edge")
	assert.Equal(t, []MissingTarget{{Target: "gone.md", References: 1, From: []LinkPlace{{Path: "c", Line: 9}}}}, rep.MissingTargets)
}

func countRule(rep *LintReport, id string) int {
	n := 0
	for _, f := range rep.Findings {
		if f.Rule == id {
			n++
		}
	}
	return n
}

// The hygiene rules of one file run on a draft, and those that need the neighbours do not.
func TestLintContentHygiene(t *testing.T) {
	findings := LintContent("concepts/deploy", "concepts", []byte(concept("type: x\nkind: fact\ntitle: Mess\n", "# T\n\n"+strings.Repeat("a", GiantBodyBytes)+"\n")), LintOptions{Now: lintNow})
	got := make([]string, 0, len(findings))
	for _, f := range findings {
		got = append(got, key(&f))
		assert.Contains(t, []string{"OKF-I003", "OKF-I002", "CAPSA-W005", "CAPSA-I016", "CAPSA-W006"}, f.Rule, "no rule of the bundle runs on one file")
	}
	assert.Equal(t, []string{"concepts/deploy.md:1:OKF-I003", "concepts/deploy.md:2:OKF-I002", "concepts/deploy.md:3:CAPSA-W005", "concepts/deploy.md:4:CAPSA-I016", "concepts/deploy.md:6:CAPSA-W006"}, got)
}

// The registry is the contract an agent filters on.
func TestRulesRegistry(t *testing.T) {
	rules := Rules()
	require.Len(t, rules, 64)
	seen := map[string]bool{}
	for _, r := range rules {
		assert.False(t, seen[r.ID], "%s is unique", r.ID)
		seen[r.ID] = true
		assert.Regexp(t, `^(OKF|CAPSA)-[EWI]\d{3}$`, r.ID)
		assert.Contains(t, []Severity{SeverityError, SeverityWarning, SeverityInfo}, r.Severity)
		assert.Equal(t, strings.Split(r.ID, "-")[1][:1], strings.ToUpper(string(r.Severity[0])), "%s: the id names its severity", r.ID)
		assert.NotEmpty(t, r.Description)
		assert.NotEmpty(t, r.Section)
		got, ok := RuleByID(r.ID)
		assert.True(t, ok)
		assert.Equal(t, r, got)
	}
	assert.True(t, slices.IsSortedFunc(rules, func(a, b Rule) int { return ruleOrder(&a, &b) }),
		"the spec's rules, then capsa's; errors, warnings, infos; by number")
	_, ok := RuleByID("OKF-E999")
	assert.False(t, ok)
	rules[0].Description = "changed"
	got, _ := RuleByID("OKF-E001")
	assert.NotEqual(t, "changed", got.Description, "Rules returns a copy")
}

// ruleOrder is the order of the registry: the spec's rules before capsa's, errors before warnings before infos, then by number.
func ruleOrder(a, b *Rule) int {
	sev := map[byte]int{'E': 0, 'W': 1, 'I': 2}
	rank := func(r *Rule) [3]int {
		n, _ := strconv.Atoi(r.ID[5:])
		if strings.HasPrefix(r.ID, "CAPSA-") {
			return [3]int{1, sev[r.ID[6]], n}
		}
		return [3]int{0, sev[r.ID[4]], n}
	}
	x, y := rank(a), rank(b)
	for i := range x {
		if x[i] != y[i] {
			return x[i] - y[i]
		}
	}
	return 0
}

func TestActorOK(t *testing.T) {
	for _, tc := range []struct {
		actor string
		ok    bool
	}{
		{"human:ahormati", true}, {"team:finance-fpa", true}, {"process:nightly", true}, {"reference_agent/gemini-2.5-pro", true},
		{"cli+capsa:lint", true}, {"a-b.c:d", true},
		{"Jane Doe", false}, {"human:", false}, {"/model", false}, {"tool/", false}, {"human:a b", false}, {"", false}, {"1tool:x", false},
	} {
		assert.Equal(t, tc.ok, actorOK(tc.actor), "%q", tc.actor)
	}
}

func TestScanBody(t *testing.T) {
	sc := scanBody(strings.Split("# One\n\nText [a](x.md \"t\") [b](<y z.md>) ![i](p.png)\n[[w]] [^f] `[^code]`\n\n```go\n# no\n[c](d.md)\n```\n\n### Skips\n\n    [indented](code.md)\n[q]: ref.md \"title\"\n", "\n"), 10)
	require.Len(t, sc.headings, 2)
	assert.Equal(t, bodyHeading{level: 1, text: "One", line: 10, from: 0}, sc.headings[0])
	assert.Equal(t, bodyHeading{level: 3, text: "Skips", line: 20, from: 1}, sc.headings[1])
	require.Len(t, sc.links, 4)
	assert.Equal(t, bodyLink{target: "x.md", tail: " [b](<y z.md>) ![i](p.png)", line: 12}, sc.links[0])
	assert.Equal(t, "y z.md", sc.links[1].target)
	assert.Equal(t, "p.png", sc.links[2].target)
	assert.Equal(t, bodyLink{target: "ref.md", line: 23}, sc.links[3])
	assert.Equal(t, []string{"w"}, []string{sc.wikilinks[0].target})
	assert.Equal(t, []string{"f"}, []string{sc.footnotes[0].target})
	assert.Zero(t, sc.openFence)
	assert.Equal(t, 10, sc.firstLine)

	sc = scanBody([]string{"# Computation", "", "```sql", "SELECT 1"}, 1)
	assert.True(t, sc.computationFence)
	assert.Equal(t, 3, sc.openFence)
	assert.Zero(t, scanBody([]string{"", "  "}, 1).firstLine)
}

// The description of an index entry is the text after its link.
func TestHasDescription(t *testing.T) {
	assert.False(t, hasDescription("") || hasDescription(" \n") || hasDescription(" - ") || hasDescription(" –.\n"))
	assert.True(t, hasDescription(" - How to deploy.") && hasDescription(": the thing"))
}

// requireCaseSensitive skips the test where two files cannot differ by case alone: the filesystem of Windows, and
// of macOS as it comes, keeps one of the two — the second write replaces the first — and the bundle the test
// builds cannot exist there. A bundle on such a filesystem has no paths that differ only by case to lint.
func requireCaseSensitive(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	lower, upper := filepath.Join(dir, "probe"), filepath.Join(dir, "PROBE")
	require.NoError(t, os.WriteFile(lower, []byte("lower"), 0o600))
	require.NoError(t, os.WriteFile(upper, []byte("upper"), 0o600))
	text, err := os.ReadFile(lower)
	require.NoError(t, err)
	if string(text) == "upper" {
		t.Skip("two files cannot differ by case alone on this filesystem: the second replaced the first")
	}
}

// lintOne lints one file through LintContent and lists the findings of one rule, as "line: message".
func lintOne(t *testing.T, content, rule string) []string {
	t.Helper()
	var out []string
	for _, f := range LintContent("concepts/one", "concepts", []byte(content), LintOptions{Now: lintNow}) {
		if f.Rule == rule {
			out = append(out, strconv.Itoa(f.Line)+": "+f.Message)
		}
	}
	return out
}

// laterSays is the end of a date's message.
const laterSays = ", later than now (2026-12-02): a clock ahead, a year mistyped, or a record that was not made (§5.2)"

// datedFM is a concept whose generated and verified events share one `at`: generated on line 5, verified on line 6.
func datedFM(at string) string {
	return "type: Fact\ntitle: A dated fact\ndescription: When it was made.\n" +
		"generated: { by: human:alice, at: " + at + " }\nverified: { by: human:bob, at: " + at + " }\n"
}

// A date of record in the future (OKF-W025) is read against Now, never against the wall clock.
func TestLintDateInTheFuture(t *testing.T) {
	cases := []struct {
		name string
		fm   string
		want []string
	}{
		{name: "dated now", fm: datedFM(`"2026-12-02T12:00:00Z"`)},
		{name: "a second before now", fm: datedFM(`"2026-12-02T11:59:59Z"`)},
		{name: "a second after now", fm: datedFM(`"2026-12-02T12:00:01Z"`),
			want: []string{"5: generated.at is 2026-12-02T12:00:01Z" + laterSays, "6: verified[0].at is 2026-12-02T12:00:01Z" + laterSays}},
		{name: "the day of now, a full-date", fm: datedFM(`2026-12-02`)},
		{name: "tomorrow, a full-date: a day is given its whole length", fm: datedFM(`2026-12-03`)},
		{name: "two days ahead, a full-date", fm: datedFM(`2026-12-04`),
			want: []string{"5: generated.at is 2026-12-04" + laterSays, "6: verified[0].at is 2026-12-04" + laterSays}},
		{name: "another offset, the same instant as now", fm: datedFM(`"2026-12-02T15:00:00+03:00"`)},
		{name: "of another form: OKF-W002's alone", fm: datedFM(`June the first`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, lintOne(t, concept(tc.fm, "# A dated fact\n\nWhen it was made.\n"), "OKF-W025"))
		})
	}
	t.Run("of another form is OKF-W002's", func(t *testing.T) {
		assert.Len(t, lintOne(t, concept(datedFM(`June the first`), "# A dated fact\n\nWhen it was made.\n"), "OKF-W002"), 2)
	})
}

// stale_after is a bound, not a record: one ahead is a fresh concept, and neither OKF-W025 nor OKF-I005 speaks of it.
func TestLintStaleAfterAheadIsNoRecord(t *testing.T) {
	content := concept(cleanFM+"stale_after: 2999-01-01\n", "# Deploy\n\nRun the playbook.\n")
	assert.Empty(t, lintOne(t, content, "OKF-W025"))
	assert.Empty(t, lintOne(t, content, "OKF-I005"))
}

// A source's last_modified is a date of record too, reported on its own line.
func TestLintDateInTheFutureSource(t *testing.T) {
	content := concept("type: Fact\ntitle: A sourced fact\ndescription: Where it came from.\nsources:\n  - id: s1\n    resource: https://example.com/a\n    last_modified: 2030-01-05\n", "# A sourced fact\n\nA claim.\n")
	assert.Equal(t, []string{"8: sources[0].last_modified is 2030-01-05" + strings.Replace(laterSays, "§5.2", "§5.1", 1)}, lintOne(t, content, "OKF-W025"))
}

// A date of record reached through a YAML alias (OKF-W025) gives the finding the form written in place gives — the
// event, the list and the date itself —, on the line of the alias, where the reader meets it. The anchors stand under
// an extension key, which the consumer keeps as it is. Now is 2026-12-02.
func TestLintDateInTheFutureThroughAlias(t *testing.T) {
	const head = "type: Fact\ntitle: A dated fact\ndescription: When it was made.\n"
	const first, second = "2030-01-01T00:00:00Z", "2030-01-02T00:00:00Z"
	const source = "sources:\n  - id: s1\n    resource: https://example.com/a\n    last_modified: "
	// sourceSays is the source's finding: the same message, under the section of sources.
	var sourceSays = "sources[0].last_modified is " + first + strings.Replace(laterSays, "§5.2", "§5.1", 1)
	body := "# A dated fact\n\nWhen it was made.\n"
	said := [][]string{
		{"5: generated.at is " + first + laterSays, "7: verified[0].at is " + second + laterSays, "8: verified[1].at is " + first + laterSays, "12: " + sourceSays},
		{"10: generated.at is " + first + laterSays, "11: verified[0].at is " + second + laterSays, "11: verified[1].at is " + first + laterSays, "15: " + sourceSays},
	}
	cases := []struct {
		name string
		fm   string
		want []string
	}{
		{name: "written in place", fm: head +
			"generated: { by: human:bob, at: " + first + " }\n" +
			"verified:\n  - { by: human:bob, at: " + second + " }\n  - { by: human:bob, at: " + first + " }\n" +
			source + first + "\n", want: said[0]},
		{name: "an event, a list and a date, each through an alias", fm: head +
			"x-capsa-shape:\n" +
			"  event: &event { by: human:bob, at: &when " + first + " }\n" +
			"  events: &events\n" +
			"    - { by: human:bob, at: " + second + " }\n" +
			"    - { by: human:bob, at: *when }\n" +
			"generated: *event\n" +
			"verified: *events\n" +
			source + "*when\n", want: said[1]},
	}
	var messages [][]string
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := lintOne(t, concept(tc.fm, body), "OKF-W025")
			assert.Equal(t, tc.want, got)
			messages = append(messages, withoutLine(got))
		})
	}
	// The two forms say the same; only the lines differ.
	assert.Equal(t, messages[0], messages[1])

	t.Run("a list of aliases: each finding on its own alias, not on the anchor", func(t *testing.T) {
		fm := head + "generated: &a { by: human:bob, at: " + first + " }\nverified:\n  - *a\n  - *a\n"
		assert.Equal(t, []string{"5: generated.at is " + first + laterSays, "7: verified[0].at is " + first + laterSays, "8: verified[1].at is " + first + laterSays}, lintOne(t, concept(fm, body), "OKF-W025"))
	})
	t.Run("an alias to a date in the past", func(t *testing.T) {
		fm := head + "x-capsa-shape:\n  event: &event { by: human:bob, at: &when 2020-01-01T00:00:00Z }\n  events: &events\n    - { by: human:bob, at: *when }\n" +
			"generated: *event\nverified: *events\n" + source + "*when\n"
		assert.Empty(t, lintOne(t, concept(fm, body), "OKF-W025"))
	})
	t.Run("an alias to an event with no date", func(t *testing.T) {
		fm := head + "x-capsa-shape:\n  event: &event { by: human:bob }\n  events: &events\n    - { by: human:bob }\ngenerated: *event\nverified: *events\n"
		assert.Empty(t, lintOne(t, concept(fm, body), "OKF-W025"))
	})
}

// withoutLine is a list of lintOne without the line of each finding.
func withoutLine(findings []string) []string {
	out := make([]string, len(findings))
	for i, f := range findings {
		_, out[i], _ = strings.Cut(f, ": ")
	}
	return out
}

// Two headings of one body with the same text (OKF-W026): the second and every one after are reported, the first stands,
// and a code fence hides its lines. The body starts on line 6.
func TestLintHeadingsAlike(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{name: "unique", body: "# Parts\n\n## Steps\n\nDo it.\n\n## Checks\n\nLook.\n"},
		{name: "alike inside a code fence", body: "# Parts\n\n```text\n## Same\n## Same\n```\n\n## Real\n\nText.\n"},
		{name: "alike, one case apart, with more spaces", body: "# Parts\n\n## Steps\n\nDo it.\n\n##   steps\n\nAgain.\n\n## Steps\n\nOnce more.\n",
			want: []string{"12: the heading \"steps\" is already on line 8: a link's anchor and memory_get's section cannot tell the two apart; name each section once (§4.2)",
				"16: the heading \"Steps\" is already on line 8: a link's anchor and memory_get's section cannot tell the two apart; name each section once (§4.2)"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, lintOne(t, concept("type: Fact\ntitle: Parts of a fact\ndescription: The parts.\n", tc.body), "OKF-W026"))
		})
	}
}

// Two headings alike that look like a secret (OKF-W026) are never quoted: the finding names the two lines and the
// heading's length, and neither the key nor a part of it reaches the message. The body starts on line 6.
func TestLintHeadingsAlikeSecretIsNotQuoted(t *testing.T) {
	const fm = "type: Fact\ntitle: Two keys\ndescription: The keys.\n"
	key := "ghp_" + fakeTail
	heading := "## Sign in with " + key
	got := lintOne(t, concept(fm, heading+"\n\nText.\n\n"+heading+"\n\nAgain.\n"), "OKF-W026")
	assert.Equal(t, []string{"10: a heading that looks like a secret, " + strconv.Itoa(utf8.RuneCountInString("Sign in with "+key)) +
		" characters, on line 10 is already on line 6" + alikeSays}, got)
	assert.NotContains(t, got[0], key)
	for i := 0; i+4 <= len(key); i++ {
		assert.NotContains(t, got[0], key[i:i+4], "no part of the key reaches the message")
	}

	t.Run("a plain heading is quoted as before", func(t *testing.T) {
		assert.Equal(t, []string{"10: the heading \"Sign in\" is already on line 6" + alikeSays},
			lintOne(t, concept(fm, "## Sign in\n\nText.\n\n## Sign in\n\nAgain.\n"), "OKF-W026"))
	})
}

// A document too long (CAPSA-I019) is over the bound, never at it. The heading is four words of the body.
func TestLintDocumentLong(t *testing.T) {
	const heading = "# A long fact\n\n"
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }
	cases := []struct {
		name string
		body string
		want []string
	}{
		{name: "one word under the bound", body: words(longDocumentWords - 5)},
		{name: "at the bound", body: words(longDocumentWords - 4)},
		{name: "one word over the bound", body: words(longDocumentWords - 3),
			want: []string{"6: the body is 401 words, over the 400 a document is given: split it in concepts that each hold one thing, linked"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, lintOne(t, concept("type: Fact\ntitle: A long fact\ndescription: Long.\n", heading+tc.body+"\n"), "CAPSA-I019"))
		})
	}
}

// A conformant bundle lints to zero errors with every rule on: the smoke fixtures.
func TestLintSmokeFixturesAreConformant(t *testing.T) {
	b, err := ScanBundle(filepath.Join("..", "testdata", "smoke"))
	require.NoError(t, err)
	rep, err := LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	assert.Zero(t, rep.Errors, "conformant")
}

// The public corpus (svetlovtech/capsa-eval) lints to zero errors with every rule on; OKF_EVAL_CORPUS names its bundle,
// and without it the test skips on purpose: the material is not in the tree.
func TestLintPublicCorpusConformant(t *testing.T) {
	root := os.Getenv("OKF_EVAL_CORPUS")
	if root == "" {
		t.Skip("OKF_EVAL_CORPUS names no bundle")
	}
	b, err := ScanBundleWith(root, ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	rep, err := LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	assert.Zero(t, rep.Errors, "conformant")
}

// OKF-W002 reads a timestamp through a YAML alias as OKF-W025 does: the value the alias stands for is judged, and
// the finding is on the alias-use line — the list's for an entry of a list reached through one.
func TestLintTimestampThroughAlias(t *testing.T) {
	const head = "type: Fact\ntitle: A dated fact\ndescription: When it was made.\n"
	const bad, good = "June the first", "2020-01-01T00:00:00Z"
	const said = " is not an RFC 3339 date-time with an offset (2026-06-30T14:00:00Z), nor a full-date (2026-06-30); capsa reads it as absent (§5)"
	body := "# A dated fact\n\nWhen it was made.\n"
	t.Run("an event through an alias: on the alias's line", func(t *testing.T) {
		fm := head + "x-capsa-shape:\n  shape: &shape { by: human:bob, at: " + bad + " }\ngenerated: *shape\n"
		assert.Equal(t, []string{"7: generated.at" + said}, lintOne(t, concept(fm, body), "OKF-W002"))
	})
	t.Run("a list through an alias: each entry on the list's alias line", func(t *testing.T) {
		fm := head + "x-capsa-shape:\n  events: &events\n    - { by: human:bob, at: " + bad + " }\n    - { by: human:bob, at: " + good + " }\n" +
			"  list: &list\n    - { id: s1, resource: /a.md, last_modified: " + bad + " }\nverified: *events\nsources: *list\n"
		assert.Equal(t, []string{"11: verified[0].at" + said, "12: sources[0].last_modified" + said}, lintOne(t, concept(fm, body), "OKF-W002"))
	})
	t.Run("an alias to a well-formed one is not reported", func(t *testing.T) {
		fm := head + "x-capsa-shape:\n  shape: &shape { by: human:bob, at: &when " + good + " }\ngenerated: *shape\n" +
			"verified:\n  - { by: human:bob, at: *when }\nsources:\n  - { id: s1, resource: /a.md, last_modified: *when }\n"
		assert.Empty(t, lintOne(t, concept(fm, body), "OKF-W002"))
	})
}

// A concept written with bare returns lints as its twin of line feeds: the linter reads a line end as the parser
// does, in one pass.
func TestLintBareReturns(t *testing.T) {
	cr := "---\rtype: Note\rtitle: A note\rdescription: What it says.\rgenerated: { by: human:bob, at: June the first }\r---\r\r# A note\r\rText.\r"
	var a, b []string
	for content, out := range map[string]*[]string{cr: &a, strings.ReplaceAll(cr, "\r", "\n"): &b} {
		for _, f := range LintContent("concepts/one", "concepts", []byte(content), LintOptions{Now: lintNow}) {
			*out = append(*out, strconv.Itoa(f.Line)+":"+f.Rule)
		}
	}
	assert.Equal(t, []string{"5:OKF-W002"}, b)
	assert.Equal(t, b, a)
}

// A urlServer answers as its routes say and counts its hits; one of them is slow, one answers a HEAD with 405.
type urlServer struct {
	*httptest.Server
	hits   atomic.Int32
	method atomic.Int32 // the GETs /method had
}

func newURLServer(t *testing.T) *urlServer {
	t.Helper()
	s := &urlServer{}
	status := map[string]int{"/ok": http.StatusOK, "/gone": http.StatusNotFound, "/moved": http.StatusGone, "/down": http.StatusInternalServerError,
		"/q": http.StatusNotFound, "/closed": http.StatusForbidden, "/teapot": http.StatusTeapot}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		if r.URL.Path == "/slow" {
			time.Sleep(300 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path == "/method" {
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			s.method.Add(1)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status[r.URL.Path])
	}))
	t.Cleanup(s.Close)
	return s
}

// urlDoc is a concept carrying external URLs, as a bundle in memory.
func urlDoc(t *testing.T, id, body string) *Concept {
	t.Helper()
	c, err := ParseConcept(id, "concepts", []byte("---\ntype: Note\ntitle: A note\ndescription: What it says.\ngenerated: { by: human:bob, at: \"2026-06-20T00:00:00Z\" }\n---\n"+body))
	require.NoError(t, err)
	return c
}

func urlFindings(t *testing.T, b *Bundle, client *http.Client) []string {
	t.Helper()
	rep, err := LintBundle(b, LintOptions{URLClient: client})
	require.NoError(t, err)
	var out []string
	for _, f := range rep.Findings {
		if f.Rule == RuleURL {
			assert.Equal(t, SeverityWarning, f.Severity)
			out = append(out, f.Path+":"+strconv.Itoa(f.Line)+": "+f.Message)
		}
	}
	return out
}

// CAPSA-W010 asks an external URL once, by HEAD and by GET on 405, and reports one that does not answer or
// answers 404, 410 or a 5xx — without the query and the fragment of the URL, and with nothing of the answer.
func TestLintURLUnreachable(t *testing.T) {
	srv := newURLServer(t)
	base := srv.URL
	b := &Bundle{Concepts: []*Concept{
		urlDoc(t, "concepts/one", "# One\n\nSee [a]( "+base+"/ok) and [b]("+base+"/gone) and [c]("+base+"/moved).\n\n[d]("+base+"/down)\n"),
		urlDoc(t, "concepts/two", "# Two\n\n[e]("+base+"/closed) [f]("+base+"/teapot) [g]("+base+"/method) [h](mailto:a@example.com) [i](ftp://example.com/x).\n"),
	}}
	got := urlFindings(t, b, srv.Client())
	assert.Equal(t, []string{
		"concepts/one.md:9: the link " + base + "/gone answers 404: a reader following it finds nothing",
		"concepts/one.md:9: the link " + base + "/moved answers 410: a reader following it finds nothing",
		"concepts/one.md:11: the link " + base + "/down answers 500: a reader following it finds nothing",
		"concepts/two.md:9: the link " + base + "/method answers 404: a reader following it finds nothing",
	}, got, "a 200, a 403, a 418 and a URL of another scheme are answers")
	assert.Equal(t, int32(1), srv.method.Load(), "the HEAD refused with 405 was asked again, by GET alone")

	t.Run("the same URL in two concepts is one ask, a finding on each line", func(t *testing.T) {
		hits := srv.hits.Load()
		got := urlFindings(t, &Bundle{Concepts: []*Concept{
			urlDoc(t, "concepts/a", "# A\n\n[x]("+base+"/gone) and [y]("+base+"/gone#top).\n"),
			urlDoc(t, "concepts/b", "# B\n\n[z]("+base+"/gone).\n"),
		}}, srv.Client())
		assert.Equal(t, []string{
			"concepts/a.md:9: the link " + base + "/gone answers 404: a reader following it finds nothing",
			"concepts/a.md:9: the link " + base + "/gone answers 404: a reader following it finds nothing",
			"concepts/b.md:9: the link " + base + "/gone answers 404: a reader following it finds nothing",
		}, got)
		assert.Equal(t, int32(1), srv.hits.Load()-hits, "a fragment is no part of a URL's ask")
	})

	t.Run("a URL with a query is printed without it", func(t *testing.T) {
		got := urlFindings(t, &Bundle{Concepts: []*Concept{urlDoc(t, "concepts/q", "# Q\n\n[x]("+base+"/q?token=abc123#frag).\n")}}, srv.Client())
		assert.Equal(t, []string{"concepts/q.md:9: the link " + base + "/q answers 404: a reader following it finds nothing"}, got)
	})

	t.Run("a timeout is unreachable, by the client's own clock", func(t *testing.T) {
		got := urlFindings(t, &Bundle{Concepts: []*Concept{urlDoc(t, "concepts/slow", "# Slow\n\n[x]("+base+"/slow).\n")}}, &http.Client{Timeout: 50 * time.Millisecond})
		assert.Equal(t, []string{"concepts/slow.md:9: the link " + base + "/slow did not answer in ten seconds: a reader following it finds nothing"}, got)
	})

	t.Run("the frontmatter's URLs are read as the body's", func(t *testing.T) {
		c, err := ParseConcept("concepts/fm", "concepts", []byte("---\ntype: Note\ntitle: A note\ndescription: What it says.\nresource: "+base+"/gone\nsources:\n  - id: s1\n    resource: "+base+"/moved\ngenerated: { by: human:bob, at: \"2026-06-20T00:00:00Z\" }\n---\n# A note\n\nSee [it]("+base+"/down).\n"))
		require.NoError(t, err)
		got := urlFindings(t, &Bundle{Concepts: []*Concept{c}}, srv.Client())
		assert.Equal(t, []string{
			"concepts/fm.md:5: `resource` " + base + "/gone answers 404: a reader following it finds nothing",
			"concepts/fm.md:8: `sources[0].resource` " + base + "/moved answers 410: a reader following it finds nothing",
			"concepts/fm.md:13: the link " + base + "/down answers 500: a reader following it finds nothing",
		}, got)
	})

	t.Run("without a client the server is never asked", func(t *testing.T) {
		hits := srv.hits.Load()
		assert.Empty(t, urlFindings(t, b, nil))
		rep, err := LintBundle(b, LintOptions{})
		require.NoError(t, err)
		var asked int
		for _, f := range rep.Findings {
			if f.Rule == RuleURL {
				asked++
			}
		}
		assert.Zero(t, asked, "no URL was asked, so no warning of one")
		assert.Equal(t, hits, srv.hits.Load())
	})
}

// At most eight URLs are asked at a time.
func TestLintURLsEightAtATime(t *testing.T) {
	var mu sync.Mutex
	live, most := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		live++
		most = max(most, live)
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		live--
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	links := make([]string, 0, 20)
	for i := range 20 {
		links = append(links, fmt.Sprintf("[x%d](%s/%d)", i, srv.URL, i))
	}
	assert.Empty(t, urlFindings(t, &Bundle{Concepts: []*Concept{urlDoc(t, "concepts/many", "# Many\n\n"+strings.Join(links, " ")+"\n")}}, srv.Client()))
	mu.Lock()
	defer mu.Unlock()
	assert.LessOrEqual(t, most, 8)
}

// OKF-E001 carries the cause: the parser's problem for a frontmatter that does not parse, the linter's
// own sentence for a TypeError — and a value of the file is in neither.
func TestLintFrontmatterCause(t *testing.T) {
	for _, tc := range []struct {
		name, fm, want string
		line           int
	}{
		{"a value holding a colon-space unquoted", "type: Note\ntitle: one: two\n",
			"the frontmatter does not parse as YAML (§4): " + YAMLProblemMappingValues, 3},
		{"a list as a key, a TypeError", "type: Note\n[a, b]: 1\n", "the frontmatter does not parse as YAML (§4): " + yamlNoScalarKey, 3},
		{"a sequence that never closes", "type: [oops\n", "the frontmatter does not parse as YAML (§4): did not find expected ',' or ']'", 2},
		{"an anchor that is nowhere, a message quoting the file", "type: Note\ntags: *v4lue-th4t-must-n0t-sh0w\n", "the frontmatter does not parse as YAML (§4)", 1}, // the parser's message names no line: the block's first
	} {
		t.Run(tc.name, func(t *testing.T) {
			findings := LintContent("concepts/x", "concepts", []byte(concept(tc.fm, "# T\n\nBody.\n")), LintOptions{})
			var got []string
			for _, f := range findings {
				if f.Rule == "OKF-E001" {
					got = append(got, f.Message)
					assert.Equal(t, tc.line, f.Line, "the finding keeps its line: the file's")
					assert.Equal(t, SeverityError, f.Severity, "the finding keeps its severity")
				}
				assert.NotContains(t, f.Message, "v4lue-th4t-must-n0t-sh0w", "a value of the file never enters a finding")
			}
			assert.Equal(t, []string{tc.want}, got)
		})
	}
}
