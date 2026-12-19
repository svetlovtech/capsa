// The cards under the open work on Today — what each keeps of the API's answer and the addresses of their reads —
// pure functions, run by `npm test` (node --test, no dependency). Every bundle, task and document below is fictional.
// The cards' words with data and without are read by render.test.mjs, through the server renderer.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { setInspect } from '../src/inspect.js'
import { missUrl } from '../src/misses-data.js'
import { BOARD_PAGE, LEASES_SHOWN, NEW_SHOWN, PARTIAL_LEASES, WEEK, boardUrl, hygieneUrl, newOf, ofBundles, ranOut, recentUrl, staleOf } from '../src/home-widgets.js'

const src = (file) => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')

test('the reads of the cards: the week\'s window, a board\'s largest page and a bundle\'s hygiene — inspected only while the switch is on', () => {
  assert.equal(WEEK, 7)
  assert.equal(recentUrl(false), `/api/admin/recent?days=${WEEK}`)
  assert.equal(boardUrl('notes', false), `/api/admin/bundles/notes/tasks/board?limit=${BOARD_PAGE}`)
  assert.equal(BOARD_PAGE, 200, 'the largest page a board answers')
  assert.equal(hygieneUrl('a b', false), '/api/admin/bundles/a%20b/hygiene')
  setInspect(true)
  try {
    assert.equal(recentUrl(true), `/api/admin/recent?days=${WEEK}&inspect=true`)
    assert.equal(boardUrl('notes', true), `/api/admin/bundles/notes/tasks/board?limit=${BOARD_PAGE}&inspect=true`)
    assert.equal(hygieneUrl('notes', true), '/api/admin/bundles/notes/hygiene?inspect=true')
    // The card of the week's misses stands on Today as it did: its read carries the switch too.
    assert.equal(missUrl(7, 5), '/api/admin/queries/misses?days=7&limit=5&inspect=true')
  } finally {
    setInspect(false)
  }
  assert.equal(missUrl(7, 5), '/api/admin/queries/misses?days=7&limit=5', 'nothing added while the switch is off — never inspect=false')
})

// A card of a board: a task in progress with a lease, its health the server's word.
const held = (path, expires, health = 'ran_out') => ({ path, title: path.toUpperCase(), status: 'in_progress', lease: { holder: 'worker-1', claimed_at: '2026-12-01T09:00:00Z', expires_at: expires }, health })
const board = (slug, cards, more = false) => ({ slug, board: { bundle: slug, lanes: [{ lane: 'ready', count: 0, cards: [] }, { lane: 'in_progress', count: 0, cards: [] }, { lane: 'attention', count: cards.length, cards, more, attention: { in_progress: cards.length } }] } })

test('the leases that ran out: the board\'s own word over the cards answered, the latest to run out first, three at most', () => {
  const all = ranOut([
    board('notes', [held('tasks/first', '2026-12-10T08:00:00Z'), held('tasks/fifth', '2026-12-09T08:00:00Z'), { path: 'tasks/nobody', title: 'Nobody', status: 'in_progress' }, held('tasks/third', '2026-12-12T08:00:00Z', 'live')]),
    board('ops', [held('tasks/second', '2026-12-11T08:00:00Z'), held('tasks/fourth', '2026-12-13T08:00:00Z')]),
  ])
  assert.deepEqual(all.rows.map((r) => `${r.slug}/${r.card.path}`), ['ops/tasks/fourth', 'ops/tasks/second', 'notes/tasks/first'])
  assert.equal(all.count, 4, 'the count is of every card that ran out across the bundles, the rows are three')
  assert.equal(all.partial, false)
  assert.equal(LEASES_SHOWN, 3)
  assert.equal(NEW_SHOWN, 5)
})

test('a task in progress that holds no lease is not a lease that ran out; a lane past its page says the count may be short', () => {
  const alone = ranOut([board('notes', [{ path: 'tasks/nobody', status: 'in_progress' }])])
  assert.deepEqual(alone, { rows: [], count: 0, partial: false })
  const paged = ranOut([board('notes', [held('tasks/one', '2026-12-10T08:00:00Z')], true)])
  assert.equal(paged.partial, true)
  assert.equal(paged.count, 1)
  assert.match(PARTIAL_LEASES, /cards the boards answer/)
  // A closed lane past its page holds no such task: it says nothing.
  assert.equal(ranOut([{ slug: 'notes', board: { lanes: [{ lane: 'closed', count: 400, cards: [], more: true }] } }]).partial, false)
})

test('an answer that is not a board is empty, never a throw; a lease whose end cannot be read stands last', () => {
  assert.deepEqual(ranOut([]), { rows: [], count: 0, partial: false })
  assert.deepEqual(ranOut([{ slug: 'x' }, { slug: 'y', board: null }, { slug: 'z', board: { lanes: 'no' } }]), { rows: [], count: 0, partial: false })
  const rows = ranOut([board('notes', [held('tasks/undated', 'nope'), held('tasks/dated', '2026-12-10T08:00:00Z')])]).rows
  assert.deepEqual(rows.map((r) => r.card.path), ['tasks/dated', 'tasks/undated'])
})

