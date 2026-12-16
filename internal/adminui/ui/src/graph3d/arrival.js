// A galaxy arrives: the arithmetic, pure. When the layout stands, the stars
// start at the centre of the linked stars — each a little off it, on a spiral
// of its index over the count — and travel to their places: the nearest
// first, the farthest landing last, the whole inside 1.2 seconds with an
// ease-out, and the lines fade in over the last half. The distant field —
// faint points on a sphere beyond the galaxy — takes its places here, on a
// Fibonacci sphere turned by the base's hue; and the named stars breathe:
// their halos swell by a tenth over four seconds, each with its own phase. No
// random source and no clock is read: the same graph arrives the same way on
// every load. Under reduced motion the engine asks for none of it, and the
// answers here stand at rest (motion false: a star has travelled whole, and
// nothing swells).
export const ARRIVAL_MS = 1200 // the whole of the arrival
export const ARRIVAL_LAG_MS = 360 // the latest a star begins, so the farthest lands as the arrival ends
export const ARRIVAL_TRAVEL_MS = ARRIVAL_MS - ARRIVAL_LAG_MS // how long one star travels
export const ARRIVAL_START = 0.1 // the start's offset from the centre, as a share of the farthest place
export const ARRIVAL_LINES_FROM = 0.5 // the lines fade in from this share of the arrival
const GOLDEN = Math.PI * (3 - Math.sqrt(5))
const between = (v) => (v < 0 ? 0 : v > 1 ? 1 : v)

// easeOut is the travel's ease: a cubic out of the start — fast at first,
// settling at the place; whole at its end and nothing at its start.
export const easeOut = (k) => 1 - (1 - between(k)) ** 3

// lagOf is when a star's travel begins, in milliseconds: by the distance of
// its place from the centre against the farthest — the nearest at once, the
// farthest latest.
export const lagOf = (distance, farthest) => ARRIVAL_LAG_MS * (farthest > 0 ? between(distance / farthest) : 0)

// travelOf is how far a star has travelled at `ms` of the arrival with its
// lag: nothing before it begins, whole after it lands, the ease between.
export const travelOf = (ms, lag, motion = true) => (motion ? easeOut((ms - lag) / ARRIVAL_TRAVEL_MS) : 1)

// lineShare is the lines' ink at `ms` of the arrival: nothing over the first
// half, then a smooth rise to whole by the end.
export function lineShare(ms) {
  const k = between((ms / ARRIVAL_MS - ARRIVAL_LINES_FROM) / (1 - ARRIVAL_LINES_FROM))
  return k * k * (3 - 2 * k)
}

// spiral writes where the star `i` of `count` stands on a sphere of radius
// `r` about `c` (x, y, z): a Fibonacci sphere — the index over the count, the
// golden angle a step — into out at 3i. Nothing here is random.
export function spiral(i, count, r, c, out) {
  const z = 1 - (2 * (i + 0.5)) / count
  const s = Math.sqrt(Math.max(0, 1 - z * z))
  const a = i * GOLDEN
  const o = i * 3
  out[o] = c[0] + r * s * Math.cos(a)
  out[o + 1] = c[1] + r * s * Math.sin(a)
  out[o + 2] = c[2] + r * z
  return out
}

// planArrival writes the arrival's two arrays for a graph at rest, once:
// `start` — where each star begins: the centre of the linked stars, each on
// the spiral of its index, within a tenth of the farthest place — and `lag` —
// when its travel begins — from the places. Returns the farthest distance.
export function planArrival(places, centre, start, lag) {
  const n = lag.length
  const far = farthest(places, centre)
  for (let i = 0; i < n; i++) {
    spiral(i, n, far * ARRIVAL_START, centre, start)
    lag[i] = lagOf(Math.hypot(places[i * 3] - centre[0], places[i * 3 + 1] - centre[1], places[i * 3 + 2] - centre[2]), far)
  }
  return far
}
// farthest is the greatest distance of a place from the centre.
export function farthest(places, centre) {
  let far = 0
  for (let i = 0; i < places.length; i += 3) {
    const d = Math.hypot(places[i] - centre[0], places[i + 1] - centre[1], places[i + 2] - centre[2])
    if (d > far) far = d
  }
  return far
}

// arrivalStep writes into `positions` where each star stands at `ms` of the
// arrival: from its start toward its place by its travel; a star that landed
// stands at its place. Nothing is made here.
export function arrivalStep(ms, start, places, lag, positions, motion = true) {
  for (let i = 0; i < lag.length; i++) {
    const k = travelOf(ms, lag[i], motion)
    const o = i * 3
    for (let a = 0; a < 3; a++) positions[o + a] = k >= 1 ? places[o + a] : start[o + a] + (places[o + a] - start[o + a]) * k
  }
  return positions
}

// The distant field.
export const FIELD_POINTS = 400
export const FIELD_POINTS_FEW = 150 // on a narrow stage or a coarse screen
export const FIELD_NARROW = 300 // a stage under this width, in pixels
export const FIELD_RATIO = 1.5 // or a device pixel ratio under this
export const SKY_RADIUS = 2 // the sky's radius, as a multiple of the fitted distance: the dome the sky would be
export const FIELD_RADIUS = 3 * SKY_RADIUS // the field's sphere, as far behind the galaxy as three domes
export const FIELD_PARALLAX = 0.1 // the share of the camera's orbit the field turns by
export const FIELD_SIZE = 0.2 // a point's radius, as a share of the least star's at the rest view
export const FIELD_INK = 0.1 // and of its ink

// fieldCount is how many points the field draws on a stage `width` pixels
// wide at a device pixel ratio: fewer on a narrow stage or a coarse screen.
export const fieldCount = (width, ratio) => (width < FIELD_NARROW || ratio < FIELD_RATIO ? FIELD_POINTS_FEW : FIELD_POINTS)

// fieldPlaces writes `count` places on a sphere about the origin — a
// Fibonacci sphere turned about its axis by the base's hue, so no two bases
// share a field unless they share a hue — into out (x, y, z a point, on a
// sphere of radius 1: the engine scales it). Nothing here is random.
export function fieldPlaces(count, hue, out) {
  const turn = (hue * 2 * Math.PI) / 360
  for (let i = 0; i < count; i++) {
    const z = 1 - (2 * (i + 0.5)) / count
    const s = Math.sqrt(Math.max(0, 1 - z * z))
    const a = i * GOLDEN + turn
    const o = i * 3
    out[o] = s * Math.cos(a)
    out[o + 1] = z
    out[o + 2] = s * Math.sin(a)
  }
  return out
}

// The breathing of the named stars.
export const BREATH_MS = 4000
export const BREATH_BY = 0.1 // how far the halo swells at its most

// breath is the factor a named star's halo is drawn at while frames are
// drawn: from its own light to a tenth more and back over four seconds, each
// star in its own phase — its index over the count. At rest it is one.
export const breath = (i, count, ms, motion = true) => (motion ? 1 + (BREATH_BY * (1 - Math.cos((2 * Math.PI * ms) / BREATH_MS + (2 * Math.PI * i) / count))) / 2 : 1)
