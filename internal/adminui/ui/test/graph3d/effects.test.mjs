// The engine's effects, pure in their arithmetic: a comet's path by its time
// and the tail behind it, a ring's scale and alpha, the pulse's reach, a ray's
// fade; and the arrays the scene keeps, written into and never made again.
// Run by `npm test`.
import test from 'node:test'
import assert from 'node:assert/strict'
import { ARC, CIRCLE, LIGHT, NEVER, PULSE_ALPHA, PULSE_MS, RAY_ALPHA, RAY_MS, RING_ALPHA, RING_SIDES, RING_TO, SEGMENTS, SWELL, TAIL, TAIL_ALPHA, cometInto, newEffects, pulseAlpha, pulseOf, rayAlpha, ringAlpha, ringScale, stepEffects, swellOf, tailInto, wayOf } from '../../src/graph3d/effects.js'
import { BIRTH, CHANGE_MS, COMETS, DELETE, FLIGHT_MS, WRITE } from '../../src/replay-field.js'
import { HIT } from '../../src/replay-data.js'

// The places are kept in float32: alike within its seven digits.
const near = (a, b, what = '') => assert.ok(Math.abs(a - b) <= 1e-6 * Math.max(1, Math.abs(a), Math.abs(b)), `${what}${a} is not ${b}`)

const from = [2, 3, 4]
const to = [12, 8, -6]
const camera = [7, 40, 90]

test('a comet leaves its start and lands on its end, and at its middle stands a tenth of the way from the line toward the camera', () => {
  assert.equal(ARC, 0.1)
  const out = new Float32Array(3)
  assert.deepEqual([...cometInto(0, from, to, camera, out)], from, 'its start')
  assert.deepEqual([...cometInto(1, from, to, camera, out)], to, 'its end')
  const mid = cometInto(0.5, from, to, camera, out)
  for (let a = 0; a < 3; a++) near(mid[a], (from[a] + to[a]) / 2 + ARC * (camera[a] - (from[a] + to[a]) / 2), 'the middle: ')
  // The lift is nothing at the ends and most at the middle: a quarter of the way is less than the half.
  const quarter = cometInto(0.25, from, to, camera, new Float32Array(3))
  near(quarter[1] - (from[1] + (to[1] - from[1]) * 0.25), ARC * (camera[1] - (from[1] + to[1]) / 2) * Math.sin(Math.PI / 4))
  assert.ok(cometInto(-1, from, to, camera, out).every((v, a) => v === from[a]), 'before its start is its start')
  assert.ok(cometInto(2, from, to, camera, out).every((v, a) => v === to[a]), 'past its end is its end')
  assert.equal(cometInto(0.5, from, to, camera, out), out, 'written into the array it is given')
})

test('a comet is eased over its flight: whole at its end and after it', () => {
  assert.equal(FLIGHT_MS, 440)
  assert.equal(wayOf(0), 0)
  assert.equal(wayOf(FLIGHT_MS), 1)
  assert.equal(wayOf(FLIGHT_MS * 2), 1)
  near(wayOf(FLIGHT_MS / 2), 0.875)
  assert.ok(wayOf(FLIGHT_MS / 4) > 0.25, 'the sooner for it at the start')
})

test('a tail is a dozen segments along the path behind the head, from 0.8 to nothing, in the colour it is given', () => {
  assert.equal(SEGMENTS, 12)
  assert.equal(TAIL_ALPHA, 0.8)
  assert.equal(TAIL, 0.25)
  const fx = newEffects(4, 2)
  const positions = new Float32Array(SEGMENTS * 2 * 3)
  const colours = new Float32Array(SEGMENTS * 2 * 4)
  const colour = [0.5, 0.25, 1]
  assert.equal(tailInto(1, from, to, camera, colour, positions, colours), positions, 'written into the arrays it is given')
  // The head's end of the first segment is where the comet stands.
  assert.deepEqual([...positions.subarray(0, 3)], [...cometInto(1, from, to, camera, new Float32Array(3))])
  // The twelfth segment's far end is a quarter of the way back: at 0.75 of the way.
  const o = SEGMENTS * 6 - 3
  const back = cometInto(0.75, from, to, camera, new Float32Array(3))
  for (let a = 0; a < 3; a++) near(positions[o + a], back[a], 'the tail\'s end: ')
  // Each segment joins the next: the far end of one is the near end of the next.
  for (let s = 1; s < SEGMENTS; s++) assert.deepEqual([...positions.subarray(s * 6, s * 6 + 3)], [...positions.subarray((s - 1) * 6 + 3, s * 6)], `segment ${s} begins where ${s - 1} ends`)
  const alpha = (s) => colours[s * 8 + 3]
  assert.ok(alpha(0) <= TAIL_ALPHA && alpha(0) > TAIL_ALPHA * 0.9, `the first is near 0.8: ${alpha(0)}`)
  assert.ok(alpha(SEGMENTS - 1) > 0 && alpha(SEGMENTS - 1) < TAIL_ALPHA / SEGMENTS, `the last is next to nothing: ${alpha(SEGMENTS - 1)}`)
  for (let s = 1; s < SEGMENTS; s++) assert.ok(alpha(s) < alpha(s - 1), `segment ${s} is fainter than ${s - 1}`)
  for (let s = 0; s < SEGMENTS; s++) {
    assert.equal(colours[s * 8 + 7], alpha(s), 'both ends of a segment alike')
    for (let a = 0; a < 3; a++) near(colours[s * 8 + a], colour[a] * LIGHT * alpha(s), 'premultiplied and lit: ')
  }
  // While the head has not gone a quarter of the way, the tail begins at the start.
  tailInto(0.1, from, to, camera, colour, positions, colours)
  assert.deepEqual([...positions.subarray(SEGMENTS * 6 - 3, SEGMENTS * 6)], from, 'the tail\'s end is the start')
})

