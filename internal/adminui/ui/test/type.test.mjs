// The type of every place is the table's — DESIGN.md, «Density and type» — pinned in the sources, run by `npm
// test`. The sizes were measured once in headless Chromium on a stand; the rules that hold them are read here as
// text. A place spends a token of the scale, the token is the table's number and the document has the line: a rule
// that writes a size of its own, a token that moves or a line that leaves the document fails.
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { test } from 'node:test'

const source = (file) => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')
const css = source('styles.css')
const tokens = source('tokens.css')
const design = readFileSync(new URL('../../DESIGN.md', import.meta.url), 'utf8')
const density = design.slice(design.indexOf('### Density and type'), design.indexOf('### The narrow screen'))

// declarations gives the declarations of the first rule whose selector is the one named, at the top of a stylesheet.
function rule(text, selector) {
  const at = text.indexOf(`\n${selector} {`)
  assert.ok(at >= 0, `${selector} is a rule of the stylesheet`)
  return text.slice(at, text.indexOf('}', at))
}

const spends = (selector, property, token) =>
  assert.ok(rule(css, selector).includes(`${property}: var(${token});`), `${selector} spends ${token} on ${property}`)
const hasLine = (line) => assert.ok(density.includes(line), `DESIGN.md, «Density and type», has the line «${line}»`)
const hasToken = (token, number) => assert.ok(css.includes(`${token}: ${number};`), `${token} is ${number}`)

// One line of the table a row: the line as DESIGN.md writes it, the selector that carries the place, the property,
// the token it spends and the token's number — the table's.
const LINES = [
  ['| a view\'s heading |', '.view-title', 'font-size', '--type-view', 'clamp(27px, 3vw, 36px)'],
  ['the lede under it at 14px', '.lede', 'font-size', '--type-body', '14px'],
  ['| a card\'s heading |', 'h2', 'font-size', '--type-card', '15px'],
  ['the sans at 14px for a name and a note\'s text', '.table', 'font-size', '--type-body', '14px'],
  ['the sans at 14px for a name and a note\'s text', '.table th', 'font-size', '--type-body', '14px'],
  ['the mono at 12–13px for an age, an actor, a path, a figure', '.when', 'font-size', '--type-data', '12px'],
  ['| a figure | the mono at 24px', '.figure-value', 'font-size', '--type-figure', '24px'],
  ['its label in the sans at 12px in capitals', '.figure dt', 'font-size', '--type-label', '12px'],
  ['its reason and remedy in the sans at 13px', '.figure dd', 'font-size', '--type-note', '13px'],
  ['| a control | the sans at 13px', '.btn', 'font-size', '--type-control', '13px'],
]

for (const [line, selector, property, token, number] of LINES) {
  test(`${selector} — ${property} is a token, the token is the table's ${number}, and the table has the line`, () => {
    hasLine(line)
    spends(selector, property, token)
    hasToken(token, number)
  })
}

test('a card’s heading is semibold, and the stylesheet of Tokens writes no size and no weight of a heading of its own', () => {
  assert.match(rule(css, 'h2'), /font-weight: 600;/)
  assert.doesNotMatch(tokens, /\bh2\b[^{}]*\{[^}]*font-(size|weight)/)
})

test('a row’s mono — code, .mono, .num, .when and the model under a name — is data at 12px: a column’s name is a name', () => {
  hasLine('the mono at 12–13px for an age, an actor, a path, a figure')
  hasToken('--type-data', '12px')
  for (const selector of ['code', '.mono', '.num', '.usage-sub']) spends(selector, 'font-size', '--type-data')
  assert.match(rule(css, '.table th'), /font-weight: 600;/)
  assert.match(rule(css, '.table th.num'), /font-family: var\(--font-body\);/)
})

test('a figure carries the weight the table names and no more: its value has none of its own, its label is in capitals', () => {
  assert.match(rule(css, '.figure-value'), /font-weight: 400;/)
  assert.match(rule(css, '.figure dt'), /text-transform: uppercase;/)
})

test('a control is 13px wherever it is a small button, an input, a label or a select', () => {
  hasLine('| a control | the sans at 13px')
  for (const selector of ['.btn-sm', '.field input', '.field label', '.usage-head select', '.filters label']) {
    spends(selector, 'font-size', '--type-control')
  }
  spends(':where(main input, main select, main textarea, main button)', 'font-size', '--type-control')
})

test('prose leads at 1.65: a hit’s text and a line of help', () => {
  hasLine('| prose | the sans at 14px/1.65')
  spends('.help', 'font-size', '--type-body')
  assert.match(rule(css, '.help'), /line-height: 1\.65;/)
  assert.match(rule(css, '.hit-text'), /line-height: 1\.65;/)
})

// The old scale of the console (10.5 to 21px) is spent by lines this test counts a stylesheet: a line added is
// red, and a screen that takes the table's tokens lowers the count of its own. A stylesheet at zero leaves the
// table; one of another step (`browse.css`, the catalogue's) is counted as it stands and is not this test's to lower.
const OLD_SCALE = /--text-(?:xs|sm|base|md|lg|xl)\b|^\s*font(?:-size)?:\s*[^;]*\d(?:px|rem|em)\b/
const SPENT = { 'api.css': 1, 'board.css': 22, 'browse.css': 21, 'home.css': 2, 'pulse.css': 1, 'styles.css': 15 }
const spent = (file) => source(file).split('\n').filter((line) => OLD_SCALE.test(line)).length

test('the old scale of the console is spent by no line a stylesheet does not count', () => {
  const sheets = readdirSync(new URL('../src/', import.meta.url)).filter((file) => file.endsWith('.css'))
  assert.deepEqual(sheets.filter((file) => spent(file) > 0).sort(), Object.keys(SPENT).sort(), 'a stylesheet with a line of the old scale is counted, and one counted has a line')
  for (const [file, count] of Object.entries(SPENT)) {
    assert.equal(spent(file), count, `${file}: lines that spend the old scale or write a size of their own`)
  }
})
