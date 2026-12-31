// A still of a galaxy: where its stars land, how the pointer turns it and
// what a paint draws. The canvas is a counting stub: a gradient is made once a
// star before the camera, and the lines are stroked once a band.
import test from 'node:test'
import assert from 'node:assert/strict'
import { AZIMUTH, FINE, FLOOR, HIGH, LINE_ALPHA, LINE_ALPHA_FAR, LOW, REACH, REST, STAR, angleOf, frameOf, paintStill, sizesOf, stillOf } from '../../src/graph3d/still.js'
import { COVER_HEAD, COVER_WAY, TAIL_ALPHA, coverOf } from '../../src/replay-field.js'
import { skyOf } from '../../src/graph3d/sky.js'
import { FOV, VIEW_ELEVATION, ballOf, scaleOf } from '../../src/graph3d/view.js'
import { radiusOf } from '../../src/stars.js'

const near = (a, b, what = '') => assert.ok(Math.abs(a - b) <= 1e-6 * Math.max(1, Math.abs(a), Math.abs(b)), `${what}${a} is not ${b}`)
const DEGREE = Math.PI / 180
const W = 400
const H = 250

// where a star lands, by the formula: the camera `fit` from the ball's centre
// along the rest direction, looking at it, the y axis up; a pixel is the same
// angle on both axes. Written apart from the module, to check it.
function lands(star, centre, fit, radii) {
  const d = [0, Math.sin(VIEW_ELEVATION), Math.cos(VIEW_ELEVATION)]
  const c = centre.map((v, k) => v + d[k] * fit)
  const rel = star.map((v, k) => v - c[k])
  const depth = -(rel[0] * d[0] + rel[1] * d[1] + rel[2] * d[2]) // positive before the camera
  const up = rel[1] * Math.cos(VIEW_ELEVATION) - rel[2] * Math.sin(VIEW_ELEVATION)
  const half = Math.tan(((FOV / 2) * Math.PI) / 180)
  return [((rel[0] / depth / (half * (W / H)) + 1) * W) / 2, (1 - up / depth / half) * (H / 2), (radii * scaleOf(H)) / depth, depth]
}

test('a star before the camera lands where the formula says, in pixels, and the centre of the ball is the centre of the canvas', () => {
  // Two linked stars and an island beyond them: the view is framed on the pair.
  const positions = new Float32Array([-10, 0, 0, 10, 0, 0, 0, 20, -7, 4, -3, 5])
  const islands = new Uint8Array([0, 0, 1, 0])
  const radii = new Float32Array([0.3, 0.2, 0.25, 0.1])
  const { centre, fit } = frameOf(positions, islands, W, H)
  assert.deepEqual(centre, [4 / 3, -1, 5 / 3], 'the linked stars alone, their mean')
  near(fit, ballOf(positions, islands).radius / (Math.tan((25 * Math.PI) / 180) * 0.75), 'three quarters of the smaller dimension')
  const screen = stillOf(positions, islands, radii, W, H)
  for (const i of [0, 1, 3]) {
    const [x, y, r, w] = lands([...positions.slice(i * 3, i * 3 + 3)], centre, fit, radii[i])
    near(screen[i * 4], x, `star ${i}: x `)
    near(screen[i * 4 + 1], y, `star ${i}: y `)
    near(screen[i * 4 + 2], r, `star ${i}: radius `)
    near(screen[i * 4 + 3], w, `star ${i}: depth `)
  }
  // The ball's centre is the canvas's centre, whoever is asked after it.
  const mid = stillOf(new Float32Array([...centre]), null, new Float32Array([1]), W, H)
  near(mid[0], W / 2)
  near(mid[1], H / 2)
})

