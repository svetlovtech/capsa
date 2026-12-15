// The words of the Plugins screen as pure functions over what the two routes
// answer — run by `npm test` (node --test, no dependency). Every plugin and
// every actor below is invented for the test.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import {
  FIXED_LINE,
  KEEPS_LINE,
  NOTHING,
  OFF,
  ON,
  UNKNOWN_TIME,
  WHILE_OFF,
  defaultWords,
  detailWords,
  givesOf,
  originOf,
  refusedWords,
  rowsOf,
  stateWords,
  turnBody,
} from '../src/plugins-data.js'

// A status as GET /api/admin/plugins answers it: the Tasks plugin, on by default and never set.
const tasks = {
  id: 'tasks',
  title: 'Tasks',
  summary: 'Tasks with a lease, and the Board that lists them.',
  default: true,
  enabled: true,
  fixed: false,
  changed_at: null,
  changed_by: '',
  group: 'tasks',
  section: '/board',
}

test('a switch reads On or Off as the service says, and a status that is not one reads Off', () => {
  assert.equal(stateWords(tasks), ON)
  assert.equal(stateWords({ ...tasks, enabled: false }), OFF)
  for (const plugin of [undefined, null, {}, { ...tasks, enabled: 'true' }, { ...tasks, enabled: 1 }]) {
    assert.equal(stateWords(plugin), OFF)
  }
})

test('the list is in the registry’s order — the answer’s — and is never sorted', () => {
  const zeta = { id: 'zeta', title: 'Alpha', enabled: false }
  const alpha = { id: 'alpha', title: 'Zeta', enabled: true }
  assert.deepEqual(rowsOf({ plugins: [zeta, tasks, alpha] }), [zeta, tasks, alpha])
  assert.deepEqual(rowsOf({ plugins: [alpha, zeta] }), [alpha, zeta])
})

test('a row without an id is left out, and an answer that is no list is an empty one', () => {
  assert.deepEqual(rowsOf({ plugins: [tasks, null, { title: 'No id' }, { id: '' }, { id: 7 }] }), [tasks])
  for (const answer of [undefined, null, {}, { plugins: null }, { plugins: 'tasks' }]) assert.deepEqual(rowsOf(answer), [])
})

test('a turn asks the one shape the route takes: a boolean under enabled', () => {
  assert.deepEqual(turnBody(true), { enabled: true })
  assert.deepEqual(turnBody(false), { enabled: false })
  assert.deepEqual(turnBody(undefined), { enabled: false })
  assert.deepEqual(turnBody('on'), { enabled: true })
})

test('what a plugin gives is its section and its tool group, as the registry writes them', () => {
  assert.deepEqual(givesOf(tasks), { section: '/board', group: 'tasks' })
  // «/» is the registry's word for a plugin that gives no section.
  assert.deepEqual(givesOf({ ...tasks, section: '/' }), { section: null, group: 'tasks' })
  assert.deepEqual(givesOf({ ...tasks, section: '', group: '' }), { section: null, group: null })
  assert.deepEqual(givesOf({ ...tasks, group: 'memory' }), { section: '/board', group: 'memory' })
  assert.deepEqual(givesOf(undefined), { section: null, group: null })
})

test('a plugin nobody set stands as the registry says: On by default, or Off', () => {
  assert.deepEqual(originOf(tasks), { default: true, on: true })
  assert.equal(defaultWords(originOf(tasks)), 'On by default')
  const off = { ...tasks, default: false, enabled: false }
  assert.equal(defaultWords(originOf(off)), 'Off by default')
  // A default that is not true is off.
  assert.deepEqual(originOf({ ...tasks, default: 'yes' }), { default: true, on: false })
})

test('the console’s word is dated and signed with the actor as the audit log writes it', () => {
  const at = '2026-12-14T15:50:00Z'
  const set = { ...tasks, enabled: false, changed_at: at, changed_by: 'admin' }
  assert.deepEqual(originOf(set), { changed: true, at, by: 'admin' })
  assert.deepEqual(originOf({ ...set, changed_by: 'api:reviewer' }), { changed: true, at, by: 'api:reviewer' })
  // A time the answer does not carry is null — the page names it in its own
  // way — and a hand not named is somebody.
  assert.deepEqual(originOf({ ...set, changed_at: null }), { changed: true, at: null, by: 'admin' })
  assert.deepEqual(originOf({ ...set, changed_by: '' }), { changed: true, at, by: 'somebody' })
  assert.match(UNKNOWN_TIME, /^[a-z ]+$/)
})

