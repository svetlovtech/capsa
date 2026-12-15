import test from 'node:test'
import assert from 'node:assert/strict'
import { SKY_BOUNDS as B, SKY_GRADIENTS, skyOf, skyPaint } from '../../src/graph3d/sky.js'

// Twenty made names — a word and a number, hashed to a slug — and the empty
// one: a sky for each, and no two skies alike to the bit.
const NAMES = Array.from({ length: 20 }, (_, k) => {
  let h = k * 2654435761
  let word = ''
  for (let j = 0; j < 5; j++) {
    h = (Math.imul(h, 1103515245) + 12345) >>> 0
    word += String.fromCharCode(97 + (h % 26))
  }
  return `${word}-${k}`
})
const inBounds = (v, [lo, hi], what) => assert.ok(v >= lo && v <= hi, `${what}: ${v}`)

test('the same name gives the same sky to the bit, and another name another sky', () => {
  assert.deepEqual(skyOf('ops'), skyOf('ops'))
  assert.deepEqual(skyOf(''), skyOf(''))
  assert.notDeepEqual(skyOf('ops'), skyOf('dev'))
  assert.notDeepEqual(skyOf('ops'), skyOf('Ops'))
  assert.equal(skyOf('ops').nebulae.length, 2)
  assert.equal(skyOf('ops').nebulae[0].hue, skyOf('ops').hue, 'the first nebula carries the sky\'s hue')
  assert.notEqual(skyOf('ops').hue, skyOf('ops').nebulae[1].hue, 'the second stands at another hue')
})

test('every field stands in its bounds, for twenty made names and for an empty one', () => {
  const skies = [...NAMES, ''].map(skyOf)
  for (const sky of skies) {
    inBounds(sky.hue, [0, B.hue - 1], 'the sky\'s hue')
    const [first, second] = sky.nebulae
    for (const [k, n] of sky.nebulae.entries()) {
      inBounds(n.x, B.place, `nebula ${k}: x`)
      inBounds(n.y, B.place, `nebula ${k}: y`)
      inBounds(n.hue, [0, B.hue - 1], `nebula ${k}: hue`)
      inBounds(n.light, B.light, `nebula ${k}: light`)
      inBounds(n.chroma, B.chroma, `nebula ${k}: chroma`)
    }
    inBounds(first.r, B.radius, 'the first nebula\'s radius')
    inBounds(first.alpha, B.alpha, 'the first nebula\'s alpha')
    inBounds(second.r, B.radiusSecond, 'the second nebula\'s radius')
    inBounds(second.alpha, B.alphaSecond, 'the second nebula\'s alpha')
    assert.ok(second.r < first.r && second.alpha < first.alpha, 'the second is smaller and dimmer')
    const apart = Math.abs(((second.hue - sky.hue + 540) % 360) - 180)
    inBounds(apart, B.hueApart, 'the second nebula\'s hue apart')
  }
  assert.equal(new Set(skies.map((s) => JSON.stringify(s))).size, skies.length, 'twenty-one names, twenty-one skies')
})

// A 2D context that counts: every call is kept by its name with what it took,
// the style it was given included. A gradient answers an object whose stops
// are kept the same way.
function counting() {
  const calls = []
  const gradient = { addColorStop: (at, colour) => calls.push(['addColorStop', at, colour]) }
  const ctx = new Proxy(
    {},
    {
      get: (_, name) => (name === 'createRadialGradient' ? (...a) => (calls.push([name, ...a]), gradient) : (...a) => calls.push([name, ...a])),
      set: (_, name, value) => (calls.push([`=${name}`, value]), true),
    },
  )
  return { ctx, calls }
}

