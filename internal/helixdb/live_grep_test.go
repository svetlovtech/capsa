package helixdb

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/require"
)

// The engine's grep step and its substring index, as the pinned image
// answers them (v0.0.21, CLI 3.9.0; measured 2026-12-06): what the literal
// search is built on (docs/helixdb.md §5). A literal is a literal — its
// metacharacters match themselves. Over a label scan the step is a scan the
// diagnostics name, and an index hit once the property has a substring
// index. capsa sends another shape — the bundle's concepts, their chunks,
// the grep over them — which the diagnostics call no scan with or without
// the index, and which the index does not make faster (measured the same
// day: 5,000 chunks, a needle that matches nothing, 30–46 ms both ways), so
// capsa builds no substring index and sends this step as it is.
func TestLiveGrepIsLiteralAndAnIndexHit(t *testing.T) {
	c, ctx := live(t)
	sub := Index{Name: "probe.text.substring", Spec: helix.NodeSubstringIndex(probeLabel, "text")}
	wipeProbe(ctx, t, c, sub)
	t.Cleanup(func() { wipeProbe(ctx, t, c, sub) })

	texts := []struct{ key, text string }{
		{"a", "first line\nthe setting CAPSA_EMBEDDINGS_MODEL names\nlast"},
		{"b", "nothing here ( a.b * )"},
		{"c", "a.b is ( not * a pattern here"},
	}
	for _, row := range texts {
		_, err := c.Cypher(ctx, "probe_ins", "CREATE (n:"+probeLabel+" {key: $key, text: $text})", map[string]any{keyProp: row.key, "text": row.text})
		require.NoError(t, err)
	}

	// grep answers the keys of the nodes whose text holds the needle, in
	// the engine's order, and the count and the spans the step binds.
	grep := func(needle string, ci bool) (keys []string, n int64, span string) {
		q := helix.ReadQuery("probe_grep")
		q.ParamString("needle", needle)
		pattern := helix.GrepLiteralParam("needle")
		if ci {
			pattern = pattern.CaseInsensitive()
		}
		q.VarAs("rows", helix.G().NWithLabel(probeLabel).
			GrepNodesWithin(probeLabel, "text", pattern).
			Bind("m").
			ProjectBindings(
				helix.ProjectCurrentBinding(keyProp, keyProp),
				helix.ProjectNamedBinding("m", "$match_count", "n"),
				helix.ProjectNamedBinding("m", "$matches", "ms"),
			))
		var out map[string]json.RawMessage
		require.NoError(t, c.Exec(ctx, q.Returning("rows"), &out))
		var rows []map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(out["rows"], &rows), "raw %s", out["rows"])
		for _, row := range rows {
			keys = append(keys, strings.Trim(string(row[keyProp]), `"`))
			if n == 0 {
				_ = json.Unmarshal(row["n"], &n)
				span = string(row["ms"])
			}
		}
		return keys, n, span
	}
	assertLiterals := func(stage string) {
		for _, tc := range []struct {
			needle string
			ci     bool
			want   []string
		}{
			{"CAPSA_EMBEDDINGS_MODEL", true, []string{"a"}},
			{"capsa_embeddings_model", true, []string{"a"}}, // the folding is the engine's
			{"capsa_embeddings_model", false, nil},          // and only when asked
			{"a.b", true, []string{"b", "c"}},               // a dot is a dot
			{"(", true, []string{"b", "c"}},                 // a parenthes is itself
			{"*", true, []string{"b", "c"}},                 // so is a star
			{"axb", true, nil},
			{"zz-no-such-thing", true, nil},
		} {
			keys, _, _ := grep(tc.needle, tc.ci)
			require.Equal(t, tc.want, keys, "%s: %q", stage, tc.needle)
		}
		keys, n, span := grep("CAPSA_EMBEDDINGS_MODEL", true)
		require.Equal(t, []string{"a"}, keys)
		require.EqualValues(t, 1, n)
		// The spans' bytes: the start and the end are the meaning, and the
		// JSON compare keeps it when the engine reorders the fields.
		require.JSONEq(t, `[{"end":45,"start":23,"text":"CAPSA_EMBEDDINGS_MODEL"}]`, span)
	}

	// scans is what the diagnostics say of unbounded scans: the shapes and
	// their counts, without when each was last seen. A grep that scans moves
	// the count of its shape; one that hits the index moves nothing.
	scans := func() string {
		checks, err := c.Diagnostics(ctx)
		require.NoError(t, err)
		var out []string
		for _, ch := range checks {
			if ch.ID == "queries.unbounded_scans" {
				out = append(out, strings.SplitN(ch.Summary+" | "+ch.Detail, ", last seen", 2)[0])
			}
		}
		return strings.Join(out, "\n")
	}

	assertLiterals("without the index")
	before := scans()
	for range 5 {
		_, _, _ = grep("zz-no-such-thing", true)
	}
	after := scans()
	require.NotEqual(t, before, after, "without the substring index a grep is a scan the diagnostics name")
	require.Contains(t, after, probeLabel)

	_, err := c.ensureIndex(ctx, sub)
	require.NoError(t, err)
	assertLiterals("with the index")

	// A node written after the index was built is found by it.
	_, err = c.Cypher(ctx, "probe_ins", "CREATE (n:"+probeLabel+" {key: $key, text: $text})", map[string]any{keyProp: "d", "text": "fresh CAPSA_EMBEDDINGS_MODEL row"})
	require.NoError(t, err)
	keys, _, _ := grep("CAPSA_EMBEDDINGS_MODEL", true)
	require.True(t, slices.Contains(keys, "d"), "keys %v", keys)
	keys, _, _ = grep("zz-no-such-thing", true)
	require.Empty(t, keys)

	before = scans()
	for range 5 {
		_, _, _ = grep("zz-no-such-thing", true)
	}
	after = scans()
	require.Equal(t, before, after, "with the substring index a grep is an index hit: the diagnostics name no scan")
}
