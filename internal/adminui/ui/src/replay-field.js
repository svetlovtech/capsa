// The Replay's field, pure: what a frame's stars show over the still —
// which are seen and hollow, how far each has grown and how warm its halo
// glows —, the angle the field turns by while the page stands, where a
// comet's tail begins, how far a search's pulse has reached, and which star
// is under a point of the canvas. Nothing here draws or asks anything: the
// screen keeps the arrays and writes into them; a frame makes nothing.
import { TAU, clamp } from './stars.js'
import { VIEW_ELEVATION } from './graph3d/view.js'
import { reach } from './graph3d/explore.js'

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
// A read — an agent's ask for one document — is a beam: straight, a thin
// bright stroke, and the star it asked for keeps a soft glow in the actor's
// colour until the walk's next event or GLOW_MS of the clock. A hop along a
// link is a thread, fading over the HOP_FADE events after it. A refined ask —
// a search by the same token after an earlier one in its walk — is a smaller,
// brighter pulse, and the hits it does not share with the earlier search dim.
export const GLOW_MS = 5000 // how long a read's star keeps its glow, at most
export const GLOW_HOLD = 4000 // … and how long of that it holds before it fades
export const HALO_ALPHA = 0.6 // the glow's alpha while it holds
export const THREADS = 8 // the threads a record keeps — more than the four a fade can show at once
export const THREAD_ALPHA = 0.9 // a thread along a link, brighter than the lines
export const HOP_FADE = 4 // the events over which a thread fades
export const REFINED = 0.6 // a refined ask's pulse, as a share of the first's reach …
export const REFINED_INK = 1.25 // … and of its alpha, past nothing
export const BEAM_WIDTH = 1 // a beam's stroke on the still, in pixels: a comet's is one and a half

// newEvents is what the Replay's clock keeps while it runs, made once for a
// model of n stars: a comet a slot — whether it is in flight, the event it
// carries, the star it reaches (-1: a search, which reaches the centre), its
// actor's mark on the canvas in pixels, its actor (-1: nobody's) and when it
// left and lands —, the change each star is under (when it began, and its
// kind), when a search's row lit each star (its rank in the row and the
// row's size), when the pulse left the centre and whether it was a refined
// ask's, when a read's star began its glow in an actor's colour and until
// which event, the threads along the links — the event each was lit at, the
// two stars of its link and the actor —, the event the clock is at (k), whether
// the clock plays, the stars an event reached that a frame at rest holds
// (under reduced motion through a play), and what the frame says of each
// star, as the still draws it. A comet's slot carries a
// beam when `beam` stands in it: a read's, straight. The record is the engine's
// step's shape (graph3d/effects.js, stepEffects): the clock writes it, the
// engine reads it and never the other way. Nothing in it is made while the
// clock runs.
export function newEvents(n, comets = COMETS) {
  return {
    k: OPEN, // the newest event the clock has begun: a glow's end and a thread's fade count from it
    playing: 0, // the clock plays (1) or stands (0): the engine makes its effects' programs in a frame at rest alone (graph3d/engine.js, warmDue)
    comets: { live: new Uint8Array(comets), event: new Int32Array(comets), star: new Int32Array(comets), search: new Uint8Array(comets), beam: new Uint8Array(comets), mark: new Float32Array(comets * 2), actor: new Int16Array(comets), start: new Float64Array(comets), end: new Float64Array(comets) },
    flare: { at: new Float64Array(n).fill(NEVER), kind: new Uint8Array(n) },
    hit: { at: new Float64Array(n).fill(NEVER), rank: new Uint16Array(n), of: new Uint16Array(n), dim: new Uint8Array(n) },
    centre: NEVER,
    refined: 0,
    calm: 0, // under reduced motion: a glow keeps until the walk's next event and never fades by the clock
    halo: { at: new Float64Array(n).fill(NEVER), actor: new Int16Array(n), until: new Int32Array(n).fill(-1) },
    thread: { live: new Uint8Array(THREADS), event: new Int32Array(THREADS), a: new Int32Array(THREADS), b: new Int32Array(THREADS), actor: new Int16Array(THREADS) },
    lit: new Uint8Array(n),
    // The newest event that has landed on each star: a landing a later one
    // has outrun changes no star (landEvent).
    landed: new Int32Array(n).fill(-1),
    stars: { seen: new Uint8Array(n), hollow: new Uint8Array(n), grow: new Float32Array(n), glow: new Float32Array(n), warm: new Float32Array(n) },
  }
}

