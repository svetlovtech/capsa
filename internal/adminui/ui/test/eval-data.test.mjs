// The Eval screen's arithmetic, tried by `npm test`: what `eval-data.js` reads of an address, asks of the route,
// shapes of its answer and says of an empty page. Every slug, path, id, login and figure below is invented for
// the test; no question's text is among them, for the route answers none.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  EMPTY_FILTER,
  HELP,
  NO_CASES,
  NO_HISTORY,
  NO_RUN,
  NOT_SOLVED,
  PAGE,
  REGRESSED,
  RESULT_WORDS,
  RESULTS,
  SOLVED,
  TARGET_MISSING,
  UNRUN,
  browseURL,
  countOf,
  evalURL,
  figuresOf,
  filterOf,
  ledeOf,
  mergePage,
  nextOf,
  rowsOf,
  screenURL,
  searchURL,
  wordOf,
} from '../src/eval-data.js'

const every = { result: '' }
const flagged = { result: REGRESSED }

const answer = {
  bundle: 'kb',
  figures: { cases: 5, solved: 1, not_solved: 2, target_missing: 1, unrun: 1, regressed: 1, last_run_at: '2026-12-21T10:00:00Z' },
  cases: [
    { id: 12, tool: 'memory_search', mode: 'hybrid', path: 'deploy/run', section: 'Rollback', kept_by: 'api:agent', kept_at: '2026-12-19T09:00:00Z', result: 'not_solved', result_at: '2026-12-21T10:00:00Z', regressed: true },
    { id: 7, tool: 'memory_search', mode: 'word', path: 'howto/start', kept_by: 'user:ada', kept_at: '2026-12-18T09:00:00Z', result: '', regressed: false },
  ],
  next_cursor: 'abc',
}

test('the address is the filter: one of the five results, or every case', () => {
  assert.equal(PAGE, 100, 'a page of a hundred, as the console’s other pages')
  assert.deepEqual(RESULTS, ['regressed', 'not_solved', 'target_missing', 'unrun', 'solved'], 'in the order of the page’s rows')
  assert.deepEqual(filterOf(''), every, 'no query is every case')
  assert.deepEqual(filterOf('?result=not_solved'), { result: 'not_solved' })
  assert.deepEqual(filterOf('?result=%20unrun%20'), { result: 'unrun' }, 'the edge spaces come off')
  for (const search of ['?result=', '?result=solvedd', '?result=Solved', '?other=1']) {
    assert.deepEqual(filterOf(search), every, `${search} names no result of the five: every case, never one the route refuses`)
  }
  for (const r of RESULTS) {
    const again = screenURL('kb', filterOf(`?result=${r}`))
    assert.equal(again, `/eval/kb?result=${r}`, 'read back, the address is the same filter')
  }
  assert.equal(screenURL('kb', every), '/eval/kb')
  assert.equal(screenURL('kb', flagged), '/eval/kb?result=regressed')
  assert.equal(screenURL('a/b', every), '/eval/a%2Fb', 'the slug is one segment')
})

test('the route is asked under the admin API alone, a page of a hundred, inspected while the switch is on', () => {
  const base = '/api/admin/bundles/kb/eval?'
  assert.equal(evalURL('kb', every), `${base}limit=100`)
  assert.equal(evalURL('kb', flagged), `${base}result=regressed&limit=100`)
  assert.equal(evalURL('kb', every, { cursor: 'abc' }), `${base}limit=100&cursor=abc`)
  assert.equal(evalURL('kb', flagged, { cursor: 'abc' }), `${base}result=regressed&limit=100&cursor=abc`, 'the cursor travels with its filter')
  assert.equal(evalURL('kb', every, { inspect: true }), `${base}limit=100&inspect=true`, 'inspected while the switch is on, as every read of the console')
  assert.equal(evalURL('kb', every, { inspect: false }), `${base}limit=100`, 'and never inspect=false')
  assert.equal(evalURL('kb?', every), '/api/admin/bundles/kb%3F/eval?limit=100', 'the slug is encoded as one segment')
})

test('a row’s ways: the catalogue by its path, the Search page by the base’s slug — an identifier alone in the address', () => {
  assert.equal(browseURL('kb', 'deploy/run'), '/browse/kb/deploy/run')
  assert.equal(browseURL('kb', 'howto/start.md'), '/browse/kb/howto/start.md.md', 'a key ending in .md goes as its file’s address')
  assert.equal(browseURL('kb', 'a b/c'), '/browse/kb/a%20b/c')
  assert.equal(searchURL('kb'), '/search?bundle=kb')
  assert.equal(searchURL('a/b'), '/search?bundle=a%2Fb')
  assert.ok(!searchURL('kb').includes('?result'), 'the Search page takes the base alone, never this screen’s filter')
})

