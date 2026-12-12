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
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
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
})
