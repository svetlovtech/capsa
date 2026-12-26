// What the agents asked and did not find, apart from its drawing — run by
// `npm test` (node --test, no dependency). The words below are invented.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { FILES_SHOWN, MISS_CAVEAT, askOf, attemptLine, canKeep, caseKeep, caseLine, caseUrl, casesUrl, conceptUrl, conceptsUrl, fileLine, filesOf, handOff, headingsOf, joined, legsOf, missUrl, onAsk, previewOf, sentence, takeAsk } from '../src/misses-data.js'

const source = (file) => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')

const row = (query, bundle) => ({ query, bundle, tool: 'memory_search', mode: 'fts', times: 1, results: 0 })
const counts = { days: 7, from: '2026-01-01T00:00:00Z', until: '2026-01-08T00:00:00Z', searches: 40, empty: 12, weak: 3, words: 15 }
const page = (rows, next_cursor) => ({ ...counts, rows, next_cursor })

test('the pages read so far are one list: the counts of the first page, the rows of every page and the continuation of the last', () => {
  assert.equal(joined([]), null, 'nothing read yet')
  const first = page([row('deploys', 'guide')], 'page-two')
  const second = page([row('rollback', 'paper'), row('tokens', '')], 'page-three')
  const third = page([row('secrets', 'guide')], '')
  assert.deepEqual(joined([first]), first)

  const two = joined([first, second])
  assert.equal(two.next_cursor, 'page-three', 'the second page’s continuation, never the first’s: page three is asked for, not page two again')
  const all = joined([first, second, third])
  assert.deepEqual(all.rows.map((r) => r.query), ['deploys', 'rollback', 'tokens', 'secrets'], 'the third page is reached, in its order, and no row twice')
  assert.equal(new Set(all.rows).size, 4)
  assert.equal(all.next_cursor, '', 'More is gone at the end: the last page carries no continuation')
  assert.deepEqual([all.days, all.from, all.until, all.searches, all.empty, all.weak, all.words], [7, counts.from, counts.until, 40, 12, 3, 15], 'the counts and the window are the first page’s')
  // A terminal page read after a first one ends the list: the first page's continuation does not bring More back.
  assert.equal(joined([first, third]).next_cursor, '')
})

test('a row asks the playground with its own base, never the picker’s', () => {
  const ask = { text: 'roll back', legs: ['word'], bundle: 'guide' }
  assert.deepEqual(askOf({ query: 'roll back', mode: 'fts', bundle: 'guide' }), ask)
  assert.deepEqual(askOf({ query: 'deploys', mode: 'fts+rerank', bundle: 'paper' }), { text: 'deploys', legs: ['word'], bundle: 'paper' })
  assert.deepEqual(askOf({ query: 'deploys', mode: 'hybrid', bundle: 'paper' }), { text: 'deploys', legs: ['vector', 'word'], bundle: 'paper' }, 'both legs for the hybrid')
  // A search of every base, and one of a base that is deleted, asks every base.
  assert.deepEqual(askOf({ query: 'deploys', mode: 'vector' }), { text: 'deploys', legs: ['vector'], bundle: '' })
  assert.deepEqual(askOf({ query: 'deploys', mode: 'fts', bundle_gone: true }), { text: 'deploys', legs: ['word'], bundle: '' })
  // Today's card hands the same ask to Search, once.
  handOff({ query: 'roll back', mode: 'fts', bundle: 'guide' })
  assert.deepEqual(takeAsk(), ask)
  assert.equal(takeAsk(), null, 'taken once')
  // A screen that stands mounted already takes the ask as it arrives, and nothing then waits for a later mount.
  const arrived = []
  const end = onAsk((handed) => arrived.push(handed))
  handOff({ query: 'roll back', mode: 'fts', bundle: 'guide' })
  assert.deepEqual(arrived, [ask])
  assert.equal(takeAsk(), null, 'nothing waits for a mount')
  end()
  handOff({ query: 'roll back', mode: 'fts', bundle: 'guide' })
  assert.equal(arrived.length, 1, 'the listening ended')
  assert.deepEqual(takeAsk(), ask, 'and the ask waits again')
  assert.deepEqual(legsOf(''), ['vector', 'word'])
  assert.equal(missUrl(30, 20, 'c-2'), '/api/admin/queries/misses?days=30&limit=20&cursor=c-2')
})

