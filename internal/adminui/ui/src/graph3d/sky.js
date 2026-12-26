// A base's sky, pure: the hue and the two nebulae its graph is drawn on,
// from the base's name alone, and the paint that puts them on a 2D context.
// The name is hashed — FNV-1a over its code units — and nothing else is
// asked: no clock, no random source, so the same name gives the same sky to
// the bit, on every load and every machine, and no two bases share one
// unless they share a name. A nebula is a soft haze of OKLCH — a radial
// gradient from its colour to nothing, never a sharp shape — and the two
// are dim: what is written over the sky stays readable. The first carries
// the sky's hue, the second stands at another hue, smaller and dimmer.

// The fields' bounds, as parts of the canvas: a nebula's centre of its width
// and its height, its radius of the smaller side. A colour is OKLCH's parts.
export const SKY_BOUNDS = {
  place: [0.14, 0.86],
  radius: [0.38, 0.62],
  radiusSecond: [0.2, 0.34],
  hue: 360, // the sky's hue, in degrees
  hueApart: [90, 270], // how far the second nebula's hue stands from the sky's
  light: [0.42, 0.56],
  chroma: [0.08, 0.14],
  alpha: [0.26, 0.36],
  alphaSecond: [0.14, 0.2],
}
export const SKY_GRADIENTS = 3 // the most a paint makes: the two nebulae, and room for one
export const SKY_SIZE = [768, 384] // the texture the sky is made into for the 3D view, stretched to its stage

// The dome's turn. In the 3D view the sky is a dome, and while frames are
// drawn it turns by a degree a minute: the texture slides along the dome with
// its own mirror beside it, so no seam is ever seen — a turn of the dome is
// the texture and its mirror, two of its widths. The turn is the frames' own:
// only the time between two drawn frames counts, and two far apart count as
// the most below. Under reduced motion the dome never turns.
export const SKY_TURN_MS = 60000 // a degree a minute
export const SKY_TURN_MAX_MS = 100 // the most two drawn frames may be apart for the dome to turn between them
// skyTurn is how far the dome has turned, in degrees, after `ms` between two drawn frames.
export const skyTurn = (degrees, ms, motion = true) => (motion ? degrees + Math.max(0, Math.min(ms, SKY_TURN_MAX_MS)) / SKY_TURN_MS : degrees)
// skyOffset is where that turn puts the texture along the dome: the offset of a mirrored repeat, whole every two widths.
export function skyOffset(degrees) {
  const at = (degrees / 180) % 2
  return at < 0 ? at + 2 : at
}

// fnv is FNV-1a over the code units of a text: a 32-bit word.
const fnv = (text) => {
  let h = 0x811c9dc5
  for (let k = 0; k < text.length; k++) {
    h ^= text.charCodeAt(k)
    h = Math.imul(h, 0x01000193) >>> 0
  }
  return h >>> 0
}
// mix is a word from a word — the hash's halves are not mixed by one pass
// over a short name, and two fields of one sky must not follow each other.
const mix = (h) => {
  h = Math.imul(h ^ (h >>> 16), 0x45d9f3b) >>> 0
  h = Math.imul(h ^ (h >>> 16), 0x45d9f3b) >>> 0
  return (h ^ (h >>> 16)) >>> 0
}
// Each sample is half a hash word, so scale by 2^16.
const part = (word, lo, hi) => lo + ((hi - lo) * word) / 65536

// skyOf answers a base's sky from its name: the hue, in degrees, and the two
// nebulae — each its centre as a part of the canvas's width and height, its
// radius as a part of the canvas's smaller side, and its colour in OKLCH's
// parts with an alpha. An empty name is a sky like any other.
export function skyOf(slug) {
  const h = fnv(String(slug ?? ''))
  const a = mix(h ^ 0x9e3779b9)
  const b = mix(a ^ 0x85ebca6b)
  const c = mix(b ^ 0xc2b2ae35)
  const d = mix(c ^ 0x27d4eb2f) // the second nebula's place; its other fields take halves used across the two
  const B = SKY_BOUNDS
  const hue = h % B.hue
  return {
    hue,
    nebulae: [
      {
        x: part(a >>> 16, ...B.place),
        y: part(a & 0xffff, ...B.place),
        r: part(b & 0xffff, ...B.radius),
        light: part(b >>> 16, ...B.light),
        chroma: part(c & 0xffff, ...B.chroma),
        hue,
        alpha: part(c >>> 16, ...B.alpha),
      },
      {
        x: part(d >>> 16, ...B.place),
        y: part(d & 0xffff, ...B.place),
        r: part(c >>> 16, ...B.radiusSecond),
        light: part(a & 0xffff, ...B.light),
        chroma: part(b & 0xffff, ...B.chroma),
        hue: (hue + Math.floor(part(b >>> 16, ...B.hueApart))) % B.hue,
        alpha: part(a >>> 16, ...B.alphaSecond),
      },
    ],
  }
}

const haze = (n, k = 1) => `oklch(${n.light} ${n.chroma} ${n.hue} / ${(n.alpha * k).toFixed(3)})`

// skyPaint paints a sky on a 2D context: the poster's colour whole, then the
// two nebulae over it — each a radial gradient from its haze at the centre to
// nothing at its radius, which falls by half at the middle of the way. It
// makes nothing else: two gradients and three fills, and nothing in a frame's
// path — the engine paints it once into a texture, the flat Map at a paint.
// light is the lightness both nebulae are drawn at — a page's own, read from
// its tokens: on a light page a faint tint just off the page's colour; at 0
// each nebula keeps its own, the 3D stage's.
export function skyPaint(ctx, width, height, sky, poster, light = 0) {
  if (!(width > 0) || !(height > 0)) return
  ctx.fillStyle = poster
  ctx.fillRect(0, 0, width, height)
  const small = Math.min(width, height)
  for (const n of sky.nebulae) {
    const cx = n.x * width
    const cy = n.y * height
    const r = Math.max(1, n.r * small)
    const g = ctx.createRadialGradient(cx, cy, 0, cx, cy, r)
    const own = light > 0 ? { ...n, light } : n
    g.addColorStop(0, haze(own))
    g.addColorStop(0.5, haze(own, 0.5))
    g.addColorStop(1, haze(own, 0))
    ctx.fillStyle = g
    ctx.fillRect(0, 0, width, height)
  }
}
