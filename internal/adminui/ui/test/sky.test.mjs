import test from 'node:test'
import assert from 'node:assert/strict'
import '../../../../site/sky.js'

const { layout, fit, labelAt } = globalThis.capsaSky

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
    const { x, y } = layout(size, edges)
    for (const [w, h] of [[320, 480], [1440, 620]]) {
      const { k, tx, ty } = fit(w, h)
      for (let i = 0; i < size; i++) {
        assert.ok(Math.abs(x[i] * k) < tx)
        assert.ok(Math.abs(y[i] * k) < ty)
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