test('a star behind the camera is nowhere, and one a little behind the ball is not', () => {
  const positions = new Float32Array([-10, 0, 0, 10, 0, 0])
  const islands = new Uint8Array([0, 0])
  const { centre, fit } = frameOf(positions, islands, W, H)
  const d = [0, Math.sin(VIEW_ELEVATION), Math.cos(VIEW_ELEVATION)]
  const behind = centre.map((v, k) => v + d[k] * fit * 2) // past the camera
  const all = new Float32Array([...positions, ...behind, 0, 0, -60])
  const screen = stillOf(all, new Uint8Array([0, 0, 1, 1]), new Float32Array([0.3, 0.3, 0.3, 0.3]), W, H)
  assert.ok(screen[2 * 4 + 3] < 0, 'its distance is not positive')
  assert.ok(screen[3 * 4 + 3] > 0, 'far behind the ball, still before the camera')
  assert.ok(screen[3 * 4 + 2] < screen[0 * 4 + 2], 'and smaller for it')
})

test('the middle of the card is the rest view, the edges are the bounds and the clamps hold past them', () => {
  const [az0, el0] = angleOf(W / 2, H / 2, W, H)
  near(az0, REST[0])
  near(el0, REST[1])
  near(el0, 30 * DEGREE)
  near(angleOf(0, H / 2, W, H)[0], -AZIMUTH)
  near(angleOf(W, H / 2, W, H)[0], AZIMUTH)
  near(angleOf(W / 2, 0, W, H)[1], HIGH)
  near(angleOf(W / 2, H, W, H)[1], LOW)
  near(angleOf(W / 4, H / 2, W, H)[0], -AZIMUTH / 2, 'halfway across, half the turn')
  near(angleOf(W / 2, H / 4, W, H)[1], 45 * DEGREE, 'a quarter down, halfway from high to rest')
  near(angleOf(W / 2, (3 * H) / 4, W, H)[1], 20 * DEGREE, 'three quarters down, halfway from rest to low')
  for (const [x, y] of [[-80, -50], [W * 3, H * 3], [-1, H / 2], [W / 2, -1]]) {
    const [az, el] = angleOf(x, y, W, H)
    assert.ok(Math.abs(az) <= AZIMUTH && el >= LOW && el <= HIGH, `${x}, ${y} is held`)
  }
  // The rest view through the angle is the rest view.
  const positions = new Float32Array([-10, 0, 0, 10, 0, 0, 0, 20, -7])
  const radii = new Float32Array([0.3, 0.2, 0.25])
  const rest = stillOf(positions, new Uint8Array([0, 0, 1]), radii, W, H)
  const middle = stillOf(positions, new Uint8Array([0, 0, 1]), radii, W, H, angleOf(W / 2, H / 2, W, H))
  for (let k = 0; k < rest.length; k++) near(middle[k], rest[k])
  // A turn moves a star off the axis, and writes into the buffer it is given.
  const out = new Float32Array(12)
  const turned = stillOf(positions, null, radii, W, H, [AZIMUTH, LOW], out)
  assert.equal(turned, out)
  assert.notEqual(out[0], stillOf(positions, null, radii, W, H)[0])
})

// A counting stub of a 2D context, and the canvas's tokens read through the
// style of a canvas that has them.
function counter() {
  const counts = {}
  const ctx = { canvas: {}, fillStyle: '', strokeStyle: '', lineWidth: 0, globalAlpha: 1 }
  for (const name of ['setTransform', 'fillRect', 'beginPath', 'moveTo', 'lineTo', 'stroke', 'arc', 'fill', 'createRadialGradient', 'createLinearGradient', 'addColorStop']) {
    ctx[name] = () => {
      counts[name] = (counts[name] || 0) + 1
      return { addColorStop: ctx.addColorStop }
    }
  }
  return { ctx, counts }
}
globalThis.getComputedStyle = () => ({ getPropertyValue: (name) => ({ '--poster-ink': '#fffaf6', '--poster': '#14161d' })[name] || '' })

