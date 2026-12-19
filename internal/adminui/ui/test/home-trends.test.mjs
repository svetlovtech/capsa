// The trend of a number on Home: the address of its read, a pair read from the route's answer and the line it
// draws — an arrow and the difference, and the words it is read by. Pure functions, run by `npm test`.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { setInspect } from '../src/inspect.js'
import { ARROW, differenceWord, pairOf, trendOf, trendWords, trendsUrl } from '../src/home-trends.js'

test('the trends are read once a page, over the week, inspected only while the switch is on', () => {
  assert.equal(trendsUrl(false), '/api/admin/trends?days=7')
  setInspect(true)
  try {
    assert.equal(trendsUrl(true), '/api/admin/trends?days=7&inspect=true')
  } finally {
    setInspect(false)
  }
})

test('a number of the answer is a pair when the route answered one, and nothing when it is absent with a why', () => {
  const answer = {
    numbers: {
      concepts: { kind: 'state', this_week: 12, last_week: 9 },
      edges: { why: 'a link carries no time of its making' },
      torn: { kind: 'events', this_week: 3 },
    },
  }
  assert.deepEqual(pairOf(answer.numbers, 'concepts'), { thisWeek: 12, lastWeek: 9 })
  assert.equal(pairOf(answer.numbers, 'edges'), null, 'a why is no pair: the number stands alone, with no line')
  assert.equal(pairOf(answer.numbers, 'torn'), null, 'a pair without one of its two is no pair')
  assert.equal(pairOf(answer.numbers, 'chunks_indexed'), null, 'a number the answer does not name')
  assert.equal(pairOf(null, 'concepts'), null, 'no answer yet')
  assert.equal(pairOf(undefined, 'concepts'), null)
})

test('the arrow and the difference as the numbers say: up, down, flat; +12, −3, ±0', () => {
  assert.deepEqual(trendOf({ thisWeek: 12, lastWeek: 9 }), { delta: 3, difference: '+3', direction: 'up', arrow: ARROW.up })
  assert.deepEqual(trendOf({ thisWeek: 7, lastWeek: 10 }), { delta: -3, difference: '−3', direction: 'down', arrow: ARROW.down })
  assert.deepEqual(trendOf({ thisWeek: 0, lastWeek: 0 }), { delta: 0, difference: '±0', direction: 'flat', arrow: ARROW.flat })
  assert.equal(differenceWord(12), '+12')
  assert.equal(differenceWord(-1200), '−1,200', 'a difference is counted as the page counts')
  assert.equal(ARROW.up, '↑')
  assert.equal(ARROW.down, '↓')
  assert.equal(ARROW.flat, '→')
})

test('the line is read in words, never by the arrow alone: «12 this week, 9 last week, up by 3»', () => {
  assert.equal(trendWords({ thisWeek: 12, lastWeek: 9 }), '12 this week, 9 last week, up by 3')
  assert.equal(trendWords({ thisWeek: 7, lastWeek: 10 }), '7 this week, 10 last week, down by 3')
  assert.equal(trendWords({ thisWeek: 7, lastWeek: 7 }), '7 this week, 7 last week, the same as last week')
  assert.equal(trendWords({ thisWeek: 0, lastWeek: 4 }), '0 this week, 4 last week, down by 4')
})
