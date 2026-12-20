// The curator's mode of Browse: the verdicts' dialog texts, the one request a verdict makes, and
// the mass run's fold over the answers — the rule as the page pins it. Every path below is invented.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  ALREADY, barWords, checkedIn, clean, CURRENT, dialogOf, DUPLICATE, firstFailure, lineOf, massDialog, MASS, mayCheck,
  outcomeOf, reasonOf, requestOf, restOf, runMass, skipped, standing, STALE, stateWords, tally, toggleChecked, twinsOf,
  VERDICTS, WRITTEN,
} from '../src/curator-data.js'

const keyOf = (p) => p.split('/').map(encodeURIComponent).join('/')
const doc = { path: 'howto/run', replacement: 'howto/walk', keep: 'howto/rest' }

test('the bar has three verdicts and a mass takes two: never Duplicate, which names its kept one', () => {
  assert.deepEqual(VERDICTS.map((v) => v.id), [CURRENT, STALE, DUPLICATE])
  assert.deepEqual(MASS, [CURRENT, STALE])
})

test('each verdict’s dialog names the path and what the write does; Stale never names the trash as its way', () => {
  const current = dialogOf(CURRENT, doc)
  assert.match(current.title, /current/)
  assert.ok(current.body.some((l) => l.includes('howto/run') && l.includes('verified')))
  const stale = dialogOf(STALE, doc)
  assert.match(stale.title, /Retire/)
  assert.ok(stale.body.some((l) => l.includes('howto/run') && l.includes('deprecated') && l.includes('kept readable')))
  assert.ok(stale.body.some((l) => l.includes('howto/walk') && l.includes('replaces')))
  assert.match(stale.confirm, /superseded/)
  const none = dialogOf(STALE, { path: 'howto/run', replacement: '' })
  assert.ok(none.body.some((l) => /no replacement/.test(l)))
  assert.match(none.confirm, /no replacement/)
  const dup = dialogOf(DUPLICATE, doc)
  assert.ok(dup.body[0].includes('howto/run') && dup.body[0].includes('howto/rest'), 'both paths, the dropped and the kept')
  assert.ok(dup.body.some((l) => /Merge into it:/.test(l) && /byte for byte/.test(l) && /rewritten/.test(l)))
  assert.ok(dup.body.some((l) => /Supersede by it:/.test(l) && /nothing is copied/.test(l)))
  assert.equal(dup.confirm, 'Merge into it')
  assert.equal(dup.other, 'Supersede by it')
  assert.equal(dialogOf('nope', doc), null)
})

test('a mass’s dialog carries the count, the first five paths and what each write does', () => {
  const paths = ['a/1', 'a/2', 'a/3', 'a/4', 'a/5', 'a/6', 'a/7']
  const one = massDialog(CURRENT, paths)
  assert.match(one.title, /Current — 7 documents\?/)
  assert.deepEqual(one.paths, paths.slice(0, 5))
  assert.ok(one.body.some((l) => /verified/.test(l)))
  assert.ok(one.body.some((l) => /2 more after these/.test(l)))
  const stale = massDialog(STALE, ['a/1'])
  assert.match(stale.title, /Stale — 1 document\?/)
  assert.ok(stale.body.some((l) => /deprecated/.test(l) && /no replacement/.test(l)))
  assert.equal(stale.confirm, 'Retire them')
})

test('the one request of a verdict: the kind before the path, superseded_by always present, the version as the screen opened it', () => {
  const verify = requestOf(CURRENT, 'notes', 'howto/run book', { keyOf, version: 7 })
  assert.deepEqual(verify, { method: 'POST', url: '/api/admin/bundles/notes/verify/howto/run%20book', body: { expected_version: 7 } })
  assert.deepEqual(requestOf(CURRENT, 'notes', 'a', { version: 0 }).body, {}, 'a version of 0 is no check, never sent')
  assert.deepEqual(requestOf(CURRENT, 'notes', 'a', {}).body, {})
  const stale = requestOf(STALE, 'notes', 'howto/run', { keyOf, version: 3, replacement: ' howto/walk ' })
  assert.equal(stale.method, 'DELETE')
  assert.equal(stale.url, '/api/admin/bundles/notes/concepts/howto/run?superseded_by=howto%2Fwalk&expected_version=3')
  const none = requestOf(STALE, 'notes', 'howto/run', { keyOf, replacement: '' })
  assert.match(none.url, /\?superseded_by=$/, 'empty, and never absent: absent, the route puts the document in the trash')
  assert.doesNotMatch(none.url, /expected_version/)
  const merge = requestOf(DUPLICATE, 'notes', 'howto/run', { keyOf, version: 3, merge: true, keep: 'howto/rest', keepVersion: 9 })
  assert.deepEqual(merge, { method: 'POST', url: '/api/admin/bundles/notes/merge/howto/run', body: { keep: 'howto/rest', expected_version: 9 } }, 'the merge’s version is the kept path’s')
  const supersede = requestOf(DUPLICATE, 'notes', 'howto/run', { keyOf, version: 3, keep: 'howto/rest' })
  assert.equal(supersede.url, '/api/admin/bundles/notes/concepts/howto/run?superseded_by=howto%2Frest&expected_version=3')
  assert.equal(requestOf('nope', 'notes', 'a'), null)
  assert.equal(clean('  a/b  '), 'a/b')
})

