// The Review's arithmetic, tried by `npm test`: what `review-data.js` answers a session, a walk
// of the pages and an address. Every login and slug below is invented for the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  CONFIRMED,
  DISMISSED,
  REVIEWED,
  SOURCE_CHANGED,
  advanced,
  asked,
  errorAfterMark,
  listQuery,
  markBody,
  markedUrl,
  pagesOf,
  readableOf,
  refusedMark,
  slugOf,
  sourceLine,
  turned,
  walkKey,
  withoutLint,
} from '../src/review-data.js'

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

const changed = (figures, extra = {}) => ({
  path: 'notes/policy.md',
  type: 'Note',
  status: 'stable',
  version: 3,
  reasons: [{ rule: SOURCE_CHANGED, figures }],
  ...extra,
})

test('the seventh reason: a candidate once a note, its sources, the oldest change and its link history', () => {
  const sources = [{ path: 'rules/a.md', version: 7 }, { path: 'rules/b.md', version: 2 }]
  assert.equal(sourceLine({ sources_changed: 2, oldest_change_days: 5, certain: true, sources }), '2 sources changed · oldest change 5 days ago · link history certain')
  assert.equal(sourceLine({ sources_changed: 1, oldest_change_days: 1, certain: false, sources }), '1 source changed · oldest change 1 day ago · link history incomplete')
  // A change of to-day is not said, as the six say no zero; an uncertain history is said by its false alone.
  assert.equal(sourceLine({ sources_changed: 3, oldest_change_days: 0, certain: false, sources }), '3 sources changed · link history incomplete')
  // The figures of one of the six are not a line of the seventh.
  assert.equal(sourceLine({ age_days: 40 }), 'sources changed · link history certain')
})

test('the walk of the reviewed is another walk: the pages are kept under the reason and its list', () => {
  assert.equal(walkKey('source_changed', ''), 'source_changed')
  assert.equal(walkKey('source_changed', REVIEWED), 'source_changed/reviewed')
  assert.equal(walkKey('stale', REVIEWED), 'stale', 'the list is of the seventh alone')
  let pages = advanced(pagesOf(null, walkKey('source_changed', '')), 'source_changed', 'c1')
  assert.deepEqual(pagesOf(pages, walkKey('source_changed', REVIEWED)), { reason: 'source_changed/reviewed', cursors: [null], at: 0 }, 'the reviewed starts at its first page')
  // The address: the list is read under its reason alone — another reason never asks for it.
  assert.equal(listQuery('?reason=source_changed&list=reviewed', 'source_changed'), REVIEWED)
  assert.equal(listQuery('?reason=stale&list=reviewed', 'stale'), '')
  assert.equal(listQuery('?reason=source_changed&list=other', 'source_changed'), '')
  assert.equal(listQuery('', 'all'), '')
})

test('a mark names the revisions seen: the note, its sources as they stand and the word', () => {
  const c = changed({ sources_changed: 2, certain: true, sources: [{ path: 'rules/a.md', version: 7 }, { path: 'rules/b.md', version: 2 }] })
  const digest = 'a'.repeat(64)
  const carried = changed({ sources_changed: 2, certain: true, sources: [{ path: 'rules/a.md', version: 7 }, { path: 'rules/b.md', version: 2 }], digest })
  assert.deepEqual(markBody(carried), { path: 'notes/policy.md', version: 3, digest, mark: 'confirmed' }, 'the digest is sent, never the list')
  assert.equal(markBody({ ...carried, reasons: [{ rule: 'source_changed', figures: { sources: [{ path: 'rules/a.md', version: 7 }] } }] }), null, 'no digest: nothing to mark')
  assert.equal(markBody({ ...carried, reasons: [{ rule: 'source_changed', figures: { digest: 'abc' } }] }), null, 'a digest of another shape: nothing to mark')
  assert.equal(markBody(carried, DISMISSED).mark, 'dismissed')
  // A word that is neither is the default, never one the route refuses.
  assert.equal(markBody(carried, 'seen').mark, 'confirmed')
  // A candidate of the six, or one without a source read, is nothing to mark.
  assert.equal(markBody({ path: 'a.md', version: 1, reasons: [{ rule: 'OKF-I005', figures: { age_days: 3 } }] }), null)
  assert.equal(markBody(changed({ sources_changed: 1, sources: [] })), null)
  assert.equal(markedUrl('ops', 'notes/policy.md'), '/api/admin/bundles/ops/review/seen?path=notes%2Fpolicy.md')
})

test('a mark saved clears the refusal of a mark and leaves the failure of a clear', () => {
  // Clearing one candidate failed while the dialog of another stood open: its failure is shown behind the
  // modal, and the mark saved must not take it — the administrator has not read it yet.
  const failedClear = { status: 502, detail: 'capsa did not answer.' }
  assert.equal(errorAfterMark(failedClear), failedClear, 'the failure of a clear stays')
  const refused = refusedMark()
  assert.equal(refused.status, 409)
  assert.match(refused.detail, /written since the page was read/)
  assert.equal(errorAfterMark(refused), null, 'a mark saved after a refused one clears the conflict')
  assert.equal(errorAfterMark(null), null)
})
