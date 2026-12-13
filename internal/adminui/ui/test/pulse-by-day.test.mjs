// The queries by day on the Pulse — run by `npm test`. The block draws the
// route's three lists and counts nothing its own way; these pin what it makes
// of them: a day before the answer’s `oldest` against a day of zeros, the
// shade against the busiest day, and a window of 7 and of 90 days laid out.
// The block is Vite’s own build of a virtual entry, as render.test.mjs builds
// the screens, and is rendered through the server renderer: the first render
// alone — with the answer in hand, no request is made.
import assert from 'node:assert/strict'
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { build } from 'vite'

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

// Every day, bundle and token below is invented for the test.
const day = (n, queries, empty = 0, p50 = 10, p95 = 20) => ({ day: n, queries, empty, p50_ms: p50, p95_ms: p95 })
// A window of n days that ends on 2026-03-15, the searches by a rule.
const windowOf = (n, rule = (i) => (i % 3) + 1) =>
  Array.from({ length: n }, (_, i) => {
    const at = Date.UTC(2026, 2, 15) - (n - 1 - i) * 86400000
    return day(new Date(at).toISOString().slice(0, 10), rule(i), rule(i) ? 1 : 0)
  })

const ENTRY = `
import { createElement } from 'react'
import { renderToString } from 'react-dom/server'
import { QueriesByDay, byDay, dayLabel, bundleName, tokenName } from '../../src/pulse.jsx'
export { byDay, dayLabel, bundleName, tokenName }
export function block(counts, props = {}) {
  return renderToString(createElement(QueriesByDay, { n: 7, day: null, onDay() {}, answer: counts, ...props }))
}
`

