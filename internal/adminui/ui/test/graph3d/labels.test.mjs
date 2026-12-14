import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { CARD_HEIGHT, CARD_MIN_WIDTH, CONSTELLATION_LABELS, CONSTELLATION_RADIUS, HUB_LABELS, LABEL_HEIGHT, LABEL_MIN, cardAt, placeLabels } from '../../src/graph3d/labels.js'

// Twelve stars in a row, ten pixels wide on the canvas, a hundred apart.
const N = 12
const screen = new Float32Array(N * 4)
for (let i = 0; i < N; i++) screen.set([100 + i * 100, 200, 10, 50], i * 4)
const wide = (w, h = 400) => ({ screen, width: w, height: h, measure: () => 40 })
const of = (out, i) => out.labels.find((l) => l.i === i)

test('a selected star and its neighbours are named before the hubs, which are named at rest alone', () => {
  const hubs = [3, 4, 5, 6, 7, 8, 9, 10, 11]
  const rest = placeLabels({ ...wide(1400), hubs })
  assert.equal(rest.labels.length, HUB_LABELS)
  assert.deepEqual(rest.labels.map((l) => l.i), hubs.slice(0, HUB_LABELS))
  assert.ok(rest.labels.every((l) => l.kind === 'hub'))
  const picked = placeLabels({ ...wide(1400), hubs, selected: 2, kin: [9, 0] })
  assert.deepEqual(picked.labels.map((l) => l.i), [2, 9, 0], 'the selected first, then its neighbours')
  assert.ok(picked.labels.every((l) => l.kind === 'kin'), 'a hub gives way to a lit star')
  // A star named as a neighbour is named once, wherever it stands in the list.
  assert.equal(placeLabels({ ...wide(1400), hubs, selected: 2, kin: [9, 2, 0] }).labels.length, 3)
  const hovered = placeLabels({ ...wide(1400), hubs, selected: 2, kin: [9], hovered: 5, card: { w: 220, h: CARD_HEIGHT } })
  assert.deepEqual(hovered.labels.map((l) => l.i), [2, 9], 'the selection keeps its names under a hover')
  assert.ok(hovered.card && hovered.card.h === CARD_HEIGHT)
})

test('no label is over another, none leaves the canvas, and a small star is not named', () => {
  // Two stars close by: the first claims the right, the second takes the left.
  const twin = new Float32Array([100, 200, 10, 50, 130, 200, 10, 50])
  const out = placeLabels({ screen: twin, width: 1000, height: 400, measure: () => 40, hubs: [0, 1] })
  assert.deepEqual(out.labels.map((l) => l.i), [0, 1])
  assert.equal(of(out, 1).x, 130 - 10 - 6 - 40, 'the second star takes the left')
  for (const [a, b] of [[0, 1]]) {
    const p = out.labels[a]
    const q = out.labels[b]
    assert.ok(p.x + p.w <= q.x || q.x + q.w <= p.x || p.y + p.h <= q.y || q.y + q.h <= p.y)
  }
  // A star under six pixels on the canvas is not named, and the next in rank takes its place.
  const small = new Float32Array([...screen.slice(0, 8), 300, 200, LABEL_MIN - 0.01, 50])
  const sized = placeLabels({ screen: small, width: 1400, height: 400, measure: () => 40, hubs: [0, 1, 2] })
  assert.deepEqual(sized.labels.map((l) => l.i), [0, 1], 'a star under six pixels has no label')
  // A star the search dimmed is named by no label, at rest or as a neighbour.
  const match = [true, false, true]
  assert.deepEqual(placeLabels({ screen: small, width: 1400, height: 400, measure: () => 40, hubs: [0, 1, 2], match }).labels.map((l) => l.i), [0])
  assert.equal(placeLabels({ screen: small, width: 1400, height: 400, measure: () => 40, selected: 1, kin: [1, 2], match }).labels.length, 0)
  // A label that fits on neither side of its star is dropped, never clipped.
  const edge = new Float32Array([50, 200, 10, 50])
  assert.equal(placeLabels({ screen: edge, width: 100, height: 400, measure: () => 60, hubs: [0] }).labels.length, 0)
  assert.deepEqual(placeLabels({ screen: edge, width: 100, height: 400, measure: () => 20, hubs: [0] }).labels.map((l) => l.i), [0])
})

