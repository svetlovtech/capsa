package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The counts' folders are bounded: the cap keeps the highest counts, ties by folder name, and names
// the rest by their number — a scope of many folders never weighs the page more than the rows.
func TestTaskCountsCapFolders(t *testing.T) {
	t.Run("under the cap the counts stand and the order comes back", func(t *testing.T) {
		c := &TaskCounts{ByStatus: map[string]int{}, ByFolder: map[string]int{"b": 1, "a": 2, "c": 2}}
		kept := c.CapFolders(5)
		assert.Equal(t, []string{"a", "c", "b"}, kept, "highest count first, ties by name")
		assert.Len(t, c.ByFolder, 3)
		assert.Zero(t, c.ByFolderOmitted, "none was left out")
	})
	t.Run("over the cap the least counted, named last, go", func(t *testing.T) {
		c := &TaskCounts{ByStatus: map[string]int{}, ByFolder: map[string]int{"a": 1, "b": 5, "c": 5, "d": 1}}
		kept := c.CapFolders(2)
		assert.Equal(t, []string{"b", "c"}, kept, "the highest counts, ties by name")
		assert.Equal(t, map[string]int{"b": 5, "c": 5}, c.ByFolder)
		assert.Equal(t, 2, c.ByFolderOmitted, "a and d are named by their number alone")
	})
	t.Run("at equal counts the name decides, and the last named is dropped first", func(t *testing.T) {
		c := &TaskCounts{ByStatus: map[string]int{}, ByFolder: map[string]int{"x": 1, "y": 1, "z": 1}}
		kept := c.CapFolders(2)
		assert.Equal(t, []string{"x", "y"}, kept)
		assert.Equal(t, 1, c.ByFolderOmitted)
	})
	t.Run("the empty counts stand", func(t *testing.T) {
		c := &TaskCounts{ByStatus: map[string]int{}, ByFolder: map[string]int{}}
		assert.Empty(t, c.CapFolders(64))
		assert.Zero(t, c.ByFolderOmitted)
	})
}
