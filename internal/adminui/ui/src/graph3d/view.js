// How the graph is seen, pure: where a star is on the canvas, which one is
// under the pointer, how far the camera stands to fit the graph and what a
// key does. Nothing here draws or asks anything; the engine calls these
// from a frame's path, so none of them makes an object — they write into
// arrays the engine keeps.

export const FOV = 50 // the camera's field, in degrees, top to bottom
export const FIT_MARGIN = 1.12
export const NEAR_FIT = 0.01 // the near plane, as a part of the fitted distance
export const FAR_FIT = 30 // the far plane, as a multiple of it
export const CLOSEST_FIT = 0.08 // the nearest the wheel brings the camera
export const FARTHEST_FIT = 3 // and the farthest it takes it
export const FRAMED = 0.75 // the part of the canvas's smaller dimension the linked stars fill at rest
export const VIEW_ELEVATION = Math.PI / 6 // at rest the camera stands a third of the way up from the plane
export const LONE = 0.1 // a star with no line is framed alone, as a ball of this share of the graph's spread
const FLOOR = 12 // a star's reach on the canvas, in pixels, when it is smaller
const FLOOR_TOUCH = 9 // the same under a finger

// project writes, a star at a time, four numbers into `out` — x and y in the
// canvas's pixels, the star's radius on the canvas and its distance from the
// camera — from the positions the layout gave, the matrix the camera gave
// (column-major, as three keeps it) and `scale`: the canvas's pixels a unit
// of the layout covers at the distance of one. A star behind the camera
// keeps a distance that is not positive, and nothing below reads its place.
export function project(positions, radii, matrix, scale, width, height, out) {
  const n = positions.length / 3
  const e = matrix.elements || matrix
  for (let i = 0; i < n; i++) {
    const x = positions[i * 3]
    const y = positions[i * 3 + 1]
    const z = positions[i * 3 + 2]
    const w = e[3] * x + e[7] * y + e[11] * z + e[15]
    const o = i * 4
    out[o] = ((e[0] * x + e[4] * y + e[8] * z + e[12]) / w + 1) * (width / 2)
    out[o + 1] = (1 - (e[1] * x + e[5] * y + e[9] * z + e[13]) / w) * (height / 2)
    out[o + 2] = (radii[i] * scale) / w
    out[o + 3] = w
  }
  return out
}

// scaleOf is what project asks: the pixels a unit covers at the distance of
// one, from the canvas's height and the camera's field.
export const scaleOf = (height) => height / (2 * Math.tan(((FOV / 2) * Math.PI) / 180))

// extent is the farthest star from the centre — the radius of the ball the
// graph fills.
export function extent(positions) {
  let far = 0
  for (let i = 0; i < positions.length; i += 3) {
    const d = positions[i] * positions[i] + positions[i + 1] * positions[i + 1] + positions[i + 2] * positions[i + 2]
    if (d > far) far = d
  }
  return Math.sqrt(far)
}

// fitDistance is how far the camera stands from the centre for the whole
// graph to be in view with a margin: the ball's radius over the sine of half
// the narrower field — the canvas's height, or its width when it is tall.
export function fitDistance(radius, aspect, fov = FOV, margin = FIT_MARGIN) {
  const half = ((fov / 2) * Math.PI) / 180
  const narrower = Math.min(half, Math.atan(Math.tan(half) * Math.max(aspect, 1e-6)))
  return (Math.max(radius, 1) * margin) / Math.sin(narrower)
}

// ballOf is the ball of the linked stars — their centre and the farthest of
// them from it. The islands are left out: they stand on a shell beyond, and
// the graph is framed without them. With no linked star, every star counts.
export function ballOf(positions, islands = null) {
  let count = 0
  let cx = 0
  let cy = 0
  let cz = 0
  for (let i = 0; i < positions.length / 3; i++) {
    if (islands && islands[i]) continue
    count++
    cx += positions[i * 3]
    cy += positions[i * 3 + 1]
    cz += positions[i * 3 + 2]
  }
  if (!count) return ballOf(positions, null)
  cx /= count
  cy /= count
  cz /= count
  let far = 0
  for (let i = 0; i < positions.length / 3; i++) {
    if (islands && islands[i]) continue
    const d = (positions[i * 3] - cx) ** 2 + (positions[i * 3 + 1] - cy) ** 2 + (positions[i * 3 + 2] - cz) ** 2
    if (d > far) far = d
  }
  return { centre: [cx, cy, cz], radius: Math.sqrt(far) }
}