// A graph of n stars on a spiral about the centre — every one before the
// camera — and `lines` lines among them, each between two different stars.
function graph(n, lines) {
  const golden = Math.PI * (3 - Math.sqrt(5))
  const positions = new Float32Array(n * 3)
  for (let i = 0; i < n; i++) {
    const y = 1 - (2 * (i + 0.5)) / n
    const r = 12 * Math.sqrt(n) * Math.sqrt(1 - y * y)
    positions.set([r * Math.cos(i * golden), 12 * Math.sqrt(n) * y * 0.6, r * Math.sin(i * golden)], i * 3)
  }
  const nodes = Array.from({ length: n }, (_, i) => ({ path: `notes/${i}`, type: i % 3 ? 'Note' : 'Task', status: 'stable', chunks: 1 + (i % 7), trust_tier: null }))
  const islands = new Uint8Array(n)
  const ends = []
  for (let k = 0; k < lines; k++) {
    const a = k % n
    const b = (a * 7 + 3 + (k >= n ? 1 : 0)) % n
    ends.push([a, b])
    islands[a] = 0
    islands[b] = 0
  }
  islands.fill(0)
  return { positions, nodes, islands, ends }
}

test('a paint of 240 stars and 400 lines: the lines are stroked at most twice, and a halo is made once a star', () => {
  const { positions, nodes, islands, ends } = graph(240, 400)
  assert.equal(ends.filter(([a, b]) => a !== b).length, 400)
  const SW = 320
  const SH = 200
  const radii = sizesOf(nodes, positions, islands, SW, SH)
  const screen = stillOf(positions, islands, radii, SW, SH)
  assert.ok([...screen].filter((_, i) => i % 4 === 3).every((w) => w > 0), 'every star is before the camera')
  const { ctx, counts } = counter()
  paintStill(ctx, { nodes, ends, screen, fit: frameOf(positions, islands, SW, SH).fit, width: SW, height: SH, dpr: 1 })
  assert.ok(counts.stroke <= 2, `strokes: ${counts.stroke}`)
  assert.equal(counts.createRadialGradient, 240, 'a halo a star, once')
  assert.equal(counts.arc, 480, 'a halo and a disc a star; no ring, no outline')
  assert.equal(counts.setTransform, 1)
  assert.equal(counts.fillRect, 1, 'the ground, once')
  assert.ok(counts.stroke >= 1, 'the lines are stroked')
  // A star's radius on the canvas is the engine's rule at this height, finer
  // by FINE, and never under the floor.
  const shrink = Math.min(1, (300 / 240) ** 0.25)
  for (let i = 0; i < 240; i++) assert.ok(screen[i * 4 + 2] >= FLOOR && screen[i * 4 + 2] <= radiusOf(nodes[i]) * STAR * FINE * shrink * 2, `star ${i}`)
})

test('a star behind the camera gets no halo and is not painted, and a line with an end behind it is not stroked', () => {
  const { positions, nodes, ends } = graph(240, 400)
  const SW = 320
  const SH = 200
  const apart = new Uint8Array(240) // the first star is framed out, as an island is
  apart[0] = 1
  const { centre, fit } = frameOf(positions, apart, SW, SH)
  const d = [0, Math.sin(VIEW_ELEVATION), Math.cos(VIEW_ELEVATION)]
  // The first star stands past the camera; forty lines leave it, and the
  // others are between stars before the camera.
  positions.set(centre.map((v, k) => v + d[k] * fit * 2), 0)
  const radii = sizesOf(nodes, positions, apart, SW, SH)
  const screen = stillOf(positions, apart, radii, SW, SH)
  assert.ok(screen[3] < 0, 'the first star is behind the camera')
  const leaving = Array.from({ length: 40 }, (_, k) => [0, k + 1])
  const staying = ends.filter(([a, b]) => a !== 0 && b !== 0 && a !== b)
  assert.equal(leaving.length, 40)
  assert.ok(staying.length > 300)
  const { ctx, counts } = counter()
  paintStill(ctx, { nodes, ends: [...leaving, ...staying], screen, fit, width: SW, height: SH })
  assert.equal(counts.createRadialGradient, 239, 'no halo for the star behind the camera')
  assert.equal(counts.arc, 478, 'and it is not painted')
  assert.equal(counts.moveTo, staying.length, 'a line before the camera alone is drawn')
  // Only the lines that leave the star behind the camera: nothing is stroked.
  const only = counter()
  paintStill(only.ctx, { nodes, ends: leaving, screen, fit, width: SW, height: SH })
  assert.equal(only.counts.stroke, undefined, 'no band has a line')
  assert.equal(only.counts.moveTo, undefined)
  assert.equal(only.counts.createRadialGradient, 239)
  // A graph with every star behind the camera: the ground alone, and no gradient.
  const gone = counter()
  paintStill(gone.ctx, { nodes, ends: [], screen: new Float32Array(240 * 4).fill(-1), fit, width: SW, height: SH })
  assert.equal(gone.counts.createRadialGradient, undefined)
  assert.equal(gone.counts.fillRect, 1)
})