test('a Task is never among the checked, and the checked follow the catalogue’s order', () => {
  assert.equal(mayCheck({ type: 'How-to' }), true)
  assert.equal(mayCheck({ type: 'Task' }), false)
  assert.equal(mayCheck(null), false)
  let checked = toggleChecked(new Set(), 'a/1')
  assert.deepEqual([...checked], ['a/1'])
  checked = toggleChecked(checked, 'a/2')
  assert.deepEqual([...checked], ['a/1', 'a/2'])
  assert.deepEqual([...toggleChecked(checked, 'a/1')], ['a/2'])
  const rows = [{ path: 'a/2', type: 'How-to' }, { path: 'a/1', type: 'Task' }, { path: 'a/3', type: 'Note' }]
  assert.deepEqual([...standing(new Set(['a/2', 'a/1', 'gone']), rows)], ['a/2'])
  assert.deepEqual(checkedIn(new Set(['a/3', 'a/2']), rows), ['a/2', 'a/3'])
})

test('the fold: written, already and failed; a failure stops the run and the rest is offered; 404 and 409 are skipped and named', async () => {
  assert.equal(outcomeOf(200), WRITTEN)
  assert.equal(outcomeOf(204), WRITTEN)
  assert.equal(outcomeOf(404), ALREADY)
  assert.equal(outcomeOf(409), ALREADY)
  assert.equal(outcomeOf(403), 'failed')
  assert.equal(outcomeOf(0), 'failed')
  assert.equal(outcomeOf(500), 'failed')
  const asked = []
  const answers = await runMass(['a/1', 'a/2', 'a/3', 'a/4'], async (p) => {
    asked.push(p)
    return p === 'a/2' ? { outcome: ALREADY } : p === 'a/3' ? { outcome: 'failed', reason: 'a/3: refused' } : { outcome: WRITTEN }
  })
  assert.deepEqual(asked, ['a/1', 'a/2', 'a/3'], 'in the catalogue’s order, and stopped at the failure')
  assert.deepEqual(tally(answers), { written: 1, already: 1, failed: 1 })
  assert.equal(barWords(answers), '1 written · 1 already · 1 failed')
  assert.equal(firstFailure(answers).reason, 'a/3: refused')
  assert.deepEqual(skipped(answers).map((a) => a.path), ['a/2'])
  assert.deepEqual(restOf(['a/1', 'a/2', 'a/3', 'a/4'], answers), ['a/4'])
  const steps = []
  await runMass(['a/1'], async () => ({ outcome: WRITTEN }), (soFar) => steps.push(soFar.length))
  assert.deepEqual(steps, [1], 'the bar is told after each answer')
  assert.equal(reasonOf({ status: 403, detail: 'no' }, 'a/1'), 'a/1: capsa answered 403 — no')
  assert.equal(reasonOf({ status: 0 }, 'a/1'), 'a/1: capsa answered 0 — HTTP 0.')
})

test('the open document’s standing and the line over the next one', () => {
  assert.match(stateWords({ stale: true }), /^Stale/)
  assert.match(stateWords({ status: 'deprecated', superseded_by: 'x/y' }), /superseded by x\/y/)
  assert.equal(stateWords({ status: 'stable' }), 'Current.')
  assert.equal(lineOf(CURRENT, { version: 8 }), 'Confirmed current — version 8.')
  assert.equal(lineOf(STALE, {}, { replacement: 'x/y' }), 'Retired — superseded by x/y.')
  assert.equal(lineOf(STALE, {}, {}), 'Retired — deprecated, no replacement named.')
  assert.equal(lineOf(DUPLICATE, { sections: 3, relinked: 1 }, { keep: 'x/y' }), 'Merged into x/y — 3 sections taken, 1 document relinked.')
  assert.equal(lineOf(DUPLICATE, { version: 2 }, { keep: 'x/y' }), 'Retired — superseded by x/y.')
})

test('the kept one’s start: the shared_title candidates of the same title, else the others', () => {
  const candidates = [{ path: 'a/1', title: 'Run  the base' }, { path: 'a/2', title: 'Other' }, { path: 'b/1', title: 'run the base' }]
  assert.deepEqual(twinsOf(candidates, 'a/1', 'Run the Base'), ['b/1'])
  assert.deepEqual(twinsOf(candidates, 'a/1', 'Nothing alike'), ['a/2', 'b/1'])
  assert.deepEqual(twinsOf(null, 'a/1', 'x'), [])
})
