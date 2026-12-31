// Every screen's first render, by four sessions — run by `npm test`. No gate
// renders a page: the build refuses no undeclared name, and the render that
// reaches it throws — the Board read a variable before its declaration, and
// the catalogue of a bundle called a function it did not import. Here every
// route of the console is rendered once for an administrator, an owner, a
// writer and a reader, through the server renderer: the first render alone (no
// effect runs, no answer of the server is in view), and a throw fails the
// test. The Board's table is rendered too, with a board made up for the test
// and the props the Board passes it: a route's first render is the Board's
// loading, so the rows are reached by no route — the table read a name it did
// not import, and the page was blank on the stand while this file was green.
// The bundle is Vite's own build of a virtual entry, written under
// node_modules — where its bare imports resolve — and removed afterwards.
import assert from 'node:assert/strict'
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { build } from 'vite'
import { merge } from '../src/board-data.js'
import { ENGINE } from '../src/replay-flat.js'
import { agentModel, applyEvent, buildReplay, frameAt, newFrame, NO_AGENT } from '../src/replay-data.js'

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

// Every login and slug below is invented for the test.
const ROUTES = ['/', '/search', '/browse', '/browse/notes', '/browse/notes/howto/run', '/browse/notes/howto/run?curator=1', '/map', '/map/notes', '/tree', '/tree/notes', '/tree/notes?prefix=deploy&depth=3', '/tree/notes?after=guides%2F', '/tree/%FF', '/hygiene', '/hygiene/notes', '/hygiene/notes/duplicates', '/base', '/base/notes', '/review', '/review/notes', '/trash', '/trash/notes', '/files', '/files/notes', '/reads', '/reads/notes', '/reads/notes?by=token', '/reads/notes?by=document&path=deploy/run', '/eval', '/eval/notes', '/eval/notes?result=regressed', '/board', '/board/notes', '/board?view=table', '/board/notes?view=table', '/logs', '/pulse', '/replay', '/replay/notes', '/journal', '/state', '/tokens', '/users', '/plugins', '/api', '/nope']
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
import { DaysStandOut, Freshness, Growing, growthWords, perCent, QueriesByDay, staleWords, Timeline } from '../../src/pulse.jsx'
export { growthWords }
import BoardTable, { ViewControl } from '../../src/board-table.jsx'
import { queryOf } from '../../src/board-table.js'
import { MissList } from '../../src/misses.jsx'
import { ExpiredLeasesCard, NewDocumentsCard, StaleCard, Trend } from '../../src/home-widgets.jsx'
import { Overview } from '../../src/home.jsx'
import { Card as GalleryCard } from '../../src/gallery.jsx'
import { Row as JournalRow } from '../../src/journal.jsx'
import { Row as TrashRow } from '../../src/trash.jsx'
import { Hit } from '../../src/search.jsx'
import { browseTo } from '../../src/reader.jsx'
import { InspectSwitch } from '../../src/inspect.jsx'
import { setInspect } from '../../src/inspect.js'
import { addressOf, routeOf } from '../../src/router.jsx'
import { drawMap, FallbackLine } from '../../src/map.jsx'
import AskCard from '../../src/replay-ask.jsx'
import { agentModel, askOf, buildReplay, fetchedOf, frameAt, searchLanded, searchOnStage } from '../../src/replay-data.js'
import { AgentSelect, Caption, Controls, Hover, ReplayFallback, SceneSelect, figuresOf } from '../../src/replay.jsx'
import { ReplayExport } from '../../src/replay-export.jsx'
export { FLAT_SCENE, choseScene, stageOf } from '../../src/replay-flat.js'
import { Reader, Source, sourceAnswer, sourceName, sourceView } from '../../src/reader.jsx'
import { CuratorBar, MassBar, MassDialog } from '../../src/browse.jsx'
import { nextOf } from '../../src/curator-data.js'
import * as walker from '../../src/walker.js'
export { nextOf, walker }
export { sessionDue, REREAD_MS } from '../../src/app.jsx'
export function misses(answer, onAsk, underCounts) {
  return renderToString(createElement(MissList, { data: answer, onAsk, underCounts }))
}
// A trend's line as an element, for the slot under the counts of the misses' card.
export function trendSlot(pair) {
  return createElement(Trend, { pair })
}
// A card under the open work, as Today draws it from a read's state; no effect runs.
export function newDocuments(data, admin = true, error = null, trends) {
  return renderToString(createElement(NewDocumentsCard, { data, admin, error, trends, again() {} })).replaceAll('<!-- -->', '')
}
// A trend's line as Home draws it under a number; the overview with the trends' numbers beside its figures.
export function trendLine(pair) {
  return renderToString(createElement(Trend, { pair })).replaceAll('<!-- -->', '')
}
export function overview(trends) {
  const bundles = [{ slug: 'notes', concepts: 5, links: 2, chunks: 4, indexed: 4 }, { slug: 'ops', concepts: 3, links: 1, chunks: 2, indexed: 1 }]
  return renderToString(createElement(Overview, { status: { data: { bundles, chunks_total: 6, chunks_indexed: 5 } }, live: {}, rows: bundles, trends })).replaceAll('<!-- -->', '')
}
export function expiredLeases(q) {
  return renderToString(createElement(ExpiredLeasesCard, { q })).replaceAll('<!-- -->', '')
}
export function staleCard(q) {
  return renderToString(createElement(StaleCard, { q })).replaceAll('<!-- -->', '')
}
// A row of the Journal, as the screen draws it; no effect runs.
export function journalRow(row) {
  return renderToString(createElement(JournalRow, { row })).replaceAll('<!-- -->', '')
}
// A row of the Trash, as the screen draws it for a session that may restore (may) or may not; no effect runs.
export function trashRow(row, may = true) {
  return renderToString(createElement(TrashRow, { slug: 'notes', row, may, onRestored() {} })).replaceAll('<!-- -->', '')
}
// A card of the gallery with the read and the layout the test gives it; no effect runs.
export function galleryCard(read, layout, given = true) {
  return renderToString(
    createElement(GalleryCard, { card: { slug: 'notes', title: 'The notes', given }, index: 0, watch: () => () => {}, onRetry() {}, read, layout }),
  ).replaceAll('<!-- -->', '')
}
// A hit of the Search, as the screen draws it for the query that ran — and, given, for an answer whose read of
// the counters failed; no effect runs.
export function hit(hit, query, unavailable = false) {
  return renderToString(createElement(Hit, { hit, place: 1, query, onMore() {}, unavailable })).replaceAll('<!-- -->', '')
}
export function source(answer) {
  return renderToString(createElement(Source, { source: answer })).replaceAll('<!-- -->', '')
}
export const view = sourceView
export const link = browseTo
export const address = addressOf
export const route = routeOf
export function reader(body) {
  return renderToString(createElement(Reader, { body, slug: 'notes', path: 'notes/plain' }))
}
export function readerTitled(body) {
  return renderToString(createElement(Reader, { body, slug: 'notes', path: 'notes/plain', title: 'Plain' }))
}
export const answer = sourceAnswer
// The switch «Inspect», as a page draws it with the switch on or off; the state is the page's memory, so it is put back.
export function inspectSwitch(on) {
  setInspect(on)
  const html = renderToString(createElement(InspectSwitch))
  setInspect(false)
  return html.replaceAll('<!-- -->', '')
}
export const nameOf = sourceName
export function render(me, route) {
  const [pathname, search = ''] = route.split('?')
  window.location.pathname = '/admin' + pathname
  window.location.search = search
  return renderToString(createElement(Shell, { me, onSignOut() {}, route: pathname })).length
}
export function rendered(me, route) {
  const [pathname, search = ''] = route.split('?')
  window.location.pathname = '/admin' + pathname
  window.location.search = search
  return renderToString(createElement(Shell, { me, onSignOut() {}, route: pathname })).replaceAll('<!-- -->', '')
}
export function curatorBar(props) {
  return renderToString(createElement(CuratorBar, { onWritten() {}, ...props })).replaceAll('<!-- -->', '')
}
export function massBar(props) {
  return renderToString(createElement(MassBar, { onMass() {}, onResume() {}, onClear() {}, ...props })).replaceAll('<!-- -->', '')
}
// The mass's dialog as it stands while it asks, while its requests go, at a stop and at the end; no effect runs.
export function massDialog(props) {
  return renderToString(createElement(MassDialog, { onClose() {}, onConfirm() {}, onContinue() {}, ...props })).replaceAll('<!-- -->', '')
}
export function freshness(props) {
  return renderToString(createElement(Freshness, props)).replaceAll('<!-- -->', '')
}
export function growing(props) {
  return renderToString(createElement(Growing, props)).replaceAll('<!-- -->', '')
}
// «Days that stand out» on Pulse, the block rendered alone with what its ask answers; no effect runs.
export function standOut(props) {
  return renderToString(createElement(DaysStandOut, props)).replaceAll('<!-- -->', '')
}
// The timeline of a window of 35 days that ends on 2026-12-19, one kind, a day at 312 and the others at 10 —
// with the days whose cells carry a ring, or without.
export function timeline(marked) {
  const days = Array.from({ length: 35 }, (_, i) => new Date(Date.UTC(2026, 11, 19) - (34 - i) * 86400000).toISOString().slice(0, 10))
  const counts = { kinds: ['concept.put'], days: days.map((day, i) => ({ day, kinds: { 'concept.put': i === 32 ? 312 : 10 }, total: i === 32 ? 312 : 10 })), rows: 652, cut: false }
  return renderToString(createElement(Timeline, { counts, day: null, onDay() {}, marked }))
}
// «The queries by day» over a week that ends on 2026-12-19, a day at 44 empty — with the days that carry a tick;
// with a cut the walk stopped inside the third day, and the two before it are outside the count.
export function byDayMarked(marked, cut = false) {
  const days = Array.from({ length: 7 }, (_, i) => new Date(Date.UTC(2026, 11, 19) - (6 - i) * 86400000).toISOString().slice(0, 10))
  const answer = { from: days[0], days: days.map((day, i) => ({ day, queries: 60, empty: i === 5 ? 44 : 0, p50_ms: 10, p95_ms: 20 })), bundles: [], tokens: [], rows: 420, cut, oldest: cut ? days[2] : undefined }
  return renderToString(createElement(QueriesByDay, { n: 7, day: null, onDay() {}, answer, marked })).replaceAll('<!-- -->', '')
}
export { perCent, staleWords }
export function control(view) {
  return renderToString(createElement(ViewControl, { view, onView() {} })).replaceAll('<!-- -->', '')
}
export function table(route, board, props = {}) {
  const search = route.slice(route.indexOf('?') + 1)
  window.location.pathname = '/admin' + route.slice(0, route.indexOf('?'))
  window.location.search = search
  return renderToString(
    createElement(BoardTable, {
      board,
      query: queryOf(search),
      onQuery() {},
      keysId: 'keys',
      sortId: 'sort',
      writable: () => true,
      moving: () => false,
      onChoose() {},
      onMore() {},
      catalogue: '/browse/notes?type=Task',
      handle: { current: null },
      stuck: [],
      ...props,
    }),
  ).replaceAll('<!-- -->', '')
}
export const draw = drawMap
export function fallback(reason) {
  return renderToString(createElement(FallbackLine, { reason }))
}
export function replayFallback(reason) {
  return renderToString(createElement(ReplayFallback, { reason }))
}
export function caption(props) {
  return renderToString(createElement(Caption, props)).replaceAll('<!-- -->', '')
}
export function replayFigures(frame) {
  return figuresOf(frame)
}
// The ask card of a search, as the screen draws it for the search and the frame of the clock: a row is «fetched» whose read has landed. No effect runs.
export function askCard(slug, model, search, frame) {
  const ask = askOf(model, search)
  return renderToString(createElement(AskCard, { slug, model, ask, fetched: fetchedOf(ask, frame) })).replaceAll('<!-- -->', '')
}
export const askModel = buildReplay
export const searchStage = searchOnStage
export const searchLandedAt = searchLanded
export const agentOf = agentModel
export function agentSelect(props) {
  return renderToString(createElement(AgentSelect, props)).replaceAll('<!-- -->', '')
}
export function sceneSelect(props) {
  return renderToString(createElement(SceneSelect, props)).replaceAll('<!-- -->', '')
}
export function replayExport(props) {
  return renderToString(createElement(ReplayExport, props))
}
export function hover(props) {
  return renderToString(createElement(Hover, props)).replaceAll('<!-- -->', '')
}
export function controls(props) {
  return renderToString(createElement(Controls, { slug: 'notes', at: null, ...props })).replaceAll('<!-- -->', '')
}
import { BellButton, Panel } from '../../src/notifications.jsx'
// The bell at a count, and its panel over a centre the test makes up; no effect runs.
export function bell(count, open = false) {
  return renderToString(createElement(BellButton, { count, open })).replaceAll('<!-- -->', '')
}
export function panel(props) {
  return renderToString(createElement(Panel, { seen: () => false, onRetry() {}, onClose() {}, onMarkAll() {}, ...props })).replaceAll('<!-- -->', '')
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

  // «Freshness» on Pulse — the block rendered alone with the props its loader
  // passes it: with numbers, with no document, refused, and loading. The bases
  // and the counts below are invented for the test.
  const freshDrawn = bundle.freshness({
    answer: { documents: 412, stale: 37, malformed: 2, share: 0.0898, bases_total: 2,
      bases: [{ slug: 'notes', title: 'Notes', documents: 400, stale: 35, malformed: 2, share: 0.0875 }, { slug: 'ops', title: 'Ops', documents: 12, stale: 2, share: 0.1667 }] },
  })
  assert.match(freshDrawn, /Freshness/)
  assert.match(freshDrawn, /9%/) // the share as a percentage
  assert.match(freshDrawn, /37 of 412 documents past their stale_after, 2 unreadable/)
  assert.match(freshDrawn, /role="img" aria-label="37 of 412 documents past their stale_after, 2 unreadable"/)
  assert.match(freshDrawn, /class="pulse-bar-stale"/)
  assert.match(freshDrawn, /href="\/admin\/browse\/notes"/, "a base's row is a link to its Browse")
  assert.match(freshDrawn, /Notes/, 'the name over its path')
  assert.match(freshDrawn, /8.8%/, "a base's share, one decimal at the most")
  assert.doesNotMatch(freshDrawn, /not listed/, 'every base with a document is named')
  const freshEmpty = bundle.freshness({ answer: { documents: 0, stale: 0, malformed: 0, share: null, bases: [], bases_total: 0 } })
  assert.match(freshEmpty, /No document to measure\./)
  assert.doesNotMatch(freshEmpty, /pulse-bar/, 'no bar with no document')
  assert.doesNotMatch(freshEmpty, /NaN|undefined|null/, 'no share is guessed')
  const freshCut = bundle.freshness({ answer: { documents: 30, stale: 3, malformed: 0, share: 0.1, bases_total: 3,
    bases: [{ slug: 'a', title: 'A', documents: 10, stale: 1, share: 0.1 }, { slug: 'b', title: 'B', documents: 10, stale: 1, share: 0.1 }] } })
  assert.match(freshCut, /1 more bundle is not listed\./)
  const refusedFreshness = bundle.freshness({ error: { status: 403, detail: 'no' } })
  assert.match(refusedFreshness, /capsa answered 403 for the freshness: no/)
  assert.match(bundle.freshness({}), /The freshness is asked of capsa\./)
  assert.equal(bundle.perCent(0.5), '50%')
  assert.equal(bundle.perCent(0.0898), '9%')
  assert.equal(bundle.staleWords({ stale: 37, documents: 412, malformed: 0 }), '37 of 412 documents past their stale_after')

  // What the block's loader asks of the server, read in its source: the first
  // render of the page is its loading, so no render reaches the request. The
  // block asks once, when it mounts, and takes no refresh of its own — the
  // page's Refresh shows the loading, which unmounts the block, and mounts it
  // again when the counts are back; an ask of its own under the same click is
  // a second one, its answer dropped under the loading.
  const pulse = readFileSync(path.join(ui, 'src', 'pulse.jsx'), 'utf8')
  const loader = pulse.slice(pulse.indexOf('export function FreshnessBlock('), pulse.indexOf('export default function PulseScreen('))
  assert.match(loader, /useEffect\(\(\) => \{[\s\S]*api\.get\('\/api\/admin\/pulse\/freshness\?inspect=true'\)[\s\S]*\}, \[\]\)/)
  assert.doesNotMatch(loader, /refresh/)
  assert.match(pulse, /<FreshnessBlock \/>\n/)

  // «Growing fastest» on Pulse — the block rendered alone with what its ask answers, for each session as the
  // screens above are: with a ratio, new in the last closed week, a week before that is not measured; not
  // ready; ready and nothing. The block takes nothing of the session, and its words are the same four times.
  // The rows are invented, in the route's order; the page computes nothing and dresses no ratio against nothing.
  const weeks = { last: '2026-12-07', before: '2026-11-30' }
  const grew = { ready: true, rows: [
    { bundle: 'ops', path: 'run/on-call', title: 'On call', reads_last_week: 31, reads_week_before: 12, growth: 2.6, new: false, weeks },
    { bundle: 'notes', path: 'notes/trail-head', title: '', reads_last_week: 7, reads_week_before: null, growth: null, new: true, weeks },
    { bundle: 'ops', path: 'run/deploy', title: 'Deploy', reads_last_week: 5.5, reads_week_before: null, growth: null, new: false, weeks },
  ] }
  for (const [who] of SESSIONS) {
    const drawn = bundle.growing({ answer: grew })
    assert.match(drawn, /<h2 id="pulse-growing-h">Growing fastest<\/h2>/)
    assert.match(drawn, /Reads of the week of <time dateTime="2026-12-07">Mon 7 Dec<\/time> against the week before; a document stands here from five reads\./)
    assert.equal((drawn.match(/class="pulse-growing-row"/g) || []).length, 3, `${who}: a row a document, in the route's order`)
    assert.match(drawn, /<a href="\/admin\/browse\/ops\/run\/on-call" class="pulse-doc">/, 'a row is a link to its document in Browse')
    assert.match(drawn, /<span class="pulse-doc-name">On call<\/span><span class="mono pulse-doc-path"><span class="pulse-doc-seg">run<\/span>\/<span class="pulse-doc-seg">on-call<\/span><\/span><span class="pulse-doc-base">ops<\/span>/, 'the name over its path — a segment a box — and the base under them')
    assert.match(drawn, /<span class="num pulse-doc-reads">31 reads against 12 \(×2\.6\)<\/span>/)
    assert.match(drawn, /<span class="pulse-doc-name"><span class="pulse-doc-seg">notes<\/span>\/<span class="pulse-doc-seg">trail-head<\/span><\/span><span class="pulse-doc-base">notes<\/span>/, 'a document without a title is named by its path, once — its segments as boxes')
    assert.match(drawn, /<span class="num pulse-doc-reads">7 reads, new in the last closed week<\/span>/)
    assert.match(drawn, /<span class="num pulse-doc-reads">5\.5 reads; the week before is not measured<\/span>/)
    assert.doesNotMatch(drawn, /NaN|undefined|null|Infinity/, 'no ratio is dressed against nothing')
    const notReady = bundle.growing({ answer: { ready: false, reason: 'two closed weeks are needed', rows: [] } })
    assert.match(notReady, /class="state" role="status">Two closed weeks are needed\./)
    assert.doesNotMatch(notReady, /pulse-growing-list/)
    const nothing = bundle.growing({ answer: { ready: true, rows: [] } })
    assert.match(nothing, /class="state" role="status">No document was read five times in the last closed week\./)
    assert.equal((nothing.match(/class="state"/g) || []).length, 1, `${who}: one line, and no list`)
    assert.doesNotMatch(nothing, /pulse-growing-list/)
  }
  assert.match(bundle.growing({ error: { status: 403, detail: 'no' } }), /capsa answered 403 for the growth: no/)
  assert.match(bundle.growing({ error: { status: 0, detail: 'away' } }), /capsa did not answer\. away/)
  assert.match(bundle.growing({}), /The growth is asked of capsa\./)
  assert.equal(bundle.growthWords({ reads_last_week: 6, reads_week_before: 4, growth: 1.5 }), '6 reads against 4 (×1.5)')
  assert.equal(bundle.growthWords({ reads_last_week: 6, reads_week_before: 0, growth: null, new: true }), '6 reads, new in the last closed week')
  assert.equal(bundle.growthWords({ reads_last_week: 6, reads_week_before: null, growth: null, new: false }), '6 reads; the week before is not measured')
  // The growth rows draw a path as the Journal does (DESIGN.md: a path breaks between its segments and never
  // inside one, a slug never breaks): the helper is one definition both pages import, a segment cuts no
  // character and is contained when wider than the row, and the base's slug scrolls inside its box.
  const pulseCss = readFileSync(path.join(ui, 'src', 'pulse.css'), 'utf8')
  assert.match(pulseCss, /\.pulse-doc-path \{\n  overflow-wrap: normal;\n  word-break: normal;\n/)
  assert.match(pulseCss, /\.pulse-doc-seg \{\n  display: inline-block;\n  max-width: 100%;\n  overflow-x: auto;\n  white-space: nowrap;\n/)
  assert.match(pulseCss, /\.pulse-doc-base \{\n  overflow-x: auto;\n  white-space: nowrap;\n/)
  const shared = readFileSync(path.join(ui, 'src', 'path-segments.jsx'), 'utf8')
  assert.equal((shared.match(/export function pathSegments\(/g) || []).length, 1, 'the helper is defined once')
  for (const page of ['journal.jsx', 'pulse.jsx']) {
    const source = readFileSync(path.join(ui, 'src', page), 'utf8')
    assert.match(source, /import \{ pathSegments \} from '\.\/path-segments\.jsx'/, `${page}: the helper is imported`)
    assert.doesNotMatch(source, /const pathSegments/, `${page}: no definition of its own`)
  }
  const growingLoader = pulse.slice(pulse.indexOf('export function GrowingBlock('), pulse.indexOf('export default function PulseScreen('))
  assert.match(growingLoader, /useEffect\(\(\) => \{[\s\S]*api\.get\('\/api\/admin\/pulse\/growth\?inspect=true'\)[\s\S]*\}, \[\]\)/)
  assert.doesNotMatch(growingLoader, /refresh/)
  assert.match(pulse, /<FreshnessBlock \/>\n\n[\s\S]*<GrowingBlock \/>\n/, 'under the freshness, the fifth block')

  // «Days that stand out» on Pulse — the block rendered alone with what its ask answers, for each session as the
  // screens above are: with two lines, with none, with a window too short; refused and loading. The block takes
  // nothing of the session, and its words are the same four times. The counts below are invented.
  const stood = { days: 35, weeks_before: 4, from: '2026-11-15', judged: true, writes: [{ day: '2026-12-17', count: 312, mean: 41, growth: 7.6 }], misses: [{ day: '2026-12-18', count: 44, mean: 0, growth: null }], cut: { writes: false, misses: false } }
  for (const [who] of SESSIONS) {
    const two = bundle.standOut({ found: stood })
    assert.match(two, /<h2 id="pulse-stand-out-h">Days that stand out<\/h2>/)
    assert.match(two, /role="status">Writes — Thu 17 Dec: 312 against a mean of 41 \(7\.6×\)<\/p>/)
    assert.match(two, /role="status">Misses — Fri 18 Dec: 44, none the four weeks before<\/p>/)
    assert.equal((two.match(/role="status"/g) || []).length, 2, `${who}: a line a series`)
    assert.doesNotMatch(two, /score|probability|anomaly rate|trend/, 'no other figure is named')
    const none = bundle.standOut({ found: { ...stood, writes: [], misses: [] } })
    assert.match(none, /role="status">No day stands out against the four weeks before\./)
    assert.equal((none.match(/role="status"/g) || []).length, 1, `${who}: nothing standing out is one line`)
    const tooShort = bundle.standOut({ found: { ...stood, judged: false, writes: [], misses: [] } })
    assert.match(tooShort, /role="status">Four weeks before are needed to judge a week\./)
    assert.doesNotMatch(tooShort, /no day stands out|not judged/)
  }
  // One series with a day and one without is a line each: the one without says so, and a walk that was cut too.
  const oneSeries = bundle.standOut({ found: { ...stood, misses: [] } })
  assert.match(oneSeries, /role="status">Misses — no day stands out against the four weeks before<\/p>/)
  assert.equal((oneSeries.match(/role="status"/g) || []).length, 2)
  const cutSeries = bundle.standOut({ found: { ...stood, misses: [], cut: { writes: false, misses: true } } })
  assert.match(cutSeries, /role="status">Misses — not judged: the window holds more searches than capsa read<\/p>/)
  assert.match(bundle.standOut({ error: { status: 403, detail: 'no' } }), /capsa answered 403 for the pulse: no/)
  assert.match(bundle.standOut({ error: { status: 0, detail: 'away' } }), /capsa did not answer\. away/)
  const asking = bundle.standOut({})
  assert.match(asking, /role="status">The four weeks before are asked of capsa\./)
  assert.doesNotMatch(asking, /pulse-ring|pulse-mark|undefined|null|NaN/)

  // The ring on the cell of the day that stands out and on no other; none without a day marked, and none on a
  // timeline that marks nothing — the Logs screen's.
  const ringed = bundle.timeline(new Set(['2026-12-17']))
  assert.equal((ringed.match(/<span class="pulse-ring" aria-hidden="true"><\/span>/g) || []).length, 1)
  assert.equal((ringed.match(/pulse-cell-stands/g) || []).length, 1)
  assert.match(ringed, /title="2026-12-17: 312 concept\.put"><span class="pulse-ring" aria-hidden="true"><\/span><\/span>/, 'the ring is inside the cell of that day, after its bar')
  assert.equal((ringed.match(/class="pulse-cell /g) || []).length, 35, 'a cell a day, as before')
  assert.doesNotMatch(bundle.timeline(new Set()), /pulse-ring|pulse-cell-stands/)
  assert.doesNotMatch(bundle.timeline(undefined), /pulse-ring|pulse-cell-stands/)
  // The tick on the point of the day that stands out — at its place on the day line — and on no other.
  const ticked = bundle.byDayMarked(new Set(['2026-12-18']))
  assert.equal((ticked.match(/pulse-mark/g) || []).length, 1)
  assert.match(ticked, /<line class="pulse-mark" aria-hidden="true" x1="522.4" x2="522.4" y1="54" y2="66"><\/line>/)
  assert.doesNotMatch(bundle.byDayMarked(new Set()), /pulse-mark/)
  // A day outside the count has no point on the line, and carries no tick though it is marked.
  assert.equal((bundle.byDayMarked(new Set(['2026-12-14', '2026-12-18']), true).match(/pulse-mark/g) || []).length, 1)
  assert.equal((bundle.byDayMarked(new Set(['2026-12-14', '2026-12-18']), true).match(/pulse-mark/g) || []).length, 1)

  // What the page asks of the server for the block, read in its source: the first render of the page is its
  // loading, so no render reaches the request. The window is the rule's own — 35 days, apart from the page's —
  // and the ask follows the page's Refresh; the marks are the block's days, and no others.
  const standOutLoader = pulse.slice(pulse.indexOf('// useStandOut asks'), pulse.indexOf('// Freshness is the block'))
  assert.match(standOutLoader, /api\.get\(`\/api\/admin\/pulse\?days=\$\{ANOMALY_DAYS\}`\)/)
  assert.match(standOutLoader, /\}, \[again\]\)/)
  assert.match(pulse, /<Timeline counts=\{changes\} day=\{day\} onDay=\{setDay\} marked=\{rings\} \/>/)
  assert.match(pulse, /answer=\{byServer && hours\.days \? hours : null\} marked=\{ticks\} \/>/)
  assert.match(pulse, /<DaysStandOut found=\{found\} error=\{stand\.error\} \/>/)

  // The rail after a turn on the Plugins screen. The shell's read of the
  // session (app.jsx, `reread`) is asked by api.js with what brought it: a
  // page's own ask — sessionChanged, after a write that can move the session —
  // is read at once, however recent the last read was; a refusal's response
  // keeps the window of five seconds.
  assert.equal(bundle.REREAD_MS, 5000)
  const now = 1_800_000_000_000
  for (const ago of [0, 1, 4_999]) {
    assert.equal(bundle.sessionDue(now - ago, now, true), true, `a forced ask reads the session: the last read was ${ago} ms ago`)
    assert.equal(bundle.sessionDue(now - ago, now, false), false, `an unforced ask keeps the rule: the last read was ${ago} ms ago`)
  }
  for (const ago of [5_000, 60_000]) {
    assert.equal(bundle.sessionDue(now - ago, now, false), true, `the window has passed: ${ago} ms ago`)
  }
  // The shell tells them apart as api.js hands them over: null is a page's
  // own ask, a refusal's response anything else; the tab shown again keeps
  // the window.
  const app = readFileSync(path.join(ui, 'src', 'app.jsx'), 'utf8')
  assert.match(app, /sessionDue\(read\.current, Date\.now\(\), asked === null\)/)
  assert.match(app, /onForbidden\(reread\)/)
  assert.match(app, /visibilityState === 'visible'\) reread\(true\)/)

  // The switch from the 3D view back to the flat Map. A browser that gives no
  // WebGL 2 is told so in a line, and the flat Map is painted on a canvas of
  // its own: the canvas the 3D view drew on gives no second context, and a
  // paint that finds none asks for nothing and throws nothing.
  assert.match(bundle.fallback('webgl'), /The graph needs WebGL 2, which this browser does not give; the flat map is drawn instead\./)
  assert.match(bundle.fallback('lost'), /The graphics context was lost; the flat map is drawn instead\./)
  assert.match(bundle.fallback('chunk'), /The graph could not be loaded; the flat map is drawn instead\./)
  assert.equal(bundle.fallback(null), '')
  // A row of the Journal: a call that read one concept shows the path of the concept in the
  // column of the call, a way to the concept — the bundle and each segment of the path encoded
  // on its own — under the call's name. The names, the paths and the actors below are invented.
  const oneCall = (extra) => ({ seq: 7, at: '2026-12-15T19:00:00Z', kind: 'tool', name: 'memory_get', actor: 'agent', bundle: 'notes', status: 'answered', ms: 12, ...extra })
  const withTarget = bundle.journalRow(oneCall({ target: 'notes/dir/one' }))
  assert.match(withTarget, /<td class="mono journal-name">memory_get<a href="\/admin\/browse\/notes\/dir\/one" class="journal-target"><span class="journal-seg">dir<\/span>\/<span class="journal-seg">one<\/span><\/a><\/td>/)
  // A route's call is the same, and a path with a space and a letter outside ASCII reaches the concept
  // as each segment's own.
  const byRoute = bundle.journalRow(oneCall({ kind: 'api', name: 'GET /api/v1/bundles/{slug}/concepts/{path}', status: '404', target: 'notes/a b/два' }))
  assert.match(byRoute, /<td class="mono journal-name">GET \/api\/v1\/bundles\/\{slug\}\/concepts\/\{path\}<a href="\/admin\/browse\/notes\/a%20b\/%D0%B4%D0%B2%D0%B0" class="journal-target"><span class="journal-seg">a b<\/span>\/<span class="journal-seg">два<\/span><\/a><\/td>/)
  // A key ending in `.md` — a concept whose file is `one.md.md` — comes back as itself: the link names
  // the file's address, the router's route stays the key, and a read names it so. An ordinary key's
  // link and reads are as they stand.
  assert.match(bundle.journalRow(oneCall({ target: 'notes/one.md' })), /href="\/admin\/browse\/notes\/one\.md\.md" class="journal-target"><span class="journal-seg">one\.md<\/span>/)
  assert.equal(bundle.link('notes', 'one.md'), '/browse/notes/one.md.md')
  assert.equal(bundle.link('notes', 'dir/one'), '/browse/notes/dir/one')
  assert.equal(bundle.link('notes', 'a.md/one'), '/browse/notes/a.md/one')
  assert.equal(bundle.route('/admin' + bundle.link('notes', 'one.md')), '/browse/notes/one.md')
  assert.equal(bundle.route('/admin' + bundle.link('notes', 'dir/one')), '/browse/notes/dir/one')
  assert.equal(bundle.address('one.md'), 'one.md.md')
  assert.equal(bundle.address('dir/one'), 'dir/one')
  assert.equal(`/api/admin/bundles/notes/concepts/${bundle.address('one.md')}`, '/api/admin/bundles/notes/concepts/one.md.md')
  // The path is text nodes, a segment a box: markup in what came is escaped, never an element.
  assert.match(bundle.journalRow(oneCall({ target: 'notes/<b>one' })), /class="journal-target"><span class="journal-seg">&lt;b&gt;one<\/span><\/a>/)
  // A call that read none — a search, a write — and a key that is not one show the name alone:
  // nothing of a target is in the cell. The bundle's own way is the Base column's still.
  for (const [name, extra] of [
    ['memory_search', {}],
    ['memory_put', { status: 'refused' }],
    ['memory_get', { target: '' }],
    ['memory_get', { target: 'notes' }],
  ]) {
    const without = bundle.journalRow(oneCall({ name, ...extra }))
    assert.match(without, new RegExp(`<td class="mono journal-name">${name}</td>`), `${name}: the name alone`)
    assert.doesNotMatch(without, /journal-target/)
    assert.match(without, /<td class="mono"><a href="\/admin\/browse\/notes">notes<\/a><\/td>/)
  }
  // The target is a line of its own under the name, as wide as its text: the rest of the cell is
  // not the link's. A path breaks between its segments alone: a segment is a box that wraps
  // nothing and is contained when wider than the cell, and the target cuts no character.
  const journalCss = readFileSync(path.join(ui, 'src', 'journal.css'), 'utf8')
  assert.match(journalCss, /\.journal-target \{\n  display: block;\n  width: fit-content;\n  max-width: 100%;\n/)
  assert.doesNotMatch(journalCss, /overflow-wrap: anywhere/)
  assert.match(journalCss, /\.journal-seg \{\n  display: inline-block;\n  max-width: 100%;\n  overflow-x: auto;\n  white-space: nowrap;\n/)
  assert.match(readFileSync(path.join(ui, 'src', 'styles.css'), 'utf8'), /\.table-wrap \{\n  overflow-x: auto;/)
  // Nothing of it is an inline style: the policy has no unsafe-inline.
  for (const html of [withTarget, byRoute]) assert.doesNotMatch(html, /\sstyle=/)
  // The Replay's own line for the same three: its field is the still's, and the
  // line says so — never the flat Map's.
  assert.match(bundle.replayFallback('webgl'), /The engine needs WebGL 2, which this browser does not give; the still’s field is drawn instead\./)
  assert.match(bundle.replayFallback('lost'), /The graphics context was lost; the still’s field is drawn instead\./)
  assert.match(bundle.replayFallback('chunk'), /The engine could not be loaded; the still’s field is drawn instead\./)
  assert.equal(bundle.replayFallback(null), '')
  // The Replay's canvases read their tokens through a context: starPaint takes
  // the context and reads its canvas. A canvas handed where a context is read
  // threw in an effect at the route's load, and the page was blank on a stand
  // while no test mounts a page.
  const replay = readFileSync(path.join(ui, 'src', 'replay.jsx'), 'utf8')
  const handed = [...replay.matchAll(/starPaint\(((?:[^()]|\([^()]*\))*)\)/g)].map((m) => m[1])
  assert.ok(handed.length >= 2, 'the still and the ring make their paint')
  // The still's painter has its context already; the ring's canvas is asked for one.
  assert.deepEqual(handed, ['ctx', 'canvas.getContext(\'2d\')'], 'starPaint is given a context, never a canvas')
  // The figures over the stage are the frame's, read as the canvas's name reads
  // them — one reading of one frame, in the render that draws the scrubber.
  // A delete reaches no figure: it is a write undone, and the hollow stands for it.
  assert.deepEqual(bundle.replayFigures(null), { writes: 0, searches: 0, reads: 0, empty: 0 })
  const stepped = newFrame({ nodes: [{ path: 'notes/a' }, { path: 'notes/b' }] })
  applyEvent({}, stepped, { kind: 'write', star: 0, version: 2 })
  assert.deepEqual(bundle.replayFigures(stepped), { writes: 1, searches: 0, reads: 0, empty: 0 })
  applyEvent({}, stepped, { kind: 'delete', star: 1 })
  assert.deepEqual(bundle.replayFigures(stepped), { writes: 1, searches: 0, reads: 0, empty: 0 }, 'a delete is in no figure')
  applyEvent({}, stepped, { kind: 'search', results: 2 })
  applyEvent({}, stepped, { kind: 'search', results: 0 })
  assert.deepEqual(bundle.replayFigures(stepped), { writes: 1, searches: 2, reads: 0, empty: 1 })
  assert.equal(bundle.replayFigures(stepped), stepped.counts, 'the figures are the frame\u2019s own counts, not a copy')
  // A read is a figure of its own, REQUESTS, beside WRITES and SEARCHES: no write and no search.
  applyEvent({}, stepped, { kind: 'read', star: 0 })
  assert.deepEqual(bundle.replayFigures(stepped), { writes: 1, searches: 2, reads: 1, empty: 1 })
  assert.equal((replay.match(/figuresOf\(frame\)/g) || []).length, 1)
  assert.match(replay, /\$\{figures\.writes\} writes, \$\{figures\.reads\} requests, \$\{figures\.searches\} searches/)
  assert.match(replay, /<Figure term="Writes" value=\{figures\.writes\} \/>/)
  assert.match(replay, /<Figure term="Requests" value=\{figures\.reads\} \/>/)
  // The event in words over the stage: a document asked for, a read along a link, a search again
  // refined — from identifiers alone, and a search says what was asked.
  const rpWalk = {
    events: [
      { kind: 'read', actor: 0, star: 0, path: 'notes/run', at: '2026-12-01T10:00:00Z', query: 'not kept' },
      { kind: 'read', actor: 0, star: 1, path: 'notes/print', hop: { from: 0 }, at: '2026-12-01T10:00:20Z', query: 'not kept' },
      { kind: 'search', actor: 0, mode: 'hybrid', results: 2, refined: { of: 2, shared: [0] }, at: '2026-12-01T10:01:00Z', query: 'not kept' },
    ],
    nodes: [
      { path: 'notes/run', title: 'Getting started' },
      { path: 'notes/print', title: '' },
    ],
    actors: [{ name: 'alpha' }],
    born: new Int32Array([0]),
  }
  const words = [0, 1, 2].map((k) => bundle.caption({ model: rpWalk, k, ended: false, counts: stepped.counts }))
  assert.match(words[0], /^<p class="replay-caption"><strong>Asked for<\/strong><span class="mono">Getting started<\/span> · alpha · <time /)
  assert.match(words[1], /<strong>Read<\/strong><span class="mono">notes\/print — linked to Getting started<\/span> · alpha · <time /)
  assert.match(words[2], /^<p class="replay-caption"><strong>Searched again, refined<\/strong><span class="replay-ask-said">«not kept»<\/span><span class="mono">word and vector · 2 answered<\/span> · alpha · <time /)
  assert.match(bundle.caption({ model: rpWalk, k: -1, ended: false, counts: stepped.counts }), /^<p class="replay-caption is-start">Nothing replayed yet — the memory as the window opens\. Play, or step to the first event\.<\/p>$/, 'before the first event the caption says that nothing is replayed yet')
  // The line says where the event stands in the window: the third of the window's events is 3 / n.
  assert.ok(words.every((w, k) => w.endsWith(` · ${k + 1} / ${rpWalk.events.length}</p>`)), `the event's place in the window: ${words[0].slice(-40)}`)
  assert.doesNotMatch(words.slice(0, 2).join(' '), /not kept/, 'a read says no ask')
  // The ask card: a search on stage shows what was asked — the whole text as a text node, and in the title, cut at
  // two lines —, and on a line of its own the mode's word (never the log's own), how many were answered, by whom and
  // when; under them the documents by title and id, each a link to Browse with the path as segments while the link
  // graph holds the concept and it is not deleted. The rows whose read has landed are «fetched»; a read of another
  // walk marks nothing, and a hit the link graph does not hold is its path alone, marked, without a link.
  const node = (path, title) => ({ path, type: 'Concept', title, status: 'stable', trust_tier: '', chunks: 1, version: 1 })
  const askRead = (seq, at, token_id, target) => ({ seq, at, token_id, kind: 'api', name: 'memory_get', bundle: 'notes', target, status: '200', ms: 1 })
  const rpAsk = bundle.askModel({
    slug: 'notes',
    bundleId: 'id-notes',
    days: 0,
    graph: { nodes: [node('run', 'Getting started'), node('print', '')], links: [], truncated: false },
    changes: { rows: [], cut: false },
    queries: { rows: [{ id: 5, created_at: '2026-12-01T10:01:00Z', tool: 'memory_search', query: 'an invented <ask> & nothing more', mode: 'fts', results: 3, bundle: 'id-notes', token_id: 't-alpha', hits: ['notes/print', 'notes/run', 'notes/vanished'] }], cut: false },
    journal: { rows: [askRead(1, '2026-12-01T10:01:20Z', 't-alpha', 'notes/run'), askRead(2, '2026-12-01T10:01:40Z', 't-beta', 'notes/print')], cut: false },
    tokens: [{ id: 't-alpha', name: 'alpha' }, { id: 't-beta', name: 'beta' }],
    now: Date.parse('2026-12-08T12:00:00Z'),
  })
  const doc = (rank, title, path, extra = '') => `<li${extra}><span class="num replay-ask-rank">${rank}</span><a href="/admin/browse/notes/${path}" class="replay-ask-doc"><span class="replay-ask-title">${title}</span><span class="mono"><span class="replay-ask-seg">${path}</span></span></a>${extra ? '<span class="replay-ask-marks"><span class="replay-ask-mark">fetched</span></span>' : ''}</li>`
  const card0 = bundle.askCard('notes', rpAsk, 0, frameAt(rpAsk, 0))
  assert.match(card0, /^<section class="replay-ask" aria-label="The search on stage"><p class="replay-ask-head"><span class="replay-ask-q" title="an invented &lt;ask&gt; &amp; nothing more"><strong>Asked<\/strong> an invented &lt;ask&gt; &amp; nothing more<\/span><span class="replay-ask-meta"><span class="mono">word · 3 answered<\/span> · alpha · <time /)
  assert.match(card0, new RegExp(`^.*<ol class="replay-ask-list">${doc(1, 'print', 'print')}${doc(2, 'Getting started', 'run')}<li><span class="num replay-ask-rank">3</span><span class="replay-ask-doc"><span class="replay-ask-title"></span><span class="mono"><span class="replay-ask-seg">vanished</span></span></span><span class="replay-ask-marks"><span class="replay-ask-mark">not in the graph</span></span></li></ol>`))
  assert.doesNotMatch(card0, /fetched|fts|style=|replay-ask-more/)
  const card1 = bundle.askCard('notes', rpAsk, 0, frameAt(rpAsk, 1))
  assert.ok(card1.indexOf(doc(2, 'Getting started', 'run', ' class="is-fetched"')) > 0 && card1.indexOf(doc(1, 'print', 'print')) > 0, 'the walk\u2019s read marks its document fetched; another walk\u2019s read marks nothing')
  assert.equal((card1.match(/>fetched</g) || []).length, 1)
  // A document asked for and then deleted says both, its marks together; a ghost links nothing.
  const rpGone = bundle.askModel({
    slug: 'notes',
    bundleId: 'id-notes',
    days: 0,
    graph: { nodes: [{ ...node('ghost', 'Was here'), type: 'gone', ghost: true }], links: [], truncated: false },
    changes: { rows: [], cut: false },
    queries: { rows: [{ id: 6, created_at: '2026-12-01T10:02:00Z', tool: 'memory_search', query: 'an invented ask', mode: 'vector', results: 1, bundle: 'id-notes', token_id: 't-alpha', hits: ['notes/ghost'] }], cut: false },
    journal: { rows: [askRead(3, '2026-12-01T10:02:20Z', 't-alpha', 'notes/ghost')], cut: false },
    tokens: [{ id: 't-alpha', name: 'alpha' }],
    now: Date.parse('2026-12-08T12:00:00Z'),
  })
  const cardGone = bundle.askCard('notes', rpGone, 0, frameAt(rpGone, 1))
  assert.match(cardGone, /<span class="mono">vector · 1 answered<\/span>/)
  assert.match(cardGone, /<li class="is-fetched"><span class="num replay-ask-rank">1<\/span><span class="replay-ask-doc"><span class="replay-ask-title">Was here<\/span><span class="mono"><span class="replay-ask-seg">ghost<\/span><\/span><\/span><span class="replay-ask-marks"><span class="replay-ask-mark">fetched<\/span><span class="replay-ask-mark">deleted<\/span><\/span><\/li><\/ol>/)
  assert.doesNotMatch(cardGone, /<a /)
  // The rule of the page: the search on stage is the latest search at or before the event that landed in its walk.
  assert.deepEqual([0, 1, 2, 3].map((k) => bundle.searchStage(rpAsk, k)), [0, 0, -1, 0])
  // At the end of the window the selector is given the end, so the last search's card stays beside the summary.
  assert.deepEqual([bundle.searchLandedAt(rpAsk, 2, false), bundle.searchLandedAt(rpAsk, 2, true)], [-1, 0])
  // With one agent chosen the card is that agent's alone, by the same rule over its own events: another agent's
  // search and read between its search and its read are not on its stage, its own read fetches, the other agent's read
  // of the same document marks nothing, and at the end the agent's last card stays beside the summary.
  const rpTwo = bundle.askModel({
    slug: 'notes',
    bundleId: 'id-notes',
    days: 0,
    graph: { nodes: [node('run', 'Getting started'), node('print', '')], links: [], truncated: false },
    changes: { rows: [], cut: false },
    queries: {
      rows: [
        { id: 7, created_at: '2026-12-01T10:01:00Z', tool: 'memory_search', query: 'an invented ask', mode: 'fts', results: 2, bundle: 'id-notes', token_id: 't-alpha', hits: ['notes/run', 'notes/print'] },
        { id: 8, created_at: '2026-12-01T10:01:30Z', tool: 'memory_search', query: 'a second invented ask', mode: 'fts', results: 1, bundle: 'id-notes', token_id: 't-beta', hits: ['notes/run'] },
      ],
      cut: false,
    },
    journal: { rows: [askRead(4, '2026-12-01T10:02:00Z', 't-alpha', 'notes/run'), askRead(5, '2026-12-01T10:02:10Z', 't-beta', 'notes/run')], cut: false },
    tokens: [
      { id: 't-alpha', name: 'alpha' },
      { id: 't-beta', name: 'beta' },
    ],
    now: Date.parse('2026-12-08T12:00:00Z'),
  })
  assert.deepEqual([0, 1, 2, 3].map((k) => bundle.searchStage(rpTwo, k)), [0, 1, 0, 1], 'with all agents each search is on stage at its walk’s events')
  const rpAlpha = bundle.agentOf(rpTwo, 'alpha')
  const cardAlpha = bundle.askCard('notes', rpAlpha, bundle.searchLandedAt(rpAlpha, 1, true), frameAt(rpAlpha, 1))
  assert.match(cardAlpha, /<strong>Asked<\/strong> an invented ask<\/span>/, 'the chosen agent\u2019s ask, never the other\u2019s')
  assert.match(cardAlpha, / · alpha · /)
  assert.doesNotMatch(cardAlpha, /beta|second invented/)
  assert.equal(cardAlpha.match(/is-fetched/g).length, 1, 'the agent\u2019s own read fetches its row; the other agent\u2019s read of nothing of its')
  assert.match(cardAlpha, /<li class="is-fetched"><span class="num replay-ask-rank">1<\/span>/, 'the first row, run, is the fetched one')
  assert.deepEqual([0, 1].map((k) => bundle.searchStage(rpAlpha, k)), [0, 0])
  const rpBeta = bundle.agentOf(rpTwo, 'beta')
  const cardBeta = bundle.askCard('notes', rpBeta, bundle.searchLandedAt(rpBeta, 1, true), frameAt(rpBeta, 1))
  assert.match(cardBeta, /<strong>Asked<\/strong> a second invented ask<\/span>/)
  assert.match(cardBeta, / · beta · /)
  assert.doesNotMatch(cardBeta, /alpha/)
  assert.equal(cardBeta.match(/is-fetched/g).length, 1, 'beta\u2019s own read fetches its one row')
  assert.equal(cardBeta.match(/replay-ask-doc/g).length, 1, 'one hit: print, alpha\u2019s second document, is not of beta\u2019s ask')
  // The ask is cut at two lines with an ellipsis — the whole text is in the title —, and the line under it never
  // breaks a time in two.
  const askCss = readFileSync(path.join(ui, 'src', 'replay.css'), 'utf8')
  assert.match(askCss, /\.replay-ask-q \{\n  display: -webkit-box;\n  -webkit-box-orient: vertical;\n  -webkit-line-clamp: 2;\n  overflow: hidden;\n/)
  assert.match(askCss, /\.replay-ask-meta \{\n  display: block;\n\}/)
  assert.match(askCss, /\.replay-ask-meta \.when \{\n  white-space: nowrap;\n\}/)
  // A journal row reaches the model by its key alone: its call's name, status and actor are never read.
  const model_ = readFileSync(path.join(ui, 'src', 'replay-data.js'), 'utf8')
  const fromRow = model_.indexOf('for (const r of reads.rows')
  const journalLoop = model_.slice(fromRow, model_.indexOf('const key = (e) =>', fromRow))
  assert.ok(fromRow > 0 && journalLoop.includes('targetsOf(r)'))
  assert.doesNotMatch(journalLoop, /r\.(name|status|actor|kind|ms|seq_[a-z]+)/)
  // The keys are read by the one reader of the Journal page: every document a call read, and the target where
  // the row is of the shape before the list — nothing else of the row.
  const pageData = readFileSync(path.join(ui, 'src', 'journal-data.js'), 'utf8')
  const keysReader = pageData.slice(pageData.indexOf('export function targetsOf'), pageData.indexOf('export function outcomeOf'))
  assert.match(keysReader, /row\.targets/)
  assert.match(keysReader, /row\.target/)
  assert.doesNotMatch(keysReader, /row\.(name|status|actor|kind|ms|seq_[a-z]+)/)
  // The walks are listed under the events: an agent, its span, its searches, its documents, its hops and its refined asks.
  assert.match(replay, /<table className="table replay-walks">/)
  for (const word of ['Agent', 'From', 'To', 'Searches', 'Documents', 'Hops', 'Refined asks']) assert.match(replay, new RegExp(`<th scope="col"[^>]*>\\s*${word}\\s*</th>`))
  assert.match(replay, /\{w\.searches\}<\/td>\s*<td className="num">\{w\.reads\}<\/td>\s*<td className="num">\{w\.hops\}<\/td>\s*<td className="num">\{w\.refined\}<\/td>/)
  // In a browser the figures follow the frame: the clock's announce flushes the render where the step stands. A
  // render React may choose to defer stands behind a busy thread, and the stage — painted by the clock — ran ahead of
  // the strip beside it. Inside the loop a render's wake is the loop's own: no second loop begins beside the first.
  assert.match(replay, /flushSync\(\(\) => setStamp\(\(n\) => n \+ 1\)\)/)
  // The rest of the tree is held at a step: the rows that stay, the walks and the help paragraph are memo components
  // under React's shallow compare, and the walks and the opened star's lines are made for what they depend on alone —
  // a render flushed at an event renders the strip's figures, the scrubber and the caption, and no list again.
  for (const name of ['EventRow', 'WalksTable', 'ReplayHelp']) assert.match(replay, new RegExp(`const ${name} = memo\\(function ${name}\\(`))
  assert.match(replay, /const walks = useMemo\(/)
  assert.match(replay, /const lines = useMemo\(/)
  // The actors' ring is painted when one of its own inputs changes — its box, its actors, the mark under the pointer,
  // the scheme, and the event the frame stands after, whose actor it rings — and never because a render stood: each
  // paint after a commit read the page's style again.
  assert.match(replay, /\}, \[ring, actors, under, box, model, schemeTick, clock0\.frame\.event\]\)/)
  assert.match(replay, /current: clock0\.frame\.event >= 0 && model\.events\[clock0\.frame\.event\] \? model\.events\[clock0\.frame\.event\]\.actor : -1/)
  // The stage's legend and the list's current row; the lines and the ring's current actor are the frame's own answer.
  assert.match(replay, /<ul className="replay-legend" aria-label="What the stage draws">/)
  // A hit's swatch is a ring in the page's foreground — the theme's ink, never the player's blue, which on the page's ground in light
  // mode is too faint for a thin line and reads as the scrubber's searches — and the text says that on the stage the ring is the
  // document's own colour.
  assert.match(replay, /<i className="is-hit" aria-hidden="true" \/>\s+A search\u2019s hit \u2014 ringed in its document\u2019s colour/)
  const legendCss = askCss.slice(askCss.indexOf('.replay-legend {'))
  assert.match(legendCss, /\.replay-legend \.is-hit \{ width: 9px; height: 9px; margin-right: calc\(var\(--space-2\) \+ 9px\); border: 2px solid var\(--color-fg\); border-radius: 50% \}/)
  assert.doesNotMatch(legendCss, /replay-blue/, 'the legend spends the page\u2019s inks alone')
  assert.match(replay, /<tr className=\{current \? 'is-current' : undefined\} aria-current=\{current \? 'step' : undefined\}>/)
  assert.match(replay, /current=\{i === listed\.length - 1\}/)
  // The list ends at the event that landed last — the frame's own record, as the ring's actor and the search's card do — and never at the
  // count of the events the frame took: a row that lands at once steps the count while a write's comet is in flight, and by the count
  // the list marked the write. The time beside the scrubber and the canvas's name are that event's; the count keys the centre's marks alone.
  assert.match(replay, /const landed = frame \? frame\.event : -1\n\s+const at = landed >= 0 \? events\[landed\]\.at : null\n\s+const listed = listedEvents\(events, landed, LISTED\)/)
  assert.match(replay, /<EventRow key=\{landed - listed\.length \+ 1 \+ i\} /)
  assert.match(replay, /after event \$\{landed \+ 1\} of /)
  assert.equal((replay.match(/clock\.applied/g) || []).length, 2, 'the count of the events taken keys the centre\u2019s marks alone')
  assert.match(replay, /ringPaint\.current = null\n\s+if \(field\.current\) field\.current\.poster = null\n\s+setSchemeTick\(\(t\) => t \+ 1\)/)
  // The clock's play is written into its record at every change, in one place: the engine reads it there — it makes
  // its effects' programs in a frame at rest alone (graph3d/engine.js: warmDue) — and reads it again in the frame
  // it draws, so a play begun after that frame was asked for is seen.
  assert.match(replay, /const play = \(on\) => \{\s*C\.playing = on\s*E\.playing = on \? 1 : 0\s*\}/)
  assert.equal((replay.match(/C\.playing = /g) || []).length, 1, 'the play is written in one place alone')
  assert.equal((replay.match(/\bplay\(false\)/g) || []).length, 4, 'the end, a step, a scrub and a hidden tab stand the clock')
  assert.equal((replay.match(/\bplay\(!C\.playing\)/g) || []).length, 1, 'the control turns the play')
  // A frame at rest holds the lights of the event it stands after: the rule is read at every step, and at a pause, a scrub and a
  // hidden tab — the places the clock comes to rest, where no step may follow. A still light marks the stars a frame at rest
  // holds, whatever the motion's setting: the landing's own lights fade by the clock.
  assert.match(replay, /const settle = \(\) => \{\s*const hold = lightsHeld\(C\.playing, reduced\)/)
  assert.equal((replay.match(/\bsettle\(\)/g) || []).length, 4, 'a step, a pause, a scrub and a hidden tab settle the lights')
  assert.match(replay, /if \(at === NEVER\) \{\s*if \(keep\) E\.lit\[i\] = 1/)
  assert.doesNotMatch(replay, /if \(reduced\) \{\s*if \(keep\) E\.lit\[i\] = 1/, 'a still light is not the reduced motion\'s alone')
  assert.equal((replay.match(/setStamp\(/g) || []).length, 1, 'the stamp is asked for in announce alone')
  assert.match(replay, /if \(C\.inside\) \{\s*C\.again = true\s*return\s*\}/)
  // The Replay's controls at the cinematic pace: three speeds — half the pace,
  // the pace and four times it — each named by its events a second, and the
  // window's length in words under them; «Follow» beside «Turn» on the engine.
  const rpClock = { playing: false, k: -1, speed: 1, turning: false, followOn: false, prev() {}, next() {}, toggle() {}, turn() {}, setSpeed() {}, follow() {} }
  const rpOnEngine = { reduced: false, engine: true, pressed: false, can: true, fit() {} }
  const rpControls = bundle.controls({ clock: rpClock, events: new Array(53).fill(0), ...rpOnEngine })
  assert.match(rpControls, /aria-pressed="false">Follow<\/button>/)
  assert.ok(rpControls.indexOf('Fit</button>') < rpControls.indexOf('Follow</button>') && rpControls.indexOf('Follow</button>') < rpControls.indexOf('Turn</button>'), 'beside Turn')
  assert.equal((rpControls.match(/type="radio"/g) || []).length, 3)
  assert.match(rpControls, /one every two seconds/)
  assert.match(rpControls, /4 a second/)
  assert.doesNotMatch(rpControls, /8 a second|32 a second/)
  assert.match(rpControls, /<p class="replay-length">The window plays in about a minute<\/p>/)
  // The scrubber's strip is by event, and «Next empty search» stands where a search found nothing.
  const withMisses = bundle.controls({ clock: { ...rpClock, k: 2, goTo: (k) => k }, events: [{ kind: 'write' }, { kind: 'row' }, { kind: 'write' }, { kind: 'search', results: 0 }, { kind: 'search', results: 4 }] })
  assert.match(withMisses, /<button type="button" class="replay-miss">Next empty search<\/button>/)
  const strip = withMisses.match(/<span class="replay-strip" aria-hidden="true">(.*?)<\/span>/)?.[1] ?? ''
  assert.deepEqual([...strip.matchAll(/<i class="([a-z]+)" data-ahead="(true|false)"><\/i>/g)].map((m) => [m[1], m[2]]), [['write', 'false'], ['other', 'false'], ['write', 'false'], ['empty', 'true'], ['search', 'true']], `a column an event, the events not yet played dimmed: ${strip}`)
  // Each column names its steps to a pointer resting on it — on the input, whose title is set by where the pointer rests: the input
  // covers the strip, so a title on the bars was never under the pointer — and cleared when the pointer leaves.
  assert.doesNotMatch(strip, /title=/, 'no title on the bars: the input covers them')
  assert.match(withMisses, /<input type="range" min="-1" max="4" step="1" aria-valuetext="the start" value="2"\/>/, 'the click and the drag are the input\u2019s own')
  assert.match(replay, /<span className="replay-strip" aria-hidden="true" ref=\{stripBox\}>/)
  assert.match(replay, /onChange=\{\(e\) => clock\.goTo\(Number\(e\.target\.value\)\)\} onPointerMove=\{overColumn\} onPointerLeave=\{leaveColumn\} \/>/)
  assert.match(replay, /const j = box \? columnAt\(e\.clientX - box\.left, box\.width, strip\.bars\.length\) : -1\n\s+e\.currentTarget\.title = j < 0 \? '' : strip\.labels\[j\]/)
  assert.match(replay, /const leaveColumn = \(e\) => \{\s+e\.currentTarget\.title = ''\s+\}/)
  assert.doesNotMatch(rpControls, /Next empty search/, 'no empty search, no shortcut')
  // Full screen is the player's: the button stands only where a player is named and the browser
  // has the Fullscreen API, and it asks for the element that holds the stage, the reader of a star
  // and the controls — in the browser's top layer nothing outside it is seen.
  assert.doesNotMatch(rpControls, /replay-expand/, 'no player named, no button')
  const hadFullscreen = document.fullscreenEnabled
  try {
    document.fullscreenEnabled = true
    const withoutPlayer = bundle.controls({ clock: rpClock, events: new Array(53).fill(0), ...rpOnEngine })
    assert.doesNotMatch(withoutPlayer, /replay-expand/, 'no player named, no button, whatever the browser has')
    const full = bundle.controls({ clock: rpClock, events: new Array(53).fill(0), ...rpOnEngine, player: {} })
    assert.match(full, /<button type="button" class="replay-expand" aria-label="Full screen" title="Full screen"><svg class="icon"[^>]*><path d="M2 6V2h4M10 2h4v4M14 10v4h-4M6 14H2v-4"><\/path><\/svg><\/button>/)
  } finally {
    document.fullscreenEnabled = hadFullscreen
  }
  const replaySource = readFileSync(path.join(ui, 'src', 'replay.jsx'), 'utf8')
  const playerAt = replaySource.indexOf('<div className="replay-player" ref={player}>')
  const controlsAt = replaySource.indexOf('<Controls ', playerAt)
  const splitAt = replaySource.indexOf('<div className={`map-split', controlsAt)
  const readerAt = replaySource.indexOf('{star && <StarReader', splitAt)
  const playerEndsAt = replaySource.lastIndexOf('</div>', replaySource.indexOf('<Hover model={model} frame={frame} under={under} />', readerAt) - 1)
  assert.ok(playerAt > 0 && controlsAt > playerAt && splitAt > controlsAt && readerAt > splitAt && playerEndsAt > readerAt, 'the controls, the stage and the reader of a star are inside the player; what follows the player is outside it')
  assert.match(replaySource.slice(controlsAt, replaySource.indexOf('/>', controlsAt)), /player=\{player\}/, 'the controls are given the player')
  const rpMany = bundle.controls({ clock: { ...rpClock, speed: 33 }, events: new Array(2000).fill(0), ...rpOnEngine })
  assert.match(rpMany, /16\.5 a second/)
  assert.match(rpMany, /33 a second/)
  assert.match(rpMany, /132 a second/)
  assert.match(rpMany, /The window plays in about a minute/)
  assert.match(bundle.controls({ clock: { ...rpClock, speed: 16.5 }, events: new Array(2000).fill(0), ...rpOnEngine }), /The window plays in two minutes/)
  assert.match(bundle.controls({ clock: { ...rpClock, speed: 132 }, events: new Array(2000).fill(0), ...rpOnEngine }), /The window plays in a quarter of a minute/)
  // Without the engine there is no «Follow» — nothing follows on the still's
  // field — and under reduced motion neither «Follow» nor «Turn».
  const rpStill = bundle.controls({ clock: rpClock, events: new Array(53).fill(0), reduced: false, engine: false, pressed: false, can: true, fit() {} })
  assert.doesNotMatch(rpStill, /Follow|Fit/)
  assert.match(rpStill, /Turn<\/button>/)
  const rpCalm = bundle.controls({ clock: rpClock, events: new Array(53).fill(0), reduced: true, engine: true, pressed: false, can: true, fit() {} })
  assert.doesNotMatch(rpCalm, /Follow|Turn/)
  // The event in words over the stage: the kind, the concept's title or its
  // path, the actor and the time — and at the end of the window the end.
  // The words below are invented.
  const rpEvents = [
    { kind: 'write', star: 0, path: 'notes/a', actor: 0, at: '2026-12-01T10:00:00Z' },
    { kind: 'search', mode: 'hybrid', results: 0, actor: 1, at: '2026-12-01T10:01:00Z' },
  ]
  const rpModel = { events: rpEvents, nodes: [{ path: 'notes/a', title: 'Getting started' }], actors: [{ name: 'alpha' }, { name: 'cli' }], born: new Int32Array([0]) }
  const rpBorn = bundle.caption({ model: rpModel, k: 0, ended: false, counts: stepped.counts })
  assert.match(rpBorn, /^<p class="replay-caption"><strong>Born<\/strong>/)
  assert.match(rpBorn, /Getting started/)
  assert.match(rpBorn, / · alpha · <time /)
  const rpNoAnswer = bundle.caption({ model: rpModel, k: 1, ended: false, counts: stepped.counts })
  assert.match(rpNoAnswer, /<strong>No answer<\/strong><span class="mono">word and vector · 0 answered<\/span> · cli · <time /)
  assert.equal(bundle.caption({ model: rpModel, k: -1, ended: false, counts: stepped.counts }), '<p class="replay-caption is-start">Nothing replayed yet — the memory as the window opens. Play, or step to the first event.</p>')
  assert.equal(bundle.caption({ model: { ...rpModel, events: [] }, k: -1, ended: false, counts: { writes: 0, searches: 0, reads: 0, empty: 0 } }), '<p class="replay-caption is-start">Nothing to replay in this window.</p>', 'a window with no event')
  assert.equal(bundle.caption({ model: rpModel, k: 1, ended: true, counts: { writes: 1, searches: 2 } }), '<p class="replay-caption is-end">The end of the window · 2 events · 1 writes · 2 searches</p>')
  // A search's event keeps its query's text — the log's `query`, read there alone — for the card under the stage and
  // the caption: a text node of the page, and its whole text in the title attribute of the card alone.
  const modelText = readFileSync(path.join(ui, 'src', 'replay-data.js'), 'utf8')
  assert.equal((modelText.match(/q\.query\b/g) || []).length, 1, 'the query log\u2019s text is read in one place')
  assert.doesNotMatch(modelText, /q\.text\b/)
  assert.doesNotMatch(replay, /e\.query|e\.text|q\.query/, 'the query\u2019s text reaches the page through the card and the caption alone')
  // The card is a memo component with the search's card and, per row, whether its read has landed as its props, under the stage: the
  // frame's own record of the reads that landed and of the event that landed last, never the counts — the event declared where the list
  // reads it too.
  assert.match(replay, /const landings = frame \? frame\.landings : -1\n\s+const search = useMemo\(\(\) => \(model \? searchLanded\(model, landed, ended\) : -1\), \[model, landed, ended\]\)/)
  assert.doesNotMatch(replay, /searchLanded\(model, applied/)
  assert.match(replay, /const fetched = useMemo\(\(\) => \{[\s\S]*?fetchedOf\(ask, frame\)[\s\S]*?\}, \[ask, frame, landings\]\)/)
  // The same array stands while no mark moved, so the rows — a memo component — render when a mark moves alone.
  assert.match(replay, /if \(next && last && next\.length === last\.length && next\.every\(\(on, j\) => on === last\[j\]\)\) return last\n\s+lastFetched\.current = next/)
  assert.match(replay, /\{ask && <ReplayAsk key=\{ask\.search\} slug=\{slug\} model=\{model\} ask=\{ask\} fetched=\{fetched\} \/>\}/)

  // The filter by agent: «all agents» — the default — or one of the model’s
  // actors, the busiest first; the console’s own searches and the writes
  // without an actor are entries of their own. The choice is the model’s: the
  // caption names the agent chosen and the strip counts its events alone.
  const agents = [
    { name: 'alpha', events: 4, hue: 10 },
    { name: 'beta', events: 4, hue: 20 },
    { name: 'gamma', events: 2, hue: 30 },
    { name: 'the console', events: 1, hue: 40 },
    { name: 'no actor', events: 1, hue: 50 },
  ]
  const agentHtml = (value) => bundle.agentSelect({ choices: agents, value, onChange() {} })
  assert.match(agentHtml(NO_AGENT), /^<label class="replay-window replay-agent">Agent <select><option value="" selected="">all agents<\/option><option value="alpha">alpha<\/option>/)
  assert.match(agentHtml('beta'), /<option value="alpha">alpha<\/option><option value="beta" selected="">beta<\/option>/)
  assert.equal((agentHtml(NO_AGENT).match(/<option /g) || []).length, 6, '«all agents» and the five actors')
  assert.ok(agentHtml(NO_AGENT).indexOf('alpha</option>') < agentHtml(NO_AGENT).indexOf('gamma</option>') && agentHtml(NO_AGENT).indexOf('gamma</option>') < agentHtml(NO_AGENT).indexOf('the console</option>') && agentHtml(NO_AGENT).indexOf('the console</option>') < agentHtml(NO_AGENT).indexOf('no actor</option>'), 'the busiest first, as the model lists them')
  const rpAgents = buildReplay({
    slug: 'notes',
    bundleId: 'id-notes',
    days: 0,
    graph: { nodes: [{ path: 'notes/run', type: 'Concept', title: 'Getting started', version: 1 }], links: [], truncated: false },
    changes: { rows: [{ at: '2026-12-01T10:00:00Z', kind: 'concept.put', actor: 'api:alpha', path: 'notes/run', version: 2 }], cut: false },
    queries: { rows: [{ id: 1, created_at: '2026-12-01T10:01:00Z', token_id: 't-beta', mode: 'hybrid', results: 2, bundle: 'id-notes' }], cut: false },
    tokens: [{ id: 't-alpha', name: 'alpha' }, { id: 't-beta', name: 'beta' }],
    now: Date.parse('2026-12-02T00:00:00Z'),
  })
  const one = agentModel(rpAgents, 'beta')
  const allEnd = bundle.replayFigures(frameAt(rpAgents, 1))
  const oneEnd = bundle.replayFigures(frameAt(one, 0))
  assert.deepEqual([allEnd.writes, allEnd.searches, allEnd.reads, allEnd.empty], [1, 1, 0, 0], 'the strip counts the window')
  assert.deepEqual([oneEnd.writes, oneEnd.searches, oneEnd.reads, oneEnd.empty], [0, 1, 0, 0], 'the strip counts the agent alone')
  assert.match(bundle.caption({ model: rpAgents, k: 0, ended: false, counts: allEnd }), /<strong>Born<\/strong><span class="mono">Getting started<\/span> · alpha · <time /)
  assert.match(bundle.caption({ model: one, k: 0, ended: false, counts: oneEnd }), /<strong>Searched<\/strong><span class="mono">word and vector · 2 answered<\/span> · beta · <time /)
  assert.equal(bundle.caption({ model: one, k: 0, ended: true, counts: oneEnd }), '<p class="replay-caption is-end">The end of the window · 1 events · 0 writes · 1 searches</p>')
  // The control stands in the row of the Window select, on the engine and off it alike, and the row wraps: at 390 each takes a line of its own.
  const row = replay.slice(replay.indexOf('className="state-actions replay-filters"'))
  assert.ok(row.indexOf('Window') < row.indexOf('<AgentSelect ') && row.indexOf('<AgentSelect ') < row.indexOf('</div>'), 'beside the Window select')
  assert.match(row, /<AgentSelect choices=\{choices\} value=\{choice\} onChange=\{chooseAgent\} \/>/)
  // The Replay's first render at /replay/notes — the logs of the bundle not
  // read yet — carries no filters row for any session: the row, and its
  // «Scene» select with it, come with the model.
  for (const [who, me] of SESSIONS) assert.doesNotMatch(bundle.rendered(me, '/replay/notes'), /replay-filters|replay-scene/, `${who}: the row comes with the model`)
  // The «Scene» select stands after the Agent select in the same row: 3D,
  // the engine — the default — or 2D, the still's field. It shows the scene
  // that stands: «2D» while the engine's answer forces the still's field.
  assert.ok(row.indexOf('<AgentSelect ') < row.indexOf('<SceneSelect ') && row.indexOf('<SceneSelect ') < row.indexOf('</div>'), 'after the Agent select')
  assert.match(row, /<SceneSelect value=\{shownScene\(scene, fallback\)\} onChange=\{chooseScene\} \/>/)
  const sceneHtml = (value) => bundle.sceneSelect({ value, onChange() {} })
  assert.equal(sceneHtml('3d'), '<label class="replay-window replay-scene">Scene <select><option value="3d" selected="">3D</option><option value="2d">2D</option></select></label>')
  assert.equal(sceneHtml('2d'), '<label class="replay-window replay-scene">Scene <select><option value="3d">3D</option><option value="2d" selected="">2D</option></select></label>')
  assert.equal((sceneHtml('3d').match(/<option /g) || []).length, 2, 'the two scenes alone')
  assert.match(replay, /export const SceneSelect = memo\(function SceneSelect\(/, 'the control is a memo with stable props, as the Agent’s')
  // The export stands after the Scene select in the same row: a group of two
  // buttons — «Save a video» where the browser answers a mime, «Save a GIF»
  // always — and the row comes with the model, the export with it. The stage
  // handed over is the one paintRef paints: the still's until the engine is on.
  assert.ok(row.indexOf('<SceneSelect ') < row.indexOf('<ReplayExport ') && row.indexOf('<ReplayExport ') < row.indexOf('</div>'), 'after the Scene select')
  assert.match(row, /<ReplayExport slug=\{slug\} days=\{days\} clock=\{clock\} stage=\{engineOn \? stageOf\(scene, fallback\) : null\} still=\{canvasRef\} engine=\{stageRef\} box=\{box\} events=\{events\.length\} \/>/)
  const stage = { slug: 'notes', days: 30, clock: { C: { playing: false }, speed: 1 }, stage: ENGINE, still: { current: null }, engine: { current: null }, box: { w: 1200, h: 700 }, events: 12 }
  const exportHtml = (props) => bundle.replayExport(props)
  assert.equal(exportHtml({ ...stage, video: 'video/webm;codecs=vp9' }), '<div class="replay-export" role="group" aria-label="Export"><button type="button">Save a video</button><button type="button">Save a GIF</button></div>')
  // Where the browser records no video, one button stands and one line says so.
  assert.equal(exportHtml({ ...stage, video: null }), '<div class="replay-export" role="group" aria-label="Export"><button type="button">Save a GIF</button></div><p class="state replay-export-note">This browser records no video; a GIF stands.</p>')
  // Nothing to record — no event in the window, or no stage measured: both stand disabled.
  assert.equal(exportHtml({ ...stage, events: 0, video: 'video/webm' }), '<div class="replay-export" role="group" aria-label="Export"><button type="button" disabled="">Save a video</button><button type="button" disabled="">Save a GIF</button></div>')
  assert.match(replay, /import \{ ReplayExport \} from '\.\/replay-export\.jsx'\n/, 'the import is one line')
  // The export asks no route, keeps nothing and styles nothing in a source.
  const exportSrc = readFileSync(path.join(ui, 'src', 'replay-export.jsx'), 'utf8')
  assert.doesNotMatch(exportSrc, /localStorage|sessionStorage|indexedDB|\bfetch\(|\bapi\./)
  assert.doesNotMatch(exportSrc, /\sstyle=/)
  assert.match(readFileSync(path.join(ui, 'src', 'replay-export.css'), 'utf8'), /\.state-actions\.replay-filters > \.replay-export-status,\n\.state-actions\.replay-filters > \.replay-export-note \{\n  flex-basis: 100%;\n  margin: 0;\n\}/)
  // The stage is derived by replay-flat.js from the choice and the engine's
  // answer — the one place the engine is gated. In 2D three is false: the
  // engine's effect returns before its import, and its canvas and its
  // written layer leave the tree. The chunk is imported at one line alone.
  assert.match(replay, /const three = drawn && stageOf\(scene, fallback\) === ENGINE/)
  assert.ok(replay.indexOf('if (!three || !stageRef.current || !layer.current) return undefined') < replay.indexOf("import('./graph3d/engine.js')"), 'the engine is imported behind the gate alone')
  assert.equal((replay.match(/import\('\.\/graph3d\/engine\.js'\)/g) || []).length, 1, 'the Replay imports the engine’s chunk at one line alone')
  assert.match(replay, /\{three && \(\s*<canvas\s*ref=\{stageRef\}/)
  assert.match(replay, /\{three && <div ref=\{layer\}/)
  // The choice is the page's memory — a state, as the Window's and the
  // Agent's are: no storage, no address. A choice forgets the engine's
  // answer, so the line under the controls stands by an answer alone; the
  // flat scene by choice is said by the Help, in one sentence.
  assert.match(replay, /const \[scene, setScene\] = useState\(SCENE_3D\)/)
  assert.match(replay, /const chooseScene = \(value\) => \{\s*const next = choseScene\(value\)\s*setScene\(next\.scene\)\s*setFallback\(next\.fallback\)\s*\}/)
  assert.doesNotMatch(replay, /localStorage|sessionStorage|history\.(push|replace)State/)
  assert.match(replay, /\{fallback && <ReplayFallback reason=\{fallback\} \/>/)
  assert.match(replay, /const flat = scene === SCENE_2D/)
  assert.match(replay, /const ReplayHelp = memo\(function ReplayHelp\(\{ reduced, engineOn, flat, tasks \}\)/)
  assert.match(replay, /\{flat \? ` \$\{FLAT_SCENE\}` : ''\}/)
  assert.match(replay, /<ReplayHelp reduced=\{reduced\} engineOn=\{engineOn\} flat=\{flat\} tasks=\{model\.tasks\} \/>/)
  assert.match(bundle.FLAT_SCENE, /Scene 2D draws the still’s field with the same events over it and asks no WebGL; the 3D scene adds/)
  assert.deepEqual([bundle.stageOf('3d', null), bundle.stageOf('3d', 'webgl'), bundle.stageOf('2d', null)], ['engine', 'flat', 'flat'])
  assert.deepEqual(bundle.choseScene('3d'), { scene: '3d', fallback: null })
  // A token may be called «all agents»: it is one actor, and the option of no agent is empty.
  const named = bundle.agentSelect({ choices: [{ name: 'all agents', events: 9, hue: 10 }], value: NO_AGENT, onChange() {} })
  assert.match(named, /^<label class="replay-window replay-agent">Agent <select><option value="" selected="">all agents<\/option><option value="all agents">all agents<\/option><\/select>/)
  assert.match(bundle.agentSelect({ choices: [{ name: 'all agents', events: 9, hue: 10 }], value: 'all agents', onChange() {} }), /<option value="">all agents<\/option><option value="all agents" selected="">all agents<\/option>/)
  // A pointer left over an actor of the window when the keyboard chooses one agent: the hover is let go in the same render, and a model with fewer actors renders the hint — never a throw.
  assert.match(replay, /const chooseAgent = \(name\) => \{\s*setUnder\(null\)\s*setAgent\(name\)\s*\}/, 'the choice lets the hover go')
  const hint = '<p class="replay-hover">Hover a star for its path and its last write, an actor for its name; click a star to read the concept here.</p>'
  assert.equal(bundle.hover({ model: one, frame: frameAt(one, 0), under: { kind: 'actor', i: 0 } }), '<p class="replay-hover"><strong class="mono">beta</strong> — <span class="num">1</span> events</p>')
  assert.equal(bundle.hover({ model: one, frame: frameAt(one, 0), under: { kind: 'actor', i: 2 } }), hint)
  assert.equal(bundle.hover({ model: one, frame: frameAt(one, 0), under: null }), hint)
  const replayCss = readFileSync(path.join(ui, 'src', 'replay.css'), 'utf8')
  assert.match(replayCss, /\.state-actions\.replay-filters \{\n  flex-wrap: wrap;/)
  assert.match(replayCss, /\.replay-window\.replay-agent select \{[^}]*max-width: 100%;/)
  assert.match(replayCss, /\.replay-window\.replay-scene \{\n  white-space: nowrap;\n\}/)
  assert.match(replay, /const model = useMemo\(\(\) => agentModel\(q\.data, agent\), \[q\.data, agent\]\)/, 'the filter is the model’s, made for the choice alone')
  assert.match(replay, /const choices = useMemo\(\(\) => agentChoices\(q\.data\), \[q\.data\]\)/, 'the choices are made for the window’s model alone')
  assert.match(replay, /export const AgentSelect = memo\(function AgentSelect\(/, 'the control is a memo with stable props')

  // A card of the gallery whose read failed: what capsa answered — the status
  // and the detail, as a text node — the retry, and no link around them. A
  // layout that failed says «Not drawn» alone: a worker's message is not shown.
  const notRead = bundle.galleryCard({ status: 'failed', error: { status: 404, detail: 'no bundle of this name' } })
  assert.match(notRead, /^<div class="gallery-card is-failed">/)
  assert.match(notRead, /<span class="gallery-line">Not read<\/span><span class="gallery-why">capsa answered 404 — no bundle of this name<\/span>/)
  assert.match(notRead, /<button type="button" class="btn btn-quiet gallery-retry">Retry<\/button>/)
  assert.doesNotMatch(notRead, /<a /)
  const notDrawn = bundle.galleryCard({ status: 'ready', data: { nodes: [{ path: 'notes/a' }], links: [] } }, { status: 'failed', error: new Error('the worker said what it said') })
  assert.match(notDrawn, /<span class="gallery-line">Not drawn<\/span>/)
  assert.doesNotMatch(notDrawn, /gallery-why|the worker said/)
  assert.doesNotMatch(bundle.galleryCard({ status: 'reading' }), /gallery-why/)
  // The grant gone after a read that failed, or a layout: the card is not a
  // failed one — no retry, for a retry would ask for the base — and is the way
  // into it, as every card not given, saying «Not given to you» and nothing of
  // the read.
  const refused = { status: 'failed', error: { status: 404, detail: 'no bundle of this name' } }
  const notGiven = bundle.galleryCard(refused, undefined, false)
  assert.match(notGiven, /^<a href="\/admin\/map\/notes" class="gallery-card" aria-label="The notes">/)
  assert.match(notGiven, /<span class="gallery-line">Not given to you<\/span>/)
  assert.doesNotMatch(notGiven, /gallery-retry|gallery-why|is-failed|Not read|no bundle of this name/)
  assert.doesNotMatch(
    bundle.galleryCard({ status: 'ready', data: { nodes: [{ path: 'notes/a' }], links: [] } }, { status: 'failed', error: new Error('the worker said what it said') }, false),
    /gallery-retry|is-failed|Not drawn/,
  )
  // Given again, the failure is the card's as it was: what capsa answered and the retry.
  assert.match(bundle.galleryCard(refused, undefined), /capsa answered 404 — no bundle of this name<\/span><button type="button" class="btn btn-quiet gallery-retry">Retry<\/button>/)
  // The canvas of the 3D view, after the switch: asked once, and never again.
  let asked = 0
  const spent = { width: 1200, height: 800, getContext: () => { asked++; return null } }
  const two = { nodes: [{ path: 'notes/a', title: 'A', type: 'Note', status: 'stable', chunks: 1, links_in: 0, links_out: 0 }], ends: [], nearLines: [], near: false, pos: { x: new Float32Array([0]), y: new Float32Array([0]) }, view: { k: 1, tx: 60, ty: 40 }, match: new Uint8Array([1]), hovered: -1, selected: -1 }
  assert.doesNotThrow(() => bundle.draw(spent, two))
  assert.equal(asked, 1)
  // A canvas of the flat Map's own: painted — the lines and the stars reach
  // the context. The tokens are read from a style sheet made up for the test.
  let calls = 0
  const ctx = new Proxy({ canvas: null }, { get: (t, p) => (p in t ? t[p] : p === 'measureText' ? () => ({ width: 8 }) : (...a) => { calls++; return 0 }) })
  const fresh = { width: 1200, height: 800, clientWidth: 1200, clientHeight: 800, getContext: (kind) => (kind === '2d' ? ctx : null) }
  ctx.canvas = fresh
  globalThis.getComputedStyle = () => ({ getPropertyValue: () => '' })
  bundle.draw(fresh, two)
  assert.ok(calls > 10, `the flat Map is drawn: ${calls} calls`)
  bundle.draw(spent, two)
  assert.equal(asked, 2)

  // The server renderer marks the joins of a sentence; they are not its words.
  const misses = (answer, onAsk, underCounts) => bundle.misses(answer, onAsk, underCounts).replaceAll('<!-- -->', '')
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
  // The trend of the searches that found nothing stands under the counts of the list and nowhere else: the line is
  // the card's, through the slot under its number, as every line of Home is; a list without the slot draws none.
  const trended = misses(
    { ...window, rows: [{ query: 'roll back', bundle: 'guide', tool: 'memory_search', mode: 'fts', times: 2, results: 0, last_at: '2026-01-07T09:00:00Z' }] },
    undefined,
    bundle.trendSlot({ thisWeek: 1200, lastWeek: 1 }),
  )
  assert.match(trended, /with nothing or a weak answer<span class="today-trend"><span aria-hidden="true">↑ \+1,199<\/span><span class="sr-only">1,200 this week, 1 last week, up by 1,199<\/span><\/span><\/p>/)
  assert.equal((trended.match(/class="today-trend"/g) ?? []).length, 1, 'one line, under the counts')
  assert.doesNotMatch(rows, /today-trend/, 'no slot, no line')
  assert.match(rows, /<span class="miss-words"><a href="\/admin\/search">when do the proofs have to be checked<\/a><\/span>/)
  assert.match(rows, /<a href="\/admin\/browse\/guide" class="miss-bundle"><svg[\s\S]*?<\/svg>guide<\/a>/)
  assert.match(rows, /<span>asked <span class="num">4<\/span> times<\/span><span class="miss-outcome">found nothing<\/span>/)
  assert.match(rows, /<span class="miss-bundle">every bundle<\/span>/)
  assert.match(rows, /<span>asked <span class="num">1<\/span> time<\/span><span class="miss-outcome">a weak answer · 3 hits<\/span>/)
  // A base deleted after the search was logged is said so: the row is not of
  // every base, and it is no way to a catalogue.
  const gone = misses({ ...window, empty: 0, weak: 0, words: 1, rows: [{ query: 'roll back', bundle_gone: true, mode: 'fts', times: 1, results: 0, last_at: '2026-01-07T09:00:00Z' }] })
  assert.match(gone, /<span class="miss-bundle">a deleted base<\/span>/)
  assert.doesNotMatch(gone, /every bundle|href="\/admin\/browse\//)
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
  // The source is the view's, as the server parsed the frontmatter: a reader
  // in a quoted value with an escape, a hash after a comment — forms a reader
  // of lines missed — draw the original from what the answer carries. The
  // name a saved original takes is read off the concept's path and the type.
  assert.match(drawSource(view({ sha256: doorSum, reader: 'pdftotext\t#1', type: 'application/pdf', size: '526425' }, retry)), /read by<\/dt><dd>pdftotext\t#1<\/dd>/)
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
  // The concept is the page's read, once: both pages hand the reader the source
  // of the view they read with the body, and the reader sends one request of
  // its own — the door of files, through api.js's probe, which tells the
  // session what a 401, a 403 or a 404 means. It reads no concept and calls no
  // fetch of its own: before, every open of a reader read the concept again,
  // a note without a source alike, and a 401 of the door left a session open.
  // A view with no source asks the door nothing, and no reader of lines is
  // left in the console: the server parsed the frontmatter.
  const source = (name) => readFileSync(path.join(ui, 'src', name), 'utf8')
  assert.ok(source('browse.jsx').includes('<Reader body={file.body} source={view.source} '))
  assert.ok(source('map.jsx').includes('<Reader body={file.body} source={source} '))
  for (const page of ['reader.jsx', 'browse.jsx', 'map.jsx']) assert.doesNotMatch(source(page), /sourceKeys|function scalar\(|x-capsa-source-reader/, page)
  const readerSource = source('reader.jsx')
  assert.doesNotMatch(readerSource, /api\.get\(|\bfetch\(/)
  assert.match(readerSource, /probe\(`\$\{base\}\/files\/\$\{sha256\}`\)/)
  assert.match(readerSource, /if \(!slug \|\| !path \|\| !sha256\) return undefined/)

  // The Board's table at /board/<slug>?view=table: a board made up for the test — three lanes —
  // drawn as the Board draws it, the query read from the address as useQuery reads it at the
  // mount. A throw here is a page blank under the top bar. The titles, the paths and the
  // holders below are invented.
  const card = (path, title, extra = {}) => ({ path, title, status: 'open', rank: 1, lane: 'ready', ...extra })
  const lease = (holder, claimed_at, expires_at) => ({ holder, session: 'abcdef123456', claimed_at, expires_at })
  const three = {
    total: 5,
    next: 'tasks/zeta',
    lanes: [
      { lane: 'ready', count: 2, more: false, cards: [card('tasks/zeta', 'Zeta'), card('tasks/alpha', 'Alpha', { waits_for: [{ path: 'tasks/h', title: 'Hold' }] })] },
      {
        lane: 'in_progress',
        count: 2,
        more: true,
        cards: [
          card('tasks/h', 'Hold', { status: 'in_progress', lane: 'in_progress', health: 'live', lease: lease('pressman', '2026-12-09T11:00:00Z', '2026-12-09T14:00:00Z') }),
          card('tasks/i', 'Ink', { status: 'in_progress', lane: 'in_progress', health: 'ran_out', lease: lease('inker', '2026-12-09T08:00:00Z', '2026-12-09T09:00:00Z') }),
        ],
      },
      { lane: 'attention', count: 1, more: false, cards: [card('tasks/f', '<b>Fail</b>', { status: 'failed', lane: 'attention', reason: 'failed', last_note: { at: '2026-12-09T09:30:00Z', text: 'n' } })] },
    ],
  }
  const board = merge([{ slug: 'notes', board: three }])
  const drawn = (route, held = board, props) => bundle.table(route, held, props).replaceAll('<!-- -->', '')
  // The Board hands the table whether it may write in a card, read in its source — the Board's
  // first render is its loading, so no route reaches the table. The table asks of a card, and
  // may is answered a slug: handed to the table as it is, a writer's and an owner's rows lost
  // their menu, and an administrator's alone kept it.
  assert.match(source('board.jsx'), /writable=\{\(card\) => may\(card\.bundle\)\}/)
  assert.doesNotMatch(source('board.jsx'), /writable=\{may\}/)
  const titles = (html) => [...html.matchAll(/class="board-row-title">([^<]*)<\/a>/g)].map((m) => m[1])
  const chips = (html) => Object.fromEntries([...html.matchAll(/class="board-lane" aria-pressed="(true|false)">([^<]*?) <span class="num">([^<]*)<\/span><\/button>/g)].map((m) => [m[2], [m[3], m[1]]]))
  const fail = '&lt;b&gt;Fail&lt;/b&gt;'
  const all = drawn('/board/notes?view=table')
  // The rows are the board's own order; every chip carries its count, and All the sum.
  assert.deepEqual(titles(all), ['Zeta', 'Alpha', 'Hold', 'Ink', fail])
  assert.deepEqual(chips(all), { All: ['5', 'true'], Ready: ['2', 'false'], Waiting: ['0', 'false'], 'In progress': ['2', 'false'], 'Needs a look': ['1', 'false'], Closed: ['0', 'false'] })
  assert.match(all, /<input id="[^"]*" type="search" placeholder="A title or a path" autoComplete="off" value=""\/>/)
  // The heads are buttons; none sorts until the address says so; the last cell sorts nothing.
  for (const label of ['Task', 'Lane', 'Waits for', 'Holder', 'Updated']) assert.ok(all.includes(`<th scope="col"><button type="button" class="board-sort" aria-describedby="sort">${label}</button></th>`), label)
  assert.doesNotMatch(all, /aria-sort=/)
  assert.match(all, /<th scope="col"><span class="board-vh">Actions<\/span><\/th>/)
  // A row is its card: focusable, the title the way to the reader, the path under it, Next on
  // the lane's own card, the waits in the row's description, the lane and an attention card's
  // reason, the lease with its health, the stamp — and the card's own menu.
  assert.match(all, /<tr data-key="[^"]*tasks\/zeta" tabindex="0" aria-busy="false"><td class="board-row-task" data-label="Task"><a href="\/admin\/browse\/notes\/tasks\/zeta" class="board-row-title">Zeta<\/a><span class="board-row-path mono" title="tasks\/zeta">tasks\/zeta<\/span><span class="chip chip-ok">Next<span class="board-vh"> for task_claim<\/span><\/span><\/td>/)
  const described = all.match(/<tr data-key="[^"]*tasks\/alpha" tabindex="0" aria-busy="false" aria-describedby="([^"]+)">/)?.[1]
  assert.ok(described, 'a card that waits has a description')
  assert.ok(all.includes(`<span id="${described}" class="board-vh">Waits for Hold</span></td><td class="board-row-lane" data-label="Lane">Ready</td><td class="board-row-waits" data-label="Waits for" title="Waits for Hold"><span class="num">1</span></td><td class="board-row-holder" data-label="Holder">—</td><td class="board-row-updated" data-label="Updated">—</td>`))
  assert.match(all, /<td class="board-row-lane" data-label="Lane">Needs a look<span class="board-row-reason">Failed<\/span><\/td>/)
  assert.match(all, /<td class="board-row-holder" data-label="Holder"><span class="card-holder"><span class="roundel" aria-hidden="true">P<\/span>pressman<span class="card-session">abcdef12<\/span><\/span><time class="card-time" dateTime="2026-12-09T11:00:00Z">[^<]*<\/time><time class="card-time" dateTime="2026-12-09T14:00:00Z">/)
  assert.match(all, /<span class="card-holder"><span class="roundel" aria-hidden="true">I<\/span>inker<span class="card-session">abcdef12<\/span><\/span><time class="card-time" dateTime="2026-12-09T08:00:00Z">[^<]*<\/time><time class="card-time is-danger" dateTime="2026-12-09T09:00:00Z">/)
  assert.match(all, /<td class="board-row-updated" data-label="Updated"><time class="when" dateTime="2026-12-09T09:30:00\.000Z"/)
  assert.match(all, /<summary class="card-menu-btn" aria-label="Actions for Zeta" aria-describedby="keys"><span aria-hidden="true">⋯<\/span><\/summary><div class="card-menu-items"><button type="button" class="btn">Claim<\/button><button type="button" class="btn">Edit…<\/button><button type="button" class="btn">Cancel…<\/button><\/div>/)
  assert.match(all, /aria-label="Actions for Ink"[^>]*><span aria-hidden="true">⋯<\/span><\/summary><div class="card-menu-items"><button type="button" class="btn">Claim<\/button><button type="button" class="btn">Cancel…<\/button>/)
  // A title of the API is a text node, in the link and in the menu's name alike.
  assert.doesNotMatch(all, /<b>/)
  assert.match(all, /aria-label="Actions for &lt;b&gt;Fail&lt;\/b&gt;"/)
  // The line under the table: the rows shown of what the lanes count, and the lanes that say more.
  assert.match(all, /<p class="board-tally">5 rows shown: the lanes count 5\.<span> <button type="button" class="btn btn-quiet btn-sm">Show more of In progress: first 2 of 2<\/button>\.<\/span><\/p>/)
  // The address is the table's state: a sort and its order, a lane chip, the find. A card with
  // no stamp stands last under the newest first.
  const sorted = drawn('/board/notes?view=table&sort=task&order=desc')
  assert.deepEqual(titles(sorted), ['Zeta', 'Ink', 'Hold', 'Alpha', fail])
  assert.match(sorted, /<th scope="col" aria-sort="descending"><button type="button" class="board-sort" aria-describedby="sort">Task<\/button>/)
  assert.equal([...sorted.matchAll(/aria-sort=/g)].length, 1)
  const newest = drawn('/board/notes?view=table&sort=updated&order=desc')
  assert.deepEqual(titles(newest), ['Hold', fail, 'Ink', 'Zeta', 'Alpha'])
  assert.match(newest, /<th scope="col" aria-sort="descending"><button type="button" class="board-sort" aria-describedby="sort">Updated<\/button>/)
  const look = drawn('/board/notes?view=table&lane=attention')
  assert.deepEqual(titles(look), [fail])
  assert.deepEqual(chips(look)['Needs a look'], ['1', 'true'])
  assert.deepEqual(chips(look).All, ['5', 'false'])
  assert.match(look, /<p class="board-tally">1 row shown: Needs a look counts 1\./)
  const found = drawn('/board/notes?view=table&find=ink')
  assert.deepEqual(titles(found), ['Ink'])
  assert.match(found, /autoComplete="off" value="ink"\/>/)
  assert.match(found, /1 row shown: the lanes count 5; matching “ink”\./)
  // No row: one line and the way back to every row — focusable as the table's wrap is, so the
  // focus a write leaves on a row that is gone lands here and stays on the page.
  const empty = drawn('/board/notes?view=table&find=zzz')
  assert.match(empty, /<p class="state" tabindex="-1">No row matches\. <button type="button" class="btn btn-quiet btn-sm">Clear<\/button><\/p>/)
  assert.equal([...empty.matchAll(/tabindex="-1"/g)].length, 1)
  assert.match(empty, /0 rows shown: the lanes count 5; matching “zzz”\./)
  assert.doesNotMatch(empty, /<table|<tr/)
  // A table's wrap is the focus's fallback while its rows stand.
  assert.equal([...all.matchAll(/class="table-wrap board-table-wrap" tabindex="-1"/g)].length, 1)
  // A session that may not write in the bundle has no menu on a row.
  const read = drawn('/board/notes?view=table', board, { writable: () => false })
  assert.equal([...read.matchAll(/<td class="board-row-menu"><\/td>/g)].length, 5)
  assert.doesNotMatch(read, /<details|card-menu/)
  // On /board every bundle is one table: the count is the sum and a row names its bundle.
  const every = drawn('/board?view=table', merge([{ slug: 'notes', board: three }, { slug: 'guide', board: { ...three, next: '' } }]), { bundleChip: true })
  assert.deepEqual(chips(every).All, ['10', 'true'])
  assert.equal([...every.matchAll(/<span class="chip card-bundle">notes<\/span>/g)].length, 5)
  assert.equal([...every.matchAll(/<span class="chip card-bundle">guide<\/span>/g)].length, 5)
  assert.equal([...every.matchAll(/<span class="chip chip-ok">Next/g)].length, 1)
  // The Closed lane is the rail's rows, and past them the catalogue's way is named.
  const shut = drawn('/board/notes?view=table', merge([{ slug: 'notes', board: { ...three, lanes: [...three.lanes, { lane: 'closed', count: 8, more: true, cards: [1, 2, 3, 4, 5, 6, 7].map((n) => card(`tasks/d${n}`, `Done ${n}`, { status: 'done', lane: 'closed', closed_at: `2026-01-0${n}T10:00:00Z` })) }] } }]))
  assert.deepEqual(titles(shut).slice(5), ['Done 7', 'Done 6', 'Done 5', 'Done 4', 'Done 3', 'Done 2'])
  assert.match(shut, /<td class="board-row-lane" data-label="Lane">Closed<span class="board-row-reason">done<\/span><\/td>/)
  assert.match(shut, /11 rows shown: the lanes count 13\./)
  assert.equal([...shut.matchAll(/Show more of/g)].length, 1)
  assert.match(shut, /Closed: the newest 6 of 8\. <a href="\/admin\/browse\/notes\?type=Task"[^>]*>Every task in the catalogue<\/a>\./)
  // A lane cut to the server's largest page — its answer shorter than the page of its read —
  // is offered no «Show more»: the line says how many of how many, that it is the most one page
  // holds, and the catalogue's way. Under a chip, that lane's line alone; a lane that says no
  // more has none, cut or not.
  const many = (n) => Array.from({ length: n }, (_, i) => card(`tasks/i${i}`, `Ink ${i}`, { status: 'in_progress', lane: 'in_progress' }))
  const cut = merge([{ slug: 'notes', board: { ...three, total: 203, lanes: three.lanes.map((l) => (l.lane === 'in_progress' ? { ...l, count: 201, cards: many(200) } : l)) } }])
  const capped = drawn('/board/notes?view=table', cut, { stuck: ['in_progress'] })
  assert.equal([...capped.matchAll(/Show more of/g)].length, 0)
  assert.match(capped, /<p class="board-tally">203 rows shown: the lanes count 204\.<span> In progress: the first 200 of 201 — the most one page holds on the server\. <a href="\/admin\/browse\/notes\?type=Task"[^>]*>Every task in the catalogue<\/a>\.<\/span><\/p>/)
  const own = drawn('/board/notes?view=table&lane=in_progress', cut, { stuck: ['in_progress'] })
  assert.match(own, /200 rows shown: In progress counts 201\.<span> In progress: the first 200 of 201 — the most one page holds on the server\. /)
  const other = drawn('/board/notes?view=table&lane=attention', cut, { stuck: ['in_progress'] })
  assert.match(other, /1 row shown: Needs a look counts 1\.<\/p>/)
  const quiet = drawn('/board/notes?view=table', board, { stuck: ['in_progress', 'attention'] })
  assert.equal([...quiet.matchAll(/Show more of/g)].length, 0)
  assert.equal([...quiet.matchAll(/the most one page holds/g)].length, 1)
  // The head's control: one of the two views pressed.
  assert.equal(bundle.control('table').replaceAll('<!-- -->', ''), '<div class="board-view" role="group" aria-label="The view"><button type="button" class="board-view-item" aria-pressed="false">Board</button><button type="button" class="board-view-item" aria-pressed="true">Table</button></div>')
  // Nothing of it is an inline style: the policy has no unsafe-inline.
  for (const html of [all, sorted, newest, look, found, empty, read, every, shut, capped, own, other, quiet]) assert.doesNotMatch(html, /\sstyle=/)
  // What the Board asks of the server, read in its source: the Board's first render is its
  // loading, so no route reaches the request. A read asks for the page the Board holds — the
  // ref, never a snapshot of the epoch under the same name: limit=undefined was the server's
  // default page, and «Show more» read the same cards again. The page is taken as the read
  // starts and travels with its answer: the table tells a lane the server cut by an answer
  // shorter than the page of its own read, never the page as it stands.
  const readOne = source('board.jsx')
  const ask = readOne.slice(readOne.indexOf('const readOne = useCallback('), readOne.indexOf('// publish puts one bundle'))
  assert.match(ask, /const asked = page\.current\n\s+return start\.current\(slug, api\.get\(`\$\{apiBase\(slug\)\}\/tasks\/board\?limit=\$\{asked\}`\)\)/)
  assert.match(ask, /publish\(slug, read\.value, read\.error, asked\)/)
  assert.doesNotMatch(ask, /const page\b/)
  assert.match(readOne, /function publish\(slug, board, err, asked\) \{[\s\S]*?\[slug\]: asked \}[\s\S]*?setAsks\(nextAsks\)/)
  assert.match(readOne, /stuckLanes\(answers\.map\(\(slug\) => \(\{ slug, board: boards\[slug\] \}\)\), \(slug\) => asks\[slug\]\)/)
  assert.match(readOne, /handle=\{tableApi\}\s+stuck=\{stuck\}/)
  // The switch «Inspect» names what it does only while it is on: a badge then, and never a word of it while it is off.
  const off = bundle.inspectSwitch(false)
  assert.equal(off, '<label class="inspect-switch" title="Inspect: reads are not counted"><input type="checkbox" role="switch"/>Inspect</label>')
  assert.equal(bundle.inspectSwitch(true), '<label class="inspect-switch" title="Inspect: reads are not counted"><input type="checkbox" role="switch" checked=""/>Inspect</label><p class="chip inspect-badge" role="status">Inspect: reads are not counted</p>')
  // What the reader and the search ask of the server, read in their source: a route's first render
  // is its loading, so no render reaches the request. The address each asks for is made by withInspect
  // from the switch's state — `inspect=true` while it is on, and nothing added while it is off.
  const pane = source('browse.jsx')
  const paneRead = pane.slice(pane.indexOf('function ConceptPane('), pane.indexOf('const lease = useFetch('))
  assert.match(paneRead, /const inspect = useInspect\(\)\n\s+const q = useFetch\(withInspect\(`\$\{apiBase\(slug\)\}\/concepts\/\$\{encKey\(path\)\}`, inspect\), refreshKey\)/)
  const search = source('search.jsx')
  assert.match(search, /api\.get\(withInspect\(`\/api\/admin\/search\?\$\{params\}&mode=\$\{id\}`, inspect\)\)/)
  assert.doesNotMatch(search + pane, /inspect=false/)
  // The facts under the reader — the chunks' first page and a next page of them, the versions' list and
  // the two versions of the compare — are asked through withInspect from the same switch. useFetch is
  // keyed by its address, and the address is made of the switch's state: a move of the switch changes
  // it, and the read is asked again; a next page is asked as the switch stands when it is asked for.
  const chunks = pane.slice(pane.indexOf('function Chunks('), pane.indexOf('\nfunction ', pane.indexOf('function Chunks(') + 1))
  const versions = pane.slice(pane.indexOf('function Versions('), pane.indexOf('\nfunction ', pane.indexOf('function Versions(') + 1))
  assert.match(chunks, /const inspect = useInspect\(\)\n\s+const first = useFetch\(withInspect\(`\$\{apiBase\(slug\)\}\/chunks\/\$\{encKey\(path\)\}`, inspect\)\)/)
  assert.match(chunks, /api\.get\(withInspect\(`\$\{apiBase\(slug\)\}\/chunks\/\$\{encKey\(path\)\}\?after=\$\{enc\(tail\)\}`, inspect\)\)/)
  assert.match(versions, /const inspect = useInspect\(\)\n\s+const list = useFetch\(withInspect\(`\$\{apiBase\(slug\)\}\/versions\/\$\{encKey\(view\.path\)\}`, inspect\)\)/)
  assert.match(versions, /const one = useFetch\(picked \? withInspect\(`\$\{apiBase\(slug\)\}\/version\/\$\{picked\}\/\$\{encPath\(view\.path\)\}`, inspect\) : null\)/)
  assert.match(versions, /const two = useFetch\(other \? withInspect\(`\$\{apiBase\(slug\)\}\/version\/\$\{other\}\/\$\{encPath\(view\.path\)\}`, inspect\) : null\)/)
  assert.doesNotMatch(pane, /useFetch\(`\$\{apiBase\(slug\)\}\/(chunks|versions|version)\//)
  assert.doesNotMatch(pane, /api\.get\(`\$\{apiBase\(slug\)\}\/chunks\//)
  assert.match(pane, /\}, \[url, key, tick\]\)/)

  // The cards under the open work (`home-widgets.jsx`), as Today draws them from a read's state — the
  // words with data and without. The documents, tasks and bundles below are invented.
  // New documents: nothing written in the week; the count, the count by bundle and the rows, each a way to its concept — the
  // title, or the path when the file has none; a session without the admin scope, which is never asked; a failure.
  const recent = { days: 7, concepts: 9, by_bundle: [{ bundle: 'notes', concepts: 7 }, { bundle: 'ops', concepts: 2 }], newest: [
    { bundle: 'notes', path: 'notes/proofs', title: 'The proofs', created_at: '2026-12-18T10:00:00Z' },
    { bundle: 'ops', path: 'ops/roll', title: '', created_at: '2026-12-17T10:00:00Z' },
  ] }
  const nothingNew = bundle.newDocuments({ ...recent, concepts: 0, by_bundle: [], newest: [] })
  assert.match(nothingNew, /<h2 id="today-new">New documents<\/h2>/)
  assert.match(nothingNew, /<p class="muted">Nothing was first written in the last 7 days\.<\/p>/)
  assert.doesNotMatch(nothingNew, /today-documents|class="num"|today-by-bundle/)
  const someNew = bundle.newDocuments(recent)
  assert.match(someNew, /<p class="today-counts"><span class="num">9<\/span> first written in the last 7 days<\/p>/)
  assert.match(someNew, /<a href="\/admin\/browse\/notes">notes<\/a> <span class="num">7<\/span><\/span><span><a href="\/admin\/browse\/ops">ops<\/a> <span class="num">2<\/span>/)
  // The path of a document breaks between its segments — each a box of its own, never cut inside — and its day is a stamp (When).
  assert.match(someNew, /<a href="\/admin\/browse\/notes\/notes\/proofs">The proofs<\/a><small class="today-what-path"><span class="today-slug">notes<\/span> · <span class="today-seg">notes<\/span>\/<span class="today-seg">proofs<\/span><\/small>/)
  assert.match(someNew, /<a href="\/admin\/browse\/ops\/ops\/roll">ops\/roll<\/a><small class="today-what-path"><span class="today-slug">ops<\/span> · <span class="today-seg">ops<\/span>\/<span class="today-seg">roll<\/span><\/small>/)
  assert.equal((someNew.match(/<span class="today-day"><time [^>]*>[^<]*ago<\/time><\/span>/g) ?? []).length, 2, 'the stamp of each row')
  assert.doesNotMatch(someNew, /Reading…|created_at|<span class="today-day">[A-Z][a-z]{2} \d{1,2}<\/span>/, 'no bare month and day')
  assert.doesNotMatch(someNew, /today-trend/, 'no pair answered: the number stands alone')
  const memberNew = bundle.newDocuments(recent, false)
  assert.match(memberNew, /<p class="muted">The documents first written in the week are an administrator’s read\.<\/p>/)
  assert.doesNotMatch(memberNew, /today-documents|Reading…|class="num"/)
  const failedNew = bundle.newDocuments(null, true, { status: 500, detail: 'The engine is away.' })
  assert.match(failedNew, /<strong>capsa answered 500\.<\/strong> The engine is away\./)
  assert.match(failedNew, /Try again/)
  assert.doesNotMatch(failedNew, /Reading…|today-documents/)
  assert.match(bundle.newDocuments(null), /Reading…/, 'the read on its way')

  // The trend's line (`Trend`, `home-trends.js`) under a number the route paired: the arrow and the difference — up, down,
  // flat; +3, −3, ±0 — and the words the line is read by, out of sight; no colour of good or bad is the line's. A number
  // the route did not pair — absent with a why, or no answer — draws no line. Every line stands under its number.
  const line = bundle.trendLine({ thisWeek: 12, lastWeek: 9 })
  assert.match(line, /<span class="today-trend"><span aria-hidden="true">↑ \+3<\/span><span class="sr-only">12 this week, 9 last week, up by 3<\/span><\/span>/)
  assert.match(bundle.trendLine({ thisWeek: 7, lastWeek: 10 }), /<span aria-hidden="true">↓ −3<\/span><span class="sr-only">7 this week, 10 last week, down by 3<\/span>/)
  assert.match(bundle.trendLine({ thisWeek: 7, lastWeek: 7 }), /<span aria-hidden="true">→ ±0<\/span><span class="sr-only">7 this week, 7 last week, the same as last week<\/span>/)
  assert.doesNotMatch(bundle.trendLine({ thisWeek: 1200, lastWeek: 1 }), /today-trend-term|Searches that found nothing/, 'the line names nothing: it stands under its number')
  assert.equal(bundle.trendLine(null), '', 'no pair, no line')
  const trendedNew = bundle.newDocuments(recent, true, null, { new_documents: { kind: 'events', this_week: 9, last_week: 6 }, edges: { why: 'a link carries no time' } })
  assert.match(trendedNew, /<span class="num">9<\/span> first written in the last 7 days<span class="today-trend"><span aria-hidden="true">↑ \+3<\/span><span class="sr-only">9 this week, 6 last week, up by 3<\/span><\/span><\/p>/)
  assert.match(bundle.newDocuments(recent, true, null, { new_documents: { why: 'not recorded' } }), /first written in the last 7 days<\/p>/, 'a why is no line')
  // The overview: the line stands under the bundles and the concepts, never under the edges and the indexed chunks, which have no pair.
  const figures = bundle.overview({ bundles: { kind: 'state', this_week: 2, last_week: 1 }, concepts: { kind: 'state', this_week: 8, last_week: 11 } })
  assert.match(figures, /<dd>2<span class="today-trend"><span aria-hidden="true">↑ \+1<\/span><span class="sr-only">2 this week, 1 last week, up by 1<\/span><\/span><\/dd>/)
  assert.match(figures, /<dd>8<span class="today-trend"><span aria-hidden="true">↓ −3<\/span><span class="sr-only">8 this week, 11 last week, down by 3<\/span><\/span><\/dd>/)
  assert.equal((figures.match(/class="today-trend"/g) ?? []).length, 2, 'two numbers paired, two lines')
  assert.match(figures, /<dd>3<\/dd>/, 'the edges stand alone')
  assert.doesNotMatch(bundle.overview({ bundles: { why: 'no record' }, concepts: { kind: 'state', this_week: 1 } }), /today-trend/, 'a why and a torn pair are no line')
  assert.doesNotMatch(bundle.overview(undefined), /today-trend/, 'no answer yet')

  // Leases that ran out: none, over a task in progress that holds no lease; a lease that ran out — held by whom since when and
  // when it ran out —, a lane past its page, and a bundle whose board was not read; the listing itself not read. A lane cut
  // by its page says so with rows or without them: the same board, cut, never says that no lease ran out.
  const ranLease = { holder: 'worker-7', claimed_at: '2026-12-18T09:00:00Z', expires_at: '2026-12-18T10:00:00Z' }
  const attentionBoard = (slug, cards, more = false) => ({ bundle: slug, total: cards.length, lanes: [{ lane: 'attention', count: cards.length, cards, more, attention: { in_progress: cards.length } }] })
  const noLease = [{ path: 'tasks/nobody', status: 'in_progress' }]
  const ofNotes = (data) => ({ bundles: [{ slug: 'notes' }], answers: new Map([['notes', { data }]]) })
  const quietLeases = bundle.expiredLeases(ofNotes(attentionBoard('notes', noLease)))
  assert.match(quietLeases, /<h2 id="today-leases">Leases that ran out<\/h2>/)
  assert.match(quietLeases, /<p class="muted">No lease has run out\.<\/p>/)
  assert.doesNotMatch(quietLeases, /today-counts|today-work|Try again|Reading|today-caption/)
  const cutLeases = bundle.expiredLeases(ofNotes(attentionBoard('notes', noLease, true)))
  assert.match(cutLeases, /<p class="muted today-caption">Counted over the cards the boards answer — a lane holds more than this card reads\.<\/p>/, 'a lane cut by its page is said with no row among the cards answered')
  assert.doesNotMatch(cutLeases, /No lease has run out|today-counts|today-work/, 'a board read in part is no complete empty answer')
  const ran = bundle.expiredLeases({
    bundles: [{ slug: 'notes' }, { slug: 'ops' }],
    answers: new Map([['notes', { data: attentionBoard('notes', [{ path: 'tasks/one', title: 'One', status: 'in_progress', health: 'ran_out', lease: ranLease }], true) }], ['ops', { error: { status: 404, detail: 'The tasks plugin is off.' } }]]),
  })
  assert.match(ran, /<p class="today-counts"><span class="num">1<\/span> ran out and not released<\/p>/)
  assert.match(ran, /<a href="\/admin\/board\/notes" class="today-task">/)
  assert.match(ran, /<span class="today-task-title">One<\/span><span class="today-task-path"><span class="today-slug">notes<\/span> · tasks\/one<\/span>/)
  assert.match(ran, /held by worker-7 since <time /)
  assert.match(ran, /ran out <time /)
  assert.match(ran, /<p class="muted today-caption">Counted over the cards the boards answer — a lane holds more than this card reads\.<\/p>/)
  assert.match(ran, /its board was not read — capsa answered 404\. The tasks plugin is off\./)
  assert.match(ran, /Try again/)
  assert.doesNotMatch(ran, /No lease has run out|Reading the boards/)
  assert.match(bundle.expiredLeases({ bundles: null, error: { status: 0, detail: 'The server may be down.' }, answers: new Map() }), /<strong>capsa did not answer\.<\/strong> The server may be down\./)
  assert.match(bundle.expiredLeases({ bundles: [{ slug: 'notes' }], answers: new Map() }), /Reading the boards…/)
  assert.match(bundle.expiredLeases({ bundles: [], answers: new Map() }), /No bundle holds a task yet\./)

  // Stale concepts: none; the bundles with any named, the worst first, each a way to its hygiene, the count their sum.
  const cleanStale = bundle.staleCard({ bundles: [{ slug: 'notes' }], answers: new Map([['notes', { data: { stale: 0 } }]]) })
  assert.match(cleanStale, /<h2 id="today-stale">Stale concepts<\/h2>/)
  assert.match(cleanStale, /<p class="muted">No concept is stale in the bases you reach\.<\/p>/)
  assert.doesNotMatch(cleanStale, /today-counts|today-work/)
  const stale = bundle.staleCard({ bundles: [{ slug: 'notes' }, { slug: 'play' }], answers: new Map([['notes', { data: { stale: 3 } }], ['play', { data: { stale: 11 } }]]) })
  assert.match(stale, /<p class="today-counts"><span class="num">14<\/span> stale in <span class="num">2<\/span> bases<\/p>/)
  assert.match(stale, /<a href="\/admin\/hygiene\/play" class="today-task">/)
  assert.match(stale, /<span class="today-held">11 stale<\/span>/)
  assert.ok(stale.indexOf('/admin/hygiene/play') < stale.indexOf('/admin/hygiene/notes'), 'the worst first')
  assert.doesNotMatch(stale, /No concept is stale/)
  assert.match(bundle.staleCard({ bundles: null, answers: new Map() }), /Reading…/)
  // One base with a stale concept is one base.
  assert.match(bundle.staleCard({ bundles: [{ slug: 'play' }], answers: new Map([['play', { data: { stale: 2 } }]]) }), /<span class="num">2<\/span> stale in <span class="num">1<\/span> base<\/p>/)

  // A row of the Trash: its name, its path segment by segment, the day of its deletion, the version it was
  // deleted at and its days left; the button stands for a session that may write where the route says the
  // restore would take it. A row the restore would not take shows the reason and no button — for anybody.
  const lost = (extra) => ({ path: 'guide/run.md', type: 'Note', title: 'How to run', version: 3, deleted_at: '2026-12-12T09:00:00Z', days_left: 12, restorable: true, ...extra })
  const restorable = bundle.trashRow(lost({}))
  assert.match(restorable, /<strong>How to run<\/strong>/)
  assert.match(restorable, /<span class="trash-seg">guide<\/span>\/<span class="trash-seg">run\.md<\/span>/)
  assert.match(restorable, /<time dateTime="2026-12-12T09:00:00Z">[^<]+<\/time> \(<time class="when"/, 'the day of the deletion, and its age')
  assert.match(restorable, /<span class="mono">v3<\/span>/)
  assert.match(restorable, /12 days left/)
  assert.match(restorable, /<button type="button" class="btn btn-quiet"[^>]*>Restore<\/button>/)
  assert.doesNotMatch(restorable, /trash-why|Purge|purge now/)
  const live = bundle.trashRow(lost({ restorable: false, reason: 'live' }))
  assert.match(live, /A live concept stands at this path: the restore would answer a conflict\./)
  assert.doesNotMatch(live, /<button/, 'a path that is live again has no button')
  const leased = bundle.trashRow(lost({ restorable: false, reason: 'lease', days_left: 0 }))
  assert.match(leased, /A task’s live lease sits on it: it waits until the lease runs out\./)
  assert.match(leased, /Goes at the worker’s next pass/)
  assert.doesNotMatch(leased, /<button/)
  assert.doesNotMatch(bundle.trashRow(lost({}), false), /<button/, 'a reader is offered no restore')
  assert.match(bundle.trashRow(lost({ title: '' }), false), /<strong>run\.md<\/strong>/, 'a row without a title is named by its last segment')

  // The bell: quiet at zero — no number, and the label says none — and the count drawn at one and at many;
  // the button names the dialog it opens and whether it is open.
  const silent = bundle.bell(0)
  assert.match(silent, /aria-label="Notifications: none to see"/)
  assert.doesNotMatch(silent, /bell-count/)
  assert.match(silent, /aria-haspopup="dialog"/)
  assert.match(silent, /aria-expanded="false"/)
  assert.match(bundle.bell(1), /aria-label="Notifications: 1 to see"/)
  assert.match(bundle.bell(1), /<span class="bell-count num">1<\/span>/)
  assert.match(bundle.bell(12, true), /<span class="bell-count num">12<\/span>/)
  assert.match(bundle.bell(12, true), /aria-expanded="true"/)

  // The panel: three groups, each row's link, «more» where the page was cut, and «Mark all seen». The rows
  // below are invented for the test.
  const bellStamp = '2026-12-20T09:00:00Z'
  const bellCentre = {
    leases: { rows: [{ key: 'lease:9', bundle: 'ops', path: 'tasks/a', at: bellStamp, version: 2 }], more: true, error: null },
    imports: { rows: [{ key: 'import:77', bundle: 'ops', at: bellStamp, status: '500', seq: 77 }], more: false, error: null },
    misses: { rows: [{ key: 'miss:31', words: 'words of a question', times: 4, bundle: 'ops', at: bellStamp, row: {} }], more: false, error: null },
  }
  const bellPanel = bundle.panel({ centre: bellCentre, counts: { leases: 1, imports: 1, misses: 1, total: 3 } })
  assert.match(bellPanel, /<h3 id="notifications-leases">A lease ran out<span class="num notifications-n">1<\/span>/)
  assert.match(bellPanel, /<h3 id="notifications-imports">An import failed<span class="num notifications-n">1<\/span>/)
  assert.match(bellPanel, /<h3 id="notifications-misses">Asked and not found<span class="num notifications-n">1<\/span>/)
  assert.match(bellPanel, /the lease ran out on <a[^>]*href="\/admin\/browse\/ops\/tasks\/a"[^>]*>tasks\/a<\/a> in <a[^>]*href="\/admin\/board\/ops"/)
  assert.match(bellPanel, /the janitor put the task back to open/)
  assert.match(bellPanel, /More on the feed/)
  assert.match(bellPanel, /the import of <a[^>]*href="\/admin\/browse\/ops"[^>]*>ops<\/a> answered 500\. <a[^>]*href="\/admin\/journal"/)
  assert.doesNotMatch(bellPanel, /changed something/, 'a status is reported without asserting a change')
  // A weak answer is not an empty one: the row's own result fields say which.
  const weak = bundle.panel({ centre: { ...bellCentre, misses: { ...bellCentre.misses, rows: [{ ...bellCentre.misses.rows[0], hits: 3 }] } }, counts: { leases: 1, imports: 1, misses: 1, total: 3 } })
  assert.match(weak, /asked 4 times, found little — 3 hits: /)
  assert.match(bundle.panel({ centre: { ...bellCentre, misses: { ...bellCentre.misses, rows: [{ ...bellCentre.misses.rows[0], hits: 1 }] } } }), /found little — 1 hit: /)
  assert.doesNotMatch(bellPanel, /\/\/ Three groups/, 'the explanation is a comment, not text of the panel')
  assert.doesNotMatch(bellPanel, /More in the journal/, 'a group that is whole names no cut')

  assert.match(bellPanel, /href="\/admin\/journal"/)
  assert.match(bellPanel, /asked 4 times, found nothing: <span class="notifications-words"><a[^>]*href="\/admin\/search"[^>]*>words of a question<\/a><\/span> in ops/)
  assert.match(bellPanel, /<li class="is-new">/, 'a row not yet seen carries the mark')
  assert.match(bellPanel, /<button type="button" class="btn btn-primary">Mark all seen<\/button>/)
  assert.doesNotMatch(bellPanel, /Nothing to see/, 'three groups with rows have no empty state')
  // The empty state names the window; at no row to see, «Mark all seen» stands disabled.
  const bellNone = { leases: { rows: [], more: false, error: null }, imports: { rows: [], more: false, error: null }, misses: { rows: [], more: false, error: null } }
  const bellEmpty = bundle.panel({ centre: bellNone, counts: { leases: 0, imports: 0, misses: 0, total: 0 } })
  assert.match(bellEmpty, /Nothing to see in the last 7 days: no lease ran out, no import answered an error and no question of the week went unanswered/)
  // A group that is cut — the window was not covered — keeps its notice and its screen link, and the global
  // empty state stands away: the panel never says that nothing failed of a window it did not cover.
  const bellCut = bundle.panel({ centre: { ...bellNone, imports: { rows: [], more: true, error: null } }, counts: { leases: 0, imports: 0, misses: 0, total: 0 } })
  assert.doesNotMatch(bellCut, /Nothing to see/, 'a cut group keeps the global empty state away')
  assert.match(bellCut, /More in the journal · <a[^>]*href="\/admin\/journal"/, 'a cut group keeps its notice and its screen link')
  // The cut group's own line says what it covered — the part of the window that was read — never the window.
  assert.match(bellCut, /Nothing in the part of the last 7 days that was read: the page was cut inside the window\./)
  assert.equal(bellCut.match(/Nothing in the last 7 days\./g)?.length, 2, 'the line of a whole window stands for the two whole groups alone')
  assert.doesNotMatch(bellEmpty, /<h3/, 'the empty state stands alone: no group is drawn under it')
  assert.match(bellEmpty, /<button type="button" class="btn btn-primary" disabled="">Mark all seen<\/button>/)
  assert.doesNotMatch(bellEmpty, /href="\/admin\/logs"/, 'an empty group links to no screen')
  // A route that failed is said in its group alone, with the way to ask again.
  const bellFailed = bundle.panel({ centre: { ...bellNone, imports: { rows: [], more: false, error: new Error('HTTP 500.') } }, counts: null })
  assert.match(bellFailed, /This group could not be read/)
  assert.match(bellFailed, /Try again/)
  assert.doesNotMatch(bellFailed, /Nothing to see/)

  // A hit of the Search: its snippet with the query's terms marked — children of the text, never a markup string —
  // the whole passage under «More» where the snippet is a part of it, the counters of the document where a row
  // stands, «never opened» where none does and «Counters unavailable» where the answer says the read failed. Every
  // word below is invented for the test.
  const hit = {
    bundle: 'notes', path: 'dir/run', type: 'Note', title: 'Run', status: 'stable', trust_tier: 'unverified', version: 1, ord: 0,
    source: 'word', score: 0.42, text: 'To restore the base, run the script. Then read the log.', heading: 'Restore',
    snippet: 'To restore the base, run the script.',
    reads: { opened: 3, shown: 9, use: 3.012 },
  }
  const html = bundle.hit(hit, 'restore RUN')
  assert.match(html, /<p class="hit-text">To <mark>restore<\/mark> the base, <mark>run<\/mark> the script\.<\/p>/)
  assert.doesNotMatch(html, /<mark>Then/, 'the passage is not marked: the snippet alone is')
  assert.match(html, /<details class="hit-more"><summary>More<\/summary><p class="hit-text">To restore the base, run the script\. Then read the log\.<\/p><\/details>/, 'the whole passage stands under More')
  assert.match(html, /<span class="hit-reads">opened 3 · shown 9 · use 3\.012<\/span>/)
  // No counter stands: «never opened»; a snippet that is the whole passage has no More; a term of another case is not
  // the text's own: a hit that holds none of the terms is marked nowhere.
  const bare = { ...hit, reads: undefined, snippet: hit.text }
  const plain = bundle.hit(bare, 'lighthouse')
  assert.match(plain, /<span class="hit-reads">never opened<\/span>/)
  assert.doesNotMatch(plain, /<mark/, 'a hit of the vector leg may hold none of the terms: no mark, the snippet as it is')
  assert.doesNotMatch(plain, /hit-more/, 'no More where the snippet is the whole passage')
  // The read of the counters failed: the hit stays, its snippet marked, and its counters are said unavailable — never
  // «never opened», which a successful read alone may say.
  const unread = bundle.hit(bare, 'restore', true)
  assert.match(unread, /<span class="hit-reads">Counters unavailable<\/span>/)
  assert.doesNotMatch(unread, /never opened/)
  assert.match(unread, /<mark>restore<\/mark>/, 'the hit is kept with its marks')
  // A term is text, never markup: a query that spells a tag marks nothing and renders nothing of its own.
  assert.doesNotMatch(bundle.hit(hit, '<b>restore</b>'), /<b>|&lt;b&gt;/, 'the query’s letters alone are terms: b and restore, the tag never rendered')
})

// The curator's mode of Browse: the toggle is an administrator's alone, the open document's bar
// carries the three verdicts, and the checked rows' bar the two a mass takes — then its figures.
// The paths and the answers below are invented for the test.
test('the curator’s mode: the toggle for an administrator and not for a reader; the bar, the checked rows’ bar', async (t) => {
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
  const bundle = await import(pathToFileURL(path.join(out, file)).href)
  const admin = { login: 'ada', role: 'admin' }
  const reader = { login: 'bo', role: 'user', bases: [{ slug: 'notes', level: 'read' }] }
  const asAdmin = bundle.rendered(admin, '/browse/notes?curator=1')
  assert.match(asAdmin, /Curator/, 'the toggle stands in the catalogue’s bar')
  assert.match(asAdmin, /curator-toggle/)
  assert.match(asAdmin, /checked=""/, 'on when the address names it')
  assert.match(bundle.rendered(admin, '/browse/notes'), /Curator/, 'the toggle stands for an administrator outside the mode')
  assert.doesNotMatch(bundle.rendered(reader, '/browse/notes?curator=1'), /Curator|curator/, 'a reader sees no trace of the mode')

  const view = { path: 'howto/run', title: 'Run', type: 'How-to', status: 'stable', version: 4, stale: true }
  const bar = bundle.curatorBar({ slug: 'notes', view, rows: [{ path: 'howto/walk', version: 2 }] })
  assert.match(bar, /aria-label="Curator"/)
  assert.match(bar, /Stale/, 'the document’s standing')
  for (const label of ['Current', 'Stale', 'Duplicate']) assert.match(bar, new RegExp('>' + label + '<'), label)
  assert.equal((bar.match(/<button/g) || []).length, 3, 'the verdicts alone: a dialog opens on a click, never at the render')
  const fresh = bundle.curatorBar({ slug: 'notes', view: { ...view, stale: false }, rows: [] })
  assert.match(fresh, /Current\./)

  const empty = bundle.massBar({ count: 0, mass: null })
  assert.match(empty, /0 checked/)
  assert.match(empty, /Current/, 'a mass takes Current')
  assert.match(empty, /Stale/, 'and Stale')
  assert.doesNotMatch(empty, /Duplicate/, 'never Duplicate: each names its kept one')
  assert.equal((empty.match(/disabled=""/g) || []).length, 2, 'nothing checked: nothing to take')
  assert.equal((bundle.massBar({ count: 3, mass: null }).match(/disabled=""/g) || []).length, 0)
  const answers = [
    { path: 'a/1', outcome: 'written' },
    { path: 'a/2', outcome: 'already' },
    { path: 'a/3', outcome: 'failed', reason: 'a/3: capsa answered 403 — no' },
  ]
  const after = bundle.massBar({ count: 0, mass: { verdict: 'current', queue: ['a/1', 'a/2', 'a/3', 'a/4'], items: [], answers, running: false } })
  assert.match(after, /1 written · 1 already · 1 failed · 1 left/, 'a stopped run names how many are left')
  assert.match(after, /Gone or changed since, skipped: a\/2/, 'a document gone or changed since is skipped and named')
  assert.match(after, /First failure — a\/3: capsa answered 403 — no/)
  assert.match(after, /Continue with the rest/)
  const over = bundle.massBar({ count: 0, mass: { verdict: 'stale', queue: ['a/1'], items: [], answers: [{ path: 'a/1', outcome: 'written' }], running: false } })
  assert.doesNotMatch(over, /Continue with the rest/, 'nothing is left to go on with')
  assert.match(over, /Dismiss/)
  assert.doesNotMatch(bundle.massBar({ count: 0, mass: { queue: ['a/1'], items: [], answers: [], running: true } }), /Continue with the rest/, 'not while it runs')

  // The run lives in its dialog: the confirm does not close it. While the requests go it is locked — busy, Close
  // disabled, no way on — and its body is the live figures; at a stop the first failure stands with «Continue
  // with the rest» and Close; at the end Close alone. A dialog that closed at its confirm left the run to go on
  // under a page its modal no longer held, and a failure stopped it with no figure and no line to say so.
  const asked = { verdict: 'current', paths: ['a/1', 'a/2', 'a/3'], items: [] }
  const run = (answers, running, queue = ['a/1', 'a/2', 'a/3']) => ({ verdict: 'current', queue, items: [], answers, running })
  const asking = bundle.massDialog({ asked, mass: null })
  assert.match(asking, /Current — 3 documents\?/, 'the question while it asks')
  assert.match(asking, /Do nothing/, 'the safe answer')
  assert.match(asking, /Confirm them current/)
  assert.doesNotMatch(asking, /aria-busy|Close|written ·/, 'no trace of a run')
  // An earlier mass's summary stands on the bar: a dialog that asks is not that run's.
  assert.doesNotMatch(bundle.massDialog({ asked, mass: run(answers, false) }), /written ·|Close/, 'the last run’s figures are the bar’s, not the asking dialog’s')
  const going = bundle.massDialog({ asked: { ...asked, started: true }, mass: run(answers.slice(0, 2), true) })
  assert.match(going, /aria-busy="true"/, 'locked while its requests go')
  assert.match(going, /Current — 3 documents</, 'no question once it runs')
  assert.match(going, /1 written · 1 already · 0 failed/, 'the live figures')
  assert.match(going, /Gone or changed since, skipped: a\/2/, 'each one gone or changed since is named')
  assert.match(going, /<button[^>]*disabled=""[^>]*>Close<\/button>/, 'Close is there and not enabled')
  assert.doesNotMatch(going, /Continue with the rest|Do nothing|Confirm them current/, 'no way on and no way out while it runs')
  const stopped = bundle.massDialog({ asked: { ...asked, started: true }, mass: run(answers, false, ['a/1', 'a/2', 'a/3', 'a/4']) })
  assert.doesNotMatch(stopped, /aria-busy/, 'the lock is lifted at a stop')
  assert.match(stopped, /First failure — a\/3: capsa answered 403 — no/, 'the first failure is told inside the dialog')
  assert.match(stopped, /Continue with the rest/, 'and the rest is offered')
  assert.match(stopped, /<button[^>]*autofocus=""[^>]*>Close<\/button>/, 'Close is enabled, and focused')
  assert.equal((stopped.match(/disabled=""/g) || []).length, 0)
  // A failure on the last document leaves nothing to go on with: the line and Close.
  const lastFailed = bundle.massDialog({ asked: { ...asked, started: true }, mass: run(answers, false) })
  assert.match(lastFailed, /First failure/)
  assert.doesNotMatch(lastFailed, /Continue with the rest/, 'nothing is left to go on with')
  const ended = bundle.massDialog({ asked: { ...asked, started: true }, mass: run([{ path: 'a/1', outcome: 'written' }], false, ['a/1']) })
  assert.match(ended, /1 written · 0 already · 0 failed/)
  assert.doesNotMatch(ended, /Continue with the rest|First failure|aria-busy|disabled/, 'at the end Close alone')
  assert.match(ended, />Close<\/button>/)

  // The write's shape is read in the page's source: no effect runs under the server renderer, so
  // no render reaches a request. Stale is the DELETE route with superseded_by, never without it.
  const page = readFileSync(path.join(ui, 'src', 'browse.jsx'), 'utf8')
  assert.match(page, /const curator = admin && queryParam\('curator'\) === '1'/, 'the mode is an administrator’s, from the address')
  assert.match(page, /requestOf\(verdict, slug, view\.path, \{ keyOf: encKey, version: view\.version/)
  assert.match(page, /mayCheck\(c\) &&/, 'a Task’s row has no checkbox')
  // A document opened without the mode renders for a reader and an administrator: the route was never among
  // ROUTES, and the ordinary document's branch read a name it did not have — every reader's Browse crashed on
  // a document while the tests were green.
  for (const [who, me] of [['a reader', reader], ['an administrator', admin]]) {
    const doc = bundle.rendered(me, '/browse/notes/howto/run')
    assert.match(doc, /Loading howto\/run/, `${who}: the ordinary document’s first render`)
    assert.doesNotMatch(doc, /curator-check|aria-label="Curator"/, `${who}: no trace of the mode`)
  }
  // After a reload no list stands — the walker has no origin and no next — and the mode's walk goes on by the
  // catalogue's rows as the screen holds them.
  const item = { bundle: 'notes', path: 'howto/run' }
  assert.equal(bundle.walker.place(item), null, 'no list stands after a reload')
  assert.equal(bundle.walker.step(1), null, 'and the walker’s next is none')
  assert.equal(bundle.nextOf([{ path: 'howto/run' }, { path: 'howto/walk' }], 'howto/run').path, 'howto/walk')
  assert.match(page, /const byRows = curator && here\?\.kind !== 'catalogue'/, 'in the mode the walk follows the catalogue’s rows, the walker’s list only where it is the catalogue')
  // The rows are read when the answer comes — from the ref the catalogue writes after each of its commit — never
  // from the rows the request started under: a sort reversed while it waited sent the walk by the old order.
  assert.match(page, /if \(rowsRef\) rowsRef\.current = q\.data \? rows : null/, 'the catalogue keeps the rows as the screen holds them')
  assert.match(page, /rowsRef=\{listed\}/)
  assert.match(page, /const next = byRows \? nextOf\(listed\.current, path\) : null/, 'the next document of the rows as they stand at the answer')
  assert.doesNotMatch(page, /onVerdict\(written, line, listed\)/, 'no closure over the rows at the start')
  assert.match(page, /const target = byRows \? \(next && \{ bundle: slug, path: next\.path }\) : walker\.step\(1\)/)
  // A mass dispatches the snapshot its confirmation opened with — never a lookup in the rows, which a reload
  // under the dialog empties for a moment.
  assert.match(page, /items: snapshotted\(marked, rows\)/, 'the snapshot is taken when the dialog opens')
  assert.match(page, /onMass\(massAsked\.verdict, massAsked\.items\)/)
  // The run lives in the dialog: the confirm keeps it open (started) and the run goes on under its lock.
  const confirm = page.slice(page.indexOf('onConfirm={() => {', page.indexOf('<MassDialog')), page.indexOf('onContinue={onResume}'))
  assert.match(confirm, /setMassAsked\(\{ \.\.\.massAsked, started: true \}\)/, 'the confirm marks the dialog the run’s')
  assert.doesNotMatch(confirm, /setMassAsked\(null\)/, 'and does not close it')
  assert.match(page, /locked=\{running\}/, 'locked while its requests go')
  assert.match(page, /onResume=\{\(\) => mass && startMass\(mass\.verdict, restItems\(mass\), mass\)\}/, 'the rest goes on with the mass before it')
  assert.match(page, /answers: \[\.\.\.\(before\?\.answers \|\| \[\]\), \.\.\.changed, \.\.\.answers\]/, 'the figures of a run that goes on are the mass’s, not the rest’s alone')
  assert.match(page, /const run = asked\.started \? mass : null/, 'a dialog that asks shows no earlier run')
  assert.doesNotMatch(page, /rows\.find\(\(c\) => c\.path === p\)\?\.version/, 'no version is read from the rows at the confirm')
  // A route change that leaves the screen that showed a running mass — browser Back to another section unmounts
  // Bundle under the modal — stops the run: the request in flight ends, no next one goes, and the answers stay in the
  // bundle's own record, the bar carrying the rest with «Continue with the rest» when the mode is entered again.
  assert.match(page, /runMass\(fresh, ask, \(soFar\) => show\(soFar, true\), \(\) => !alive\.current\)/, 'the run asks after each answer whether its screen stands')
  assert.match(page, /alive\.current = curator/, 'it stands while the mode is on the screen')
  assert.match(page, /useSyncExternalStore\(watchMass, \(\) => massOf\(slug\), \(\) => massOf\(slug\)\)/, 'a Bundle reads the record as it stands when it mounts — a mass left behind, or one whose request is still in flight — and is told of every write after')
  assert.match(page, /const setMass = \(next\) => putMass\(slug, next\)/, 'and every tick of it is kept and told')
  // The run's end reaches the screen through the record alone: a Bundle mounted inside one request reads the rows again when the
  // record stops running, as the screen that began the run does — the run writes no component's state.
  assert.match(page, /if \(wasRunning\.current && !runningNow\) setRefreshKey\(\(n\) => n \+ 1\)/, 'a screen that hears the end of a run from the record reads its rows again')
  assert.doesNotMatch(page, /show\(answers, false\)\s*\n\s*setRefreshKey/, 'and the run itself writes no component’s state')
  // A refusal of Stale or of either Duplicate way renders inside its dialog; the line on the bar is the
  // immediate Current's alone.
  const staleDialog = page.slice(page.indexOf('{text && asked.verdict === STALE && ('), page.indexOf('{text && asked.verdict === DUPLICATE && ('))
  const duplicateDialog = page.slice(page.indexOf('{text && asked.verdict === DUPLICATE && ('), page.indexOf('// MassDialog'))
  assert.match(staleDialog, /<Dialog[\s\S]*\{error\?\.in === STALE && <Failure/, 'Stale’s refusal stands inside its dialog')
  assert.match(duplicateDialog, /<Dialog[\s\S]*\{error\?\.in === DUPLICATE && <Failure/, 'each Duplicate way’s refusal stands inside its dialog')
  assert.match(page, /\{error && error\.in === CURRENT && <Failure/, 'the bar’s line is the immediate Current’s alone')
  // The review's candidates are joined to the catalogue's titles by their paths.
  assert.match(page, /twinsOf\(twins\.data\?\.candidates, view\.path, view\.title, rows\)/)
  assert.doesNotMatch(page, /api\.del\(`\$\{apiBase\(slug\)\}\/concepts\/\$\{encKey\(path\)\}`\)/, 'the mode never takes the trash')
})
