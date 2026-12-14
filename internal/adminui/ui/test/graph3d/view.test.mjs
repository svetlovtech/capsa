import test from 'node:test'
import assert from 'node:assert/strict'
import { ASSEMBLY_MS, FRAMED, VIEW_ELEVATION, ballOf, dueThrough, extent, fitDistance, framedDistance, limitsOf, moveOf, newCurtain, project, scaleOf, starAt } from '../../src/graph3d/view.js'

// A camera on the z axis looking at the centre: the matrix three would give
// it — column-major, for the field of view.js and the canvas's aspect — with
// the near and the far planes of a scene.
function camera(distance, aspect, near = 1, far = 1000) {
  const t = Math.tan((25 * Math.PI) / 180)
  const e = new Float64Array(16)
  e[0] = 1 / (aspect * t)
  e[5] = 1 / t
  e[10] = -(far + near) / (far - near)
  e[11] = -1
  e[14] = (-2 * far * near) / (far - near)
  e[14] -= e[10] * distance
  e[15] = distance
  return e
}
const W = 800
const H = 400
const look = (positions, radii, distance = 100, aspect = W / H) =>
  project(new Float32Array(positions), new Float32Array(radii), camera(distance, aspect), scaleOf(H), W, H, new Float32Array((positions.length / 3) * 4))
const near = (a, b) => assert.ok(Math.abs(a - b) <= 1e-6 * Math.max(1, Math.abs(a), Math.abs(b)), `${a} is not ${b}`)

test('a star is where the camera sees it, and one far from it is smaller', () => {
  const screen = look([0, 0, 0, 20, 0, 0, 0, 0, 60], [10, 10, 10])
  assert.equal(screen.length, 12)
  near(screen[0], W / 2)
  near(screen[1], H / 2)
  assert.ok(screen[4] > W / 2 && screen[5] === H / 2, 'a star on the right of the axis is on the right of the canvas')
  near(screen[8], W / 2)
  // The third star is at 40 from the camera and the first at 100: two and a half times larger.
  near(screen[10] / screen[2], 2.5)
  near(screen[2], (10 * scaleOf(H)) / 100)
  // A star above the axis is above the centre: the canvas's y grows downward.
  assert.ok(look([0, 5, 0], [1])[1] < H / 2)
  near(extent(new Float32Array([3, 4, 0, 0, 0, -2])), 5)
})

test('a star behind the camera is nowhere', () => {
  const screen = look([0, 0, 150], [5])
  assert.ok(screen[3] < 0, 'its distance is not positive')
  assert.equal(starAt(screen, screen[0], screen[1], null), -1)
  assert.equal(starAt(screen, screen[0], screen[1], [true], true), -1)
})

test('the star under a point is the nearest within its radius, and never within less than the floor', () => {
  // x, y, the radius on the canvas, the distance: a large star, two small ones, a far one.
  const screen = new Float32Array([100, 100, 40, 10, 150, 100, 2, 10, 400, 300, 2, 10, 600, 400, 3, 10, 120, 100, 2, 10])
  assert.equal(starAt(screen, 85, 100), 0, 'inside a large star')
  assert.equal(starAt(screen, 150, 100), 1, 'on a small one')
  assert.equal(starAt(screen, 162, 100), 1, 'at the floor of twelve pixels')
  assert.equal(starAt(screen, 162.01, 100), -1, 'past it')
  assert.equal(starAt(screen, 158.9, 100, null, true), 1, 'a finger reaches nine')
  assert.equal(starAt(screen, 159.5, 100, null, true), -1)
  assert.equal(starAt(screen, 121, 100), 4, 'the nearest of two under the point')
  assert.equal(starAt(screen, 900, 100), -1, 'empty space')
  // A star a search dimmed is not under the pointer, and the large one does not catch the point from afar.
  assert.equal(starAt(screen, 150, 100, [true, false, true, true, true]), -1)
  assert.equal(starAt(screen, 80, 100, [false, true, true, true, true]), -1)
  assert.equal(starAt(screen, 80, 100), 0)
})

