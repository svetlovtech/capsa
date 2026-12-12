// The look of the console, pinned in its sources — run by `npm test`. No gate
// renders a page in a browser: the gaps and the cuts were measured once in
// headless Chromium (internal/adminui/DESIGN.md, «The narrow screen» and the
// spacing of the Tokens table), and the rules that hold them are read here as
// text. A rule that moves, or a screen that drops it, fails.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const source = (file) => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')

// rule gives the declarations of the first rule whose selector is the one
// named, at the top of a stylesheet (a rule inside a media query is found by
// its text from the query on).
function rule(css, selector) {
  const at = css.indexOf(`\n${selector} {`)
  assert.ok(at >= 0, `${selector} is a rule of the stylesheet`)
  return css.slice(at, css.indexOf('}', at))
}

test('the heading after an action row stands a section’s width under it: a line of help that ends a section keeps the spacing token, and no screen styles its own gap', () => {
  const css = source('styles.css')
  const foot = rule(css, '.view > section > .help:last-child')
  assert.match(foot, /margin-bottom: var\(--space-6\)/)
  // The token exists, and the scale of DESIGN.md names it.
  assert.match(css, /--space-6: 2rem;/)
  // The sections of Hygiene, Journal and Logs stand apart by the same token.
  for (const [file, selector] of [['hygiene.css', '.hyg-section'], ['journal.css', '.journal-section'], ['logs.css', '.logs-section']]) {
    assert.match(rule(source(file), selector), /margin-top: var\(--space-6\)/)
  }
  // No screen carries the gap itself: no style attribute in a source.
  for (const file of ['base.jsx', 'users.jsx']) assert.doesNotMatch(source(file), /\sstyle=/)
})

test('on a phone a user is a card: the narrow rule of the Users table is a media query at the width DESIGN.md names, and the actions are never cut', () => {
  const css = source('users.css')
  // The rule stands under the narrow screen's width alone.
  assert.equal(css.indexOf('@media (max-width: 760px)'), css.lastIndexOf('@media'))
  const narrow = css.slice(css.indexOf('@media'))
  assert.match(rule(narrow, '  .table-users .table thead'), /clip-path: inset\(50%\)/)
  assert.match(rule(narrow, '  .table-users .table tr'), /display: grid/)
  // The sticky first column — a table cut scrolls — is a column no more.
  assert.match(rule(narrow, '  .table-users .table tbody td'), /position: static/)
  // A card is laid out by its areas: every column has one, in the table's order.
  const areas = ['login', 'role', 'door', 'bases', 'made', 'changes']
  const grid = rule(narrow, '  .table-users .table tr')
  for (const area of areas) {
    assert.ok(grid.includes(`'`) && new RegExp(`'[a-z ]*\\b${area}\\b[a-z ]*'`).test(grid), `the row has the area ${area}`)
    assert.match(rule(narrow, `  .table-users .table td:nth-child(${['login', 'role', 'bases', 'made', 'door', 'changes'].indexOf(area) + 1})`), new RegExp(`grid-area: ${area};`))
  }
  assert.match(narrow, /content: attr\(data-label\)/)
  // The width is the document's, not a number by eye.
  const design = readFileSync(new URL('../../DESIGN.md', import.meta.url), 'utf8')
  assert.match(design.slice(design.indexOf('### The narrow screen'), design.indexOf('### The narrow screen') + 200), /Under 760px/)
})

test('every cell of the Users table carries its column’s name, from the names its head is drawn by', () => {
  const jsx = source('users.jsx')
  assert.match(jsx, /import '.\/users\.css'/)
  const table = jsx.slice(jsx.indexOf('className="table-wrap table-users"'), jsx.indexOf('</table>'))
  const names = jsx.match(/const COLUMNS = \{ ([^}]+) \}/)
  assert.ok(names, 'the columns are named once')
  const keys = names[1].split(', ').map((pair) => pair.split(':')[0].trim())
  const cells = [...table.matchAll(/<td\b[^>]*>/g)].map((m) => m[0])
  assert.deepEqual(
    cells.map((cell) => (cell.match(/data-label=\{COLUMNS\.(\w+)\}/) || [])[1]),
    keys,
  )
  // The head is the same names, each once.
  assert.match(table, /\{Object\.values\(COLUMNS\)\.map\(\(name\) => \(/)
  assert.equal((table.match(/<th /g) || []).length, 1)
})

test('a member below owner reads a base in the order of every screen — the heading, the sentence, the switcher — and the way onward is the base’s catalogue, to a session the base is given to alone', () => {
  const jsx = source('base.jsx')
  const from = jsx.indexOf('const given = levelOn(me, name) !== null')
  assert.ok(from >= 0, 'the page knows whether the base is the session’s')
  const page = jsx.slice(from)
  const at = (needle) => page.indexOf(needle)
  const sentence = at('<p className="lede" role="status">')
  const switcher = at('<ScreenSwitch screens={MEMORY_SCREENS} />')
  const catalogue = at('<Link to={`/browse/${enc(name)}`}>The catalogue of {name}</Link>')
  assert.ok(sentence >= 0 && switcher > sentence && catalogue > switcher, 'the sentence, then the switcher, then the way onward')
  // The catalogue is offered under the session's grant alone: a base not given is never asked.
  assert.match(page.slice(0, catalogue), /\{given && \(\s*<>\s*$/m)
  assert.match(page, /<Link to="\/base">All bases<\/Link>/)
})
