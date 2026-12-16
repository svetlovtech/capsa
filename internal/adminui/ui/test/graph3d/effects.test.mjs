// The engine's effects, pure in their arithmetic: a comet's path by its time
// and the tail behind it, a ring's scale and alpha, the pulse's reach, a ray's
// fade; and the arrays the scene keeps, written into and never made again.
// Run by `npm test`.
import test from 'node:test'
import { readdirSync, readFileSync } from 'node:fs'
import assert from 'node:assert/strict'
import { ARC, BEAM_ALPHA, BEAM_HEAD, CIRCLE, HALO, LIGHT, NEVER, PULSE_ALPHA, PULSE_MS, RAY_ALPHA, RAY_MS, REFINED, REFINED_INK, RING_ALPHA, RING_SIDES, RING_TO, SEGMENTS, SWELL, TAIL, TAIL_ALPHA, THREADS, beamInto, beamTailInto, cometInto, haloAlpha, newEffects, pulseAlpha, pulseOf, rayAlpha, ringAlpha, ringScale, stepEffects, swellOf, tailInto, threadAlpha, wayOf } from '../../src/graph3d/effects.js'
import { BIRTH, CHANGE_MS, COMETS, DELETE, FLIGHT_MS, WRITE } from '../../src/replay-field.js'
import { HIT } from '../../src/replay-data.js'
import { mountEffects } from '../../src/graph3d/effects.js'
import * as THREE from 'three'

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
  assert.deepEqual(fx.on, { head: false, tail: false, ring: false, ray: false, pulse: false, halo: false, thread: false })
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
  assert.deepEqual(fx.on, { head: true, tail: true, ring: true, ray: true, pulse: true, halo: false, thread: false })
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
  assert.deepEqual(fx.on, { head: false, tail: false, ring: false, ray: false, pulse: false, halo: false, thread: false })
  assert.ok(fx.tail.colour.every((v) => v === 0) && fx.head.colour.every((v) => v === 0) && fx.ring.alpha.every((v) => v === 0) && fx.ray.alpha.every((v) => v === 0), 'nothing stands in the arrays')
  assert.equal(fx.pulse.alpha, 0)
  // A clock with nothing in it leaves the scene as it was.
  stepEffects(fx, {}, 9000, scene)
  assert.deepEqual(fx.on, { head: false, tail: false, ring: false, ray: false, pulse: false, halo: false, thread: false })
})

test('a beam is straight: at its middle it stands on the line of its ends — a comet stands off it, toward the camera — and its stroke runs back along the line', () => {
  const out = new Float32Array(3)
  const mid = beamInto(0.5, from, to, out)
  for (let a = 0; a < 3; a++) near(mid[a], (from[a] + to[a]) / 2)
  assert.deepEqual([...beamInto(0, from, to, out)], from, 'it leaves its mark')
  assert.deepEqual([...beamInto(1, from, to, out)], to, 'and lands on its star')
  assert.equal(beamInto(0.5, from, to, out), out, 'written into the array it is given')
  const positions = new Float32Array(SEGMENTS * 2 * 3)
  const colours = new Float32Array(SEGMENTS * 2 * 4)
  assert.equal(beamTailInto(1, from, to, [0.5, 0.25, 1], positions, colours), positions)
  for (let e = 0; e < SEGMENTS * 2; e++) {
    const [x, y, z] = positions.subarray(e * 3, e * 3 + 3)
    near((x - from[0]) / (to[0] - from[0]), (y - from[1]) / (to[1] - from[1]), 'on the line: ')
    near((x - from[0]) / (to[0] - from[0]), (z - from[2]) / (to[2] - from[2]), 'on the line: ')
  }
  // The stroke begins at the head — the end — and reaches back a quarter of the way, fading.
  assert.deepEqual([...positions.subarray(0, 3)], to)
  assert.deepEqual([...positions.subarray(SEGMENTS * 6 - 3, SEGMENTS * 6)], [2 + 10 * 0.75, 3 + 5 * 0.75, 4 - 10 * 0.75])
  near(colours[3], BEAM_ALPHA * (1 - 0.5 / SEGMENTS))
})