test('the fitted distance keeps the whole graph in view, on every shape of canvas', () => {
  const radius = 100
  let tall = 0
  for (const aspect of [0.5, 1, 2, 4]) {
    const width = H * aspect
    const fit = fitDistance(radius, aspect)
    if (aspect === 0.5) tall = fit
    const e = new Float32Array(18)
    for (const [k, p] of [[-radius, 0, 0], [radius, 0, 0], [0, -radius, 0], [0, radius, 0], [0, 0, -radius], [0, 0, radius]].entries()) e.set(p, k * 3)
    const screen = project(e, new Float32Array(6), camera(fit, aspect), scaleOf(H), width, H, new Float32Array(24))
    for (let i = 0; i < 6; i++) {
      assert.ok(screen[i * 4] > 0 && screen[i * 4] < width, `${aspect}: x ${screen[i * 4]}`)
      assert.ok(screen[i * 4 + 1] > 0 && screen[i * 4 + 1] < H, `${aspect}: y ${screen[i * 4 + 1]}`)
    }
    const limits = limitsOf(fit)
    assert.ok(limits.near < limits.min && limits.min < fit && fit < limits.max && limits.max < limits.far)
  }
  assert.ok(tall > fitDistance(radius, 2), 'a tall canvas needs more distance than a wide one')
  assert.ok(fitDistance(radius, 2) > fitDistance(50, 2), 'a larger graph needs more distance')
})

test('at rest the linked stars fill three quarters of the smaller dimension, the islands apart, from a third of the way up', () => {
  // Three linked stars and an island far out on its shell: the ball is the
  // linked stars' — their centre, and the farthest of them from it.
  const positions = new Float32Array([-100, 0, 0, 100, 0, 0, 0, 0, 50, 900, 0, 0])
  const ball = ballOf(positions, new Uint8Array([0, 0, 0, 1]))
  near(ball.centre[0], 0)
  near(ball.centre[2], 50 / 3)
  near(ball.radius, Math.hypot(100, 50 / 3))
  // With no linked star, every star counts.
  assert.deepEqual(ballOf(new Float32Array([3, 4, 0]), new Uint8Array([1])).centre, [3, 4, 0])
  for (const [width, height] of [[1600, 900], [900, 1600]]) {
    const fit = framedDistance(ball.radius, width, height)
    const screen = project(positions, new Float32Array(4), camera(fit, width / height), scaleOf(height), width, height, new Float32Array(16))
    const smaller = Math.min(width, height)
    for (let i = 0; i < 3; i++) {
      assert.ok(Math.abs(screen[i * 4] - width / 2) <= (FRAMED * smaller) / 2, `${width}x${height}: star ${i} stands ${screen[i * 4]} from the left`)
    }
    assert.ok(screen[12] > width, `${width}x${height}: the island is outside the view, on its shell`)
    const limits = limitsOf(fit)
    assert.ok(limits.min < fit && fit < limits.max)
  }
  assert.ok(framedDistance(100, 900, 1600) > framedDistance(100, 1600, 900), 'a tall canvas is asked by its taller side')
  near(Math.sin(VIEW_ELEVATION), 0.5)
})

test('an arrow is a drag in its way — a drag orbits, with Shift it pans — and the rest are the Galaxy’s', () => {
  assert.deepEqual(moveOf('ArrowRight'), { orbit: [48, 0] })
  assert.deepEqual(moveOf('ArrowLeft'), { orbit: [-48, 0] })
  assert.deepEqual(moveOf('ArrowUp'), { orbit: [0, -48] })
  assert.deepEqual(moveOf('ArrowDown', false, 30), { orbit: [0, 30] })
  assert.deepEqual(moveOf('ArrowLeft', true), { pan: [-48, 0] })
  assert.deepEqual(moveOf('ArrowDown', true), { pan: [0, 48] })
  assert.deepEqual(moveOf('+'), { zoom: 1.25 })
  assert.deepEqual(moveOf('='), { zoom: 1.25 })
  assert.deepEqual(moveOf('-'), { zoom: 0.8 })
  assert.deepEqual(moveOf('_'), { zoom: 0.8 })
  assert.deepEqual(moveOf('Home'), { fit: true })
  for (const key of ['a', 'Enter', 'Escape', 'Tab', 'Shift']) assert.equal(moveOf(key), null)
})

