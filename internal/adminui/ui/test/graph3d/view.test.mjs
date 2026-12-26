import test from 'node:test'
import assert from 'node:assert/strict'
import { ASSEMBLY_MS, FRAMED, GLIDE_MS, TURN_SECONDS, TURN_FRAME, VIEW_ELEVATION, ballOf, glideStep, hazeLight, ballOfStars, dueThrough, extent, fitDistance, framedDistance, limitsOf, maskIsInput, moveOf, newCurtain, newTurn, project, projectBall, rimOf, scaleOf, starAt, turnable, turned } from '../../src/graph3d/view.js'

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

// The frames of the posts, as the engine's loop applies them: a frame at each
// `ms` of the clock, the posts dueThrough names applied one after another
// until the one at rest. The answer is the frame of each post, in their order.
function framesOf(posts, ms) {
  let head = 0
  const at = []
  for (let f = 0; head < posts.length; f++) {
    const through = dueThrough(posts, head, f * ms)
    while (head <= through) {
      at.push(f)
      head++
    }
  }
  return at
}

test('the graph is seen assembling itself about one post a frame at sixty a second, none before the clock says so', () => {
  const at = framesOf(postsOfLayout(), 1000 / 60)
  // The first frame finds the posts and starts the clock: none is due in it.
  assert.deepEqual(at.slice(0, 3), [1, 2, 3])
  assert.equal(new Set(at).size, 100, 'a frame shows one post, never two')
  // The hundred and third frame applies the one at rest, the clock at the span.
  assert.equal(at[99], 102)
  assert.equal((at[99] * 1000) / 60, ASSEMBLY_MS)
  // Before the clock reaches a post's tick the frame applies none: the sixth
  // post, at the tick twenty-four, is due after ninety-eight milliseconds.
  assert.equal(dueThrough(postsOfLayout(), 5, 97), 4)
  assert.equal(dueThrough(postsOfLayout(), 5, 98), 5)
})

test('at a hundred and twenty a second, and at a hundred and forty-four, a post is shown at the first frame after its due time', () => {
  // The clock paces the posts alike on a quick display: one every two frames
  // at a hundred and twenty a second, and the graph at rest at the span —
  // not at half of it, as one a frame whatever the clock would make it.
  assert.deepEqual(framesOf(postsOfLayout(), 1000 / 120).slice(0, 5), [2, 4, 6, 8, 10])
  assert.deepEqual(framesOf(postsOfLayout(), 1000 / 144).slice(0, 5), [2, 5, 7, 10, 12])
  for (const [hz, rest] of [[60, 102], [120, 203], [144, 243]]) {
    const posts = postsOfLayout()
    const at = framesOf(posts, 1000 / hz)
    assert.equal(at.length, 100, `${hz} a second: every post is shown`)
    assert.equal(new Set(at).size, 100, `${hz} a second: a frame shows one post, never two`)
    for (const j of [0, 48, 49, 98]) {
      // A post of the tick T is due once the clock is past the tick before it,
      // its share of the span: the frame before that applies none.
      const due = ((posts[j].tick - 1) * ASSEMBLY_MS) / posts[j].ticks
      assert.ok(at[j] * (1000 / hz) > due - 1e-9 && (at[j] - 1) * (1000 / hz) <= due + 1e-9, `${hz} a second: post ${j} at ${((at[j] * 1000) / hz).toFixed(1)} ms, due after ${due} ms`)
    }
    // The one at rest follows the last by a frame, and the clock is at the span.
    assert.equal(at[99], rest, `${hz} a second: the frame of the rest`)
    assert.ok(at[99] * (1000 / hz) > ASSEMBLY_MS - 17 && at[99] * (1000 / hz) <= ASSEMBLY_MS + 1e-9, `${hz} a second: at rest at the span`)
  }
})

