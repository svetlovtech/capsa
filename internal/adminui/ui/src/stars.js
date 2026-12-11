// What the Map and the Replay draw alike: a concept as a star, a bundle as a
// field of them. A star's size is the square root of its chunks and its hue
// is its type's place around the wheel, so a concept is the same mark on
// both screens; the layout is computed once, here, and is at rest before
// anything is drawn. Nothing here asks anything of the API: a star is the
// node the link graph answers — identifiers and counters, never a text.

export const TAU = Math.PI * 2
const GOLDEN = Math.PI * (3 - Math.sqrt(5))
// A ring marks these trust tiers (the grammar: human-reviewed and verified).
export const RING = new Set(['human-reviewed', 'verified'])

export const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v))

// fit is a text with an ellipsis when it is wider than the box it is drawn in.
export const fit = (ctx, text, max) => {
  if (ctx.measureText(text).width <= max) return text
  let end = text.length
  while (end > 1 && ctx.measureText(`${text.slice(0, end)}…`).width > max) end -= 1
  return `${text.slice(0, end)}…`
}

// hueOf is a type's place around the wheel: its name, hashed — the same on
// every load, and a type keeps its hue wherever it is drawn.
export const hueOf = (type) => {
  let h = 0
  for (const ch of String(type || '')) h = (h * 31 + ch.codePointAt(0)) % 360
  return h
}

// A star's size is the square root of its chunks, clamped.
export const radiusOf = (star) => clamp(3 + 1.6 * Math.sqrt(star.chunks || 0), 3, 12)

// starPaint reads the canvas's tokens: a star's lightness and chroma are
// tokens, so the dark mode is drawn, not inverted. An engine that does not
// know oklch keeps the colour it had: hsl then.
export function starPaint(ctx) {
  const css = getComputedStyle(ctx.canvas)
  const token = (name) => css.getPropertyValue(name).trim()
  const chroma = parseFloat(token('--star-chroma')) || 0.11
  const light = { stable: parseFloat(token('--star-stable-l')) || 0.6, draft: parseFloat(token('--star-draft-l')) || 0.8, gone: parseFloat(token('--star-gone-l')) || 0.66 }
  ctx.fillStyle = '#000000'
  ctx.fillStyle = `oklch(${light.stable} ${chroma} 140)`
  const okl = ctx.fillStyle !== '#000000'
  const colour = (l, c, hue) => (okl ? `oklch(${l} ${c} ${hue})` : `hsl(${hue} 72% ${Math.round(l * 100)}%)`)
  return { colour, light, chroma, accent: token('--color-accent'), surface: token('--color-raised') }
}

// drawStar paints one star at X, Y: its disc in its type's hue — a draft
// lighter, a deprecated one an outline the ground shows through — and the
// ring of its trust tier. hollow is a concept deleted in the Replay's
// window: the outline stays where the star was.
export function drawStar(ctx, n, X, Y, r, paint, hollow = false) {
  const hue = hueOf(n.type)
  const { colour, light, chroma, accent, surface } = paint
  if (hollow || n.status === 'deprecated') {
    ctx.lineWidth = 1.25
    ctx.strokeStyle = colour(light.gone, chroma, hue)
    ctx.fillStyle = surface
    ctx.beginPath()
    ctx.arc(X, Y, Math.max(0.5, r - 0.6), 0, TAU)
    ctx.fill()
    ctx.stroke()
  } else {
    ctx.fillStyle = colour(n.status === 'draft' ? light.draft : light.stable, chroma, hue)
    ctx.beginPath()
    ctx.arc(X, Y, r, 0, TAU)
    ctx.fill()
  }
  if (RING.has(n.trust_tier)) {
    ctx.lineWidth = 1.25
    ctx.strokeStyle = accent
    ctx.beginPath()
    ctx.arc(X, Y, r + 2.5, 0, TAU)
    ctx.stroke()
  }
}

// newLayout seeds n stars on a phyllotaxis spiral — evenly spread, and the
// same on every load: no randomness. pairs is [from, to] by index, a pair a
// line. The layout cools from one step to the next and is at rest when a
// step is too small to see; a large bundle is cooled faster, so the work is
// bounded.
export function newLayout(n, pairs) {
  const x = new Float32Array(n)
  const y = new Float32Array(n)
  for (let i = 0; i < n; i++) {
    const r = 12 * Math.sqrt(i + 0.5)
    x[i] = r * Math.cos(i * GOLDEN)
    y[i] = r * Math.sin(i * GOLDEN)
  }
  const decay = n > 2500 ? 0.9 : n > 1200 ? 0.94 : 0.96
  return { n, pairs, x, y, dx: new Float32Array(n), dy: new Float32Array(n), k: 40, temp: 60, tick: 0, ticks: Math.ceil(Math.log(0.4 / 60) / Math.log(decay)), decay }
}