test('a line is the poster\'s ink, a pixel wide near the centre and fainter beyond it', () => {
  const { positions, nodes, islands, ends } = graph(60, 0)
  const SW = 320
  const SH = 200
  const { centre, fit } = frameOf(positions, islands, SW, SH)
  const d = [0, Math.sin(VIEW_ELEVATION), Math.cos(VIEW_ELEVATION)]
  // Four stars: two nearer the camera than the centre, two farther.
  // A star on the camera's side of the centre is near (its depth is under the
  // fit); one on the far side is beyond it.
  const at = (along, side) => [centre[0] + d[0] * fit * along + side, centre[1] + d[1] * fit * along, centre[2] + d[2] * fit * along]
  const four = new Float32Array([...at(0.5, -3), ...at(0.5, 3), ...at(-0.6, -3), ...at(-0.6, 3)])
  const fourNodes = nodes.slice(0, 4)
  const fourFit = frameOf(four, null, SW, SH).fit
  const radii = sizesOf(fourNodes, four, null, SW, SH)
  const screen = stillOf(four, null, radii, SW, SH)
  assert.ok(screen[3] < fourFit && screen[7] < fourFit && screen[11] > fourFit && screen[15] > fourFit, 'two near, two far')
  const { ctx, counts } = counter()
  const seen = []
  const stroke = ctx.stroke
  ctx.stroke = () => {
    seen.push([ctx.lineWidth, ctx.globalAlpha, ctx.strokeStyle])
    return stroke()
  }
  paintStill(ctx, { nodes: fourNodes, ends: [[0, 1], [2, 3]], screen, fit: fourFit, width: SW, height: SH, dpr: 2 })
  assert.deepEqual(seen, [
    [0.8, LINE_ALPHA_FAR, '#fffaf6'],
    [1, LINE_ALPHA, '#fffaf6'],
  ])
  assert.equal(counts.stroke, 2)
  assert.equal(ctx.globalAlpha, 1, 'the alpha is left at one')
})

// A stub that keeps what a paint asks: every arc's place and radius, every
// gradient's two radii and its stops, every fill's colour.
function keeper() {
  const kept = { arcs: [], gradients: [], fills: [], strokes: 0, grounds: 0, rects: 0, moves: [], lines: [] }
  const ctx = { canvas: {}, fillStyle: '', strokeStyle: '', lineWidth: 0, globalAlpha: 1, lineCap: 'butt' }
  const said = () => (typeof ctx.fillStyle === 'string' ? ctx.fillStyle : ctx.fillStyle.r0 === undefined ? `line to ${ctx.fillStyle.x1}` : `halo to ${ctx.fillStyle.r1}`)
  ctx.setTransform = () => {}
  ctx.fillRect = () => kept.rects++
  ctx.drawImage = () => kept.grounds++
  ctx.beginPath = () => {}
  ctx.moveTo = (x, y) => kept.moves.push([x, y])
  ctx.lineTo = (x, y) => kept.lines.push([x, y])
  ctx.stroke = () => kept.strokes++
  ctx.arc = (x, y, r) => kept.arcs.push({ x, y, r, alpha: ctx.globalAlpha, fill: said(), stroke: ctx.strokeStyle, width: ctx.lineWidth })
  ctx.fill = () => kept.fills.push(said())
  ctx.createRadialGradient = (x0, y0, r0, x1, y1, r1) => {
    const gradient = { x0, y0, r0, r1, stops: [], addColorStop: (at, colour) => gradient.stops.push([at, colour]) }
    kept.gradients.push(gradient)
    return gradient
  }
  ctx.createLinearGradient = (x0, y0, x1, y1) => {
    const gradient = { x0, y0, x1, y1, stops: [], addColorStop: (at, colour) => gradient.stops.push([at, colour]) }
    kept.gradients.push(gradient)
    return gradient
  }
  return { ctx, kept }
}
const alphaOf = (colour) => Number(colour.slice(colour.lastIndexOf('/') + 1, -1))
const radiusOn = (g, i) => Math.max(FLOOR, g.screen[i * 4 + 2])
// A star's halo and its disc, in that order: the two arcs at its place.
const partsOf = (kept, g, i) => kept.arcs.filter((arc) => arc.x === g.screen[i * 4] && arc.y === g.screen[i * 4 + 1])