// ballOfStars is the ball of the stars named — a constellation's: their
// centre and the farthest of them from it — written into `out` (x, y, z and
// the radius), which the caller keeps, never made here.
export function ballOfStars(positions, stars, out) {
  let cx = 0
  let cy = 0
  let cz = 0
  for (let k = 0; k < stars.length; k++) {
    const o = stars[k] * 3
    cx += positions[o]
    cy += positions[o + 1]
    cz += positions[o + 2]
  }
  cx /= stars.length
  cy /= stars.length
  cz /= stars.length
  let far = 0
  for (let k = 0; k < stars.length; k++) {
    const o = stars[k] * 3
    const d = (positions[o] - cx) ** 2 + (positions[o + 1] - cy) ** 2 + (positions[o + 2] - cz) ** 2
    if (d > far) far = d
  }
  out[0] = cx
  out[1] = cy
  out[2] = cz
  out[3] = Math.sqrt(far)
  return out
}

// rimOf is the star of a group farthest from a centre (x, y and z): a
// constellation's outermost star, beside which its name stands. A tie goes
// to the smaller index.
export function rimOf(positions, stars, centre) {
  let far = -1
  let rim = -1
  for (let k = 0; k < stars.length; k++) {
    const o = stars[k] * 3
    const d = (positions[o] - centre[0]) ** 2 + (positions[o + 1] - centre[1]) ** 2 + (positions[o + 2] - centre[2]) ** 2
    if (d > far) {
      far = d
      rim = stars[k]
    }
  }
  return rim
}

// projectBall writes a ball's place on the canvas — x and y of its centre,
// its radius there and the distance of its centre — from its centre and
// radius (ballOfStars' four numbers), as project writes a star's. A centre
// behind the camera keeps a distance that is not positive.
export function projectBall(ball, matrix, scale, width, height, out) {
  const e = matrix.elements || matrix
  const x = ball[0]
  const y = ball[1]
  const z = ball[2]
  const w = e[3] * x + e[7] * y + e[11] * z + e[15]
  out[0] = ((e[0] * x + e[4] * y + e[8] * z + e[12]) / w + 1) * (width / 2)
  out[1] = (1 - (e[1] * x + e[5] * y + e[9] * z + e[13]) / w) * (height / 2)
  out[2] = (ball[3] * scale) / w
  out[3] = w
  return out
}

// framedDistance is how far the camera stands at rest for a ball of `radius`
// to fill FRAMED of the canvas's smaller dimension. A pixel is the same angle
// on both axes, so a tall canvas is asked by the taller side.
export function framedDistance(radius, width, height, fov = FOV, framed = FRAMED) {
  const half = Math.tan(((fov / 2) * Math.PI) / 180)
  return (Math.max(radius, 1) * (height / Math.max(1, Math.min(width, height)))) / (half * framed)
}

// hazeLight is what a haze is drawn at, as its vertex shader says: the light
// it has at the rest view — the depth it stands at from the camera's place
// there — whole beyond half the fitted distance and as the square nearer; and
// nearer than its rest place, the share of it by the square of the depths:
// the quad covers more of the stage, and its light is spread over it, never
// grown. At the rest view the two depths are one and the light is as it was.
export function hazeLight(depth, rest, fit) {
  const atRest = Math.min(1, Math.max(0.35, 1.3 - (0.5 * rest) / fit))
  const atHand = Math.min(1, Math.max(0, rest / (0.5 * fit)))
  const nearer = Math.min(1, Math.max(0, depth / Math.max(rest, 1e-6)))
  return atRest * atHand * atHand * nearer * nearer
}

// limitsOf are the camera's near and far planes, and the nearest and the
// farthest the controls bring it, about the fitted distance.
export const limitsOf = (fit) => ({
  near: fit * NEAR_FIT,
  far: fit * FAR_FIT,
  min: fit * CLOSEST_FIT,
  max: fit * FARTHEST_FIT,
})

// starAt is the star under a point of the canvas, by the projected centres:
// the nearest within its radius there — and never within less than a floor,
// 12 pixels, 9 under a finger. A star behind the camera is nowhere, and one
// that `lit` leaves out — a search or a hover dimmed it — is not under the
// pointer.
export function starAt(screen, x, y, lit, touch = false) {
  const floor = touch ? FLOOR_TOUCH : FLOOR
  let best = -1
  let bestD = Infinity
  for (let i = 0; i < screen.length / 4; i++) {
    if (lit && !lit[i]) continue
    const o = i * 4
    if (!(screen[o + 3] > 0)) continue
    const d = Math.hypot(screen[o] - x, screen[o + 1] - y)
    if (d <= Math.max(screen[o + 2], floor) && d < bestD) {
      best = i
      bestD = d
    }
  }
  return best
}

// How long the camera takes to glide to a star, and how far the wheel and
// the keys may take it.
export const GLIDE_MS = 700