test('a row of the list is searched in the base it carries: the screen passes it to the request, not the picker’s state', () => {
  const screen = source('search.jsx')
  const at = screen.indexOf('function askRow(row)')
  assert.ok(at > 0, 'the screen has the row’s ask')
  const askRow = screen.slice(at, screen.indexOf('\n  }', at))
  assert.match(askRow, /const \{ text, legs: chosen, bundle: base \} = askOf\(row\)/)
  assert.match(askRow, /setBundle\(base\)/, 'the picker shows the row’s base')
  assert.match(askRow, /run\(text, chosen, rerank, base\)/, 'the row’s own base is what is searched')
  // `run` reads the base it is given; the picker's is the default for a search of the user's own alone.
  assert.match(screen, /async function run\(query, chosen = legs, withRerank = rerank, base = bundle\)/)
  const run = screen.slice(screen.indexOf('async function run('), screen.indexOf('function submit('))
  assert.match(run, /if \(base\) params\.set\('bundle', base\)/)
  assert.doesNotMatch(run, /params\.set\('bundle', bundle\)/)
})

test('the counts by attempt are one line: every search of the window, how many found nothing and how many weakly with their shares, and the recoveries', () => {
  const none = { searches: 0, empty: 0, weak: 0, empty_rate: 0, weak_rate: 0, recovered: 0 }
  assert.deepEqual(attemptLine(undefined, 7), [], 'an answer without the counts has no line')
  assert.deepEqual(attemptLine(none, 7), [], 'an empty window has no line')
  assert.equal(
    sentence(attemptLine({ searches: 1, empty: 0, weak: 1, empty_rate: 0, weak_rate: 1, recovered: 0 }, 7)),
    '1 search in the last 7 days · 0 found nothing (0.0 %) · 1 answered weakly (100.0 %) · 0 answered again with hits after an empty ask',
    'one search: singular, and a zero is a figure of the line',
  )
  const many = { searches: 12, empty: 2, weak: 1, empty_rate: 0.167, weak_rate: 0.083, recovered: 2 }
  assert.equal(
    sentence(attemptLine(many, 30)),
    '12 searches in the last 30 days · 2 found nothing (16.7 %) · 1 answered weakly (8.3 %) · 2 answered again with hits after an empty ask',
    'twelve: plural, the shares of the searches, the window named',
  )
  assert.deepEqual(attemptLine(many, 30).map((part) => part.figure), ['12', '2', '1', '2'], 'each figure is apart from its words: a number drawn, and the words as text')
  assert.equal(sentence(attemptLine({ ...none, searches: 40 }, 7)), '40 searches in the last 7 days · 0 found nothing (0.0 %) · 0 answered weakly (0.0 %) · 0 answered again with hits after an empty ask')
})

test('the screen draws the counts by attempt over the list: the figures as numbers, the words as text, and the caveat under a recovery', () => {
  const screen = source('misses.jsx')
  assert.match(screen, /<span className="num">\{part\.figure\}<\/span>\s*\{part\.words\}/, 'a figure is a number and the words after it are text')
  assert.match(screen, /attempts\.recovered > 0 && <p className="miss-caveat">\{MISS_CAVEAT\}<\/p>/, 'the caveat is a text node, under the counts that hold a recovery')
  assert.equal(MISS_CAVEAT, 'A later result can reflect changed filters and does not prove relevance.')
  assert.doesNotMatch(screen, /dangerouslySetInnerHTML|style=/, 'no markup of the API, no inline style')
})

