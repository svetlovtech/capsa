// Only a cover (no data over it) gets the bright nucleus. The dust is
// part of the texture, never a hit target. Make it once per sky, outside
// the playback and orbit loops.
import { skyOf, skyPaint } from './sky.js'

// A narrow stage should not turn a cluster into a single bright patch.
// The floor keeps a visible core. Picking has a separate minimum radius.
export function starScale(count, width, height) {
  if (count < 1) return 1
  const room = Math.min(width, height) / (44 * Math.sqrt(count))
  return Math.min(1, (300 / count) ** 0.25, Math.max(0.32, room))
}

// Tileable value noise. The same 64 by 64 samples supply all four scales.
function clouds(random) {
  const grid = Float32Array.from({ length: 4096 }, random)
  const at = (x, y) => grid[((y & 63) << 6) + (x & 63)]
  return (x, y) => {
    const i = Math.floor(x)
    const j = Math.floor(y)
    const u = x - i
    const v = y - j
    const a = at(i, j) * (1 - u) + at(i + 1, j) * u
    const b = at(i, j + 1) * (1 - u) + at(i + 1, j + 1) * u
    return a * (1 - v) + b * v
  }
}

// A tilted logarithmic spiral. Coarse noise bends the arms, finer noise
// breaks them into bright knots and dark lanes. Add light to the existing
// nebulae in display space, keeping the background opaque.
export function galaxyPaint(ctx, slug, poster, cover = false) {
  const { width: w, height: h } = ctx.canvas
  const sky = skyOf(slug)
  skyPaint(ctx, w, h, sky, poster)
  if (!w || !h) return
  const frame = ctx.getImageData(0, 0, w, h)
  const pixels = frame.data
  const [first, second] = sky.nebulae
  let seed = Math.floor(first.x * 4294967296) ^ Math.floor(second.y * 65536)
  const random = () => {
    seed = (Math.imul(1664525, seed) + 1013904223) >>> 0
    return seed / 4294967296
  }
  const noise = clouds(random)
  const tilt = (0.18 + first.y * 0.53) * (second.x > 0.5 ? 1 : -1)
  const cos = Math.cos(tilt)
  const sin = Math.sin(tilt)
  const squash = 0.2 + first.x * 0.55
  const phase = sky.hue * Math.PI / 180
  const arms = second.y > 0.56 ? 3 : 2
  const tint = (offset) => 0.68 + 0.32 * Math.cos(phase + offset)
  const red = tint(0)
  const green = tint(-2.094)
  const blue = tint(2.094)
  const radius = Math.min(w * 0.54, h)
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const dx = (x - w / 2) / radius
      const dy = (y - h / 2) / radius
      const u = cos * dx + sin * dy
      const v = (cos * dy - sin * dx) / squash
      const r = Math.hypot(u, v)
      const cloud = noise(6 * u, 6 * v) * 0.5 + noise(16 * u, 16 * v) * 0.26 +
        noise(48 * u, 48 * v) * 0.16 + noise(128 * u, 128 * v) * 0.08
      const angle = Math.atan2(v, u) + 2.4 * Math.log(r + 0.09) + phase + (cloud - 0.5) * 1.7
      const arm = 0.5 + 0.5 * Math.cos(angle * arms)
      const dust = Math.exp(-3.5 * r * r) * (0.15 + arm ** 3) * cloud ** 2
      const core = Math.exp(-9 * r) + Math.exp(-30 * r) * 1.8
      const point = random()
      const grain = random()
      const star = point < 0.003 + 0.17 * dust ? 22 + 180 * grain ** 4 : 0
      const light = (cover ? 310 : 100) * dust * (0.55 + grain)
      const warm = (cover ? 168 : 16) * core
      const dot = (cover ? 1 : 0.64) * star
      const i = (y * w + x) * 4
      pixels[i] += red * light + warm + dot * 0.87
      pixels[i + 1] += green * light + warm * 0.84 + dot * 0.93
      pixels[i + 2] += blue * light + warm * 0.7 + dot + light * 0.25
    }
  }
  ctx.putImageData(frame, 0, 0)
}