test('a refined ask’s pulse is the smaller, by REFINED, and the brighter', () => {
  assert.equal(REFINED, 0.6)
  near(pulseOf(250, 120, true), pulseOf(250, 120) * REFINED)
  assert.equal(pulseAlpha(0, true), 1, '0.8 by 1.25, and past nothing')
  near(pulseAlpha(250, true), Math.min(1, pulseAlpha(250) * REFINED_INK))
  assert.equal(pulseAlpha(800, true), 0)
  const { fx, scene, st } = stage()
  st.centre = 750
  st.refined = 1
  stepEffects(fx, st, 1000, scene)
  near(fx.pulse.reach, pulseOf(250, 5, true))
  near(fx.pulse.alpha, pulseAlpha(250, true))
})

test('a clock reaches the scene with a walk in it: a beam straight to its star, or to the centre for a concept the link graph does not hold; the glow of the star in the actor’s colour until the walk’s next event; a thread along a link by the events since', () => {
  const { fx, scene, st } = stage()
  const kept = [fx.head.place, fx.tail.place, fx.halo.colour, fx.halo.alpha, fx.thread.place, fx.thread.colour]
  const c = st.comets
  c.beam = new Uint8Array(2)
  c.live[0] = 1
  c.beam[0] = 1
  c.star[0] = -1
  c.mark[0] = 3
  c.mark[1] = 4
  c.actor[0] = 1
  c.start[0] = 1000 - FLIGHT_MS / 2
  st.k = 5
  st.halo = { at: new Float64Array(3).fill(NEVER), actor: new Int16Array(3), until: new Int32Array(3).fill(-1) }
  st.halo.at[2] = 900
  st.halo.actor[2] = 1
  st.halo.until[2] = 7
  st.thread = { live: new Uint8Array(THREADS), event: new Int32Array(THREADS), a: new Int32Array(THREADS), b: new Int32Array(THREADS), actor: new Int16Array(THREADS) }
  st.thread.live[0] = 1
  st.thread.event[0] = 5
  st.thread.a[0] = 0
  st.thread.b[0] = 1
  st.thread.actor[0] = 1
  st.thread.live[1] = 1
  st.thread.event[1] = 1
  st.thread.a[1] = 1
  st.thread.b[1] = 2
  st.thread.actor[1] = 0
  stepEffects(fx, st, 1000, scene)
  assert.deepEqual(fx.on, { head: true, tail: true, ring: false, ray: false, pulse: false, halo: true, thread: true })
  // The beam: to the centre, at the centre's depth — the world reads a pixel at star -1 — and straight.
  const head = beamInto(wayOf(FLIGHT_MS / 2), [3, 4, 0], [0.5, 0.5, 0.5], new Float32Array(3))
  assert.deepEqual([...fx.head.place.subarray(0, 3)], [...head])
  assert.deepEqual([...fx.tail.place.subarray(0, 3)], [...head], 'the stroke begins at the head')
  // The stroke's last segment ends a quarter of the way back from the head (p of the way minus TAIL), on the line from the mark to the centre.
  const back = wayOf(FLIGHT_MS / 2) - TAIL
  assert.deepEqual([...fx.tail.place.subarray(SEGMENTS * 6 - 3, SEGMENTS * 6)], [3 + (0.5 - 3) * back, 4 + (0.5 - 4) * back, 0 + (0.5 - 0) * back])
  near(fx.head.size[0], 0.02 * BEAM_HEAD, 'a thinner head than a comet’s')
  for (let a = 0; a < 3; a++) near(fx.head.colour[a], [1, 0, 0][a] * LIGHT, 'the actor’s colour, lit: ')
  // The glow: the third star, in the actor's colour, by its time — the clock is at 5, before the walk's next event at 7.
  assert.deepEqual([...fx.halo.colour.subarray(6, 9)], [1, 0, 0])
  near(fx.halo.alpha[2], haloAlpha(100))
  assert.equal(fx.halo.alpha[0], 0)
  assert.equal(fx.halo.alpha[1], 0)
  // The thread: between its two stars as they stand, in its actor's colour, by the events since the hop.
  assert.deepEqual([...fx.thread.place.subarray(0, 6)], [1, 0, 0, 0, 2, 0])
  for (let e = 0; e < 2; e++) {
    for (let a = 0; a < 3; a++) near(fx.thread.colour[e * 4 + a], [1, 0, 0][a] * LIGHT * threadAlpha(0), 'the actor’s red, lit by the events since: ')
    near(fx.thread.colour[e * 4 + 3], threadAlpha(0))
  }
  assert.ok(fx.thread.colour.subarray(8, 16).every((v) => v === 0), 'four events since: nothing stands in it')
  // The walk's next event begun: the glow is gone, whatever the clock.
  st.k = 7
  stepEffects(fx, st, 1000, scene)
  assert.equal(fx.halo.alpha[2], 0)
  assert.equal(fx.on.halo, false)
  // A clock with no walk in it leaves none of it standing.
  stepEffects(fx, {}, 9000, scene)
  assert.deepEqual(fx.on, { head: false, tail: false, ring: false, ray: false, pulse: false, halo: false, thread: false })
  assert.deepEqual([fx.head.place, fx.tail.place, fx.halo.colour, fx.halo.alpha, fx.thread.place, fx.thread.colour], kept, 'the same arrays: nothing is made')
})