test('the base’s figures, whatever the page’s filter — and a result’s count as long as its page', () => {
  assert.deepEqual(figuresOf(answer), { cases: 5, solved: 1, notSolved: 2, targetMissing: 1, unrun: 1, regressed: 1, lastRunAt: '2026-12-21T10:00:00Z' })
  const f = figuresOf(answer)
  assert.deepEqual(RESULTS.map((r) => countOf(f, r)), [1, 2, 1, 1, 1], 'regressed, not solved, a target gone, unrun, solved')
  assert.equal(countOf(f, ''), 0, 'every case names no figure of its own: the page is the table’s')
  assert.deepEqual(figuresOf({ figures: { cases: 3 } }), { cases: 3, solved: 0, notSolved: 0, targetMissing: 0, unrun: 0, regressed: 0, lastRunAt: null }, 'no run answered: the stamp is absent')
  assert.deepEqual(figuresOf(null), figuresOf({}), 'an answer that is not one throws no figure')
})

test('the rows: identifiers, stamps and the last run’s mark — never a question; a case no run answered stands as unrun', () => {
  const rows = rowsOf(answer)
  assert.equal(rows.length, 2)
  assert.deepEqual(rows[0], {
    key: 12,
    id: 12,
    path: 'deploy/run',
    section: 'Rollback',
    tool: 'memory_search',
    mode: 'hybrid',
    keptBy: 'api:agent',
    keptAt: '2026-12-19T09:00:00Z',
    result: 'not_solved',
    resultAt: '2026-12-21T10:00:00Z',
    regressed: true,
  })
  assert.equal(rows[1].result, UNRUN, 'the empty result is unrun on the page')
  assert.equal(rows[1].section, '')
  assert.equal(rows[1].resultAt, null)
  for (const row of rows) for (const k of Object.keys(row)) assert.ok(!k.toLowerCase().includes('query'), `no ${k} on a row`)
  assert.deepEqual(rowsOf({ cases: [{ id: 3, path: 'a', result: 'later' }] })[0].result, UNRUN, 'a result that is not one of the three a run writes stands as unrun')
  for (const bad of [null, undefined, {}, { cases: 'x' }, { cases: [null, 7, {}, { path: 'a' }] }]) {
    assert.deepEqual(rowsOf(bad), [], 'a thing without an id is no row')
    assert.equal(nextOf(bad), null)
  }
  assert.equal(nextOf(answer), 'abc')
  assert.equal(nextOf({ next_cursor: '' }), null)
  assert.equal(nextOf({ next_cursor: 5 }), null)
})

test('the page that follows is put over the rows shown, once each by its id, in the route’s order', () => {
  const shown = rowsOf(answer)
  const page = rowsOf({ cases: [{ id: 12, path: 'deploy/run', result: 'solved' }, { id: 9, path: 'c', result: 'solved' }] })
  const merged = mergePage(shown, page)
  assert.deepEqual(merged.map((r) => r.key), [12, 7, 9], 'a row shown stays where it stood: a run between two pages moves no row')
  assert.deepEqual(mergePage(null, null), [])
})

test('the words: what a case stands at, what a view is, and what an empty one says', () => {
  assert.equal(wordOf(rowsOf(answer)[0]), 'Regressed at the last run', 'a case that regressed says so before the result it stands at')
  assert.equal(wordOf(rowsOf(answer)[1]), 'Not run yet')
  assert.deepEqual(RESULT_WORDS, {
    solved: 'Solved at the last run',
    not_solved: 'Not solved at the last run',
    target_missing: 'Target missing from the base',
    unrun: 'Not run yet',
    regressed: 'Regressed at the last run',
  })
  for (const r of RESULTS) assert.match(ledeOf({ result: r }), /each by its id\.$/, `${r}: the lede names the order`)
  assert.match(ledeOf(every), /a case that regressed first/)
  assert.match(HELP, /among the first five under its section/)
  assert.match(NO_HISTORY, /capsa eval run --cases <base>/, 'the line names the command that writes the mark')
  assert.equal(NO_CASES, 'No regression case of this base yet')
  assert.equal(NO_RUN, 'No run over the reviewed set yet')
  assert.equal(EMPTY_FILTER, 'No case of this base stands so at the last run')
})
