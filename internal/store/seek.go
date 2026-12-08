package store

// The seek by a time: the first row of a sequence whose time is at or after
// an instant, found without an index of the time.
//
// A filter by a time reads every row of the label — about 35 µs a row,
// 3.4–4.5 s on 100,000 audit rows — and no index of `at` or of `happened_at`
// is in the contract (doc.go, rule 6; docs/helixdb.md, "The seek by a time").
// So the row is found by a binary search over the counter: `seq` rises with
// the server's clock, which set the time inside the same request (rule 4),
// and the `seq` index answers each probe in under a millisecond.

import (
	"context"
	"fmt"
)

// seekRow is what one probe read: the first row at or after a position —
// the row itself when one is there, the next one when the position is a gap.
type seekRow struct {
	seq, at int64
	ok      bool // a row is there at or after the position
}

// seek is the arithmetic of the seek by a time, over rows whose time never
// falls as their seq rises: the smallest seq in [1, head] whose row is at
// or after at, and false when no row is — a time before the first row
// answers the first row's seq. first answers the first row at or after a
// position; a position with no row of its own (a gap in the counter) has
// nothing to compare, and the row after the gap stands for it: at or after
// the time, it is kept as the answer should nothing below it be, and the
// search goes on below; before the time, every row under it is too, and the
// search goes on above it. The row the search lands on is read once more
// when the last probe was not that row. At most ⌈log₂ head⌉ probes and one
// landing: over 100,000 rows, seventeen and one.
func seek(head, at int64, first func(pos int64) (seekRow, error)) (seq int64, ok bool, err error) {
	lo, top := int64(1), head
	var last, above seekRow
	for lo < top {
		mid := lo + (top-lo)/2
		row, err := first(mid)
		if err != nil {
			return 0, false, err
		}
		last = row
		switch {
		case !row.ok:
			top = mid
		case row.seq != mid && row.at >= at:
			above, top = row, mid
		case row.seq != mid:
			lo = row.seq + 1
		case row.at >= at:
			top = mid
		default:
			lo = mid + 1
		}
	}
	row := last
	if !row.ok || row.seq != lo {
		if row, err = first(lo); err != nil {
			return 0, false, err
		}
	}
	if row.ok && row.at >= at {
		return row.seq, true, nil
	}
	if above.ok {
		return above.seq, true, nil
	}
	return 0, false, nil
}

// seekByTime answers the smallest seq of the label whose row carries prop —
// an i64 of milliseconds, as the product writes every instant (rule 6) — at
// or after at, an epoch in milliseconds; ok is false when the label is empty
// or no row is at or after. The search of seek over the label's `seq`: the
// head first — one row, read backwards from the top, a hit of the `seq`
// index — then a probe each `seq ≥ mid`, ordered by seq, one row.
//
// It assumes the time rises with seq, as the server's clock makes it. After a
// step of that clock the search still lands on a row at or after the time;
// rows written just before the step with a later time stay below the cursor.
func (r *Repo) seekByTime(ctx context.Context, label, prop string, at int64) (seq int64, ok bool, err error) {
	op := "seek " + label
	head, err := r.Rows(ctx, NewPage(label).After("seq", 0).Desc("seq").Limit(1).Props("seq"))
	if err != nil {
		return 0, false, opErr(op, err)
	}
	var top int64
	if len(head) > 0 {
		if err := head[0].Err(); err != nil {
			return 0, false, fmt.Errorf("%s: the head: %w", op, err)
		}
		top = head[0].Int64("seq")
	}
	first := func(pos int64) (seekRow, error) {
		rows, err := r.Rows(ctx, NewPage(label).After("seq", pos-1).Asc("seq").Limit(1).Props("seq", prop))
		if err != nil {
			return seekRow{}, opErr(op, err)
		}
		if len(rows) == 0 {
			return seekRow{}, nil
		}
		row := seekRow{seq: rows[0].Int64("seq"), at: rows[0].Int64(prop), ok: true}
		if err := rows[0].Err(); err != nil {
			return seekRow{}, fmt.Errorf("%s: %w", op, err)
		}
		return row, nil
	}
	seq, ok, err = seek(top, at, first)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", op, err)
	}
	return seq, ok, nil
}
