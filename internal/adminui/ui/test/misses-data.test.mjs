// What the agents asked and did not find, apart from its drawing — run by
// `npm test` (node --test, no dependency). The words below are invented.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { askOf, handOff, joined, legsOf, missUrl, takeAsk } from '../src/misses-data.js'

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
