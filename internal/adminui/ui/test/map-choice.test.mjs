// The Map's choices, run as the page makes them — run by `npm test`. No gate
// renders a page in a browser, and the server renderer runs no handler; so a
// handler is read out of the page's source and run with stand-ins for what it
// reads — the address, the scene, the setters — and the test reads what the
// stand-ins were asked. A path is the address's second star: `asked` needs it.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const page = readFileSync(new URL('../src/map.jsx', import.meta.url), 'utf8')

// piece gives a function of the component's body as the page wrote it — from
// the line that opens with the marker to the line that closes it at the
// component's indentation — over stand-ins for its names, and named when the
// test keeps it. An effect is run at once: `useEffect` is a stand-in that
// calls it.
function piece(marker, standIns, name) {
  const at = page.indexOf(`\n  ${marker}`)
  assert.ok(at >= 0, `${marker} is in the Map`)
  const lines = page.slice(at + 1).split('\n')
  const close = lines.findIndex((line, k) => k > 0 && (line === '  }' || line === '  })'))
  assert.ok(close > 0, `${marker} closes at the component's indentation`)
  const text = lines.slice(0, close + 1).join('\n')
  const names = [...Object.keys(standIns), 'useEffect']
  const values = [...Object.values(standIns), (fn) => fn()]
  return new Function(...names, name ? `${text}\nreturn ${name}` : text)(...values)
}

// handed gives a handler the page hands the engine — a property of its
// options, at their indentation — over stand-ins for its names. The engine
// calls it while a handler of the page still runs, and a test does the same.
function handed(name, standIns) {
  const indent = ' '.repeat(10)
  const at = page.indexOf(`\n${indent}${name}: (`)
  assert.ok(at >= 0, `${name} is handed to the engine`)
  const lines = page.slice(at + 1).split('\n')
  const close = lines.findIndex((line, k) => k > 0 && line === `${indent}},`)
  assert.ok(close > 0, `${name} closes at the options' indentation`)
  const text = lines.slice(0, close + 1).join('\n')
  return new Function(...Object.keys(standIns), `return {${text}}`)(...Object.values(standIns))[name]
}

