// The bell mounted — run by `npm test`. Every other gate renders a screen's first
// render alone, where no effect runs and no answer is in view: the state after a
// read is reached by mounting the component itself, in a document made for the
// test, with a stand-in answering the three routes. Here the read settles into the
// count and the panel, with the browser's memory and where a browser refuses it.
import assert from 'node:assert/strict'
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { build } from 'vite'

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

// The document of the mount: what the renderer, the dialog and the test touch —
// elements, text, attributes, children and listeners. Nothing is drawn.
class FakeNode {
  constructor(doc, nodeType) {
    this.ownerDocument = doc
    this.nodeType = nodeType
    this.childNodes = []
    this.parentNode = null
    this.listeners = {}
  }
  addEventListener(type, fn) {
    ;(this.listeners[type] ??= []).push(fn)
  }
  removeEventListener(type, fn) {
    this.listeners[type] = (this.listeners[type] || []).filter((f) => f !== fn)
  }
  get firstChild() {
    return this.childNodes[0] ?? null
  }
  appendChild(child) {
    return this.insertBefore(child, null)
  }
  insertBefore(child, before) {
    if (child.parentNode) child.parentNode.removeChild(child)
    const at = before ? this.childNodes.indexOf(before) : this.childNodes.length
    if (at < 0) throw new Error('the anchor is not a child')
    this.childNodes.splice(at, 0, child)
    child.parentNode = this
    return child
  }
  removeChild(child) {
    const at = this.childNodes.indexOf(child)
    if (at < 0) throw new Error('not a child')
    this.childNodes.splice(at, 1)
    child.parentNode = null
    return child
  }
  get textContent() {
    return this.nodeType === 3 || this.nodeType === 8 ? this.data : this.childNodes.map((c) => c.textContent).join('')
  }
  set textContent(value) {
    this.childNodes = []
    if (value !== '') this.appendChild(this.ownerDocument.createTextNode(String(value)))
  }
}
class FakeText extends FakeNode {
  constructor(doc, data) {
    super(doc, 3)
    this.data = data
  }
  get nodeValue() {
    return this.data
  }
  set nodeValue(value) {
    this.data = value
  }
}
class FakeElement extends FakeNode {
  constructor(doc, tag, namespaceURI) {
    super(doc, 1)
    this.tagName = tag.toUpperCase()
    this.namespaceURI = namespaceURI
    this.attributes = {}
    this.listeners = {}
    this.style = {}
    this.shown = 0
    this.closed = 0
  }
  setAttribute(name, value) {
    this.attributes[name] = String(value)
  }
  removeAttribute(name) {
    delete this.attributes[name]
  }
  // A class set either way reads back either way.
  get className() {
    return this.attributes.class ?? ''
  }
  set className(value) {
    this.attributes.class = String(value)
  }
  getAttribute(name) {
    return name in this.attributes ? this.attributes[name] : null
  }
  hasAttribute(name) {
    return name in this.attributes
  }
  showModal() {
    this.shown++
  }
  close() {
    this.closed++
  }
  focus() {
    this.ownerDocument.activeElement = this
  }
}
class FakeDocument extends FakeNode {
  constructor(window) {
    super(null, 9)
    this.ownerDocument = this
    this.defaultView = window
    this.contentType = 'text/html'
    this.activeElement = null
    this.documentElement = this.createElement('html')
    this.appendChild(this.documentElement)
  }
  createElement(tag) {
    return new FakeElement(this, tag, 'http://www.w3.org/1999/xhtml')
  }
  createElementNS(ns, tag) {
    return new FakeElement(this, tag, ns)
  }
  createTextNode(data) {
    return new FakeText(this, data)
  }
  createComment(data) {
    const node = new FakeText(this, data)
    node.nodeType = 8
    return node
  }
  createDocumentFragment() {
    return new FakeNode(this, 11)
  }
}

// The globals a mount reads: the document, its window and the frame a close asks for.
const globals = () => {
  const window = { HTMLIFrameElement: class {}, addEventListener() {}, removeEventListener() {}, getSelection: () => null }
  const document = new FakeDocument(window)
  window.document = document
  window.location = { pathname: '/admin/', search: '', hash: '', host: 'console.example', origin: 'http://console.example' }
  const kept = { document: globalThis.document, window: globalThis.window, frame: globalThis.requestAnimationFrame, act: globalThis.IS_REACT_ACT_ENVIRONMENT }
  Object.assign(globalThis, { document, window, requestAnimationFrame: (fn) => fn(), IS_REACT_ACT_ENVIRONMENT: true })
  return () => Object.assign(globalThis, { document: kept.document, window: kept.window, requestAnimationFrame: kept.frame, IS_REACT_ACT_ENVIRONMENT: kept.act })
}