test('a hub is not named within a label\'s height of a labelled star: the core is not crowded', () => {
  // Two hubs a dozen pixels apart: the most linked is named whatever the crowd,
  // the second gives way — and in the other order it is the other that stands.
  const close = new Float32Array([100, 200, 10, 50, 112, 200, 10, 50])
  assert.deepEqual(placeLabels({ screen: close, width: 1000, height: 400, measure: () => 40, hubs: [0, 1] }).labels.map((l) => l.i), [0])
  assert.deepEqual(placeLabels({ screen: close, width: 1000, height: 400, measure: () => 40, hubs: [1, 0] }).labels.map((l) => l.i), [1], 'the most linked is named first')
  // A core where every hub crowds the most linked: it is named, the rest are not.
  const core = new Float32Array([500, 200, 12, 50, 504, 203, 10, 50, 497, 197, 10, 50, 506, 199, 9, 50, 494, 204, 10, 50])
  const crowded = placeLabels({ screen: core, width: 1000, height: 400, measure: () => 40, hubs: [3, 0, 1, 2, 4] })
  assert.deepEqual(crowded.labels.map((l) => l.i), [3], 'the most linked is named whatever the crowd')
  assert.equal(crowded.labels[0].kind, 'hub')
  // A star under six pixels is still not named, the most linked too; and a
  // star the search dimmed, never.
  const tiny = Float32Array.from(core)
  tiny[14] = LABEL_MIN - 0.01
  assert.deepEqual(placeLabels({ screen: tiny, width: 1000, height: 400, measure: () => 40, hubs: [3, 0] }).labels.map((l) => l.i), [0])
  const dimmed = [true, true, true, false, true]
  assert.deepEqual(placeLabels({ screen: core, width: 1000, height: 400, measure: () => 40, hubs: [3, 0], match: dimmed }).labels.map((l) => l.i), [0])
  // Eighteen pixels apart, past a label's height: both are named, on either side.
  const apart = new Float32Array([100, 200, 10, 50, 100 + LABEL_HEIGHT + 2, 200, 10, 50])
  assert.deepEqual(placeLabels({ screen: apart, width: 1000, height: 400, measure: () => 40, hubs: [0, 1] }).labels.map((l) => l.i), [0, 1])
  // A star named as the selected one's neighbour counts the same.
  const kin = new Float32Array([100, 200, 10, 50, 108, 200, 10, 50, 300, 200, 10, 50])
  assert.deepEqual(placeLabels({ screen: kin, width: 1000, height: 400, measure: () => 40, hubs: [1, 2], selected: 0, kin: [] }).labels.map((l) => l.i), [0], 'a hub beside the selected star gives way')
})

test('the hovered star\'s card stands beside it, inside the canvas, on the left when the right has no room', () => {
  const w = CARD_MIN_WIDTH
  let box = cardAt(100, 200, 10, w, CARD_HEIGHT, 1000, 400)
  assert.deepEqual([box.x, box.y], [116, 171])
  box = cardAt(900, 200, 10, w, CARD_HEIGHT, 1000, 400)
  assert.equal(box.x, 900 - 10 - 6 - w, 'flipped to the left')
  box = cardAt(990, 200, 10, w, CARD_HEIGHT, 1000, 400)
  assert.equal(box.x + w, 974, 'on the left of the star, its edge a gap from the star')
  box = cardAt(996, 200, 10, w, CARD_HEIGHT, 900, 400)
  assert.equal(box.x + w, 896, 'a canvas narrower than both sides keeps the card inside the right edge')
  box = cardAt(100, 20, 10, w, CARD_HEIGHT, 1000, 400)
  assert.equal(box.y, 4, 'kept inside the top')
  box = cardAt(100, 390, 10, w, CARD_HEIGHT, 1000, 400)
  assert.equal(box.y + CARD_HEIGHT, 396, 'kept inside the bottom')
  const out = placeLabels({ screen: new Float32Array([100, 200, 10, 50, 150, 200, 10, 50]), width: 1000, height: 400, measure: () => 40, hovered: 0, selected: 1, kin: [1], card: { w, h: CARD_HEIGHT } })
  assert.deepEqual([out.card.x, out.card.y], [116, 171])
  assert.equal(of(out, 1), undefined, 'a label gives way to the card')
})

// A constellation is named at rest alone, after the hubs: the six biggest,
// beside its outermost star on the side away from the linked centre, while
// its radius on the canvas is forty pixels or more and its hub is not dimmed.
// Its name carries its count of stars — the layer writes the text whose width
// it was given. It keeps clear of every label, of the card and of the edge —
// or is dropped: it is not moved.
const sky = [700, 700, 200, 80, 60] // a constellation: its hub, its outermost star's x and y, its radius, the distance
const seen = (...rest) => rest.map(([hub, x, y, rad, d = 60]) => ({ hub, id: hub, size: 12, x, y, r: 5, cx: 0, cy: y, rad, d, w: 120 }))
const GAP = 6 // between a star and what is written beside it