test('a case is kept from a logged miss by its entry, its file and its section — the question is never sent', () => {
  const row = { query: 'roll back', bundle: 'guide', tool: 'memory_search', mode: 'fts' }
  assert.deepEqual(caseKeep(42, 'runbook/rollback', ''), { entry: 42, path: 'runbook/rollback' }, 'no section: the key is left out')
  assert.deepEqual(caseKeep(42, 'runbook/rollback', 'Rolling back'), { entry: 42, path: 'runbook/rollback', section: 'Rolling back' })
  assert.equal(casesUrl('guide'), '/api/admin/eval/cases?bundle=guide')
  assert.equal(casesUrl('a b'), '/api/admin/eval/cases?bundle=a%20b')
  // The way is offered by a search of one base that stands, to the admin scope alone.
  assert.equal(canKeep(row, true), true)
  assert.equal(canKeep(row, false), false, 'no admin scope: not offered')
  assert.equal(canKeep({ ...row, bundle: '' }, true), false, 'a search of every base keeps no case')
  assert.equal(canKeep({ ...row, bundle_gone: true }, true), false)
  // The preview is exactly what will be kept, as label and text.
  assert.deepEqual(previewOf(row, 'runbook/rollback', ''), [
    { label: 'Question', value: 'roll back' },
    { label: 'Bundle', value: 'guide' },
    { label: 'Tool', value: 'memory_search' },
    { label: 'Mode', value: 'fts' },
    { label: 'File', value: 'runbook/rollback' },
  ])
  assert.deepEqual(previewOf(row, 'runbook/rollback', 'Rolling back').at(-1), { label: 'Section', value: 'Rolling back' })
})

test('a case says how the last run found it, and a regression before anything else', () => {
  assert.equal(caseLine({ result: '', regressed: false }), 'Not run yet')
  assert.equal(caseLine({ result: 'solved', regressed: false }), 'Solved at the last run')
  assert.equal(caseLine({ result: 'not_solved', regressed: false }), 'Not solved at the last run')
  assert.equal(caseLine({ result: 'target_missing', regressed: false }), 'Target missing from the base', 'a target gone is apart from a miss')
  assert.equal(caseLine({ result: 'not_solved', regressed: true }), 'Regressed at the last run')
  assert.equal(caseLine({ result: 'unheard-of', regressed: false }), 'Not run yet', 'a result the screen does not know reads as unrun')
})

test('the keep reads the file and a case by identifiers: no address carries the question, none reads the log', () => {
  // Every path and every word below is invented for the test.
  const data = source('misses-data.js')
  assert.doesNotMatch(data, /logUrl|entryOf|sameInstant|\/api\/admin\/queries\?/, 'a row carries its entry: nothing walks the log for it')
  assert.equal(conceptsUrl('a b'), '/api/admin/bundles/a%20b/concepts')
  assert.equal(conceptUrl('a b', 'run/kettle care'), '/api/admin/bundles/a%20b/concepts/run/kettle%20care')
  assert.equal(caseUrl(7), '/api/admin/eval/cases/7')
})

test('the headings of a file are its ATX headings as the keep accepts a section: a fence’s hashes and the frontmatter left out', () => {
  const file = ['---', 'type: Concept', 'title: Rollback', '---', '', 'Intro', '', '# Care #', '## Descaling', '```', '# not a heading', '```', '###Step', 'Nope', '#### Flush the lines ####'].join('\n')
  assert.deepEqual(headingsOf(file), ['Care', 'Descaling', 'Flush the lines'])
  // The frontmatter runs from its opening delimiter to the closing one: a `#` line inside it is not a heading.
  assert.deepEqual(headingsOf(['---', '# Internal note', 'type: Concept', '---', '# Actual'].join('\n')), ['Actual'], 'the opening delimiter is not the closing one')
  // A fence is closed by its own marker alone, wherever the spaces stand before it.
  assert.deepEqual(headingsOf(['# Before', '```', '~~~', '# Fake', '  ```', '# After'].join('\n')), ['Before', 'After'], 'another marker does not close a fence')
  assert.deepEqual(headingsOf(['  ~~~', '# Fake', '~~~', '# After'].join('\n')), ['After'], 'a fence opened after spaces')
  assert.deepEqual(headingsOf('no heading at all'), [])
  assert.deepEqual(headingsOf(''), [])
  assert.deepEqual(headingsOf(undefined), [])
})