// lightsHeld says whether the frame holds the lights of the event it stands
// after — the star it reached and the stars its search answered. A frame at
// rest does: a pause, a scrub and the end hold them until a play begins, and
// a play's own lights fade by the clock. Under reduced motion nothing fades
// by the clock, and the hold lasts through a play.
export const lightsHeld = (playing, reduced) => reduced || !playing

// The pace of the Replay's clock: the window plays in about a minute. The
// events a second are the greater of one and the count of the events over
// sixty, rounded — fifty events play at one a second, two thousand at
// thirty-three. A control offers half the pace, the pace and four times it;
// the middle one is the default. The length of the window at a speed is said
// in words, for the line under the control.
export const MINUTE = 60
export const paceOf = (n) => Math.max(1, Math.round(n / MINUTE))
export const speedsOf = (n) => {
  const pace = paceOf(n)
  return [pace / 2, pace, pace * 4]
}
export const lengthOf = (n, speed) => (n > 0 && speed > 0 ? n / speed : 0)
const COUNTS = ['zero', 'one', 'two', 'three', 'four', 'five', 'six', 'seven', 'eight', 'nine', 'ten', 'eleven', 'twelve']
const count = (n) => COUNTS[n] || String(n)

// saidOf is a length in seconds as a line says it: the near minute's share,
// about a minute, then whole minutes and hours in words.
export function saidOf(seconds) {
  if (!(seconds > 0)) return 'nothing to play'
  if (seconds < 22.5) return 'a quarter of a minute'
  if (seconds < 45) return 'half a minute'
  if (seconds < 100) return 'about a minute'
  if (seconds < 45 * MINUTE) return `${count(Math.round(seconds / MINUTE))} minutes`
  const hours = Math.round(seconds / 3600)
  return hours === 1 ? 'about an hour' : `${count(hours)} hours`
}

// nameOf is a speed as the control names it: by its events a second; under
// one, as one event in so many seconds.
export const nameOf = (speed) => (speed < 1 ? `one every ${count(Math.round(1 / speed))} seconds` : `${speed} a second`)

// captionOf is an event in words, for the line over the stage: what happened
// — born, written, deleted, searched, or no answer to a search; asked for a
// document, read along a link, a search again refined; a row of the feed
// that is none of these is named by its kind —, to what (a concept's title,
// or its path; a search's mode in the console's words and how many it
// answered; for a hop, the concept read and the one it is linked to) and by
// whom (an actor's name). The time is the event's own: the page writes it.
// A search says its ask: the first ASK_SAID characters of its query's text,
// an ellipsis where it was cut — the card under the stage carries the whole.
// i is the event's index in the window, born the event each star is born at.
// A search's mode as the Search page names its legs: the log's `fts` is the
// word search, and the hybrid is both legs. A reranker's suffix (`+rerank`)
// says who ordered the answer, not a leg: the words are the base mode's.
const MODES = { fts: 'word', word: 'word', vector: 'vector', hybrid: 'word and vector' }
export const modeOf = (mode) => {
  const asWritten = String(mode || '')
  return MODES[asWritten.split('+')[0]] || asWritten
}

