// The Review's arithmetic, tried by `npm test`: what `review-data.js` answers a session, a walk
// of the pages and an address. Every login and slug below is invented for the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { advanced, asked, pagesOf, readableOf, slugOf, turned, withoutLint } from '../src/review-data.js'

const list = [{ slug: 'ops' }, { slug: 'revu' }]

test('an administrator reads the review of every bundle, whatever grant /me still carries', () => {
  // A member of one base, given no `lint` group there, is promoted: the grant stands and /me
  // still names it. The role is what the list is read by.
  const admin = { login: 'ada', role: 'admin', bases: [{ slug: 'ops', level: 'read', groups: ['memory'] }] }
  assert.equal(readableOf(admin), null)
  assert.deepEqual(asked(list, readableOf(admin)), list, 'the whole list')
  assert.deepEqual(withoutLint(admin), [], 'no bundle is named as not asked')
})

test("a member's list is their grants that name the lint group; the others are named", () => {
  const member = { login: 'mia', role: 'user', bases: [{ slug: 'ops', level: 'read', groups: ['memory'] }, { slug: 'revu', level: 'write' }] }
  assert.equal(readableOf(member), 'revu')
  assert.deepEqual(asked(list, readableOf(member)), [{ slug: 'revu' }])
  assert.deepEqual(withoutLint(member).map((b) => b.slug), ['ops'])
  // No grant names the group: nothing is asked, and the empty line is a string — never an array.
  const none = { ...member, bases: [{ slug: 'ops', level: 'read', groups: ['memory', 'tasks'] }] }
  assert.equal(readableOf(none), '')
  assert.deepEqual(asked(list, readableOf(none)), [])
  assert.deepEqual(asked(list, readableOf({ login: 'bo', role: 'user' })), list, 'a session with no grant is answered by the list itself')
})

test('the walk: page 2 of all, stale chosen and dropped, all again — its first page', () => {
  let pages = pagesOf(null, 'all')
  pages = advanced(pages, 'all', 'c1')
  assert.deepEqual(pages, { reason: 'all', cursors: [null, 'c1'], at: 1 }, 'page 2 of all')
  // A reason opened is its first page: a cursor belongs to the reason it was answered for.
  assert.deepEqual(pagesOf(pages, 'stale'), { reason: 'stale', cursors: [null], at: 0 })
  pages = turned(pagesOf(pages, 'stale'), 'stale', 0)
  assert.deepEqual(pages, { reason: 'stale', cursors: [null], at: 0 })
  // Chosen and dropped: all again starts at its first page — page 2 is not restored.
  pages = pagesOf(pages, 'all')
  assert.deepEqual(pages, { reason: 'all', cursors: [null], at: 0 })
})

test('Next and Previous keep their history inside the active reason', () => {
  let pages = advanced(advanced(advanced(pagesOf(null, 'all'), 'all', 'c1'), 'all', 'c2'), 'all', 'c3')
  assert.deepEqual(pages, { reason: 'all', cursors: [null, 'c1', 'c2', 'c3'], at: 3 })
  pages = turned(pages, 'all', 1)
  assert.deepEqual(pages, { reason: 'all', cursors: [null, 'c1', 'c2', 'c3'], at: 1 }, 'Previous asks a cursor that was answered')
  // A step back and Next again: the history is cut behind the page shown.
  pages = advanced(pages, 'all', 'c2-again')
  assert.deepEqual(pages, { reason: 'all', cursors: [null, 'c1', 'c2-again'], at: 2 })
  // The history of the other reason stands untouched meanwhile.
  assert.deepEqual(pagesOf(pages, 'island'), { reason: 'island', cursors: [null], at: 0 })
})

test('a slug that does not decode is no bundle: the list is shown, and nothing is thrown', () => {
  assert.equal(slugOf('%FF'), '')
  assert.equal(slugOf('%E0%A4%A'), '')
  assert.equal(slugOf('notes'), 'notes')
  assert.equal(slugOf('%C3%A9tude'), 'étude')
  assert.equal(slugOf(''), '')
})
