// The locator's tests — pure functions, run by `npm test` (node --test, no
// dependency): the writings of a query, a concept's score, the order of the
// hits and the marking of the matched part. Every row below is fictional.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { bare, fit, findRows, foldLookAlikes, locateConcepts, queryVariants, relayout, rowsOf, scoreConcept, scoreTexts, splitMatch } from '../src/locator.js'

const concept = (bundle, path, title, description = '', extra = {}) => ({
  bundle,
  path,
  title,
  description,
  status: 'stable',
  type: 'Concept',
  current: true,
  updated_at: '2026-12-01T10:00:00Z',
  ...extra,
})

const printRun = concept('guide', 'guide/run', 'The print run', 'How a print run is closed.')
const print = concept('guide', 'guide/print', 'Print', '', { updated_at: '2026-12-02T10:00:00Z' })
const printOld = concept('guide', 'guide/print-run', 'Print run (old)', '', { status: 'deprecated', current: false, updated_at: '2026-11-01T10:00:00Z' })
const latin = concept('ops', 'ops/t19', 'T19')
const cyrillic = concept('ops', 'ops/т19', 'Т19')
const task = concept('ops', 'tasks/backend_кут', 'Кэш backend', '', { type: 'Task', status: 'in_progress', current: false, updated_at: '2026-12-05T10:00:00Z' })
const all = [printRun, print, printOld, latin, cyrillic, task]

const paths = (hits) => hits.map((h) => h.item.path)

test('bare drops markdown\'s extension, at the end alone', () => {
  assert.equal(bare('guide/run.md'), 'guide/run')
  assert.equal(bare('guide/run'), 'guide/run')
  assert.equal(bare('readme.MD'), 'readme')
  assert.equal(bare('run.md/guide'), 'run.md/guide')
  assert.equal(bare(null), '')
})

test('the look-alikes fold a path typed on the wrong writing, and a Russian word is left alone', () => {
  assert.equal(foldLookAlikes('т19'), 't19')
  assert.equal(foldLookAlikes('хук-2'), 'xyk-2')
  assert.equal(foldLookAlikes('backend_кут'), 'backend_kyt')
  assert.equal(foldLookAlikes('ук/4'), 'yk/4')
  // No digit, dash, underscore or slash: a word, not an identifier.
  assert.equal(foldLookAlikes('память'), null)
  // A letter with no twin: not every Cyrillic letter has one.
  assert.equal(foldLookAlikes('олег-7'), null)
  // No digit, dash, underscore or slash in a Latin query either.
  assert.equal(foldLookAlikes('run'), null)
  assert.equal(foldLookAlikes('t19'), 't19')
  assert.equal(foldLookAlikes(''), null)
})

test('the layout reads a query typed on the other keyboard, each way', () => {
  assert.equal(relayout('кгт'), 'run')
  assert.equal(relayout('ljv'), 'дом')
  assert.equal(relayout('RUN'), 'кгт')
  assert.equal(relayout('т19'), 'n19')
  assert.equal(relayout('ру-1/а'), 'he-1/f')
  assert.equal(relayout('хук'), '[er')
  // Both writings at once, or no letter.
  assert.equal(relayout('t19к'), null)
  assert.equal(relayout('19-2'), null)
  assert.equal(relayout(''), null)
})

test('a query is as typed, then its look-alikes, then its layout — each once, in lower case', () => {
  assert.deepEqual(queryVariants(''), [])
  assert.deepEqual(queryVariants('  Печать '), ['печать', 'gtxfnm'])
  assert.deepEqual(queryVariants('Т19'), ['т19', 't19', 'n19'])
  assert.deepEqual(queryVariants('RUN'), ['run', 'кгт'])
  assert.deepEqual(queryVariants('Олег-7'), ['олег-7', 'jktu-7'])
})

test('a concept\'s score against a variant', () => {
  const cases = [
    ['guide/run', 0],
    ['guide/run.md', 0],
    ['run', 1],
    ['run.md', 1],
    ['uide', 2],
    ['print', 3],
    ['print closed', 4],
    ['nothing', null],
    ['', null],
  ]
  for (const [query, want] of cases) assert.equal(scoreConcept(printRun, query), want, query)
  // A task is scored like any concept: the palette's chips hide nothing.
  assert.equal(scoreConcept(task, 'кут'), 2)
  assert.equal(scoreConcept(task, 't19'), null)
})

test('a row\'s score over the texts it is found by', () => {
  const texts = ['The feed', 'Activity', 'Who changed what, when; is the memory alive.']
  const cases = [
    ['the feed', 0],
    ['feed', 2],
    ['the f', 1],
    ['changed', 2],
    ['feed alive', 3],
    ['quiet', null],
  ]
  for (const [query, want] of cases) assert.equal(scoreTexts(texts, query), want, query)
})

test('the concepts come by score, a current one before one that is not, then the newest', () => {
  assert.deepEqual(paths(locateConcepts(all, ['print'])), ['guide/print', 'guide/print-run', 'guide/run'])
  // The newest first on a tie.
  assert.deepEqual(paths(locateConcepts([printOld, print], ['print'])), ['guide/print', 'guide/print-run'])
  assert.deepEqual(locateConcepts(all, ['nothing']), [])
})