test('a tail is written into the same arrays: nothing is made for the second comet', () => {
  const fx = newEffects(4, COMETS)
  const before = { place: fx.tail.place, colour: fx.tail.colour }
  assert.equal(COMETS, 96)
  // Nothing stands in a fresh scene's effects.
  assert.deepEqual(fx.on, { head: false, tail: false, ring: false, ray: false, pulse: false })
  assert.ok(fx.tail.colour.every((v) => v === 0) && fx.ring.alpha.every((v) => v === 0) && fx.ray.alpha.every((v) => v === 0))
  tailInto(0.5, from, to, camera, [1, 1, 1], fx.tail.place.subarray(24 * 3, 48 * 3), fx.tail.colour.subarray(24 * 4, 48 * 4))
  assert.equal(fx.tail.place, before.place, 'the same positions')
  assert.equal(fx.tail.colour, before.colour, 'the same colours')
  assert.equal(fx.tail.place.length, COMETS * SEGMENTS * 2 * 3, 'a place for every end of every comet')
  assert.equal(fx.tail.colour.length, COMETS * SEGMENTS * 2 * 4)
  // What a frame holds, made once: the arrays of the effects' objects.
  const bytes = (a) => a.byteLength
  const held = bytes(fx.head.place) + bytes(fx.head.colour) + bytes(fx.head.size) + bytes(fx.tail.place) + bytes(fx.tail.colour) + bytes(fx.ring.scale) + bytes(fx.ring.alpha) + bytes(fx.ray.alpha)
  assert.equal(held, 4 * (96 * 3 + 96 * 4 + 96 + 96 * 24 * 3 + 96 * 24 * 4 + 4 + 4 + 4))
})

test('a written star swells to 1.6 radii and returns, a birth grows from nothing, a delete shrinks to its hollow ring', () => {
  assert.equal(SWELL, 0.6)
  assert.equal(CHANGE_MS, 520)
  assert.equal(swellOf(WRITE, 0), 1)
  near(swellOf(WRITE, 0.5), 1.6)
  assert.equal(swellOf(WRITE, 1), 1)
  assert.equal(swellOf(BIRTH, 0), 0)
  assert.equal(swellOf(BIRTH, 1), 1)
  assert.equal(swellOf(DELETE, 0), 1)
  assert.equal(swellOf(DELETE, 1), 0)
  assert.equal(swellOf(0, 0.3), 1, 'no change is no multiplier')
})

test('a ring travels from the star\'s radius to five, fading from 0.8 to nothing', () => {
  assert.equal(RING_TO, 5)
  assert.equal(RING_ALPHA, 0.8)
  assert.equal(RING_SIDES, 48)
  assert.equal(ringScale(0), 1)
  near(ringScale(0.5), 1 + 4 * 0.875)
  assert.equal(ringScale(1), 5)
  assert.equal(ringScale(3), 5, 'and stays at its reach')
  assert.equal(ringAlpha(0), RING_ALPHA)
  assert.equal(ringAlpha(0.5), 0.4)
  assert.equal(ringAlpha(1), 0)
})

test('the pulse grows from a tenth of the linked core\'s width to the whole of it in 500 ms, fading', () => {
  assert.equal(PULSE_MS, 500)
  assert.equal(CIRCLE, 96)
  near(pulseOf(0, 120), 12)
  near(pulseOf(250, 120), 120 * (0.1 + 0.9 * 0.875))
  near(pulseOf(500, 120), 120)
  near(pulseOf(900, 120), 120, 'and stays at its reach')
  near(pulseOf(-10, 120), 12)
  assert.equal(pulseAlpha(0), PULSE_ALPHA)
  assert.equal(pulseAlpha(500), 0)
  assert.equal(pulseAlpha(800), 0)
})

test('a ray from the centre fades in a second', () => {
  assert.equal(RAY_MS, 1000)
  assert.equal(rayAlpha(0), RAY_ALPHA)
  assert.equal(rayAlpha(500), RAY_ALPHA / 2)
  assert.equal(rayAlpha(1000), 0)
  assert.equal(rayAlpha(4000), 0)
})

