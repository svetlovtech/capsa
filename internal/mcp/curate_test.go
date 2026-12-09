package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The litter of a curate pass, beside the three concepts of the smoke bundle: two islands that
// belong beside a concept each, a pair on one subject, one stale concept and one without a
// description. The titles and the bodies are the notes' own.
const (
	canaryPath   = "notes/canary"
	beaconPath   = "notes/beacon-port"
	retention    = "notes/udp-retention"
	untitledDesc = "notes/no-description"

	canary = "---\ntype: Note\ntitle: Harbor canary rollout\ndescription: The Harbor fleet takes a canary build before the whole fleet moves.\n---\n# Harbor canary rollout\n\nThe Harbor fleet takes a canary build before the whole fleet moves to it.\n"
	beacon = "---\ntype: Note\ntitle: The lighthouse's port\ndescription: The port the lighthouse of the Harbor stack listens on.\n---\n# The lighthouse's port\n\nThe lighthouse listens on one port of the Harbor stack; the port is in the fleet registry.\n"
)

// pairConcepts is the pair on one subject: one title, two bodies, each linked out to the pipeline
// so that neither is an island.
func pairConcepts() [2]string {
	return [2]string{
		"---\ntype: Note\ntitle: Metrics collector\ndescription: The collector batches the samples of the Harbor agents.\n---\n# Metrics collector\n\nThe collector batches the samples of the Harbor agents before the warehouse. See the [telemetry pipeline](/concepts/telemetry-pipeline.md).\n\n## Retention\n\nThe collector keeps a batch for one minute.\n",
		"---\ntype: Note\ntitle: Metrics collector\ndescription: The collector's batch is one minute long.\n---\n# Metrics collector\n\nThe collector's batch is one minute long, then it goes to the warehouse. See the [telemetry pipeline](/concepts/telemetry-pipeline.md).\n\n## Retention\n\nOne minute, no longer.\n",
	}
}

// idOf is a concept's id as the tools take it: a finding names the file, with its suffix.
func idOf(path string) string { return strings.TrimSuffix(path, ".md") }

