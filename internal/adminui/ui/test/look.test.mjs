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
  assert.match(versions, /\/versions\/\$\{encKey\(view\.path\)\}/)
  assert.equal((versions.match(/\/version\/\$\{/g) || []).length, 2)
  assert.match(versions, /\{may && one\.data\.version !== view\.version && \(/)
})

test('the catalogue reads at its width: the filters are a row above the two panes, a row is a title, its chip at the right and its path on one line, and the document keeps its column', () => {
  const css = source('browse.css')
  const page = source('browse.jsx')
  // The bar — the base's name and the filters — stands before the two panes.
  const bar = page.indexOf('<div className="cat-bar">')
  const panes = page.indexOf('<Panes', bar)
  assert.ok(bar >= 0 && panes > bar, 'the bar, then the panes')
  assert.ok(page.indexOf('className="filters cat-filters"', bar) < panes, 'the filters are in the bar')
  assert.match(page, /className="filters cat-filters"[^>]*onSubmit/, 'the filters stay a form: Enter applies the prefix')
  // Path and Status share the first cell: the chip is never a column a narrow pane hides.
  assert.match(page, /<td colSpan=\{2\}[^>]*>\s*<div className="cat-cell">\s*<Link[^>]*>[\s\S]*?<Chip status=\{c\.status\} type=\{c\.type\} \/>\s*<span className="cat-path mono"/)
  const first = rule(css, '.catalogue-table td:first-child')
  assert.match(first, /min-width: calc\(36ch \+ 2 \* var\(--cell-pad\)\)/, 'the first cell holds thirty-six characters of the mono')
  assert.match(first, /font-family: var\(--font-mono\)/)
  assert.match(rule(css, '.catalogue-table .cat-cell > a'), /font-family: var\(--font-body\)[\s\S]*font-size: 1rem/, 'a title is in the sans at the root size')
  assert.match(rule(css, '.catalogue-table .cat-path'), /font-size: var\(--text-base\)[\s\S]*white-space: nowrap/, 'a path is in the mono, on one line')
  assert.match(rule(css, '.catalogue-table .cat-cell > .chip'), /justify-self: end/, 'the chip at the row\u2019s right')
  assert.match(rule(css, '.cat-cell'), /line-height: 1\.3/, 'the two lines of a row')
  // A row is 43.7px: the cell's padding is the small one, and the rule stands over the shared cell's.
  assert.match(rule(css, '.catalogue-table.table td'), /padding-top: var\(--space-1\)/)
  // Version goes first, then Type: the last two cells, in the head and in a row alike.
  assert.match(css, /@container \(width < [\d.]+rem\) \{\s*\.catalogue-table tr > :last-child \{\s*display: none/)
  assert.match(css, /@container \(width < [\d.]+rem\) \{\s*\.catalogue-table tr > :nth-last-child\(2\) \{\s*display: none/)
  // The list takes its width from the page's left margin: the document's column is as it was.
  assert.match(css, /\.catalogue-frame \.panes \{[^}]*margin-left: calc\(-1 \* var\(--cat-out\)\)/)
  assert.match(css, /grid-template-columns:\s*minmax\(min\(22rem, 30vw\), calc\(25% \+ 0\.75 \* var\(--cat-out\) - 0\.25 \* var\(--space-5\)\)\)\s*minmax\(0, 1fr\)/)
  // «Current only»: the box beside its label, as the rule of the checkbox says everywhere.
  assert.match(rule(css, '.catalogue-frame .filters .check'), /display: inline-flex/)
})

test('the base at a glance is the right pane on arrival: the record, the counts, the folders and the last changes — a folder’s line sets the prefix, and nothing is asked of a base the session is not given', () => {
  const page = source('browse.jsx')
  const css = source('browse.css')
  // The glance is the catalogue’s child: drawn for a base the session holds alone, as a function of the rows read.
  const catalogue = page.indexOf('{given && <Catalogue')
  assert.ok(catalogue >= 0 && /\{main\}<\/Catalogue>/.test(page.slice(catalogue)), 'the pane is the catalogue’s child')
  assert.match(page, /children\(q\.data \? read : null, goFolder, prefix\)/, 'the rows are null while the listing is unread or failed')
  assert.match(page, /main = \(rows, goFolder, prefix\) => \(\s*<Glance/)
  // «Nothing open» is the line of a base the session is not given alone.
  assert.match(page, /else if \(!given\)\s*main = \(\s*<div className="doc-placeholder">/)
  assert.equal((page.match(/Nothing open/g) || []).length, 1, 'arrival at a base that is given is a way in')
  // What it reads: the record and the base’s own five changes — routes the console already asks.
  assert.match(page, /useFetch\('\/api\/admin\/bundles', refreshKey\)/)
  assert.match(page, /`\/api\/admin\/changes\?newest&limit=\$\{GLANCE_CHANGES\}&bundle=\$\{enc\(slug\)\}`/)
  assert.equal(page.match(/const GLANCE_CHANGES = (\d+)/)[1], '5')
  assert.match(page, /lines=\{byType\(rows\)\}/)
  assert.match(page, /lines=\{byStatus\(rows, statusWord\)\}/)
  assert.match(page, /const folders = foldersOf\(rows \?\? \[\], prefix\)/, 'the folders are those under the prefix asked')
  assert.equal(page.match(/const GLANCE_FOLDERS = (\d+)/)[1], '12', 'the lines are cut at twelve, with the way to the rest')
  // The order of the pane: the record, the counts, the folders, the changes.
  const glance = page.slice(page.indexOf('function Glance('), page.indexOf('// Bundle is one bundle'))
  const order = ['aria-labelledby="glance-title"', 'glance-type-title', 'glance-folders-title', 'glance-changes-title'].map((id) => glance.indexOf(id))
  assert.ok(order.every((at) => at >= 0) && order.every((at, i) => i === 0 || at > order[i - 1]), 'the record, the counts, the folders, the changes')
  // A folder’s line is a button that sets the prefix; its depth is a class, never a style.
  assert.match(glance, /className="glance-folder"[\s\S]*?onClick=\{\(\) => goFolder\(f\.prefix\)\}/)
  assert.match(glance, /goFolder\(''\)/, 'the way back to the whole base')
  assert.doesNotMatch(glance, /\sstyle=/)
  // A read that failed is one line of its own, with the way to read it again.
  assert.match(glance, /\{record\.error && <Unread what="The record of the base"/)
  assert.match(glance, /\{changes\.error && <Unread what="The last changes"/)
  // A folder’s line is a target of 24px or more.
  assert.match(rule(css, '.glance-folder'), /min-height: 28px/)
  assert.match(rule(css, '.glance h3'), /text-transform: uppercase/)
})

test('a path in the review breaks between its segments alone: a segment is one line and scrolls inside its box, a source’s path too, and the list’s control is a class of its own', () => {
  const css = source('review.css')
  const jsx = source('review.jsx')
  assert.match(rule(css, '.rev-seg'), /white-space: nowrap/)
  assert.match(rule(css, '.rev-seg'), /overflow-x: auto/)
  assert.doesNotMatch(rule(css, '.rev-seg'), /display: grid/, 'the control’s grid is not a segment’s')
  assert.match(rule(css, '.rev-switch'), /display: grid/)
  // A source’s path in the list and in the dialog of a mark is drawn a segment a box, and the list cuts none of it.
  assert.doesNotMatch(rule(css, '.rev-sources li'), /overflow-wrap: anywhere/)
  const link = '<Link className="rev-path" to={`/browse/${enc(slug)}/${encPath(s.path)}`}>'
  const at = jsx.indexOf(link)
  assert.ok(at >= 0 && /^\s*\{pathSegments\(s\.path\)\}/.test(jsx.slice(at + link.length, at + link.length + 60)), 'a source’s path on a candidate is drawn a segment a box')
  assert.match(jsx, /<span className="rev-path">\{pathSegments\(s\.path\)\}<\/span>/)
  // A mark refused because a revision moved since the page was read (409) closes the dialog and reads the candidate again.
  assert.match(jsx, /e\.status === 409[\s\S]{0,80}onStale\(\)/)
  // A mark saved after one that was refused clears the conflict the page showed — that refusal alone: the
  // success handler keeps the failure of a clear (review-data.test.mjs tries what errorAfterMark answers).
  assert.match(jsx, /const marked = \(\) => \{[\s\S]{0,320}setMarkError\(errorAfterMark\)/)
  assert.match(jsx, /setMarkError\(refusedMark\(\)\)/, 'a refusal of a mark is told apart by refusedMark')
  assert.doesNotMatch(jsx, /setMarkError\(\{ status: 409/)
})

test('a document of «Growing fastest» keeps its path and its slug: the path breaks between its segments alone — under a name and as the name of a document without one —, a segment scrolls inside its box, and the base’s slug never breaks', () => {
  const css = source('pulse.css')
  const jsx = source('pulse.jsx')
  // A path is drawn as its segments in both places: under a title, and as the name where there is none — the class
  // `is-path` is on that name alone, and a title keeps a name that wraps inside its words.
  assert.match(jsx, /const pathSegments = \(p\) =>\s+String\(p \|\| ''\)\s+\.split\('\/'\)\s+\.map\(\(seg, i\) => \(\s+<Fragment key=\{i\}>\s+\{i > 0 && '\/'\}\s+<span className="pulse-seg">\{seg\}<\/span>/, 'the slash stands between the boxes, so a break is after it')
  assert.match(jsx, /<span className=\{r\.title \? 'pulse-doc-name' : 'pulse-doc-name is-path'\}>\s+\{r\.title \|\| pathSegments\(r\.path\)\}/, 'a document without a title is named by its path as its segments')
  assert.match(jsx, /\{r\.title && <span className="mono pulse-doc-path">\{pathSegments\(r\.path\)\}<\/span>\}/, 'and under a title the path is its segments')
  assert.doesNotMatch(jsx, /\{r\.path\}/, 'no path of a document is drawn as one text')
  // The path wraps nothing inside a segment, in both places; a title still does.
  assert.match(rule(css, '.pulse-doc-name'), /overflow-wrap: break-word/)
  assert.match(css, /\.pulse-doc-name\.is-path,\n\.pulse-doc-path \{\n  overflow-wrap: normal;\n  word-break: normal;\n\}/)
  const seg = rule(css, '.pulse-seg')
  assert.match(seg, /display: inline-block/, 'a segment is a box')
  assert.match(seg, /max-width: 100%/)
  assert.match(seg, /overflow-x: auto/, 'a wide one scrolls inside its box')
  assert.match(seg, /white-space: nowrap/, 'and nothing breaks inside it')
  assert.match(seg, /text-decoration: inherit/, 'the link’s underline reaches its segments')
  // The base’s slug is an identifier: one line, contained, in no rule that wraps a word.
  const slug = rule(css, '.pulse-doc-base')
  assert.match(slug, /white-space: nowrap/)
  assert.match(slug, /max-width: 100%/)
  assert.match(slug, /overflow-x: auto/)
  assert.doesNotMatch(slug, /overflow-wrap/)
  assert.doesNotMatch(css, /\.pulse-doc-path,\n\.pulse-doc-base/, 'the slug stands in no rule it shares with a path')
})

test('a card of the gallery is asked for when the session is given its base while the card is in view: the grant is in what re-runs the watch, and it is read before every read', () => {
  const jsx = source('gallery.jsx')
  const head = 'useEffect(() => watch(canvas.current, card.slug, index), '
  const at = jsx.indexOf(head)
  assert.ok(at >= 0, 'the canvas is watched by an effect')
  const from = at + head.length
  assert.equal(jsx.slice(from, jsx.indexOf(']', from) + 1), '[card.slug, index, failed, card.given]', 'a grant that moves watches the canvas again, and the observer tells at once whether the card is in view')
  // And nothing is asked of a base the session is not given — by a card that
  // comes into view or by a retry: both read the grant through the one function.
  assert.match(jsx, /seenRef\.current = \(slug, index\) => \{\n\s+if \(!mayAsk\(cards, slug, index\)\) return\n\s+setSt/)
  assert.match(jsx, /const retry = \(slug, index\) => \{\n\s+if \(!mayAsk\(cards, slug, index\)\) return\n\s+laid\.current\.delete\(slug\)/, 'a retry reads the grant before it clears the card and asks')
  // A card not given is never a failed one, whatever its last read did: no retry is offered where it could only ask for the base.
  assert.match(jsx, /const failed = card\.given && \(read\?\.status === 'failed' \|\| layout\?\.status === 'failed'\)/)
  assert.match(jsx, /\{failed && \(\s*<button type="button" className="btn btn-quiet gallery-retry"/)
})

test('a card of the gallery whose observation ends takes its waiting read out of the line, in both of watch’s branches — and the call is the one a card leaving the view makes', () => {
  const jsx = source('gallery.jsx')
  const at = jsx.indexOf('const watch = (element, slug, index) => {')
  assert.ok(at >= 0, 'watch is the gallery’s')
  const watch = jsx.slice(at, jsx.indexOf('\n  return (\n    <ul className="gallery"', at))
  // One call: unobserve tells nothing, so the end of an observation is what takes the read out.
  assert.match(watch, /const drop = \(\) => queue\.current\.drop\(slug\)\n/)
  assert.match(watch, /left: drop \}/, 'a card that leaves the view')
  // Without the observer the cleanup is that call alone; with it, the cleanup ends by it.
  assert.match(watch, /seenRef\.current\(slug, index\)\n\s+return drop\n/)
  assert.match(watch, /watcher\.current\?\.unobserve\(element\)\n\s+drop\(\)\n/)
})

test('a card of the gallery keeps its slug on one line — cut with an ellipsis, never broken — and its title, its line and what capsa answered wrap', () => {
  const css = source('map.css')
  const slug = rule(css, '.gallery-slug')
  assert.match(slug, /white-space: nowrap/)
  assert.match(slug, /overflow: hidden/)
  assert.match(slug, /text-overflow: ellipsis/)
  assert.doesNotMatch(slug, /overflow-wrap/)
  assert.match(css, /\.gallery-title,\n\.gallery-line,\n\.gallery-why \{\n  margin: 0 var\(--space-3\);\n  overflow-wrap: anywhere;\n\}/)
  assert.doesNotMatch(css, /\.gallery-slug,\n/, 'the slug stands in no rule that wraps')
})

test('the tour’s caption keeps its counts under a long title: the title is cut on a row of its own, the counts stand under it and wrap', () => {
  const css = source('map.css')
  const caption = rule(css, '.graph-caption')
  assert.match(caption, /overflow-wrap: anywhere/)
  assert.doesNotMatch(caption, /nowrap/, 'the caption itself clips nothing on one line')
  const title = rule(css, '.graph-caption strong')
  assert.match(title, /display: block/)
  assert.match(title, /white-space: nowrap/)
  assert.match(title, /text-overflow: ellipsis/)
  assert.match(title, /overflow: hidden/)
  assert.match(source('map.jsx'), /<p className="graph-caption" role="status">\s*<strong>\{stop\.title\}<\/strong> — \{stop\.line\}\s*<\/p>/, 'the counts follow the title as text of their own')
})

test('the legend’s key of a path is the accent’s dot: its rule stands after .map-key, whose ink won when it stood before', () => {
  const css = source('map.css')
  assert.match(rule(css, '.map-key-path'), /background: var\(--color-accent\)/)
  assert.ok(css.indexOf('\n.map-key-path {') > css.indexOf('\n.map-key {'), 'after the key’s own rule, of the same weight')
  assert.match(source('map.jsx'), /<span className="map-key map-key-path" aria-hidden="true" \/>/, 'the key is a .map-key with the path’s class beside')
})

test('a path’s caption is never wider than the page: a title wraps where it must, and a star without a title is its path — breaking between its segments alone, a wide one scrolling inside its own hop, which the caption never clips', () => {
  const css = source('map.css')
  // The run of the hops may be narrower than what it says: a flex item shrinks to the caption.
  const run = rule(css, '.map-path > span')
  assert.match(run, /min-width: 0/)
  assert.match(run, /max-width: 100%/)
  assert.match(rule(css, '.map-path-hop'), /overflow-wrap: anywhere/, 'a long title wraps')
  // A path breaks between its segments alone, as the reader’s does (.map-reader-path), and a wide one
  // scrolls inside the hop — the hop is the scroll container, so its own ring is cut by nothing.
  const path = rule(css, '.map-path-hop.is-path')
  assert.match(path, /max-width: 100%/)
  assert.match(path, /overflow-x: auto/)
  assert.match(path, /overflow-wrap: normal/)
  assert.match(path, /word-break: normal/)
  assert.doesNotMatch(rule(css, '.map-path'), /overflow/, 'the caption is no scroll container: a hop’s ring is whole')
  assert.match(source('map.jsx'), /const hopClass = \(star\) => `map-path-hop\$\{star\.title \? '' : ' is-path'\}`/, 'the class is the star’s: a path only where no title is')
  // A path is its segments, each a box that cannot break inside: the break stands after a slash alone, whatever rule
  // the browser has for a hyphen or a dot in a segment (measured in headless Chromium at 390, 2026-12-17).
  const seg = rule(css, '.map-path-seg')
  assert.match(seg, /display: inline-block/, 'a segment is a box')
  assert.match(seg, /white-space: nowrap/, 'and nothing breaks inside it')
  assert.match(seg, /text-decoration: inherit/, 'the hop’s underline reaches its segments: a decoration is not drawn in a box')
  const page = source('map.jsx')
  assert.match(page, /\{i > 0 && '\/'\}\s*<span className="map-path-seg">\{seg\}<\/span>/, 'the slash stands between the boxes, so a break is after it')
  assert.match(page, /const hopSaid = \(star\) => star\.title \|\| pathSegments\(star\.path\)/, 'a hop says the title, or the path as its segments')
  assert.match(page, /onClick=\{\(\) => openStar\(nodes\[toIndex\]\.path\)\}>\s*\{hopSaid\(nodes\[toIndex\]\)\}/, 'the second end of a path that was not found says its path as its segments too')
})

test('a title without a break wraps in the reader’s head, as it does in the caption: the heading may be narrower than what it says and the page is not widened (the head is no scroll container)', () => {
  const css = source('map.css')
  const head = rule(css, '.map-reader-head > h2')
  assert.match(head, /min-width: 0/)
  assert.match(head, /overflow-wrap: anywhere/)
  assert.doesNotMatch(rule(css, '.map-reader-head'), /overflow/, 'the head is no scroll container')
  assert.match(source('map.jsx'), /<h2 id="map-reader-title" tabIndex=\{-1\} ref=\{heading\}>/, 'the heading is the reader’s own')
})

test('a path cleared while the galaxy assembles takes no flight when the galaxy comes to rest', () => {
  const page = source('map.jsx')
  assert.match(page, /else pathFlight\.current = now\.path\.stars\n\s+\} else \{\n(?:\s+\/\/[^\n]*\n)+\s+pathFlight\.current = null\n\s+\}/, 'the flight queued is dropped with the path')
})

test('Esc in the «Path to» box closes its list and clears its query alone: the document’s handler leaves the box to its own', () => {
  assert.match(source('map.jsx'), /e\.key === 'Escape' && t !== findRef\.current && t !== toRef\.current/, 'the document’s Esc leaves the «Path to» box to its own handler')
})

test('«Turn» is disabled where the galaxy would not turn, and disabled it takes no hover colour', () => {
  const css = source('map.css')
  const disabled = rule(css, '.graph-controls button:disabled')
  assert.match(disabled, /opacity: 0\.55/, 'as a disabled .btn stands')
  assert.match(disabled, /cursor: not-allowed/)
  assert.match(css, /\.graph-controls button:not\(:disabled\):is\(:hover, :focus-visible\) \{/, 'the hover rule leaves a disabled button out')
  assert.match(source('map.jsx'), /<button type="button" aria-pressed=\{turn\.pressed\} disabled=\{!turn\.can\} onClick=\{\(\) => scene\.current\?\.turn\(\)\}>/, 'the page disables the button where the engine says the galaxy would not turn')
})

test('a select, a button and the label of a box are targets of 24px or more by one base rule, whatever class rules them — and a link in a sentence stays at its line’s height', () => {
  const css = source('styles.css')
  const design = readFileSync(new URL('../../DESIGN.md', import.meta.url), 'utf8')
  // The number is the console's rule: DESIGN.md names it, and the token carries it to the rules.
  assert.match(css, /--target-min: 24px;/)
  assert.match(design, /the targets 24px or more — a select, a button whatever its class, and the label of a checkbox's or a radio's box stand at it/)
  assert.match(design, /a link in a sentence is exempt at its line's height/)
  // The floor stands at the controls, a rule of neither colour scheme, and before the classes.
  const controls = css.indexOf('/* ---------- controls ---------- */')
  const floor = css.indexOf('\n:where(main select, main button) {')
  assert.ok(controls >= 0 && floor > controls && floor < css.indexOf('\n.btn {'), 'the floor stands at the controls, before the classes')
  const lastMedia = css.lastIndexOf('@media', floor)
  assert.ok(lastMedia < 0 || css.lastIndexOf('\n}\n', floor) > lastMedia, 'the floor stands outside every media query: both schemes read it')
  // A class's own min-height wins over the floor: the buttons stand as they did.
  assert.match(rule(css, ':where(main select, main button)'), /min-height: var\(--target-min\)/)
  assert.match(rule(css, '.btn'), /min-height: 38px/)
  assert.match(rule(css, '.btn-sm'), /min-height: 24px/)
  // What the sweep found under it — a window's select, the words of a row, a base's picker — carries no height of
  // its own: the floor is what they stand at.
  assert.doesNotMatch(rule(source('pulse.css'), '.pulse-window select'), /height/)
  assert.doesNotMatch(rule(source('misses.css'), 'button.miss-words'), /height/)
  assert.doesNotMatch(rule(source('misses.css'), '.cases-base'), /height/)
  // A box's label is the target, and the box is the browser's own: the base gives an input no height.
  const box = "input:is([type='checkbox'], [type='radio'])"
  const label = `:where(main label:has(> ${box}), main .field:has(> ${box}) > label)`
  assert.match(rule(css, label), /min-height: var\(--target-min\)/)
  assert.doesNotMatch(rule(css, ':where(main input, main select, main textarea, main button)'), /height/)
  assert.doesNotMatch(rule(css, '.check,\n.fields-row label'), /height/, 'the check’s label takes its height from the floor alone')
  // A link in a sentence is exempt: no height at its base.
  assert.doesNotMatch(rule(css, 'a'), /height/)
})
