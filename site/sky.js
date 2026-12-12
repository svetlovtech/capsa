// Both the static example and the embedded console draw this sky. Inputs are
// local node indices. No example data, note contents or requests live here.
globalThis.capsaSky = (() => {
  const tau = 2 * Math.PI
  const gold = '#ff955c'
  const ice = '#81d6ff'

  // Stable layout. Walk adjacent notes together, starting from the busiest
  // hub, and pack successive runs onto spiral arms. Keep each input index,
  // including isolated notes. The angle does not encode a similarity score.
  function layout(count, edges) {
    const adjacent = Array.from({ length: count }, () => [])
    for (const [a, b] of edges) {
      adjacent[a].push(b)
      adjacent[b].push(a)
    }
    const order = []
    const used = new Set()
    const hubs = adjacent.map((_, i) => i).sort((a, b) => adjacent[b].length - adjacent[a].length)
    for (const root of hubs) {
      if (used.has(root)) continue
      const stack = [root]
      while (stack.length) {
        const i = stack.pop()
        if (used.has(i)) continue
        used.add(i)
        order.push(i)
        for (const j of adjacent[i]) if (!used.has(j)) stack.push(j)
      }
    }
    const x = new Float32Array(count), y = new Float32Array(count)
    const perArm = Math.max(1, Math.ceil((count - 1) / 4))
    const step = Math.max(5, Math.min(42, 310 / Math.sqrt(count)))
    const bins = new Set()
    bins.add('0/0')
    for (let j = 1; j < count; j++) {
      const arm = Math.floor((j - 1) / perArm)
      const r = Math.sqrt(((j - 1) % perArm + 0.6) / perArm)
      const base = arm * tau / Math.min(4, count - 1) + r * 4.2
      const i = order[j]
      for (let t = 0; t < 30; t++) {
        const angle = base + Math.sin(j * 7.33 + t * 3.7) * (0.12 + t * 0.032)
        const radius = r * (1 + Math.cos(j * 5.7 + t * 2.3) * 0.06)
        x[i] = radius * Math.cos(angle) * 370
        y[i] = radius * Math.sin(angle) * 229 - x[i] * 0.18
        const cell = Math.round(x[i] / step) + '/' + Math.round(y[i] / step)
        if (bins.has(cell)) continue
        bins.add(cell)
        break
      }
    }
    return { x, y, hubs }
  }

  // One cached, non-interactive layer of fine dust. Only the foreground
  // stars have titles, hit targets or edges. Never paint synthetic links.
  let dust
  function nebula() {
    if (dust) return dust
    dust = document.createElement('canvas')
    dust.width = 1920
    dust.height = 1344
    const ctx = dust.getContext('2d')
    ctx.translate(960, 672)
    ctx.scale(2, 2)
    let seed = 41
    const random = () => (seed = Math.imul(seed, 16807) >>> 0) / 4294967296
    const noise = () => random() + random() + random() - 1.5
    const core = ctx.createRadialGradient(0, 0, 0, 0, 0, 312)
    core.addColorStop(0, '#ffaf714d')
    core.addColorStop(0.28, '#b5668a21')
    core.addColorStop(1, '#080c1700')
    ctx.fillStyle = core
    ctx.fillRect(-400, -320, 800, 640)
    ctx.globalCompositeOperation = 'lighter'
    for (const color of ['#ffc599', '#ff9668', '#89bbff', '#beabff', '#7baaff']) {
      ctx.fillStyle = color
      for (let i = 0; i < 17500; i++) {
        const r = Math.pow(random(), color === '#ffc599' ? 1.55 : 0.72)
        const a = (i % 4) * tau / 4 + r * 4.2 + noise() * (0.052 + (i % 6) * 0.095)
        const x = Math.cos(a) * r * 370 + noise() * 21
        const y = Math.sin(a) * r * 229 - x * 0.18 + noise() * 17
        const size = 0.3 + random() ** 4 * 1.24
        ctx.globalAlpha = (0.09 + random() ** 3 * 0.51) * (1 - r ** 13)
        ctx.fillRect(x, y, size, size)
      }
    }
    return dust
  }

  function fit(width, height) {
    return { k: Math.min(width / 868, height / 586), tx: width / 2, ty: height / 2 }
  }

  // Draw in CSS pixels so pointer tests and labels agree at every zoom.
  function draw(ctx, config) {
    const { width, height, layout, view, edges, active, emphasis, match, title, radius, color, near, paint, pulse } = config
    const { k, tx, ty } = view
    const count = layout.x.length
    const X = i => layout.x[i] * k + tx
    const Y = i => layout.y[i] * k + ty
    const highlighted = new Set(emphasis)
    const focus = new Set(highlighted)
    const accent = near ? ice : gold
    if (active >= 0) focus.add(active)
    ctx.save()
    ctx.fillStyle = '#090c15'
    ctx.fillRect(0, 0, width, height)
    ctx.drawImage(nebula(), tx - 480 * k, ty - 336 * k, 960 * k, 672 * k)
    const lit = []
    ctx.beginPath()
    for (const [a, b] of edges) {
      if (active === a || active === b) {
        lit.push(active === a ? b : a)
        focus.add(a)
        focus.add(b)
      } else if (match[a] && match[b]) {
        ctx.moveTo(X(a), Y(a))
        ctx.lineTo(X(b), Y(b))
      }
    }
    ctx.lineWidth = count > 500 ? 0.55 : 0.9
    ctx.strokeStyle = near ? ice : '#a4c3ff'
    ctx.globalAlpha = (active < 0 ? 0.27 : 0.15) * Math.min(1, 150 / Math.max(count, 1))
    if (near) ctx.setLineDash([4, 3])
    ctx.stroke()
    ctx.globalAlpha = 0.9
    ctx.strokeStyle = accent
    ctx.lineWidth = 1.65
    ctx.beginPath()
    for (const i of lit) {
      ctx.moveTo(X(active), Y(active))
      ctx.lineTo(X(i), Y(i))
    }
    ctx.stroke()
    ctx.setLineDash([])
    if (pulse > 0 && pulse < 1) {
      ctx.fillStyle = '#fff0da'
      for (const i of lit) {
        ctx.beginPath()
        ctx.arc(X(active) + (X(i) - X(active)) * pulse, Y(active) + (Y(i) - Y(active)) * pulse, 2.6, 0, tau)
        ctx.fill()
      }
    }
    ctx.globalAlpha = 1
    for (let i = 0; i < count; i++) {
      const x = X(i), y = Y(i)
      if (x < -24 || y < -24 || x > width + 24 || y > height + 24) continue
      const bright = focus.has(i)
      const r = radius(i)
      ctx.globalAlpha = bright || (match[i] && active < 0) ? 1 : match[i] ? 0.62 : 0.13
      if (bright || count < 300) {
        ctx.shadowColor = bright ? accent : color(i)
        ctx.shadowBlur = bright ? 17 : 9
      }
      if (paint) paint(ctx, i, x, y, r)
      else {
        ctx.fillStyle = i === active ? '#fff7e4' : color(i)
        ctx.beginPath()
        ctx.arc(x, y, r, 0, tau)
        ctx.fill()
      }
      ctx.shadowBlur = 0
      if (bright) {
        ctx.strokeStyle = i === active ? '#fff7e4' : accent
        ctx.lineWidth = i === active ? 2 : 1
        ctx.beginPath()
        ctx.arc(x, y, r + (i === active ? 7 : 5), 0, tau)
        ctx.stroke()
      }
    }
    ctx.globalAlpha = 1
    // Try four anchors per label, dropping lower-priority labels on collision.
    const labels = new Set([active, ...highlighted, ...lit, ...layout.hubs.slice(0, 16)])
    const placed = []
    ctx.font = '600 13px "Source Sans", Source, sans-serif'
    ctx.textBaseline = 'middle'
    for (const i of labels) {
      if (i < 0 || !match[i] && !focus.has(i)) continue
      if (placed.length >= (width < 480 ? 3 : 7)) break
      let text = String(title(i)).slice(0, 48)
      if (text.length > 26) text = text.slice(0, 25) + '…'
      const w = ctx.measureText(text).width + 16
      const r = radius(i) + 11
      for (const [x, y] of [[X(i) + r, Y(i) - 12], [X(i) - w - r, Y(i) - 12], [X(i) - w / 2, Y(i) - 24 - r], [X(i) - w / 2, Y(i) + r]]) {
        if (x < 3 || x + w > width - 3 || y < 3 || y + 24 > height - 3) continue
        if (placed.some(p => x < p.x + p.w + 3 && x + w + 3 > p.x && Math.abs(y - p.y) < 28)) continue
        placed.push({x, y, w, i})
        ctx.fillStyle = '#090c15de'
        ctx.beginPath()
        ctx.roundRect(x, y, w, 24, 5)
        ctx.fill()
        ctx.fillStyle = focus.has(i) ? accent : '#d4def5'
        ctx.fillText(text, x + 8, y + 12.5)
        break
      }
    }
    ctx.restore()
    return placed
  }
  function labelAt(labels, x, y) {
    return labels.find(box => x >= box.x && x <= box.x + box.w && y >= box.y && y <= box.y + 24)?.i ?? -1
  }
  return { layout, draw, fit, labelAt }
})()
