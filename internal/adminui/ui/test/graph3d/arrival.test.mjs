// A galaxy arrives: the stagger, the ease, the start's offset, the field's
// places and the breathing — pure. Run by `npm test`.
import test from 'node:test'
import assert from 'node:assert/strict'
import {
  ARRIVAL_LAG_MS,
  ARRIVAL_MS,
  ARRIVAL_START,
  ARRIVAL_TRAVEL_MS,
  breath,
  BREATH_BY,
  BREATH_MS,
  easeOut,
  farthest,
  fieldCount,
  FIELD_INK,
  FIELD_NARROW,
  FIELD_PARALLAX,
  FIELD_POINTS,
  FIELD_POINTS_FEW,
  FIELD_RADIUS,
  FIELD_SIZE,
  fieldPlaces,
  lagOf,
  lineShare,
  planArrival,
  SKY_RADIUS,
  spiral,
  travelOf,
  arrivalStep,
} from '../../src/graph3d/arrival.js'
import { SKY_TURN_MAX_MS, SKY_TURN_MS, skyOffset, skyTurn } from '../../src/graph3d/sky.js'

const near = (a, b, eps = 1e-9) => assert.ok(Math.abs(a - b) <= eps, `${a} ≠ ${b}`)
// Six places on two axes and the centre: x of −3, −1, 1, 3 and y of ±2 — their distances 3, 1, 1, 3, 2, 2.
const places = Float32Array.from([-3, 0, 0, -1, 0, 0, 1, 0, 0, 3, 0, 0, 0, 2, 0, 0, -2, 0])
const centre = [0, 0, 0]
const plan = () => {
  const start = new Float32Array(18)
  const lag = new Float32Array(6)
  const far = planArrival(places, centre, start, lag)
  return { start, lag, far }
}

test('the nearest arrive first and the farthest land last, the whole inside 1.2 seconds', () => {
  const { lag, far } = plan()
  assert.equal(far, 3, 'the farthest place from the centre')
  // The lag is the distance against the farthest: the nearest at once, the farthest latest, each between.
  assert.deepEqual([...lag], [360, 120, 120, 360, 240, 240])
  assert.equal(lagOf(0, 3), 0, 'a star at the centre begins at once')
  assert.equal(lagOf(3, 3), ARRIVAL_LAG_MS, 'the farthest begins at the latest')
  assert.equal(lagOf(1, 0), 0, 'a graph whose places all stand at the centre: everybody at once')
  assert.ok(ARRIVAL_LAG_MS + ARRIVAL_TRAVEL_MS === ARRIVAL_MS, 'the farthest lands as the arrival ends')
  for (const l of lag) {
    assert.equal(travelOf(ARRIVAL_MS, l), 1, 'landed by the end')
    assert.equal(travelOf(l, l), 0, 'nothing before it begins')
  }
  // The last to land is a star at the farthest distance, and it lands on the last frame of the arrival.
  assert.ok(travelOf(ARRIVAL_MS - 1, ARRIVAL_LAG_MS) < 1)
  assert.equal(travelOf(ARRIVAL_MS - 1, lag[1]), 1, 'a near star landed long before')
  // The order holds for any two places: the nearer one is never waited for longer.
  const dist = (i) => Math.hypot(places[i * 3], places[i * 3 + 1], places[i * 3 + 2])
  for (let a = 0; a < 6; a++) for (let b = 0; b < 6; b++) assert.ok(!(dist(a) < dist(b)) || lag[a] <= lag[b], 'the nearer is never waited for longer')
})

test('the ease is out: nothing at its start, whole at its end, seven eighths at its middle, and never back', () => {
  assert.equal(easeOut(0), 0)
  assert.equal(easeOut(1), 1)
  assert.equal(easeOut(0.5), 0.875)
  assert.equal(easeOut(-1), 0, 'clamped under')
  assert.equal(easeOut(2), 1, 'clamped over')
  let was = 0
  for (let k = 0; k <= 100; k++) {
    const v = easeOut(k / 100)
    assert.ok(v >= was, 'never back')
    was = v
  }
  assert.ok(easeOut(0.01) > 3 * (easeOut(0.51) - easeOut(0.5)), 'fast at first, settling at the place')
})