test('a constellation is named at rest after the hubs, and by no hover or selection', () => {
  const rest = placeLabels({ ...wide(1400), hubs: [0, 1, 2], constellations: seen(sky) })
  assert.deepEqual(rest.labels.filter((l) => l.i !== undefined).map((l) => l.i), [0, 1, 2], 'the hubs first')
  const name = rest.labels.at(-1)
  assert.equal(name.kind, 'constellation')
  assert.equal(name.hub, 700)
  assert.equal(name.size, 12, 'the name carries its count of stars: the layer writes no "undefined"')
  assert.deepEqual([name.x, name.y, name.w, name.h], [700 + 5 + GAP, 200 - LABEL_HEIGHT / 2, 120, LABEL_HEIGHT], 'beside its outermost star, away from the centre')
  const inward = placeLabels({ ...wide(1400), constellations: [{ ...seen(sky)[0], cx: 1400 }] }).labels.at(-1)
  assert.deepEqual([inward.x, inward.y], [700 - 5 - GAP - 120, 200 - LABEL_HEIGHT / 2], 'the centre on the other side: the name on the left of the star')
  const noConstellation = (out) => assert.equal(out.labels.filter((l) => l.kind === 'constellation').length, 0)
  noConstellation(placeLabels({ ...wide(1400), constellations: seen(sky), hovered: 3 }))
  assert.equal(placeLabels({ ...wide(1400), constellations: seen(sky), hovered: 3 }).labels.length, 0, 'not under a hover')
  const picked = placeLabels({ ...wide(1400), constellations: seen(sky), selected: 3, kin: [4] })
  assert.deepEqual(picked.labels.map((l) => l.i), [3, 4], 'not under a selection: the selected and its neighbours alone')
})

test('a constellation is not named under forty pixels, nor dimmed, nor over a label, nor off the edge; six at the most', () => {
  assert.equal(placeLabels({ ...wide(1400), constellations: seen([700, 700, 200, CONSTELLATION_RADIUS - 0.01]) }).labels.length, 0, 'a small far cluster is not named')
  assert.equal(placeLabels({ ...wide(1400), constellations: seen([700, 700, 200, CONSTELLATION_RADIUS]) }).labels.length, 1, 'forty pixels is named')
  assert.equal(placeLabels({ ...wide(1400), constellations: seen([700, 700, 200, 80, -1]) }).labels.length, 0, 'a centre behind the camera')
  const dim = Array.from({ length: N }, () => true)
  dim[700] = false
  assert.equal(placeLabels({ ...wide(1400), constellations: seen(sky), match: dim }).labels.length, 0, 'its hub dimmed by a search')
  // A hub's label stands where the constellation's name would: the name gives way.
  const under = new Float32Array(N * 4)
  for (let i = 0; i < N; i++) under.set([100 + i * 100, 200, 10, 50], i * 4)
  // A hub's label stands on each side of the star: the name gives way.
  const crowded = placeLabels({ screen: under, width: 1400, height: 400, measure: () => 40, hubs: [6, 5], constellations: seen([700, 700, 200, 80]) })
  assert.deepEqual(crowded.labels.map((l) => l.i), [6, 5], 'the stars are named, the constellation is not')
  // The other side of the star is free: there the name stands, clear of the label.
  const beside = new Float32Array(N * 4)
  for (let i = 0; i < N; i++) beside.set([100 + i * 100, 200, 10, 50], i * 4)
  beside.set([700 + 5 + GAP, 200, 10, 50], 6 * 4) // the hub's label begins where the name would, on the right
  const turned = placeLabels({ screen: beside, width: 1400, height: 400, measure: () => 40, hubs: [6], constellations: seen([700, 700, 200, 80]) })
  assert.equal(turned.labels.at(-1).kind, 'constellation')
  assert.equal(turned.labels.at(-1).x + 120 + 2 <= turned.labels[0].x, true, "on the left of its star, clear of the hub's label")
  // A constellation's name is set as a star's label is: nothing widens its
  // text beyond the width the layer measured.
  const css = readFileSync(new URL('../../src/map.css', import.meta.url), 'utf8')
  const rule = css.slice(css.indexOf('.graph-label.is-constellation {'))
  assert.doesNotMatch(rule.slice(0, rule.indexOf('}')), /letter-spacing/, "no letter-spacing on a constellation's name")
  const twice = placeLabels({ ...wide(1400), constellations: seen([700, 700, 200, 80], [700, 700, 200, 90]) }).labels
  assert.equal(twice.length, 2, 'a second name at the same star takes the other side')
  assert.ok(twice[0].x > twice[1].x && twice[1].x + twice[1].w + 2 <= twice[0].x, 'the first away from the centre, the second on the other side, clear of it')
  assert.equal(placeLabels({ ...wide(1400), constellations: seen([10, 700, 9, 80]) }).labels.length, 0, 'off the edge: too near the top for its row')
  const rim = placeLabels({ ...wide(1400), constellations: seen([10, 1394, 200, 80]) }).labels.at(-1)
  assert.deepEqual([rim.x, rim.y], [1394 - 5 - GAP - 120, 200 - LABEL_HEIGHT / 2], 'no room on the far side at the edge: the name stands on the other')
  const seven = seen(...Array.from({ length: 7 }, (_, k) => [k, 100 + k * 190, 200, 80]))
  const six = placeLabels({ ...wide(1400), constellations: seven })
  assert.deepEqual(six.labels.map((l) => l.hub), [0, 1, 2, 3, 4, 5].slice(0, CONSTELLATION_LABELS), 'the six biggest, in their order')
  for (const [a, b] of [[0, 1], [1, 2]]) {
    const p = six.labels[a]
    const q = six.labels[b]
    assert.ok(p.x + p.w <= q.x || q.x + q.w <= p.x || p.y + p.h <= q.y || q.y + q.h <= p.y, 'no name over another')
  }
})
