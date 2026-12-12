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

// The price of the pass to the plan on the litter, where the skill is held: at most curateMaxReads reads and
// fewer bytes than curateMaxBytes — what the pass cost when it read the linter's page, a search and two gets
// an island (2026-12-09). An agent's tokens are not measured: a pass through a model is a paid one.
const (
	curateMaxReads = 7
	curateMaxBytes = 12365
)

// TestCuratePassOverALitter walks the checklist of the capsa-curate skill over the smoke bundle and
// the litter, on the tools as they are: the pass starts from one read — memory_health's review — and a
// candidate is read once by its reason; an island from its three nearest. The figures of the review are
// the hygiene's, and the writes the plan lists move them. The bytes of every answer are logged — a
// measurement for the report of the pass, and the bounds above are asserted.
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

	// The worker's pass before the pass of the skill: a server makes the near edges after a write,
	// and an island is proposed from them.
	_, err := f.svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = f.svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)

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
	obj := func(v any) map[string]any { return v.(map[string]any) }
	pathOf := func(hit any) string { return hit.(map[string]any)[keyPath].(string) }
	candidate := func(cand any) (path, rule string) {
		return obj(cand)[keyPath].(string), obj(obj(cand)["reasons"].([]any)[0])["rule"].(string)
	}

	// 1. What is there: one read — the hygiene beside the review, its candidates ranked by reason.
	health := read(toolMemoryHealth, `{"bundle":"ops","review":"all"}`)
	hyg := obj(health["hygiene"])
	review := obj(health["review"])
	assert.EqualValues(t, 0, hyg["errors"], "a conformant bundle: okf_lint is not read for its errors")
	assert.EqualValues(t, 5, review["total"], "the litter: one stale, a pair on one title, two islands")
	byReason := obj(review["by_reason"])
	for reason, n := range map[string]int{"stale": 1, "shared_title": 2, "island": 2, "superseded_loop": 0, "links_to_deprecated": 0, "dangling_link": 0} {
		assert.EqualValues(t, n, byReason[reason], "by_reason counts %s: at zero where nobody carries it", reason)
	}
	assert.NotContains(t, review, "next_cursor", "the litter is one page")
	for figure, reason := range map[string]string{"stale": "stale", "shared_titles": "shared_title", "islands": "island", "dangling_links": "dangling_link"} {
		assert.EqualValues(t, hyg[figure], byReason[reason], "memory_health counts by reason what its hygiene counts: %s", figure)
	}
	candidates := review["candidates"].([]any)
	require.Len(t, candidates, 5)
	ranked := make([]string, 0, len(candidates))
	for _, cand := range candidates {
		path, rule := candidate(cand)
		ranked = append(ranked, path+" "+rule)
		assert.NotContains(t, obj(cand), "title", "a candidate is identifiers and figures alone")
	}
	assert.Equal(t, []string{
		retention + " OKF-I005", "notes/collector CAPSA-I017", "notes/collector-flow CAPSA-I017",
		beaconPath + " CAPSA-I015", canaryPath + " CAPSA-I015",
	}, ranked, "the rare and the grave first, then by path; the rule beside its reason")

	// 2. What is proposed: a candidate is read once, by the first reason it carries.
	retained := read(toolMemoryGet, `{"bundle":"ops","path":"`+retention+`"}`)
	assert.Equal(t, true, retained["stale"])
	assert.Equal(t, "2020-01-01T00:00:00Z", retained["stale_after"])
	for _, path := range []string{"notes/collector", "notes/collector-flow"} {
		assert.Equal(t, "Metrics collector", read(toolMemoryGet, `{"bundle":"ops","path":"`+path+`"}`)["title"], "the pair on one title, both read")
	}
	// An island: one read with near — the concept and its three nearest, no search and no second get.
	// The one it belongs beside is chosen among them by path and title: a concept of the bundle.
	beside, linkTitle := map[string]string{}, map[string]string{}
	for _, cand := range candidates[3:] {
		path, _ := candidate(cand)
		concept := read(toolMemoryGet, `{"bundle":"ops","path":"`+path+`","near":true}`)
		assert.Empty(t, concept["neighbors"], "%s has no link: memory_get agrees with the review", path)
		assert.NotContains(t, concept, "near_pending", "the pass made the edges")
		near := concept["near"].([]any)
		require.Len(t, near, 3, "%s: its three nearest", path)
		for _, edge := range near {
			if beside[path] == "" && strings.HasPrefix(obj(edge)[keyPath].(string), "concepts/") {
				beside[path], linkTitle[path] = obj(edge)[keyPath].(string), obj(edge)["title"].(string)
			}
		}
		require.NotEmpty(t, beside[path], "%s: a concept of the bundle is among the three: %v", path, near)
	}
	assert.Equal(t, "concepts/deploys", beside[canaryPath], "the canary note belongs beside the rollout convention")
	assert.Equal(t, "concepts/harbor-lighthouse", beside[beaconPath], "the beacon note beside the lighthouse")
	fixes := read(toolOKFLint, `{"bundle":"ops","fix":"dry_run"}`)["fixes"].([]any)
	require.Len(t, fixes, 1)
	assert.Equal(t, untitledDesc, obj(fixes[0])[keyPath], "the dry run names the concept the line edit changes")

	// The price of the pass to the plan, on this litter: the bounds the skill is held to.
	assert.LessOrEqual(t, calls, curateMaxReads, "reads to the plan")
	assert.Less(t, bytes, curateMaxBytes, "bytes to the plan")
	t.Logf("to the plan: %d reads, %d B", calls, bytes)

	// 4. What is written: each line with the version just read. The user said yes to all but the beacon.
	write := func(name, args string) map[string]any {
		env, text := writer.call(name, args)
		require.False(t, env.Result.IsError, "%s failed: %s", name, text)
		return mustJSON(t, text)
	}
	link := write(toolMemoryEdit, `{"bundle":"ops","path":"`+canaryPath+`","section":"Related","append":true,"content":"Beside it by meaning: [`+linkTitle[canaryPath]+`](/`+beside[canaryPath]+`.md).","expected_version":1}`)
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
	assert.Equal(t, beside[canaryPath], pathOf(read(toolMemoryGet, `{"bundle":"ops","path":"`+canaryPath+`"}`)["neighbors"].([]any)[0]))
	assert.Equal(t, "deprecated", read(toolMemoryGet, `{"bundle":"ops","path":"notes/collector-flow"}`)[keyStatus])
	assert.Equal(t, false, read(toolMemoryGet, `{"bundle":"ops","path":"`+retention+`"}`)["stale"])
	t.Logf("the pass: %d reads, %d B; the writes: 5", calls, bytes)
}
