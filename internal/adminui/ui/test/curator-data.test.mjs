// The curator's mode of Browse: the verdicts' dialog texts, the one request a verdict makes, and
// the mass run's fold over the answers — the rule as the page pins it. Every path below is invented.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  ALREADY, barWords, checkedIn, clean, CURRENT, dialogOf, DUPLICATE, firstFailure, lineOf, massDialog, MASS, massItems, massOf, mayCheck,
  nextOf, outcomeOf, putMass, reasonOf, requestOf, restItems, restOf, runMass, skipped, snapshotted, standing, STALE, stateWords, tally,
  toggleChecked, twinsOf, VERDICTS, watchMass, WRITTEN,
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

test('the one request of a verdict: the kind before the path, superseded_by always present, and no write unchecked — the version as the screen read it, or no request', () => {
  const verify = requestOf(CURRENT, 'notes', 'howto/run book', { keyOf, version: 7 })
  assert.deepEqual(verify, { method: 'POST', url: '/api/admin/bundles/notes/verify/howto/run%20book', body: { expected_version: 7 } })
  for (const none of [{ version: 0 }, {}, { version: undefined }]) assert.equal(requestOf(CURRENT, 'notes', 'a', none), null, 'no version read: no request, never an unchecked write')
  const stale = requestOf(STALE, 'notes', 'howto/run', { keyOf, version: 3, replacement: ' howto/walk ' })
  assert.equal(stale.method, 'DELETE')
  assert.equal(stale.url, '/api/admin/bundles/notes/concepts/howto/run?superseded_by=howto%2Fwalk&expected_version=3')
  const none = requestOf(STALE, 'notes', 'howto/run', { keyOf, replacement: '', version: 3 })
  assert.match(none.url, /\?superseded_by=&expected_version=3$/, 'empty, and never absent: absent, the route puts the document in the trash')
  assert.equal(requestOf(STALE, 'notes', 'howto/run', { keyOf, replacement: '' }), null)
  const merge = requestOf(DUPLICATE, 'notes', 'howto/run', { keyOf, version: 3, merge: true, keep: 'howto/rest', keepVersion: 9 })
  assert.deepEqual(merge, { method: 'POST', url: '/api/admin/bundles/notes/merge/howto/run', body: { keep: 'howto/rest', expected_version: 9 } }, 'the merge’s version is the kept path’s')
  assert.equal(requestOf(DUPLICATE, 'notes', 'howto/run', { keyOf, version: 3, merge: true, keep: 'howto/gone' }), null, 'a kept path the catalogue did not read: no merge')
  const supersede = requestOf(DUPLICATE, 'notes', 'howto/run', { keyOf, version: 3, keep: 'howto/rest' })
  assert.equal(supersede.url, '/api/admin/bundles/notes/concepts/howto/run?superseded_by=howto%2Frest&expected_version=3')
  assert.equal(requestOf('nope', 'notes', 'a'), null)
  assert.equal(clean('  a/b  '), 'a/b')
})

test('a mass writes under the versions its confirmation read: the snapshot stands through a reload, and a row with no version is named as changed, never asked', () => {
  const rows = [{ path: 'a/1', version: 4 }, { path: 'a/2', version: 9 }, { path: 'a/3' }]
  const shot = snapshotted(['a/1', 'a/2', 'a/3'], rows)
  assert.deepEqual(shot, [{ path: 'a/1', version: 4 }, { path: 'a/2', version: 9 }, { path: 'a/3', version: undefined }])
  // The catalogue reloads under the dialog — empty for a moment, changed after it — and the items are the same.
  const { asked, changed } = massItems(shot)
  assert.deepEqual(asked, [{ path: 'a/1', version: 4 }, { path: 'a/2', version: 9 }])
  assert.deepEqual(changed, [{ path: 'a/3', outcome: ALREADY, reason: null, answer: null }], 'no version: changed since, among the answers from the start')
  for (const i of asked) assert.equal(requestOf(CURRENT, 'notes', i.path, { version: i.version }).body.expected_version, i.version, 'every request carries its version')
  assert.equal(requestOf(CURRENT, 'notes', 'a/3', { version: changed[0] && undefined }), null)
  assert.deepEqual(massItems(snapshotted(['a/1'], [])), { asked: [], changed: [{ path: 'a/1', outcome: ALREADY, reason: null, answer: null }] }, 'a row the reload lost is never written')
  assert.deepEqual(snapshotted(['a/1'], [{ path: 'a/1', version: 2 }]), [{ path: 'a/1', version: 2 }])
})

