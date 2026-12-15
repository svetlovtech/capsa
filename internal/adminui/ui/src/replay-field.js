// The Replay's field, pure: what a frame's stars show over the still —
// which are seen and hollow, how far each has grown and how warm its halo
// glows —, the angle the field turns by while the page stands, where a
// comet's tail begins, how far a search's pulse has reached, and which star
// is under a point of the canvas. Nothing here draws or asks anything: the
// screen keeps the arrays and writes into them; a frame makes nothing.
import { TAU, clamp } from './stars.js'
import { VIEW_ELEVATION } from './graph3d/view.js'

export const OPEN = -1 // the frame the screen opens on: before the first event, the counters at zero
export const TURN_MS = 240000 // a turn of the field at rest: four minutes
export const WARM = 3 // the glow of a star at its last write, as a multiple of its halo's alpha
export const COOL = 8 // the events over which it cools to one
// The pace of the Replay's events, shared by the still's field and the
// engine's stage (graph3d/effects.js): a comet's flight, how long a star's
// change is drawn, and how many comets are in flight at once — an event that
// finds none free lands at once.
export const FLIGHT_MS = 440
export const CHANGE_MS = 520
export const COMETS = 96
export const NEVER = -1e12 // a time nothing was ever at

// newEvents is what the Replay's clock keeps while it runs, made once for a
// model of n stars: a comet a slot — whether it is in flight, the event it
// carries, the star it reaches (-1: a search, which reaches the centre), its
// actor's mark on the canvas in pixels, its actor (-1: nobody's) and when it
// left and lands —, the change each star is under (when it began, and its
// kind), when a search's row lit each star (its rank in the row and the
// row's size), when the pulse left the centre, the stars an event reached
// under reduced motion, and what the frame says of each star, as the still
// draws it. The first five are the engine's step's shape (graph3d/effects.js,
// stepEffects): the clock writes them, the engine reads them and never the
// other way. Nothing in it is made while the clock runs.
export function newEvents(n, comets = COMETS) {
  return {
    comets: { live: new Uint8Array(comets), event: new Int32Array(comets), star: new Int32Array(comets), search: new Uint8Array(comets), mark: new Float32Array(comets * 2), actor: new Int16Array(comets), start: new Float64Array(comets), end: new Float64Array(comets) },
    flare: { at: new Float64Array(n).fill(NEVER), kind: new Uint8Array(n) },
    hit: { at: new Float64Array(n).fill(NEVER), rank: new Uint16Array(n), of: new Uint16Array(n) },
    centre: NEVER,
    lit: new Uint8Array(n),
    stars: { seen: new Uint8Array(n), hollow: new Uint8Array(n), grow: new Float32Array(n), glow: new Float32Array(n), warm: new Float32Array(n) },
  }
}

// A star's change after an event lands on it.
export const BIRTH = 1
export const WRITE = 2
export const DELETE = 3
export const FLARE = 0.4 // how far a written star swells, as a part of its radius
export const RING_ALPHA = 0.8 // the ring that leaves a star a change reached
export const TAIL = 0.25 // a comet's tail: a quarter of the way behind its head
export const TAIL_ALPHA = 0.7 // the tail's alpha at the head, fading to nothing
export const PULSE_MS = 500 // how long the pulse at the centre takes to leave
export const PULSE_FROM = 4 // the pulse's radius, from …
export const PULSE_TO = 24 // … to there, in pixels
// A star's reach under the pointer, as the flat Map's: never under this
// radius, and this much more beside it.
const HIT_FLOOR = 6
const HIT_PAD = 2

const ease = (p) => 1 - (1 - p) ** 3

// glowOf is a star's glow by its frame alone, never by the clock: three at
// its last write, cooling by eighths over the eight events after, and one
// before its first write in the window and beyond the eighth. written is the
// frame's count at the star's last write, -1 before it; k the frame's count.
export function glowOf(written, k) {
  if (written < 0) return 1
  const since = Math.max(0, k - written)
  return since >= COOL ? 1 : WARM - (WARM - 1) * (since / COOL)
}

// warmthOf writes a frame's glow into out: a star the frame has written and
// still holds glows by its last write; a hollow ring, a star not yet born and
// one the log has no row for are at one.
export function warmthOf(frame, out) {
  const { visible, hollow, written, k } = frame
  for (let i = 0; i < visible.length; i++) out[i] = visible[i] && !hollow[i] ? glowOf(written[i], k) : 1
  return out
}

// flareOf is the multiplier of a star's radius over its change, p of the way
// through it: a birth grows from nothing, a write swells and returns, a
// delete shrinks to nothing and leaves its hollow ring.
export function flareOf(kind, p) {
  const q = clamp(p, 0, 1)
  if (kind === BIRTH) return ease(q)
  if (kind === WRITE) return 1 + FLARE * Math.sin(Math.PI * q)
  if (kind === DELETE) return 1 - ease(q)
  return 1
}

// ringOf is the ring a change leaves on a star of radius r: it travels from
// the star to five radii and ten pixels beyond it, fading from RING_ALPHA.
export function ringOf(r, p) {
  const q = clamp(p, 0, 1)
  return { r: r + (5 * r + 10) * q, alpha: RING_ALPHA * (1 - q) }
}

// turnOf is the camera's angle after `elapsed` milliseconds of the turn at
// rest: about the vertical through the linked stars' centre, at the rest
// elevation — one turn in TURN_MS. The rest view at 0 and at every whole
// turn.
export function turnOf(elapsed) {
  return [TAU * ((Math.max(0, elapsed) / TURN_MS) % 1), VIEW_ELEVATION]
}

// tailOf is where a comet's tail begins: a quarter of the way behind its
// head, p of the way from (x0, y0) to (x1, y1) — and at the start while the
// head has not gone that far.
export function tailOf(p, x0, y0, x1, y1) {
  const q = Math.max(0, clamp(p, 0, 1) - TAIL)
  return [x0 + (x1 - x0) * q, y0 + (y1 - y0) * q]
}

// pulseOf is how far the pulse at the centre has reached, t milliseconds
// after a search landed there.
export const pulseOf = (t) => PULSE_FROM + (PULSE_TO - PULSE_FROM) * clamp(t / PULSE_MS, 0, 1)

// hitAt is the star under a point of the canvas, by the places the still
// projected — four a star: x, y, the radius and the distance from the
// camera. The nearest within its radius and the pad is answered, -1 for empty
// space. A star behind the camera is nowhere, and one not seen is not under
// the pointer.
export function hitAt(screen, x, y, seen, pad = 0) {
  let best = -1
  let bestD = Infinity
  for (let i = 0; i < screen.length / 4; i++) {
    if (seen && !seen[i]) continue
    const o = i * 4
    if (!(screen[o + 3] > 0)) continue
    const d = Math.hypot(screen[o] - x, screen[o + 1] - y)
    if (d <= Math.max(screen[o + 2], HIT_FLOOR) + HIT_PAD + pad && d < bestD) {
      best = i
      bestD = d
    }
  }
  return best
}
