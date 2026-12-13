// Every screen's first render, by four sessions — run by `npm test`. No gate
// renders a page: the build refuses no undeclared name, and the render that
// reaches it throws — the Board read a variable before its declaration, and
// the catalogue of a bundle called a function it did not import. Here every
// route of the console is rendered once for an administrator, an owner, a
// writer and a reader, through the server renderer: the first render alone (no
// effect runs, no answer of the server is in view), and a throw fails the
// test. The bundle is Vite's own build of a virtual entry, written under
// node_modules — where its bare imports resolve — and removed afterwards.
import assert from 'node:assert/strict'
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { build } from 'vite'

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

// Every login and slug below is invented for the test.
const ROUTES = ['/', '/search', '/browse', '/browse/notes', '/map', '/map/notes', '/hygiene', '/hygiene/notes', '/base', '/base/notes', '/review', '/review/notes', '/board', '/board/notes', '/logs', '/pulse', '/replay', '/replay/notes', '/journal', '/state', '/tokens', '/users', '/api', '/nope']
const SESSIONS = [
  ['an administrator', { login: 'ada', role: 'admin' }],
  ['an owner', { login: 'mia', role: 'user', bases: [{ slug: 'notes', level: 'owner' }] }],
  ['a writer', { login: 'cy', role: 'user', bases: [{ slug: 'notes', level: 'write' }] }],
  ['a reader', { login: 'bo', role: 'user', bases: [{ slug: 'notes', level: 'read' }] }],
]

// GLOBALS stands in for what a screen reads at its render — the address, the
// match of a media query, the document. It is a module of its own, imported
// first, so it stands before any source evaluates.
const GLOBALS = `
const media = { matches: false, addEventListener() {}, removeEventListener() {} }
globalThis.window = { location: { pathname: '/admin/', search: '', hash: '', host: 'console.example', origin: 'http://console.example' }, addEventListener() {}, removeEventListener() {}, matchMedia: () => media }
globalThis.document = { querySelector: () => null, visibilityState: 'visible', addEventListener() {}, removeEventListener() {}, documentElement: {} }
Object.defineProperty(globalThis, 'navigator', { value: { userAgent: 'render', language: 'en' }, configurable: true })
globalThis.history = { pushState() {}, replaceState() {} }
`
const ENTRY = `
import './globals.mjs'
import { createElement } from 'react'
import { renderToString } from 'react-dom/server'
import { Shell } from '../../src/shell.jsx'
import { MissList } from '../../src/misses.jsx'
import { Reader, Source, sourceAnswer, sourceKeys, sourceName, sourceView } from '../../src/reader.jsx'
export function misses(answer, onAsk) {
  return renderToString(createElement(MissList, { data: answer, onAsk }))
}
export function source(answer) {
  return renderToString(createElement(Source, { source: answer })).replaceAll('<!-- -->', '')
}
export const view = sourceView
export function reader(body) {
  return renderToString(createElement(Reader, { body, slug: 'notes', path: 'notes/plain' }))
}
export function readerTitled(body) {
  return renderToString(createElement(Reader, { body, slug: 'notes', path: 'notes/plain', title: 'Plain' }))
}
export const keys = sourceKeys
export const answer = sourceAnswer
export const nameOf = sourceName
export function render(me, route) {
  window.location.pathname = '/admin' + route
  return renderToString(createElement(Shell, { me, onSignOut() {}, route })).length
}
`

