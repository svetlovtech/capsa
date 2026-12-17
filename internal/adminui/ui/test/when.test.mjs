// When's markup is what it was when every render made its own formatter — the
// function of before is kept in the entry as a copy, WhenOld — and the stamp's
// formatter is one under an offset of the browser's zone: a hundred renders
// make none more, and a zone changed makes its own at the next render. Run by
// `npm test`. The clock is fixed for every comparison: `ago` reads
// `Date.now()` as a page renders, never the runner's wall clock. The bundle is
// Vite's own build of a virtual entry, written under node_modules — where its
// bare imports resolve — and removed afterwards. The spy on Intl.DateTimeFormat
// is a module of its own, imported first, so it stands before any source
// evaluates. A zone is set for the test process — `TZ`, put back after each
// read — as the browser's zone changes.
import assert from 'node:assert/strict'
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { build } from 'vite'

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

// Every construction of a formatter is remembered by its options; the spy is
// a subclass, so the prototype a page may read is the real one.
const SPY = `
const Real = Intl.DateTimeFormat
const made = []
globalThis.intlMade = () => made
Intl.DateTimeFormat = class extends Real {
  constructor(...args) {
    super(...args)
    made.push(args[1] || {})
  }
}
`

const ENTRY = `
import './spy.mjs'
import { createElement } from 'react'
import { renderToString } from 'react-dom/server'
import { When } from '../../src/ui.jsx'

// WhenOld is When as it was when every render made its own formatter: a copy,
// kept for the comparison alone.
function WhenOld({ at, none = '—', className }) {
  const word = agoOld(at)
  if (word === null) return className ? createElement('span', { className }, none) : none
  const d = new Date(at)
  return createElement(
    'time',
    { className: className ? 'when ' + className : 'when', dateTime: d.toISOString(), title: d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'long' }) },
    word,
  )
}

const AGE_UNITS = [
  [30 * 86400000, 'month', 'months'],
  [7 * 86400000, 'week', 'weeks'],
  [86400000, 'day', 'days'],
  [3600000, 'hour', 'hours'],
  [60000, 'min', 'min'],
]

function agoOld(at, now = Date.now()) {
  const t = at == null || at === '' ? NaN : new Date(at).getTime()
  const span = Math.abs(now - t)
  if (!Number.isFinite(span)) return null
  if (span < 60000) return 'just now'
  for (const [size, one, many] of AGE_UNITS) {
    if (span >= size) {
      const n = Math.round(span / size)
      if (now - t < 0) return 'in ' + n + ' ' + (n === 1 ? one : many)
      return n + ' ' + (n === 1 ? one : many) + ' ago'
    }
  }
  return 'just now'
}

// The fixed clock of every comparison; a time is given as a distance from it.
export const NOW = Date.UTC(2026, 11, 17, 4, 0, 0)
const at = (ms) => new Date(ms).toISOString()

// A time by its name, its value and the word it must show.
export const TABLE = [
  ['the second', at(NOW - 12000), 'just now'],
  ['the minute', at(NOW - 61000), '1 min ago'],
  ['the hour', at(NOW - 2 * 3600000 - 30000), '2 hours ago'],
  ['the day', at(NOW - 3 * 86400000 - 3600000), '3 days ago'],
  ['the year', at(NOW - 365 * 86400000), '12 months ago'],
  ['the future', at(NOW + 5 * 60000), 'in 5 min'],
  ['an absent', null, null],
  ['an unparsable', 'not a time', null],
  ['an epoch zero', 0, '693 months ago'],
  ['an epoch zero, written', '1970-01-01T00:00:00.000Z', '693 months ago'],
]

const SHAPES = [
  ['plain', {}],
  ['a class', { className: 'figure-age' }],
  ["the screen's own word", { none: 'never' }],
  ["a class and the screen's own word", { none: 'never', className: 'figure-age' }],
]

const html = (Component, props) => renderToString(createElement(Component, props)).replaceAll('<!-- -->', '')

// Every time of the table in every shape, through the new When and the old:
// the markup of each, and the new one's word.
export function compare() {
  const real = Date.now
  Date.now = () => NOW
  try {
    return TABLE.flatMap(([name, time, word]) =>
      SHAPES.map(([shape, props]) => [name + ', ' + shape, html(WhenOld, { at: time, ...props }), html(When, { at: time, ...props }), word]),
    )
  } finally {
    Date.now = real
  }
}

// A hundred renders of When with the clock fixed; the markup's length, so the
// call is not skipped.
export function hundred(at, props) {
  const real = Date.now
  Date.now = () => NOW
  try {
    let length = 0
    for (let i = 0; i < 100; i++) length += html(When, { at, ...props }).length
    return length
  } finally {
    Date.now = real
  }
}

// A read with the process in a zone — the browser's zone, changed — and the
// zone put back after it.
function inZone(zone, read) {
  const had = process.env.TZ
  process.env.TZ = zone
  try {
    return read()
  } finally {
    if (had === undefined) delete process.env.TZ
    else process.env.TZ = had
  }
}

// When's markup for a time under a zone, the clock fixed.
export const under = (zone, at) =>
  inZone(zone, () => {
    const real = Date.now
    Date.now = () => NOW
    try {
      return html(When, { at })
    } finally {
      Date.now = real
    }
  })

// The stamp of a time under a zone, read the way of before: a formatter at
// the call.
export const stampOf = (zone, at) =>
  inZone(zone, () => new Date(at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'long' }))

// How many formatters were made: all of them, and the stamp's ones alone.
export const made = () => intlMade().length
export const stamps = () => intlMade().filter((options) => options.timeStyle === 'long').length
`