// The scene as the engine would tell it to a step: three stars, a camera on
// the z axis, and a pixel read at the depth of its star.
function stage() {
  return {
    fx: newEffects(3, 2),
    scene: { positions: new Float32Array([1, 0, 0, 0, 2, 0, 0, 0, 3]), camera: new Float32Array([0, 0, 10]), world: (x, y, star, out) => out.set([x, y, star < 0 ? 0 : 1]), actorColour: new Float32Array([0.2, 0.4, 0.6, 1, 0, 0]), ink: [0.9, 0.9, 0.9], centre: [0.5, 0.5, 0.5], reach: 5, headSize: 0.02 },
    st: { comets: { live: new Uint8Array(2), star: new Int32Array(2), mark: new Float32Array(4), actor: new Int16Array(2), search: new Uint8Array(2), start: new Float64Array(2) }, flare: { at: new Float64Array(3).fill(NEVER), kind: new Uint8Array(3) }, hit: { at: new Float64Array(3).fill(NEVER), rank: new Uint16Array(3), of: new Uint16Array(3) }, centre: NEVER },
  }
}

test('a clock reaches the scene: a comet from its actor\'s mark to its star in its colour, a flare\'s ring, a hit\'s ray and the pulse, each by its time, into the arrays made once', () => {
  const { fx, scene, st } = stage()
  const kept = [fx.head.place, fx.head.colour, fx.head.size, fx.tail.place, fx.tail.colour, fx.ring.scale, fx.ring.alpha, fx.ray.alpha]
  const c = st.comets
  c.live[1] = 1
  c.star[1] = 0
  c.mark[2] = 4
  c.mark[3] = 6
  c.actor[1] = 1
  c.start[1] = 1000 - FLIGHT_MS / 2
  st.flare.at[1] = 1000 - CHANGE_MS / 2
  st.flare.kind[1] = WRITE
  st.hit.at[2] = 1000 - 100
  st.hit.of[2] = 4
  st.centre = 750
  assert.equal(stepEffects(fx, st, 1000, scene), fx)
  assert.deepEqual(fx.on, { head: true, tail: true, ring: true, ray: true, pulse: true })
  // Half way: the mark at the star's depth is where it leaves.
  const head = cometInto(wayOf(FLIGHT_MS / 2), [4, 6, 1], [1, 0, 0], scene.camera, new Float32Array(3))
  assert.deepEqual([...fx.head.place.subarray(3, 6)], [...head], 'in the second slot')
  assert.deepEqual([...fx.tail.place.subarray(24 * 3, 24 * 3 + 3)], [...head], 'the tail begins at the head')
  for (let a = 0; a < 3; a++) near(fx.head.colour[4 + a], [1, 0, 0][a] * LIGHT, 'the actor\'s colour, lit: ')
  assert.equal(fx.head.colour[7], 1)
  near(fx.head.size[1], 0.02)
  assert.equal(fx.head.colour[3], 0, 'the first slot is empty')
  near(fx.ring.scale[1], ringScale(0.5))
  near(fx.ring.alpha[1], ringAlpha(0.5))
  assert.equal(fx.ring.alpha[0], 0)
  near(fx.ray.alpha[2], rayAlpha(100))
  assert.equal(fx.ray.alpha[0], 0)
  near(fx.pulse.reach, pulseOf(250, 5))
  near(fx.pulse.alpha, pulseAlpha(250))
  assert.deepEqual([fx.head.place, fx.head.colour, fx.head.size, fx.tail.place, fx.tail.colour, fx.ring.scale, fx.ring.alpha, fx.ray.alpha], kept, 'the same arrays: nothing is made')
  // A search from nobody goes to the centre, at the centre's depth, in the ink.
  c.search[1] = 1
  c.actor[1] = -1
  stepEffects(fx, st, 1000, scene)
  assert.deepEqual([...fx.head.place.subarray(3, 6)], [...cometInto(wayOf(FLIGHT_MS / 2), [4, 6, 0], [0.5, 0.5, 0.5], scene.camera, new Float32Array(3))])
  for (let a = 0; a < 3; a++) near(fx.head.colour[4 + a], 0.9 * LIGHT, 'the ink: ')
  // Landed, and its time past: each is taken out, and the scene draws none of them.
  c.live[1] = 0
  stepEffects(fx, st, 1000 + HIT + 10, scene)
  assert.deepEqual(fx.on, { head: false, tail: false, ring: false, ray: false, pulse: false })
  assert.ok(fx.tail.colour.every((v) => v === 0) && fx.head.colour.every((v) => v === 0) && fx.ring.alpha.every((v) => v === 0) && fx.ray.alpha.every((v) => v === 0), 'nothing stands in the arrays')
  assert.equal(fx.pulse.alpha, 0)
  // A clock with nothing in it leaves the scene as it was.
  stepEffects(fx, {}, 9000, scene)
  assert.deepEqual(fx.on, { head: false, tail: false, ring: false, ray: false, pulse: false })
})