test('a number interpolated into a shader is spelled as GLSL reads a float: it converts nothing', () => {
  // The read's glow took a whole number where a float was meant — `vec2 * float * 3` — and its vertex shader compiled
  // on no engine: the glow never drew, and the renderer said so at the program's first use. Every number a shader of the
  // engine takes is written through toFixed, whatever its constant looks like.
  for (const file of readdirSync(new URL('../../src/graph3d/', import.meta.url)).filter((f) => f.endsWith('.js'))) {
    const src = readFileSync(new URL(`../../src/graph3d/${file}`, import.meta.url), 'utf8')
    for (const m of src.matchAll(/\/\* glsl \*\/ `([^`]*)`/g)) for (const k of m[1].matchAll(/\$\{([^}]*)\}/g)) assert.match(k[1], /\.toFixed\(\d\)$/, `${file}: \${${k[1]}}`)
  }
  // The glow's own: three radii, and a float's spelling.
  assert.equal(HALO.toFixed(1), '3.0')
})

test('the effects warmed: every object is shown for one frame with nothing to draw, and what stood is put back', async () => {
  // A program is read by the driver at its first use. The warm frame makes that use the load's: seven objects shown, each with
  // nothing to draw, and then the flags and the ranges as they were.
  const shared = { iPos: new THREE.InstancedBufferAttribute(new Float32Array(6 * 3), 3), iColor: new THREE.InstancedBufferAttribute(new Float32Array(6 * 3), 3), iSize: new THREE.InstancedBufferAttribute(new Float32Array(6), 1) }
  const shown = mountEffects(newEffects(6, 2), new THREE.Scene(), shared)
  const names = ['tail', 'ray', 'head', 'ring', 'pulse', 'halo', 'thread']
  const was = names.map((k) => [shown[k].visible, shown[k].geometry.drawRange.start, shown[k].geometry.drawRange.count])
  assert.ok(was.every(([v]) => v === false), 'nothing is shown before anything stands in it')
  shown.warm()
  for (const k of names) {
    assert.equal(shown[k].visible, true, k)
    assert.deepEqual([shown[k].geometry.drawRange.start, shown[k].geometry.drawRange.count], [0, 0], k)
  }
  shown.unwarm()
  assert.deepEqual(names.map((k) => [shown[k].visible, shown[k].geometry.drawRange.start, shown[k].geometry.drawRange.count]), was)
  // A second warm after the unwarm is the same frame again.
  shown.warm()
  shown.unwarm()
  assert.deepEqual(names.map((k) => [shown[k].visible, shown[k].geometry.drawRange.start, shown[k].geometry.drawRange.count]), was)
})