// TestCuratePassOverALitter walks the checklist of the capsa-curate skill over the smoke bundle
// and the litter, on the tools as they are: the figures of memory_health are the findings of
// okf_lint counted by rule, the concepts a finding names are read before they are proposed, and
// the writes the plan lists move the figures. The bytes of every answer are logged — a
// measurement for the report of the pass, never an assertion: they move with the schemas.
func TestCuratePassOverALitter(t *testing.T) {
	f := newFixture(t)
	reader := f.endpoint(t, f.plain[tokenReader])
	writer := f.endpoint(t, f.plain[tokenWriter])
	// A verified event is written by an admin token alone: one of the three carries one.
	for _, name := range []string{"deploys", "harbor-lighthouse", "telemetry-pipeline"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "smoke", "concepts", name+".md"))
		require.NoError(t, err)
		_, _, err = f.svc.PutConcept(t.Context(), f.token(t, tokenAdmin), opsBundle, "concepts/"+name, string(raw))
		require.NoError(t, err)
	}
	f.put(t, opsBundle, canaryPath, canary)
	f.put(t, opsBundle, beaconPath, beacon)
	for path, content := range map[string]string{"notes/collector": pairConcepts()[0], "notes/collector-flow": pairConcepts()[1]} {
		f.put(t, opsBundle, path, content)
	}
	f.put(t, opsBundle, retention, "---\ntype: Note\ntitle: UDP retention\ndescription: How long the collector keeps a batch over UDP.\nstale_after: 2020-01-01\n---\n# UDP retention\n\nThirty seconds, per the [telemetry pipeline](/concepts/telemetry-pipeline.md).\n")
	f.put(t, opsBundle, untitledDesc, "---\ntype: Note\ntitle: No description\n---\n# No description\n\nThe first prose line is the [deploys](/concepts/deploys.md) neighbour.\n")

	// A read of the pass: the call, its answer as a client parses it, and its bytes on the wire.
	calls, bytes := 0, 0
	read := func(name, args string) map[string]any {
		env, text := reader.call(name, args)
		require.False(t, env.Result.IsError, "%s failed: %s", name, text)
		calls++
		bytes += len(text)
		t.Logf("%d. %s %s — %d B", calls, name, args, len(text))
		return mustJSON(t, text)
	}
	pathOf := func(hit any) string { return hit.(map[string]any)[keyPath].(string) }

	// 1. What is there: the figures and the findings, one count a rule.
	read(toolMemoryWhoami, `{}`)
	hyg := read(toolMemoryHealth, `{"bundle":"ops"}`)["hygiene"].(map[string]any)
	findings := read(toolOKFLint, `{"bundle":"ops","fix":"none"}`)["findings"].([]any)
	named := func(rule string) (paths []string) {
		for _, finding := range findings {
			if f := finding.(map[string]any); f["rule"] == rule {
				paths = append(paths, f[keyPath].(string))
			}
		}
		return paths
	}
	islands := named("CAPSA-I015")
	assert.ElementsMatch(t, []string{canaryPath + ".md", beaconPath + ".md"}, islands, "the findings name files")
	assert.ElementsMatch(t, []string{canaryPath, beaconPath}, []string{idOf(islands[0]), idOf(islands[1])})
	assert.EqualValues(t, hyg["islands"], len(islands), "memory_health counts what okf_lint names")
	stale := named("OKF-I005")
	assert.Equal(t, []string{retention + ".md"}, stale)
	assert.EqualValues(t, hyg["stale"], len(stale))
	assert.ElementsMatch(t, []string{"notes/collector.md", "notes/collector-flow.md"}, named("CAPSA-I017"), "the pair on one title")
	assert.Contains(t, named("OKF-I002"), untitledDesc+".md", "no description: the line edit")

	// 2. What is proposed: a search by an island's own title, then the hit read before it is proposed.
	beside := map[string]string{}
	for _, path := range islands {
		concept := read(toolMemoryGet, `{"bundle":"ops","path":"`+path+`"}`)
		assert.Equal(t, idOf(path), concept[keyPath], "memory_get takes a finding's path as it is")
		assert.Empty(t, concept["neighbors"], "%s has no link: memory_get agrees with the finding", path)
		path = idOf(path)
		args := `{"query":"` + concept["title"].(string) + `","bundle":"ops","fields":["path","title","type","score"]}`
		hits := read(toolMemorySearch, args)["hits"].([]any)
		for _, hit := range hits {
			if pathOf(hit) != path {
				beside[path] = pathOf(hit)
				break
			}
		}
		require.Contains(t, beside, path, "the search answers a concept that is not the island: %s", path)
		read(toolMemoryGet, `{"bundle":"ops","path":"`+beside[path]+`"}`)
	}
	assert.Equal(t, "concepts/deploys", beside[canaryPath], "the canary note belongs beside the rollout convention")
	assert.Equal(t, "concepts/harbor-lighthouse", beside[beaconPath], "the beacon note beside the lighthouse")
	retained := read(toolMemoryGet, `{"bundle":"ops","path":"`+retention+`"}`)
	assert.Equal(t, true, retained["stale"])
	assert.Equal(t, "2020-01-01T00:00:00Z", retained["stale_after"])
	fixes := read(toolOKFLint, `{"bundle":"ops","fix":"dry_run"}`)["fixes"].([]any)
	require.Len(t, fixes, 1)
	assert.Equal(t, untitledDesc, fixes[0].(map[string]any)[keyPath], "the dry run names the concept the line edit changes")

	// 3. The plan, as the skill produces it: a path, what would change, the tool that changes it.
	t.Logf("plan: %s — a link to %s in a Related section — memory_edit", canaryPath, beside[canaryPath])
	t.Logf("plan: %s — a link to %s in a Related section — memory_edit", beaconPath, beside[beaconPath])
	t.Logf("plan: notes/collector gains Retention from notes/collector-flow, which is deprecated, superseded_by notes/collector — memory_edit, memory_deprecate")
	t.Logf("plan: %s — a refresh: stale_after moved — memory_store", retention)
	t.Logf("plan: %s — a description from the first prose line — okf_lint fix: apply", untitledDesc)
	assert.NotZero(t, bytes)

	// 4. What is written: each line with the version just read. The user said yes to all but the beacon.
	write := func(name, args string) map[string]any {
		env, text := writer.call(name, args)
		require.False(t, env.Result.IsError, "%s failed: %s", name, text)
		return mustJSON(t, text)
	}
	link := write(toolMemoryEdit, `{"bundle":"ops","path":"`+canaryPath+`","section":"Related","append":true,"content":"The rollout convention this note follows: [deploys](/concepts/deploys.md).","expected_version":1}`)
	assert.Equal(t, true, link["changed"])
	merged := write(toolMemoryEdit, `{"bundle":"ops","path":"notes/collector","section":"Retention","content":"One minute, no longer.","expected_version":1}`)
	assert.Equal(t, "replace", merged["op"])
	deprecated := write(toolMemoryDeprecate, `{"bundle":"ops","path":"notes/collector-flow","superseded_by":"notes/collector","expected_version":1}`)
	assert.Equal(t, "/notes/collector.md", deprecated["superseded_by"])
	// A year ahead of this run: a fixed date would turn stale and fail the refresh below.
	renewed := time.Now().AddDate(1, 0, 0).Format("2006-01-02")
	stored := write(toolMemoryStore, `{"bundle":"ops","path":"`+retention+`","expected_version":1,"content":"---\ntype: Note\ntitle: UDP retention\ndescription: How long the collector keeps a batch over UDP.\nstale_after: `+renewed+`\n---\n# UDP retention\n\nOne minute, since the collector's batch is. Per the [telemetry pipeline](/concepts/telemetry-pipeline.md).\n"}`)
	assert.Equal(t, true, stored["changed"])
	applied := write(toolOKFLint, `{"bundle":"ops","fix":"apply"}`)
	assert.EqualValues(t, 1, len(applied["fixes"].([]any)))

	// The report: memory_health again, its figures beside the first ones.
	after := read(toolMemoryHealth, `{"bundle":"ops"}`)["hygiene"].(map[string]any)
	assert.EqualValues(t, 1, after["islands"], "the canary note is linked; the beacon note was not approved")
	assert.EqualValues(t, 0, after["stale"], "the refresh moved stale_after")
	assert.EqualValues(t, 0, after["no_description"], "the line edit stored the description")
	assert.EqualValues(t, 0, after["dangling_links"], "a link written with a leading slash resolves")
	assert.Equal(t, "concepts/deploys", pathOf(read(toolMemoryGet, `{"bundle":"ops","path":"`+canaryPath+`"}`)["neighbors"].([]any)[0]))
	assert.Equal(t, "deprecated", read(toolMemoryGet, `{"bundle":"ops","path":"notes/collector-flow"}`)[keyStatus])
	assert.Equal(t, false, read(toolMemoryGet, `{"bundle":"ops","path":"`+retention+`"}`)["stale"])
	t.Logf("the pass: %d reads, %d B; the writes: 5", calls, bytes)
}
