// The type of every place is the table's — DESIGN.md, «Density and type» — pinned in the sources, run by `npm
// test`. The sizes were measured once in headless Chromium on a stand; the rules that hold them are read here as
// text. A place spends a token of the scale, the token is the table's number and the document has the line: a rule
// that writes a size of its own, a token that moves or a line that leaves the document fails.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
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

// One line of the table a row: the line as DESIGN.md writes it, the selector that carries the place, the property,
// the token it spends and the token's number — the table's.
const LINES = [
  ['| a view\'s heading |', '.view-title', 'font-size', '--type-view', 'clamp(27px, 3vw, 36px)'],
  ['the lede under it at 14px', '.lede', 'font-size', '--type-body', '14px'],
  ['| a card\'s heading |', 'h2', 'font-size', '--type-card', '15px'],
]

for (const [line, selector, property, token, number] of LINES) {
  test(`${selector} — ${property} is a token, the token is the table's ${number}, and the table has the line`, () => {
    assert.ok(density.includes(line), `DESIGN.md, «Density and type», has the line «${line}»`)
    assert.ok(rule(css, selector).includes(`${property}: var(${token});`), `${selector} spends ${token} on ${property}`)
    assert.ok(css.includes(`${token}: ${number};`), `${token} is ${number}`)
  })
}

test('a card’s heading is semibold, and the stylesheet of Tokens writes no size and no weight of a heading of its own', () => {
  assert.match(rule(css, 'h2'), /font-weight: 600;/)
  assert.doesNotMatch(tokens, /\bh2\b[^{}]*\{[^}]*font-(size|weight)/)
})
