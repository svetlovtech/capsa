import assert from 'node:assert/strict'
import test from 'node:test'
import { merge } from '../src/board-data.js'
import { ALL, DEFAULTS, ariaSort, counted, nextSort, opensMenu, queryOf, rowsOf, searchOf, stampOf, stuckLanes, tally, waitsOf } from '../src/board-table.js'

// A bundle's answer as the API gives it: the titles out of alphabetical order, a card in every
// lane, leases and notes with their moments, and a Closed lane past what the rail holds.
const card = (path, extra = {}) => ({ path, title: path.toUpperCase(), status: 'open', rank: 1, lane: 'ready', ...extra })
const lease = (holder, claimed_at) => ({ holder, session: 'abcdef123456', claimed_at, expires_at: '2026-12-09T14:00:00Z' })
const closed = [1, 2, 3, 4, 5, 6, 7, 8].map((n) => card(`tasks/d${n}`, { title: `Done ${['one', 'two', 'three', 'four', 'five', 'six', 'seven', 'eight'][n - 1]}`, status: 'done', lane: 'closed', closed_at: `2026-12-09T${String(9 - n).padStart(2, '0')}:00:00Z` }))
const board = {
  total: 16,
  next: 'tasks/zeta',
  lanes: [
    { lane: 'ready', count: 3, cards: [card('tasks/zeta', { title: 'Zeta', next: true }), card('tasks/alpha', { title: 'Alpha', waits_for: [{ path: 'tasks/h', title: 'Hold' }] }), card('tasks/mu', { title: 'Mu' })], more: false },
    { lane: 'waiting', count: 1, cards: [card('tasks/w', { title: 'Waiter', lane: 'waiting', waits_for: [{ path: 'tasks/zeta', title: 'Zeta' }, { path: 'tasks/alpha', title: 'Alpha' }, { path: 'tasks/mu' }] })], more: true },
    {
      lane: 'in_progress',
      count: 2,
      cards: [
        card('tasks/h', { title: 'Hold', status: 'in_progress', lane: 'in_progress', health: 'live', lease: lease('pressman', '2026-12-09T11:00:00Z') }),
        card('tasks/i', { title: 'Ink', status: 'in_progress', lane: 'in_progress', health: 'live', lease: lease('inker', '2026-12-09T10:00:00Z'), last_note: { at: '2026-12-09T11:30:00Z', text: 'n' } }),
      ],
      more: false,
    },
    { lane: 'attention', count: 1, cards: [card('tasks/f', { title: 'Fail', status: 'failed', lane: 'attention', reason: 'failed', last_note: { at: '2026-12-09T09:00:00Z', text: 'n' } })], more: false },
    { lane: 'closed', count: 9, cards: closed, more: true },
  ],
}
const one = merge([{ slug: 'guide', board }])
const paths = (rows) => rows.map((r) => r.card.path)
const lanes = (rows) => rows.map((r) => r.lane).filter((l, i, all) => all[i - 1] !== l)
const ready = ['tasks/zeta', 'tasks/alpha', 'tasks/mu']
const work = [...ready, 'tasks/w', 'tasks/h', 'tasks/i', 'tasks/f']
const rail = ['tasks/d1', 'tasks/d2', 'tasks/d3', 'tasks/d4', 'tasks/d5', 'tasks/d6']

test('the rows are the board’s own order: the lanes in their order, a card by its place, Waiting unfolded, Closed the newest the rail holds', () => {
  const rows = rowsOf(one)
  assert.deepEqual(lanes(rows), ['ready', 'waiting', 'in_progress', 'attention', 'closed'])
  assert.deepEqual(paths(rows), [...work, ...rail])
  assert.equal(rows[4].place, 0)
  assert.equal(rows[0].card.next, true)
  // Reversed, the board's own order is its reverse.
  assert.deepEqual(paths(rowsOf(one, { order: 'desc' })), [...paths(rows)].reverse())
  // A card of a bundle carries it: the row is the card as the board holds it.
  assert.equal(rows[0].card.bundle, 'guide')
})