test('the configuration wins: a fixed plugin has the one line, whatever a row of the console says', () => {
  const fixed = { ...tasks, fixed: true, changed_at: '2026-12-14T15:50:00Z', changed_by: 'admin' }
  assert.deepEqual(originOf(fixed), { fixed: true })
  assert.equal(FIXED_LINE, 'Set by CAPSA_PLUGINS in the environment.')
})

test('a refusal is said on its row: a 409 is the configuration’s, any other the turn that did not land', () => {
  const refused = (status) => ({ status, detail: 'capsa: the plugins are named by CAPSA_PLUGINS; change them there' })
  assert.equal(
    refusedWords(tasks, false, refused(409)),
    'Tasks is set by CAPSA_PLUGINS: the environment names the plugins of this installation, and the console cannot change it.',
  )
  assert.equal(refusedWords(tasks, false, refused(500)), 'Tasks was not turned off.')
  assert.equal(refusedWords(tasks, true, refused(0)), 'Tasks was not turned on.')
  assert.equal(refusedWords({ id: 'x' }, true, undefined), 'x was not turned on.')
})

test('the detail is the service’s message in the console’s voice: no prefix, a capital first, a full stop', () => {
  assert.equal(detailWords('capsa: the plugins are named by CAPSA_PLUGINS; change them there'), 'The plugins are named by CAPSA_PLUGINS; change them there.')
  assert.equal(detailWords('the tasks plugin is off.'), 'The tasks plugin is off.')
  assert.equal(detailWords(''), 'capsa did not say why.')
})

test('the paragraph under the list says what docs/plugins.md says: off is gone, and the data stays', () => {
  assert.match(KEEPS_LINE, /nothing is deleted/)
  assert.match(KEEPS_LINE, /its tools, its routes and its screen are back/)
  assert.equal(WHILE_OFF, ' while it is on.')
  assert.equal(NOTHING, 'nothing of the console.')
})

// The switch's contract is pinned in the page's sources: no test renders the
// page in a browser, and these are the lines that hold it.
const source = (file) => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')

test('the switch is a button of the browser’s own with the switch’s role, named by the plugin’s title, and it is disabled for a plugin the configuration fixed', () => {
  const jsx = source('plugins.jsx')
  const button = jsx.slice(jsx.indexOf('<button'), jsx.indexOf('</button>'))
  assert.match(button, /type="button"/)
  assert.match(button, /role="switch"/)
  assert.match(button, /aria-checked=\{on\}/)
  assert.match(button, /aria-label=\{plugin\.title\}/)
  assert.match(button, /disabled=\{busy \|\| plugin\.fixed === true\}/)
  assert.match(button, /\{stateWords\(plugin\)\}/)
  // Space toggles it and the arrows are captured by nothing: no key handler
  // on the page.
  assert.doesNotMatch(jsx, /onKeyDown|onKeyUp|tabIndex/)
  // The page asks the two routes alone, and carries no style attribute.
  assert.match(jsx, /api\.get\('\/api\/admin\/plugins'\)/)
  assert.match(jsx, /api\.put\(`\/api\/admin\/plugins\/\$\{encodeURIComponent\(plugin\.id\)\}`/)
  assert.doesNotMatch(jsx, /\sstyle=/)
})

test('the page asks the session again after a turn — once, with no timer of its own — and its stylesheet moves nothing and writes no size of its own', () => {
  const jsx = source('plugins.jsx')
  assert.match(jsx, /import \{ api, sessionChanged \} from '\.\/api\.js'/)
  // The ask is a page’s own, and the shell reads the session at once (app.jsx, `reread`): the page asks one
  // time and keeps no second ask for later.
  assert.match(jsx, /row\.id === status\.id \? status : row\)\)\)\n {4}sessionChanged\(\)\n {2}\}/)
  assert.doesNotMatch(jsx, /setTimeout|REREAD_AGAIN/)
  const css = source('plugins.css')
  assert.doesNotMatch(css, /transition|animation|@keyframes/)
  assert.doesNotMatch(css, /--text-(?:xs|sm|base|md|lg|xl)\b|^\s*font(?:-size)?:\s*[^;]*\d(?:px|rem|em)\b/m)
  assert.doesNotMatch(css, /#[0-9a-f]{3,8}\b|(?:oklch|rgba?|hsla?)\(/)
})