test('the picker lists the base’s concepts by path or title, bounded, and writes a file as its path and title', () => {
  const concepts = [
    { path: 'run/kettle', title: 'The kettle' },
    { path: 'care/descaling', title: 'Descaling' },
    { path: 'run/care', title: '' },
    { path: null },
  ]
  assert.deepEqual(filesOf(concepts, '').map((c) => c.path), ['run/kettle', 'care/descaling', 'run/care'], 'no words: every concept that has a path')
  assert.deepEqual(filesOf(concepts, 'RUN').map((c) => c.path), ['run/kettle', 'run/care'], 'any case, on the path')
  assert.deepEqual(filesOf(concepts, 'THE KETT').map((c) => c.path), ['run/kettle'], 'on the title too, in any case')
  assert.deepEqual(filesOf(concepts, '  '), filesOf(concepts, ''), 'blank words are none')
  assert.deepEqual(filesOf(undefined, 'run'), [])
  assert.equal(filesOf(Array.from({ length: FILES_SHOWN + 5 }, (_, i) => ({ path: `p/${i}` })), '').length, FILES_SHOWN)
  assert.equal(fileLine(concepts[0]), 'run/kettle — The kettle')
  assert.equal(fileLine(concepts[2]), 'run/care')
})

test('the dialog keeps on Save alone, stays locked in flight and sends the entry, the file and the section', () => {
  const dialog = source('eval-cases.jsx')
  assert.match(dialog, /locked=\{busy\}/, 'the dialog stays while the save is in flight')
  assert.match(dialog, /className="btn btn-primary" onClick=\{save\} disabled=\{busy \|\| !ready\}/, 'Save alone sends, and only when a file, the entry and the headings stand')
  assert.match(dialog, /api\s*\.post\('\/api\/admin\/eval\/cases', caseKeep\(row\.entry, path, section\)\)/, 'the body is the keep’s: the row’s own entry, the file, the section')
  assert.match(dialog, /const ready = !!path && row\.entry > 0 && Array\.isArray\(headings\)/, 'Save waits for a file, the row’s entry and the headings')
  assert.doesNotMatch(dialog, /\/api\/admin\/queries|findEntry|LOG_PAGES/, 'the dialog reads no page of the log: the row carries its entry')
  assert.match(dialog, /api\.del\(caseUrl\(c\.id\)\)/, 'the drop is by the id alone')
  // A failed read is asked again in place, and shows what the API answered with its status: the dialog's two
  // reads, the session's bases and a base's cases.
  assert.equal([...dialog.matchAll(/<Failure\s+error=\{(?:files|headings|bases|error)\}\s+onRetry=\{/g)].length, 4, 'every failed read has its retry')
  assert.match(dialog, /const cases = page\?\.base === base \? page\.cases : null/, 'a base’s rows are shown under that base alone')
  assert.match(dialog, /Array\.isArray\(bases\) && bases\.length === 0/, 'no base is said only of a list that answered empty')
  assert.doesNotMatch(dialog, /dangerouslySetInnerHTML|style=/, 'no markup of the API, no inline style')
  // The question is never in an address: every read is one of the named routes.
  const addresses = [...dialog.matchAll(/api\.(?:get|post|del)\(\s*([^,)]+)/g)].map((m) => m[1])
  assert.ok(addresses.length >= 4)
  for (const a of addresses) assert.match(a.trim(), /^(conceptsUrl|conceptUrl|casesUrl|caseUrl)\(|'\/api\/admin\/(bundles|eval\/cases)'/, a)
  const screen = source('misses.jsx')
  assert.match(screen, /canKeep\(row, true\)/, 'the way is offered by a line of one standing base')
  assert.match(screen, /\{admin && <EvalCases/, 'the block stands under the list for the admin scope alone')
  assert.match(screen, /previewOf\(row, path, section\)|eval-cases\.jsx/, 'the preview is the pure part’s')
  assert.doesNotMatch(screen, /row\.query\}\s*<\/a>|href=[^>]*query/, 'the words are never a link')
})