// glideStep is where a glide stands at the share `t` of its span: eased in
// and out — a cubic that leaves its start and reaches its end with no speed,
// the same from either end. 0 is the start and 1 the end; a share out of the
// span is the nearer end.
export function glideStep(t) {
  const x = Math.max(0, Math.min(1, t))
  return x < 0.5 ? 4 * x * x * x : 1 - (-2 * x + 2) ** 3 / 2
}

// moveOf is what a key of the canvas does. An arrow is a drag of `step`
// pixels in its way — a drag orbits, and with Shift it pans — + and = bring
// the camera a quarter nearer, − and _ a fifth farther, Home fits. null is a
// key that is not the canvas's own.
export function moveOf(key, shift, step = 48) {
  const x = key === 'ArrowLeft' ? -step : key === 'ArrowRight' ? step : 0
  const y = key === 'ArrowUp' ? -step : key === 'ArrowDown' ? step : 0
  if (x || y) return shift ? { pan: [x, y] } : { orbit: [x, y] }
  if (key === '+' || key === '=') return { zoom: 1.25 }
  if (key === '-' || key === '_') return { zoom: 0.8 }
  if (key === 'Home') return { fit: true }
  return null
}

export const ASSEMBLY_MS = 1700 // how long the graph is seen assembling itself: a post a frame at sixty a second

// dueThrough says which of the worker's posts a frame applies — a post carries
// its tick and the layout's last —: the one at rest at once when it stands at
// the head, else the last whose tick is due by the clock since the first stood
// waiting, and head - 1 — none — while the one at `head` is not due, the last
// to have arrived as any other: the worker posts while it steps, and the next
// may be still to come. A frame that takes long applies every post that fell
// due in it, and a frame that is quick waits for the clock, so the graph comes
// to rest in about the span on every renderer and at every frame rate: about
// one post a frame at sixty a second, one every two at a hundred and twenty.
export function dueThrough(posts, head, elapsed, span = ASSEMBLY_MS) {
  const last = posts.length - 1
  if (head > last) return last
  if (posts[head].rest) return head
  const due = Math.ceil((posts[head].ticks * Math.max(0, elapsed)) / span)
  if (posts[head].tick > due) return head - 1
  let k = head
  while (k < last && posts[k + 1].tick <= due) k++
  return k
}

export const TURN_SECONDS = 240 // the turn at rest: one turn in four minutes
export const TURN_FRAME = 1000 / 30 // the least time between two of the turn's rendered frames: thirty a second at the most
export const TURN_LABEL_FRAME = 1000 / 10 // the least time between two placements of the written layer while the galaxy turns: ten a second at the most

// turned is the azimuth after `seconds` of the turn from `azimuth`: a quarter
// of the period is a quarter of a turn, and the angle is wrapped into a
// full turn.
export function turned(azimuth, seconds, period = TURN_SECONDS) {
  const full = 2 * Math.PI
  const at = (azimuth + full * (seconds / period)) % full
  return at < 0 ? at + full : at
}

// newTurn keeps whether the galaxy turns at rest of itself — until the first
// input, and never again of itself — and whether «Turn» stands pressed: the
// button starts the turn again, and any input ends it with the button
// unpressed. Whether it turns now is the engine's: at rest, nothing opened
// and the pointer not over the canvas.
export function newTurn() {
  let first = true
  let pressed = false
  return {
    get on() {
      return first || pressed
    },
    get pressed() {
      return pressed
    },
    press() {
      first = false // it turned of itself until now: from here the button alone says whether it turns
      pressed = !pressed
      return pressed
    },
    input() {
      first = false
      pressed = false
      return false
    },
  }
}

// turnable says whether «Turn» can start the turn where the page stands: the
// graph at rest with its layout shown, nothing opened and no search — what
// the engine reads of the page. The pointer is not the page's: over the
// canvas it holds the turn and leaves it off it.
export function turnable({ rest, shown, selected, chosen, match }) {
  return Boolean(rest && shown && selected < 0 && !chosen && !match)
}

// maskIsInput says whether a mask the page hands the scene is an input: the
// first is the page's own — none —, the same again none either, and another
// one an input: a search begun, changed or cleared ends a tour and the turn.
export function maskIsInput(taken, before, after) {
  return Boolean(taken && after !== before)
}

// newCurtain keeps whether what is written over the canvas is hidden: while
// the graph assembles and while the camera is moved by hand. A call says what
// stands after it, so the engine hides or shows the layer on a change alone.
// A drag that begins before the graph is at rest keeps the layer hidden until
// it ends.
export function newCurtain() {
  let rest = false
  let drag = false
  const hidden = () => !rest || drag
  return {
    get hidden() {
      return hidden()
    },
    assemble() {
      rest = false
      return hidden()
    },
    rest() {
      rest = true
      return hidden()
    },
    start() {
      drag = true
      return hidden()
    },
    end() {
      drag = false
      return hidden()
    },
  }
}