const ENTRY = `
import { act, createElement } from 'react'
import { createRoot } from 'react-dom/client'
import { Bell } from '../../src/notifications.jsx'
import { NavContext, setLeaveGuard } from '../../src/router.jsx'
export { setLeaveGuard }
// The bell under the router's context, as the shell mounts it.
export function mount(me, get, container, navigate) {
  const root = createRoot(container)
  return {
    render: () => act(() => root.render(createElement(NavContext.Provider, { value: navigate }, createElement(Bell, { me, get })))),
    settle: () => act(async () => {}),
    unmount: () => act(() => root.unmount()),
    // A click on an element of the tree, as the root's listeners take it.
    click: (target, rest = {}) => act(async () => {
      const event = { type: 'click', target, defaultPrevented: false, button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false, preventDefault() { this.defaultPrevented = true }, ...rest }
      for (const fn of container.listeners.click || []) fn(event)
      return event
    }),
  }
}
`

// The development build alone has `act`, which settles a render and its effects as a browser would.
const nodeEnv = process.env.NODE_ENV
process.env.NODE_ENV = 'development'

// Every login, slug and question below is invented for the test.
const DAY = 86400000
const at = (days) => new Date(Date.now() - days * DAY).toISOString()
const lease = { cursor: 9, at: at(0.5), kind: 'task.release', actor: 'process:lease-janitor', bundle: 'ops', path: 'tasks/a', version: 2 }
const failedImport = { seq: 77, at: at(1), token_id: '', actor: 'api:worker', kind: 'api', name: 'POST /api/v1/bundles/{slug}/import', bundle: 'ops', status: '500', ms: 9 }
const miss = { query: 'words of a question', bundle: 'ops', tool: 'memory_search', mode: 'hybrid', times: 4, results: 2, low_confidence: true, entry: 31, last_at: at(1) }
// The stand-in for the console's client: the three routes as they answer a lease that ran out, a failed import and a weak answer.
const get = async (url) => {
  if (url.startsWith('/api/admin/changes')) return { changes: [lease], has_more: false }
  if (url === '/api/admin/journal?limit=1') return { journal: [], next: 60 }
  if (url.startsWith('/api/admin/journal')) return { journal: [failedImport], next: 60, has_more: false }
  if (url.startsWith('/api/admin/queries/misses')) return { rows: [miss], more: false, next_cursor: null }
  throw new Error(`no stand-in for ${url}`)
}

// The tree's elements, in document order.
const elements = (node) => node.childNodes.flatMap((c) => (c.nodeType === 1 ? [c, ...elements(c)] : []))