// Six stars on the spiral, a ring of lines among them, every one before the
// camera: a place for each of the four arrays.
function six() {
  const { positions, nodes } = graph(6, 0)
  const SW = 300
  const SH = 200
  const radii = sizesOf(nodes, positions, null, SW, SH)
  const screen = stillOf(positions, null, radii, SW, SH)
  return { nodes, ends: [[0, 1], [1, 2], [2, 3], [3, 4], [4, 5], [5, 0]], screen, fit: frameOf(positions, null, SW, SH).fit, width: SW, height: SH }
}

test('without a state the paint is the same, to the count, and a ground given is drawn in place of the poster', () => {
  const g = six()
  const plain = keeper()
  paintStill(plain.ctx, g)
  assert.equal(plain.kept.rects, 1)
  assert.equal(plain.kept.grounds, 0)
  assert.equal(plain.kept.gradients.length, 6, 'a halo a star')
  assert.equal(plain.kept.arcs.length, 12, 'a halo and a disc a star')
  assert.equal(plain.kept.moves.length, 6, 'the six lines')
  const empty = keeper()
  paintStill(empty.ctx, { ...g, seen: new Uint8Array(6).fill(1), hollow: new Uint8Array(6), grow: new Float32Array(6).fill(1), glow: new Float32Array(6).fill(1) })
  assert.equal(JSON.stringify(empty.kept), JSON.stringify(plain.kept), 'arrays at their default are no state')
  const on = keeper()
  paintStill(on.ctx, { ...g, ground: {} })
  assert.equal(on.kept.grounds, 1)
  assert.equal(on.kept.rects, 0, 'the poster is not filled over the ground')
  assert.equal(on.kept.arcs.length, 12)
})

test('a star unseen has no star, no halo and no line of it', () => {
  const g = six()
  const seen = new Uint8Array(6).fill(1)
  seen[2] = 0
  const { ctx, kept } = keeper()
  paintStill(ctx, { ...g, seen })
  assert.equal(kept.gradients.length, 5, 'no halo')
  assert.equal(kept.arcs.length, 10, 'and no disc')
  assert.deepEqual(partsOf(kept, g, 2), [])
  assert.equal(kept.moves.length, 4, 'the two lines of star 2 are not stroked: 1–2 and 2–3')
})