test('the paint covers the canvas with the poster whole, then two soft gradients and nothing else', () => {
  const width = 640
  const height = 360
  const { ctx, calls } = counting()
  skyPaint(ctx, width, height, skyOf('ops'), 'oklch(0.2 0.01 240)')
  const names = calls.map((c) => c[0])
  assert.deepEqual(calls[0], ['=fillStyle', 'oklch(0.2 0.01 240)'], 'the poster is the first style set')
  assert.deepEqual(calls[1], ['fillRect', 0, 0, width, height], 'the poster whole, first')
  const gradients = names.filter((n) => n === 'createRadialGradient').length
  assert.ok(gradients >= 2 && gradients <= SKY_GRADIENTS, `${gradients} gradients`)
  assert.equal(names.filter((n) => n === 'createLinearGradient').length, 0, 'no sharp shape')
  const allowed = new Set(['=fillStyle', 'fillRect', 'createRadialGradient', 'addColorStop'])
  for (const name of names) assert.ok(allowed.has(name), `nothing else is asked: ${name}`)
  // Each gradient starts at a nebula's centre, within the canvas, and ends
  // within the smaller side; its haze falls to nothing: never a sharp edge.
  for (const call of calls.filter((c) => c[0] === 'createRadialGradient')) {
    const [, x0, y0, r0, x1, y1, r1] = call
    assert.equal(r0, 0)
    assert.equal(x0, x1)
    assert.equal(y0, y1)
    assert.ok(x0 >= 0 && x0 <= width && y0 >= 0 && y0 <= height, 'the centre is within the canvas')
    assert.ok(r1 > 0 && r1 <= Math.min(width, height), `the radius ${r1}`)
  }
  const stops = calls.filter((c) => c[0] === 'addColorStop')
  assert.equal(stops.at(-1)[1], 1)
  assert.ok(stops.at(-1)[2].endsWith('/ 0.000)'), 'nothing at the radius')
  for (const c of calls.filter((c) => c[0] === '=fillStyle').slice(1)) assert.equal(typeof c[1], 'object', 'a nebula is painted through a gradient')
  for (const c of stops) assert.match(c[2], /^oklch\([\d.]+ [\d.]+ [\d.]+ \/ [\d.]+\)$/, 'a haze is OKLCH')
  // A canvas of no size is painted not at all.
  const empty = counting()
  skyPaint(empty.ctx, 0, 100, skyOf('ops'), '#000')
  assert.equal(empty.calls.length, 0)
})

test("on a light page a nebula is drawn at the page's lightness, in the sky's hue and alpha; at 0 it keeps its own", () => {
  const stopsOf = (light) => {
    const { ctx, calls } = counting()
    skyPaint(ctx, 640, 360, skyOf('ops'), 'transparent', light)
    return calls.filter((c) => c[0] === 'addColorStop').map((c) => c[2].match(/^oklch\(([\d.]+) ([\d.]+) ([\d.]+) \/ ([\d.]+)\)$/).slice(1).map(Number))
  }
  const page = stopsOf(0.955)
  const own = stopsOf(0)
  assert.equal(page.length, own.length, 'as many stops, as many gradients')
  page.forEach((stop, k) => {
    assert.equal(stop[0], 0.955, "the page's lightness")
    assert.deepEqual(stop.slice(1), own[k].slice(1), 'the hue, the chroma and the alpha stay the sky\'s own')
    assert.notEqual(own[k][0], 0.955)
  })
})

// The skies of the twenty names, printed only when asked for: the hue of each
// and the smallest distance between two of them — how far apart the nearest
// two bases' skies stand. CAPSA_LAYOUT_TIME=1 npm test.
test(
  'the hues of twenty skies, printed',
  { skip: process.env.CAPSA_LAYOUT_TIME !== '1' && 'set CAPSA_LAYOUT_TIME=1 to print the skies' },
  () => {
    const hues = NAMES.map((name) => skyOf(name).hue).sort((a, b) => a - b)
    let nearest = Infinity
    for (let i = 0; i < hues.length; i++) for (let j = i + 1; j < hues.length; j++) nearest = Math.min(nearest, hues[j] - hues[i])
    console.log(`twenty skies: hues ${hues.map((h) => h.toFixed(1)).join(', ')}; the nearest two ${nearest.toFixed(2)} apart`)
  },
)
