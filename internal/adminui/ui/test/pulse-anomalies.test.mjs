// The rule of the days that stand out on Pulse — run by `npm test`, with no
// build: pulse-anomalies.js is the page's module of the rule and of its
// words. Every count below is invented for the test. The rule is arithmetic —
// at least five, and more than three times the mean of the same weekday in the
// four weeks before — and these pin its edges: the ratio just over and just
// under, the floor of five, a mean of zero, the weekday against the day
// before, the last week alone, and a window too short.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ANOMALY_DAYS, WEEKS_BEFORE, anomalies, dayWords, judge, standOutWords } from '../src/pulse-anomalies.js'

// A window of n days that ends on 2026-12-19, a Saturday: a day's count by its index.
const END = Date.UTC(2026, 11, 19)
const dayAt = (i, n) => new Date(END - (n - 1 - i) * 86400000).toISOString().slice(0, 10)
const windowOf = (n, rule = () => 0) => Array.from({ length: n }, (_, i) => ({ day: dayAt(i, n), count: rule(i) }))
const last = ANOMALY_DAYS - 1
// The indexes of the last day's own weekday in the four weeks before it.
const WEEKS = Array.from({ length: WEEKS_BEFORE }, (_, w) => last - 7 * (w + 1))
// The last day at `count`, its own weekday `before` in each of the four weeks, the other days at one.
const lastDay = (count, before) => windowOf(ANOMALY_DAYS, (i) => (i === last ? count : WEEKS.includes(i) ? before : 1))
const own = (name, count, mean, growth) => ({ day: name, count, mean, growth })

test('a day stands out at more than three times the mean of its weekday — 3.1× does, 2.9× does not — and the ratio is to one decimal', () => {
  assert.equal(ANOMALY_DAYS, 35)
  assert.equal(WEEKS_BEFORE, 4)
  assert.deepEqual(judge(lastDay(31, 10)).rows, [own('2026-12-19', 31, 10, 3.1)])
  assert.deepEqual(judge(lastDay(29, 10)).rows, [], 'under three times: the day does not stand out')
  assert.deepEqual(judge(lastDay(30, 10)).rows, [], 'exactly three times is not more than three times')
  // A mean of a quarter is written to one decimal, and the ratio is taken on the mean itself.
  const quarter = windowOf(ANOMALY_DAYS, (i) => (i === last ? 32 : WEEKS.includes(i) ? [10, 10, 10, 11][WEEKS.indexOf(i)] : 1))
  assert.deepEqual(judge(quarter).rows, [own('2026-12-19', 32, 10.3, 3.1)])
})

test('the floor of five holds: a count of four stands out at no ratio', () => {
  assert.deepEqual(judge(lastDay(4, 0)).rows, [], 'four against nothing is under the floor')
  assert.deepEqual(judge(lastDay(4, 1)).rows, [], 'and four against one')
  assert.deepEqual(judge(lastDay(5, 0)).rows, [own('2026-12-19', 5, 0, null)], 'five against nothing stands out')
})

test('a mean of zero with a count of five or more stands out as none the four weeks before: no ratio is made', () => {
  const one = windowOf(ANOMALY_DAYS, (i) => (i === last ? 44 : WEEKS.includes(i) ? 0 : 1))
  assert.deepEqual(judge(one).rows, [own('2026-12-19', 44, 0, null)])
  // A week of zeros among three weeks of counts leaves a mean, not «none».
  const mixed = windowOf(ANOMALY_DAYS, (i) => (i === last ? 31 : WEEKS.includes(i) ? [0, 10, 10, 10][WEEKS.indexOf(i)] : 1))
  assert.deepEqual(judge(mixed).rows, [own('2026-12-19', 31, 7.5, 4.1)])
})

test('the same weekday is what a day is compared with, never the day before it', () => {
  // The day before was busy and the day's own weekday was not: the day stands out all the same.
  const busyYesterday = windowOf(ANOMALY_DAYS, (i) => (i === last ? 12 : i === last - 1 ? 900 : WEEKS.includes(i) ? 1 : 0))
  assert.deepEqual(judge(busyYesterday).rows.find((r) => r.day === '2026-12-19'), own('2026-12-19', 12, 1, 12))
  // The day before was empty and the weekday before was busy: the day does not stand out.
  const emptyYesterday = windowOf(ANOMALY_DAYS, (i) => (i === last ? 40 : i === last - 1 ? 0 : WEEKS.includes(i) ? 30 : 0))
  assert.deepEqual(judge(emptyYesterday).rows, [])
})