test('the start is the linked centre with an offset by the index — the same for the same graph, never a random number', () => {
  const a = plan()
  const b = plan()
  assert.deepEqual([...a.start], [...b.start], 'deterministic to the bit')
  assert.deepEqual([...a.lag], [...b.lag])
  for (let i = 0; i < 6; i++) {
    near(Math.hypot(a.start[i * 3], a.start[i * 3 + 1], a.start[i * 3 + 2]), ARRIVAL_START * a.far, 1e-6, 'every start on the sphere of a tenth of the farthest place')
    assert.notDeepEqual([...a.start.subarray(i * 3, i * 3 + 3)], [...places.subarray(i * 3, i * 3 + 3)], 'a start is not its place')
  }
  assert.equal(new Set([...a.start].map((v) => v.toFixed(6))).size, 18, 'no two starts share a coordinate: the spiral spreads them')
  // A spiral point stands on its sphere, the first near the pole.
  const p = new Float32Array(400 * 3)
  spiral(0, 400, 2, [1, 2, 3], p)
  near(Math.hypot(p[0] - 1, p[1] - 2, p[2] - 3), 2, 1e-6)
  assert.ok(p[2] - 3 > 1.99, 'the index 0 stands at the top')
  spiral(399, 400, 2, [1, 2, 3], p)
  near(p[399 * 3 + 2] - 3, -1.995, 1e-6, 'the last near the other pole')
  // Every place at the centre: the starts are the centre, and nobody waits.
  const flat = new Float32Array(9)
  const lag = new Float32Array(3)
  assert.equal(planArrival(flat, centre, flat, lag), 0)
  assert.deepEqual([...flat], [0, 0, 0, 0, 0, 0, 0, 0, 0])
  assert.deepEqual([...lag], [0, 0, 0])
  assert.equal(farthest(places, [1, 0, 0]), 4, 'the farthest from a centre of its own')
})

test('a step writes each star between its start and its place, by its travel; at the end the places stand', () => {
  const { start, lag } = plan()
  const into = new Float32Array(18)
  assert.equal(arrivalStep(0, start, places, lag, into), into)
  assert.deepEqual([...into], [...start], 'the first frame: every star at its start')
  arrivalStep(ARRIVAL_MS, start, places, lag, into)
  assert.deepEqual([...into], [...places], 'the landing: the places, to the bit')
  for (const ms of [120, 300, 480, 700, 840, 1100]) {
    arrivalStep(ms, start, places, lag, into)
    for (let i = 0; i < 6; i++) {
      const k = travelOf(ms, lag[i])
      for (let a = 0; a < 3; a++) near(into[i * 3 + a], start[i * 3 + a] + (places[i * 3 + a] - start[i * 3 + a]) * k, 1e-6)
      if (k >= 1) assert.deepEqual([...into.subarray(i * 3, i * 3 + 3)], [...places.subarray(i * 3, i * 3 + 3)], 'a star that landed stands at its place')
    }
  }
})

test('the lines fade in over the last half: nothing before, whole at the end, a half at three quarters', () => {
  assert.equal(lineShare(0), 0)
  assert.equal(lineShare(ARRIVAL_MS / 2), 0)
  assert.equal(lineShare((ARRIVAL_MS * 3) / 4), 0.5)
  assert.equal(lineShare(ARRIVAL_MS), 1)
  assert.equal(lineShare(-5), 0)
  assert.equal(lineShare(5000), 1)
  let was = 0
  for (let ms = 0; ms <= ARRIVAL_MS; ms += 30) {
    assert.ok(lineShare(ms) >= was, 'never back')
    was = lineShare(ms)
  }
})

test('the field is four hundred places on a sphere three times the sky\'s radius — a hundred and fifty on a narrow stage or a coarse screen', () => {
  const out = new Float32Array(FIELD_POINTS * 3)
  assert.equal(fieldPlaces(FIELD_POINTS, 40, out), out)
  assert.equal(FIELD_RADIUS, 3 * SKY_RADIUS)
  for (let i = 0; i < FIELD_POINTS; i++) near(Math.hypot(out[i * 3], out[i * 3 + 1], out[i * 3 + 2]), 1, 1e-6, 'every place on the sphere')
  assert.ok(FIELD_RADIUS > SKY_RADIUS, 'none inside the sky: the field stands beyond the dome')
  const again = new Float32Array(FIELD_POINTS * 3)
  fieldPlaces(FIELD_POINTS, 40, again)
  assert.deepEqual([...again], [...out], 'deterministic to the bit')
  const other = new Float32Array(FIELD_POINTS * 3)
  fieldPlaces(FIELD_POINTS, 220, other)
  assert.notDeepEqual([...other], [...out], 'another hue, another field')
  const full = new Float32Array(FIELD_POINTS * 3)
  fieldPlaces(FIELD_POINTS, 360, full)
  const zero = new Float32Array(FIELD_POINTS * 3)
  fieldPlaces(FIELD_POINTS, 0, zero)
  for (let k = 0; k < full.length; k++) near(full[k], zero[k], 1e-6, 'a hue of 360 is a hue of 0')
  // The places are spread over the sphere: no clump at a pole, none two on top of another.
  let mean = 0
  for (let i = 0; i < FIELD_POINTS; i++) mean += out[i * 3 + 1]
  assert.ok(Math.abs(mean / FIELD_POINTS) < 0.01, 'centred about the equator')
  let least = 1
  for (let i = 0; i < 60; i++)
    for (let j = i + 1; j < 60; j++) least = Math.min(least, Math.hypot(out[i * 3] - out[j * 3], out[i * 3 + 1] - out[j * 3 + 1], out[i * 3 + 2] - out[j * 3 + 2]))
  assert.ok(least > 0.08, `two points nearer than a sphere of four hundred allows: ${least}`)
  const few = new Float32Array(FIELD_POINTS_FEW * 3)
  fieldPlaces(FIELD_POINTS_FEW, 40, few)
  for (let i = 0; i < FIELD_POINTS_FEW; i++) near(Math.hypot(few[i * 3], few[i * 3 + 1], few[i * 3 + 2]), 1, 1e-6)
  assert.equal(fieldCount(1440, 2), FIELD_POINTS)
  assert.equal(fieldCount(FIELD_NARROW, 1.5), FIELD_POINTS, 'the bounds are met, not gone under')
  assert.equal(fieldCount(390, 1), FIELD_POINTS_FEW, 'a coarse screen')
  assert.equal(fieldCount(299, 3), FIELD_POINTS_FEW, 'a narrow stage')
  assert.equal(fieldCount(390, 3), FIELD_POINTS, 'a phone at three is the whole field')
  assert.ok(FIELD_SIZE < 0.25 && FIELD_INK < 0.2 && FIELD_PARALLAX === 0.1)
})

