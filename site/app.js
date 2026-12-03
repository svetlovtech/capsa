/* capsa landing page: progressive enhancements, no build step. Without this
   script the page is complete: every tab panel shows, every tool row shows,
   every demonstration sits in its final state and the terminal is full.
   1. Tabs for the ways to install, with the keyboard moving between them.
   2. Copy buttons beside the commands and client entries.
   3. A scope filter over the tools table.
   4. Demonstrations: with motion allowed, each figure replays its sequence
      once when it comes into view, and a Replay button runs it again. The
      script only moves a step attribute; CSS does the rest, with transform
      and opacity. Under prefers-reduced-motion nothing is armed.
   5. A terminal that types the five-minute path; Skip completes it at once.
   6. The rail beside the plates marks the one in view. */
(function () {
  'use strict';

  const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
  const root = document.documentElement;

  /* ---------- tabs ---------- */

  const tablist = document.querySelector('[role="tablist"]');
  if (tablist) {
    const tabs = Array.from(tablist.querySelectorAll('[role="tab"]'));
    const show = (tab) => {
      for (const other of tabs) {
        const on = other === tab;
        other.setAttribute('aria-selected', on ? 'true' : 'false');
        other.tabIndex = on ? 0 : -1;
        const panel = document.getElementById(other.getAttribute('aria-controls'));
        if (panel) panel.hidden = !on;
      }
    };
    // The first tab is the one shown; the panels follow the tabs.
    show(tabs[0]);
    tablist.addEventListener('click', (e) => {
      const tab = e.target.closest('[role="tab"]');
      if (tab) show(tab);
    });
    tablist.addEventListener('keydown', (e) => {
      const i = tabs.indexOf(document.activeElement);
      if (i < 0) return;
      let next = -1;
      if (e.key === 'ArrowRight') next = (i + 1) % tabs.length;
      else if (e.key === 'ArrowLeft') next = (i - 1 + tabs.length) % tabs.length;
      else if (e.key === 'Home') next = 0;
      else if (e.key === 'End') next = tabs.length - 1;
      if (next < 0) return;
      e.preventDefault();
      tabs[next].focus();
      show(tabs[next]);
    });
  }

  /* ---------- copy buttons ---------- */

  function legacyCopy(text) {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.className = 'skip';
    document.body.append(area);
    area.select();
    let ok = false;
    try {
      ok = document.execCommand('copy');
    } catch {
      ok = false;
    }
    area.remove();
    return ok;
  }

  const textOf = (button) => {
    const id = button.getAttribute('data-copy') || button.getAttribute('data-copy-target');
    if (id) {
      const node = document.getElementById(id);
      if (!node) return '';
      const code = node.querySelector('code');
      return (code || node).textContent;
    }
    const pre = button.parentElement && button.parentElement.querySelector('pre');
    return pre ? pre.textContent : '';
  };

  for (const button of document.querySelectorAll('.copy-btn')) {
    button.addEventListener('click', async () => {
      const text = textOf(button);
      let copied = false;
      if (navigator.clipboard && window.isSecureContext) {
        try {
          await navigator.clipboard.writeText(text);
          copied = true;
        } catch {
          copied = false;
        }
      }
      if (!copied && text) copied = legacyCopy(text);
      button.textContent = copied ? 'Copied' : 'Select and copy';
      button.style.minWidth = button.offsetWidth + 'px';
      clearTimeout(button._reset);
      button._reset = setTimeout(() => {
        button.style.minWidth = '';
        button.textContent = 'Copy';
      }, 1800);
    });
  }

  /* ---------- the tools filter ---------- */

  const filter = document.querySelector('.filter');
  if (filter) {
    const rows = Array.from(document.querySelectorAll('.tools tbody tr'));
    const buttons = Array.from(filter.querySelectorAll('.chip-btn'));
    filter.hidden = false;
    filter.addEventListener('click', (e) => {
      const button = e.target.closest('.chip-btn');
      if (!button) return;
      const scope = button.getAttribute('data-scope');
      for (const other of buttons) other.setAttribute('aria-pressed', other === button ? 'true' : 'false');
      for (const row of rows) row.hidden = scope !== 'all' && row.getAttribute('data-scope') !== scope;
    });
  }

  /* ---------- rail: the plate in view ---------- */

  const railLinks = Array.from(document.querySelectorAll('[data-rail]'));
  const plates = railLinks.map((a) => document.getElementById(a.getAttribute('data-rail'))).filter(Boolean);
  if ('IntersectionObserver' in window && plates.length) {
    const railObserver = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        for (const a of railLinks) {
          if (a.getAttribute('data-rail') === entry.target.id) a.setAttribute('aria-current', 'true');
          else a.removeAttribute('aria-current');
        }
      }
    }, { rootMargin: '-35% 0px -55% 0px' });
    for (const plate of plates) railObserver.observe(plate);
  }

  /* ---------- demonstrations ---------- */

  // The top-left of an element, relative to the container it moves in.
  const rel = (inner, outer) => {
    const a = inner.getBoundingClientRect();
    const b = outer.getBoundingClientRect();
    return { x: a.left - b.left, y: a.top - b.top, w: a.width, h: a.height };
  };

  const demos = [];
  const add = (name, schedule, measure, observed) => {
    const el = document.querySelector(`[data-demo="${name}"]`);
    if (!el) return;
    demos.push({ el, name, final: el.getAttribute('data-step'), schedule, measure, timers: [], observed });
  };

  // The copy of the lighthouse ciphertext travels from its own row to the deploys row.
  add(
    'bound',
    [
      [400, 1],
      [1400, 2],
      [2400, 3],
      [4200, 4],
    ],
    (el) => {
      const rows = el.querySelector('.bound-rows');
      const from = rel(el.querySelector('[data-row="lighthouse"] .row-cipher'), rows);
      const to = rel(el.querySelector('[data-row="deploys"] .row-cipher'), rows);
      const pad = parseFloat(getComputedStyle(el.querySelector('.moved')).paddingTop) || 0;
      el.style.setProperty('--from-x', from.x + 'px');
      el.style.setProperty('--from-y', from.y - pad + 'px');
      el.style.setProperty('--to-x', to.x + 'px');
      el.style.setProperty('--to-y', to.y - pad + 'px');
    },
    true
  );

  // The centre of each named element, relative to the stage the runners cross.
  const centres = (el, stageSel, spots) => {
    const stage = el.querySelector(stageSel);
    const out = {};
    for (const [key, sel] of Object.entries(spots)) {
      const r = rel(el.querySelector(sel), stage);
      out[key] = { x: r.x + r.w / 2, y: r.y + r.h / 2 };
    }
    return out;
  };
  const setVars = (el, values) => {
    for (const [key, v] of Object.entries(values)) el.style.setProperty('--' + key, v + 'px');
  };

  // Two runners leave the two workers and meet at the task.
  const raceMeasure = (el) => {
    const c = centres(el, '.race', { a: '.worker-a', b: '.worker-b', t: '.task' });
    setVars(el, {
      ax: c.a.x,
      ay: c.a.y,
      bx: c.b.x,
      by: c.b.y,
      tx: c.t.x,
      ty: c.t.y,
    });
  };
  add(
    'race',
    [
      [400, 1],
      [1400, 2],
      [2500, 3],
      [4700, 4],
      [5700, 5],
      [6900, 6],
    ],
    raceMeasure,
    true
  );

  // The writes and the answers cross between each agent and the memory.
  const feedMeasure = (el) => {
    const c = centres(el, '.feed-stage', { a: '.ag-a', b: '.ag-b', c: '.ag-c', m: '.memory' });
    setVars(el, {
      ax: c.a.x,
      ay: c.a.y,
      bx: c.b.x,
      by: c.b.y,
      cx: c.c.x,
      cy: c.c.y,
      mx: c.m.x,
      my: c.m.y,
    });
  };
  add(
    'feed',
    [
      [400, 1],
      [1300, 2],
      [2200, 3],
      [3100, 4],
      [4400, 5],
      [5600, 6],
    ],
    feedMeasure,
    true
  );

  add(
    'path',
    [
      [400, 1],
      [1300, 2],
      [2200, 3],
      [3100, 4],
      [4000, 5],
      [5000, 6],
    ],
    null,
    true
  );
  add(
    'roundtrip',
    [
      [400, 1],
      [1300, 2],
      [2300, 3],
      [3400, 4],
    ],
    null,
    true
  );
  add(
    'bars',
    [
      [200, 1],
      [500, 2],
      [800, 3],
      [1100, 4],
    ],
    null,
    true
  );
  // The hero is in view at load: it plays at once and is never observed.
  add(
    'hero-seal',
    [
      [500, 1],
      [1500, 2],
      [2500, 3],
      [3600, 4],
    ],
    null,
    false
  );

  function stop(demo) {
    for (const t of demo.timers) clearTimeout(t);
    demo.timers = [];
  }

  function finish(demo) {
    stop(demo);
    demo.el.setAttribute('data-step', demo.final);
    demo.el.setAttribute('data-playing', 'false');
  }

  function armStep(demo) {
    stop(demo);
    if (demo.measure) demo.measure(demo.el);
    demo.el.setAttribute('data-step', '0');
  }

  function play(demo) {
    if (demo.measure) demo.measure(demo.el);
    if (demo.el.getAttribute('data-step') !== '0') demo.el.setAttribute('data-step', '0');
    demo.el.setAttribute('data-playing', 'true');
    const last = demo.schedule[demo.schedule.length - 1][0];
    for (const [at, step] of demo.schedule) {
      demo.timers.push(setTimeout(() => demo.el.setAttribute('data-step', String(step)), at));
    }
    demo.timers.push(setTimeout(() => demo.el.setAttribute('data-playing', 'false'), last + 800));
  }

  for (const button of document.querySelectorAll('[data-replay]')) {
    button.addEventListener('click', () => {
      const demo = demos.find((d) => d.name === button.getAttribute('data-replay'));
      if (demo) {
        armStep(demo);
        play(demo);
      }
    });
  }

  /* ---------- the terminal that types ---------- */

  const terminal = (function () {
    const pre = document.getElementById('term-path');
    if (!pre) return null;
    const reserve = pre.querySelector('code');
    let typed = null;
    let timer = 0;

    // Every text node of an element, in document order, with its full text.
    const texts = (node) => {
      const out = [];
      const walk = (n) => {
        for (const c of n.childNodes) {
          if (c.nodeType === 3) out.push({ node: c, full: c.nodeValue });
          else walk(c);
        }
      };
      walk(node);
      return out;
    };

    function halt() {
      clearTimeout(timer);
      timer = 0;
    }

    function finish() {
      halt();
      if (typed) typed.remove();
      typed = null;
      reserve.classList.remove('reserve');
      pre.setAttribute('data-typing', 'done');
    }

    // The armed state: a blank copy of the terminal over the invisible full
    // text, which keeps the box's height, so nothing shifts while typing.
    function reset() {
      finish();
      typed = reserve.cloneNode(true);
      typed.classList.add('typed');
      typed.setAttribute('aria-hidden', 'true');
      const nodes = texts(typed);
      for (const t of nodes) t.node.nodeValue = '';
      const cursor = document.createElement('span');
      cursor.className = 'cursor';
      typed.append(cursor);
      reserve.classList.add('reserve');
      pre.append(typed);
      pre.setAttribute('data-typing', 'armed');

      // The plan, in document order: a pause before each line, then its
      // text. A comment or an output prints at once; a command is typed,
      // its prompt first.
      const plan = [];
      let line = null;
      for (const t of nodes) {
        const owner = t.node.parentElement.closest('.ln');
        if (owner && owner !== line) {
          plan.push({ pause: owner.classList.contains('cmd') ? 160 : 240 });
          line = owner;
        }
        const prompt = t.node.parentElement.closest('.p');
        const type = owner && owner.classList.contains('cmd') && !prompt;
        plan.push({ t, type });
      }
      return plan;
    }

    function type() {
      const plan = reset();
      pre.setAttribute('data-typing', 'typing');
      let i = 0;
      let ci = 0;
      let last = performance.now();
      // The time not yet spent, carried from one tick to the next: a pause
      // is only over when the clock has really passed it.
      let credit = 0;
      const MS_PER_CHAR = 7;

      // A timer, not an animation frame: the typing follows the clock, so a
      // tab in the background catches up instead of stalling, and a browser
      // that shows no frames still types.
      function step() {
        const now = performance.now();
        credit += now - last;
        last = now;
        let ms = credit;
        while (i < plan.length) {
          const item = plan[i];
          if (item.pause !== undefined) {
            if (ms < item.pause) break;
            ms -= item.pause;
            i += 1;
            continue;
          }
          if (!item.type) {
            item.t.node.nodeValue = item.t.full;
            i += 1;
            continue;
          }
          while (ms >= MS_PER_CHAR && ci < item.t.full.length) {
            ci += 1;
            ms -= MS_PER_CHAR;
          }
          item.t.node.nodeValue = item.t.full.slice(0, ci);
          if (ci < item.t.full.length) break;
          i += 1;
          ci = 0;
        }
        credit = ms;
        if (i < plan.length) timer = setTimeout(step, 16);
        else timer = setTimeout(finish, 400);
      }
      timer = setTimeout(step, 16);
    }

    return { pre, reset, type, finish };
  })();

  if (document.querySelector('[data-skip="terminal"]')) {
    document.querySelector('[data-skip="terminal"]').addEventListener('click', () => terminal && terminal.finish());
  }

  /* ---------- arming: motion only when it is allowed ---------- */

  let preObserver = null;
  let playObserver = null;

  function canMove() {
    return !reduce.matches && 'IntersectionObserver' in window;
  }

  function arm() {
    if (!canMove() || preObserver) return;
    root.classList.add('motion');

    // The pre-observer arms a figure just before it scrolls into view, so the
    // first frame the reader sees is the start of its sequence, never the
    // finished state flipping back. The play-observer starts it once a third
    // of it is on screen (a smaller share for a figure taller than the screen).
    preObserver = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        preObserver.unobserve(entry.target);
        // A fast scroll can bring a figure into both regions at once, and
        // the two callbacks run in either order: never arm what is playing.
        if (terminal && entry.target === terminal.pre) {
          if (terminal.pre.getAttribute('data-typing') === null) terminal.reset();
        } else {
          const demo = demos.find((d) => d.el === entry.target);
          if (demo && !demo.armed) {
            demo.armed = true;
            armStep(demo);
          }
        }
      }
    }, { rootMargin: '0px 0px 30% 0px' });

    const thresholds = Array.from({ length: 21 }, (_, i) => i / 20);
    playObserver = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        const share = Math.min(0.3, (window.innerHeight * 0.3) / entry.target.offsetHeight);
        if (!entry.isIntersecting || entry.intersectionRatio < share) continue;
        playObserver.unobserve(entry.target);
        if (terminal && entry.target === terminal.pre) {
          terminal.type();
          const skip = document.querySelector('[data-skip="terminal"]');
          if (skip) skip.hidden = false;
        } else {
          const demo = demos.find((d) => d.el === entry.target);
          if (demo) {
            demo.armed = true;
            play(demo);
          }
        }
      }
    }, { threshold: thresholds });

    for (const demo of demos) {
      if (!demo.observed) continue;
      preObserver.observe(demo.el);
      playObserver.observe(demo.el);
    }
    if (terminal) {
      preObserver.observe(terminal.pre);
      playObserver.observe(terminal.pre);
    }
    for (const button of document.querySelectorAll('[data-replay]')) button.hidden = false;
  }

  function disarm() {
    root.classList.remove('motion');
    if (preObserver) preObserver.disconnect();
    if (playObserver) playObserver.disconnect();
    preObserver = playObserver = null;
    for (const demo of demos) finish(demo);
    if (terminal) terminal.finish();
    const skip = document.querySelector('[data-skip="terminal"]');
    if (skip) skip.hidden = true;
    for (const button of document.querySelectorAll('[data-replay]')) button.hidden = true;
  }

  reduce.addEventListener('change', () => (reduce.matches ? disarm() : arm()));

  arm();

  // The hero is the first screen: it seals once, while the reader is there.
  const hero = demos.find((d) => d.name === 'hero-seal');
  if (hero && canMove()) {
    armStep(hero);
    play(hero);
  }
})();