// tick runs one round of the layout in place and says whether it is at
// rest: every pair of stars near each other repels (the ideal distance k),
// a line is a spring, and a mild pull keeps the map about its centre.
export function tick(L) {
  const { n, pairs, x, y, dx, dy, k } = L
  dx.fill(0)
  dy.fill(0)
  const cut = k * k * 25
  for (let i = 0; i < n; i++) {
    for (let j = i + 1; j < n; j++) {
      const ex = x[i] - x[j]
      const ey = y[i] - y[j]
      let d2 = ex * ex + ey * ey
      if (d2 > cut) continue
      if (d2 < 0.01) d2 = 0.01
      const d = Math.sqrt(d2)
      const f = (k * k) / d
      dx[i] += (ex / d) * f
      dy[i] += (ey / d) * f
      dx[j] -= (ex / d) * f
      dy[j] -= (ey / d) * f
    }
  }
  for (let e = 0; e < pairs.length; e += 2) {
    const a = pairs[e]
    const b = pairs[e + 1]
    const ex = x[b] - x[a]
    const ey = y[b] - y[a]
    const d = Math.sqrt(ex * ex + ey * ey) || 0.1
    const f = (d * d) / k
    dx[a] += (ex / d) * f
    dy[a] += (ey / d) * f
    dx[b] -= (ex / d) * f
    dy[b] -= (ey / d) * f
  }
  for (let i = 0; i < n; i++) {
    dx[i] -= x[i] * 0.02
    dy[i] -= y[i] * 0.02
  }
  for (let i = 0; i < n; i++) {
    const m = Math.sqrt(dx[i] * dx[i] + dy[i] * dy[i]) || 1
    const step = Math.min(m, L.temp)
    x[i] += (dx[i] / m) * step
    y[i] += (dy[i] / m) * step
  }
  L.temp *= L.decay
  L.tick++
  return L.temp < 0.4
}

// fitLayout centres a field in its box: the view that paints it. inset, in
// the page's pixels, keeps the field clear of what the canvas draws above,
// under or beside it.
export function fitLayout(canvas, x, y, inset) {
  if (!canvas) return null
  const dpr = window.devicePixelRatio || 1
  const { top = 0, bottom = 0, left = 0, right = 0 } = inset || {}
  const w = canvas.width / dpr - left - right
  const h = canvas.height / dpr - top - bottom
  let x0 = Infinity
  let y0 = Infinity
  let x1 = -Infinity
  let y1 = -Infinity
  for (let i = 0; i < x.length; i++) {
    x0 = Math.min(x0, x[i])
    y0 = Math.min(y0, y[i])
    x1 = Math.max(x1, x[i])
    y1 = Math.max(y1, y[i])
  }
  const k = Math.min(1.6, (0.9 * Math.min(w / Math.max(x1 - x0, 1), h / Math.max(y1 - y0, 1))))
  return { k, tx: left + w / 2 - ((x0 + x1) / 2) * k, ty: top + h / 2 - ((y0 + y1) / 2) * k }
}

// nearKept is an answer's near edges that join two stars the page draws, as
// they are — {from, to, score}. An edge to a concept the page did not draw —
// a bundle that changed between the link graph's two reads — is left out
// here, of the canvas and of a star's list in the reader alike, so the list
// names stars alone. One that leaves a star and comes back to it is left out
// too.
export function nearKept(edges, nodes) {
  const at = new Set(nodes.map((n) => n.path))
  return (edges || []).filter((e) => at.has(e.from) && at.has(e.to) && e.from !== e.to)
}

// nearEnds is the kept edges as pairs by index, like a layout's. The score is
// not drawn: a star's list in the reader names it.
export function nearEnds(edges, nodes) {
  const at = new Map(nodes.map((n, i) => [n.path, i]))
  return nearKept(edges, nodes).map((e) => [at.get(e.from), at.get(e.to)])
}

// nearScore is a near edge's cosine as the reader prints it: two decimals, a
// figure too small to round away from zero printed as 0.00, never -0.00.
export const nearScore = (score) => (Math.abs(score) < 0.005 ? 0 : score).toFixed(2)

// nearestOf is a star's list under Near: the edges that leave it, the nearest
// first — a tie in path order — and at most the three the pass keeps. An edge
// that comes back, or whose score is not a number, is not one of them.
export function nearestOf(edges, path, most = 3) {
  return (edges || [])
    .filter((e) => e.from === path && e.to !== path && Number.isFinite(e.score))
    .map((e) => ({ path: e.to, score: e.score }))
    .sort((a, b) => b.score - a.score || (a.path < b.path ? -1 : a.path > b.path ? 1 : 0))
    .slice(0, most)
}

// nearSaid is the clause in the map's counts while the near edges are the map's
// lines: what is not made yet, and how many stars wait for the pass. Nothing
// is said once no star waits.
export function nearSaid(count, pending) {
  if (!(pending > 0)) return ''
  if (count === 0) return 'the near edges are not made yet: the pass makes them after the vectors'
  return `${pending} ${pending === 1 ? 'star waits' : 'stars wait'} for the pass — their near edges are not made yet`
}

// starAt is the star under a point of the canvas, by the page's own
// arithmetic; -1 for empty space. A dimmed star (a search that does not
// match it) is not under the pointer. `pad` widens every star's reach.
export function starAt(nodes, pos, view, px, py, match, pad = 0) {
  let best = -1
  let bestD = Infinity
  for (let i = 0; i < nodes.length; i++) {
    if (match && !match[i]) continue
    const dx = pos.x[i] * view.k + view.tx - px
    const dy = pos.y[i] * view.k + view.ty - py
    const d = Math.hypot(dx, dy)
    if (d <= Math.max(radiusOf(nodes[i]), 6) + 2 + pad && d < bestD) {
      best = i
      bestD = d
    }
  }
  return best
}
