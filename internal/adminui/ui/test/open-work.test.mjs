// The open work of Today's card — pure functions, run by `npm test` (node
// --test, no dependency). Every task below is fictional.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { PAGE, ROWS, countsLine, leftOut, rowsOf, totalsOf, workOf } from '../src/open-work.js'

// A board as the API answers it: the lanes the card reads, their counts and
// their first cards. An open task that waits stands in Waiting.
const at = (minutesAgo) => new Date(Date.UTC(2026, 11, 9, 12, 0) - minutesAgo * 60000).toISOString()
const held = (path, holder, minutesAgo, rank) => ({
  path,
  title: path.toUpperCase(),
  status: 'in_progress',
  rank,
  lease: { holder, claimed_at: at(minutesAgo), expires_at: at(-40) },
})
const open = (path, rank, blocked = 0) => ({
  path,
  title: path.toUpperCase(),
  status: 'open',
  rank,
  ready: blocked === 0,
  blocked_by: Array.from({ length: blocked }, (_, i) => `tasks/dep-${i}`),
})
function board(heldCards, openCards, moreHeld = 0, moreOpen = 0) {
  const ready = openCards.filter((c) => c.blocked_by.length === 0)
  return {
    lanes: [
      { lane: 'ready', count: ready.length + moreOpen, cards: ready },
      { lane: 'waiting', count: openCards.length - ready.length, cards: openCards.filter((c) => !ready.includes(c)) },
      { lane: 'in_progress', count: heldCards.length + moreHeld, cards: heldCards },
    ],
    total: heldCards.length + openCards.length + moreHeld + moreOpen,
  }
}
const answered = (slug, b) => ({ slug, work: workOf(b) })

test('what is kept of a board: the lanes the card reads and their own counts', () => {
  const w = workOf(board([held('tasks/a', 'proof', 3, 1)], [open('tasks/b', 1)], 4, 2))
  assert.deepEqual([w.held.length, w.open.length, w.inProgress, w.openCount], [1, 1, 5, 3])
})

test('a task in Needs a look is kept: one whose lease ran out among the held, one blocked by a closed task among the open', () => {
  const b = board([held('tasks/a', 'proof', 3, 1)], [open('tasks/b', 1)])
  b.lanes.push({ lane: 'attention', count: 3, attention: { in_progress: 1, open: 1, failed: 1 }, cards: [{ ...held('tasks/z', 'mapper', 90, 2), lane: 'attention', reason: 'lease_ran_out' }, { ...open('tasks/c', 3, 1), lane: 'attention', reason: 'blocked_by_a_closed_task' }, { path: 'tasks/f', title: 'F', status: 'failed', lane: 'attention', reason: 'failed' }] })
  const w = workOf(b)
  assert.deepEqual(w.held.map((c) => c.path), ['tasks/a', 'tasks/z'])
  assert.deepEqual(w.open.map((c) => c.path), ['tasks/b', 'tasks/c'])
  assert.deepEqual([w.inProgress, w.openCount], [2, 2])
})

test('the count of Needs a look is the server’s, over the whole lane: an open task past its page is counted', () => {
  const b = board([], [])
  const page = Array.from({ length: 10 }, (_, i) => ({ path: `tasks/f${i}`, title: `F${i}`, status: 'failed', lane: 'attention', reason: 'failed' }))
  b.lanes.push({ lane: 'attention', count: 12, more: true, attention: { in_progress: 0, open: 1, failed: 11 }, cards: page })
  const w = workOf(b)
  assert.deepEqual([w.held, w.open, w.inProgress, w.openCount], [[], [], 0, 1])
  assert.deepEqual(totalsOf([answered('guide', b)]), { inProgress: 0, open: 1 })
})

test('a board that is not an answer is empty, never a throw', () => {
  for (const b of [undefined, null, {}, { lanes: null }, { lanes: [{ lane: 'ready' }] }]) {
    const w = workOf(b)
    assert.deepEqual([w.held, w.open, w.inProgress, w.openCount], [[], [], 0, 0])
  }
})

test('in progress first, the oldest claim first; then the open ones in rank order across the bundles', () => {
  const rows = rowsOf([
    answered('guide', board([held('tasks/new', 'agent', 2, 1)], [open('tasks/late', 9), open('tasks/soon', 1)])),
    answered('paper', board([held('tasks/old', 'proof', 50, 7)], [open('tasks/mid', 4)])),
  ])
  assert.deepEqual(
    rows.map((r) => `${r.slug}/${r.card.path}`),
    ['paper/tasks/old', 'guide/tasks/new', 'guide/tasks/soon', 'paper/tasks/mid', 'guide/tasks/late'],
  )
})