test('only the last week’s days are judged, the newest first, and a window of 34 days judges nothing', () => {
  // The day eight days back is far over its own weeks, and is not judged.
  const eighth = windowOf(ANOMALY_DAYS, (i) => (i === last - 7 ? 500 : 0))
  assert.deepEqual(judge(eighth).rows, [])
  // Every day of the last week is: the first of it has its four weeks under it.
  const firstOfWeek = windowOf(ANOMALY_DAYS, (i) => (i === last - 6 ? 500 : 0))
  assert.deepEqual(judge(firstOfWeek).rows, [own(dayAt(last - 6, ANOMALY_DAYS), 500, 0, null)])
  // Two days stand out, the newest first.
  const two = windowOf(ANOMALY_DAYS, (i) => ([last - 1, last].includes(i) ? 50 : WEEKS.includes(i) ? 10 : 0))
  const rows = judge(two).rows
  assert.deepEqual(rows.map((r) => r.day), [dayAt(last, ANOMALY_DAYS), dayAt(last - 1, ANOMALY_DAYS)])
  // The window is one day short of four whole weeks under the last week: nothing is judged.
  const short = windowOf(ANOMALY_DAYS - 1, () => 500)
  assert.deepEqual(judge(short), { judged: false, rows: [] })
})

test('the answer is the route’s two listings judged: the writes by a day’s total, the misses by its empty answers', () => {
  const days = windowOf(ANOMALY_DAYS)
  const changes = { from: days[0].day, days: days.map((d, i) => ({ day: d.day, kinds: {}, total: i === last - 2 ? 312 : WEEKS.includes(i + 2) ? 41 : 10 })), kinds: [], actors: [], rows: 0, cut: false }
  const queries = { from: days[0].day, days: days.map((d, i) => ({ day: d.day, queries: 20, empty: i === last - 1 ? 44 : 0, p50_ms: 10, p95_ms: 20 })), bundles: [], tokens: [], rows: 0, cut: false }
  assert.deepEqual(anomalies({ changes, queries }), {
    days: 35,
    weeks_before: 4,
    from: '2026-11-15',
    judged: true,
    writes: [own('2026-12-17', 312, 41, 7.6)],
    misses: [own('2026-12-18', 44, 0, null)],
    cut: { writes: false, misses: false },
  })
  // A listing the walk cut is not judged: its days before `oldest` are not counted whole.
  const cut = anomalies({ changes: { ...changes, cut: true, oldest: days[3].day }, queries })
  assert.deepEqual(cut.writes, [])
  assert.equal(cut.cut.writes, true)
  assert.deepEqual(cut.misses, [own('2026-12-18', 44, 0, null)], 'the other listing is judged as it was')
  // A window shorter than 35 days answers empty lists and judged false.
  const short = { from: dayAt(0, 34), days: windowOf(34, () => 500) }
  assert.deepEqual(anomalies({ changes: short, queries: short }), { days: 35, weeks_before: 4, from: short.from, judged: false, writes: [], misses: [], cut: { writes: false, misses: false } })
  assert.deepEqual(anomalies(null), { days: 35, weeks_before: 4, from: null, judged: false, writes: [], misses: [], cut: { writes: false, misses: false } })
})

test('the words: a day against its mean and the ratio, none the four weeks before, nothing, a window not judged', () => {
  assert.equal(dayWords('2026-12-17'), 'Thu 17 Dec')
  assert.equal(dayWords('2026-01-01'), 'Thu 1 Jan')
  assert.equal(standOutWords('Writes', [own('2026-12-17', 312, 41, 7.6)], false, 'changes'), 'Writes — Thu 17 Dec: 312 against a mean of 41 (7.6×)')
  assert.equal(standOutWords('Misses', [own('2026-12-18', 44, 0, null)], false, 'searches'), 'Misses — Fri 18 Dec: 44, none the four weeks before')
  assert.equal(
    standOutWords('Writes', [own('2026-12-19', 31, 10, 3.1), own('2026-12-17', 312, 41, 7.6)], false, 'changes'),
    'Writes — Sat 19 Dec: 31 against a mean of 10 (3.1×); Thu 17 Dec: 312 against a mean of 41 (7.6×)',
    'the days are the newest first, one line',
  )
  assert.equal(standOutWords('Writes', [], false, 'changes'), 'Writes — no day stands out against the four weeks before')
  assert.equal(standOutWords('Writes', [own('2026-12-19', 31, 10, 3.1)], true, 'changes'), 'Writes — not judged: the window holds more changes than capsa read')
})