test('a lane chip keeps its lane alone; a lane the address does not know is every lane', () => {
  assert.deepEqual(paths(rowsOf(one, { lane: 'in_progress' })), ['tasks/h', 'tasks/i'])
  assert.deepEqual(paths(rowsOf(one, { lane: 'waiting' })), ['tasks/w'])
  assert.deepEqual(paths(rowsOf(one, { lane: 'closed' })), rail)
  assert.deepEqual(paths(rowsOf(one, { lane: 'nonsense' })), [...work, ...rail])
})

test('the find matches a title or a path in any case, as the Map’s does, under a lane chip too', () => {
  assert.deepEqual(paths(rowsOf(one, { find: 'INK' })), ['tasks/i'])
  assert.deepEqual(paths(rowsOf(one, { find: 'tasks/d' })), rail)
  assert.deepEqual(paths(rowsOf(one, { find: '  zeta ' })), ['tasks/zeta'])
  // Every path here holds an «a»: a find is a title's or a path's match.
  assert.deepEqual(paths(rowsOf(one, { lane: 'ready', find: 'a' })), ready)
  assert.deepEqual(paths(rowsOf(one, { find: 'nothing of this' })), [])
})

test('every head sorts, and its reverse; a tie keeps the board’s order', () => {
  const byTitle = ['tasks/alpha', 'tasks/d5', 'tasks/d4', 'tasks/d1', 'tasks/d6', 'tasks/d3', 'tasks/d2', 'tasks/f', 'tasks/h', 'tasks/i', 'tasks/mu', 'tasks/w', 'tasks/zeta']
  assert.deepEqual(paths(rowsOf(one, { sort: 'task' })), byTitle)
  assert.deepEqual(paths(rowsOf(one, { sort: 'task', order: 'desc' })), [...byTitle].reverse())
  // The lane: the board's order; reversed, the last lane first and a card by its place still.
  assert.deepEqual(paths(rowsOf(one, { sort: 'lane' })), [...work, ...rail])
  assert.deepEqual(paths(rowsOf(one, { sort: 'lane', order: 'desc' })), [...rail, 'tasks/f', 'tasks/h', 'tasks/i', 'tasks/w', ...ready])
  // What a card waits for: none first, in the board's order, then Alpha, then Waiter.
  assert.deepEqual(paths(rowsOf(one, { sort: 'waits' })), ['tasks/zeta', 'tasks/mu', 'tasks/h', 'tasks/i', 'tasks/f', ...rail, 'tasks/alpha', 'tasks/w'])
  assert.deepEqual(paths(rowsOf(one, { sort: 'waits', order: 'desc' })), ['tasks/w', 'tasks/alpha', 'tasks/zeta', 'tasks/mu', 'tasks/h', 'tasks/i', 'tasks/f', ...rail])
  // The holder: a card with no lease is named by nothing, first in the board's order.
  assert.deepEqual(paths(rowsOf(one, { sort: 'holder' })), ['tasks/zeta', 'tasks/alpha', 'tasks/mu', 'tasks/w', 'tasks/f', ...rail, 'tasks/i', 'tasks/h'])
  assert.deepEqual(paths(rowsOf(one, { sort: 'holder', order: 'desc' })), ['tasks/h', 'tasks/i', 'tasks/zeta', 'tasks/alpha', 'tasks/mu', 'tasks/w', 'tasks/f', ...rail])
  // The card's own stamp: what carries no moment, then the oldest to the newest.
  const byStamp = ['tasks/zeta', 'tasks/alpha', 'tasks/mu', 'tasks/w', 'tasks/d6', 'tasks/d5', 'tasks/d4', 'tasks/d3', 'tasks/d2', 'tasks/d1', 'tasks/f', 'tasks/h', 'tasks/i']
  const byStampDesc = ['tasks/i', 'tasks/h', 'tasks/f', ...rail, 'tasks/zeta', 'tasks/alpha', 'tasks/mu', 'tasks/w']
  assert.deepEqual(paths(rowsOf(one, { sort: 'updated' })), byStamp)
  // What carries no moment ties, and a tie keeps the board's order under either way.
  assert.deepEqual(paths(rowsOf(one, { sort: 'updated', order: 'desc' })), byStampDesc)
  // A sort under a chip and a find sorts the rows that are left.
  assert.deepEqual(paths(rowsOf(one, { lane: 'in_progress', sort: 'holder' })), ['tasks/i', 'tasks/h'])
  // A head the address does not know is the board's order.
  assert.deepEqual(paths(rowsOf(one, { sort: 'nope' })), [...work, ...rail])
})

