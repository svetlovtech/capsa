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

test('on a phone the tables of Hygiene are cards: every wide table of the screen carries the narrow rule, and a cell is named by the column its head is drawn by', () => {
  const jsx = source('hygiene.jsx')
  const css = source('hygiene.css')
  assert.match(jsx, /import '.\/hygiene\.css'/)
  // The list, the by-dimension table — one component, on the page as by folder, by type and by writer — and the
  // findings: three wrappers in the sources, five tables on the page, every one a card.
  assert.equal((jsx.match(/className="table-wrap hyg-cards"/g) || []).length, 3)
  // The one table left a table has two columns — a key and how many — which fit.
  assert.equal((jsx.match(/className="table-wrap"/g) || []).length, 1)
  // The rule stands under the narrow screen's width alone.
  assert.equal(css.indexOf('@media (max-width: 760px)'), css.lastIndexOf('@media'))
  const narrow = css.slice(css.indexOf('@media'))
  assert.match(rule(narrow, '  .hyg-cards .table thead'), /clip-path: inset\(50%\)/)
  assert.match(rule(narrow, '  .hyg-cards .table tbody tr'), /display: grid/)
  // The sticky first column is a column no more, and a table's floor is no cell's width in a card.
  const cell = rule(narrow, '  .hyg-cards .table tbody td')
  assert.match(cell, /position: static/)
  assert.match(cell, /min-width: 0/)
  assert.match(rule(narrow, '  .hyg-cards .table td::before'), /content: attr\(data-label\)/)
  // A signal, a lint count and a group are one name in the head and in its cell.
  for (const [columns, component] of [['SIGNALS', 'Signal'], ['LINT', 'Signal'], ['GROUPS', 'Count']]) {
    const drawn = [...jsx.matchAll(new RegExp(`\\{${columns}\\.map\\(\\(\\[(?:key|), name\\]\\) => \\(\\s*<(th|${component})\\b[^>]*\\{name\\}`, 'g'))].map((m) => m[1])
    assert.deepEqual(drawn.sort(), [component, 'th'].sort(), `${columns}: one head and one cell, drawn by the same name`)
  }
  assert.match(jsx.slice(jsx.indexOf('function Signal('), jsx.indexOf('// Count is')), /<td className="num" data-label=\{name\}>/)
  assert.match(jsx.slice(jsx.indexOf('function Count('), jsx.indexOf('// GroupTable')), /<td className="num hyg-pair" data-label=\{name\}>/)
  // The rest of the named cells say their head's own word.
  for (const [word, times] of [['Concepts', 2], ['Severity', 1], ['Rule', 1], ['Path', 1], ['Line', 1], ['Message', 1], ['Fix', 1]]) {
    assert.equal((jsx.match(new RegExp(`data-label="${word}"`, 'g')) || []).length, times, word)
    assert.ok(jsx.includes(`<th>${word}</th>`) || jsx.includes(`<th className="num">${word}</th>`), `${word} is a head`)
  }
  for (const file of ['base.jsx', 'users.jsx', 'hygiene.jsx']) assert.doesNotMatch(source(file), /\sstyle=/)
  const card = jsx.slice(jsx.lastIndexOf('className="table-wrap hyg-cards"'))
  assert.deepEqual(
    [...card.slice(0, card.indexOf('</table>')).matchAll(/<th(?: className="num")?>([^<{]+)<\/th>/g)].map((m) => m[1]),
    [...card.slice(card.indexOf('<tbody>')).matchAll(/<td\b[^>]*data-label="([^"]+)"/g)].map((m) => m[1]),
    'a finding’s every cell is named, in the order of its head',
  )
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

test('a fold of the diff keeps its node when it opens: its key is its number, and its button says whether it is open', () => {
  const jsx = source('browse.jsx')
  const part = jsx.slice(jsx.indexOf('function DiffPart('), jsx.indexOf('function DiffLine('))
  assert.match(part, /<li key=\{`f\$\{row\.fold\}`\} className="diff-fold">/)
  assert.match(part, /aria-expanded=\{open\.has\(key\(row\.fold\)\)\}/)
  // The sign is drawn and the word is the line's name: never the colour alone.
  const line = jsx.slice(jsx.indexOf('function DiffLine('), jsx.indexOf('function Versions('))
  assert.match(line, /'aria-label': `\$\{word\} line \$\{line\.n\}: \$\{line\.text\}`/)
  assert.match(line, /aria-hidden="true"/)
  // The versions are compared by the two routes that exist: no other is asked.
  const versions = jsx.slice(jsx.indexOf('function Versions('), jsx.indexOf('// Facts are'))
  assert.match(versions, /\/versions\/\$\{encPath\(view\.path\)\}/)
  assert.equal((versions.match(/\/version\/\$\{/g) || []).length, 2)
  assert.match(versions, /\{may && one\.data\.version !== view\.version && \(/)
})
