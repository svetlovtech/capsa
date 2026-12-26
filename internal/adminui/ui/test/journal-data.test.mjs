import test from 'node:test'
import assert from 'node:assert/strict'
import { MAX_ROWS, figures, mergeFresh, nextCursor, outcomeOf, pageURL, targetOf, targetsOf, windowSince } from '../src/journal-data.js'

const row = (seq, status = 'answered', ms = 5) => ({ seq, at: '2026-12-12T09:00:00Z', token_id: 't1', actor: 'agent', kind: 'tool', name: 'memory_search', bundle: 'guide', status, ms })

test('the window is the head minus 100, never below 0', () => {
  assert.equal(windowSince(5042), 4942)
  assert.equal(windowSince(100), 0)
  assert.equal(windowSince(99), 0)
  assert.equal(windowSince(0), 0)
})

test('one request with one bound: the baseline names no since, a window names its cursor, a filter goes to the route', () => {
  assert.equal(pageURL({ limit: 1 }), '/api/admin/journal?limit=1')
  assert.equal(pageURL({ since: 4942 }), `/api/admin/journal?limit=${MAX_ROWS}&since=4942`)
  assert.equal(
    pageURL({ since: 4942, kind: 'api', token: 't1', bundle: 'guide' }),
    `/api/admin/journal?limit=${MAX_ROWS}&since=4942&kind=api&token=t1&bundle=guide`,
  )
  // An empty filter asks for nothing, and the route's own default stands.
  assert.equal(pageURL({ since: 3, kind: '', token: '', bundle: '' }), `/api/admin/journal?limit=${MAX_ROWS}&since=3`)
})

test('a poll\u2019s fresh rows (the route answers oldest first) go over the shown ones, newest first, once each, past the window dropped', () => {
  const shown = [row(90), row(89), row(88)]
  const fresh = [row(90), row(91), row(92)] // oldest first, as the route answers; 90 is the poll's own echo
  assert.deepEqual(
    mergeFresh(fresh, shown).map((r) => r.seq),
    [92, 91, 90, 89, 88],
  )
  // The window never grows past its bound.
  const old = Array.from({ length: MAX_ROWS }, (_, i) => row(MAX_ROWS - i))
  const merged = mergeFresh([row(MAX_ROWS + 1), row(MAX_ROWS + 2)], old)
  assert.equal(merged.length, MAX_ROWS)
  assert.deepEqual(
    merged.slice(0, 2).map((r) => r.seq),
    [MAX_ROWS + 2, MAX_ROWS + 1],
  )
  // An answer that has not come shows what there is.
  assert.deepEqual(mergeFresh(null, shown).map((r) => r.seq), [90, 89, 88])
  assert.deepEqual(mergeFresh([], null), [])
})

test('the cursor takes the answer\u2019s head even when the page is empty — the journal\u2019s own read writes no row, so the polling never feeds the list', () => {
  const before = 5042
  // An empty page between calls: its next is the head, and the cursor takes it.
  assert.equal(nextCursor({ journal: [], next: 5042, has_more: false }, before), 5042)
  // A page with rows carries its next past them.
  assert.equal(nextCursor({ journal: [row(5043)], next: 5044, has_more: false }, before), 5044)
  // An answer that is not a page leaves the cursor where it was.
  assert.equal(nextCursor(undefined, before), before)
  assert.equal(nextCursor({}, before), before)
})

test('an outcome is the word the row carries, or the class of its three digits', () => {
  assert.equal(outcomeOf('answered'), 'answered')
  assert.equal(outcomeOf('is_error'), 'is_error')
  assert.equal(outcomeOf('refused'), 'refused')
  assert.equal(outcomeOf('200'), 'answered')
  assert.equal(outcomeOf('302'), 'answered')
  assert.equal(outcomeOf('403'), 'refused')
  assert.equal(outcomeOf('404'), 'refused')
  assert.equal(outcomeOf('500'), 'is_error')
  assert.equal(outcomeOf('599'), 'is_error')
  assert.equal(outcomeOf('99'), 'other')
  assert.equal(outcomeOf('600'), 'other')
  assert.equal(outcomeOf('answered?'), 'other')
  assert.equal(outcomeOf(''), 'other')
})

test('a row’s key — slug/path, the concept a call read — is read as the route wants it; a row that keeps none, or a key that is not one, is null', () => {
  assert.deepEqual(targetOf('notes/dir/one'), { slug: 'notes', path: 'dir/one' })
  // The slash of the key is the first one: a path keeps its own.
  assert.deepEqual(targetOf('notes/dir/one/two'), { slug: 'notes', path: 'dir/one/two' })
  // Nothing kept — a search, a write, a refused path — and a key that is not one.
  assert.equal(targetOf(''), null)
  assert.equal(targetOf(undefined), null)
  assert.equal(targetOf(null), null)
  assert.equal(targetOf(7), null)
  assert.equal(targetOf('notes'), null)
  assert.equal(targetOf('notes/'), null)
  assert.equal(targetOf('/one'), null)
})

test('a row’s keys — every document a call read, the first of them the target — are the page’s links: the list in its order; a row of the shape before the list keeps its one key; a row that read none keeps none', () => {
  assert.deepEqual(targetsOf({ target: 'notes/a', targets: ['notes/a', 'notes/b', 'notes/c'] }), ['notes/a', 'notes/b', 'notes/c'])
  // The shape before the list — the API's row, which reads one concept per route, and an older row.
  assert.deepEqual(targetsOf({ target: 'notes/a' }), ['notes/a'])
  // Nothing read — a search, a write, a refused path — and a list that is not one.
  assert.deepEqual(targetsOf({}), [])
  assert.deepEqual(targetsOf({ target: '', targets: [] }), [])
  assert.deepEqual(targetsOf({ targets: [null, 7, ''] }), [])
  assert.deepEqual(targetsOf({ targets: 'notes/a' }), [])
  assert.deepEqual(targetsOf(null), [])
})

test('the figures are of the rows shown: the calls by outcome and the slowest', () => {
  const rows = [row(1, 'answered', 12), row(2, '403', 3), row(3, 'is_error', 40), row(4, '200', 7), row(5, 'refused', 1)]
  assert.deepEqual(figures(rows), { calls: 5, answered: 2, refused: 2, errors: 1, slowestMs: 40 })
  // No row is slowest but zero, and an empty window is zeros.
  assert.deepEqual(figures([]), { calls: 0, answered: 0, refused: 0, errors: 0, slowestMs: 0 })
  assert.deepEqual(figures(null), { calls: 0, answered: 0, refused: 0, errors: 0, slowestMs: 0 })
  assert.deepEqual(figures([row(1, 'answered', 0)]).slowestMs, 0)
})