test('every screen renders for an administrator, an owner, a writer and a reader', async (t) => {
  // Under node_modules: the sources are hashed file by file and committed,
  // and a bare import of the bundle resolves from there.
  const dir = mkdtempSync(path.join(ui, 'node_modules', '.render-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  writeFileSync(path.join(dir, 'globals.mjs'), GLOBALS)
  writeFileSync(path.join(dir, 'entry.mjs'), ENTRY)
  const out = path.join(dir, 'out')
  await build({
    configFile: path.join(ui, 'vite.config.js'),
    root: ui,
    logLevel: 'silent',
    build: { ssr: path.join(dir, 'entry.mjs'), outDir: out, emptyOutDir: true, minify: false },
  })
  const file = readdirSync(out).find((name) => name.endsWith('.js') || name.endsWith('.mjs'))
  const { render } = await import(pathToFileURL(path.join(out, file)).href)
  let renders = 0
  for (const [who, me] of SESSIONS) {
    for (const route of ROUTES) {
      assert.ok(render(me, route) > 0, `${who}: ${route} renders`)
      renders++
    }
  }
  assert.equal(renders, SESSIONS.length * ROUTES.length)

  // What the agents asked and did not find: the three states of the list, as
  // Today's card and Search's block draw them. The words below are invented.
  const bundle = await import(pathToFileURL(path.join(out, file)).href)
  // The server renderer marks the joins of a sentence; they are not its words.
  const misses = (answer, onAsk) => bundle.misses(answer, onAsk).replaceAll('<!-- -->', '')
  // The counts are of searches: the first row was asked four times and the second once.
  const window = { days: 7, from: '2026-01-01T00:00:00Z', searches: 12, empty: 4, weak: 1, words: 2 }
  const none = misses({ ...window, searches: 0, empty: 0, weak: 0, rows: [] })
  assert.match(none, /No search of the agents in the last 7 days yet/)
  assert.doesNotMatch(none, /found something|Every one|asked/)
  const clean = misses({ ...window, empty: 0, weak: 0, rows: [] })
  assert.match(clean, /Every search of the last 7 days found something[^<]*12[^<]*of them/)
  assert.doesNotMatch(clean, /miss-words|asked/)
  const rows = misses({
    ...window,
    rows: [
      { query: 'when do the proofs have to be checked', bundle: 'guide', tool: 'memory_search', mode: 'hybrid', times: 4, results: 0, top_score: null, first_at: '2026-01-06T10:00:00Z', last_at: '2026-01-07T09:00:00Z' },
      { query: 'how to roll back a release', bundle: '', tool: 'memory_search', mode: 'fts', times: 1, results: 3, top_score: 1.5, low_confidence: true, first_at: '2026-01-06T10:00:00Z', last_at: '2026-01-07T09:00:00Z' },
    ],
  })
  assert.match(rows, /<p class="miss-counts"><span class="num">12<\/span> searches · <span class="num">5<\/span> with nothing or a weak answer<\/p>/)
  assert.match(rows, /<span class="miss-words"><a href="\/admin\/search">when do the proofs have to be checked<\/a><\/span>/)
  assert.match(rows, /<a href="\/admin\/browse\/guide" class="miss-bundle"><svg[\s\S]*?<\/svg>guide<\/a>/)
  assert.match(rows, /<span>asked <span class="num">4<\/span> times<\/span><span class="miss-outcome">found nothing<\/span>/)
  assert.match(rows, /<span class="miss-bundle">every base<\/span>/)
  assert.match(rows, /<span>asked <span class="num">1<\/span> time<\/span><span class="miss-outcome">a weak answer · 3 hits<\/span>/)
  // A base deleted after the search was logged is said so: the row is not of
  // every base, and it is no way to a catalogue.
  const gone = misses({ ...window, empty: 0, weak: 0, words: 1, rows: [{ query: 'roll back', bundle_gone: true, mode: 'fts', times: 1, results: 0, last_at: '2026-01-07T09:00:00Z' }] })
  assert.match(gone, /<span class="miss-bundle">a deleted base<\/span>/)
  assert.doesNotMatch(gone, /every base|href="\/admin\/browse\//)
  // Nothing of the page's own — a comment, a note of the code — is a row's text.
  assert.doesNotMatch(rows, /\/\//)
  // A row keeps no token's id, no hit and no latency: none is in the list.
  assert.doesNotMatch(rows, /token|latency|hits":"|top_score/)
  // With a row to run the words on the same screen, they are a button.
  const inline = misses({ ...window, rows: [{ query: 'roll back', bundle: 'guide', tool: 'memory_search', mode: 'fts', times: 2, results: 0, last_at: '2026-01-07T09:00:00Z' }] }, () => {})
  assert.match(inline, /<button type="button" class="miss-words">roll back<\/button>/)
  assert.doesNotMatch(inline, /href="\/admin\/search"/)
  // One search on the list: the sentence is the same in the singular.
  assert.match(misses({ ...window, empty: 0, weak: 1, words: 1, rows: [{ query: 'roll back', bundle: 'guide', mode: 'fts', times: 1, results: 2, low_confidence: true, last_at: '2026-01-07T09:00:00Z' }] }), /<span class="num">1<\/span> with nothing or a weak answer/)

  // A Document's original, as the reader draws it from an answer made up for
  // the test: the way to the source, and the facts the door of files answers.
  // The hash is made here, of a string of the test's own.
  const { createHash: hashOf } = await import('node:crypto')
  const doorSum = hashOf('sha256').update('a file of the test').digest('hex')
  const drawSource = (answer) => bundle.source(answer)
  const pdfSource = drawSource({ slug: 'notes', sha256: doorSum, reader: 'pdftotext', type: 'application/pdf', size: '526425', name: 'invoice.pdf', noText: false })
  const doorHref = `/api/admin/bundles/notes/files/${doorSum}`
  assert.match(pdfSource, /<section class="source" aria-labelledby="source-[A-Za-z0-9]+"><h3 id="source-[A-Za-z0-9]+" class="source-title">The original<\/h3>/)
  // A type a browser shows opens in a new tab, and is never saved by the link.
  assert.ok(pdfSource.includes(`<a class="link" href="${doorHref}" target="_blank" rel="noopener noreferrer">Open the original</a>`))
  assert.doesNotMatch(pdfSource, /download=/)
  assert.match(pdfSource, /opens in a new tab/)
  // The facts: the name, the bytes with their thousands apart, the type, the hash, the reader.
  for (const oneFact of ['<dt class="mono">name</dt><dd>invoice.pdf</dd>', '<dt class="mono">bytes</dt><dd class="fm-value">526,425</dd>', '<dt class="mono">type</dt><dd class="fm-value">application/pdf</dd>', `<dt class="mono">SHA-256</dt><dd class="fm-value">${doorSum}</dd>`, '<dt class="mono">read by</dt><dd>pdftotext</dd>']) {
    assert.ok(pdfSource.includes(oneFact), oneFact)
  }
  // No figure the door does not answer is drawn: no count of characters, no time.
  assert.doesNotMatch(pdfSource, /characters?|seconds?|\d+\.\d s/)
  assert.doesNotMatch(pdfSource, /No text was read/)
  // A type no browser shows in a tab — HTML, which would run under the console's
  // origin — is saved under the name the path gives it, and never opened.
  const htmlSource = drawSource({ slug: 'notes', sha256: doorSum, reader: 'process:html', type: 'text/html; charset=utf-8', size: '900', name: 'page.html', noText: false })
  assert.ok(htmlSource.includes(`<a class="link" href="${doorHref}" download="page.html">Open the original</a>`))
  assert.doesNotMatch(htmlSource, /target=|noopener/)
  assert.ok(htmlSource.includes('<dt class="mono">type</dt><dd class="fm-value">text/html; charset=utf-8</dd>'))
  // A picture: no text was read, and the line of the operator's OCR.
  const scanSource = drawSource({ slug: 'notes', sha256: doorSum, reader: '', type: 'image/png', size: '2048', name: 'scan.png', noText: true })
  assert.match(scanSource, /No text was read from this source/)
  assert.match(scanSource, /An OCR of the operator.s makes a Markdown file/)
  assert.ok(scanSource.includes(`<a class="link" href="${doorHref}" target="_blank" rel="noopener noreferrer">Open the original</a>`))
  assert.doesNotMatch(scanSource, /read by/)
  // A source the store does not hold: one sentence, and no way to it.
  const absentSource = drawSource({ slug: 'notes', sha256: doorSum, reader: 'pdftotext', missing: true })
  assert.match(absentSource, /^<section class="source" aria-labelledby="source-[A-Za-z0-9]+"><h3 id="source-[A-Za-z0-9]+" class="source-title">The original<\/h3><p class="help">The original is not stored here:[^<]*<\/p><\/section>$/)
  assert.doesNotMatch(absentSource, /<a |download=|<dl/)
  // The reader's own view of a door's answer. A source the store does not hold
  // — the door's 404 — has no type: it is given back as it stands, no name is
  // read from a type it has not, and the panel says the original is absent.
  const view = (answer, onRetry) => bundle.view(answer, 'notes', 'docs/invoice.md', 'text of the concept', onRetry)
  assert.equal(view(null), null)
  const absent = view({ sha256: doorSum, reader: 'pdftotext', missing: true })
  assert.equal(absent.missing, true)
  assert.equal(absent.name, undefined)
  assert.equal(bundle.source(absent), absentSource)
  // A door that failed once the concept was read — its 500 — is said in the
  // panel's words with the status and the detail, and asks again; no fact of
  // a source is drawn, and the concept's body is the reader's still.
  const retry = () => {}
  const failed = view({ sha256: doorSum, reader: 'pdftotext', failed: { status: 500, detail: 'the store did not answer' } }, retry)
  assert.equal(failed.onRetry, retry)
  const failedSource = drawSource(failed)
  assert.match(failedSource, /^<section class="source" aria-labelledby="source-[A-Za-z0-9]+"><h3 id="source-[A-Za-z0-9]+" class="source-title">The original<\/h3>/)
  assert.match(failedSource, /The original was not read\./)
  assert.match(failedSource, /<strong>capsa answered 500\.<\/strong> the store did not answer/)
  assert.match(failedSource, /Try again<\/button>/)
  assert.doesNotMatch(failedSource, /<a |download=|<dl|not stored here/)
  // A request that reached no server is said the same way.
  const unreachedSource = drawSource(view({ sha256: doorSum, failed: { status: 0, detail: 'The server may be down, or the tunnel closed.' } }))
  assert.match(unreachedSource, /<strong>capsa did not answer\.<\/strong> The server may be down, or the tunnel closed\./)
  // A source that stands keeps its facts and asks nothing again.
  const standing = view({ sha256: doorSum, reader: 'pdftotext', type: 'application/pdf', size: '526425' }, retry)
  assert.equal(standing.name, 'invoice.pdf')
  assert.equal(standing.onRetry, undefined)
  // The two keys of a frontmatter, and the name a saved original takes.
  assert.deepEqual(bundle.keys(`type: Document\nstatus: stable\nx-capsa-source-sha256: ${doorSum}\nx-capsa-source-reader: pdftotext\n`), { sha256: doorSum, reader: 'pdftotext' })
  assert.equal(bundle.keys(`type: Note\nx-capsa-source-sha256: ${doorSum}\n`), null)
  assert.equal(bundle.keys(`type: Document\nx-capsa-source-sha256: ${doorSum.slice(1)}\n`), null)
  assert.equal(bundle.keys(`type: Document\n  x-capsa-source-sha256: ${doorSum}\n`), null)
  // The keys are read as the server reads a frontmatter: a quoted key, a value
  // with a comment after it and a quoted value find the same Document — the
  // reader read them as text alone, and a Document the server takes drew no
  // original. A # inside quotes is a character, and the hash is still checked.
  assert.deepEqual(bundle.keys(`"type": Document\n"x-capsa-source-sha256": ${doorSum} # the sum\n'x-capsa-source-reader': "pdftotext #1" # who\n`), { sha256: doorSum, reader: 'pdftotext #1' })
  assert.deepEqual(bundle.keys(`type: Document # a note\nx-capsa-source-sha256: '${doorSum}'\n`), { sha256: doorSum, reader: '' })
  assert.equal(bundle.keys(`"type": Note # not one\nx-capsa-source-sha256: ${doorSum}\n`), null)
  assert.equal(bundle.keys(`type: Document\nx-capsa-source-sha256: ${doorSum.slice(1)} # a short one\n`), null)
  // What the door's answer says of a source: the facts of one that stands, the
  // type and the size its headers give; missing for a 404; the door's own
  // error, with its status and detail, for every other refusal.
  assert.deepEqual(bundle.answer({ ok: true, status: 200, type: 'application/pdf', length: '526425', error: null }), { type: 'application/pdf', size: '526425' })
  assert.deepEqual(bundle.answer({ ok: false, status: 404, type: null, length: null, error: { status: 404, detail: 'No file.' } }), { missing: true })
  assert.deepEqual(bundle.answer({ ok: false, status: 500, type: null, length: null, error: { status: 500, detail: 'HTTP 500.' } }), { failed: { status: 500, detail: 'HTTP 500.' } })
  // One table, a type a reader takes to an extension; a type of the door as it
  // comes — with its parameter, in any case — is the same type; and any other
  // is .bin: never the stem alone, which no program knows how to open.
  for (const [type, ext] of [
    ['application/pdf', 'pdf'],
    ['application/vnd.openxmlformats-officedocument.wordprocessingml.document', 'docx'],
    ['application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', 'xlsx'],
    ['text/html', 'html'],
    ['image/png', 'png'],
    ['image/jpeg', 'jpg'],
    ['image/gif', 'gif'],
    ['image/webp', 'webp'],
    ['text/plain', 'txt'],
  ]) {
    assert.equal(bundle.nameOf('docs/invoice.md', type), `invoice.${ext}`, type)
    assert.equal(bundle.nameOf('docs/invoice.md', `${type.toUpperCase()}; charset=utf-8`), `invoice.${ext}`, type)
  }
  assert.equal(bundle.nameOf('docs/invoice', 'application/vnd.unknown'), 'invoice.bin')
  assert.equal(bundle.nameOf('docs/invoice', ''), 'invoice.bin')
  assert.equal(bundle.nameOf('', ''), 'source.bin')
  // A concept that is not a Document is the reader as it was: the body alone,
  // with its table of contents when two headings earn one, and nothing before.
  assert.equal(bundle.reader('Hello.'), '<div class="reader"><p>Hello.</p></div>')
  const twoHeadings = bundle.readerTitled('## One\n\ntext\n\n## Two\n\nmore\n')
  assert.ok(twoHeadings.startsWith('<div class="reader-grid"><nav class="toc"'), twoHeadings)
  assert.doesNotMatch(twoHeadings, /source|Open the original/)
  // Nothing of it is an inline style: the policy has no unsafe-inline.
  for (const html of [pdfSource, htmlSource, scanSource, absentSource, failedSource, unreachedSource, twoHeadings]) assert.doesNotMatch(html, /\sstyle=/)
  // The concept is the page's read, once: both pages hand the reader the
  // frontmatter they read with the body, and the reader sends one request of
  // its own — the door of files, through api.js's probe, which tells the
  // session what a 401, a 403 or a 404 means. It reads no concept and calls no
  // fetch of its own: before, every open of a reader read the concept again,
  // a note without a source alike, and a 401 of the door left a session open.
  const source = (name) => readFileSync(path.join(ui, 'src', name), 'utf8')
  for (const page of ['browse.jsx', 'map.jsx']) assert.ok(source(page).includes('<Reader body={file.body} frontmatter={file.frontmatter} '), page)
  const readerSource = source('reader.jsx')
  assert.doesNotMatch(readerSource, /api\.get\(|\bfetch\(/)
  assert.match(readerSource, /probe\(`\$\{base\}\/files\/\$\{keys\.sha256\}`\)/)
})