// The worker's posts of a layout of four hundred ticks: one every four while
// it steps, and the one at rest at the last — a hundred together.
function postsOfLayout() {
  const posts = []
  for (let tick = 4; tick <= 400; tick += 4) posts.push({ tick, ticks: 400 })
  posts[posts.length - 1].rest = true
  return posts
}

test('the graph is seen assembling itself one post a frame where frames are quick', () => {
  const posts = postsOfLayout()
  let head = 0
  let frames = 0
  for (let t = 0; head < posts.length; t += 1000 / 60, frames++) {
    const through = dueThrough(posts, head, t)
    assert.equal(through, head, `frame ${frames}: one post, not ${through - head + 1}`)
    if (head < posts.length - 1) assert.equal(posts[through].rest, undefined, `frame ${frames}: not at rest yet`)
    head = through + 1
  }
  // The hundredth frame applies the one at rest, within the span.
  assert.equal(head, 100)
  assert.equal(frames, 100)
  assert.ok((frames * 1000) / 60 <= ASSEMBLY_MS)
})

test('a frame that takes long applies every post that fell due in it, and the graph comes to rest in about the span', () => {
  const posts = postsOfLayout()
  const applied = []
  let head = 0
  let frames = 0
  // A frame of 450 ms, as a browser drawing WebGL through software takes.
  for (let t = 0; head < posts.length; t += 450, frames++) {
    const through = dueThrough(posts, head, t)
    applied.push(through - head + 1)
    head = through + 1
  }
  assert.equal(head, 100)
  assert.deepEqual(applied, [1, 25, 27, 26, 21])
  assert.ok(frames * 450 < 2 * ASSEMBLY_MS, `${frames} frames of 450 ms`)
  // Two seconds away — the tab hidden — and every post standing is due at once.
  assert.equal(dueThrough(postsOfLayout(), 0, 2000), 99)
  // A post is due by the layout's last tick, never by the last that arrived:
  // a layout still running posts a third of its posts and the clock is at 500 ms.
  assert.equal(dueThrough(postsOfLayout().slice(0, 30), 0, 500), 28)
  assert.equal(dueThrough(postsOfLayout().slice(0, 30), 0, 5000), 29)
})

test('under reduced motion the one post, at rest, is due at once', () => {
  const once = [{ tick: 400, ticks: 400, rest: true }]
  assert.equal(dueThrough(once, 0, 0), 0)
  const none = []
  assert.equal(dueThrough(none, 0, 0), -1)
})

test('the written layer is hidden while the graph assembles and while the camera is moved, and shown at rest', () => {
  const c = newCurtain()
  assert.equal(c.hidden, true)
  assert.equal(c.assemble(), true)
  // A drag that ends before the graph is at rest: still assembling, still hidden.
  assert.equal(c.start(), true)
  assert.equal(c.end(), true)
  assert.equal(c.rest(), false)
  assert.equal(c.hidden, false)
  // A move at rest hides the layer; its end shows it.
  assert.equal(c.start(), true)
  assert.equal(c.end(), false)
  // A drag that begins before the rest keeps the layer hidden until it ends.
  const d = newCurtain()
  d.assemble()
  assert.equal(d.start(), true)
  assert.equal(d.rest(), true)
  assert.equal(d.end(), false)
  // A graph laid out again hides the layer at once.
  assert.equal(d.assemble(), true)
})
