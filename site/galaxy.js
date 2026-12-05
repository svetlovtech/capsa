/* An on-demand atlas of the links in the Weekends on foot sample. */
(() => {
  'use strict';

  const host = document.querySelector('[data-knowledge-galaxy]');
  const rows = window.capsaGalaxyNotes;
  if (!host || !rows?.length) return;

  const colors = { Project: '#ffe8b0', Design: '#ffa685', Field: '#8bcdff', Print: '#dcadff' };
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
      <img class="kg-disk" src="galaxy-disk.webp" width="1152" height="1152" alt="" draggable="false" decoding="async">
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
      <div class="kg-connections"><h3>Follow a connection</h3><div class="kg-links"></div></div>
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
  let angle = -0.28, incline = 0.64;
  let camera = { x: 0, y: 0, zoom: 1 };
  let flight = null, drag = null;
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
    $('.kg-group').textContent = selected.group + ' note';
    $('.kg-title').textContent = selected.title;
    $('.kg-text').textContent = selected.body;
    $('.kg-source').href = (originals.has(selected.id) ? 'example/' : 'galaxy/') + selected.id + '.md';
    const buttons = [];
    for (const note of selected.adjacent) {
      if (!visibleSet.has(note)) continue;
      const button = document.createElement('button');
      button.type = 'button';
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
    const previous = selected;
    if (remember) history.push(previous);
    const target = { x: note.x * 0.30, y: note.y * 0.30, zoom: 1.06 };
    if (!animate.checked || document.hidden) {
      camera = target;
      flight = null;
    } else {
      const path = route(previous, note);
      flight = { from: camera, target, path, started: performance.now(), duration: Math.min(1150, 550 + path.length * 95) };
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

  // Rotate the stars and their photographic disk on one plane.
  function projection() {
    const scale = Math.min(width * 0.405, height * 0.55) * camera.zoom;
    const c = Math.cos(angle), s = Math.sin(angle);
    const a = (c + 0.15 * s) * scale, b = (incline * s - 0.19 * c) * scale;
    const d = (incline * c + 0.19 * s) * scale, e = (-s + 0.15 * c) * scale;
    const cx = width * 0.5 - a * camera.x - e * camera.y;
    const cy = height * 0.50 - b * camera.x - d * camera.y;
    return { a, b, e, d, cx, cy };
  }

  const field = Array.from({ length: 94 }, (_, i) => ({
    x: (0.11 + i * 0.754877666) % 1,
    y: (0.43 + i * 0.569840296) % 1,
    size: i % 8 === 0 ? 1.3 : 0.65
  }));
  const lerp = (a, b, t) => a + (b - a) * t;

  function paint(time) {
    frame = 0;
    let path, progress;
    if (flight) {
      progress = Math.max(0, Math.min(1, (time - flight.started) / flight.duration));
      const t = progress * progress * (3 - 2 * progress);
      camera = {
        x: lerp(flight.from.x, flight.target.x, t), y: lerp(flight.from.y, flight.target.y, t),
        zoom: lerp(flight.from.zoom, flight.target.zoom, t) - Math.sin(Math.PI * t) * 0.08
      };
      path = flight.path;
      if (progress >= 1) flight = null;
    }
    const { a, b, e, d, cx, cy } = projection();
    const radius = 1.44;
    const unit = 2 * radius / disk.width;
    disk.style.transform = 'matrix(' + [a * unit, b * unit, e * unit, d * unit,
      cx - (a + e) * radius, cy - (b + d) * radius].join(',') + ')';
    if (ctx) {
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
      ctx.clearRect(0, 0, width, height);
      ctx.fillStyle = '#8595bc67';
      for (const speck of field)
        ctx.fillRect(speck.x * width, speck.y * height, speck.size, speck.size);
      const points = new Map(visibleNotes.map(note => [note, {
        x: cx + note.x * a + note.y * e, y: cy + note.x * b + note.y * d
      }]));
      hitPoints = [];
      for (const [from, to] of edges) {
        const p = points.get(from), q = points.get(to);
        if (!p || !q) continue;
        const highlight = from === selected || to === selected;
        if (!highlight && (from.index >= core.length || to.index >= core.length)) continue;
        if (Math.max(p.x, q.x) < 0 || Math.min(p.x, q.x) > width ||
            Math.max(p.y, q.y) < 0 || Math.min(p.y, q.y) > height) continue;
        ctx.strokeStyle = highlight ? '#ffedce87' : '#c6d9ff27';
        ctx.lineWidth = highlight ? 1.2 : 0.65;
        ctx.beginPath();
        ctx.moveTo(p.x, p.y);
        ctx.lineTo(q.x, q.y);
        ctx.stroke();
      }
      for (const [note, p] of points) {
        if (p.x < -10 || p.x > width + 10 || p.y < -10 || p.y > height + 10) continue;
        hitPoints.push({ note, ...p });
        drawStar(note, p);
      }
      if (flight && path.length > 1) drawFlight(path, points, progress);
      const current = points.get(selected);
      drawSelection(current);
    }
    if (flight) schedule();
  }

  function circle(x, y, radius, color, stroke = false) {
    ctx.beginPath();
    ctx.arc(x, y, radius, 0, 2 * Math.PI);
    if (stroke) {
      ctx.strokeStyle = color;
      ctx.stroke();
    } else {
      ctx.fillStyle = color;
      ctx.fill();
    }
  }

  function drawStar(note, p) {
    const isCore = note.index < core.length;
    const r = isCore ? 3.4 : 2.1;
    circle(p.x, p.y, r + (isCore ? 6 : 3), note.color + '27');
    circle(p.x, p.y, r + 2, '#101426b8');
    ctx.lineWidth = 0.9;
    circle(p.x, p.y, r + 2, note.color + (isCore ? 'aa' : '70'), true);
    circle(p.x, p.y, r, note.color);
    if (isCore) {
      ctx.fillStyle = note.color + 'a6';
      ctx.fillRect(p.x - 0.5, p.y - 7, 1, 14);
      ctx.fillRect(p.x - 7, p.y - 0.5, 14, 1);
      circle(p.x, p.y, 1.6, '#fff7e2');
    }
  }

  function drawFlight(path, points, progress) {
    const position = Math.min(progress * (path.length - 1), path.length - 1 - 0.00001);
    const leg = Math.floor(position);
    const p = points.get(path[leg]), q = points.get(path[leg + 1]);
    const x = lerp(p.x, q.x, position - leg), y = lerp(p.y, q.y, position - leg);
    ctx.strokeStyle = '#fff2c3';
    ctx.lineWidth = 1.7;
    ctx.beginPath();
    ctx.moveTo(p.x, p.y);
    ctx.lineTo(x, y);
    ctx.stroke();
    circle(x, y, 6.5, '#ffe9b23c');
    circle(x, y, 2.5, '#fff4d5');
  }

  function drawSelection(p) {
    ctx.lineWidth = 1.4;
    circle(p.x, p.y, 11, '#fff2d6', true);
    ctx.font = '600 13px system-ui, sans-serif';
    const labelWidth = ctx.measureText(selected.title).width + 16;
    const x = Math.min(Math.max(6, p.x + 16), width - labelWidth - 6);
    const y = Math.min(Math.max(16, p.y - 10), height - 16);
    ctx.fillStyle = '#0a0e1be6';
    ctx.fillRect(x, y - 13, labelWidth, 23);
    ctx.fillStyle = '#fff1d6';
    ctx.fillText(selected.title, x + 8, y + 3);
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
  new ResizeObserver(resize).observe(sky);
  resize();
})();