async function built(t) {
  const dir = mkdtempSync(path.join(ui, 'node_modules', '.pulse-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  writeFileSync(path.join(dir, 'globals.mjs'), 'globalThis.window = { location: { search: "" }, addEventListener() {}, removeEventListener() {} }\n')
  writeFileSync(path.join(dir, 'entry.mjs'), ENTRY)
  const out = path.join(dir, 'out')
  await build({ configFile: path.join(ui, 'vite.config.js'), root: ui, logLevel: 'silent', build: { ssr: path.join(dir, 'entry.mjs'), outDir: out, emptyOutDir: true, minify: false } })
  const file = readdirSync(out).find((name) => name.endsWith('.js') || name.endsWith('.mjs'))
  return import(pathToFileURL(path.join(out, file)).href)
}

// The server renderer marks the joins of a sentence; they are not its words.
const text = (html) => html.replaceAll('<!-- -->', '')

test('a day before the answer’s oldest is outside the count, and a day of zeros is one the log holds without a search', async (t) => {
  const { byDay, block } = await built(t)
  const days = windowOf(7, (i) => (i < 2 ? 0 : i))
  const counted = byDay({ days, rows: 21, bundles: [], tokens: [] })
  assert.deepEqual(counted.rows.map((r) => r.out), [false, false, false, false, false, false, false], 'no oldest, no day is out: a zero is a day without a search')
  // The walk was cut: the newest rows are counted from the third day on.
  const cut = byDay({ days, rows: 19, cut: true, oldest: days[2].day, bundles: [], tokens: [] })
  assert.deepEqual(cut.rows.map((r) => r.out), [true, true, false, false, false, false, false])
  assert.equal(cut.uncounted, 2)
  assert.equal(cut.oldest, days[2].day)
  assert.deepEqual(cut.rows[0], { ...counted.rows[0], out: true, shade: 0, share: 0 }, 'a day out is drawn as nothing counted, never as a zero of the count')

  const html = block({ days, rows: 19, cut: true, oldest: days[2].day, bundles: [], tokens: [] })
  const marked = (html.match(/pulse-day-out/g) || []).length
  assert.equal(marked, 4, 'the two days before the oldest are marked in both rows')
  assert.match(text(html), /the <span class="num">2<\/span> days before are outside the count/)
  assert.match(text(html), /a day outside the count: the walk was cut before it/)
  // In the table the same day says so in one word, and a zero is a zero.
  const rows = text(html).match(/<tr(?: class="[^"]*")?><th scope="row"><span class="mono">[^<]+<\/span><\/th><td class="num">[^<]*<\/td>/g)
  assert.ok(rows)
  assert.match(rows[0], /2026-03-09<\/span><\/th><td class="num">uncounted<\/td>/)
  // Without a cut the first two days are zeros — days the log holds.
  const zeros = block({ days, rows: 21, bundles: [], tokens: [] })
  assert.doesNotMatch(zeros, /pulse-day-out|uncounted/)
  assert.match(text(zeros), /2026-03-09<\/span><\/th><td class="num">0<\/td>/)
})

test('the shade is the count against the window’s busiest day, on a square-root scale, and the share is of the day alone', async (t) => {
  const { byDay } = await built(t)
  const days = [day('2026-03-10', 16, 4), day('2026-03-11', 4, 0), day('2026-03-12', 0), day('2026-03-13', 16, 8, 30, 90)]
  const { rows, busiest, top } = byDay({ days, bundles: [], tokens: [] })
  assert.equal(busiest, 16)
  assert.deepEqual(rows.map((r) => r.shade), [100, 50, 0, 100])
  assert.deepEqual(rows.map((r) => r.share), [25, 0, 0, 50], 'a day without a search has no share')
  assert.equal(top, 90, 'the scale of the lines is the largest p95 counted')
  assert.deepEqual(byDay({ days: [], bundles: [], tokens: [] }).rows, [])
})

test('a window of 7 days and one of 90 are laid out: a cell a day in both rows, a tick a day, a date every seventh day on the long one', async (t) => {
  const { block, dayLabel } = await built(t)
  assert.equal(dayLabel('2026-03-09', 0, 7), '03-09')
  assert.equal(dayLabel('2026-03-09', 3, 30), '9', 'a month: the day of the month every day')
  assert.equal(dayLabel('2026-03-09', 7, 90), '03-09')
  assert.equal(dayLabel('2026-03-10', 8, 90), '', 'a long window: every seventh day')
  assert.equal(dayLabel('2026-06-15', 89, 90), '06-15', 'and the last')

  const cells = (html, kind) => (html.match(new RegExp(`pulse-day-cell ${kind}`, 'g')) || []).length
  const ticks = (html) => (html.match(/<line class="pulse-grid" x1="[\d.]+" x2="[\d.]+" y1="110" y2="113"/g) || []).length
  const labels = (html) => [...html.matchAll(/<text class="pulse-tick"[^>]*text-anchor="middle">([^<]*)<\/text>/g)].map((m) => m[1])
  const week = windowOf(7)
  const seven = text(block({ days: week, rows: 12, bundles: [], tokens: [] }))
  assert.equal(cells(seven, 'pulse-day-shade'), 7)
  assert.equal(cells(seven, 'pulse-day-share'), 7)
  assert.equal(ticks(seven), 7)
  assert.deepEqual(labels(seven), week.map((d) => d.day.slice(5)))
  assert.match(seven, /0–3<\/span>/, 'the scale of the shade is the busiest day’s count')
  assert.match(seven, /0–100 %<\/span>/, 'and the share’s')
  assert.match(seven, /text-anchor="end">20 ms<\/text>/, 'and the latency’s: the largest p95 counted, in milliseconds')

  const long = windowOf(90, (i) => i)
  const ninety = text(block({ days: long, rows: 4005, bundles: [], tokens: [] }))
  assert.equal(cells(ninety, 'pulse-day-shade'), 90)
  assert.equal(cells(ninety, 'pulse-day-share'), 90)
  assert.equal(ticks(ninety), 90, 'a tick a day')
  assert.deepEqual(labels(ninety), [...long.keys()].filter((i) => i % 7 === 0 || i === 89).map((i) => long[i].day.slice(5)))
})

test('the two lists are the route’s rows: the busiest first as answered, «every base» for an empty bundle, and a row of others says so', async (t) => {
  const { block, bundleName, tokenName } = await built(t)
  assert.equal(bundleName({ bundle: '', others: 0 }), 'every base')
  assert.equal(bundleName({ bundle: '', others: 3 }), 'others')
  assert.equal(bundleName({ bundle: 'notes' }), 'notes')
  assert.equal(tokenName({ token: '', others: 0 }), 'no token')
  assert.equal(tokenName({ token: 't-1' }), 't-1')
  const html = text(
    block({
      days: windowOf(7),
      rows: 30,
      bundles: [
        { bundle: 'notes', queries: 12, empty: 2 },
        { bundle: '', queries: 10, empty: 0 },
        { bundle: '', queries: 8, empty: 1, others: 4 },
      ],
      tokens: [{ token: 't-1', queries: 30, empty: 3 }],
    }),
  )
  assert.match(html, /<th scope="row"><span class="mono">notes<\/span><\/th><td class="num">12<\/td><td class="num">2<\/td>/)
  assert.match(html, /<span class="mono">every base<\/span><\/th><td class="num">10<\/td>/)
  assert.match(html, /<span class="mono">others<\/span><span class="pulse-others"> — 4 more, summed<\/span><\/th><td class="num">8<\/td>/)
  assert.match(html, /<span class="mono">t-1<\/span><\/th><td class="num">30<\/td><td class="num">3<\/td>/)
  // Every mark is a table too, and the table is the page’s own closed one.
  assert.match(html, /<details class="pulse-cells-table"><summary>The same numbers/)
  // A day chosen is a row’s button pressed, as the changes’ table does.
  const chosen = block({ days: windowOf(7), rows: 12, bundles: [], tokens: [] }, { day: '2026-03-12' })
  assert.match(chosen, /class="btn btn-quiet btn-sm" aria-pressed="true">Clear<\/button>/)
  assert.equal((chosen.match(/class="pulse-day-cell [^"]*pulse-cell-on/g) || []).length, 2, 'the day is lit in both rows')
})

test('until the answer comes the block says it is counting and draws no mark; no answer that names a day is said so', async (t) => {
  const { block } = await built(t)
  const waiting = text(block(null))
  assert.match(waiting, /role="status">Counting the searches by day…<\/p>/)
  assert.doesNotMatch(waiting, /pulse-day|<table|<details/)
  const none = text(block({ days: [], bundles: [], tokens: [] }))
  assert.match(none, /The answer names no day\./)
  assert.doesNotMatch(none, /pulse-day|<table/)
})
