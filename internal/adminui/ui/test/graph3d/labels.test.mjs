import test from 'node:test'
import assert from 'node:assert/strict'
import { CARD_HEIGHT, CARD_MIN_WIDTH, HUB_LABELS, LABEL_MIN, cardAt, placeLabels } from '../../src/graph3d/labels.js'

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
  // Two stars on one spot and a third close by: the first claims the place.
  const twin = new Float32Array([100, 200, 10, 50, 100, 200, 10, 50, 130, 200, 10, 50])
  const out = placeLabels({ screen: twin, width: 1000, height: 400, measure: () => 40, hubs: [0, 1, 2] })
  assert.deepEqual(out.labels.map((l) => l.i), [0, 1], 'the star at the same spot takes the left; the third one, with no room left, is dropped')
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
