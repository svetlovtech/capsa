// A still of a galaxy: a base's stars as the 3D view frames them at rest,
// painted on a Canvas 2D — no WebGL context a card, printable, both schemes —
// and turned by an angle under the pointer. Pure: nothing here asks anything.
// The camera's matrix is made by hand, column-major as project reads it, so
// `three` stays in the graph's chunk and the entry grows by this code alone.
// The layout is the house's own, in the module worker; a still only projects.
import { TAU, clamp, drawStar, hueOf, radiusOf, starPaint } from '../stars.js'
import { FOV, VIEW_ELEVATION, ballOf, framedDistance, limitsOf, project, scaleOf } from './view.js'
import { skyOf, skyPaint } from './sky.js'
import { COVER, COVER_HEAD, COVER_LINE, COVER_WAY, TAIL_ALPHA, coverOf } from '../replay-field.js'

export const STAR = 1.2 // a star's radius on the canvas, as a multiple of the flat Map's: the engine's own figure
export const FINE = 0.6 // a still is a miniature: its stars are finer than the view's are on a canvas of the same height
export const FLOOR = 1.2 // a star's radius on the canvas, never under it
export const LINE_ALPHA = 0.55 // a line near the centre, of the poster's ink
export const LINE_ALPHA_FAR = 0.35 // the lines beyond the centre, thinner and fainter
export const HALO = 0.22 // a star's halo, at its heart
export const REACH = 2.2 // a halo's radius, as a multiple of its star's
export const REST = [0, VIEW_ELEVATION] // the rest view: straight on the plane, a third of the way up
const DEGREE = Math.PI / 180
export const AZIMUTH = 35 * DEGREE // how far either way the pointer turns the camera
export const HIGH = 60 * DEGREE // how high it lifts it, and how low
export const LOW = 10 * DEGREE
const matrix = new Float64Array(16) // the camera's, written a paint

// angleOf is the camera's angle for a point of a card — its place in the
// canvas's pixels: the azimuth by its x, the elevation by its y, and the
// centre of the card the rest view. Past the edges a clamp holds.
export function angleOf(x, y, width, height) {
  const az = clamp(((x - width / 2) / (width / 2)) * AZIMUTH, -AZIMUTH, AZIMUTH)
  const half = height / 2
  const el = y <= half ? HIGH + (VIEW_ELEVATION - HIGH) * (y / half) : VIEW_ELEVATION + (LOW - VIEW_ELEVATION) * ((y - half) / half)
  return [az, clamp(el, LOW, HIGH)]
}

// dirOf is where the camera stands, as a unit vector from the centre: the
// azimuth about the vertical, the elevation above the plane.
export const dirOf = ([az, el]) => [Math.sin(az) * Math.cos(el), Math.sin(el), Math.cos(az) * Math.cos(el)]

// frame is what the rest view is framed on: the linked stars' ball — the
// islands apart — and how far the camera stands for it to fill the canvas as
// the 3D view fills it.
export function frameOf(positions, islands, width, height) {
  const { centre, radius } = ballOf(positions, islands)
  return { centre, radius, fit: framedDistance(radius, width, height) }
}

// sizesOf gives every star its world radius as the engine's sizeStars does on
// a canvas of the same height — a sixth more than on the flat Map, less in a
// large graph, by the fitted distance — and finer by FINE: a still is a
// miniature, and at the engine's own size its stars touch and its lines are
// lost between them.
export function sizesOf(nodes, positions, islands, width, height, out = new Float32Array(nodes.length)) {
  const shrink = Math.min(1, (300 / nodes.length) ** 0.25)
  const k = (STAR * FINE * shrink * frameOf(positions, islands, width, height).fit) / scaleOf(height)
  for (let i = 0; i < nodes.length; i++) out[i] = radiusOf(nodes[i]) * k
  return out
}

