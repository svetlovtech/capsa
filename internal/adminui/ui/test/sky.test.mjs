import test from 'node:test'
import assert from 'node:assert/strict'
import '../../../../site/sky.js'

const { layout, fit, project, hit, labelAt } = globalThis.capsaSky

test('the busiest note is the hub and a disconnected component keeps every index', () => {
  const edges = [[1, 2], [3, 2], [4, 5]]
  const positions = layout(7, edges)
  assert.deepEqual(positions, layout(7, edges))
  assert.equal(positions.hubs[0], 2)
  assert.equal(positions.x[2], 0)
  assert.equal(positions.y[2], 0)
  assert.equal(new Set(positions.hubs).size, 7)
  assert.equal(new Set([...positions.x].map((x, i) => x + '/' + positions.y[i])).size, 7)
})

test('the fitted spiral keeps even a single note or a long chain in the viewport', () => {
  for (const size of [0, 1, 2, 7, 72, 2000]) {
    const edges = Array.from({ length: Math.max(0, size - 1) }, (_, i) => [i, i + 1])
    const field = layout(size, edges)
    const points = { x: [], y: [], depth: [] }
    for (const [w, h] of [[320, 480], [1440, 620]]) {
      project(field, fit(w, h), .14, .58, points)
      for (let i = 0; i < size; i++) {
        assert.ok(points.x[i] > 0 && points.x[i] < w)
        assert.ok(points.y[i] > 0 && points.y[i] < h)
      }
    }
  }
})

test('a label picks its real note and empty space picks none', () => {
  const labels = [{ x: 24, y: 18, w: 88, i: 7 }]
  assert.equal(labelAt(labels, 60, 22), 7)
  assert.equal(labelAt(labels, 180, 22), -1)
  assert.equal(labelAt(labels, 60, 60), -1)
})

test('turning the disc moves a note and its hit target together', () => {
  const field = layout(16, [[0, 1], [2, 0]])
  const points = { x: [], y: [], depth: [] }
  const match = Array(16).fill(true)
  const pick = () => hit(points, [], points.x[1], points.y[1], () => 4, match, 0)
  project(field, fit(1280, 720), .14, .58, points)
  const before = points.x[1]
  assert.equal(pick(), 1)
  project(field, fit(1280, 720), .92, .88, points)
  assert.notEqual(points.x[1], before)
  assert.equal(pick(), 1)
  assert.equal(points.x[0], 640)
  assert.equal(points.y[0], 360)
  match[1] = false
  assert.notEqual(pick(), 1)
})
