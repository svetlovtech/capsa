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
  const inks = { Project: '#f8e9b9', Design: '#d8efa4', Field: '#7ee0cd', Print: '#ffc697' };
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

  host.innerHTML = `<div class="kg-atlas"><div class="kg-sky">
    <div class="kg-map-head"><span>Weekends on foot</span><span>Sample project</span></div>
    <canvas class="kg-canvas" aria-hidden="true"></canvas>
    <div class="kg-map-foot"><span class="kg-gesture">Select a star · Drag to rotate</span>
    <button class="kg-motion" type="button" aria-label="Pause galaxy motion"></button></div>
    </div><aside class="kg-reader" aria-label="Selected note">
    <label class="kg-select-label" for="kg-select">Explore the notes</label><select id="kg-select"></select>
    <div class="kg-page" aria-live="polite" aria-atomic="true"><div class="kg-group"></div>
    <h3 class="kg-title"></h3><p class="kg-text"></p><a class="kg-source">Open Markdown file <span aria-hidden="true">↗</span></a></div>
    <div class="kg-connections"><h4>Connected notes</h4><div class="kg-links"></div></div></aside></div>`;
  const $ = (selector) => host.querySelector(selector);
  const canvas = $('.kg-canvas');
  const ctx = canvas.getContext('2d');
  const selector = $('#kg-select');
  for (const label of Object.keys(inks)) {
    const group = document.createElement('optgroup');
    group.label = label;
    for (const note of notes.filter((item) => item.group === label)) {
      group.append(new Option(note.title, note.id));
    }
    selector.append(group);
  }

  const media = window.matchMedia('(prefers-reduced-motion: reduce)');
  let moving = !media.matches;
  let selected,
    hitPoints = [],
    visible = false,
    width = 0,
    height = 0,
    frame = 0;
  let angle = -0.14,
    phase = 0,
    lastTime = 0,
    drag = null;
  const tau = Math.PI * 2;
  function choose(note) {
    selected = note;
    selector.value = note.id;
    $('.kg-group').textContent =
      note.group === 'Project' ? 'Project notebook' : note.group + ' note';
    $('.kg-title').textContent = note.title;
    $('.kg-text').textContent = note.body;
    $('.kg-source').href = (examples.has(note.id) ? 'example/' : 'galaxy/') + note.id + '.md';
    const buttons = Array.from(note.adjacent, (adjacent) => {
      const button = document.createElement('button');
      button.type = 'button';
      button.textContent = adjacent.title;
      button.addEventListener('click', () => {
        choose(adjacent);
        selector.focus({ preventScroll: true });
      });
      return button;
    });
    $('.kg-links').replaceChildren(...buttons);
    requestFrame();
  }
  selector.addEventListener('change', () => choose(byId.get(selector.value)));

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
        const strength = (1 - r / 1.48) * 0.105;
        cloud(
          Math.cos(a) * r,
          Math.sin(a) * r,
          0.035 + 0.1 * r,
          arm === 0 ? '91,182,174' : arm === 1 ? '154,161,119' : '81,149,158',
          strength
        );
      }
    }
    const pigments = ['#a4e0d2', '#b5d8cb', '#d9eebd', '#b0cbd0', '#ffe2aa'];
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
    cloud(0, 0, 0.46, '185,191,139', 0.52);
    cloud(0, 0, 0.2, '241,211,141', 0.72);
    cloud(0, 0, 0.075, '255,235,178', 0.87);
  }
  const plane = Math.cos(0.17),
    tilt = Math.sin(0.17);
  function project(x, y, z, cos, sin, scale) {
    const u = x * cos - y * sin;
    const v = x * sin + y * cos;
    const h = 0.52 * v - z;
    return {
      x: width * 0.5 + (u * plane + h * tilt) * scale,
      y: height * 0.51 + (-u * tilt + h * plane) * scale
    };
  }
  function paint(now) {
    frame = 0;
    if (!ctx || !width || !height) return;
    if (moving && lastTime && now - lastTime < 1000 / 32) {
      requestFrame();
      return;
    }
    const dt = lastTime ? Math.min((now - lastTime) / 1000, 0.05) : 0;
    lastTime = now;
    if (moving && visible && !drag && !document.hidden) {
      angle += dt * 0.027;
      phase += dt * 0.32;
    }
    const cos = Math.cos(angle),
      sin = Math.sin(angle);
    const scale = Math.min(width * 0.4, height * 0.65);
    const at = (x, y, z = 0) => project(x, y, z, cos, sin, scale);
    ctx.clearRect(0, 0, width, height);
    ctx.save();
    ctx.translate(width * 0.5, height * 0.51);
    ctx.rotate(-0.17);
    ctx.scale(1, 0.52);
    const haze = ctx.createRadialGradient(0, 0, 0, 0, 0, scale * 1.5);
    haze.addColorStop(0, 'rgba(248,226,165,.20)');
    haze.addColorStop(0.2, 'rgba(123,181,157,.13)');
    haze.addColorStop(0.63, 'rgba(65,131,124,.08)');
    haze.addColorStop(1, 'rgba(26,65,69,0)');
    ctx.fillStyle = haze;
    ctx.fillRect(-scale * 1.5, -scale * 1.5, scale * 3, scale * 3);
    ctx.restore();
    if (sky) {
      const origin = at(0, 0),
        xAxis = at(1, 0),
        yAxis = at(0, 1);
      ctx.save();
      ctx.transform(
        xAxis.x - origin.x,
        xAxis.y - origin.y,
        yAxis.x - origin.x,
        yAxis.y - origin.y,
        origin.x,
        origin.y
      );
      ctx.drawImage(disk, -diskRadius, -diskRadius, diskRadius * 2, diskRadius * 2);
      ctx.restore();
    }
    const positions = new Map(notes.map((n) => [n, at(n.x, n.y)]));
    for (const [a, b] of edges) {
      const p = positions.get(a),
        q = positions.get(b);
      const lit = a === selected || b === selected;
      ctx.strokeStyle = lit ? 'rgba(216,235,177,.57)' : 'rgba(146,204,195,.13)';
      ctx.lineWidth = lit ? 1.25 : 0.8;
      ctx.beginPath();
      ctx.moveTo(p.x, p.y);
      ctx.lineTo(q.x, q.y);
      ctx.stroke();
      if (lit && moving) {
        const t = (phase + Math.abs(b.x)) % 1;
        ctx.fillStyle = '#d9eab5';
        ctx.beginPath();
        ctx.arc(p.x + (q.x - p.x) * t, p.y + (q.y - p.y) * t, 1.65, 0, tau);
        ctx.fill();
      }
    }
    hitPoints = [];
    for (const n of notes) {
      const p = positions.get(n);
      hitPoints.push({ note: n, ...p });
      const active = n === selected;
      const radius = active ? 6.3 : 3.3;
      ctx.shadowColor = n.color;
      ctx.shadowBlur = active ? 15 : 6;
      ctx.fillStyle = n.color;
      ctx.beginPath();
      ctx.arc(p.x, p.y, radius, 0, tau);
      ctx.fill();
      ctx.shadowBlur = 0;
      if (active) {
        ctx.strokeStyle = n.color;
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.arc(p.x, p.y, 12, 0, tau);
        ctx.stroke();
        ctx.fillStyle = '#fff9d9';
        ctx.fillRect(p.x - 9, p.y - 0.5, 18, 1);
        ctx.fillRect(p.x - 0.5, p.y - 9, 1, 18);
      }
    }
    const pin = positions.get(selected);
    ctx.font = '600 13px "Source Sans", sans-serif';
    ctx.textAlign = 'center';
    const tw = ctx.measureText(selected.title).width + 16;
    const lx = Math.max(tw / 2 + 6, Math.min(width - tw / 2 - 6, pin.x));
    const ly = pin.y + 29;
    ctx.fillStyle = 'rgba(8,28,31,.91)';
    ctx.fillRect(lx - tw / 2, ly - 13, tw, 20);
    ctx.fillStyle = '#f1f4d9';
    ctx.fillText(selected.title, lx, ly + 1);
    if (moving && visible && !document.hidden) requestFrame();
  }
  function requestFrame() {
    if (ctx && visible && !document.hidden && !frame) frame = requestAnimationFrame(paint);
  }
  function resize() {
    const bounds = canvas.getBoundingClientRect();
    width = bounds.width;
    height = bounds.height;
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    canvas.width = Math.round(width * dpr);
    canvas.height = Math.round(height * dpr);
    if (ctx) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    requestFrame();
  }
  function motionButton() {
    const button = $('.kg-motion');
    button.textContent = moving ? 'Pause motion' : 'Play motion';
    button.setAttribute('aria-label', button.textContent);
  }
  $('.kg-motion').addEventListener('click', () => {
    moving = !moving;
    motionButton();
    requestFrame();
  });
  media.addEventListener('change', (event) => {
    moving = !event.matches;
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
})();