test('the stale concepts by bundle: the bundles with any named, the worst first, a tie in the listing\'s order', () => {
  const answered = [
    { slug: 'notes', hygiene: { bundle: 'notes', stale: 3 } },
    { slug: 'ops', hygiene: { bundle: 'ops', stale: 0 } },
    { slug: 'play', hygiene: { bundle: 'play', stale: 11 } },
    { slug: 'zoo', hygiene: { stale: 3 } },
    { slug: 'none' },
  ]
  assert.deepEqual(staleOf(answered), [{ slug: 'play', stale: 11 }, { slug: 'notes', stale: 3 }, { slug: 'zoo', stale: 3 }])
  assert.deepEqual(staleOf([]), [])
})

test('the week\'s new documents: five rows at most in the route\'s order, the count by bundle the largest first', () => {
  const newest = ['a', 'b', 'c', 'd', 'e', 'f'].map((p) => ({ bundle: 'notes', path: `notes/${p}`, title: p.toUpperCase(), created_at: '2026-12-18T10:00:00Z' }))
  const out = newOf({ days: 7, concepts: 9, by_bundle: [{ bundle: 'ops', concepts: 2 }, { bundle: 'notes', concepts: 7 }], newest })
  assert.equal(out.days, 7)
  assert.equal(out.concepts, 9)
  assert.deepEqual(out.rows.map((r) => r.path), ['notes/a', 'notes/b', 'notes/c', 'notes/d', 'notes/e'])
  assert.deepEqual(out.byBundle, [{ bundle: 'notes', concepts: 7 }, { bundle: 'ops', concepts: 2 }])
  assert.deepEqual(newOf(null), { days: WEEK, concepts: 0, rows: [], byBundle: [] }, 'nothing read yet')
  assert.deepEqual(newOf({ newest: 'no', by_bundle: null }), { days: WEEK, concepts: 0, rows: [], byBundle: [] })
})

test('the state of a card over the bundles\' listing: listed, answered, failed and still on its way', () => {
  const answers = new Map([['notes', { data: { stale: 1 } }], ['ops', { error: { status: 404, detail: 'off' } }]])
  assert.deepEqual(ofBundles({ bundles: null, answers }), { listed: false, list: [], answered: [], failed: [], pending: false })
  const q = ofBundles({ bundles: [{ slug: 'notes' }, { slug: 'ops' }, { slug: 'play' }], answers })
  assert.equal(q.listed, true)
  assert.deepEqual(q.answered.map((b) => b.slug), ['notes'])
  assert.deepEqual(q.failed.map((b) => b.slug), ['ops'])
  assert.equal(q.pending, true, 'play\'s read is on its way')
  assert.equal(ofBundles({ bundles: 'no', answers }).listed, false, 'an answer that is not a listing')
})

test('what Today asks: the three cards stand in a row under the open work, and every read of the page carries the switch', () => {
  const home = src('home.jsx')
  assert.match(home, /<OpenWork admin=\{admin\} \/>\n\s+<\/div>\n\s+<div className="today today-trio">\n\s+<NewDocuments admin=\{admin\} trends=\{trends\} \/>\n\s+<ExpiredLeases \/>\n\s+<Stale \/>\n/)
  assert.doesNotMatch(home, /function useGet\(/, 'the page\'s one reader is the widgets\' file\'s')
  assert.match(home, /api\.get\(withInspect\('\/api\/admin\/bundles', inspect\)\)/)
  assert.match(home, /api\.get\(withInspect\(`\/api\/admin\/bundles\/\$\{enc\(b\.slug\)\}\/tasks\/board\?limit=\$\{PAGE\}`, inspect\)\)/)
  // No read of the page is asked bare: each goes through withInspect, or through the reader that does.
  for (const file of ['home.jsx', 'home-widgets.jsx']) {
    assert.doesNotMatch(src(file), /api\.get\((['`])\/api/, `${file}: a bare address`)
  }
  const widgets = src('home-widgets.jsx')
  assert.match(widgets, /api\.get\(withSwitch\(url\)\)/)
  assert.match(widgets, /api\.get\(withSwitch\('\/api\/admin\/bundles'\)\)/)
  assert.match(widgets, /api\.get\(route\(b\.slug, inspect\)\)/)
  // A session without the admin scope is never answered the route of the whole installation: it is never asked.
  assert.match(widgets, /useGet\(admin \? recentUrl\(inspecting\(\)\) : null\)/)
  // The trends are read once a page, through the one reader — an administrator's alone — and passed to the numbers it pairs.
  assert.match(home, /useGet\(admin \? trendsUrl\(inspecting\(\)\) : null\)/)
  assert.equal((home.match(/api\/admin\/trends/g) ?? []).length, 0, 'the address of the trends is home-trends.js\'s alone')
  assert.match(home, /<Overview status=\{status\} live=\{live\} rows=\{rows\} trends=\{trends\} \/>/)
  assert.match(home, /underCounts=\{misses \? <Trend pair=\{misses\} \/> : undefined\}/, 'the trend of the misses stands under the counts of its card, and draws none without a pair')
  assert.doesNotMatch(home + widgets, /today-trend-line|today-trend-term|term=/, 'no line of Home names what it counts: each stands under its number')
  assert.match(widgets, /<Trend pair=\{pairOf\(trends, 'new_documents'\)} \/>/)
  assert.match(widgets, /<span className="today-day"><When at=\{row\.created_at\} \/><\/span>/, 'the day of a document is a stamp')
  assert.doesNotMatch(widgets, /dayWord|\{row\.path\}<\/small>/, 'no bare month and day, no path as one text')
})