// camera writes the still's matrix: a perspective and a look-at — the camera
// `fit` from the centre along `dir`, looking at it, the y axis up — with the
// near and the far planes of the engine's. Column-major, as project reads it.
function camera(centre, dir, fit, aspect) {
  const [dx, dy, dz] = dir
  const f = [-dx, -dy, -dz] // forward
  const side = Math.hypot(dx, dz)
  const r = [dz / side, 0, -dx / side] // right: forward × up, up the y axis
  const u = [r[1] * f[2] - r[2] * f[1], r[2] * f[0] - r[0] * f[2], r[0] * f[1] - r[1] * f[0]] // up: right × forward
  const c = [centre[0] + dx * fit, centre[1] + dy * fit, centre[2] + dz * fit] // where the camera stands
  const { near, far } = limitsOf(fit)
  const t = Math.tan(((FOV / 2) * Math.PI) / 180)
  const a = -(far + near) / (far - near)
  const b = (-2 * far * near) / (far - near)
  const dot = (p, q) => p[0] * q[0] + p[1] * q[1] + p[2] * q[2]
  const rc = dot(r, c)
  const uc = dot(u, c)
  const fc = dot(f, c)
  const e = matrix
  e[0] = r[0] / (aspect * t)
  e[4] = r[1] / (aspect * t)
  e[8] = r[2] / (aspect * t)
  e[12] = -rc / (aspect * t)
  e[1] = u[0] / t
  e[5] = u[1] / t
  e[9] = u[2] / t
  e[13] = -uc / t
  e[2] = -a * f[0]
  e[6] = -a * f[1]
  e[10] = -a * f[2]
  e[14] = a * fc + b
  e[3] = f[0]
  e[7] = f[1]
  e[11] = f[2]
  e[15] = -fc
  return e
}

// stillOf answers the screen's places of the stars — x and y in the canvas's
// pixels, the radius on the canvas and the distance from the camera, four a
// star, as project writes them — seen from `angle`; the rest view by default.
// A star behind the camera keeps a distance that is not positive, and nothing
// below reads its place. `out` is written into when it is given, so a turn
// makes nothing that grows.
export function stillOf(positions, islands, radii, width, height, angle = REST, out = null) {
  const screen = out || new Float32Array((positions.length / 3) * 4)
  const { centre, fit } = frameOf(positions, islands, width, height)
  camera(centre, dirOf(angle), fit, width / height)
  return project(positions, radii, matrix, scaleOf(height), width, height, screen)
}

const tokenOf = (canvas, name) => getComputedStyle(canvas).getPropertyValue(name).trim()