test('a concept found as typed comes before one another writing finds, and is listed once', () => {
  assert.deepEqual(paths(locateConcepts(all, queryVariants('т19'))), ['ops/т19', 'ops/t19'])
  // The look-alikes alone find the Latin path.
  // The look-alikes alone find the Latin path, under the first writing.
  const alone = locateConcepts([printRun, latin], queryVariants('Т19'))
  assert.deepEqual(paths(alone), ['ops/t19'])
  assert.equal(alone[0].tier, 1)
  assert.deepEqual(paths(locateConcepts(all, queryVariants('кут'))), ['tasks/backend_кут'])
  const latinPath = concept('ops', 'ops/backend_kyt', 'Backend')
  const folded = locateConcepts([...all, latinPath], queryVariants('backend_кут'))
  assert.deepEqual(paths(folded), ['tasks/backend_кут', 'ops/backend_kyt'])
  assert.deepEqual(folded.map((h) => h.tier), [0, 1])
  const once = locateConcepts([concept('a', 'both', 'T19 и т19')], queryVariants('т19'))
  assert.equal(once.length, 1)
  assert.equal(once[0].tier, 0)
  assert.equal(once[0].score, 3)
})

test('a concept found by the layout alone comes under the as-typed ones', () => {
  // Nothing is found as typed; «run» finds three — by score, in the order of the list on a tie.
  const hits = locateConcepts([...all, concept('ops', 'ops/run', 'Run')], queryVariants('кгт'))
  assert.deepEqual(paths(hits), ['guide/run', 'ops/run', 'guide/print-run'])
  assert.deepEqual(hits.map((h) => h.tier), [1, 1, 1])
  assert.deepEqual(splitMatch('ops/run', hits[0].needles), ['ops/', 'run', ''])
  const both = locateConcepts([...all, concept('ops', 'ops/run', 'Run')], queryVariants('т19'))
  assert.deepEqual(both.map((h) => h.tier), [0, 1])
})

test('a hit carries the needles its row marks with', () => {
  const [words] = locateConcepts(all, ['print closed'])
  assert.equal(words.score, 4)
  assert.deepEqual(words.needles, ['print', 'closed'])
  const [path] = locateConcepts(all, ['uide'])
  assert.deepEqual(path.needles, ['uide'])
})

test('the screens and the bundles are found by their texts, in the order of the list on a tie', () => {
  const screens = [
    { path: '/', label: 'Today', section: 'Today', task: 'What happened since I was here.' },
    { path: '/map', label: 'Map', section: 'Memory' },
    { path: '/logs', label: 'The feed', section: 'Activity', task: 'Who changed what, when; is the memory alive.' },
  ]
  const textsOf = (s) => [s.label, s.section, s.task]
  assert.deepEqual(findRows(screens, textsOf, ['map']).map((h) => h.item.path), ['/map'])
  // The task contains «memory alive» whole; its words are spread when it does not.
  assert.deepEqual(findRows(screens, textsOf, ['memory alive']).map((h) => [h.item.path, h.score, h.needles]), [['/logs', 2, ['memory alive']]])
  const spread = findRows(screens, textsOf, ['feed alive'])
  assert.deepEqual(spread.map((h) => [h.item.path, h.score, h.needles]), [['/logs', 3, ['feed', 'alive']]])
  assert.deepEqual(findRows(screens, textsOf, ['memory']).map((h) => [h.item.path, h.score]), [['/map', 0], ['/logs', 2]])

  const bundles = [
    { slug: 'guide', title: 'The guide', description: 'How capsa is run.' },
    { slug: 'ops', title: 'Operations', description: 'The guide of operations.' },
  ]
  const by = (b) => [b.slug, b.title, b.description]
  assert.deepEqual(findRows(bundles, by, ['guide']).map((h) => h.item.slug), ['guide', 'ops'])
})

test('a page holds each group\'s most and twelve rows in all', () => {
  const many = (n, name) => Array.from({ length: n }, (_, i) => ({ path: `${name}/${i}` }))
  const page = fit(many(9, 'screen'), many(5, 'bundle'), many(20, 'concept'))
  assert.deepEqual([page.screens.length, page.bundles.length, page.concepts.length], [5, 3, 4])
  const few = fit([], many(1, 'bundle'), many(20, 'concept'))
  assert.deepEqual([few.screens.length, few.bundles.length, few.concepts.length], [0, 1, 8])
  assert.deepEqual(rowsOf(few).map((r) => r.path), ['bundle/0', ...many(8, 'concept').map((r) => r.path)])
})

test('the matched part is cut around the first needle a text contains, as typed first', () => {
  assert.deepEqual(splitMatch('The print run', ['print']), ['The ', 'print', ' run'])
  assert.deepEqual(splitMatch('ops/t19', ['т19', 't19']), ['ops/', 't19', ''])
  assert.deepEqual(splitMatch('guide/run', ['run.md']), ['guide/', 'run', ''])
  assert.equal(splitMatch('guide/run', ['print']), null)
  assert.equal(splitMatch('guide/run', []), null)
})