test('the named stars breathe: a tenth over four seconds, each in the phase of its index; under reduced motion nothing travels, breathes or turns', () => {
  const n = 8
  assert.equal(breath(0, n, 0), 1, 'its own light at the start')
  near(breath(0, n, BREATH_MS / 2), 1 + BREATH_BY, 1e-9, 'a tenth more at half')
  near(breath(0, n, BREATH_MS), 1, 1e-9, 'back in four seconds')
  for (let i = 0; i < n; i++)
    for (let ms = 0; ms <= BREATH_MS; ms += 40) {
      const v = breath(i, n, ms)
      assert.ok(v >= 1 - 1e-9 && v <= 1 + BREATH_BY + 1e-9, `star ${i} at ${ms}: ${v}`)
      near(breath(i, n, ms), breath(i, n, ms + BREATH_MS), 1e-9, 'four seconds a cycle')
      near(breath(i, n, ms), breath(i + n, n, ms), 1e-9, 'the phase is the index over the count')
    }
  // Each in its own phase: the eighth is a half cycle from the first, and no two share a phase.
  near(breath(2, n, 0), 1 + BREATH_BY / 2, 1e-9, 'a quarter cycle on')
  near(breath(4, n, 0), 1 + BREATH_BY, 1e-9, 'a half cycle on: at its most while the first is at its own')
  assert.notEqual(breath(1, n, 300), breath(2, n, 300))
  assert.equal(new Set(Array.from({ length: n }, (_, i) => breath(i, n, 700).toFixed(6))).size, n)
  assert.equal(travelOf(300, 0, false), 1, 'under reduced motion a star stands at its place')
  assert.equal(breath(0, n, 2000, false), 1, 'nothing breathes')
  const { start, lag } = plan()
  const into = new Float32Array(18)
  arrivalStep(300, start, places, lag, into, false)
  assert.deepEqual([...into], [...places], 'the first frame is the rest\'s')
})

test('the sky\'s dome turns by a degree a minute while frames are drawn, by the time between two of them, and never under reduced motion', () => {
  near(skyTurn(0, 1000), 1 / 600, 1e-12, 'a second after a pause counts as a tenth of it: the bound')
  near(skyTurn(0, 1000 / 60), 1 / 3600, 1e-15, 'a frame a sixtieth: a sixtieth of a degree')
  assert.ok(SKY_TURN_MS / 60000 === 1 && SKY_TURN_MAX_MS < SKY_TURN_MS, 'a degree a minute, and a bound under it')
  assert.equal(skyTurn(12.5, 0), 12.5, 'two frames at once turn nothing')
  assert.equal(skyTurn(0, 60000 * 60 * 3), SKY_TURN_MAX_MS / SKY_TURN_MS, 'two frames far apart count as the most: a pause is no turn')
  assert.equal(skyTurn(7, 1000, false), 7, 'under reduced motion the dome never turns')
  // Drawn every sixtieth of a second, a minute of frames turns the dome by a degree.
  let deg = 0
  for (let f = 0; f < 3600; f++) deg = skyTurn(deg, 1000 / 60)
  near(deg, 1, 1e-9)
  assert.equal(skyOffset(0), 0)
  assert.equal(skyOffset(180), 1, 'half a turn: the texture\'s mirror')
  assert.equal(skyOffset(360), 0, 'a whole turn is where it began')
  near(skyOffset(-90), 1.5, 1e-9, 'never under zero')
  near(skyOffset(720 + 45), skyOffset(45), 1e-9, 'whole every two widths')
})
