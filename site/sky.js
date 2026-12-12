// Both the static example and the embedded console draw this sky. Inputs are
// local node indices. No example data, note contents or requests live here.
globalThis.capsaSky = (() => {
  const tau = 2 * Math.PI
  const gold = '#ffab60'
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
    const z = new Float32Array(count)
    const perArm = Math.max(1, Math.ceil((count - 1) / 4))
    const step = Math.max(4, Math.min(48, 340 / Math.sqrt(count)))
    const bins = new Set(['0/0'])
    for (let j = 1; j < count; j++) {
      const arm = Math.floor((j - 1) / perArm)
      const r = Math.sqrt(((j - 1) % perArm + 0.62) / perArm)
      const i = order[j]
      for (let t = 0; t < 30; t++) {
        const radius = r * (1 + Math.cos(j * 5.7 + t * 2.3) * 0.05)
        // The same logarithmic arms as the light field, with a small
        // dispersion perpendicular to the disc for individual stars.
        const twist = 3.35 * Math.log(1 + 4.5 * radius) - 0.55
        const angle = arm * tau / Math.min(4, count - 1) + twist + Math.sin(j * 7.33 + t * 3.7) * (0.19 + t * 0.03)
        x[i] = radius * Math.cos(angle) * 356
        y[i] = radius * Math.sin(angle) * 356
        z[i] = Math.sin(i * 42.25) * (16 + 20 * Math.sin(i * 8.12))
        const cell = Math.round(x[i] / step) + '/' + Math.round(y[i] / step)
        if (bins.has(cell)) continue
        bins.add(cell)
        break
      }
    }
    return { x, y, z, hubs }
  }

  function fit(width, height) {
    return { k: Math.min(width / 809, height / 550), tx: width / 2, ty: height / 2 }
  }

  // Orthographic camera, pitched above the disc and rolled towards
  // the horizon. The background and every hit target share these axes.
  function project(layout, view, azimuth, pitch, out) {
    const { k, tx, ty } = view
    const a = Math.cos(azimuth), b = Math.sin(azimuth)
    const c = Math.cos(-0.31), s = Math.sin(-0.31)
    const flat = Math.sin(pitch), up = Math.cos(pitch)
    const xx = (a * c - b * s * flat) * k
    const xy = (a * s + b * c * flat) * k
    const yx = (-b * c - a * s * flat) * k
    const yy = (-b * s + a * c * flat) * k
    for (let i = 0; i < layout.x.length; i++) {
      const x = layout.x[i], y = layout.y[i], z = layout.z[i]
      out.x[i] = tx + x * xx + y * yx + z * s * up * k
      out.y[i] = ty + x * xy + y * yy - z * c * up * k
      out.depth[i] = ((x * b + y * a) * up + z * flat) / 400
    }
    return [xx, xy, yx, yy, tx, ty]
  }

  // The dust is decorative. Only nodes in the supplied graph are interactive.
  // Cache it at display resolution, separate from the rotating stellar disc.
  function starField(width, height) {
    const surface = document.createElement('canvas')
    const scale = Math.min(2, 2500 / Math.max(1, width, height))
    surface.width = Math.round(width * scale)
    surface.height = Math.round(height * scale)
    const ctx = surface.getContext('2d')
    ctx.scale(scale, scale)
    ctx.fillStyle = '#050712'
    ctx.fillRect(0, 0, width, height)
    let seed = 41
    const random = () => (seed = Math.imul(seed, 16807) >>> 0) / 4294967296
    const n = Math.min(4800, width * height / 175)
    for (let i = 0; i < n; i++) {
      const x = random() * width, y = random() * height
      const bright = random() ** 8
      ctx.globalAlpha = 0.10 + bright * 0.77
      ctx.fillStyle = i % 6 ? '#c3d9ff' : '#ffe6cd'
      const size = 0.4 + random() ** 3 + bright * 0.65
      ctx.fillRect(x, y, size, size)
    }
    return surface
  }

  function shine(ctx, x, y, r, color) {
    const glow = ctx.createRadialGradient(x, y, 0, x, y, r)
    glow.addColorStop(0, color)
    glow.addColorStop(.16, color + '87')
    glow.addColorStop(.44, color + '26')
    glow.addColorStop(1, color + '00')
    ctx.fillStyle = glow
    ctx.fillRect(x - r, y - r, 2 * r, 2 * r)
  }

  function rays(ctx, x, y, size, color) {
    ctx.beginPath()
    ctx.moveTo(x - size * 1.55, y)
    for (const [dx, dy] of [[-.075,-.065],[0,-1],[.075,-.065],[1.55,0],[.075,.065],[0,1],[-.075,.065]]) {
      ctx.lineTo(x + dx * size, y + dy * size)
    }
    ctx.fillStyle = color
    ctx.fill()
  }

  function disc(ctx, image, axes, config, time) {
    const { width, height, view: { k, tx, ty } } = config
    ctx.save()
    ctx.globalCompositeOperation = 'screen'
    if (image.naturalWidth) {
      ctx.save()
      ctx.transform(...axes)
      ctx.globalAlpha = config.active >= 0 ? 0.84 : 0.93
      ctx.drawImage(image, -500, -500, 1000, 1000)
      ctx.restore()
    }
    // The core is round even when seen close to the edge of the disc.
    const energy = 1 + 0.065 * Math.sin(time * 1.4)
    shine(ctx, tx, ty, 98 * k * energy, '#ff883f')
    shine(ctx, tx, ty, 42 * k * energy, '#ffcd76')
    const streak = ctx.createLinearGradient(tx - k * 153, ty, tx + k * 153, ty)
    streak.addColorStop(0, '#ff9f5300')
    streak.addColorStop(0.5, '#fff6e8')
    streak.addColorStop(1, '#ff9f5300')
    ctx.fillStyle = streak
    ctx.fillRect(tx - 153 * k, ty - .6, k * 306, 1.2)
    // Parallax and scintillation of unresolved stars. Positions are in
    // the same rotating coordinates as the notes, at different heights.
    for (let i = 0; i < 350; i++) {
      const r = 40 + i * 1.29
      const x = r * Math.cos(i * 2.4), y = r * Math.sin(i * 2.4)
      const sx = tx + x * axes[0] + y * axes[2]
      const sy = ty + x * axes[1] + y * axes[3] + k * Math.cos(i * 43.13) * 57
      if (sx < 0 || sx > width || sy < 0 || sy > height) continue
      const f = (Math.sin(time * (0.8 + (i % 7) * .13) + i * 1.13) + 1) * .5
      ctx.globalAlpha = 0.18 + f * 0.7
      if (i % 13 === 0) {
        shine(ctx, sx, sy, 3 + f * 7, i % 2 ? '#afa7ff' : '#ffbe96')
        rays(ctx, sx, sy, 2 + f * 3, '#ffffff')
      } else {
        ctx.fillStyle = '#e2e4ff'
        ctx.fillRect(sx, sy, 0.65 + f, 0.65 + f)
      }
    }
    ctx.restore()
  }

  // Keep the highlighted curve and the moving packet on the same path.
  function arc(ctx, x, y, u, v, color, t, near) {
    const dx = u - x, dy = v - y
    const bend = Math.min(.23, 70 / Math.max(1, Math.hypot(dx, dy)))
    const bx = x + dx * .5 + dy * bend
    const by = y + dy * .5 - dx * bend
    ctx.beginPath()
    ctx.moveTo(x, y)
    ctx.quadraticCurveTo(bx, by, u, v)
    ctx.lineWidth = 3.5
    ctx.strokeStyle = '#120f268f'
    ctx.stroke()
    ctx.strokeStyle = color
    ctx.lineWidth = 1.45
    ctx.stroke()
    if (t === null) return
    const point = a => [x + dx * a + 2 * (1 - a) * a * dy * bend, y + dy * a - 2 * (1 - a) * a * dx * bend]
    const [px, py] = point(t)
    ctx.save()
    if (near) ctx.setLineDash([])
    ctx.globalCompositeOperation = 'lighter'
    const [ex, ey] = point(Math.max(0, t - .19))
    const tail = ctx.createLinearGradient(ex, ey, px, py)
    tail.addColorStop(0, color + '00')
    tail.addColorStop(1, '#fffcf2')
    ctx.beginPath()
    ctx.moveTo(ex, ey)
    for (let i = 3; i >= 0; i--) ctx.lineTo(...point(Math.max(0, t - i * .045)))
    ctx.strokeStyle = tail
    ctx.lineWidth = 2
    ctx.stroke()
    shine(ctx, px, py, 9, color)
    rays(ctx, px, py, 5, '#fff6da')
    ctx.restore()
  }

  function labelAt(labels, x, y) {
    return labels.find(box => x >= box.x && x <= box.x + box.w && y >= box.y && y <= box.y + 24)?.i ?? -1
  }

  // Test against the frame that is actually on screen, even during a turn.
  function hit(points, labels, x, y, radius, match, pad) {
    let closest = Infinity, index = -1
    for (let i = 0; i < points.x.length; i++) {
      if (!match[i]) continue
      const d = Math.hypot(points.x[i] - x, points.y[i] - y)
      if (d <= Math.max(10, radius(i) + 3) + pad && d < closest) {
        closest = d
        index = i
      }
    }
    if (closest > 7) {
      const label = labelAt(labels, x, y)
      if (label >= 0 && match[label]) return label
    }
    return index
  }

  function labels(ctx, config, points, priority, accent) {
    const { active, title, radius, width, height, match, layout } = config
    const placed = []
    ctx.textBaseline = 'middle'
    const cap = width < 500 ? 3 : active < 0 ? 6 : 5
    for (const i of new Set([active, ...priority, ...layout.hubs.slice(0, 18)])) {
      if (i < 0 || !match[i]) continue
      if (placed.length >= cap) break
      const main = i === active
      const x0 = points.x[i], y0 = points.y[i]
      if (x0 < 0 || y0 < 0 || x0 > width || y0 > height) continue
      const name = String(title(i))
      const text = name.length > 25 ? name.slice(0, 24) + '…' : name
      ctx.font = (main ? '650 15px' : '540 13px') + ' "Source Sans", Source, sans-serif'
      const w = ctx.measureText(text).width + 16
      const r = radius(i) + (main ? 15 : 8)
      for (const [x,y] of [[x0+r,y0-12],[x0-r-w,y0-12],[x0-w/2,y0-r-24],[x0-w/2,y0+r]]) {
        if (x < 4 || x+w > width-4 || y < 22 || y+24 > height-48) continue
        if (placed.some(p => x < p.x+p.w+6 && x+w+6 > p.x && Math.abs(y-p.y) < 30)) continue
        if (!main && priority.some(j => points.x[j] > x-5 && points.x[j] < x+w+5 && Math.abs(points.y[j]-y-12) < 16)) continue
        placed.push({ x, y, w, i })
        ctx.fillStyle = main ? '#0c0d19f5' : '#080b18d9'
        ctx.beginPath()
        ctx.roundRect(x, y, w, 24, 6)
        ctx.fill()
        if (main) {
          ctx.strokeStyle = accent
          ctx.lineWidth = 1
          ctx.stroke()
        }
        ctx.fillStyle = main ? '#fffaf1' : '#e4eafb'
        ctx.fillText(text, x+8, y+12)
        break
      }
    }
    return placed
  }

  function graph(ctx, config, points, time, since, moving) {
    const { edges, active, emphasis, match, radius, color, near, paint, width, height } = config
    const { x, y, depth } = points
    const count = x.length
    const selected = new Set(emphasis)
    const adjacent = new Set()
    const accent = near ? ice : gold
    ctx.save()
    ctx.beginPath()
    for (const [a,b] of edges) {
      if ((a === active || b === active) && match[a] && match[b]) {
        adjacent.add(a === active ? b : a)
      } else if (match[a] && match[b]) {
        ctx.moveTo(x[a], y[a])
        ctx.lineTo(x[b], y[b])
      }
    }
    if (near) ctx.setLineDash([5, 4])
    ctx.strokeStyle = near ? ice : '#c5ddff'
    ctx.globalAlpha = (active < 0 ? .31 : .12) * Math.min(1, 130 / Math.max(count, 1))
    ctx.lineWidth = count > 400 ? .55 : .85
    ctx.stroke()
    ctx.globalAlpha = 1
    let j = 0
    for (const i of adjacent) {
      const t = (since * .45 + j++ * .037) % 1
      const pulse = moving && j < 60 && t < .73 ? t / .73 : null
      arc(ctx, x[active], y[active], x[i], y[i], accent, pulse, near)
    }
    ctx.setLineDash([])
    function star(i) {
      const u = x[i], v = y[i]
      if (u < -32 || v < -32 || u > width+32 || v > height+32) return
      const main = i === active, lit = adjacent.has(i) || selected.has(i) || main
      const r = radius(i) * (1 + .22 * depth[i]) * (width < 500 ? .85 : 1)
      const hue = color(i)
      ctx.globalAlpha = lit ? 1 : !match[i] ? .13 : active < 0 ? .97 : .66
      if (lit || count < 380) {
        ctx.save()
        ctx.globalCompositeOperation = 'lighter'
        const blink = 1 + .08 * Math.sin(time * 2 + i * 2.17)
        shine(ctx, u, v, (main ? 37 : lit ? 22 : r * 3.4) * blink, lit ? accent : hue)
        if (lit || (count < 130 && i % 5 === 0)) {
          rays(ctx, u, v, (main ? 18 : lit ? 10 : 7) * blink, '#fff6e8da')
        }
        ctx.restore()
      }
      ctx.beginPath()
      ctx.arc(u, v, r+1.2, 0, tau)
      ctx.fillStyle = '#090a19b5'
      ctx.fill()
      if (paint) paint(ctx, i, u, v, r)
      else {
        ctx.fillStyle = main ? '#fff5cf' : hue
        ctx.beginPath()
        ctx.arc(u, v, r, 0, tau)
        ctx.fill()
        ctx.fillStyle = '#ffffffdf'
        ctx.beginPath()
        ctx.arc(u, v, r * .46, 0, tau)
        ctx.fill()
      }
      if (lit) {
        ctx.strokeStyle = main ? '#fff4d3' : accent
        ctx.lineWidth = main ? 1.8 : 1.2
        ctx.beginPath()
        ctx.arc(u, v, r + (main ? 8 : 4), 0, tau)
        ctx.stroke()
      }
      if (main && moving) {
        const t = (since / 2.22) % 1
        ctx.globalAlpha = .84 * (1 - t) ** 2
        ctx.strokeStyle = accent
        ctx.beginPath()
        ctx.arc(u, v, r + 8 + t * 31, 0, tau)
        ctx.stroke()
      }
    }
    for (let i = 0; i < count; i++) if (i !== active) star(i)
    if (active >= 0) star(active)
    ctx.restore()
    return labels(ctx, config, points, [...selected, ...adjacent], accent)
  }

  function create(canvas, url) {
    const ctx = canvas.getContext('2d')
    const image = new Image()
    const reduce = matchMedia('(prefers-reduced-motion: reduce)')
    let visible = false, frame = 0, previous = 0
    let time = reduce.matches ? 1.65 : 0, since = 0, azimuth = .14, pitch = .58
    let field, config, points, boxes = [], dragging = false, hovering = false
    let paused = reduce.matches
    const playing = () => !paused && visible && !document.hidden && !!config
    function render() {
      if (!config || !canvas.width || !canvas.height) return
      const { width, height, view, layout } = config
      const start = Math.min(1, time / 1.65)
      const approach = layout.x.length > 550 ? 0 : (1 - start) ** 3
      const camera = { ...view, k: view.k * (1 - .32 * approach) }
      const axes = project(layout, camera, azimuth - .41 * approach, pitch + .39 * approach, points)
      ctx.save()
      ctx.setTransform(canvas.width / width, 0, 0, canvas.height / height, 0, 0)
      ctx.drawImage(field, 0, 0, width, height)
      disc(ctx, image, axes, config, time)
      boxes = graph(ctx, config, points, time, since, playing())
      ctx.restore()
    }
    function tick(now) {
      if (!playing()) return
      frame = requestAnimationFrame(tick)
      if (now - previous < 1000 / (config.layout.x.length > 550 ? 10 : 30)) return
      const dt = Math.min(.07, (now - previous) / 1000)
      previous = now
      if (!dragging) time += dt
      since += dt
      if (!dragging && !hovering && !config.locked) azimuth += dt * .044
      render()
    }
    function schedule() {
      cancelAnimationFrame(frame)
      if (playing()) frame = requestAnimationFrame(tick)
    }
    function motion(value) {
      paused = !value
      schedule()
      render()
    }
    function pointer(event) {
      hovering = event.type === 'pointerenter' && event.pointerType !== 'touch'
    }
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting
      schedule()
    })
    observer.observe(canvas)
    document.addEventListener('visibilitychange', schedule)
    canvas.addEventListener('pointerenter', pointer)
    canvas.addEventListener('pointerleave', pointer)
    image.onload = render
    image.src = url
    return {
      motion,
      update(next) {
        if (!next.width || !next.height) return
        if (!config || config.width !== next.width || config.height !== next.height) {
          field = starField(next.width, next.height)
        }
        if (!config || config.layout !== next.layout) {
          const buffer = () => new Float32Array(next.layout.x.length)
          points = { x: buffer(), y: buffer(), depth: buffer() }
        }
        if (config?.active !== next.active || config?.near !== next.near) since = 0
        config = next
        schedule()
        render()
      },
      at(x, y, pad = 0) {
        return config ? hit(points, boxes, x, y, config.radius, config.match, pad) : -1
      },
      grab(held) { dragging = held },
      turn(dx, dy) {
        azimuth += dx * .006
        pitch = Math.max(.32, Math.min(1.2, pitch + dy * .005))
        render()
      },
      reset() { time = Math.max(time, 1.65); azimuth = .14; pitch = .58; render() },
      dispose() {
        config = null
        image.onload = null
        cancelAnimationFrame(frame)
        observer.disconnect()
        document.removeEventListener('visibilitychange', schedule)
        canvas.removeEventListener('pointerenter', pointer)
        canvas.removeEventListener('pointerleave', pointer)
      },
    }
  }
  return { layout, create, fit, project, hit, labelAt }
})()
