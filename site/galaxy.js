/* Constellations in the Weekends on foot sample. The paths and links mirror the Markdown files. */
(() => {
  'use strict';
  const host = document.querySelector('[data-knowledge-galaxy]');
  if (!host) return;
  const rows = [
    [
      'trail-guide',
      'Weekends on foot',
      'Project',
      'A pocket guide for people who want to spend a Saturday outdoors. The team shares its routes, design choices and print plan here.',
      ['guide-cover', 'ridge-walk', 'print-run', 'map-key'],
      0,
      0
    ],
    [
      'guide-cover',
      'Cover design',
      'Design',
      'We chose the green cover with the mountain photograph. Set the title in white above the ridgeline.',
      [],
      -0.7,
      0.16
    ],
    [
      'print-run',
      'First print run',
      'Print',
      'Order 250 copies for the first print run. Keep 20 of them for the people who helped make the guide.',
      [],
      0.38,
      -0.69
    ],
    [
      'proof-deadline',
      'Proof deadline',
      'Print',
      'Send the proof to the printer by Friday at noon. Maya will check the map labels on Thursday.',
      [],
      0.81,
      -0.38
    ],
    [
      'ridge-walk',
      'The ridge walk',
      'Field',
      'The ridge walk is the opening route in our sample guide. The map and photographs should tell the same story as the route notes.',
      ['trailhead', 'ridge-photo', 'map-key', 'field-notebook'],
      0.19,
      0.56
    ],
    [
      'ridge-photo',
      'Mountain photograph',
      'Design',
      'Use the wide mountain photograph from the ridge walk. Its clear sky leaves room for the white cover title.',
      ['guide-cover', 'ridge-walk', 'photo-credit'],
      -0.36,
      0.57
    ],
    [
      'map-key',
      'Map symbols',
      'Design',
      'A hollow circle marks a meeting place. A solid dot marks a viewpoint. Use these shapes on every route map.',
      ['trailhead', 'map-proof'],
      -0.43,
      -0.22
    ],
    [
      'trailhead',
      'Meeting place',
      'Field',
      'The example walk starts beside the old station clock. Put that landmark in the opening sentence so everyone knows where to meet.',
      ['field-notebook', 'meeting-photo'],
      0.68,
      0.56
    ],
    [
      'field-notebook',
      'Field notebook',
      'Field',
      'The field team keeps a short record of each walk. Those notes are the source for landmarks, photo captions and route introductions.',
      ['ridge-walk', 'route-copy', 'meeting-photo'],
      0.46,
      0.92
    ],
    [
      'meeting-photo',
      'Station photograph',
      'Field',
      'The station photo shows the clock and the entrance together. It belongs beside the meeting-place note.',
      ['trailhead', 'photo-credit'],
      0.88,
      0.18
    ],
    [
      'route-copy',
      'Opening paragraph',
      'Field',
      'Start each route with a place a reader can picture. Use the station clock as the example for the ridge walk.',
      ['trailhead', 'reader-trial'],
      0.82,
      0.78
    ],
    [
      'reader-trial',
      'First reader feedback',
      'Field',
      'A first-time reader asked for bigger map symbols. Check the printed map with the revised key before sending the final proof.',
      ['map-key', 'map-proof'],
      0.08,
      0.85
    ],
    [
      'map-proof',
      'Map proof',
      'Print',
      'Maya will compare the printed symbols with the map key. Record the check before the Friday proof goes out.',
      ['proof-deadline', 'map-key', 'paper-stock'],
      0.48,
      -0.24
    ],
    [
      'paper-stock',
      'Paper choice',
      'Print',
      'Use uncoated paper for the sample guide. It takes pencil notes and keeps the field maps readable in daylight.',
      ['print-run', 'printer-brief'],
      -0.05,
      -0.77
    ],
    [
      'printer-brief',
      'Printer brief',
      'Print',
      'Send the printer the final cover, the approved map proof and the quantity for the first run in one package.',
      ['guide-cover', 'map-proof', 'print-run', 'proof-deadline'],
      0.76,
      -0.71
    ],
    [
      'photo-credit',
      'Photo credits',
      'Design',
      "Keep each photographer's credit beside the image it belongs to. The credits page includes the cover and the station photograph.",
      ['ridge-photo', 'meeting-photo', 'contents'],
      -0.81,
      -0.32
    ],
    [
      'contents',
      'Contents page',
      'Design',
      'Open with the ridge walk, then introduce the rest of the guide. Place the photo credits next to the publication details.',
      ['ridge-walk', 'photo-credit', 'printer-brief'],
      -0.55,
      -0.66
    ]
  ];
  const byId = new Map();
  const inks = { Project: '#fff0c8', Design: '#ffa388', Field: '#8dbdff', Print: '#d7a6ff' };
  const examples = new Set(['guide-cover', 'print-run', 'proof-deadline']);
  const notes = rows.map(([id, title, group, body, links, x, y]) => {
    const note = { id, title, group, body, links, x, y, adjacent: new Set(), color: inks[group] };
    byId.set(id, note);
    return note;
  });
  const edges = [];
  for (const note of notes) {
    for (const id of note.links) {
      const other = byId.get(id);
      if (!note.adjacent.has(other)) {
        edges.push([note, other]);
        note.adjacent.add(other);
        other.adjacent.add(note);
      }
    }
  }

  host.innerHTML = `<div class="kg-atlas">
    <div class="kg-sky"><canvas class="kg-canvas" aria-hidden="true"></canvas>
      <div class="kg-map-head"><span>Weekends on foot</span><span class="kg-map-tools">17 linked notes<button type="button" class="kg-expand" aria-label="Expand galaxy" hidden><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path d="M4 10V4h6m4 0h6v6m0 4v6h-6m-4 0H4v-6"/></svg></button></span></div>
      <div class="kg-map-foot"><span>Select a star · Drag to orbit</span><button type="button" class="kg-motion"></button></div>
    </div><div class="kg-reader"><div class="kg-page" aria-live="polite" aria-atomic="true">
      <div class="kg-group"></div><h3 class="kg-title"></h3><p class="kg-text"></p>
      <a class="kg-source">Read the original note<span class="out" aria-hidden="true"></span></a></div>
      <div class="kg-connections"><h4>Follow a connection</h4><div class="kg-links"></div></div>
    </div><div class="kg-nav"><button type="button" class="kg-back" aria-label="Back to the previous note">Back</button>
      <label class="kg-picker"><span>All notes</span><select id="kg-select" aria-label="Choose any note"></select></label>
      <button type="button" class="kg-next">Next stop<span class="arrow-line" aria-hidden="true"></span></button>
    </div></div>`;
  const $ = (selector) => host.querySelector(selector);
  const canvas = $('.kg-canvas');
  const ctx = canvas.getContext('2d');
  const selector = $('#kg-select');
  const atlas = $('.kg-atlas');
  const expand = $('.kg-expand');
  const dialog = document.createElement('dialog');
  if (typeof dialog.showModal === 'function') {
    dialog.className = 'kg-dialog';
    dialog.setAttribute('aria-label', 'Expanded knowledge galaxy');
    host.append(dialog);
    expand.hidden = false;
    expand.setAttribute('aria-haspopup', 'dialog');
    expand.addEventListener('click', () => {
      if (dialog.open) {
        dialog.close();
        return;
      }
      host.style.minHeight = atlas.offsetHeight + 'px';
      dialog.append(atlas);
      dialog.showModal();
      expand.setAttribute('aria-label', 'Close expanded galaxy');
      expand.focus({ preventScroll: true });
    });
    dialog.addEventListener('close', () => {
      host.insertBefore(atlas, dialog);
      host.style.minHeight = '';
      expand.setAttribute('aria-label', 'Expand galaxy');
      expand.focus({ preventScroll: true });
    });
  }
  for (const label of Object.keys(inks)) {
    const group = document.createElement('optgroup');
    group.label = label;
    for (const note of notes.filter((item) => item.group === label))
      group.append(new Option(note.title, note.id));
    selector.append(group);
  }
  const tour = [
    'guide-cover',
    'ridge-photo',
    'ridge-walk',
    'trailhead',
    'field-notebook',
    'route-copy',
    'reader-trial',
    'map-key',
    'map-proof',
    'paper-stock',
    'print-run',
    'printer-brief',
    'proof-deadline',
    'trail-guide',
    'meeting-photo',
    'photo-credit',
    'contents'
  ];
  const media = matchMedia('(prefers-reduced-motion: reduce)');
  let moving = !media.matches;
  const history = [];
  let selected,
    flight,
    hitPoints = [],
    visible = false,
    width = 0,
    height = 0,
    frame = 0;
  let angle = -0.3,
    phase = 0,
    lastTime = 0,
    drag = null;
  let camera = { x: 0, y: 0, zoom: 1 };
  const tau = Math.PI * 2;

  // The light always travels along actual Markdown links, even for a direct jump in the picker.
  function route(from, to) {
    const queue = [[from]];
    const seen = new Set([from]);
    for (const path of queue) {
      const tail = path[path.length - 1];
      if (tail === to) return path;
      for (const next of tail.adjacent) {
        if (seen.has(next)) continue;
        seen.add(next);
        queue.push([...path, next]);
      }
    }
    return [to];
  }
  function targetCamera(note) {
    return { x: note.x * 0.53, y: note.y * 0.52, zoom: note.group === 'Project' ? 0.96 : 1.15 };
  }
  function choose(note, remember = true) {
    if (!note || note === selected) return;
    const previous = selected;
    if (previous && remember) history.push(previous);
    const target = targetCamera(note);
    flight = null;
    if (previous && moving && visible && !document.hidden) {
      flight = { path: route(previous, note), from: { ...camera }, target, started: performance.now() };
    } else camera = target;
    selected = note;
    selector.value = note.id;
    $('.kg-back').disabled = !history.length;
    const nextNote = byId.get(tour[(tour.indexOf(note.id) + 1) % tour.length]);
    $('.kg-next').setAttribute('aria-label', 'Next stop: ' + nextNote.title);
    $('.kg-group').textContent = note.group === 'Project' ? 'Project notebook' : note.group + ' note';
    $('.kg-title').textContent = note.title;
    $('.kg-text').textContent = note.body;
    $('.kg-source').href = (examples.has(note.id) ? 'example/' : 'galaxy/') + note.id + '.md';
    const buttons = Array.from(note.adjacent, (adjacent) => {
      const button = document.createElement('button');
      button.type = 'button';
      button.textContent = adjacent.title;
      button.addEventListener('click', () => {
        choose(adjacent);
        $('.kg-next').focus({ preventScroll: true });
      });
      return button;
    });
    $('.kg-links').replaceChildren(...buttons);
    const page = $('.kg-page');
    page.getAnimations().forEach((a) => a.cancel());
    if (flight)
      page.animate(
        [
          { opacity: 0.52, transform: 'translateX(-8px)' },
          { opacity: 1, transform: 'none' }
        ],
        { duration: 340, easing: 'cubic-bezier(.16,1,.3,1)' }
      );
    requestFrame();
  }
  selector.addEventListener('change', () => choose(byId.get(selector.value)));
  $('.kg-back').addEventListener('click', () => choose(history.pop(), false));
  $('.kg-next').addEventListener('click', () =>
    choose(byId.get(tour[(tour.indexOf(selected.id) + 1) % tour.length]))
  );

  // Bake fine gas and dust into one texture. Rotating the same affine plane as
  // the notes avoids redrawing thousands of particles on every mobile frame.
  const disk = document.createElement('canvas');
  disk.width = disk.height = 1024;
  const sky = disk.getContext('2d');
  const diskRadius = 1.48;
  const unit = disk.width / (2 * diskRadius);
  let seed = 7439;
  function random() {
    seed = (1664525 * seed + 1013904223) >>> 0;
    return seed / 4294967296;
  }
  function cloud(x, y, radius, rgb, alpha) {
    const cx = (x + diskRadius) * unit;
    const cy = (y + diskRadius) * unit;
    const glow = sky.createRadialGradient(cx, cy, 0, cx, cy, radius * unit);
    glow.addColorStop(0, 'rgba(' + rgb + ',' + alpha + ')');
    glow.addColorStop(0.48, 'rgba(' + rgb + ',' + alpha * 0.45 + ')');
    glow.addColorStop(1, 'rgba(' + rgb + ',0)');
    sky.fillStyle = glow;
    sky.fillRect(cx - radius * unit, cy - radius * unit, 2 * radius * unit, 2 * radius * unit);
  }
  if (sky) {
    sky.globalCompositeOperation = 'lighter';
    for (let arm = 0; arm < 3; arm++) {
      for (let i = 0; i < 116; i++) {
        const r = 0.04 + (i / 115) * 1.31;
        const a = (arm * tau) / 3 + 3.9 * Math.sqrt(r) + 0.21 * Math.sin(5 * r + arm);
        const strength = (1 - r / 1.48) * 0.18;
        cloud(
          Math.cos(a) * r,
          Math.sin(a) * r,
          0.035 + 0.1 * r,
          arm === 0 ? '77,108,245' : arm === 1 ? '218,99,167' : '125,92,214',
          strength
        );
      }
    }
    const pigments = ['#829dff', '#aba8ff', '#e4a0d8', '#989bdb', '#ffd7bd'];
    for (let i = 0; i < 12500; i++) {
      const r = Math.pow(random(), 0.78) * 1.4;
      const arm = i % 3;
      const scatter = (random() + random() + random() - 1.5) * (0.2 + 0.38 * r);
      const a = (arm * tau) / 3 + 3.9 * Math.sqrt(r) + 0.21 * Math.sin(5 * r + arm) + scatter;
      const x = (diskRadius + Math.cos(a) * r) * unit;
      const y = (diskRadius + Math.sin(a) * r) * unit;
      const size = 0.42 + random() ** 5 * 1.85;
      sky.globalAlpha = (0.35 + random() * 0.6) * Math.min(1, (1.46 - r) * 3);
      sky.fillStyle = pigments[Math.floor(random() * pigments.length)];
      sky.fillRect(x, y, size, size);
    }
    sky.globalAlpha = 1;
    cloud(0, 0, 0.46, '190,137,210', 0.52);
    cloud(0, 0, 0.2, '249,173,135', 0.72);
    cloud(0, 0, 0.075, '255,235,178', 0.87);
  }
  const dust = Array.from({ length: 115 }, () => ({
    x: random(),
    y: random(),
    depth: random(),
    alpha: 0.22 + random() * 0.55
  }));
  function project(x, y, scale, cos, sin) {
    const dx = x - camera.x,
      dy = y - camera.y;
    const u = dx * cos - dy * sin,
      v = dx * sin + dy * cos;
    return { x: width * 0.5 + (u + 0.13 * v) * scale, y: height * 0.48 + (0.68 * v - 0.19 * u) * scale };
  }
  function bend(p, q) {
    const dx = q.x - p.x,
      dy = q.y - p.y;
    return { x: (p.x + q.x) / 2 - dy * 0.11, y: (p.y + q.y) / 2 + dx * 0.11 };
  }
  function pointOnArc(p, c, q, t) {
    const s = 1 - t;
    return { x: s * s * p.x + 2 * s * t * c.x + t * t * q.x, y: s * s * p.y + 2 * s * t * c.y + t * t * q.y };
  }
  function curve(p, c, q) {
    ctx.beginPath();
    ctx.moveTo(p.x, p.y);
    ctx.quadraticCurveTo(c.x, c.y, q.x, q.y);
    ctx.stroke();
  }
  function circle(x, y, radius, color) {
    ctx.beginPath();
    ctx.arc(x, y, radius, 0, tau);
    ctx.fillStyle = color;
    ctx.fill();
  }
  function paint(now) {
    frame = 0;
    if (!ctx || !width || !height || !selected) return;
    if (moving && !flight && lastTime && now - lastTime < 32) {
      requestFrame();
      return;
    }
    const dt = lastTime ? Math.min((now - lastTime) / 1000, 0.05) : 0;
    lastTime = now;
    if (moving && visible && !drag && !document.hidden) {
      if (!flight) angle += dt * 0.022;
      phase += dt * 0.29;
    }
    let travel = 0;
    if (flight) {
      travel = Math.min(1, (now - flight.started) / 1120);
      const ease = travel * travel * (3 - 2 * travel);
      for (const key of ['x', 'y', 'zoom'])
        camera[key] = flight.from[key] + (flight.target[key] - flight.from[key]) * ease;
      camera.zoom -= 0.2 * Math.sin(travel * Math.PI);
    }
    const scale = Math.min(width * 0.47, height * 0.79) * camera.zoom;
    const cos = Math.cos(angle),
      sin = Math.sin(angle);
    const at = (x, y) => project(x, y, scale, cos, sin);
    ctx.clearRect(0, 0, width, height);
    for (const star of dust) {
      const parallax = star.depth * 13;
      const x = (star.x * width - camera.x * parallax + width) % width;
      const y = (star.y * height - camera.y * parallax + height) % height;
      ctx.fillStyle = 'rgba(215,215,249,' + star.alpha + ')';
      ctx.fillRect(x, y, 0.65 + star.depth, 0.65 + star.depth);
    }
    if (sky) {
      const o = at(0, 0),
        x = at(1, 0),
        y = at(0, 1);
      ctx.save();
      ctx.transform(x.x - o.x, x.y - o.y, y.x - o.x, y.y - o.y, o.x, o.y);
      ctx.drawImage(disk, -diskRadius, -diskRadius, 2 * diskRadius, 2 * diskRadius);
      ctx.restore();
    }
    const positions = new Map(notes.map((note) => [note, at(note.x, note.y)]));
    // Look up the same curve in either direction. Traveling backward retraces the edge.
    const controls = new Map();
    for (const [a, b] of edges) {
      const p = positions.get(a),
        q = positions.get(b),
        c = bend(p, q);
      controls.set(a.id + '/' + b.id, c);
      controls.set(b.id + '/' + a.id, c);
      const lit = a === selected || b === selected;
      ctx.lineWidth = lit ? 1.45 : 0.8;
      ctx.strokeStyle = lit ? 'rgba(255,188,160,.78)' : 'rgba(186,186,242,.24)';
      curve(p, c, q);
      if (lit && moving && !flight) {
        const pos = pointOnArc(p, c, q, (phase + Math.abs(b.x)) % 1);
        circle(pos.x, pos.y, 1.8, '#ffe7ce');
      }
    }
    if (flight && flight.path.length > 1) {
      const hops = flight.path.length - 1;
      const progress = Math.min(hops - 0.00001, travel * hops);
      for (let h = 0; h <= Math.floor(progress); h++) {
        const a = flight.path[h],
          b = flight.path[h + 1];
        const p = positions.get(a),
          q = positions.get(b),
          c = controls.get(a.id + '/' + b.id);
        const t = Math.min(1, progress - h);
        const head = pointOnArc(p, c, q, t);
        ctx.shadowColor = '#ff673c';
        ctx.shadowBlur = 9;
        ctx.strokeStyle = '#ffe4bd';
        ctx.lineWidth = 2.8;
        curve(p, { x: p.x + (c.x - p.x) * t, y: p.y + (c.y - p.y) * t }, head);
        if (h === Math.floor(progress)) circle(head.x, head.y, 4, '#fff6e0');
        ctx.shadowBlur = 0;
      }
    }
    hitPoints = [];
    for (const n of notes) {
      const p = positions.get(n);
      hitPoints.push({ note: n, ...p });
      const active = n === selected;
      const related = selected.adjacent.has(n);
      ctx.shadowColor = n.color;
      ctx.shadowBlur = active ? 16 : 8;
      circle(p.x, p.y, active ? 5.8 : related ? 4.2 : 3, n.color);
      ctx.shadowBlur = 0;
      if (active) {
        ctx.strokeStyle = n.color;
        ctx.lineWidth = 1.4;
        ctx.beginPath();
        ctx.arc(p.x, p.y, 12, 0, tau);
        ctx.stroke();
        ctx.fillStyle = '#ffdfcb';
        ctx.fillRect(p.x - 18, p.y - 0.5, 4, 1);
        ctx.fillRect(p.x + 14, p.y - 0.5, 4, 1);
      }
    }
    const labels = [];
    const neighbors = [...selected.adjacent];
    for (const n of [selected, ...neighbors]) {
      if (labels.length >= (width < 480 ? 3 : 5)) break;
      const active = n === selected,
        p = positions.get(n);
      ctx.font = (active ? '600 15px' : '500 13px') + ' "Source Sans", sans-serif';
      const labelWidth = ctx.measureText(n.title).width + 16;
      const x = Math.max(8, Math.min(width - labelWidth - 8, p.x - labelWidth / 2)),
        y = p.y + (active ? 17 : 11);
      if (
        p.x < 8 ||
        p.x > width - 8 ||
        y < 42 ||
        y > height - 65 ||
        labels.some((b) => x < b.x + b.w + 4 && x + labelWidth > b.x - 4 && y < b.y + 25 && y + 22 > b.y)
      )
        continue;
      labels.push({ x, y, w: labelWidth });
      ctx.fillStyle = active ? 'rgba(48,31,39,.96)' : 'rgba(12,13,23,.82)';
      ctx.fillRect(x, y, labelWidth, 22);
      ctx.textAlign = 'left';
      ctx.fillStyle = active ? '#ffd8bf' : '#e6e2f3';
      ctx.fillText(n.title, x + 8, y + 15);
    }
    if (flight && travel >= 1) flight = null;
    if ((moving || flight) && visible && !document.hidden) requestFrame();
  }

  function requestFrame() {
    if (!ctx || !visible || document.hidden || frame) return;
    if (moving || flight) frame = requestAnimationFrame(paint);
    else paint(performance.now());
  }
  function resize() {
    const bounds = canvas.getBoundingClientRect();
    width = bounds.width;
    height = bounds.height;
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const pixelWidth = Math.round(width * dpr), pixelHeight = Math.round(height * dpr);
    if (!pixelWidth || !pixelHeight) return;
    if (canvas.width !== pixelWidth) canvas.width = pixelWidth;
    if (canvas.height !== pixelHeight) canvas.height = pixelHeight;
    if (ctx) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    // Setting a canvas dimension clears its pixels. Restore the image in
    // the same rendering update, including before the first observer event.
    if (frame) cancelAnimationFrame(frame);
    lastTime = 0;
    paint(performance.now());
  }
  function motionButton() {
    const button = $('.kg-motion');
    button.textContent = moving ? 'Pause motion' : 'Play motion';
    button.setAttribute('aria-label', button.textContent);
  }
  $('.kg-motion').addEventListener('click', () => {
    moving = !moving;
    if (!moving) {
      flight = null;
      camera = targetCamera(selected);
    }
    motionButton();
    requestFrame();
  });
  media.addEventListener('change', (event) => {
    moving = !event.matches;
    if (!moving) {
      flight = null;
      camera = targetCamera(selected);
    }
    motionButton();
    requestFrame();
  });
  canvas.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    drag = { id: e.pointerId, x: e.clientX, y: e.clientY, angle, moved: false };
    canvas.setPointerCapture(e.pointerId);
  });
  canvas.addEventListener('pointermove', (e) => {
    if (!drag || drag.id !== e.pointerId) return;
    const dx = e.clientX - drag.x;
    if (Math.abs(dx) > 5) drag.moved = true;
    if (drag.moved) {
      flight = null;
      angle = drag.angle + (dx / Math.max(220, width)) * 2;
      requestFrame();
    }
  });
  canvas.addEventListener('pointercancel', () => {
    drag = null;
  });
  canvas.addEventListener('pointerup', (e) => {
    if (!drag || drag.id !== e.pointerId) return;
    const tapped = !drag.moved && Math.abs(e.clientY - drag.y) < 9;
    drag = null;
    if (!tapped) return;
    const rect = canvas.getBoundingClientRect();
    const x = e.clientX - rect.left,
      y = e.clientY - rect.top;
    let nearest,
      distance = 22;
    for (const p of hitPoints) {
      const d = Math.hypot(p.x - x, p.y - y);
      if (d < distance) {
        nearest = p.note;
        distance = d;
      }
    }
    if (nearest) choose(nearest);
  });
  new ResizeObserver(resize).observe(canvas);
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    lastTime = 0;
    if (visible) requestFrame();
    else if (frame) {
      cancelAnimationFrame(frame);
      frame = 0;
    }
  }).observe(canvas);
  document.addEventListener('visibilitychange', () => {
    lastTime = 0;
    requestFrame();
  });
  motionButton();
  choose(byId.get('guide-cover'));
  resize();
})();
