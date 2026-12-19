// The trend of a number on Home — apart from its drawing: the address of its read and what a pair of the route's
// answer says. Pure functions and strings — nothing is read here — so `npm test` runs them.
//
// `GET /api/admin/trends?days=7` answers every number of Home with either a pair — `this_week` and `last_week` —
// or a `why`: the record the store would need to answer last week. A pair is drawn as one small line under the
// number: an arrow and the difference (`+12`, `−3`, `±0`). The arrow says the direction and nothing more — no
// colour says good or bad, and the line is read as «12 this week, 9 last week, up by 3», never by the arrow alone.
// A number with a why, or an answer that did not come, shows the number alone: a number that is not measured is
// never compared. The read carries `inspect` as the console's switch stands.

import { withInspect } from './inspect.js'
import { WEEK } from './home-widgets.js'

// trendsUrl is the trends' one read: two windows of the week. The route is the whole installation's — an administrator's.
export function trendsUrl(inspect) {
  return withInspect(`/api/admin/trends?days=${WEEK}`, inspect)
}

// pairOf reads a number of the route's answer: its pair when the route answered one, null when the number is
// absent with a why or the answer is not one an object holds.
export function pairOf(numbers, name) {
  const p = numbers?.[name]
  return Number.isInteger(p?.this_week) && Number.isInteger(p?.last_week) ? { thisWeek: p.this_week, lastWeek: p.last_week } : null
}

// ARROW is the glyph of a direction.
export const ARROW = { up: '↑', down: '↓', flat: '→' }

// WORDS is how the line says a direction in words.
export const WORDS = { up: 'up by', down: 'down by', flat: 'the same as' }

// differenceWord is the difference as the line writes it: `+12`, `−3` (the sign of subtraction, U+2212), `±0`.
export function differenceWord(delta) {
  if (delta > 0) return `+${delta.toLocaleString('en-US')}`
  if (delta < 0) return `−${(-delta).toLocaleString('en-US')}`
  return '±0'
}

// trendOf is a pair as the line draws it: the difference this week against last week, its word and the arrow's
// name — `up`, `down` or `flat`.
export function trendOf(pair) {
  const delta = pair.thisWeek - pair.lastWeek
  const direction = delta > 0 ? 'up' : delta < 0 ? 'down' : 'flat'
  return { delta, difference: differenceWord(delta), direction, arrow: ARROW[direction] }
}

// trendWords is the line as it is read: «12 this week, 9 last week, up by 3» — the numbers as the page counts
// them; a flat pair says «7 this week, 7 last week, the same as last week».
export function trendWords(pair, count = (n) => n.toLocaleString()) {
  const t = trendOf(pair)
  const said = t.direction === 'flat' ? 'the same as last week' : `${WORDS[t.direction]} ${count(Math.abs(t.delta))}`
  return `${count(pair.thisWeek)} this week, ${count(pair.lastWeek)} last week, ${said}`
}