// A digit of any script: the stamp's are Arabic-Indic where the locale is
// Arabic (`LC_ALL=ar_EG.UTF-8`), which `\d` does not accept.
const DIGIT = /\p{Decimal_Number}/u

// The stamp in a markup's title.
const title = (markup) => / title="([^"]*)"/.exec(markup)?.[1]

async function bundle(t) {
  const dir = mkdtempSync(path.join(ui, 'node_modules', '.when-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  writeFileSync(path.join(dir, 'spy.mjs'), SPY)
  writeFileSync(path.join(dir, 'entry.mjs'), ENTRY)
  const out = path.join(dir, 'out')
  await build({
    configFile: path.join(ui, 'vite.config.js'),
    root: ui,
    logLevel: 'silent',
    build: { ssr: path.join(dir, 'entry.mjs'), outDir: out, emptyOutDir: true, minify: false },
  })
  const file = readdirSync(out).find((name) => name.endsWith('.js') || name.endsWith('.mjs'))
  return import(pathToFileURL(path.join(out, file)).href)
}

test('When shows what it showed when every render made its own formatter', async (t) => {
  const { compare } = await bundle(t)
  const rows = compare()
  // Every time in every shape: two per row.
  assert.equal(rows.length, 10 * 4)
  for (const [name, old, fresh, word] of rows) {
    assert.equal(fresh, old, name)
    if (word === null) {
      assert.ok(!fresh.includes('<time'), name + ' says the screen\'s word')
      continue
    }
    assert.ok(fresh.startsWith('<time class="when'), name)
    assert.ok(fresh.includes('>' + word + '</time>'), name)
    // The stamp is in the title, the instant in the attribute.
    const stamp = title(fresh)
    assert.ok(stamp && stamp.length > 0 && DIGIT.test(stamp), name + ' has a stamp')
    assert.match(fresh, / dateTime="\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d\d\dZ"/, name)
  }
})

test('the stamp\'s formatter is one under an offset: a hundred renders make none more', async (t) => {
  const { hundred, made, stamps } = await bundle(t)
  // None at the load: the first render under an offset makes it.
  assert.equal(stamps(), 0)
  assert.ok(hundred(new Date(0).toISOString()) > 0)
  assert.equal(stamps(), 1)
  const before = made()
  assert.ok(hundred(new Date(0).toISOString(), { className: 'figure-age' }) > 0)
  assert.ok(hundred(null, { none: 'never', className: 'figure-age' }) > 0)
  assert.ok(hundred('not a time') > 0)
  assert.equal(made(), before)
  assert.equal(stamps(), 1)
})

test('a zone changed in the browser is the zone of the next render', async (t) => {
  const { under, stampOf, made, stamps, NOW } = await bundle(t)
  const at = new Date(NOW).toISOString()
  // None at the load; the first render under an offset makes the formatter.
  assert.equal(stamps(), 0)
  const utc = under('UTC', at)
  assert.equal(made(), 1)
  assert.equal(title(utc), stampOf('UTC', at))
  // Under another zone the next render is in it, by a formatter of its own.
  const before = made()
  const kolkata = under('Asia/Kolkata', at)
  assert.equal(made(), before + 1)
  assert.equal(title(kolkata), stampOf('Asia/Kolkata', at))
  assert.notEqual(title(kolkata), title(utc))
  // While the offsets repeat no formatter is made — in either zone.
  const seen = made()
  for (let i = 0; i < 100; i++) assert.equal(under('Asia/Kolkata', at), kolkata)
  for (let i = 0; i < 100; i++) assert.equal(under('UTC', at), utc)
  assert.equal(made(), seen)
})

test('a stamp is known by a digit of any script', () => {
  assert.ok(DIGIT.test('Dec 17, 2026, 4:00:00 AM UTC'))
  assert.ok(DIGIT.test('\u0661\u0667'), 'Arabic-Indic digits')
  assert.ok(!DIGIT.test('Dec'))
})