test('the next document is the row after the path among the rows as the screen holds them: null at the end, and where the path is not among them', () => {
  const rows = [{ path: 'b/2', version: 1 }, { path: 'a/1', version: 2 }, { path: 'a/3', version: 3 }]
  assert.equal(nextOf(rows, 'b/2').path, 'a/1')
  assert.equal(nextOf(rows, 'a/1').path, 'a/3')
  assert.equal(nextOf(rows, 'a/3'), null, 'the last one: no next')
  assert.equal(nextOf(rows, 'gone/1'), null)
  assert.equal(nextOf(null, 'a/1'), null)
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
  // A run whose screen left under it — Back to another section, or out of the mode — stops where the request in
  // flight ended: no next one goes, and the answers stand, so the rest is what «Continue with the rest» takes.
  const leftAsked = []
  const leftAnswers = await runMass(['a/1', 'a/2', 'a/3'], async (p) => {
    leftAsked.push(p)
    return { outcome: WRITTEN }
  }, () => {}, () => leftAsked.length >= 2)
  assert.deepEqual(leftAsked, ['a/1', 'a/2'], 'the request in flight ended; no next one went')
  assert.deepEqual(leftAnswers.map((a) => a.path), ['a/1', 'a/2'], 'the answers before it stay')
  assert.deepEqual(restOf(['a/1', 'a/2', 'a/3'], leftAnswers), ['a/3'], 'the rest is carried')
  assert.equal(firstFailure(leftAnswers), null, 'a stop is not a failure')
  // What «Continue with the rest» takes: the mass's items whose path no answer names — the failed one is answered,
  // so it is not asked again; nothing where the run stands whole or no mass stands.
  const items = ['a/1', 'a/2', 'a/3', 'a/4'].map((path, i) => ({ path, version: i + 1 }))
  assert.deepEqual(restItems({ queue: ['a/1', 'a/2', 'a/3', 'a/4'], items, answers }), [{ path: 'a/4', version: 4 }])
  assert.deepEqual(restItems({ queue: ['a/1'], items, answers: [{ path: 'a/1', outcome: WRITTEN }] }), [])
  assert.deepEqual(restItems(null), [])
  // Back and Forward inside one request: the screen that comes back while the request is in flight reads the record
  // running and is told of every write after it — the answer of the request in flight and the end that the run begun
  // under the screen that left writes — so its bar carries the figures and the rest; a screen that left is told no more.
  let letGo
  const inFlight = new Promise((release) => {
    letGo = release
  })
  putMass('notes', { verdict: CURRENT, queue: ['a/1', 'a/2'], items, answers: [], running: true })
  const told = []
  const screen = () => {
    const mine = []
    told.push(mine)
    return [mine, watchMass((slug, record) => mine.push(record ? record.running : null))]
  }
  const [stayed, leftBehind] = screen()
  const gone = runMass(['a/1', 'a/2'], () => inFlight, (soFar) => putMass('notes', { answers: soFar, running: true }), () => true)
  const [returned, comeBack] = screen()
  letGo({ outcome: WRITTEN })
  const stopped = await gone
  putMass('notes', { verdict: CURRENT, queue: ['a/1', 'a/2'], items, answers: stopped, running: false })
  assert.deepEqual(stopped.map((a) => a.path), ['a/1'], 'the run stopped after the request in flight')
  assert.deepEqual(stayed, [true, false], 'the screen that stayed is told the answer and the end')
  assert.deepEqual(returned, [true, false], 'and the screen that came back inside the request, the same')
  assert.deepEqual(restItems(massOf('notes')), [{ path: 'a/2', version: 2 }], 'the record carries the rest for the bar that came back')
  comeBack()
  putMass('notes', null)
  assert.deepEqual(returned, [true, false], 'a screen that left is told no more')
  assert.deepEqual(stayed, [true, false, null], 'the one that stays is told the drop')
  assert.equal(massOf('notes'), null, 'and the record is dropped')
  leftBehind()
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

test('the kept one’s start: the candidates are joined to the catalogue’s titles by path, the same title first, else the others', () => {
  const candidates = [{ path: 'a/1', title: 'Run  the base' }, { path: 'a/2', title: 'Other' }, { path: 'b/1', title: 'run the base' }]
  assert.deepEqual(twinsOf(candidates, 'a/1', 'Run the Base'), ['b/1'])
  assert.deepEqual(twinsOf(candidates, 'a/1', 'Nothing alike'), ['a/2', 'b/1'])
  assert.deepEqual(twinsOf(null, 'a/1', 'x'), [])
  // The review's candidates carry no title (internal/service/review.go): the catalogue's stand for them.
  const bare = [{ path: 'a/2' }, { path: 'b/1' }]
  const rows = [{ path: 'b/1', title: 'run the base' }, { path: 'a/1', title: 'Run the Base' }, { path: 'a/2', title: 'Other' }]
  assert.deepEqual(twinsOf(bare, 'a/1', 'Run the Base', rows), ['b/1'], 'the one sharing the title comes first, as it stands in the review’s order second')
  assert.deepEqual(twinsOf(bare, 'a/1', 'Nothing alike', rows), ['a/2', 'b/1'], 'none sharing it: the review’s order')
  assert.deepEqual(twinsOf([{ path: 'x/9' }], 'a/1', 'Run the Base', rows), ['x/9'], 'a path the catalogue does not know stays a candidate')
  assert.deepEqual(twinsOf(bare, 'a/1', 'Run the Base'), ['a/2', 'b/1'], 'no rows: the fallback as before')
})
