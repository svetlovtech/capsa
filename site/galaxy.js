/* An on-demand atlas of the links in the Weekends on foot sample. */
(() => {
  'use strict';

  const host = document.querySelector('[data-knowledge-galaxy]');
  const rows = window.capsaGalaxyNotes;
  if (!host || !rows?.length) return;

  const colors = { Project: '#ffe5a9', Design: '#ffa886', Field: '#91d3e8', Print: '#c3adf4' };
  const originals = new Set(['guide-cover', 'print-run', 'proof-deadline']);
  const notes = rows.map(([id, title, group, body, links, x, y], index) =>
    ({ id, title, group, body, links, x, y, index, color: colors[group], adjacent: new Set() }));
  const byId = new Map(notes.map(note => [note.id, note]));
  const core = notes.slice(0, 17);
  const edges = [];
  for (const note of notes) {
    for (const id of note.links) {
      const other = byId.get(id);
      if (!other || note.adjacent.has(other)) continue;
      edges.push([note, other]);
      note.adjacent.add(other);
      other.adjacent.add(note);
    }
  }

  host.innerHTML = `<div class="kg-atlas">
    <div class="kg-sky">
      <img class="kg-disk" src="galaxy-disk.webp" width="1120" height="1120" alt="" draggable="false" decoding="async">
      <canvas class="kg-canvas" tabindex="0" role="img" aria-label="Star map. Drag or use the arrow keys to orbit. Choose a note with the picker below."></canvas>
      <div class="kg-map-head"><span class="kg-sky-name">Weekends on foot</span>
        <button class="kg-density" type="button" aria-pressed="false"></button></div>
      <div class="kg-map-foot"><span>Select a star · Drag to orbit</span>
        <label class="kg-motion"><input type="checkbox"> Animate flights</label></div>
    </div>
    <aside class="kg-reader" aria-label="Selected note">
      <div class="kg-page" aria-live="polite" aria-atomic="true">
        <p class="kg-group"></p><h2 class="kg-title" tabindex="-1"></h2><p class="kg-text"></p>
        <a class="kg-source" target="_blank" rel="noopener">Read the original note <span aria-hidden="true">↗</span><span class="kg-sr"> (opens in a new tab)</span></a>
      </div>
      <div class="kg-connections"><h3>Connected notes</h3><div class="kg-links"></div></div>
    </aside>
    <nav class="kg-nav" aria-label="Explore the notes">
      <button type="button" class="kg-back" aria-label="Back to the previous note"><span aria-hidden="true">←</span> Back</button>
      <label class="kg-picker"><span class="kg-sr">Choose any visible note</span><select id="kg-select"></select></label>
      <button type="button" class="kg-next">Next stop <span aria-hidden="true">→</span></button>
    </nav></div>`;
  const $ = selector => host.querySelector(selector);
  const sky = $('.kg-sky');
  const disk = $('.kg-disk');
  const canvas = $('.kg-canvas');
  const ctx = canvas.getContext('2d');
  const picker = $('#kg-select');
  const density = $('.kg-density');
  const back = $('.kg-back');
  const connections = $('.kg-links');
  const motion = matchMedia('(prefers-reduced-motion: reduce)');
  const animate = $('.kg-motion input');
  animate.checked = !motion.matches;

  let expanded = false;
  let visibleNotes = core;
  let visibleSet = new Set(core);
  let selected = byId.get('guide-cover') || core[0];
  let history = [];
  let width = 0, height = 0, ratio = 1, frame = 0;
  let angle = -0.28, incline = 0.76;
  let camera = { x: 0, y: 0, zoom: 1 };
  let flight = null, drag = null, revealStarted = null;
  let hitPoints = [];

  function refreshOptions() {
    picker.replaceChildren();
    for (const name of Object.keys(colors)) {
      const group = document.createElement('optgroup');
      group.label = name;
      for (const note of visibleNotes.filter(note => note.group === name))
        group.append(new Option(note.title, note.id));
      if (group.children.length) picker.append(group);
    }
    density.hidden = core.length === notes.length;
    density.setAttribute('aria-pressed', String(expanded));
    density.textContent = expanded ? 'Show ' + core.length + ' notes' : 'Show all ' + notes.length + ' notes';
  }

  function refreshReader() {
    picker.value = selected.id;
    back.disabled = !history.length;
    $('.kg-reader').dataset.group = selected.group;
    $('.kg-group').textContent = selected.group + ' note';
    $('.kg-title').textContent = selected.title;
    $('.kg-text').textContent = selected.body;
    $('.kg-source').href = (originals.has(selected.id) ? 'example/' : 'galaxy/') + selected.id + '.md';
    const buttons = [];
    for (const note of selected.adjacent) {
      if (!visibleSet.has(note)) continue;
      const button = document.createElement('button');
      button.type = 'button';
      button.dataset.group = note.group;
      button.textContent = note.title;
      button.addEventListener('click', () => {
        choose(note);
        // The link just followed was replaced. Read the new note from its heading.
        const heading = $('.kg-title');
        heading.focus({ preventScroll: true });
        heading.scrollIntoView({ block: 'nearest', behavior: 'instant' });
      });
      buttons.push(button);
    }
    connections.replaceChildren(...buttons);
  }

  // A picker jump can cross multiple Markdown links. Never draw a fictitious shortcut.
  function route(from, to) {
    const queue = [from];
    const parent = new Map([[from, null]]);
    for (const note of queue) {
      if (note === to) {
        const path = [];
        for (let stop = note; stop; stop = parent.get(stop)) path.unshift(stop);
        return path;
      }
      for (const other of note.adjacent) {
        if (visibleSet.has(other) && !parent.has(other)) {
          parent.set(other, note);
          queue.push(other);
        }
      }
    }
    return [];
  }

  function choose(note, remember = true) {
    if (!visibleSet.has(note) || note === selected) return;
    revealStarted = null;
    const previous = selected;
    if (remember) history.push(previous);
    const target = { x: note.x * 0.39, y: note.y * 0.39, zoom: 1.08 };
    if (!animate.checked || document.hidden) {
      camera = target;
      flight = null;
    } else {
      const path = route(previous, note);
      flight = { from: camera, target, path, started: performance.now(), duration: Math.min(1320, 1000 + path.length * 58) };
    }
    selected = note;
    refreshReader();
    schedule();
  }

  density.addEventListener('click', () => {
    expanded = !expanded;
    visibleNotes = expanded ? notes : core;
    visibleSet = new Set(visibleNotes);
    history = history.filter(note => visibleSet.has(note))
      .filter((note, i, retained) => !i || retained[i - 1] !== note);
    if (!visibleSet.has(selected)) selected = history.pop() || core[0];
    if (history.at(-1) === selected) history.pop();
    flight = null;
    revealStarted = expanded && animate.checked && !document.hidden ? performance.now() : null;
    camera = { x: 0, y: 0, zoom: 1 };
    refreshOptions();
    refreshReader();
    schedule();
  });
  picker.addEventListener('change', () => choose(byId.get(picker.value)));
  $('.kg-next').addEventListener('click', () =>
    choose(visibleNotes[(visibleNotes.indexOf(selected) + 1) % visibleNotes.length]));
  back.addEventListener('click', () => {
    const previous = history.pop();
    if (previous) choose(previous, false);
    if (back.disabled) picker.focus({ preventScroll: true });
  });

  function resize() {
    const w = sky.clientWidth, h = sky.clientHeight;
    if (!w || !h) return;
    const dpr = Math.min(devicePixelRatio || 1, w < 600 ? 1.25 : 1.5, 1900 / Math.max(w, h));
    if (w === width && h === height && ratio === dpr) return;
    width = w;
    height = h;
    ratio = dpr;
    canvas.width = Math.round(w * dpr);
    canvas.height = Math.round(h * dpr);
    schedule();
  }

  function schedule() {
    if (!frame && width && !document.hidden) frame = requestAnimationFrame(paint);
  }

  // The camera projects the spiral disk first, then the constellations above it.
  function projection() {
    const scale = Math.min(width * 0.405, (height - 78) * 0.57) * camera.zoom;
    const c = Math.cos(angle), s = Math.sin(angle);
    const a = (c + 0.15 * s) * scale, b = (incline * s - 0.19 * c) * scale;
    const d = (incline * c + 0.19 * s) * scale, e = (-s + 0.15 * c) * scale;
    const cx = width * 0.5 - a * camera.x - e * camera.y;
    const cy = height * 0.50 - b * camera.x - d * camera.y;
    return { a, b, e, d, cx, cy };
  }

  const field = Array.from({ length: 148 }, (_, i) => ({
    x: (0.11 + i * 0.754877666) % 1,
    y: (0.43 + i * 0.569840296) % 1,
    size: i % 11 === 0 ? 1.5 : 0.75
  }));
  const lerp = (a, b, t) => a + (b - a) * t;
  const clamp = t => Math.max(0, Math.min(1, t));
  const smooth = t => t * t * (3 - 2 * t);

  // A link is the same quadratic in either direction. Cutting it at t
  // gives the travelling light and the settled thread exactly the same arc.
  function thread(p, q, t, color, weight) {
    const bend = p.index < q.index ? 0.10 : -0.10;
    const bx = (p.x + q.x) / 2 - (q.y - p.y) * bend;
    const by = (p.y + q.y) / 2 + (q.x - p.x) * bend;
    const x1 = lerp(p.x, bx, t), y1 = lerp(p.y, by, t);
    const x = lerp(x1, lerp(bx, q.x, t), t);
    const y = lerp(y1, lerp(by, q.y, t), t);
    ctx.beginPath();
    ctx.moveTo(p.x, p.y);
    ctx.quadraticCurveTo(x1, y1, x, y);
    ctx.lineWidth = weight;
    ctx.strokeStyle = color;
    ctx.stroke();
    return { x, y };
  }

  function flare(x, y, radius, color) {
    const light = ctx.createRadialGradient(x, y, 0, x, y, radius);
    light.addColorStop(0, '#fff5dd');
    light.addColorStop(0.11, color);
    light.addColorStop(0.28, color + '88');
    light.addColorStop(0.59, color + '29');
    light.addColorStop(1, color + '00');
    ctx.fillStyle = light;
    ctx.fillRect(x - radius, y - radius, 2 * radius, 2 * radius);
  }

  function star(note, p, strength) {
    const coreStar = note.index < core.length;
    const base = (coreStar ? 6.3 : 4.3) * (0.88 + (note.index % 5) * 0.06);
    const radius = base + strength * (note === selected ? 19 : 7.5);
    flare(p.x, p.y, radius, note.color);
    if (coreStar || strength > 0.1) {
      ctx.fillStyle = note.color + (strength > 0.1 ? 'bf' : '70');
      ctx.beginPath();
      const long = radius * 0.90, short = radius * 0.53;
      ctx.moveTo(p.x - long, p.y);
      ctx.lineTo(p.x - 1, p.y - 1);
      ctx.lineTo(p.x, p.y - short);
      ctx.lineTo(p.x + 1, p.y - 1);
      ctx.lineTo(p.x + long, p.y);
      ctx.lineTo(p.x + 1, p.y + 1);
      ctx.lineTo(p.x, p.y + short);
      ctx.lineTo(p.x - 1, p.y + 1);
      ctx.closePath();
      ctx.fill();
    }
    ctx.beginPath();
    ctx.arc(p.x, p.y, coreStar ? 2.15 : 1.7, 0, 2 * Math.PI);
    ctx.fillStyle = strength > 0.1 ? '#fff5df' : note.color;
    ctx.fill();
  }

  // Give the selected note first choice of position. Name nearby neighbours
  // only where their text fits, keeping the narrow sky readable.
  function label(note, p, placed) {
    const active = note === selected;
    ctx.font = active ? '600 16px "Source Sans", sans-serif' : '500 13px "Source Sans", sans-serif';
    const w = ctx.measureText(note.title).width + 8;
    const h = active ? 22 : 18;
    const dx = active ? 17 : 10;
    const openRight = p.x < width * 0.6;
    for (const [right, above] of [[openRight, true], [!openRight, true], [openRight, false], [!openRight, false]]) {
      const x = right ? p.x + dx : p.x - dx - w;
      const y = above ? p.y - h - 3 : p.y + 3;
      if (x < 4 || y < 57 || x + w > width - 4 || y + h > height - 44) continue;
      if (placed.some(rect => x < rect.x + rect.w && x + w > rect.x && y < rect.y + rect.h && y + h > rect.y)) continue;
      ctx.lineWidth = 3.5;
      ctx.lineJoin = 'round';
      ctx.strokeStyle = '#090c15e8';
      ctx.strokeText(note.title, x + 4, y + h - 5);
      ctx.fillStyle = active ? '#fff0db' : '#e6d8cc';
      ctx.fillText(note.title, x + 4, y + h - 5);
      placed.push({ x, y, w, h });
      return;
    }
  }

  function paint(time) {
    frame = 0;
    const reveal = revealStarted === null ? 1 : clamp((time - revealStarted) / 690);
    if (reveal >= 1) revealStarted = null;
    const progress = flight ? clamp((time - flight.started) / flight.duration) : 1;
    if (flight) {
      const t = smooth(clamp(progress / 0.82));
      camera = {
        x: lerp(flight.from.x, flight.target.x, t),
        y: lerp(flight.from.y, flight.target.y, t),
        zoom: lerp(flight.from.zoom, flight.target.zoom, t) - Math.sin(Math.PI * t) * 0.10
      };
    }
    const { a, b, e, d, cx, cy } = projection();
    const radius = 1.44;
    // Texture coordinates describe the galaxy plane; note lights float
    // just over it, with their depth changing as the visitor tilts it.
    const unit = 2 * radius / disk.width;
    disk.style.transform = 'matrix(' + [a * unit, b * unit, e * unit, d * unit,
      cx - (a + e) * radius, cy - (b + d) * radius].join(',') + ')';
    if (ctx) {
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
      ctx.clearRect(0, 0, width, height);
      ctx.fillStyle = '#b3c5dd78';
      for (const speck of field)
        ctx.fillRect(speck.x * width, speck.y * height, speck.size, speck.size);
      const points = new Map(visibleNotes.map(note => [note, {
        index: note.index,
        light: note.index < core.length || reveal === 1 ? 1 :
          smooth(clamp((reveal * 1.9 - Math.hypot(note.x, note.y) * 0.64) * 1.8)),
        x: cx + note.x * a + note.y * e,
        y: cy + note.x * b + note.y * d - Math.min(width, height) * (1 - incline) * (note.index % 5) * 0.012
      }]));
      const current = points.get(selected);
      const spread = smooth(clamp((progress - 0.46) / 0.54));
      const neighbours = [...selected.adjacent].filter(note => points.has(note));
      for (const [from, to] of edges) {
        if (from === selected || to === selected || from.index >= core.length || to.index >= core.length) continue;
        thread(points.get(from), points.get(to), 1, '#b09fce43', 0.8);
      }
      for (const note of neighbours) {
        const end = points.get(note);
        ctx.globalAlpha = end.light;
        thread(current, end, 1, '#dbc7b139', 0.8);
        if (spread > 0) {
          const head = thread(current, end, spread, '#ffcda895', 1.25);
          if (spread < 1) flare(head.x, head.y, 7, '#ffc897');
        }
      }
      ctx.globalAlpha = 1;
      if (flight && flight.path.length > 1 && progress < 0.57) {
        const steps = flight.path.length - 1;
        const distance = Math.min(steps - 0.00001, progress / 0.57 * steps);
        const leg = Math.floor(distance);
        const p = points.get(flight.path[leg]), q = points.get(flight.path[leg + 1]);
        const head = thread(p, q, distance - leg, '#fff0c6', 1.85);
        flare(head.x, head.y, 13, '#ffd6a2');
      }
      hitPoints = [];
      for (const [note, p] of points) {
        if (p.x < -12 || p.x > width + 12 || p.y < -12 || p.y > height + 12) continue;
        if (p.light > 0.5) hitPoints.push({ note, ...p });
        ctx.globalAlpha = p.light;
        const lit = selected.adjacent.has(note) ? spread : 0;
        star(note, p, note === selected ? 0.6 + 0.4 * spread : lit);
      }
      ctx.globalAlpha = 1;
      if (spread < 1 && spread > 0) {
        ctx.beginPath();
        ctx.arc(current.x, current.y, 5 + 31 * spread, 0, 2 * Math.PI);
        ctx.lineWidth = 1.4;
        ctx.strokeStyle = 'rgba(255,212,168,' + (1 - spread) * 0.70 + ')';
        ctx.stroke();
      }
      const placed = [];
      label(selected, current, placed);
      if (spread > 0.90) {
        for (const n of neighbours.slice(0, width < 490 ? 2 : 3)) {
          if (points.get(n).light > 0.9) label(n, points.get(n), placed);
        }
      }
    }
    if (progress >= 1) flight = null;
    if (flight || revealStarted !== null) schedule();
  }

  canvas.addEventListener('pointerdown', event => {
    if (!event.isPrimary || event.button !== 0) return;
    canvas.setPointerCapture(event.pointerId);
    drag = { id: event.pointerId, x: event.clientX, y: event.clientY, angle, incline, moved: false };
  });
  canvas.addEventListener('pointermove', event => {
    if (!drag || drag.id !== event.pointerId) return;
    const dx = event.clientX - drag.x, dy = event.clientY - drag.y;
    if (!drag.moved && Math.hypot(dx, dy) <= 5) return;
    drag.moved = true;
    flight = null;
    angle = drag.angle + dx * 0.006;
    incline = Math.max(0.35, Math.min(0.88, drag.incline + dy * 0.0025));
    schedule();
  });
  canvas.addEventListener('pointerup', event => {
    if (!drag || drag.id !== event.pointerId) return;
    const moved = drag.moved;
    drag = null;
    if (moved) return;
    const box = canvas.getBoundingClientRect();
    const x = event.clientX - box.left, y = event.clientY - box.top;
    let nearest = null, distance = event.pointerType === 'touch' ? 23 : 16;
    for (const p of hitPoints) {
      const d = Math.hypot(x - p.x, y - p.y);
      if (d < distance) { nearest = p.note; distance = d; }
    }
    if (nearest) choose(nearest);
  });
  canvas.addEventListener('lostpointercapture', () => { drag = null; });
  canvas.addEventListener('keydown', event => {
    const turns = { ArrowLeft: [-0.12, 0], ArrowRight: [0.12, 0], ArrowUp: [0, 0.05], ArrowDown: [0, -0.05] };
    const step = turns[event.key];
    if (!step) return;
    event.preventDefault();
    flight = null;
    angle += step[0];
    incline = Math.max(0.35, Math.min(0.88, incline + step[1]));
    schedule();
  });
  function finishFlight() {
    if (flight) camera = flight.target;
    flight = null;
    revealStarted = null;
  }
  motion.addEventListener('change', () => {
    animate.checked = !motion.matches;
    if (!animate.checked) { finishFlight(); schedule(); }
  });
  animate.addEventListener('change', () => {
    if (!animate.checked) { finishFlight(); schedule(); }
  });
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) {
      cancelAnimationFrame(frame);
      frame = 0;
      finishFlight();
    } else schedule();
  });
  refreshOptions();
  refreshReader();
  document.fonts.ready.then(schedule);
  new ResizeObserver(resize).observe(sky);
  resize();
})();