test('a task in progress that nobody holds stands after every claim the page can date', () => {
  const zombie = { path: 'tasks/zombie', title: 'Z', status: 'in_progress', rank: 0 }
  const rows = rowsOf([answered('guide', board([zombie, held('tasks/dated', 'proof', 90, 1)], []))])
  assert.deepEqual(rows.map((r) => r.card.path), ['tasks/dated', 'tasks/zombie'])
})

test('at most eight rows, the rest named a bundle', () => {
  const many = Array.from({ length: 6 }, (_, i) => open(`tasks/open-${i}`, i))
  const old = Array.from({ length: 5 }, (_, i) => held(`tasks/held-${i}`, `h${i}`, 60 - i, i))
  const answeredRows = [
    answered('guide', board(old.slice(0, 3), many.slice(0, 4), 2, 1)),
    answered('paper', board(old.slice(3), many.slice(4), 0, 3)),
  ]
  const rows = rowsOf(answeredRows)
  assert.equal(ROWS, 8)
  assert.equal(rows.length, 8)
  // The five held ones first, the oldest claim first; then three open ones.
  assert.deepEqual(rows.map((r) => r.card.path), [
    'tasks/held-0', 'tasks/held-1', 'tasks/held-2', 'tasks/held-3', 'tasks/held-4', 'tasks/open-0', 'tasks/open-1', 'tasks/open-2',
  ])
  // guide: 3 held + 2 past the page, 4 open + 1 past it — 10, of which 6 are on the card.
  // paper: 2 held, 2 open + 3 past the page — 7, of which 2 are on the card.
  assert.deepEqual(leftOut(answeredRows, rows), [
    { slug: 'guide', more: 4 },
    { slug: 'paper', more: 5 },
  ])
  assert.deepEqual(totalsOf(answeredRows), { inProgress: 7, open: 10 })
})

test('a bundle that shows all of its work is not named; an empty one counts nothing', () => {
  const answeredRows = [
    answered('guide', board([held('tasks/a', 'proof', 1, 1)], [open('tasks/b', 1)])),
    answered('quiet', board([], [])),
  ]
  const rows = rowsOf(answeredRows)
  assert.deepEqual(rows.map((r) => r.card.path), ['tasks/a', 'tasks/b'])
  assert.deepEqual(leftOut(answeredRows, rows), [])
  assert.deepEqual(totalsOf(answeredRows), { inProgress: 1, open: 1 })
})

test('the page the card reads of a column is the Board\'s own of a group', () => {
  assert.equal(PAGE, 10)
})

test('no task anywhere: no heading line of zeros over the one quiet line', () => {
  const quiet = [answered('guide', board([], [])), answered('paper', board([], []))]
  assert.equal(countsLine(totalsOf(quiet)), false)
  assert.equal(countsLine(totalsOf([answered('paper', board([held('tasks/a', 'proof', 1, 1)], []))])), true)
  assert.equal(countsLine(totalsOf([answered('paper', board([], [open('tasks/b', 1)]))])), true)
  const home = readFileSync(new URL('../src/home.jsx', import.meta.url), 'utf8')
  assert.match(home, /read\.length > 0 && countsLine\(totals\)/)
})

// The card on the page: its place in Today's sources, after the changes and
// alone in a row of its whole width; one read of a board, on a mount — no
// timer in the page.
test('the card stands after the changes, alone in its row, and nothing is polled', () => {
  const home = readFileSync(new URL('../src/home.jsx', import.meta.url), 'utf8')
  const body = home.slice(home.indexOf('export default function Home'))
  const at = (name) => body.indexOf(`<${name} `)
  assert.ok(at('Changes') > -1 && at('OpenWork') > at('Changes') && at('Sections') > at('OpenWork'))
  assert.match(body, /className="today today-wide">\s*<OpenWork admin=\{admin\} \/>\s*<\/div>/)
  assert.match(home, /\/tasks\/board\?limit=\$\{PAGE\}/)
  for (const timer of ['setInterval', 'setTimeout', 'requestAnimationFrame']) assert.ok(!home.includes(timer), timer)
})
