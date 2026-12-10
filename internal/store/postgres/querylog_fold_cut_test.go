package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// A fold's page keeps the rows up to the grace's end and no younger one. The watermark is a row's id, so a page
// is cut at its row and never at a millisecond: one the limit ends inside a millisecond is taken as it is, and
// no row after it is lost.
func TestCutFoldPageKeepsTheGrace(t *testing.T) {
	at := func(ms int64) foldRow { return foldRow{at: time.UnixMilli(ms)} }
	times := func(rows []foldRow) []int64 {
		out := make([]int64, len(rows))
		for i := range rows {
			out[i] = rows[i].at.UnixMilli()
		}
		return out
	}
	cutoff := time.UnixMilli(1_000)
	// A short page: the rows up to the cutoff, the younger ones after it stay.
	assert.Equal(t, []int64{900, 1_000}, times(cutFoldPage([]foldRow{at(900), at(1_000), at(1_001), at(1_002)}, cutoff)))
	assert.Empty(t, cutFoldPage([]foldRow{at(1_001), at(1_002)}, cutoff), "nothing is old enough")
	assert.Empty(t, cutFoldPage(nil, cutoff))
	// A page of one millisecond is taken as it is.
	assert.Equal(t, []int64{1_000, 1_000, 1_000}, times(cutFoldPage([]foldRow{at(1_000), at(1_000), at(1_000)}, cutoff)))
	// The grace ended a page before a new millisecond: nothing ties.
	assert.Equal(t, []int64{900, 999, 999}, times(cutFoldPage([]foldRow{at(900), at(999), at(999), at(1_000)}, time.UnixMilli(999))))
	// A page the limit ended inside a millisecond is taken as it is, to its last row.
	assert.Equal(t, []int64{900, 1_000, 1_000, 1_000}, times(cutFoldPage([]foldRow{at(900), at(1_000), at(1_000), at(1_000)}, cutoff)))
}