test('the frame’s lines stand over seen: a line the Replay’s frame keeps off the stage is not stroked though both its ends are seen, and one it keeps on is stroked though an end is not', () => {
  const g = six()
  const seen = new Uint8Array(6).fill(1)
  const all = new Uint8Array(g.ends.length).fill(1)
  const bare = keeper()
  paintStill(bare.ctx, { ...g, seen })
  const stroked = bare.kept.moves.length // a line before the camera is a moveTo
  assert.equal(stroked, g.ends.length, 'six stars in a ring: six lines')
  const { ctx, kept } = keeper()
  paintStill(ctx, { ...g, seen, lines: all })
  assert.equal(kept.moves.length, stroked, 'every line on: the paint as without lines')
  // The line 2–3 is the third; off the stage with both its ends seen.
  const off = all.slice()
  off[2] = 0
  const again = keeper()
  paintStill(again.ctx, { ...g, seen, lines: off })
  assert.equal(again.kept.moves.length, stroked - 1, 'left out')
  const gone = kept.moves.find((m) => !again.kept.moves.some(([x, y]) => x === m[0] && y === m[1]))
  assert.deepEqual(gone, [g.screen[8], g.screen[9]], 'and it is that line: the stroke that began at star 2 toward star 3')
  // Star 1 unseen by the frame, the line it is on kept on by the frame's lines: the lines stand over seen.
  const partial = seen.slice()
  partial[1] = 0
  const third = keeper()
  paintStill(third.ctx, { ...g, seen: partial, lines: all })
  assert.equal(third.kept.moves.length, stroked, 'a line the frame keeps on is stroked though an end is not seen')
  const fourth = keeper()
  paintStill(fourth.ctx, { ...g, seen: partial })
  assert.equal(fourth.kept.moves.length, stroked - 2, 'without lines, seen alone leaves the two lines of star 1 out')
})