test('a card’s own stamp is the newest moment it carries; what it waits for is named by the title, or the path', () => {
  const at = (s) => Date.parse(s)
  assert.equal(stampOf({ closed_at: '2026-12-09T08:00:00Z' }), at('2026-12-09T08:00:00Z'))
  assert.equal(stampOf({ lease: lease('inker', '2026-12-09T10:00:00Z'), last_note: { at: '2026-12-09T11:30:00Z' } }), at('2026-12-09T11:30:00Z'))
  assert.equal(stampOf({ path: 'tasks/a' }), 0)
  assert.equal(stampOf(null), 0)
  assert.deepEqual(waitsOf(one.lanes[0].cards[1]), ['Hold'])
  assert.deepEqual(waitsOf(one.lanes[1].cards[0]), ['Zeta', 'Alpha', 'tasks/mu'])
  assert.deepEqual(waitsOf(one.lanes[4].cards[0]), [])
})

test('an empty board has no row, and its line says so', () => {
  assert.deepEqual(rowsOf(null), [])
  assert.deepEqual(rowsOf(merge([])), [])
  assert.equal(tally(null, []), '0 rows shown: the lanes count 0.')
})

test('the «⋯» opens its menu by the menu key and by Enter on it alone; Enter on an action is the button’s own', () => {
  assert.equal(opensMenu('ContextMenu', false), true)
  assert.equal(opensMenu('ContextMenu', true), true)
  assert.equal(opensMenu('Enter', true), true)
  // The keydown of a focused action reaches the menu: nothing is taken from the button.
  assert.equal(opensMenu('Enter', false), false)
  assert.equal(opensMenu(' ', false), false)
  assert.equal(opensMenu('ArrowDown', true), false)
})

test('a lane whose answers all say more and came back shorter than the page of their own read is stuck; the page as it stands is never read', () => {
  // A bundle's answer for one lane: `more` as the server says it against the page it cut the
  // ask to, and as many cards as it gives.
  const cut = (slug, lane, cards, asked, more = true) => ({ slug, asked, board: { lanes: [{ lane, count: 201, cards: Array.from({ length: cards }, (_, i) => card(`tasks/c${i}`)), more }] } })
  const of = (answers) => (slug) => answers.find((a) => a.slug === slug)?.asked
  // The server cut the ask of 400 to its largest page: a lane that says more with 200 cards.
  assert.deepEqual(stuckLanes([cut('notes', 'ready', 200, 400)], of([cut('notes', 'ready', 200, 400)])), ['ready'])
  // Asked 200 and given 200, the table cannot know the ceiling: the button stands, and the
  // click past it — asked 400, given 200 — is the one that withholds it.
  const full = [cut('notes', 'ready', 200, 200)]
  assert.deepEqual(stuckLanes(full, of(full)), [])
  // A lane that says no more is not offered more, and is not stuck.
  const done = [cut('notes', 'ready', 7, 50, false)]
  assert.deepEqual(stuckLanes(done, of(done)), [])
  // The page of each answer's own read decides, never the page as it stands: the ask of 400
  // grew under a slower bundle whose answer on the page is still the one read with 100 — it
  // holds as many as it asked for and is not taken for a ceiling.
  const slow = [cut('notes', 'ready', 200, 400), cut('guide', 'ready', 100, 100)]
  assert.deepEqual(stuckLanes(slow, of(slow)), [])
  assert.deepEqual(stuckLanes([cut('notes', 'ready', 200, 400), cut('guide', 'ready', 200, 400)], () => 400), ['ready'])
  // A bundle that says no more of the lane leaves the cut one alone: every answer saying more
  // is shorter than its ask.
  assert.deepEqual(stuckLanes([cut('notes', 'ready', 200, 400), cut('guide', 'ready', 30, 400, false)], () => 400), ['ready'])
  // A lane is asked alone. Waiting says more in the one bundle that was cut, and is stuck;
  // Ready has a bundle whose answer is as long as its own read asked for, and stands.
  const many = (n) => Array.from({ length: n }, (_, i) => card(`tasks/c${i}`))
  const two = [
    { slug: 'notes', asked: 400, board: { lanes: [
      { lane: 'ready', count: 201, cards: many(200), more: true },
      { lane: 'waiting', count: 300, cards: many(200), more: true },
    ] } },
    { slug: 'guide', asked: 200, board: { lanes: [
      { lane: 'ready', count: 400, cards: many(200), more: true },
      { lane: 'waiting', count: 80, cards: many(80), more: false },
    ] } },
  ]
  assert.deepEqual(stuckLanes(two, of(two)), ['waiting'])
  // A page unknown is never read as a cut; no answer is nothing; Closed is never among them.
  assert.deepEqual(stuckLanes([cut('notes', 'ready', 200, 400)], () => undefined), [])
  assert.deepEqual(stuckLanes([cut('notes', 'ready', 200, 400)]), [])
  assert.deepEqual(stuckLanes([], () => 400), [])
  assert.deepEqual(stuckLanes(null, () => 400), [])
  assert.deepEqual(stuckLanes([{ slug: 'notes', board: { lanes: [{ lane: 'closed', count: 900, cards: [], more: true }] } }], () => 400), [])
})