test('the bell mounted: the read settles into the count and the panel, with a memory and where the browser refuses it', async (t) => {
  const back = globals()
  t.after(back)
  const dir = mkdtempSync(path.join(ui, 'node_modules', '.bell-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  writeFileSync(path.join(dir, 'entry.mjs'), ENTRY)
  const out = path.join(dir, 'out')
  await build({ configFile: path.join(ui, 'vite.config.js'), root: ui, logLevel: 'silent', build: { ssr: path.join(dir, 'entry.mjs'), outDir: out, emptyOutDir: true, minify: false } })
  const file = readdirSync(out).find((name) => name.endsWith('.js') || name.endsWith('.mjs'))
  const { mount, setLeaveGuard } = await import(pathToFileURL(path.join(out, file)).href)

  // A throw after the read — outside any act — is the failure this gate is for: none is let through.
  const thrown = []
  const onRejection = (e) => thrown.push(e)
  process.on('unhandledRejection', onRejection)
  t.after(() => process.off('unhandledRejection', onRejection))

  // With the browser's memory: the count is of the rows not yet seen, and the panel says them.
  {
    const document = globalThis.document
    const stored = new Map()
    Object.defineProperty(globalThis, 'localStorage', { value: { getItem: (k) => stored.get(k) ?? null, setItem: (k, v) => stored.set(k, v) }, configurable: true })
    const container = document.createElement('div')
    document.documentElement.appendChild(container)
    const navigated = []
    const bell = mount({ login: 'ada', role: 'admin' }, get, container, (to) => navigated.push(to))
    t.after(() => bell.unmount())
    await bell.render()
    const button = () => elements(container).find((el) => el.getAttribute('aria-haspopup') === 'dialog')
    await bell.settle()
    assert.equal(button().getAttribute('aria-label'), 'Notifications: 3 to see')
    assert.equal(elements(container).find((el) => el.className === 'bell-count num')?.textContent, '3', 'the count is drawn')
    await bell.click(button())
    const dialog = () => elements(container).find((el) => el.tagName === 'DIALOG')
    assert.equal(dialog().shown, 1, 'the panel is the browser\'s own dialog, opened')
    const text = dialog().textContent
    assert.match(text, /A lease ran out/)
    assert.match(text, /the lease ran out on tasks\/a in ops/)
    assert.match(text, /the import of ops answered 500\. The journal/)
    assert.doesNotMatch(text, /changed something/)
    assert.match(text, /asked 4 times, found little — 2 hits: words of a question in ops/)
    assert.doesNotMatch(text, /\/\/ Three groups/, 'the explanation is a comment, not a text of the panel')
    assert.doesNotMatch(text, /Nothing to see/)
    // «Mark all seen»: three keys by the login and the row's key, and the count emptied.
    const mark = elements(dialog()).find((el) => el.tagName === 'BUTTON' && el.textContent === 'Mark all seen')
    await bell.click(mark)
    assert.equal(button().getAttribute('aria-label'), 'Notifications: none to see')
    assert.deepEqual(
      [...stored.keys()].sort(),
      ['capsa.notifications.seen.ada.import:77', 'capsa.notifications.seen.ada.lease::9', 'capsa.notifications.seen.ada.miss:31'],
    )
    assert.ok(elements(dialog()).every((el) => !el.getAttribute('class')?.includes(' is-new')), 'every row is marked seen')
    // A link the console takes closes the panel as it navigates.
    const journal = elements(dialog()).find((el) => el.tagName === 'A' && el.textContent === 'The journal')
    await bell.click(journal)
    assert.deepEqual(navigated, ['/journal'])
    assert.equal(dialog(), undefined, 'the panel closed')
    // Opened again, the read is asked once more; a click the browser takes elsewhere leaves the panel open.
    await bell.click(button())
    assert.ok(dialog(), 'opened again')
    const again = elements(dialog()).find((el) => el.tagName === 'A' && el.textContent === 'The journal')
    await bell.click(again, { metaKey: true })
    assert.equal(navigated.length, 1, 'a new tab is the browser\'s: the router is not asked')
    assert.ok(dialog(), 'and the panel stands')
    // A navigation the leave guard refuses leaves it open too.
    setLeaveGuard(() => false)
    await bell.click(again)
    assert.equal(navigated.length, 1, 'the guard refused: the router is not asked')
    assert.ok(dialog(), 'and the panel stands')
    setLeaveGuard(null)
    await bell.click(elements(dialog()).find((el) => el.getAttribute('href') === '/admin/logs'))
    assert.equal(navigated[navigated.length - 1], '/logs', '«Open the screen» goes through')
    assert.equal(dialog(), undefined, 'and closes the panel')
    await bell.unmount()
  }

  // Where the browser refuses its memory: nothing can be seen or marked, and nothing breaks.
  {
    const document = globalThis.document
    Object.defineProperty(globalThis, 'localStorage', {
      get() {
        throw new Error('refused')
      },
      configurable: true,
    })
    const container = document.createElement('div')
    document.documentElement.appendChild(container)
    const bell = mount({ login: 'ada', role: 'admin' }, get, container, () => {})
    t.after(() => bell.unmount())
    await bell.render()
    await bell.settle()
    const button = elements(container).find((el) => el.getAttribute('aria-haspopup') === 'dialog')
    assert.equal(button.getAttribute('aria-label'), 'Notifications: 3 to see', 'nothing is seen where nothing can be kept')
    await bell.click(button)
    const dialog = elements(container).find((el) => el.tagName === 'DIALOG')
    assert.match(dialog.textContent, /An import failed/)
    await bell.click(elements(dialog).find((el) => el.tagName === 'BUTTON' && el.textContent === 'Mark all seen'))
    assert.equal(button.getAttribute('aria-label'), 'Notifications: 3 to see', 'and marking changes nothing')
    await bell.unmount()
  }
  await new Promise((resolve) => setImmediate(resolve))
  assert.deepEqual(thrown.map((e) => String(e?.message || e)), [], 'nothing threw after a read')
  process.env.NODE_ENV = nodeEnv
})
