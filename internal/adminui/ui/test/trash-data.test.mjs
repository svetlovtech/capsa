import test from 'node:test'
import assert from 'node:assert/strict'
import { PAGE, basesOf, dayOf, leftWords, mergePage, nextOf, purgeLine, reasonWords, restoreOne, restoredWords, restoreURL, rowName, trashURL, withoutRow } from '../src/trash-data.js'

// Every slug and path below is invented for the test.
const row = (path, extra = {}) => ({ path, type: 'Note', title: '', version: 1, deleted_at: '2026-12-12T09:00:00Z', days_left: 30, restorable: true, ...extra })

test('the listing is asked by its page of a hundred, with the cursor where a page follows, and inspected only while the switch is on', () => {
  assert.equal(PAGE, 100)
  assert.equal(trashURL('notes'), '/api/admin/bundles/notes/trash?limit=100')
  assert.equal(trashURL('notes', { cursor: 'eyJpZCI6MX0' }), '/api/admin/bundles/notes/trash?limit=100&cursor=eyJpZCI6MX0')
  assert.equal(trashURL('notes', { inspect: true }), '/api/admin/bundles/notes/trash?limit=100&inspect=true')
  // A base's slug and a path are each encoded on their own.
  assert.equal(trashURL('a b/c'), '/api/admin/bundles/a%20b%2Fc/trash?limit=100')
})

test('the restore is the standing route: the address’s segments each encoded', () => {
  assert.equal(restoreURL('notes', 'guide/run book'), '/api/admin/bundles/notes/restore/guide/run%20book')
  // A key ending in .md travels as its file's address — addressOf's, which the page passes.
  assert.equal(restoreURL('ops', 'one/two.md.md'), '/api/admin/bundles/ops/restore/one/two.md.md')
})

test('one click is one call of the restore route, answering what it answered', async () => {
  const calls = []
  const answer = await restoreOne(async (method, url) => {
    calls.push([method, url])
    return { path: 'guide/run', version: 4 }
  }, 'notes', 'guide/run')
  assert.deepEqual(calls, [['POST', '/api/admin/bundles/notes/restore/guide/run']], 'the restore route once')
  assert.deepEqual(answer, { path: 'guide/run', version: 4 })
})

test('a row is named by its title, and without one by its last segment', () => {
  assert.equal(rowName(row('guide/run', { title: 'How to run' })), 'How to run')
  assert.equal(rowName(row('guide/run', { title: '  ' })), 'run')
  assert.equal(rowName(row('run')), 'run')
  assert.equal(rowName(row('')), '')
})

test('the day of a deletion is a calendar day — one word for two instants of a day, and «—» for no time', () => {
  // Noon and one in the afternoon of one day are one local day in every zone of the world.
  assert.equal(dayOf('2026-12-12T12:00:00Z'), dayOf('2026-12-12T13:00:00Z'), 'the same local day, one word')
  assert.notEqual(dayOf('2026-12-12T12:00:00Z'), dayOf('2026-12-13T12:00:00Z'), 'another day, another word')
  assert.equal(dayOf(undefined), '—')
  assert.equal(dayOf('not a time'), '—')
})

test('the days left as the route counts them: zero is the worker’s next pass, one day, many days, and no figure at all', () => {
  assert.equal(leftWords(0), 'Goes at the worker’s next pass')
  assert.equal(leftWords(1), '1 day left')
  assert.equal(leftWords(30), '30 days left')
  assert.equal(leftWords(undefined), '—')
  assert.equal(leftWords(-2), '—')
})

test('a reason is said in words, and a row the restore takes — or a reason unknown — says none', () => {
  assert.match(reasonWords('live'), /live concept stands at this path/)
  assert.match(reasonWords('lease'), /lease/)
  assert.equal(reasonWords(''), null)
  assert.equal(reasonWords(undefined), null)
  assert.equal(reasonWords('tomorrow'), null)
})

test('the purge’s line carries the setting’s days as the route answers them, never a number of the page’s own', () => {
  assert.match(purgeLine(30), /^A deleted document stays in the trash for 30 days after its deletion, then the worker’s pass takes it for good/)
  assert.match(purgeLine(30), /about once an hour\. Nothing on this page purges\.$/)
  assert.match(purgeLine(1), /for 1 day after/)
  assert.match(purgeLine(45), /for 45 days after/)
  // A server whose setting names no day purges nothing — and a day is never typed for it.
  assert.match(purgeLine(0), /No purge runs on this server/)
  assert.match(purgeLine(undefined), /No purge runs on this server/)
})

test('the row of a restore leaves the list, once whatever page put it there', () => {
  const shown = [row('guide/a'), row('guide/b'), row('guide/a')]
  assert.deepEqual(withoutRow(shown, 'guide/a').map((r) => r.path), ['guide/b'])
  assert.deepEqual(withoutRow(shown, 'guide/zzz'), shown, 'a path that is not there takes nothing')
  assert.deepEqual(withoutRow(null, 'guide/a'), [])
})

test('the page that follows goes under the rows shown, once each by path, in the route’s order; the cursor is null when none stands', () => {
  const shown = [row('guide/a'), row('guide/b')]
  const page = { concepts: [row('guide/b'), row('guide/c')], next_cursor: 'next' }
  assert.deepEqual(mergePage(shown, page).map((r) => r.path), ['guide/a', 'guide/b', 'guide/c'])
  assert.deepEqual(mergePage([], { concepts: [row('guide/a')] }).map((r) => r.path), ['guide/a'])
  assert.deepEqual(mergePage(shown, null), shown)
  assert.deepEqual(mergePage(shown, {}), shown)
  assert.equal(nextOf(page), 'next')
  assert.equal(nextOf({ concepts: [] }), null)
  assert.equal(nextOf({ next_cursor: '' }), null)
  assert.equal(nextOf(null), null)
})

test('the line after a click says what came back, with the version the restore answered', () => {
  assert.equal(restoredWords({ path: 'guide/run', version: 4 }), 'live again in the base, at v4.')
  assert.equal(restoredWords({ path: 'guide/run' }), 'live again in the base.')
})

test('/trash lists the bases it is answered by slug, a row without one left out, and nothing for no list', () => {
  assert.deepEqual(
    basesOf([{ slug: 'ops', title: 'Operations' }, { slug: 'notes' }, { title: 'no slug' }, null]),
    [
      { slug: 'notes', title: '' },
      { slug: 'ops', title: 'Operations' },
    ],
  )
  assert.deepEqual(basesOf(null), [])
  assert.deepEqual(basesOf({}), [])
})