test('the line under the table says how many rows are shown of how many the lanes count', () => {
  assert.equal(tally(one, rowsOf(one)), '13 rows shown: the lanes count 16.')
  assert.equal(tally(one, rowsOf(one, { lane: 'ready' }), { lane: 'ready' }), '3 rows shown: Ready counts 3.')
  assert.equal(tally(one, rowsOf(one, { find: 'INK' }), { find: 'INK' }), '1 row shown: the lanes count 16; matching “INK”.')
  assert.equal(tally(one, rowsOf(one, { lane: 'closed' }), { lane: 'closed' }), '6 rows shown: Closed counts 9.')
  // A chip's figure is its lane's count, and every lane's sum for All.
  assert.equal(counted(one, 'closed'), 9)
  assert.equal(counted(one, ALL), 16)
  assert.equal(counted(null, ALL), 0)
})

test('the address keeps the view, the sort and its order, the lane and the find; a default writes nothing', () => {
  assert.deepEqual(queryOf(''), DEFAULTS)
  assert.deepEqual(queryOf('?view=table&sort=updated&order=desc&lane=ready&find=proof'), { view: 'table', sort: 'updated', order: 'desc', lane: 'ready', find: 'proof' })
  assert.deepEqual(queryOf('?view=grid&sort=nope&order=sideways&lane=maybe'), DEFAULTS)
  assert.deepEqual(queryOf('?sort=updated&order=asc'), { ...DEFAULTS, sort: 'updated' })
  assert.equal(searchOf(DEFAULTS), '')
  assert.equal(searchOf({ view: 'table' }), 'view=table')
  assert.equal(searchOf({ view: 'table', sort: 'updated', order: 'desc', lane: 'ready', find: ' proof ' }), 'view=table&sort=updated&order=desc&lane=ready&find=proof')
  // An order without its sort writes nothing; an ascending one is the sort alone.
  assert.equal(searchOf({ sort: '', order: 'desc' }), '')
  assert.equal(searchOf({ sort: 'updated', order: 'asc' }), 'sort=updated')
  const state = { view: 'table', sort: 'holder', order: 'desc', lane: ALL, find: 'ink' }
  assert.deepEqual(queryOf(`?${searchOf(state)}`), state)
})

test('a head’s click sorts least first, reverses, and a third stands back in the board’s order', () => {
  let state = DEFAULTS
  assert.equal(ariaSort(state, 'task'), undefined)
  state = { ...state, ...nextSort(state, 'task') }
  assert.deepEqual([state.sort, state.order, ariaSort(state, 'task')], ['task', 'asc', 'ascending'])
  state = { ...state, ...nextSort(state, 'task') }
  assert.deepEqual([state.sort, state.order, ariaSort(state, 'task')], ['task', 'desc', 'descending'])
  state = { ...state, ...nextSort(state, 'task') }
  assert.deepEqual([state.sort, state.order, ariaSort(state, 'task')], ['', 'asc', undefined])
  // Another head begins its own way, from wherever this one stands.
  state = { ...nextSort(state, 'updated'), order: 'desc' }
  assert.deepEqual(nextSort(state, 'holder'), { sort: 'holder', order: 'asc' })
})
