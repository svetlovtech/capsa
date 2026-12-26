// A cover's strokes, pure: three comets over a still of a base — the Replay's
// own mark on a card of its gallery (replay-field.js, coverOf). Run by `npm
// test`; what the painter draws of them is still.test.mjs's.
import test from 'node:test'
import assert from 'node:assert/strict'
import { COVER, COVER_HEAD, COVER_LINE, COVER_WAY, coverOf } from '../src/replay-field.js'
import { skyOf } from '../src/graph3d/sky.js'

const near = (a, b, what = '') => assert.ok(Math.abs(a - b) <= 1e-9 * Math.max(1, Math.abs(a), Math.abs(b)), `${what}${a} is not ${b}`)

// n stars on a rising line across a card, every one before the camera: four
// places a star — x, y, the radius and the distance from the camera.
function field(n, W, H) {
  const screen = new Float32Array(n * 4)
  for (let i = 0; i < n; i++) screen.set([20 + ((i * (W - 40)) / Math.max(n - 1, 1)), H * 0.2 + ((i * H * 0.6) / Math.max(n - 1, 1)), 2, 50 + i], i * 4)
  return screen
}
const star = (screen, i) => [screen[i * 4], screen[i * 4 + 1]]

test('three comets, each on its way to a star before the camera — a sixth, a half and five sixths of the way through the stars — and the same still the same strokes', () => {
  const W = 320
  const H = 200
  const n = 12
  const screen = field(n, W, H)
  const a = coverOf(screen, n, W, H, 200)
  assert.equal(COVER, 3)
  assert.deepEqual([a.to.length, a.from.length, a.hue.length], [6, 6, 3])
  assert.deepEqual([a.to[0], a.to[2], a.to[4]], [2, 6, 10].map((i) => star(screen, i)[0]), 'the third, the seventh and the eleventh star')
  assert.deepEqual([a.to[1], a.to[3], a.to[5]], [2, 6, 10].map((i) => star(screen, i)[1]))
  assert.deepEqual([...a.hue], [260, 20, 140], 'the sky hue turned by 60, 180 and 300 degrees')
  for (let j = 0; j < COVER; j++) {
    assert.ok(a.from[2 * j] >= 8 && a.from[2 * j] <= W - 8, `comet ${j} leaves from inside the card`)
    assert.ok(a.from[2 * j + 1] >= 9 && a.from[2 * j + 1] <= H - 9)
    assert.ok(a.from[2 * j + 1] < a.to[2 * j + 1], `comet ${j} leaves from above its star`)
  }
  // The first and the third leave from the left of their star, the second from its right, by a tenth of the width.
  near(a.from[0], a.to[0] - W / 10)
  near(a.from[2], a.to[2] + W / 10)
  near(a.from[4], a.to[4] - W / 10)
  // Their lift is a share of the height above the star: the second climbs most.
  const lift = (j) => a.to[2 * j + 1] - a.from[2 * j + 1]
  assert.ok(lift(1) > lift(2) && lift(2) > lift(0) && lift(0) > 0, `${[lift(0), lift(1), lift(2)]}`)
  const again = coverOf(screen, n, W, H, 200)
  assert.deepEqual([...again.from, ...again.to, ...again.hue], [...a.from, ...a.to, ...a.hue], 'deterministic')
  // Written into a buffer given, so a turn makes nothing.
  assert.equal(coverOf(screen, n, W, H, 200, again), again)
})

test('the head is this far along the way, so the star a comet goes to stays seen; a star behind the camera is passed over, and none is no stroke', () => {
  assert.equal(COVER_WAY, 0.8)
  assert.ok(COVER_WAY > 0 && COVER_WAY < 1)
  assert.equal(COVER_HEAD, 2.4)
  assert.equal(COVER_LINE, 1.5)
  const W = 300
  const H = 200
  const n = 12
  const screen = field(n, W, H)
  const a = coverOf(screen, n, W, H, 200)
  for (let j = 0; j < COVER; j++) {
    const hx = a.from[2 * j] + (a.to[2 * j] - a.from[2 * j]) * COVER_WAY
    const hy = a.from[2 * j + 1] + (a.to[2 * j + 1] - a.from[2 * j + 1]) * COVER_WAY
    assert.ok(Math.hypot(hx - a.to[2 * j], hy - a.to[2 * j + 1]) > COVER_HEAD, `comet ${j} stops short of its star`)
  }
  // The seventh behind the camera: the eighth is taken, the others stand.
  screen[6 * 4 + 3] = -1
  const b = coverOf(screen, n, W, H, 200)
  assert.deepEqual([star(screen, 2), star(screen, 7), star(screen, 10)], [[b.to[0], b.to[1]], [b.to[2], b.to[3]], [b.to[4], b.to[5]]])
  // The last two behind the camera: the first closes the circle.
  screen[10 * 4 + 3] = -1
  screen[11 * 4 + 3] = -1
  assert.deepEqual([coverOf(screen, n, W, H, 200).to[4], coverOf(screen, n, W, H, 200).to[5]], star(screen, 0))
  // A star at the card's edge leaves from inside it: the clamps hold.
  const edge = new Float32Array([...star(screen, 0).map((v, k) => (k ? v : 1)), 2, 50, ...star(screen, 6).map((v, k) => (k ? 2 : v)), 2, 50, ...star(screen, 11).map((v, k) => (k ? H - 1 : W - 1)), 2, 50])
  screen.set(edge.slice(0, 4), 0)
  screen.set(edge.slice(4, 8), 6 * 4)
  screen.set(edge.slice(8, 12), 10 * 4)
  const c = coverOf(screen, n, W, H, 10)
  for (let j = 0; j < COVER; j++) assert.ok(c.from[2 * j] >= 8 && c.from[2 * j] <= W - 8 && c.from[2 * j + 1] >= 9 && c.from[2 * j + 1] <= H - 9)
  // None before the camera: every end is off the canvas and nothing is thrown.
  for (let i = 0; i < n; i++) screen[i * 4 + 3] = -1
  const none = coverOf(screen, n, W, H, 200)
  assert.deepEqual([none.to[0], none.to[2], none.to[4]], [-1, -1, -1])
  assert.doesNotThrow(() => coverOf(screen, 0, W, H, 200))
})

test('the colours follow the base\'s sky: two bases with one name are alike, and two names are not', () => {
  const screen = field(6, 320, 200)
  const of = (slug) => [...coverOf(screen, 6, 320, 200, skyOf(slug).hue).hue]
  assert.deepEqual(of('notes'), of('notes'))
  assert.notDeepEqual(of('notes'), of('journal'))
  for (const hue of of('notes')) assert.ok(hue >= 0 && hue < 360)
})
