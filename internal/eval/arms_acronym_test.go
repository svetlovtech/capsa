package eval

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The arm grows a question by what the table knows and leaves one it knows nothing for as it came.
func TestGrowAsksTheTableUnderTheTokensRestriction(t *testing.T) {
	var asked [][]string
	table := map[string][]string{"mcp": {"Model Context Protocol"}}
	long := func(_ context.Context, bundleIDs, acronyms []string) (map[string][]string, error) {
		asked = append(asked, bundleIDs)
		out := map[string][]string{}
		for _, a := range acronyms {
			if l, ok := table[a]; ok {
				out[a] = l
			}
		}
		return out, nil
	}
	tok := &store.Token{BundleIDs: []string{"b1"}}
	grown, found, err := grow(t.Context(), long, tok, "What is an MCP?")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "What is an MCP? Model Context Protocol", grown)
	assert.Equal(t, [][]string{{"b1"}}, asked, "the table is asked under the token's restriction by base")

	grown, found, err = grow(t.Context(), long, tok, "What is XYZ?")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Equal(t, "What is XYZ?", grown, "an unknown acronym changes nothing")

	grown, found, err = grow(t.Context(), long, tok, "What is a protocol?")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Equal(t, "What is a protocol?", grown, "the table is not asked without an acronym")
	assert.Len(t, asked, 2)
}

func TestAcronymsIsAnArmWithoutTheCut(t *testing.T) {
	assert.True(t, IsAcronym(ArmAcronyms))
	assert.True(t, IsAcronym(AcronymArms[0]))
	a, err := ParseArm(ArmAcronyms)
	require.NoError(t, err)
	assert.Equal(t, Fusion{Fusion: ArmAcronyms}, a)
	_, err = ParseArm(ArmAcronyms + "+" + Cut05)
	require.Error(t, err, "the arm rides without the cut")
	_, err = ParseArm("acronym")
	require.Error(t, err, "a name that is no arm")
}