// ASK_SAID is how much of a search's ask the caption says; askSaid is that
// much of a text, an ellipsis where it was cut.
export const ASK_SAID = 40
export const askSaid = (text) => {
  const chars = Array.from(String(text || ''))
  return chars.length > ASK_SAID ? `${chars.slice(0, ASK_SAID).join('')}…` : chars.join('')
}
export function captionOf(model, e, i) {
  const actor = e.actor >= 0 && model.actors ? model.actors[e.actor] : null
  const who = actor ? actor.name : ''
  const named = (star, path) => (star >= 0 && model.nodes && model.nodes[star] && (model.nodes[star].title || model.nodes[star].path)) || path || ''
  if (e.kind === 'write' || e.kind === 'delete') {
    const born = model.born && i === model.born[e.star]
    return { verb: e.kind === 'delete' ? 'Deleted' : born ? 'Born' : 'Written', what: named(e.star, e.path), who }
  }
  if (e.kind === 'read') {
    const what = named(e.star, e.path)
    return e.hop ? { verb: 'Read', what: `${what} — linked to ${named(e.hop.from, '')}`, who } : { verb: 'Asked for', what, who }
  }
  if (e.kind === 'search') {
    const ask = askSaid(e.query)
    const said = { verb: e.refined ? 'Searched again, refined' : e.results ? 'Searched' : 'No answer', what: [modeOf(e.mode), `${e.results} answered`].filter(Boolean).join(' · '), who }
    return ask ? { ...said, ask } : said
  }
  return { verb: e.feed || e.kind, what: e.path || '', who }
}

// endOf is the line at the end of the window, held while the last frame
// stands: how many events were played, and the frame's searches and writes.
export const endOf = (events, counts) => `The end of the window · ${events} events · ${counts.writes} writes · ${counts.searches} searches`

// coreOf is the linked stars of a graph — those a line touches — by their
// index: the ball the rest view frames, and what a camera following the
// Replay's action frames when a search lands at the centre.
export function coreOf(ends, n) {
  const linked = new Uint8Array(n)
  for (const [a, b] of ends || []) {
    if (a < n) linked[a] = 1
    if (b < n) linked[b] = 1
  }
  const out = []
  for (let i = 0; i < n; i++) if (linked[i]) out.push(i)
  return out
}