test('hollow draws a deleted star as drawStar does: the ground shows through its ring', () => {
  const g = six()
  const hollow = new Uint8Array(6)
  hollow[4] = 1
  const { ctx, kept } = keeper()
  paintStill(ctx, { ...g, hollow })
  const parts = partsOf(kept, g, 4)
  assert.equal(parts.length, 2, 'its halo, and the ring where its disc was')
  near(parts[1].r, Math.max(0.5, radiusOn(g, 4) - 0.6), 'the ring a little inside the radius')
  assert.equal(parts[1].width, 1.25, 'an outline, not a disc')
  assert.match(parts[1].stroke, /^(oklch\(0\.66|hsl\()/, 'in the lightness of what is gone')
  const solid = partsOf(keeper().kept, g, 0)
  assert.deepEqual(solid, [], 'a keeper that painted nothing keeps nothing')
})

test('grow scales a star\'s radius and its halo\'s reach, and glow scales its halo\'s alpha', () => {
  const g = six()
  const grow = new Float32Array(6).fill(1)
  const glow = new Float32Array(6).fill(1)
  grow[1] = 1.5
  glow[3] = 3
  const plain = keeper()
  paintStill(plain.ctx, g)
  const { ctx, kept } = keeper()
  paintStill(ctx, { ...g, grow, glow })
  const [halo1, disc1] = partsOf(kept, g, 1)
  near(halo1.r, radiusOn(g, 1) * REACH * 1.5, 'the halo reaches a half more')
  near(disc1.r, radiusOn(g, 1) * 1.5, 'and the disc is a half larger')
  const halo3 = kept.gradients.find((gradient) => gradient.r1 === radiusOn(g, 3) * REACH)
  const was3 = plain.kept.gradients.find((gradient) => gradient.r1 === radiusOn(g, 3) * REACH)
  near(alphaOf(halo3.stops[0][1]), 3 * alphaOf(was3.stops[0][1]), 'three times the alpha')
  assert.equal(alphaOf(halo3.stops[1][1]), 0, 'and nothing at the reach')
  for (const i of [0, 2, 4, 5]) assert.deepEqual(partsOf(kept, g, i), partsOf(plain.kept, g, i), `star ${i} is as it was`)
  // A star grown to nothing is not painted at all.
  grow[0] = 0
  const { ctx: none, kept: noneKept } = keeper()
  paintStill(none, { ...g, grow })
  assert.equal(noneKept.gradients.length, 5)
  assert.equal(noneKept.arcs.length, 10)
})

// A cover: the base's sky under the stars and three comets over them. The
// lines a comet strokes are kept apart from the graph's: every stroke after
// the stars' own is a comet's.
const cometsOf = (kept) => kept.gradients.filter((gradient) => gradient.x1 !== undefined)

test('with the cover\'s flag a paint draws the base\'s sky under the stars and three comets over them; without it the paint is the same, to the count', () => {
  const g = six()
  const plain = keeper()
  paintStill(plain.ctx, g)
  const { ctx, kept } = keeper()
  paintStill(ctx, { ...g, cover: 'notes' })
  // The sky is skyPaint's: the poster, then the two nebulae of the base.
  const sky = skyOf('notes')
  assert.equal(kept.rects, 3, 'the poster and the two nebulae')
  const nebulae = kept.gradients.filter((gradient) => gradient.r0 === 0)
  assert.equal(nebulae.length, 2, 'a gradient a nebula')
  nebulae.forEach((gradient, j) => {
    near(gradient.x0, sky.nebulae[j].x * g.width)
    near(gradient.y0, sky.nebulae[j].y * g.height)
    assert.deepEqual(gradient.stops.map(([at]) => at), [0, 0.5, 1])
  })
  assert.equal(kept.gradients.length, plain.kept.gradients.length + 5, 'a halo a star, as before, the two nebulae and a line a comet')
  // Three comets: a line fading toward its head, and the head.
  const comets = cometsOf(kept)
  assert.equal(comets.length, 3)
  comets.forEach((line) => assert.deepEqual(line.stops.map(([at, colour]) => [at, Number(colour.slice(colour.lastIndexOf('/') + 1, -1))]), [[0, 0], [1, TAIL_ALPHA]], 'nothing where it left, a tail\'s alpha at the head'))
  assert.equal(kept.strokes, plain.kept.strokes + 3, 'the lines\' bands and the three comets')
  assert.equal(kept.arcs.length, plain.kept.arcs.length + 3, 'the stars\' halos and discs, and the three heads')
  kept.arcs.slice(plain.kept.arcs.length).forEach((head, j) => {
    near(head.r, COVER_HEAD)
    assert.equal(head.fill, comets[j].stops[1][1].replace(/\/ [\d.]+\)$/, '/ 1)'), 'the head in its line\'s colour, whole')
    assert.equal(head.alpha, 1)
  })
  // Each comet is on its way from above to a star of the still, and stops short of it.
  const strokes = coverOf(g.screen, g.nodes.length, g.width, g.height, sky.hue)
  comets.forEach((line, j) => {
    near(line.x0, strokes.from[2 * j])
    near(line.y0, strokes.from[2 * j + 1])
    near(line.x1, strokes.from[2 * j] + (strokes.to[2 * j] - strokes.from[2 * j]) * COVER_WAY)
    near(line.y1, strokes.from[2 * j + 1] + (strokes.to[2 * j + 1] - strokes.from[2 * j + 1]) * COVER_WAY)
  })
  assert.equal(ctx.lineCap, 'butt', 'the cap is left as it was')
  assert.equal(ctx.globalAlpha, 1)
  // The stars are as they were: a cover changes nothing of the field.
  for (let i = 0; i < 6; i++) assert.deepEqual(partsOf(kept, g, i), partsOf(plain.kept, g, i), `star ${i}`)
  // A ground given stands in place of the sky; `true` draws the strokes alone.
  const on = keeper()
  paintStill(on.ctx, { ...g, cover: 'notes', ground: {} })
  assert.equal(on.kept.grounds, 1)
  assert.equal(on.kept.rects, 0)
  assert.equal(on.kept.gradients.length, plain.kept.gradients.length + 3, 'no sky: the halos and a line a comet')
  const bare = keeper()
  paintStill(bare.ctx, { ...g, cover: true })
  assert.equal(bare.kept.rects, 1, 'the poster alone')
  assert.equal(bare.kept.gradients.length, plain.kept.gradients.length + 3, 'no sky: the halos and a line a comet')
  assert.deepEqual(bare.kept.lines.slice(-6), kept.lines.slice(-6), 'the same strokes, another sky')
  // Another base, another sky and other colours: the strokes are the stars\'.
  const other = keeper()
  paintStill(other.ctx, { ...g, cover: 'journal' })
  assert.notDeepEqual(other.kept.gradients.filter((gradient) => gradient.r0 === 0).map((gradient) => [gradient.x0, gradient.y0]), nebulae.map((gradient) => [gradient.x0, gradient.y0]))
  assert.deepEqual(other.kept.lines.slice(-6), kept.lines.slice(-6))
})