// paintStill paints the still: the poster as its ground — or the ground the
// caller gives, a canvas of the canvas's own size, drawn as it is, with no
// gradient here; then the lines — the poster's ink, as the stage's are, a
// pixel wide, in two bands by depth, the farther thinner and fainter, a stroke
// a band; then the stars far to near, each with one soft halo and as drawStar
// draws it — the lightness by status, the hue by type, the ring of a
// human-reviewed or verified star. A star behind the camera is nowhere and is
// not painted, and a line with an end behind it is not stroked. The canvas's
// tokens are read once a paint.
//
// A star can carry a state, four arrays of `g`, every one optional and by the
// star's index: `seen` (0 — the star, its halo and every line of it are not
// painted), `hollow` (a deleted star, as drawStar draws it), `grow` (the
// radius's multiplier; the halo's reach follows it) and `glow` (the halo's
// alpha's multiplier). Without them the paint is the same, to the count.
// `lines`, a line of `ends` each, stands over `seen` for the lines where it
// is given: a Replay's frame says which lines are on the stage (1) — the
// same answer as both ends seen, given once by the data layer.
//
// `cover` is a cover's mark, the Replay's own on a card of its gallery: the
// base's name — its sky is painted under the stars where no ground is given,
// and three comets' strokes are drawn over them (replay-field.js, coverOf) —
// or `true`, the strokes alone. Without it nothing of a cover is drawn.
export function paintStill(ctx, g) {
  const { nodes, ends, screen, fit, width, height } = g
  if (!(width > 0) || !(height > 0)) return
  const dpr = g.dpr || 1
  const { seen, hollow, grow, glow, cover, lines } = g
  const paint = starPaint(ctx)
  const ink = tokenOf(ctx.canvas, '--poster-ink')
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.globalAlpha = 1
  if (g.ground) ctx.drawImage(g.ground, 0, 0, width, height)
  else if (cover && cover !== true) skyPaint(ctx, width, height, skyOf(cover), tokenOf(ctx.canvas, '--poster'), parseFloat(tokenOf(ctx.canvas, '--sky-light-l')) || 0)
  else {
    ctx.fillStyle = tokenOf(ctx.canvas, '--poster')
    ctx.fillRect(0, 0, width, height)
  }

  ctx.strokeStyle = ink
  for (const near of [false, true]) {
    let any = false
    ctx.beginPath()
    for (let j = 0; j < ends.length; j++) {
      const [a, b] = ends[j]
      const wa = screen[a * 4 + 3]
      const wb = screen[b * 4 + 3]
      if (!(wa > 0 && wb > 0)) continue
      if (lines ? !lines[j] : (seen && !seen[a]) || (seen && !seen[b])) continue
      if ((wa < fit && wb < fit) !== near) continue
      ctx.moveTo(screen[a * 4], screen[a * 4 + 1])
      ctx.lineTo(screen[b * 4], screen[b * 4 + 1])
      any = true
    }
    if (!any) continue
    ctx.lineWidth = near ? 1 : 0.8
    ctx.globalAlpha = near ? LINE_ALPHA : LINE_ALPHA_FAR
    ctx.stroke()
  }

  const order = []
  for (let i = 0; i < nodes.length; i++) if (screen[i * 4 + 3] > 0 && !(seen && !seen[i])) order.push(i)
  order.sort((p, q) => screen[q * 4 + 3] - screen[p * 4 + 3])
  // A star far from the camera is dimmer: the graph reads as a volume.
  const dimOf = (w) => Math.min(1, 0.55 + (0.45 * fit) / w)
  const haloOf = (light, hue, alpha) => `${paint.colour(light, paint.chroma, hue).slice(0, -1)} / ${alpha})`
  for (const i of order) {
    const o = i * 4
    const r = Math.max(FLOOR, screen[o + 2]) * (grow ? grow[i] : 1)
    const node = nodes[i]
    if (!(r > 0)) continue
    const light = node.status === 'deprecated' ? paint.light.gone : node.status === 'draft' ? paint.light.draft : paint.light.stable
    const reach = r * REACH
    const halo = ctx.createRadialGradient(screen[o], screen[o + 1], r / 2, screen[o], screen[o + 1], reach)
    halo.addColorStop(0, haloOf(light, hueOf(node.type), HALO * dimOf(screen[o + 3]) * (glow ? glow[i] : 1)))
    halo.addColorStop(1, haloOf(light, hueOf(node.type), 0))
    ctx.globalAlpha = 1
    ctx.fillStyle = halo
    ctx.beginPath()
    ctx.arc(screen[o], screen[o + 1], reach, 0, TAU)
    ctx.fill()
  }
  for (const i of order) {
    const o = i * 4
    const r = Math.max(FLOOR, screen[o + 2]) * (grow ? grow[i] : 1)
    if (!(r > 0)) continue
    ctx.globalAlpha = dimOf(screen[o + 3])
    drawStar(ctx, nodes[i], screen[o], screen[o + 1], r, paint, Boolean(hollow && hollow[i]))
  }
  // A cover's comets, over the stars: each a line from where it left fading
  // toward its head, and the head — on its way to its star, which stays seen.
  if (cover && nodes.length) {
    const strokes = coverOf(screen, nodes.length, width, height, skyOf(cover === true ? '' : cover).hue)
    ctx.lineCap = 'round'
    ctx.lineWidth = COVER_LINE
    ctx.globalAlpha = 1
    for (let j = 0; j < COVER; j++) {
      const tx = strokes.to[2 * j]
      const ty = strokes.to[2 * j + 1]
      if (tx < 0) continue
      const fx = strokes.from[2 * j]
      const fy = strokes.from[2 * j + 1]
      const hx = fx + (tx - fx) * COVER_WAY
      const hy = fy + (ty - fy) * COVER_WAY
      const colour = paint.colour(paint.light.stable, paint.chroma, strokes.hue[j]).slice(0, -1)
      const line = ctx.createLinearGradient(fx, fy, hx, hy)
      line.addColorStop(0, `${colour} / 0)`)
      line.addColorStop(1, `${colour} / ${TAIL_ALPHA})`)
      ctx.strokeStyle = line
      ctx.beginPath()
      ctx.moveTo(fx, fy)
      ctx.lineTo(hx, hy)
      ctx.stroke()
      ctx.fillStyle = `${colour} / 1)`
      ctx.beginPath()
      ctx.arc(hx, hy, COVER_HEAD, 0, TAU)
      ctx.fill()
    }
    ctx.lineCap = 'butt'
  }
  ctx.globalAlpha = 1
}
