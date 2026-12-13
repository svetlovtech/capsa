package service

import (
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// place is a position's entry for a log, as a test reads it back by its way: the number, 0 for a log it does not know.
func place(p FeedPosition, log string) string { return strconv.FormatInt(p.After(log), 10) }

// A position's cursor is read back as it was written, by the ways a door keeps one across requests: After, Set, and
// Encode answered by DecodeFeedPosition. A cursor that does not decode is refused, never read as a position.
func TestAPositionIsReadAndMovedByItsWays(t *testing.T) {
	var p FeedPosition
	assert.Equal(t, "0", place(p, ""), "a position that knows no log reads each from its beginning")
	p.Set("base_ops", 7)
	p.Set("", 12)
	assert.Equal(t, "12", place(p, ""))
	assert.Equal(t, "7", place(p, "base_ops"))
	cursor, err := p.Encode()
	require.NoError(t, err)
	back, err := DecodeFeedPosition(cursor)
	require.NoError(t, err)
	assert.Equal(t, "12", place(back, ""))
	assert.Equal(t, "7", place(back, "base_ops"))
	again, err := back.Encode()
	require.NoError(t, err)
	assert.Equal(t, cursor, again, "one encoding for one position")

	for _, bad := range []string{"", "head", "12x", "-1", "bm90LWEtcG9zaXRpb24"} {
		_, err := DecodeFeedPosition(bad)
		assert.True(t, errors.Is(err, ErrBadFeedCursor), bad)
	}
}

// Below is the position a group of readers is read from: a log's entry is the least number among them, and a log
// one of them knows alone is read from the beginning for the others — every reader gets every row past its own.
func TestTheLeastPositionOfAGroupLosesNoRow(t *testing.T) {
	var a, b, c FeedPosition
	a.Set("", 12)
	a.Set("base_ops", 7)
	b.Set("", 4)
	b.Set("base_notes", 9)
	c.Set("base_ops", 3)
	least := a
	least.Below(b)
	least.Below(c)
	assert.Equal(t, "4", place(least, ""), "the least of the home's")
	assert.Equal(t, "3", place(least, "base_ops"), "the least of the base's")
	assert.Equal(t, "0", place(least, "base_notes"), "a log one alone knows: from its beginning for the others")
	assert.Equal(t, "7", place(a, "base_ops"), "no reader's own position is moved")
	assert.Equal(t, "0", place(a, "base_notes"), "a reads that log from its beginning")
	// The other way round: a's base is the one b does not know, and the beginning is still the least.
	other := b
	other.Below(a)
	assert.Equal(t, "0", place(other, "base_ops"))

	// A reader skips a row not past its own entry; the least position shows it to the one it is past.
	row := FeedPosition{}
	row.Set("base_ops", 5)
	assert.True(t, row.After("base_ops") > c.After("base_ops"), "past c's entry")
	assert.False(t, row.After("base_ops") > a.After("base_ops"), "not past a's")
}