// followOf is what a camera following the action frames: a write's, a
// delete's or a read's star with its one-hop neighbours over the lines — as a
// star opened is framed —, and a search's the linked stars' ball. An event of
// another kind (an import's row, a task's), a star that is not in the graph
// (has says of it) and a search with no linked stars frame nothing.
export function followOf(e, ends, core, has) {
  if (!e) return null
  if ((e.kind === 'write' || e.kind === 'delete' || e.kind === 'read') && has(e.star)) return reach(ends, e.star)
  if (e.kind === 'search' && core.length) return core
  return null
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
// after a search landed there — a refined ask's is the smaller —, and
// pulseInk how bright it is, from one to nothing, a refined ask's the brighter.
export const pulseOf = (t, refined = false) => (PULSE_FROM + (PULSE_TO - PULSE_FROM) * clamp(t / PULSE_MS, 0, 1)) * (refined ? REFINED : 1)
export const pulseInk = (t, refined = false) => Math.min(1, (1 - clamp(t / PULSE_MS, 0, 1)) * (refined ? REFINED_INK : 1))

// beamOf is a beam at p of its way from (x0, y0) to (x1, y1), straight — no
// arc toward the camera, which is a comet's — and eased as a comet is: its
// head, and behind it the start of its stroke, a quarter of the way back and
// no further than its start. Written into out.
export function beamOf(p, x0, y0, x1, y1, out) {
  const q = clamp(p, 0, 1)
  const back = Math.max(0, q - TAIL)
  out[0] = x0 + (x1 - x0) * q
  out[1] = y0 + (y1 - y0) * q
  out[2] = x0 + (x1 - x0) * back
  out[3] = y0 + (y1 - y0) * back
  return out
}

// beamStar is the star a read's beam is drawn to: the concept's when the
// frame draws it, else -1 — the centre, where a search lands too. A concept
// born later in the window, or gone, is asked for all the same.
export const beamStar = (star, drawn) => (star >= 0 && drawn ? star : -1)

// lineOnStage is whether a line of the graph is on the stage when a frame
// says which stars are drawn: one — both ends drawn; nothing — an end not
// drawn, a star not yet born. Without a frame (seen null or absent) every
// line is on: a graph at rest, a gallery's cover. The engine's wires and the
// still's lines read the same answer, so no stage draws an edge ahead of the
// step that made it.
export const lineOnStage = (seen, a, b) => (seen ? (seen[a] > 0.5 && seen[b] > 0.5 ? 1 : 0) : 1)

// haloAlpha is the glow of a star a read asked for, t milliseconds after the
// beam landed: it holds, fades over its last stretch and is gone by GLOW_MS —
// and nothing once `past`, the walk's next event begun, whatever the clock.
// Under reduced motion (calm) nothing fades: it keeps its alpha until then.
export function haloAlpha(t, past = false, calm = false) {
  if (past || !(t >= 0)) return 0
  if (calm) return HALO_ALPHA
  if (t >= GLOW_MS) return 0
  if (t < GLOW_HOLD) return HALO_ALPHA
  return HALO_ALPHA * (1 - (t - GLOW_HOLD) / (GLOW_MS - GLOW_HOLD))
}

// threadAlpha is a thread's along a link by the events since the hop lit it:
// brightest at the hop, fading to nothing over the HOP_FADE events after.
export const threadAlpha = (since) => (since >= 0 && since < HOP_FADE ? THREAD_ALPHA * (1 - since / HOP_FADE) : 0)

// The cover's strokes: three comets over a still, the Replay's own mark on a
// card of its gallery. Each leaves from above the field — where the actors'
// ring stands on the stage — and is on its way to a star before the camera:
// the stars are taken by their index, a sixth, a half and five sixths of the
// way through them, the next before the camera where that one is not, so the
// same still gives the same strokes. Their colours are the base's sky hue
// turned by a third and by two thirds. Pure: the screen's places are read,
// nothing is drawn. A still with no star before the camera has no stroke: its
// end is left off the canvas.
export const COVER = 3
export const COVER_WAY = 0.8 // how far each comet has gone, as a share of its way
export const COVER_HEAD = 2.4 // its head's radius on a card, in pixels
export const COVER_LINE = 1.5 // its stroke's width on a card, in pixels; its alpha at the head is a comet's tail's
const COVER_LIFT = [0.36, 0.46, 0.4] // each comet's start: this share of the height above its star …
const COVER_SIDE = [-1, 1, -1] // … and this share of a tenth of the width beside it
export function coverOf(screen, n, width, height, hue, out = null) {
  const c = out || { from: new Float32Array(COVER * 2), to: new Float32Array(COVER * 2), hue: new Float32Array(COVER) }
  for (let j = 0; j < COVER; j++) {
    let i = Math.floor((n * (2 * j + 1)) / (2 * COVER))
    for (let tries = 0; tries < n && !(screen[i * 4 + 3] > 0); tries++) i = (i + 1) % n
    if (!(n > 0) || !(screen[i * 4 + 3] > 0)) {
      c.to[2 * j] = -1
      c.to[2 * j + 1] = -1
      c.from[2 * j] = -1
      c.from[2 * j + 1] = -1
      c.hue[j] = hue
      continue
    }
    const x = screen[i * 4]
    const y = screen[i * 4 + 1]
    c.to[2 * j] = x
    c.to[2 * j + 1] = y
    c.from[2 * j] = clamp(x + (COVER_SIDE[j] * width) / 10, 8, width - 8)
    c.from[2 * j + 1] = clamp(y - height * COVER_LIFT[j], 9, height - 9)
    c.hue[j] = (hue + 60 + (120 * j)) % 360
  }
  return c
}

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
