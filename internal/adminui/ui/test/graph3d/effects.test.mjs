// The engine's effects, pure in their arithmetic: a comet's path by its time
// and the tail behind it, a ring's scale and alpha, the pulse's reach, a ray's
// fade; and the arrays the scene keeps, written into and never made again.
// Run by `npm test`.
import test from 'node:test'
import assert from 'node:assert/strict'
import { ARC, CIRCLE, LIGHT, PULSE_ALPHA, PULSE_MS, RAY_ALPHA, RAY_MS, RING_ALPHA, RING_SIDES, RING_TO, SEGMENTS, SWELL, TAIL, TAIL_ALPHA, cometInto, newEffects, pulseAlpha, pulseOf, rayAlpha, ringAlpha, ringScale, swellOf, tailInto, wayOf } from '../../src/graph3d/effects.js'
import { BIRTH, CHANGE_MS, COMETS, DELETE, FLIGHT_MS, WRITE } from '../../src/replay-field.js'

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
  assert.ok(fx.tail.colour.every((v) => v === 0) && fx.ring.alpha.every((v) => v === 0) && fx.ray.colour.every((v) => v === 0))
  tailInto(0.5, from, to, camera, [1, 1, 1], fx.tail.place.subarray(24 * 3, 48 * 3), fx.tail.colour.subarray(24 * 4, 48 * 4))
  assert.equal(fx.tail.place, before.place, 'the same positions')
  assert.equal(fx.tail.colour, before.colour, 'the same colours')
  assert.equal(fx.tail.place.length, COMETS * SEGMENTS * 2 * 3, 'a place for every end of every comet')
  assert.equal(fx.tail.colour.length, COMETS * SEGMENTS * 2 * 4)
  // What a frame holds, made once: the arrays of the effects' objects.
  const bytes = (a) => a.byteLength
  const held = bytes(fx.head.place) + bytes(fx.head.colour) + bytes(fx.head.size) + bytes(fx.tail.place) + bytes(fx.tail.colour) + bytes(fx.ring.scale) + bytes(fx.ring.alpha) + bytes(fx.ray.place) + bytes(fx.ray.colour)
  assert.equal(held, 4 * (96 * 3 + 96 * 4 + 96 + 96 * 24 * 3 + 96 * 24 * 4 + 4 + 4 + 4 * 6 + 4 * 8))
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
