import test from 'node:test'
import assert from 'node:assert/strict'
import { FIRST_WINDOW, WINDOWS, calls, list, money, noUsage, table, unpriced, usd } from '../src/usage-rows.js'

const sum = (calls, errors, texts, tokens, usd, no_usage = 0) => ({ calls, errors, texts, tokens, no_usage, ...(usd === undefined ? {} : { usd }) })
const row = (day, role, kind, model, host, calls) => ({ day, role, kind, model, host, calls, errors: 0, texts: calls * 10, tokens: calls * 100, no_usage: 0 })
const EMBED = { embeddings: true, reranker: 'stub-reranker' }
const key = (r) => `${r.role}/${r.kind}`

test('a row a role and kind, in the block’s order, each with the model and the host of its rows, once, the newest first', () => {
  const view = {
    days: 30,
    prices: {},
    rows: [
      row('2026-12-09', 'embeddings', 'document', 'stub-embed', '127.0.0.1:11434', 12),
      row('2026-12-09', 'embeddings', 'query', 'stub-embed', '127.0.0.1:11434', 40),
      row('2026-12-08', 'embeddings', 'document', 'stub-embed', '127.0.0.1:11434', 7),
      row('2026-12-01', 'embeddings', 'document', 'old-embed', 'mirror.local:11434', 3),
      row('2026-12-09', 'rerank', 'search', 'stub-reranker', 'rerank.local:8080', 9),
    ],
    totals: [sum(22, 0, 220, 2200), sum(40, 0, 400, 4000), sum(9, 0, 90, 900)],
    today: [sum(12, 0, 120, 1200), sum(40, 0, 400, 4000), sum(9, 0, 90, 900)],
  }
  // The route answers a sum with its role and kind: the fixture's sums carry them.
  view.totals[0] = { role: 'embeddings', kind: 'document', ...view.totals[0] }
  view.totals[1] = { role: 'embeddings', kind: 'query', ...view.totals[1] }
  view.totals[2] = { role: 'rerank', kind: 'search', ...view.totals[2] }
  view.today = view.totals.map((s) => (s.kind === 'document' ? { ...s, calls: 12, texts: 120, tokens: 1200 } : s))

  const rows = table(view, EMBED)
  assert.deepEqual(
    rows.map(key),
    ['embeddings/document', 'embeddings/query', 'rerank/search'],
  )
  assert.deepEqual(rows[0].lines, ['stub-embed · 127.0.0.1:11434', 'old-embed · mirror.local:11434'])
  assert.deepEqual(rows[0].name, 'Embeddings — stored chunks')
  assert.equal(rows[0].today.calls, 12)
  assert.equal(rows[0].period.calls, 22)
  assert.equal(rows[2].lines[0], 'stub-reranker · rerank.local:8080')
})

test('a configured provider with no call in the period is a row at zero; a role nothing says is configured is no row', () => {
  const view = { days: 7, prices: {}, rows: [row('2026-12-09', 'embeddings', 'query', 'stub-embed', '127.0.0.1:11434', 4)], totals: [], today: [] }
  view.totals = [{ role: 'embeddings', kind: 'query', ...sum(4, 0, 40, 400) }]
  view.today = view.totals

  const rows = table(view, EMBED)
  assert.deepEqual(
    rows.map((r) => [key(r), r.lines.length, r.period.calls, r.today.tokens]),
    [
      ['embeddings/document', 0, 0, 0],
      ['embeddings/query', 1, 4, 400],
      ['rerank/search', 0, 0, 0],
    ],
  )
  // No reranker: its row is gone, and the embeddings stay.
  assert.deepEqual(
    table(view, { embeddings: true }).map(key),
    ['embeddings/document', 'embeddings/query'],
  )
  // A provider no longer configured, but asked in the period: its rows stand.
  assert.deepEqual(
    table(view, {}).map(key),
    ['embeddings/query'],
  )
})

test('no provider configured and no row in the period: the table is empty', () => {
  assert.deepEqual(table({ days: 30, prices: {}, rows: [], totals: [], today: [] }, { embeddings: false }), [])
  assert.deepEqual(table({ days: 30, prices: {}, rows: [], totals: [], today: [] }, {}), [])
  // An answer that has not come: nothing is drawn from it.
  assert.deepEqual(table(null, EMBED).map(key), ['embeddings/document', 'embeddings/query', 'rerank/search'])
})

test('the calls carry their errors beside them, shown when they are not zero', () => {
  assert.equal(calls(sum(1204, 0, 0, 0)), '1,204')
  assert.equal(calls(sum(1204, 3, 0, 0)), '1,204 · 3 errors')
  assert.equal(calls(sum(1204, 1, 0, 0)), '1,204 · 1 error')
  assert.equal(calls(null), '0')
})

test('an estimate keeps its digits while it is small; no price is a dash', () => {
  assert.equal(usd(0.02408), '$0.0241')
  assert.equal(usd(0.0038), '$0.0038')
  assert.equal(usd(0.00000038), '$0.00000038')
  assert.equal(usd(12.5), '$12.50')
  assert.equal(usd(12345.678), '$12,345.68')
  assert.equal(usd(0), '$0')
  assert.equal(usd(undefined), '—')
  assert.equal(money(0.02), '0.02')
  assert.equal(money(0.1), '0.10')
  assert.equal(money(0.000023), '0.000023')
})

test('the roles without a price are named once, and the calls that reported no usage are summed over the period', () => {
  const rows = table({ days: 30, prices: { embeddings: 0.02 }, rows: [], totals: [], today: [] }, EMBED)
  assert.deepEqual(unpriced({ days: 30, prices: { embeddings: 0.02 }, rows: [], totals: [], today: [] }, rows), ['rerank'])
  assert.deepEqual(unpriced({ days: 30, prices: { embeddings: 0.02, rerank: 0.1 }, rows: [], totals: [], today: [] }, rows), [])
  assert.deepEqual(unpriced({ days: 30, prices: {}, rows: [], totals: [], today: [] }, rows), ['embeddings', 'rerank'])
  const totals = [
    { role: 'embeddings', kind: 'document', ...sum(10, 0, 100, 1000, 0.02, 2) },
    { role: 'rerank', kind: 'search', ...sum(5, 1, 50, 500, undefined, 1) },
  ]
  assert.equal(noUsage({ totals }), 3)
  assert.equal(noUsage({ totals: [] }), 0)
  assert.equal(noUsage(null), 0)
})

test('the window is 7, 30 or 90 days, and thirty is what the screen asks first', () => {
  assert.deepEqual(WINDOWS, [7, 30, 90])
  assert.equal(FIRST_WINDOW, 30)
})

test('a list reads with «and»', () => {
  assert.equal(list(['one']), 'one')
  assert.equal(list(['one', 'two']), 'one and two')
  assert.equal(list(['one', 'two', 'three']), 'one, two and three')
})