test('a frame that takes long applies every post that fell due in it, and the graph comes to rest in about the span', () => {
  const posts = postsOfLayout()
  const at = framesOf(posts, 450)
  // A frame of 450 ms, as a browser drawing WebGL through software takes: the
  // first starts the clock and applies none, then every post that fell due.
  assert.deepEqual([...new Set(at)], [1, 2, 3, 4])
  assert.deepEqual([1, 2, 3, 4].map((f) => at.filter((x) => x === f).length), [26, 27, 26, 21])
  assert.ok(at[99] * 450 < 2 * ASSEMBLY_MS, `${at[99]} frames of 450 ms`)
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

test('a queue still filling waits for the clock: a post that is the last to have arrived is shown no earlier for standing alone', () => {
  // The worker posts while it steps the layout, and a frame can find one post
  // waiting whose next has not arrived. Shown at once for standing alone, the
  // graph would assemble in the worker's time, not in the span — before the
  // clock says so.
  const dueAt = (tick, ticks) => ((tick - 1) * ASSEMBLY_MS) / ticks // a post of a tick is due once the clock is past the tick before it
  const first = [{ tick: 4, ticks: 400, rest: false }]
  assert.equal(dueThrough(first, 0, 0), -1)
  assert.equal(dueThrough(first, 0, dueAt(4, 400) - 1), -1)
  assert.equal(dueThrough(first, 0, dueAt(4, 400) + 1), 0)
  // The first shown, the second alone: it waits for its own tick.
  const second = [{ tick: 4, ticks: 400 }, { tick: 8, ticks: 400 }]
  assert.equal(dueThrough(second, 1, dueAt(8, 400) - 1), 0)
  assert.equal(dueThrough(second, 1, dueAt(8, 400) + 1), 1)
  // Once the clock is past a post's tick it is due whenever it arrives; the
  // one at rest, alone at the head, at once.
  assert.equal(dueThrough(first.slice(0, 1), 0, 2000), 0)
  assert.equal(dueThrough([{ tick: 400, ticks: 400, rest: true }], 0, 0), 0)
  // Through the engine's loop: the posts one at a time, one a frame — the
  // worker at about the clock's pace — each alone at its frame. None is shown
  // at the frame it arrives before its due time: each at the first frame
  // after it, the last at rest after the span.
  const ms = 1000 / 60
  let head = 0
  const arrived = []
  const shown = []
  for (let f = 0; head < 100; f++) {
    if (f < 100) arrived.push({ tick: (f + 1) * 4, ticks: 400, rest: f === 99 })
    const through = dueThrough(arrived, head, f * ms)
    while (head <= through) {
      shown.push(f)
      head++
    }
  }
  assert.equal(shown.length, 100)
  for (let j = 0; j < 99; j++) {
    const due = dueAt((j + 1) * 4, 400)
    assert.ok(shown[j] >= j, `post ${j} shown at frame ${shown[j]}, arrived at ${j}`)
    assert.ok(shown[j] * ms > due, `post ${j} shown at ${(shown[j] * ms).toFixed(1)} ms, due after ${due} ms`)
    assert.ok(shown[j] - 1 < j || (shown[j] - 1) * ms <= due, `post ${j} could have been shown a frame earlier`)
  }
  assert.ok(shown[99] * ms > ASSEMBLY_MS - ms, `at rest at frame ${shown[99]}`)
})

test('a glide starts at 0, ends at 1, never turns back and is the same from either end', () => {
  assert.equal(glideStep(0), 0)
  assert.equal(glideStep(1), 1)
  assert.equal(glideStep(-1), 0, 'out of the span: the nearer end')
  assert.equal(glideStep(2), 1)
  assert.equal(glideStep(0.5), 0.5)
  let last = -1
  for (let k = 0; k <= 100; k++) {
    const at = glideStep(k / 100)
    assert.ok(at > last, `the step ${k} does not turn back`)
    last = at
    // Symmetric in its ease: the second half mirrors the first.
    near(1 - glideStep(1 - k / 100), at)
  }
  // Eased in: the first tenth of the span moves little, the middle much.
  assert.ok(glideStep(0.1) < 0.01, `a tenth of the span is ${glideStep(0.1)}`)
  assert.ok(glideStep(0.6) - glideStep(0.4) > 0.4, 'the middle of the span moves the most')
  assert.equal(GLIDE_MS, 700)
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

test("a constellation's ball is the centre of its stars and the farthest of them from it, on the canvas as a star is", () => {
  // Three stars of a constellation and one apart, which does not enter.
  const positions = new Float32Array([0, 0, 0, 4, 0, 0, 0, 2, 0, 100, 100, 100])
  const ball = new Float32Array(4)
  ballOfStars(positions, Int32Array.from([0, 1, 2]), ball)
  near(ball[0], 4 / 3)
  near(ball[1], 2 / 3)
  near(ball[2], 0)
  near(ball[3], Math.hypot(4 - 4 / 3, 2 / 3), 'the star at 4 is the farthest from the centre')
  // Its place on the canvas is a star's at the centre with the radius.
  const e = camera(100)
  const out = new Float32Array(4)
  projectBall(ball, e, scaleOf(H), W, H, out)
  const star = project(Float32Array.of(ball[0], ball[1], ball[2]), Float32Array.of(ball[3]), e, scaleOf(H), W, H, new Float32Array(4))
  assert.deepEqual([...out], [...star])
  assert.ok(out[2] > 0 && out[3] > 0)
  // A centre behind the camera keeps a distance that is not positive.
  projectBall(new Float32Array([0, 0, 150, 5]), e, scaleOf(H), W, H, out)
  assert.ok(out[3] < 0)
})

test("a constellation's outermost star is the one farthest from the linked centre; a tie goes to the smaller index", () => {
  const positions = new Float32Array([0, 0, 0, 2, 0, 0, 0, 4, 0, -5, 0, 0, 5, 0, 0])
  const centre = [0, 1, 0]
  assert.equal(rimOf(positions, Int32Array.from([0, 1, 2]), centre), 2, 'the star at four from the centre, not at three')
  assert.equal(rimOf(positions, Int32Array.from([3, 4]), centre), 3, 'two as far: the smaller index')
  // The centre of the linked stars, not of the constellation, decides.
  assert.equal(rimOf(positions, Int32Array.from([0, 2]), [-2, 0, 0]), 2)
  assert.equal(rimOf(positions, Int32Array.from([0, 2]), [2, 4, 0]), 0)
})

test('a haze keeps at most the light it has at the rest view, wherever the camera stands', () => {
  const fit = 100
  // At the rest view the two depths are one: the light is the rule as it stood.
  for (const rest of [50, 62, 80, 150, 400]) {
    const whole = Math.min(1, Math.max(0.35, 1.3 - (0.5 * rest) / fit))
    const atHand = Math.min(1, Math.max(0, rest / (0.5 * fit))) ** 2
    assert.equal(hazeLight(rest, rest, fit), whole * atHand)
  }
  // The light over the stage is the light times the quad's area, as the
  // square of the inverse depth: nearer than its rest place a haze spreads
  // its light and never grows it; farther, it is drawn as at the rest view.
  for (const rest of [55, 70, 120, 300]) {
    const restLight = hazeLight(rest, rest, fit) / (rest * rest)
    for (const depth of [1, 5, 20, rest / 3, rest / 2, (3 * rest) / 4, rest - 1e-6]) {
      assert.ok(hazeLight(depth, rest, fit) / (depth * depth) <= restLight + 1e-12, `nearer at ${depth} of ${rest}`)
    }
    assert.equal(hazeLight(rest * 2, rest, fit), hazeLight(rest, rest, fit))
    // And it is never nothing: a faint nebula, not a hole in the ground.
    assert.ok(hazeLight(rest / 4, rest, fit) > 0)
  }
  // A haze behind the rest camera is nowhere at the rest view, and nearer too.
  assert.equal(hazeLight(30, -20, fit), 0)
  assert.equal(hazeLight(30, 0, fit), 0)
})

test('a quarter of the period is a quarter of a turn, and the angle wraps', () => {
  near(turned(0, TURN_SECONDS / 4), Math.PI / 2)
  assert.ok(Math.abs(turned(0, TURN_SECONDS)) < 1e-9)
  assert.ok(Math.abs(turned(0, TURN_SECONDS) - 0) < 1e-9)
  near(turned(0, TURN_SECONDS / 8), Math.PI / 4)
  assert.ok(Math.abs(turned((3 * Math.PI) / 2, TURN_SECONDS / 4)) < 1e-9 || Math.abs(turned((3 * Math.PI) / 2, TURN_SECONDS / 4) - 2 * Math.PI) < 1e-9, 'three quarters and a quarter is a full turn')
  assert.ok(turned(-0.5, 0) > 0 && turned(-0.5, 0) < 2 * Math.PI, 'a negative azimuth is wrapped into the turn')
  assert.ok(turned(1, -1) >= 0, 'as one turned back')
  near(turned(1, 5, 20), turned(1, TURN_SECONDS / 4), "a period of its own: five seconds of twenty is a quarter")
  assert.equal(TURN_FRAME, 1000 / 30, 'the turn renders thirty frames a second at the most')
})

test('the galaxy turns of itself until the first input, and Turn starts it again', () => {
  const turn = newTurn()
  assert.equal(turn.on, true, 'no input yet: it turns at rest of itself')
  assert.equal(turn.pressed, false)
  assert.equal(turn.press(), true, 'Turn pressed')
  assert.equal(turn.on, true)
  assert.equal(turn.press(), false, 'Turn again: unpressed')
  assert.equal(turn.input(), false, 'the first input ends it')
  assert.equal(turn.on, false, 'and it stays still')
  assert.equal(turn.press(), true, 'Turn starts it again')
  turn.input()
  assert.equal(turn.pressed, false, 'any input ends it with the button unpressed')
  assert.equal(turn.on, false)
  const fresh = newTurn()
  assert.equal(fresh.press(), true, 'Turn pressed before any input: the galaxy turns on')
  assert.equal(fresh.press(), false, 'Turn again')
  assert.equal(fresh.on, false, 'two presses and no input: the galaxy stands still, the button unpressed')
})

test('Turn is pressed only where the page lets the galaxy turn: at rest with its layout shown, nothing opened and no search', () => {
  const page = { rest: true, shown: true, selected: -1, chosen: null, match: null }
  assert.equal(turnable(page), true)
  for (const held of [{ rest: false }, { shown: false }, { selected: 3 }, { chosen: new Uint8Array(4) }, { match: new Uint8Array(4) }]) {
    assert.equal(turnable({ ...page, ...held }), false, Object.keys(held)[0])
  }
})

test('the page\'s first search mask is no input, the same again neither, and another one an input: a search begun, changed or cleared', () => {
  const mask = new Uint8Array(4)
  assert.equal(maskIsInput(false, null, mask), false, 'the first mask is the page\'s')
  assert.equal(maskIsInput(true, mask, mask), false, 'the page asks again at every render: the same mask changes nothing')
  assert.equal(maskIsInput(true, null, mask), true, 'a search begun during a tour ends it')
  assert.equal(maskIsInput(true, mask, new Uint8Array(4)), true, 'a search changed')
  assert.equal(maskIsInput(true, mask, null), true, 'a search cleared')
  assert.equal(maskIsInput(true, null, null), false)
})