test('a path is the address’s second star: none in the address, no path is asked or lit', () => {
  assert.match(page, /const toIndex = place\.to \? nodes\.findIndex\(\(n\) => n\.path === place\.to\) : -1/)
  assert.match(page, /const asked = selectedIndex >= 0 && toIndex >= 0 && !showNear/)
  assert.match(page, /const path = useMemo\(\(\) => \(asked \? pathOf\(ends, selectedIndex, toIndex\) : null\)/)
})

test('a constellation chosen replaces a path active: the path leaves the address, and its queued flight, before the constellation is framed', () => {
  const asked = []
  const log = []
  const queued = { current: [0, 3, 4] } // a path's stars, queued while the graph assembles
  const address = { star: 'notes/a', to: 'notes/b' }
  const scene = {
    current: {
      // The engine's input lands a graph that arrives, and the landing tells
      // the page at once — through its own onPhase, read below. A path queued
      // is the graph arriving.
      input: () => {
        asked.push('input')
        if (queued.current) onPhase('rest')
      },
      frame: (stars) => log.push(`frame ${stars.join(' ')} with the queue ${queued.current === null ? 'empty' : 'kept'}`),
    },
  }
  // The page's onPhase as the engine is handed it: at the graph's rest the
  // path queued is framed.
  const onPhase = handed('onPhase', {
    setPhase() {},
    phaseAt: { current: 'running' },
    flight: { current: null }, // a star's flight: none queued
    flyTo: () => assert.fail('no star is queued: no flight'),
    pathFlight: queued,
    scene,
  })
  const stands = {
    scene,
    pathFlight: queued,
    placeRef: { current: address },
    writePlace: (patch) => asked.push(patch),
    setMissed: (m) => asked.push(['missed', m]),
    setConstellation: (g) => log.push(`constellation ${g.id}`),
  }
  // The path's own clearing stands in the choice: what it writes is the page's.
  const clearPath = piece('const clearPath = () => {', stands, 'clearPath')
  const chooseConstellation = piece('const chooseConstellation = (g) => {', { ...stands, clearPath }, 'chooseConstellation')
  const g = { id: 'community', stars: [2, 5] }
  chooseConstellation(g)
  assert.deepEqual(asked, ['input', ['missed', null], { to: '' }], 'the second star leaves the address, as by hand: the path is gone')
  assert.equal(queued.current, null, 'the flight queued for the path is dropped')
  assert.deepEqual(log, ['constellation community', 'frame 2 5 with the queue empty'], 'the constellation is framed after the path is no more: the queued path is never framed — by the landing of the clearing’s input too —, the constellation alone is')

  // With no path active the choice writes no address.
  asked.length = 0
  address.to = ''
  queued.current = null
  chooseConstellation(g)
  assert.deepEqual(asked, [], 'no path, no write')

  // What the scene lights after the choice: the run of the page that gives the
  // scene its focus takes the path first and a constellation after it. With
  // the path gone from the address the constellation is the focus; left in it,
  // the path would stand as the focus and the constellation light nothing.
  const light = (now, focusedOn) => {
    const calls = []
    piece('useEffect(() => {\n    const now = latest.current', {
      latest: { current: now },
      scene: { current: { lines() {}, match() {}, select() {}, focus: (stars) => calls.push(stars), frame() {} } },
      focused: { current: focusedOn },
      pathFlight: queued,
      phaseAt: { current: 'rest' },
    })
    return calls
  }
  const lit = { stars: [0, 3, 4] }
  assert.deepEqual(light({ path: null, constellation: g, calm: true }, lit), [[...g.stars]], 'the constellation is lit')
  assert.deepEqual(light({ path: lit, constellation: g, calm: true }, lit), [], 'a path left in the address stays the focus: the constellation lights nothing')
})

test('an Enter that ends an input method’s composition chooses no destination and opens no star: the «Path to» list', () => {
  const called = []
  const toKey = piece('const toKey = (e) => {', {
    toMatches: ['notes/x', 'notes/y'],
    toChoice: 1,
    setToChoice: (c) => called.push(['choice', c]),
    pickTo: (i) => called.push(['pick', i]),
    setToListing: (v) => called.push(['listing', v]),
    setToQuery: (q) => called.push(['query', q]),
  }, 'toKey')
  const event = (key, extra = {}) => ({ key, nativeEvent: {}, preventDefault: () => called.push(['default', 'prevented']), ...extra })
  // The composition's confirmation: by the flag, and by the key code a browser sends for it.
  for (const e of [event('Enter', { nativeEvent: { isComposing: true } }), event('Enter', { keyCode: 229 })]) {
    toKey(e)
    assert.deepEqual(called, [], 'the Enter of a composition takes nothing')
  }
  // No key of the list moves under a composition — the guard is the palette's, before every key.
  for (const e of [event('ArrowDown', { nativeEvent: { isComposing: true } }), event('ArrowUp', { keyCode: 229 }), event('Escape', { keyCode: 229 })]) toKey(e)
  assert.deepEqual(called, [])
  // An Enter of the keyboard takes the row highlighted.
  toKey(event('Enter'))
  assert.deepEqual(called, [['pick', 'notes/y']])
})

test('an Enter that ends an input method’s composition chooses no destination and opens no star: the finder', () => {
  const called = []
  const finderKey = piece('const finderKey = (e) => {', {
    matches: [4, 6],
    choice: 0,
    setChoice: (c) => called.push(['choice', c]),
    pick: (i) => called.push(['open', i]),
    setListing: (v) => called.push(['listing', v]),
    setQuery: (q) => called.push(['query', q]),
  }, 'finderKey')
  const event = (key, extra = {}) => ({ key, nativeEvent: {}, preventDefault: () => called.push(['default', 'prevented']), ...extra })
  for (const e of [event('Enter', { nativeEvent: { isComposing: true } }), event('Enter', { keyCode: 229 })]) {
    finderKey(e)
    assert.deepEqual(called, [], 'the Enter of a composition opens nothing')
  }
  for (const e of [event('ArrowDown', { nativeEvent: { isComposing: true } }), event('ArrowUp', { keyCode: 229 }), event('Escape', { keyCode: 229 })]) finderKey(e)
  assert.deepEqual(called, [])
  finderKey(event('Enter'))
  assert.deepEqual(called, [['open', 4]])
})

test('the palette’s guard is the one both lists have: the composition read from the event, or its key code, before any key', () => {
  const guard = /if \(e(?:vent)?\.nativeEvent\.isComposing \|\| e(?:vent)?\.keyCode === 229\) return\n/
  for (const [file, name] of [['map.jsx', 'const toKey = (e) => {'], ['map.jsx', 'const finderKey = (e) => {'], ['palette.jsx', 'function onKeyDown(event) {']]) {
    const text = readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')
    const at = text.indexOf(`\n  ${name}\n`)
    assert.ok(at >= 0, `${name} is in ${file}`)
    assert.match(text.slice(at + name.length + 2, at + name.length + 140), guard, `${name} begins with the guard`)
  }
})
