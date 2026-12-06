/* capsa admin console: vanilla ES2020, no framework, no build step.
   The page talks to the admin API under /api/admin on its own origin. The
   admin token lives in session storage and goes out only as a bearer header.
   Every string that comes from the API is rendered through textContent (and
   the node builder below, which only ever creates text nodes); the page never
   builds markup from data. */
(function () {
  'use strict';

  const API = '/api/admin';
  const HEALTH = '/healthz';
  const STORE_KEY = 'capsa.admin.token';
  const MAX_CONCEPTS = 500;
  const EPISODE_LIMIT = 50;
  const SEARCH_LIMITS = [8, 20, 50];

  // The sections, by task. A bundle-restricted admin token gets the ones that
  // work within its bundles; the rest show the whole installation and answer
  // 403 to it, so they are not offered.
  const SECTIONS = [
    { id: 'browse', label: 'Browse', whole: false },
    { id: 'search', label: 'Search', whole: false },
    { id: 'tokens', label: 'Tokens', whole: true },
    { id: 'queries', label: 'Queries', whole: true },
    { id: 'audit', label: 'Audit', whole: true },
  ];
  // The four scopes of a token, in the order the form lists them. `skills`
  // writes Skill concepts only: `write` and `admin` do not imply it, and it
  // does not imply `write`.
  const SCOPES = ['read', 'write', 'skills', 'admin'];

  // The template of a new concept: what an agent would write through memory_put.
  const NEW_CONCEPT = '---\ntype: How-to\ntitle: \ndescription: \ntags: []\nstatus: draft\n---\n\n# Title\n\nBody.\n';

  const state = {
    token: readToken(),
    section: 'gate', // gate | a section id | bundle
    restricted: false, // the admin token is limited to some bundles
    health: null,
    status: null, // /status: embeddings on, the episodes waiting, the chunks with a stale vector
    stats: null,
    bundles: [],
    bundle: '', // the open bundle's slug
    openPath: '', // a concept to open once its bundle has loaded
    filter: { prefix: '', deprecated: false },
    concept: null, // the open concept view
    reader: 'read', // read | raw
    refreshList: null, // reloads the catalogue of the open bundle
    editing: null, // the concept being edited, to warn before leaving it
    minted: null, // the token just created, plaintext included
    queryLimit: 50,
    auditLimit: 50,
    search: { q: '', bundle: '', limit: SEARCH_LIMITS[0] },
  };

  // Request counters, one per slot: an answer that arrives after a newer
  // request for the same slot is dropped.
  const tickets = {};
  // The ticket of the current render: a render function that awaited checks
  // it before touching the view again.
  let renderTicket = 0;
  let ids = 0;

  /* ---------- small helpers ---------- */

  const $ = (selector, root = document) => root.querySelector(selector);

  function readToken() {
    try {
      return sessionStorage.getItem(STORE_KEY) || '';
    } catch {
      return '';
    }
  }

  function writeToken(value) {
    state.token = value;
    try {
      if (value) sessionStorage.setItem(STORE_KEY, value);
      else sessionStorage.removeItem(STORE_KEY);
    } catch {
      // Storage is blocked: the token lives in memory for this page only.
    }
  }

  // pick returns the first defined key of obj: the API mixes snake_case
  // json tags with Go field names, so every field is read under both shapes.
  function pick(obj, ...keys) {
    if (!obj || typeof obj !== 'object') return undefined;
    for (const key of keys) {
      if (obj[key] !== undefined && obj[key] !== null) return obj[key];
    }
    return undefined;
  }

  function has(obj, ...keys) {
    return !obj || typeof obj !== 'object' ? false : keys.some((key) => obj[key] !== undefined && obj[key] !== null);
  }

  const enc = encodeURIComponent;
  const encPath = (path) => String(path).split('/').map(enc).join('/');

  const int = new Intl.NumberFormat(undefined, { maximumFractionDigits: 0 });
  const clock = new Intl.DateTimeFormat(undefined, {
    year: 'numeric', month: 'short', day: '2-digit', hour: '2-digit', minute: '2-digit',
  });
  const clockShort = new Intl.DateTimeFormat(undefined, {
    month: 'short', day: '2-digit', hour: '2-digit', minute: '2-digit',
  });

  function fmtInt(value) {
    return typeof value === 'number' && Number.isFinite(value) ? int.format(value) : '—';
  }

  function fmtNum(value, digits = 1) {
    const n = Number(value);
    return value === undefined || value === null || !Number.isFinite(n) ? '—' : n.toFixed(digits);
  }

  // timeNode renders a timestamp; the short form (dense lists) shows less and
  // keeps the full time for assistive technology.
  function timeNode(value, short = false) {
    if (value === undefined || value === null || value === '') return el('span', { class: 'muted' }, 'never');
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return el('span', { class: 'mono' }, String(value));
    const full = clock.format(date);
    const shown = short ? el('span', { 'aria-hidden': 'true' }, clockShort.format(date)) : full;
    return el('time', { class: 'mono', datetime: date.toISOString() }, shown, short ? el('span', { class: 'sr-only' }, full) : null);
  }

  function pathLeaf(path) {
    const parts = String(path).split('/');
    return parts[parts.length - 1] || path;
  }

  function debounce(fn, wait) {
    let timer;
    return (...args) => {
      clearTimeout(timer);
      timer = setTimeout(() => fn(...args), wait);
    };
  }

  /* ---------- DOM building ---------- */

  // el builds one element. Children may be nodes, strings or null/false.
  function el(tag, attrs, ...children) {
    const node = document.createElement(tag);
    if (attrs) {
      for (const [key, value] of Object.entries(attrs)) {
        if (value === undefined || value === null || value === false) continue;
        switch (key) {
          case 'class':
            node.className = value;
            break;
          case 'text':
            node.textContent = value;
            break;
          case 'for':
            node.htmlFor = value;
            break;
          case 'value':
          case 'checked':
          case 'selected':
          case 'disabled':
          case 'readOnly':
          case 'required':
          case 'hidden':
          case 'autoFocus':
            node[key] = value;
            break;
          default:
            if (key.startsWith('on') && typeof value === 'function') {
              node.addEventListener(key.slice(2).toLowerCase(), value);
            } else {
              node.setAttribute(key, value === true ? '' : String(value));
            }
        }
      }
    }
    for (const child of children.flat(Infinity)) {
      if (child === undefined || child === null || child === false) continue;
      node.append(child instanceof Node ? child : document.createTextNode(String(child)));
    }
    return node;
  }

  const SVG_NS = 'http://www.w3.org/2000/svg';

  function icon(name, cls = 'icon') {
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('class', cls);
    svg.setAttribute('aria-hidden', 'true');
    const use = document.createElementNS(SVG_NS, 'use');
    use.setAttribute('href', '#' + name);
    svg.append(use);
    return svg;
  }

  function field(id, label, input, help) {
    if (help) input.setAttribute('aria-describedby', id + '-help');
    return el('div', { class: 'field' },
      el('label', { for: id }, label),
      input,
      help ? el('p', { class: 'help', id: id + '-help' }, help) : null);
  }

  function chip(text, kind) {
    return el('span', { class: 'chip' + (kind ? ' chip-' + kind : '') }, text);
  }

  // The lifecycle of a Task in the OKF status field. A task without a status
  // reads as stable, which for a task is open; any other value is shown as
  // stored.
  const TASK_STATUSES = { stable: 'open', open: 'open', in_progress: 'in progress', done: 'done', failed: 'failed', cancelled: 'cancelled' };

  // statusChip is a concept's status — for a Task its lifecycle, in words.
  // The colour is a second signal only: done is ok and failed is a danger,
  // and the word says the rest.
  function statusChip(status, type) {
    const raw = status || 'unknown';
    const task = type === 'Task';
    const kind = raw === 'deprecated' || raw === 'stale' ? 'warn'
      : task && raw === 'done' ? 'ok'
      : task && raw === 'failed' ? 'danger' : '';
    return chip(task && TASK_STATUSES[raw] ? TASK_STATUSES[raw] : raw, kind);
  }

  function pageHead(title, lede, actions) {
    return el('header', { class: 'page-head' },
      el('div', { class: 'page-head-text' },
        el('h1', { id: 'view-title', tabindex: '-1' }, title),
        lede !== undefined && lede !== null ? el('p', { class: 'lede' }, lede) : null),
      actions && actions.length ? el('div', { class: 'head-actions' }, ...actions) : null);
  }

  function refreshButton() {
    return el('button', { type: 'button', class: 'btn', onclick: () => render() }, icon('i-refresh'), 'Refresh');
  }

  function limitSelect(key, value, onChange) {
    const select = el('select', { id: 'limit-' + key, onchange: (e) => onChange(Number(e.target.value)) },
      ...[50, 100, 500].map((n) => el('option', { value: n, selected: n === value }, String(n))));
    return el('div', { class: 'field' }, el('label', { for: 'limit-' + key }, 'Limit'), select);
  }

  // zoneHead is a zone's heading; tabindex lets a render move focus to it.
  function zoneHead(id, title, sub) {
    return el('header', { class: 'zone-head' },
      el('h2', { class: 'zone-title', id, tabindex: '-1' }, title),
      sub || null);
  }

  function zone(title, sub, body) {
    const id = 'zone-' + (++ids);
    return el('section', { class: 'zone', 'aria-labelledby': id }, zoneHead(id, title, sub), body);
  }

  // table renders columns [{label, num?, nowrap?, actions?}] and rows of
  // nodes or strings. Numbers sit right in tabular figures.
  function table(columns, rows, cls) {
    const classes = (c) => [c.num ? 'num' : '', c.actions ? 'actions' : '', c.nowrap ? 'nowrap' : '']
      .filter(Boolean).join(' ') || undefined;
    const head = el('tr', null, ...columns.map((c) => el('th', { class: classes(c), scope: 'col' }, c.label)));
    const body = el('tbody', null, ...rows.map((cells) => el('tr', null,
      ...cells.map((cell, i) => el('td', { class: classes(columns[i]) }, cell)))));
    return el('div', { class: 'table-wrap' },
      el('table', { class: 'table' + (cls ? ' ' + cls : '') }, el('thead', null, head), body));
  }

  function emptyNode(...parts) {
    const node = el('p', { class: 'empty' });
    parts.forEach((part, i) => {
      if (i > 0 && typeof part === 'string' && typeof parts[i - 1] === 'string') node.append(' ');
      node.append(part instanceof Node ? part : document.createTextNode(String(part)));
    });
    return node;
  }

  function loadingNode(label) {
    return el('p', { class: 'loading', role: 'status' }, el('span', { class: 'spinner', 'aria-hidden': 'true' }), label);
  }

  /* ---------- alerts ---------- */

  function alertNode(kind, message, detail, region, extra) {
    const iconName = kind === 'notice' ? 'i-info' : 'i-alert';
    const node = el('div', { class: 'alert alert-' + kind, role: kind === 'error' ? 'alert' : 'status' },
      icon(iconName),
      el('div', { class: 'alert-body' }, message, detail ? [' ', el('span', { class: 'muted' }, detail)] : null,
        extra && extra.length ? el('div', { class: 'alert-actions' }, ...extra) : null),
      el('button', { type: 'button', class: 'icon-btn', 'aria-label': 'Dismiss', onclick: () => node.remove() },
        icon('i-close')));
    region.append(node);
    while (region.children.length > 3) region.firstElementChild.remove();
    return node;
  }

  const mainAlerts = () => $('#alerts');

  function notify(kind, message, detail, region = mainAlerts(), extra) {
    return alertNode(kind, message, detail, region, extra);
  }

  // fail shows a failed request's detail; every API error carries one.
  function fail(err, label, region) {
    if (!region && state.section === 'gate') return;
    const detail = err instanceof ApiError ? err.detail : String((err && err.message) || err);
    const status = err instanceof ApiError && err.status ? err.status + ' — ' : '';
    notify('error', (label ? label + ': ' : '') + status + detail, null, region);
  }

  function clearAlerts() {
    mainAlerts().replaceChildren();
  }

  /* ---------- API ---------- */

  class ApiError extends Error {
    constructor(status, detail) {
      super(detail || 'HTTP ' + status);
      this.name = 'ApiError';
      this.status = status;
      this.detail = detail || '';
    }
  }

  async function parseBody(res) {
    const text = await res.text();
    if (!text) return null;
    try {
      return JSON.parse(text);
    } catch {
      return text;
    }
  }

  // request calls the API. options.token overrides the stored one (the gate
  // validating a token); a 401 on the stored token ends the session.
  async function request(url, options = {}) {
    const headers = Object.assign({ Accept: 'application/json' }, options.headers);
    const token = options.token !== undefined ? options.token : state.token;
    if (token) headers.Authorization = 'Bearer ' + token;
    const init = { method: options.method || 'GET', headers };
    if (options.body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(options.body);
    }
    let res;
    try {
      res = await fetch(url, init);
    } catch (err) {
      throw new ApiError(0, 'could not reach ' + url + ' (' + ((err && err.message) || 'network error') + ')');
    }
    const body = await parseBody(res);
    if (!res.ok) {
      if (res.status === 401 && options.token === undefined) sessionExpired();
      const detail = typeof body === 'object' && body && typeof body.detail === 'string'
        ? body.detail
        : typeof body === 'string' && body ? body : res.statusText || 'HTTP ' + res.status;
      throw new ApiError(res.status, detail);
    }
    return body;
  }

  const api = (path, options) => request(API + path, options);

  // fetchInto runs fn with a loading state in container and, on failure, the
  // error in an alert plus a retry. It answers undefined when fn failed or a
  // newer request for the slot superseded this one.
  async function fetchInto(container, slot, label, fn, retry) {
    const ticket = (tickets[slot] || 0) + 1;
    tickets[slot] = ticket;
    container.setAttribute('aria-busy', 'true');
    container.replaceChildren(loadingNode(label));
    try {
      const data = await fn();
      if (tickets[slot] !== ticket) return undefined;
      container.replaceChildren();
      return data;
    } catch (err) {
      if (tickets[slot] !== ticket) return undefined;
      fail(err, label);
      container.replaceChildren(emptyNode(label + ' did not finish.',
        el('button', { type: 'button', class: 'btn btn-quiet', onclick: retry || (() => render()) }, 'Try again')));
      return undefined;
    } finally {
      if (tickets[slot] === ticket) container.removeAttribute('aria-busy');
    }
  }

  /* ---------- clipboard ---------- */

  function legacyCopy(text) {
    const area = el('textarea', { class: 'sr-only', value: text });
    area.setAttribute('readonly', '');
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

  // copyButton copies what getText returns when clicked; fallbackInput is
  // selected when the clipboard is unavailable so the user can copy by hand.
  function copyButton(getText, label = 'Copy', fallbackInput) {
    const button = el('button', { type: 'button', class: 'btn' }, icon('i-copy'), label);
    button.addEventListener('click', async () => {
      const text = getText();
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
      if (!copied && fallbackInput) {
        fallbackInput.focus();
        fallbackInput.select();
      }
      button.style.minWidth = button.offsetWidth + 'px';
      button.replaceChildren(icon(copied ? 'i-check' : 'i-info'), copied ? 'Copied' : 'Selected; copy it');
      clearTimeout(button._reset);
      button._reset = setTimeout(() => {
        button.style.minWidth = '';
        button.replaceChildren(icon('i-copy'), label);
      }, 1800);
    });
    return button;
  }

  /* ---------- dialog ---------- */

  // confirmDialog asks for a decision that blocks the flow; require is a
  // string the user must type before the confirm button unlocks.
  function confirmDialog(opts) {
    const titleId = 'dlg-' + (++ids);
    const errors = el('div', { class: 'alerts', role: 'alert' });
    const confirm = el('button', { type: 'button', class: 'btn ' + (opts.danger ? 'btn-danger' : 'btn-primary') },
      opts.confirmLabel || 'Confirm');
    const cancel = el('button', { type: 'button', class: 'btn' }, 'Cancel');
    let input = null;
    let busy = false;
    const sync = () => {
      confirm.disabled = busy || (input ? input.value.trim() !== opts.require : false);
    };
    if (opts.require) {
      input = el('input', { id: titleId + '-input', type: 'text', class: 'mono', autocomplete: 'off', spellcheck: 'false' });
      input.addEventListener('input', sync);
    }
    const dialog = el('dialog', { class: 'dlg', 'aria-labelledby': titleId },
      el('div', { class: 'dlg-body' },
        el('h2', { id: titleId }, opts.title),
        el('p', null, opts.lead),
        input ? field(titleId + '-input', 'Type ' + opts.require + ' to confirm', input) : null,
        errors,
        el('div', { class: 'dlg-actions' }, cancel, confirm)));
    cancel.addEventListener('click', () => dialog.close());
    confirm.addEventListener('click', async () => {
      busy = true;
      sync();
      dialog.setAttribute('aria-busy', 'true');
      errors.replaceChildren();
      try {
        await opts.action();
        dialog.close();
      } catch (err) {
        fail(err, opts.title, errors);
      } finally {
        dialog.removeAttribute('aria-busy');
        busy = false;
        sync();
      }
    });
    dialog.addEventListener('close', () => {
      dialog.remove();
      const back = opts.trigger && document.contains(opts.trigger) ? opts.trigger : $('#view-title');
      if (back && state.section !== 'gate') back.focus();
    });
    document.body.append(dialog);
    dialog.showModal();
    (input || confirm).focus();
    sync();
  }

  /* ---------- markdown: the reader's rendering ---------- */

  // A reading subset of CommonMark, built as nodes: ATX headings, fenced
  // code, lists nested by indentation, quotes, rules and paragraphs; inline
  // code, links, bold and italic. What it does not know stays as text.
  const INLINE_CODE = /(`[^`\n]+`)/;
  const INLINE_LINK = /(\[[^\]\n]+\]\([^)\s]+(?:\s+"[^"]*")?\))/;
  const INLINE_EMPH = /(\*\*[^*\n]+\*\*|__[^_\n]+__|\*[^*\s][^*\n]*?\*|_[^_\s][^_\n]*?_)/;

  function inlineNodes(parent, text, opts) {
    for (const part of text.split(INLINE_CODE)) {
      if (part.length >= 2 && part.startsWith('`') && part.endsWith('`')) {
        parent.append(el('code', null, part.slice(1, -1)));
        continue;
      }
      for (const piece of part.split(INLINE_LINK)) {
        const link = /^\[([^\]\n]+)\]\(([^)\s]+)(?:\s+"([^"]*)")?\)$/.exec(piece);
        if (link) {
          appendLink(parent, link[1], link[2], link[3], opts);
          continue;
        }
        for (const bit of piece.split(INLINE_EMPH)) {
          const emph = /^(\*\*|__)(.+)\1$/.exec(bit) || /^(\*|_)(.+)\1$/.exec(bit);
          if (emph) parent.append(el(emph[1].length === 2 ? 'strong' : 'em', null, emph[2]));
          else parent.append(document.createTextNode(bit));
        }
      }
    }
  }

  // conceptLink resolves a markdown link against the concept it sits in: a
  // bundle-relative path to a .md file, or to a path without an extension (an
  // OKF concept id). Anything else (other schemes, anchors, files of another
  // kind) answers null: the console cannot open it.
  function conceptLink(href, fromPath) {
    const clean = String(href).split('#')[0].trim();
    if (!clean || /^[a-z][a-z0-9+.-]*:/i.test(clean)) return null;
    const last = clean.replace(/\\/g, '/').split('/').pop();
    const ext = /\.[a-z0-9]+$/i.exec(last);
    if (ext && ext[0].toLowerCase() !== '.md') return null;
    const joined = clean.startsWith('/') ? clean : (fromPath ? fromPath.split('/').slice(0, -1).join('/') + '/' + clean : clean);
    const out = [];
    for (const seg of joined.replace(/\\/g, '/').split('/')) {
      if (!seg || seg === '.') continue;
      if (seg === '..') out.pop();
      else out.push(seg);
    }
    return out.join('/').replace(/\.md$/i, '');
  }

  function appendLink(parent, label, href, title, opts) {
    const target = opts.basePath !== undefined ? conceptLink(href, opts.basePath) : null;
    if (target) {
      const button = el('button', { type: 'button', class: 'link', onclick: () => opts.open(target) });
      inlineNodes(button, label, opts);
      parent.append(button);
      return;
    }
    if (/^(https?:|mailto:)/i.test(href)) {
      const a = el('a', { href, target: '_blank', rel: 'noopener noreferrer', title: title || undefined });
      inlineNodes(a, label, opts);
      parent.append(a);
      return;
    }
    inlineNodes(parent, label, opts);
    parent.append(el('span', { class: 'muted' }, ' (' + href + ')'));
  }

  function codeBlock(parent, code, lang) {
    const pre = el('pre', { class: 'code', 'data-lang': lang || undefined }, el('code', null, code));
    parent.append(pre);
  }

  // list reads one list from lines at i; nested lists are those indented
  // deeper than its first item. Answers the node and the index after it.
  function list(lines, i, opts) {
    const first = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/.exec(lines[i]);
    const base = first[1].length;
    const ordered = /\d/.test(first[2][0]);
    const node = el(ordered ? 'ol' : 'ul');
    let item = null;
    let text = [];
    let open = false;
    const close = () => {
      if (open && item) inlineNodes(item, text.join(' '), opts);
      open = false;
      text = [];
    };
    while (i < lines.length) {
      const m = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/.exec(lines[i]);
      if (m && m[1].length === base && /\d/.test(m[2][0]) === ordered) {
        close();
        item = el('li');
        node.append(item);
        text = [m[3]];
        open = true;
        i++;
        continue;
      }
      if (m && m[1].length > base && item) {
        close();
        const sub = list(lines, i, opts);
        item.append(sub.node);
        i = sub.next;
        continue;
      }
      if (!lines[i].trim()) {
        // A blank line ends the list unless an indented line follows.
        if (i + 1 < lines.length && /^\s+\S/.test(lines[i + 1])) {
          i++;
          continue;
        }
        break;
      }
      if (/^\s+\S/.test(lines[i]) && item) {
        text.push(lines[i].trim());
        open = true;
        i++;
        continue;
      }
      break;
    }
    close();
    return { node, next: i };
  }

  // markdown renders body into parent and answers its headings
  // [{level, id, text}] for the table of contents.
  function markdown(parent, body, opts) {
    const lines = String(body).replace(/\r\n?/g, '\n').split('\n');
    const headings = [];
    let para = [];
    let i = 0;
    const flush = () => {
      if (!para.length) return;
      const p = el('p');
      inlineNodes(p, para.join(' '), opts);
      parent.append(p);
      para = [];
    };
    while (i < lines.length) {
      const line = lines[i];
      const fence = /^\s{0,3}(`{3,}|~{3,})\s*([\w+#.-]*)\s*$/.exec(line);
      if (fence) {
        flush();
        const buf = [];
        i++;
        while (i < lines.length && !new RegExp('^\\s{0,3}' + fence[1][0] + '{' + fence[1].length + ',}\\s*$').test(lines[i])) buf.push(lines[i++]);
        i++;
        codeBlock(parent, buf.join('\n'), fence[2]);
        continue;
      }
      const h = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/.exec(line);
      if (h) {
        flush();
        const level = Math.min(h[1].length + 2, 6);
        const id = 'sec-' + (++ids);
        const heading = el('h' + level, { id, tabindex: '-1' });
        inlineNodes(heading, h[2], opts);
        parent.append(heading);
        headings.push({ level, id, text: heading.textContent });
        i++;
        continue;
      }
      if (/^\s{0,3}([-*_])(\s*\1){2,}\s*$/.test(line)) {
        flush();
        parent.append(el('hr'));
        i++;
        continue;
      }
      if (/^\s{0,3}>/.test(line)) {
        flush();
        const buf = [];
        while (i < lines.length && /^\s{0,3}>/.test(lines[i])) buf.push(lines[i++].replace(/^\s{0,3}> ?/, ''));
        const quote = el('blockquote');
        markdown(quote, buf.join('\n'), opts);
        parent.append(quote);
        continue;
      }
      if (/^\s*([-*+]|\d+[.)])\s+\S/.test(line)) {
        flush();
        const found = list(lines, i, opts);
        parent.append(found.node);
        i = found.next;
        continue;
      }
      if (!line.trim()) {
        flush();
        i++;
        continue;
      }
      para.push(line.trim());
      i++;
    }
    flush();
    return headings;
  }

  // toc is the table of contents of a rendered body: the headings as links.
  function toc(headings, titleId) {
    return el('nav', { class: 'toc', 'aria-labelledby': titleId },
      el('h3', { id: titleId }, 'On this page'),
      el('ol', null, ...headings.map((h) => el('li', { class: 'toc-l' + h.level },
        el('a', { href: '#' + h.id }, h.text)))));
  }

  /* ---------- frontmatter and files ---------- */

  // splitFile separates a concept's frontmatter block from its body; both
  // come from the content when the API has no field for them.
  function splitFile(view, content) {
    const raw = pick(view, 'frontmatter', 'Frontmatter');
    if (raw !== undefined) {
      const text = typeof raw === 'string' ? raw : JSON.stringify(raw, null, 2);
      return { frontmatter: text, body: content };
    }
    const match = /^\ufeff?---\r?\n([\s\S]*?)\r?\n---[ \t]*(?:\r?\n|$)/.exec(content);
    if (!match) return { frontmatter: '', body: content };
    return { frontmatter: match[1], body: content.slice(match[0].length) };
  }

  // frontmatterList renders the frontmatter block as a key/value list: a
  // top-level key and its scalar value, then every indented line beneath it
  // in monospace, in order and indented as written.
  function frontmatterList(raw) {
    const dl = el('dl', { class: 'doc-facts doc-facts-wide fm' });
    for (const line of raw.split('\n')) {
      if (!line.trim() || /^(#|---)/.test(line.trim())) continue;
      const top = /^([^\s:#][^:]*):(?:\s+(.*))?$/.exec(line);
      if (top) {
        dl.append(el('dt', { class: 'mono' }, top[1]), el('dd', { class: 'fm-value' }, top[2] || ''));
        continue;
      }
      if (!dl.lastElementChild) continue;
      const depth = line.match(/^ */)[0].length;
      dl.lastElementChild.append(el('div', { class: 'fm-line mono', 'data-depth': Math.min(Math.round(depth / 2), 6) }, line.trim()));
    }
    return dl;
  }

  // frontmatterValue is the scalar value of a top-level key of a frontmatter
  // block, with its quotes dropped; undefined when the key is absent.
  function frontmatterValue(raw, key) {
    for (const line of String(raw || '').split('\n')) {
      const top = /^([^\s:#][^:]*):(?:\s+(.*))?$/.exec(line);
      if (top && top[1] === key) return (top[2] || '').trim().replace(/^["'](.*)["']$/, '$1');
    }
    return undefined;
  }

  function docSection(title, ...body) {
    return el('section', { class: 'doc-section' }, el('h3', null, title), ...body);
  }

  function copyRow(text, node) {
    return el('div', { class: 'copy-row' }, node, copyButton(() => text));
  }

  /* ---------- navigation ---------- */

  function sections() {
    return SECTIONS.filter((s) => !state.restricted || !s.whole);
  }

  function isActive(id) {
    return state.section === id || (state.section === 'bundle' && id === 'browse');
  }

  function renderNav() {
    $('#nav').replaceChildren(...sections().map((s) => el('li', null, el('button', {
      type: 'button', class: 'nav-link', 'data-section': s.id,
      'aria-current': isActive(s.id) ? 'page' : undefined,
      onclick: () => navigate(s.id),
    }, s.label))));
  }

  // leaveEditor asks before an edited concept is left with unsaved changes.
  function leaveEditor() {
    if (!state.editing || !state.editing.dirty()) return true;
    return window.confirm('Discard your unsaved changes to ' + (state.editing.path || 'the new concept') + '?');
  }

  function navigate(section, opts = {}) {
    if (!leaveEditor()) return;
    if (section !== state.section) clearAlerts();
    if (opts.bundle !== undefined && opts.bundle !== state.bundle) {
      state.bundle = opts.bundle;
      state.filter = { prefix: '', deprecated: false };
      state.concept = null;
      state.refreshList = null;
    }
    state.editing = null;
    if (opts.path !== undefined) state.openPath = opts.path;
    state.section = section;
    const name = SECTIONS.find((s) => s.id === section);
    document.title = (name ? name.label : state.bundle) + ' · capsa admin';
    renderNav();
    render();
  }

  function render() {
    const ticket = ++renderTicket;
    const view = $('#view');
    view.replaceChildren();
    switch (state.section) {
      case 'browse': return renderBrowse(view);
      case 'bundle': return renderBundle(view, ticket);
      case 'search': return renderSearch(view);
      case 'tokens': return renderTokens(view);
      case 'queries': return renderQueries(view);
      case 'audit': return renderAudit(view);
      default: return undefined;
    }
  }

  /* ---------- gate ---------- */

  function showGate(message) {
    state.section = 'gate';
    state.restricted = false;
    state.status = null;
    document.title = 'capsa admin';
    document.querySelectorAll('dialog[open]').forEach((d) => d.close());
    clearAlerts();
    $('#rail').hidden = true;
    $('#view').hidden = true;
    $('#view').replaceChildren();
    const gate = $('#gate');
    gate.hidden = false;
    const region = $('#gate-alert');
    region.replaceChildren();
    if (message) alertNode(message.kind, message.text, message.detail, region);
    const input = $('#token');
    if (!message) input.value = '';
    input.focus();
  }

  function signOut() {
    writeToken('');
    state.health = null;
    state.stats = null;
    state.status = null;
    state.bundles = [];
    state.minted = null;
    state.concept = null;
    state.editing = null;
    showGate();
  }

  function sessionExpired() {
    writeToken('');
    showGate({ kind: 'warning', text: 'The instance no longer accepts the admin token. Sign in again.' });
  }

  function enterConsole() {
    $('#gate').hidden = true;
    $('#rail').hidden = false;
    $('#view').hidden = false;
  }

  // unlock validates the token and enters the console. The bundle listing is
  // the probe: every admin token may list, a restricted one its own bundles,
  // where statistics and logs answer 403 to it.
  async function unlock(token) {
    const button = $('#gate-submit');
    token = token.trim();
    button.disabled = true;
    button.textContent = 'Checking';
    try {
      await api('/bundles', { token });
      writeToken(token);
      enterConsole();
      navigate('browse');
      $('#view-title').focus();
    } catch (err) {
      const refused = err instanceof ApiError && (err.status === 401 || err.status === 403);
      showGate({
        kind: 'error',
        text: refused ? 'Invalid token or no admin scope.' : 'Could not check the token.',
        detail: err instanceof ApiError ? err.detail : String((err && err.message) || err),
      });
    } finally {
      button.disabled = false;
      button.textContent = 'Unlock';
    }
  }

  /* ---------- instance state: health, status, stats ---------- */

  async function loadHealth() {
    try {
      state.health = await request(HEALTH);
    } catch (err) {
      state.health = null;
      notify('warning', 'Health check: ' + ((err && err.detail) || (err && err.message) || 'failed'));
    }
    const version = $('#version');
    version.textContent = 'capsa ' + (state.health ? pick(state.health, 'version') || 'version unknown' : 'unreachable');
  }

  // loadStatus reads the configuration state (vector search, the episodes
  // waiting, the chunks with a stale vector). A 403 is the answer to a bundle-restricted
  // token, which then sees less.
  async function loadStatus() {
    try {
      state.status = await api('/status');
      state.restricted = false;
    } catch (err) {
      state.status = null;
      if (err instanceof ApiError && err.status === 403) {
        state.restricted = true;
      } else if (err instanceof ApiError && err.status === 401) {
        return;
      } else {
        fail(err, 'Loading the instance status');
      }
    }
    renderNav();
  }

  // loadStats reads the aggregates of the whole installation; a restricted
  // token gets nothing and no alert.
  async function loadStats() {
    if (state.restricted) {
      state.stats = null;
      return null;
    }
    try {
      state.stats = await api('/stats');
    } catch (err) {
      state.stats = null;
      if (!(err instanceof ApiError && err.status === 403)) fail(err, 'Loading statistics');
    }
    return state.stats;
  }

  async function ensureBundles() {
    if (state.bundles.length) return state.bundles;
    return refreshBundles();
  }

  // refreshBundles reads the listing again; on failure the old one stands.
  async function refreshBundles() {
    try {
      state.bundles = (await api('/bundles')) || [];
    } catch (err) {
      fail(err, 'Loading bundles');
    }
    return state.bundles;
  }

  function healthNode() {
    const status = state.health ? pick(state.health, 'status') : null;
    if (!state.health) return chip('unreachable', 'danger');
    return chip(status || 'unknown', status === 'ok' ? 'ok' : 'warn');
  }

  // contentNode says how the stored content sits: capsa stores plaintext and
  // seals nothing, so there is no count to show and no state to leave —
  // the cells beside it carry the two backlogs (chunks waiting for a
  // vector, episodes waiting for an agent).
  function contentNode(status) {
    if (!status) {
      return el('span', null, chip(state.restricted ? 'restricted' : 'unknown', 'warn'),
        el('small', null, state.restricted ? 'needs an unrestricted admin token' : 'status unavailable'));
    }
    return el('span', null, chip('plaintext', 'ok'), el('small', null, 'stored in the clear: capsa seals nothing'));
  }

  function searchNode(status) {
    if (!status) return el('span', { class: 'muted' }, '—');
    return pick(status, 'embeddings')
      ? el('span', null, chip('vector', 'ok'), el('small', null, 'semantic search'))
      : el('span', null, chip('full-text only', 'warn'), el('small', null, 'no embeddings endpoint'));
  }

  // waitingNode is how many episodes wait in the consolidation queue, over
  // every bundle: a backlog a person may want to clear by hand.
  function waitingNode(status) {
    if (!status) return el('span', { class: 'muted' }, '—');
    const waiting = Number(pick(status, 'episodes_waiting')) || 0;
    if (waiting === 0) return '0';
    return el('span', null, chip(int.format(waiting), 'warn'), el('small', null, 'memory_remember notes no agent consolidated yet'));
  }

  function renderTally(node, bundles) {
    const sum = (key) => bundles.reduce((n, b) => n + (Number(pick(b, key)) || 0), 0);
    const pending = sum('pending_chunks');
    const item = (term, value) => el('div', null, el('dt', null, term), el('dd', null, value));
    node.replaceChildren(
      item('Status', healthNode()),
      item('Version', state.health ? pick(state.health, 'version') || '—' : '—'),
      item('Content', contentNode(state.status)),
      item('Search', searchNode(state.status)),
      item('Bundles', fmtInt(bundles.length)),
      item('Concepts', fmtInt(sum('concepts'))),
      item('Pending chunks', pending > 0 ? chip(int.format(pending), 'warn') : '0'),
      item('Episodes waiting', waitingNode(state.status)),
      item('Tokens', state.stats ? fmtInt(pick(state.stats, 'tokens')) : el('span', { class: 'muted' }, '—')),
    );
  }

  /* ---------- browse: the instance at a glance and its bundles ---------- */

  function bundlesTable(container, bundles, opts = {}) {
    if (!bundles.length) {
      container.append(emptyNode('No bundles yet. Create the first one here, or import one with capsa import.',
        el('button', { type: 'button', class: 'link', onclick: () => $('#nb-slug').focus() }, 'New bundle')));
      return;
    }
    const columns = [
      { label: 'Slug' }, { label: 'Title' }, { label: 'Description' },
      { label: 'Concepts', num: true }, { label: 'Pending chunks', num: true }, { label: 'OKF' },
    ];
    if (opts.deletable) columns.push({ label: 'Actions', actions: true, nowrap: true });
    const rows = bundles.map((b) => {
      const slug = pick(b, 'slug') || '';
      const pending = Number(pick(b, 'pending_chunks')) || 0;
      const cells = [
        el('button', { type: 'button', class: 'link mono', onclick: () => navigate('bundle', { bundle: slug }) }, slug),
        pick(b, 'title') || el('span', { class: 'muted' }, '—'),
        pick(b, 'description') || el('span', { class: 'muted' }, '—'),
        fmtInt(pick(b, 'concepts')),
        pending > 0 ? chip(int.format(pending), 'warn') : '0',
        el('span', { class: 'mono' }, pick(b, 'okf_version') || '—'),
      ];
      if (opts.deletable) {
        cells.push(el('button', { type: 'button', class: 'btn btn-quiet', onclick: (e) => deleteBundleDialog(e.currentTarget, b) }, 'Delete'));
      }
      return cells;
    });
    container.append(table(columns, rows, 'bundles-table'));
  }

  function queryStatsTable(container, rows) {
    if (!rows.length) {
      container.append(emptyNode('No searches logged yet.'));
      return;
    }
    container.append(table([
      { label: 'Tool' }, { label: 'Calls', num: true }, { label: 'Vector calls', num: true },
      { label: 'Avg latency', num: true }, { label: 'Avg results', num: true }, { label: 'Last used' },
    ], rows.map((q) => [
      el('span', { class: 'mono' }, pick(q, 'Tool', 'tool') || '—'),
      fmtInt(pick(q, 'Calls', 'calls')),
      fmtInt(pick(q, 'VectorCalls', 'vector_calls')),
      fmtNum(pick(q, 'AvgLatencyMs', 'avg_latency_ms')) + ' ms',
      fmtNum(pick(q, 'AvgResults', 'avg_results'), 2),
      timeNode(pick(q, 'LastUsedAt', 'last_used_at')),
    ])));
  }

  async function renderBrowse(view) {
    view.append(pageHead('Browse', 'Is it healthy, and what is in it.', [refreshButton()]));
    const tally = el('dl', { class: 'tally', 'aria-label': 'Instance at a glance' });
    const formBody = el('div', { class: 'zone-body' });
    const list = el('div', { class: 'zone-body', id: 'bundle-list' });
    view.append(tally,
      zone('New bundle', 'An empty bundle; agents and the CLI fill it', formBody),
      zone('All bundles', '', list));
    tally.append(loadingNode('Loading the status'));
    newBundleForm(formBody);
    await Promise.all([loadHealth(), refreshBundles()]);
    await loadStatus();
    await loadStats();
    renderTally(tally, state.bundles);
    bundlesTable(list, state.bundles, { deletable: true });
  }

  /* ---------- bundles ---------- */

  function newBundleForm(container) {
    const slug = el('input', {
      id: 'nb-slug', type: 'text', class: 'mono', required: true, maxlength: 100,
      // The pattern compiles under the v flag, where "-" must be escaped.
      pattern: '[a-z0-9_\\-]+', autocomplete: 'off', spellcheck: 'false',
    });
    const title = el('input', { id: 'nb-title', type: 'text', maxlength: 200, autocomplete: 'off' });
    const description = el('input', { id: 'nb-desc', type: 'text', maxlength: 500, autocomplete: 'off' });
    const button = el('button', { type: 'submit', class: 'btn btn-primary' }, 'Create bundle');
    const form = el('form', { class: 'form-grid' },
      field('nb-slug', 'Slug', slug, 'Lowercase letters, digits, - and _. It names the bundle in every URL.'),
      field('nb-title', 'Title', title, 'Optional; defaults to the slug.'),
      field('nb-desc', 'Description', description),
      el('div', { class: 'form-actions' }, button));
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      if (!form.reportValidity()) return;
      button.disabled = true;
      button.textContent = 'Creating';
      try {
        const created = await api('/bundles', {
          method: 'POST', body: { slug: slug.value.trim(), title: title.value.trim(), description: description.value.trim() },
        });
        notify('notice', 'Created bundle ' + (pick(created, 'slug') || slug.value.trim()) + '.');
        render();
      } catch (err) {
        fail(err, 'Create bundle');
      } finally {
        button.disabled = false;
        button.textContent = 'Create bundle';
      }
    });
    container.replaceChildren(form);
  }

  function deleteBundleDialog(trigger, bundle) {
    const slug = pick(bundle, 'slug') || '';
    const title = pick(bundle, 'title') || slug;
    confirmDialog({
      trigger,
      title: 'Delete bundle',
      lead: 'Delete “' + title + '” (' + slug + ') with every concept, chunk, episode and version in it? This cannot be undone.',
      require: slug,
      confirmLabel: 'Delete bundle',
      danger: true,
      action: async () => {
        await api('/bundles/' + enc(slug), { method: 'DELETE' });
        notify('notice', 'Deleted bundle ' + slug + '.');
        render();
      },
    });
  }

  function findBundle(slug) {
    return state.bundles.find((b) => pick(b, 'slug') === slug);
  }

  function bundleSlug(id) {
    const found = state.bundles.find((b) => pick(b, 'id') === id);
    return found ? pick(found, 'slug') : String(id).slice(0, 8);
  }

  /* ---------- bundle detail: the finding-aid layout ---------- */

  function renderConceptList(container, concepts, docPane) {
    if (!concepts.length) {
      container.replaceChildren(emptyNode('No concepts under this prefix.',
        state.filter.deprecated ? null : 'Deprecated concepts and tasks outside open appear with the toggle on.'));
      return;
    }
    const withUpdated = concepts.some((c) => has(c, 'UpdatedAt', 'updated_at'));
    // A compact catalogue row: the path with its type and version beneath,
    // the status, and when it changed. Five columns do not fit the pane.
    const columns = [{ label: 'Path' }, { label: 'Status' }];
    if (withUpdated) columns.push({ label: 'Updated', nowrap: true });
    const rows = concepts.map((c) => {
      const path = pick(c, 'Path', 'path') || '';
      const open = Boolean(state.concept && pick(state.concept, 'path') === path)
        || (Boolean(state.editing) && state.editing.path === path);
      const parts = path.split('/');
      const leaf = parts.pop();
      const segments = parts.map((seg) => el('span', { class: 'path-seg path-dir' }, seg + '/'));
      segments.push(el('span', { class: 'path-seg path-leaf' }, leaf));
      const cells = [
        el('button', {
          type: 'button', class: 'path', 'aria-current': open ? 'true' : undefined,
          onclick: () => openConcept(docPane, path),
        }, ...segments,
        el('span', { class: 'path-sub' }, (pick(c, 'Type', 'type') || 'untyped') + ' · v' + fmtInt(pick(c, 'Version', 'version')))),
        statusChip(pick(c, 'Status', 'status'), pick(c, 'Type', 'type')),
      ];
      if (withUpdated) cells.push(timeNode(pick(c, 'UpdatedAt', 'updated_at'), true));
      return { path, open, cells };
    });
    const node = table(columns, rows.map((r) => r.cells), 'list-table');
    node.querySelectorAll('tbody tr').forEach((tr, i) => {
      tr.dataset.path = rows[i].path;
      tr.classList.toggle('is-open', rows[i].open);
    });
    container.replaceChildren(node);
  }

  async function loadConcepts(zoneEl, docPane) {
    const slug = state.bundle;
    const titleId = 'concepts-title';
    const note = el('p', { class: 'zone-sub', role: 'status' });
    const prefixInput = el('input', {
      id: 'prefix', type: 'search', class: 'mono', placeholder: 'e.g. howto/', autocomplete: 'off', spellcheck: 'false',
      value: state.filter.prefix, 'aria-describedby': 'prefix-help',
    });
    const deprecated = el('input', { type: 'checkbox', checked: state.filter.deprecated });
    const add = el('button', { type: 'button', class: 'btn', onclick: () => openEditor(docPane, null) }, icon('i-plus'), 'New concept');
    const list = el('div');
    const fetchList = async () => {
      const query = new URLSearchParams();
      if (state.filter.prefix) query.set('prefix', state.filter.prefix);
      if (state.filter.deprecated) query.set('include_deprecated', 'true');
      const suffix = query.toString() ? '?' + query.toString() : '';
      const data = await fetchInto(list, 'concepts', 'Loading concepts',
        () => api('/bundles/' + enc(slug) + '/concepts' + suffix), fetchList);
      if (!data) return;
      const all = pick(data, 'concepts') || [];
      const shown = all.slice(0, MAX_CONCEPTS);
      note.textContent = all.length > MAX_CONCEPTS
        ? 'Showing the first ' + MAX_CONCEPTS + ' of ' + all.length + ' concepts; narrow the prefix to see the rest.'
        : all.length + (all.length === 1 ? ' concept.' : ' concepts.');
      renderConceptList(list, shown, docPane);
    };
    state.refreshList = fetchList;
    prefixInput.addEventListener('input', debounce(() => {
      state.filter.prefix = prefixInput.value.trim();
      fetchList();
    }, 250));
    deprecated.addEventListener('change', () => {
      state.filter.deprecated = deprecated.checked;
      fetchList();
    });
    zoneEl.replaceChildren(
      zoneHead(titleId, 'Concepts', note),
      el('div', { class: 'filter' },
        el('div', { class: 'filter-row' },
          el('div', { class: 'field' },
            el('label', { for: 'prefix' }, 'Prefix'),
            el('div', { class: 'search' }, icon('i-search'), prefixInput),
            el('p', { class: 'help', id: 'prefix-help' }, 'Filters as you type; paths start with the prefix.')),
          // The switch lists everything that is not current knowledge:
          // deprecated concepts, and tasks whose status is not open.
          el('label', { class: 'check' }, deprecated, 'Include not current: deprecated, and tasks that are not open')),
        el('div', { class: 'filter-row filter-row-end' }, add)),
      list);
    zoneEl.setAttribute('aria-labelledby', titleId);
    await fetchList();
    if (state.openPath) {
      const path = state.openPath;
      state.openPath = '';
      await openConcept(docPane, path);
    } else if (state.concept && pick(state.concept, 'bundle') === slug) {
      renderDoc(docPane, state.concept);
    } else {
      renderDocPlaceholder(docPane);
    }
  }

  function renderDocPlaceholder(pane) {
    state.editing = null;
    pane.replaceChildren(el('div', { class: 'doc-placeholder' },
      el('p', null, 'Choose a concept from the list to read it here.'),
      el('button', { type: 'button', class: 'btn', onclick: () => openEditor(pane, null) }, icon('i-plus'), 'New concept')));
  }

  async function openConcept(docPane, path) {
    if (!leaveEditor()) return;
    const url = '/bundles/' + enc(state.bundle) + '/concepts/' + encPath(path);
    const view = await fetchInto(docPane, 'concept', 'Loading concept', () => api(url), () => openConcept(docPane, path));
    if (!view) return;
    state.concept = view;
    state.reader = 'read';
    renderDoc(docPane, view);
    const heading = docPane.querySelector('.doc-title');
    if (heading) heading.focus();
    markOpen(path);
  }

  function markOpen(path) {
    document.querySelectorAll('.list-table tbody tr').forEach((tr) => {
      const open = tr.dataset.path === path;
      tr.classList.toggle('is-open', open);
      const button = tr.querySelector('.path');
      if (button) button.setAttribute('aria-current', open ? 'true' : 'false');
    });
  }

  // readerPane is the body of a concept as the reader or as the raw file.
  function readerPane(content, view, path, pane) {
    const { body } = splitFile(view, content);
    const zone = el('div', { class: 'doc-body' });
    if (state.reader === 'raw') {
      zone.append(copyRow(content, el('pre', { class: 'raw' }, content)));
      return zone;
    }
    const rendered = el('div', { class: 'reader' });
    const headings = markdown(rendered, body, { basePath: path, open: (target) => openConcept(pane, target) });
    // Two headings or more earn a table of contents beside the text.
    if (headings.length >= 2) zone.append(el('div', { class: 'reader-grid' }, toc(headings, 'toc-' + (++ids)), rendered));
    else zone.append(rendered);
    return zone;
  }

  // renderDoc is the concept reader: what it is, its frontmatter, its body.
  function renderDoc(pane, view) {
    state.editing = null;
    const path = pick(view, 'path') || '';
    const content = pick(view, 'content') || '';
    const { frontmatter } = splitFile(view, content);
    const neighbors = pick(view, 'neighbors') || [];
    // The parsed facts the frontmatter list does not spell out; description
    // and tags are read off the list itself.
    const facts = [];
    const fact = (term, value) => {
      if (value) facts.push(el('dt', null, term), el('dd', null, value));
    };
    fact('Superseded by', pick(view, 'superseded_by'));
    fact('Stale after', pick(view, 'stale_after') ? timeNode(pick(view, 'stale_after')) : null);
    // The two types with a meaning: a task in progress is claimed under a
    // lease (the lease itself is not in the concept view); a skill's name is
    // its address, the frontmatter key skill_get and skill_put take.
    const type = pick(view, 'type') || '';
    const rawStatus = pick(view, 'status') || '';
    if (type === 'Task' && rawStatus === 'in_progress') {
      fact('Lease', 'claimed; the server returns the task to open when the lease runs out (CAPSA_TASK_LEASE_SECONDS, 900 s by default)');
    }
    if (type === 'Skill') fact('Skill name', frontmatterValue(frontmatter, 'name'));
    // The episodes a concept was written from (x-capsa-derived-from): the
    // provenance of a consolidation, read off the file.
    const derived = derivedFrom(frontmatter);
    if (derived.length) fact('Derived from episodes', derived.join(', '));
    const links = neighbors.map((n) => {
      const nPath = pick(n, 'Path', 'path') || '';
      const out = pick(n, 'Out', 'out');
      const direction = out === undefined ? '' : out ? ' · outgoing' : ' · incoming';
      return el('li', null,
        el('button', { type: 'button', class: 'link', onclick: () => openConcept(pane, nPath) }, nPath),
        el('span', { class: 'muted' }, ' ' + (pick(n, 'Kind', 'kind') || 'link') + direction));
    });
    const read = el('button', {
      type: 'button', class: 'seg-btn', 'aria-pressed': state.reader === 'read' ? 'true' : 'false',
      onclick: () => { state.reader = 'read'; renderDoc(pane, view); },
    }, 'Reader');
    const raw = el('button', {
      type: 'button', class: 'seg-btn', 'aria-pressed': state.reader === 'raw' ? 'true' : 'false',
      onclick: () => { state.reader = 'raw'; renderDoc(pane, view); },
    }, 'Raw file');
    const edit = el('button', { type: 'button', class: 'btn', onclick: () => openEditor(pane, view) }, icon('i-edit'), 'Edit');
    pane.replaceChildren(el('article', { class: 'doc' },
      el('header', { class: 'doc-head' },
        el('p', { class: 'doc-path' }, path),
        el('h2', { class: 'doc-title', tabindex: '-1' }, pick(view, 'title') || pathLeaf(path)),
        el('div', { class: 'doc-meta' },
          chip(type || 'concept'),
          statusChip(rawStatus, type),
          pick(view, 'stale') === true ? chip('stale', 'warn') : null,
          el('span', null, 'trust tier ' + (pick(view, 'trust_tier') || '—')),
          el('span', null, 'version ' + fmtInt(pick(view, 'version')))),
        el('div', { class: 'doc-tools' },
          el('div', { class: 'seg', role: 'group', 'aria-label': 'Show the concept as' }, read, raw),
          edit,
          copyButton(() => content, 'Copy file'))),
      facts.length ? el('dl', { class: 'doc-facts' }, ...facts) : null,
      frontmatter.trim() ? docSection('Frontmatter', frontmatterList(frontmatter)) : null,
      docSection(state.reader === 'raw' ? 'File' : 'Content', readerPane(content, view, path, pane)),
      links.length ? docSection('Neighbors', el('ul', { class: 'neighbors' }, ...links)) : null));
  }

  /* ---------- editor ---------- */

  // openEditor shows the concept as a file to edit and save as a new version,
  // or (view null) a new concept. The save carries the version the editor
  // opened; the API answers 409 when the concept moved on since.
  function openEditor(pane, view) {
    const slug = state.bundle;
    const isNew = !view;
    const path = view ? pick(view, 'path') || '' : '';
    const version = view ? Number(pick(view, 'version')) || 0 : 0;
    const content = view ? pick(view, 'content') || '' : NEW_CONCEPT;
    const errors = el('div', { class: 'alerts', role: 'alert' });
    const title = el('h2', { class: 'doc-title', tabindex: '-1' }, isNew ? 'New concept' : 'Edit ' + pathLeaf(path));
    const area = el('textarea', {
      id: 'edit-content', class: 'editor', required: true, spellcheck: 'false', autocomplete: 'off',
      'aria-describedby': 'edit-help',
    });
    area.value = content;
    const note = el('p', { class: 'help', id: 'edit-note' },
      isNew ? 'Creates the concept at the path you give.' : 'Saving stores version ' + (version + 1) + '; version ' + version + ' stays in the history.');
    const save = el('button', { type: 'submit', class: 'btn btn-primary' }, isNew ? 'Create concept' : 'Save');
    const cancel = el('button', { type: 'button', class: 'btn' }, 'Cancel');
    let pathInput = null;
    let pathField = null;
    if (isNew) {
      pathInput = el('input', {
        id: 'edit-path', type: 'text', class: 'mono', required: true, maxlength: 500, value: '',
        autocomplete: 'off', spellcheck: 'false', placeholder: 'howto/deploy',
      });
      pathField = field('edit-path', 'Concept path', pathInput, 'Bundle-relative, without .md: howto/deploy.');
    }
    const form = el('form', { class: 'doc editor' },
      el('header', { class: 'doc-head' },
        el('p', { class: 'doc-path' }, isNew ? 'in ' + slug : path),
        title,
        pathField),
      el('div', { class: 'field' },
        el('label', { for: 'edit-content' }, 'The whole file'),
        area,
        el('p', { class: 'help', id: 'edit-help' }, 'YAML frontmatter with a non-empty type, then markdown. Ctrl+S saves.')),
      errors,
      el('div', { class: 'form-actions' }, save, cancel, note));
    const original = content;
    state.editing = {
      path: isNew ? '' : path,
      dirty: () => area.value !== original || (isNew && pathInput.value.trim() !== ''),
    };
    let busy = false;

    const target = () => (isNew
      ? pathInput.value.trim().replace(/\\/g, '/').replace(/\.md$/i, '').replace(/^\/+|\/+$/g, '')
      : path);

    const put = async (body, label) => {
      const res = await api('/bundles/' + enc(slug) + '/concepts/' + encPath(target()), { method: 'PUT', body });
      state.editing = null;
      notify('notice', label + ' ' + (pick(res, 'path') || target()) + ' as version ' + fmtInt(pick(res, 'version')) + '.');
      if (state.refreshList) await state.refreshList();
      markOpen(pick(res, 'path') || target());
      return openConcept(pane, pick(res, 'path') || target());
    };

    // conflict offers the two ways out of a 409: the stored version, or
    // the editor's text over it (the stored version stays in the history).
    // Each asks once, in its own dialog; the editor is closed before the
    // action runs so the unsaved-changes guard does not ask again.
    const conflict = (err) => {
      const reload = el('button', { type: 'button', class: 'btn', onclick: () => confirmDialog({
        trigger: reload, title: 'Load the stored version', danger: true, confirmLabel: 'Discard my edits',
        lead: 'Your text in the editor is replaced by what is stored now. Copy anything you want to keep first.',
        action: () => {
          state.editing = null;
          return openConcept(pane, target());
        },
      }) }, 'Load the stored version');
      const overwrite = el('button', { type: 'button', class: 'btn', onclick: () => confirmDialog({
        trigger: overwrite, title: 'Overwrite anyway', confirmLabel: 'Overwrite',
        lead: 'Your text replaces the stored version as a new version. The version that changed meanwhile stays in the history.',
        action: () => put({ content: area.value }, 'Overwrote'),
      }) }, 'Overwrite anyway');
      alertNode('warning', 'The concept changed while you edited it.', err.detail, errors, [reload, overwrite]);
    };

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      if (busy || !form.reportValidity()) return;
      busy = true;
      save.disabled = true;
      save.textContent = 'Saving';
      errors.replaceChildren();
      try {
        await put({ content: area.value, expected_version: version }, isNew ? 'Created' : 'Saved');
      } catch (err) {
        if (err instanceof ApiError && err.status === 409) conflict(err);
        else fail(err, isNew ? 'Create concept' : 'Save concept', errors);
      } finally {
        busy = false;
        save.disabled = false;
        save.textContent = isNew ? 'Create concept' : 'Save';
      }
    });
    form.addEventListener('keydown', (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key === 's') {
        e.preventDefault();
        form.requestSubmit();
      }
    });
    cancel.addEventListener('click', () => {
      if (!leaveEditor()) return;
      if (isNew) renderDocPlaceholder(pane);
      else renderDoc(pane, view);
    });
    // A path with a reserved or escaping segment is refused by the API; the
    // editor says so before the request.
    pane.replaceChildren(form);
    (isNew ? pathInput : area).focus();
  }

  /* ---------- episodes ---------- */

  // OUTCOMES is what a mark can say, in the words the console and the tools
  // share, with a line of help for a person deciding, and what else the
  // outcome names.
  const OUTCOMES = [
    { value: 'noop', label: 'Nothing to add', input: null, help: 'noise, or what a concept says already: the note stays, listed as noop' },
    { value: 'applied', label: 'Concepts written', input: 'Concept paths', help: 'the concepts written for these episodes, their paths separated by commas' },
    { value: 'review', label: 'Needs a review', input: 'Review task', help: 'the path of the task that holds them' },
  ];

  // episodeStateChip is an episode's place: waiting in the queue, or how it
  // left it. The colour is a second signal only.
  function episodeStateChip(episode) {
    const outcome = pick(episode, 'outcome') || '';
    if (!outcome) return chip('waiting', 'warn');
    return chip(outcome, outcome === 'applied' ? 'ok' : outcome === 'review' ? 'warn' : '');
  }

  // derivedFrom reads the episode ids a concept's x-capsa-derived-from
  // names: a flow list on the key's line, or the item lines under it.
  function derivedFrom(raw) {
    const lines = String(raw || '').split('\n');
    for (let i = 0; i < lines.length; i++) {
      const m = /^x-capsa-derived-from:(.*)$/.exec(lines[i]);
      if (!m) continue;
      const ids = m[1].match(/\d+/g) || [];
      if (ids.length) return ids;
      for (let j = i + 1; j < lines.length && /^\s+-\s*/.test(lines[j]); j++) {
        const id = /\d+/.exec(lines[j]);
        if (id) ids.push(id[0]);
      }
      return ids;
    }
    return [];
  }

  // markBar is how a person clears the queue: the waiting episodes ticked in
  // the table, an outcome, and what the outcome names. One question per
  // decision: the console's dialog asks before the mark, and the answer is
  // an alert with the counts.
  function markBar(zoneEl, checkboxes) {
    const outcome = el('select', { id: 'episodes-outcome' }, ...OUTCOMES.map((o) => el('option', { value: o.value }, o.label)));
    const help = el('p', { class: 'help', id: 'episodes-outcome-help' }, OUTCOMES[0].help);
    const names = el('input', { id: 'episodes-names', type: 'text', class: 'mono', autocomplete: 'off', spellcheck: 'false',
      placeholder: 'notes/deploy, runbooks/rollback' });
    const namesLabel = el('label', { for: 'episodes-names' }, 'Concept paths');
    const namesField = el('div', { class: 'field' }, namesLabel, names);
    const count = el('span', { class: 'muted' }, '0 selected');
    const mark = el('button', { type: 'button', class: 'btn', disabled: true }, 'Mark selected');
    const ticked = () => checkboxes.filter((c) => c.checked);
    const current = () => OUTCOMES.find((o) => o.value === outcome.value) || OUTCOMES[0];
    const sync = () => {
      help.textContent = current().help;
      namesLabel.textContent = current().input || '';
      namesField.hidden = !current().input;
    };
    const update = () => {
      count.textContent = int.format(ticked().length) + ' selected';
      mark.disabled = ticked().length === 0;
    };
    checkboxes.forEach((c) => c.addEventListener('change', update));
    outcome.addEventListener('change', sync);
    const all = el('button', { type: 'button', class: 'btn btn-quiet', onclick: () => {
      const on = ticked().length !== checkboxes.length;
      checkboxes.forEach((c) => { c.checked = on; });
      update();
    } }, 'Select all waiting');
    mark.addEventListener('click', () => {
      const ids = ticked().map((c) => Number(c.dataset.id));
      const chosen = current();
      const written = names.value.split(',').map((p) => p.trim()).filter(Boolean);
      const lead = chosen.value === 'noop'
        ? 'They leave the queue and are listed as noop. The notes stay, and nothing else changes.'
        : chosen.value === 'applied'
          ? 'They leave the queue, listed as applied with the concepts named.'
          : 'They leave the queue, listed as review with the task named.';
      confirmDialog({
        trigger: mark, title: 'Mark ' + int.format(ids.length) + ' episodes', confirmLabel: 'Mark', lead,
        action: async () => {
          const out = await api('/bundles/' + enc(state.bundle) + '/episodes/consolidate', {
            method: 'POST',
            body: { episodes: ids, outcome: chosen.value, paths: chosen.value === 'applied' ? written : [], task: chosen.value === 'review' ? names.value.trim() : '' },
          });
          const already = (pick(out, 'already') || []).length;
          alertNode('notice', 'Marked ' + int.format((pick(out, 'marked') || []).length) + ' episodes as ' + chosen.value + '.',
            already ? int.format(already) + ' were consolidated already.' : int.format(pick(out, 'remaining')) + ' still waiting.', mainAlerts());
          loadEpisodes(zoneEl);
        },
      });
    });
    sync();
    update();
    outcome.setAttribute('aria-describedby', 'episodes-outcome-help');
    return el('div', { class: 'episodes-tools', role: 'group', 'aria-label': 'Mark waiting episodes' },
      field('episodes-outcome', 'Outcome', outcome), namesField,
      el('div', { class: 'field' }, count, el('div', { class: 'head-actions' }, all, mark)),
      help);
  }

  // loadEpisodes is the bundle's episode log: the newest notes, each with
  // its state and the concepts that cite it, and how many still wait.
  async function loadEpisodes(zoneEl) {
    const slug = state.bundle;
    const body = el('div', { class: 'zone-body' });
    const sub = el('p', { class: 'zone-sub' }, 'Raw memories, the newest ' + EPISODE_LIMIT);
    zoneEl.replaceChildren(zoneHead('episodes-title', 'Episodes', sub), body);
    zoneEl.setAttribute('aria-labelledby', 'episodes-title');
    const data = await fetchInto(body, 'episodes', 'Loading episodes',
      () => api('/bundles/' + enc(slug) + '/episodes?limit=' + EPISODE_LIMIT), () => loadEpisodes(zoneEl));
    if (!data) return;
    const episodes = pick(data, 'episodes') || [];
    const waiting = Number(pick(data, 'remaining')) || 0;
    sub.textContent = 'Raw memories, the newest ' + EPISODE_LIMIT + ' · ' + int.format(waiting) + ' waiting in the queue';
    if (!episodes.length) {
      body.append(emptyNode('No episodes yet. Agents add them through memory_remember; an agent consolidates them through memory_inbox.'));
      return;
    }
    const waitingBoxes = [];
    const rows = episodes.map((ep) => {
      const id = pick(ep, 'id');
      const cited = pick(ep, 'cited_by') || [];
      let box = null;
      if (!pick(ep, 'outcome')) {
        box = el('input', { type: 'checkbox', 'aria-label': 'Select episode ' + fmtInt(id) });
        box.dataset.id = String(id);
        waitingBoxes.push(box);
      }
      return [
        box || '',
        fmtInt(id),
        timeNode(pick(ep, 'happened_at')),
        el('span', { class: 'mono' }, pick(ep, 'actor') || '—'),
        el('div', { class: 'pre-cell' }, pick(ep, 'content') || ''),
        el('span', { class: 'nowrap' }, episodeStateChip(ep)),
        cited.length
          ? el('span', { class: 'cited-by' }, ...cited.map((conceptPath, i) => [i ? ', ' : null,
            el('button', { type: 'button', class: 'link mono', onclick: () => openConcept($('.viewer-doc'), conceptPath) }, conceptPath)]))
          : el('span', { class: 'muted' }, '—'),
      ];
    });
    if (waitingBoxes.length) body.append(markBar(zoneEl, waitingBoxes));
    body.append(table([
      { label: 'Mark', nowrap: true }, { label: '#', num: true }, { label: 'Happened' }, { label: 'Actor' },
      { label: 'Content' }, { label: 'State' }, { label: 'Cited by' },
    ], rows));
  }

  async function renderBundle(view, ticket) {
    const slug = state.bundle;
    view.append(
      el('nav', { class: 'crumbs', 'aria-label': 'Breadcrumb' },
        el('button', { type: 'button', class: 'link', onclick: () => navigate('browse') }, 'Browse'),
        el('span', { class: 'sep', 'aria-hidden': 'true' }, '›'),
        el('span', { class: 'mono' }, slug)),
      pageHead(slug, '', [refreshButton()]));
    const listZone = el('section', { class: 'zone' });
    const docPane = el('div', { class: 'viewer-doc' });
    const episodesZone = el('section', { class: 'zone' });
    view.append(el('div', { class: 'viewer' }, listZone, docPane), episodesZone);
    docPane.replaceChildren(loadingNode('Loading the bundle'));
    await ensureBundles();
    if (ticket !== renderTicket) return;
    const info = findBundle(slug);
    if (info) {
      $('#view-title').textContent = pick(info, 'title') || slug;
      $('.page-head .lede').textContent = [
        pick(info, 'description'),
        int.format(Number(pick(info, 'concepts')) || 0) + ' concepts',
        int.format(Number(pick(info, 'pending_chunks')) || 0) + ' pending chunks',
        'OKF ' + (pick(info, 'okf_version') || '—'),
      ].filter(Boolean).join(' · ');
    }
    await Promise.all([loadConcepts(listZone, docPane), loadEpisodes(episodesZone)]);
  }

  /* ---------- search preview ---------- */

  // openHit opens a hit's concept in the bundle viewer.
  function openHit(bundle, path) {
    state.reader = 'read';
    if (bundle === state.bundle && state.section === 'bundle') {
      openConcept($('.viewer-doc'), path);
      return;
    }
    navigate('bundle', { bundle, path });
  }

  function hitNode(hit) {
    const path = pick(hit, 'path') || '';
    const bundle = pick(hit, 'bundle') || '';
    const meta = el('p', { class: 'hit-meta' },
      chip(pick(hit, 'type') || 'concept'),
      statusChip(pick(hit, 'status'), pick(hit, 'type')),
      el('span', null, 'trust tier ' + (pick(hit, 'trust_tier') || '—')),
      el('span', null, 'version ' + fmtInt(pick(hit, 'version'))),
      pick(hit, 'stale') === true ? chip('stale', 'warn') : null);
    return el('article', { class: 'hit' },
      el('p', { class: 'hit-score' }, el('span', { class: 'num' }, fmtNum(pick(hit, 'score'), 3)), el('span', { class: 'hit-score-label' }, 'score')),
      el('div', { class: 'hit-main' },
        el('p', { class: 'hit-path' },
          el('button', { type: 'button', class: 'link mono', onclick: () => openHit(bundle, path) }, bundle + '/' + path)),
        el('h3', { class: 'hit-title' }, pick(hit, 'title') || pathLeaf(path)),
        meta,
        pick(hit, 'heading') ? el('p', { class: 'hit-heading' }, pick(hit, 'heading')) : null,
        el('p', { class: 'hit-text' }, pick(hit, 'text') || ''),
        pick(hit, 'description') ? el('p', { class: 'hit-desc muted' }, pick(hit, 'description')) : null));
  }

  // resultHead summarises a search answer the way an agent reads it first.
  function resultHead(result) {
    const mode = pick(result, 'mode') || '—';
    const hits = pick(result, 'hits') || [];
    const head = el('div', { class: 'result-head' },
      el('div', { class: 'result-modes' },
        chip('mode ' + mode, mode === 'fts' ? 'warn' : 'ok'),
        pick(result, 'reranker') ? chip('reranker ' + pick(result, 'reranker')) : null,
        el('span', { class: 'muted' }, hits.length + (hits.length === 1 ? ' hit' : ' hits'))),
      pick(result, 'fallback_reason')
        ? alertInline('The answer came from a fallback.', pick(result, 'fallback_reason'))
        : null,
      pick(result, 'low_confidence') === true
        ? alertInline('Low confidence: read the chunks before trusting them.', 'No strong hit, or the two best are too close to call.')
        : null);
    return head;
  }

  function alertInline(message, detail) {
    return el('p', { class: 'alert-inline' }, icon('i-alert'), el('strong', null, message), ' ', el('span', { class: 'muted' }, detail || ''));
  }

  async function runSearch(container, params) {
    const query = new URLSearchParams({ q: params.q, limit: String(params.limit) });
    if (params.bundle) query.set('bundle', params.bundle);
    const result = await fetchInto(container, 'search', 'Searching',
      () => api('/search?' + query.toString()), () => runSearch(container, params));
    if (!result) return;
    const hits = pick(result, 'hits') || [];
    container.append(resultHead(result));
    if (!hits.length) {
      container.append(emptyNode('Nothing matched.',
        'Without an embeddings endpoint search runs by words only, a fallback; a chunk still pending a vector is not found by meaning yet.'));
      return;
    }
    container.append(el('div', { class: 'hits' }, ...hits.map(hitNode)));
  }

  async function renderSearch(view) {
    view.append(pageHead('Search', 'Run a real search and read what an agent gets: the same answer as memory_search.',
      [refreshButton()]));
    await ensureBundles();
    const s = state.search;
    const q = el('input', {
      id: 'sq', type: 'search', class: 'mono', required: true, value: s.q, autocomplete: 'off', spellcheck: 'false',
      placeholder: 'What to look for, in any language',
    });
    const options = state.bundles.map((b) => el('option', { value: pick(b, 'slug') || '', selected: pick(b, 'slug') === s.bundle },
      (pick(b, 'title') || pick(b, 'slug')) + ' (' + pick(b, 'slug') + ')'));
    const bundle = el('select', { id: 'sbundle' }, el('option', { value: '', selected: s.bundle === '' }, 'Every bundle'), ...options);
    const limit = el('select', { id: 'slimit' }, ...SEARCH_LIMITS.map((n) => el('option', { value: n, selected: n === s.limit }, String(n))));
    const results = el('div', { class: 'zone-body', id: 'search-results' });
    const submit = el('button', { type: 'submit', class: 'btn btn-primary' }, icon('i-search'), 'Search');
    const form = el('form', { class: 'filter' },
      el('div', { class: 'filter-row' },
        el('div', { class: 'field filter-grow' },
          el('label', { for: 'sq' }, 'Query'),
          el('div', { class: 'search' }, icon('i-search'), q),
          el('p', { class: 'help', id: 'sq-help' }, 'The same filters as memory_search: a bundle and a limit. Type and tags filters are not exposed here.')),
        field('sbundle', 'Bundle', bundle),
        field('slimit', 'Limit', limit, 'The service never returns fewer than 8 or more than 50.')),
      el('div', { class: 'filter-row filter-row-end' }, submit));
    q.setAttribute('aria-describedby', 'sq-help');
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      if (!form.reportValidity()) return;
      state.search = { q: q.value.trim(), bundle: bundle.value, limit: Number(limit.value) };
      runSearch(results, state.search);
    });
    view.append(zone('Query', 'Logged in the query log like any search', form), zone('Results', '', results));
    if (s.q) runSearch(results, s);
    else results.append(emptyNode('Run a search to see its answer here.'));
    q.focus();
  }

  /* ---------- tokens ---------- */

  function tokenForm(container) {
    const name = el('input', { id: 'tk-name', type: 'text', required: true, maxlength: 100, autocomplete: 'off' });
    const boxes = SCOPES.map((scope) => el('label', { class: 'check' },
      el('input', { type: 'checkbox', value: scope, checked: scope === 'read' }), scope));
    const bundles = el('input', {
      id: 'tk-bundles', type: 'text', class: 'mono', autocomplete: 'off', spellcheck: 'false', placeholder: 'kb, repo',
    });
    const tools = el('input', {
      id: 'tk-tools', type: 'text', class: 'mono', autocomplete: 'off', spellcheck: 'false', placeholder: 'core',
    });
    const button = el('button', { type: 'submit', class: 'btn btn-primary' }, 'Create token');
    const form = el('form', { class: 'form-grid' },
      field('tk-name', 'Name', name, 'Shown in logs and the audit trail.'),
      el('fieldset', { class: 'fieldset' }, el('legend', null, 'Scopes'), el('div', { class: 'checks' }, ...boxes),
        el('p', { class: 'help' }, 'None checked means read. skills writes Skill concepts only: write and admin do not imply it, and it does not imply write.')),
      field('tk-bundles', 'Bundles', bundles, 'Comma-separated slugs the token may touch; empty means all.'),
      field('tk-tools', 'Tool groups', tools, 'Comma-separated groups of the token’s own: memory, consolidate, tasks, skills, lint, core. '
        + 'The agent sees the server’s groups that are also here; empty means the server’s own.'),
      el('div', { class: 'form-actions' }, button));
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      if (!form.reportValidity()) return;
      button.disabled = true;
      button.textContent = 'Creating';
      try {
        const scopes = boxes.map((box) => box.querySelector('input')).filter((b) => b.checked).map((b) => b.value);
        const slugs = bundles.value.split(',').map((s) => s.trim()).filter(Boolean);
        const groups = tools.value.split(',').map((s) => s.trim()).filter(Boolean);
        state.minted = await api('/tokens', {
          method: 'POST', body: { name: name.value.trim(), scopes, bundles: slugs, ...(groups.length ? { tools: groups } : {}) },
        });
        form.reset();
        render();
      } catch (err) {
        fail(err, 'Create token');
      } finally {
        button.disabled = false;
        button.textContent = 'Create token';
      }
    });
    container.replaceChildren(form);
  }

  // mintedZone shows a token just created. The plaintext exists only here.
  function mintedZone() {
    const m = state.minted;
    const plaintext = pick(m, 'token') || '';
    const input = el('input', {
      id: 'minted', type: 'text', class: 'mono', readOnly: true, value: plaintext, autocomplete: 'off', spellcheck: 'false',
      'aria-describedby': 'minted-warn',
    });
    const bundleIDs = pick(m, 'bundles') || [];
    const dismiss = el('button', { type: 'button', class: 'btn btn-quiet', onclick: () => {
      state.minted = null;
      render();
      $('#view-title').focus();
    } }, 'I stored it; dismiss');
    const node = el('section', { class: 'zone', 'aria-labelledby': 'minted-title' },
      zoneHead('minted-title', 'Token “' + (pick(m, 'name') || '') + '” created', dismiss),
      el('div', { class: 'zone-body' },
        el('div', { class: 'alert alert-warning', role: 'alert' }, icon('i-alert'),
          el('div', { class: 'alert-body', id: 'minted-warn' }, 'Shown once. Store it now; it cannot be displayed again.')),
        el('div', { class: 'form-grid' },
          field('minted', 'Token', input),
          el('div', { class: 'form-actions' }, copyButton(() => plaintext, 'Copy token', input))),
        el('p', { class: 'help' }, 'Scopes: ' + ((pick(m, 'scopes') || []).join(', ') || 'read')
          + '. Bundles: ' + (bundleIDs.length ? bundleIDs.map(bundleSlug).join(', ') : 'all') + '.'
          + ' Tool groups: ' + ((pick(m, 'tools') || []).join(', ') || 'the server’s own') + '.')));
    return node;
  }

  function revokeDialog(trigger, token) {
    const id = pick(token, 'id') || '';
    const name = pick(token, 'name') || id;
    confirmDialog({
      trigger,
      title: 'Revoke token',
      lead: 'Revoke “' + name + '”? Agents using it stop working at once.',
      confirmLabel: 'Revoke token',
      danger: true,
      action: async () => {
        await api('/tokens/' + enc(id), { method: 'DELETE' });
        notify('notice', 'Revoked token ' + name + '.');
        const list = $('#token-list');
        if (list) await loadTokens(list);
      },
    });
  }

  async function loadTokens(container) {
    const data = await fetchInto(container, 'tokens', 'Loading tokens', () => api('/tokens'), () => loadTokens(container));
    if (!data) return;
    const tokens = pick(data, 'tokens') || [];
    if (!tokens.length) {
      container.append(emptyNode('No tokens yet. Create the admin token for this console or a token for an agent above.'));
      return;
    }
    const rows = tokens.map((t) => {
      const revoked = pick(t, 'revoked_at');
      const bundleIDs = pick(t, 'bundle_ids') || [];
      const bundles = bundleIDs.length
        ? el('span', { class: 'chips' }, ...bundleIDs.map((bid) => {
          const slug = bundleSlug(bid);
          return el('span', { class: 'chip', title: String(bid) }, slug);
        }))
        : el('span', { class: 'muted' }, 'all');
      return [
        el('span', { class: 'cell-main' }, pick(t, 'name') || '—'),
        el('span', { class: 'mono' }, pick(t, 'prefix') || ''),
        el('span', { class: 'chips' }, ...(pick(t, 'scopes') || []).map((s) => chip(s))),
        bundles,
        timeNode(pick(t, 'created_at'), true),
        timeNode(pick(t, 'last_used_at'), true),
        revoked
          ? el('span', { class: 'cell-main' }, el('span', { class: 'chip chip-danger' }, 'revoked'), ' ', timeNode(revoked, true))
          : el('span', { class: 'chip chip-ok' }, 'active'),
        revoked ? el('span', { class: 'muted' }, '—') : el('button', {
          type: 'button', class: 'btn btn-quiet', onclick: (e) => revokeDialog(e.currentTarget, t),
        }, 'Revoke'),
      ];
    });
    container.append(table([
      { label: 'Name', nowrap: true }, { label: 'Prefix', nowrap: true }, { label: 'Scopes' }, { label: 'Bundles' },
      { label: 'Created' }, { label: 'Last used' }, { label: 'Status' },
      { label: 'Actions', actions: true, nowrap: true },
    ], rows, 'tokens-table'));
  }

  async function renderTokens(view) {
    view.append(pageHead('Tokens', 'Bearer tokens for agents. The plaintext is shown once, at creation.', [refreshButton()]));
    const formBody = el('div', { class: 'zone-body' });
    const list = el('div', { class: 'zone-body', id: 'token-list' });
    view.append(zone('Create token', 'Scopes say what the token may call; bundles say where', formBody));
    if (state.minted) {
      const minted = mintedZone();
      view.append(minted);
      minted.querySelector('#minted-title').focus();
    }
    view.append(zone('All tokens', '', list));
    tokenForm(formBody);
    await loadTokens(list);
  }

  /* ---------- queries and audit ---------- */

  async function renderQueries(view) {
    view.append(pageHead('Queries', 'What agents asked, newest first, and how often.',
      [limitSelect('queries', state.queryLimit, (n) => { state.queryLimit = n; render(); }), refreshButton()]));
    const statsBody = el('div', { class: 'zone-body' });
    const body = el('div', { class: 'zone-body' });
    view.append(zone('By tool', 'Calls, the vector share, latency and results per tool', statsBody), zone('Query log', '', body));
    const stats = await loadStats();
    if (!stats) statsBody.append(emptyNode('The aggregates need an unrestricted admin token.'));
    else queryStatsTable(statsBody, pick(stats, 'queries') || []);
    const data = await fetchInto(body, 'queries', 'Loading queries',
      () => api('/queries?limit=' + state.queryLimit), () => render());
    if (!data) return;
    const queries = pick(data, 'queries') || [];
    if (!queries.length) {
      body.append(emptyNode('No searches logged yet.'));
      return;
    }
    const withLatency = queries.some((q) => has(q, 'LatencyMs', 'latency_ms'));
    const withScore = queries.some((q) => has(q, 'TopScore', 'top_score'));
    const columns = [{ label: 'Time', nowrap: true }, { label: 'Tool', nowrap: true }, { label: 'Query' }, { label: 'Mode' }, { label: 'Results', num: true }];
    if (withLatency) columns.push({ label: 'Latency', num: true });
    if (withScore) columns.push({ label: 'Top score', num: true });
    body.append(table(columns, queries.map((q) => {
      const mode = pick(q, 'Mode', 'mode') || '';
      const cells = [
        timeNode(pick(q, 'CreatedAt', 'created_at')),
        el('span', { class: 'mono' }, pick(q, 'Tool', 'tool') || '—'),
        el('div', { class: 'pre-cell' }, pick(q, 'Query', 'query') || ''),
        chip(mode || '—', mode === 'fts' ? 'warn' : ''),
        fmtInt(pick(q, 'Results', 'results')),
      ];
      if (withLatency) cells.push(fmtInt(pick(q, 'LatencyMs', 'latency_ms')) + ' ms');
      if (withScore) cells.push(fmtNum(pick(q, 'TopScore', 'top_score'), 3));
      return cells;
    }), 'queries-table'));
  }

  // decodeDetail reads an audit row's detail: encoding/json sends a JSON
  // column as base64, so a base64 string is opened; JSON is pretty-printed.
  function decodeDetail(raw) {
    if (raw === undefined || raw === null || raw === '') return '';
    let text = typeof raw === 'string' ? raw : JSON.stringify(raw);
    if (typeof raw === 'string' && /^[A-Za-z0-9+/]+={0,2}$/.test(raw)) {
      try {
        const opened = new TextDecoder().decode(Uint8Array.from(atob(raw), (c) => c.charCodeAt(0)));
        if (/^\s*[[{]/.test(opened)) text = opened;
      } catch {
        text = raw;
      }
    }
    try {
      return JSON.stringify(JSON.parse(text), null, 2);
    } catch {
      return text;
    }
  }

  async function renderAudit(view) {
    view.append(pageHead('Audit', 'Who did what, newest first.',
      [limitSelect('audit', state.auditLimit, (n) => { state.auditLimit = n; render(); }), refreshButton()]));
    const body = el('div', { class: 'zone-body' });
    view.append(zone('Audit log', '', body));
    const data = await fetchInto(body, 'audit', 'Loading audit', () => api('/audit?limit=' + state.auditLimit), () => render());
    if (!data) return;
    const entries = pick(data, 'audit') || [];
    if (!entries.length) {
      body.append(emptyNode('Nothing audited yet.'));
      return;
    }
    const withBundle = entries.some((e) => has(e, 'Bundle', 'bundle', 'BundleID', 'bundle_id'));
    const columns = [{ label: 'Time', nowrap: true }, { label: 'Actor', nowrap: true }, { label: 'Action', nowrap: true }, { label: 'Path' }];
    if (withBundle) columns.push({ label: 'Bundle', nowrap: true });
    columns.push({ label: 'Detail' });
    body.append(table(columns, entries.map((e) => {
      const cells = [
        timeNode(pick(e, 'CreatedAt', 'created_at')),
        el('span', { class: 'mono' }, pick(e, 'Actor', 'actor') || '—'),
        el('span', { class: 'mono' }, pick(e, 'Action', 'action') || '—'),
        pick(e, 'Path', 'path') ? el('span', { class: 'mono' }, pick(e, 'Path', 'path')) : el('span', { class: 'muted' }, '—'),
      ];
      if (withBundle) cells.push(el('span', { class: 'mono' }, pick(e, 'Bundle', 'bundle', 'BundleID', 'bundle_id') || '—'));
      cells.push(el('div', { class: 'pre-cell' }, decodeDetail(pick(e, 'Detail', 'detail'))));
      return cells;
    }), 'audit-table'));
  }

  /* ---------- boot ---------- */

  // A hash link of the table of contents moves focus to its heading, so the
  // keyboard follows the jump.
  document.addEventListener('click', (e) => {
    const a = e.target.closest('a[href^="#sec-"]');
    if (!a) return;
    const heading = document.getElementById(a.getAttribute('href').slice(1));
    if (heading) heading.focus();
  });
  window.addEventListener('beforeunload', (e) => {
    if (state.editing && state.editing.dirty()) {
      e.preventDefault();
      e.returnValue = '';
    }
  });

  function boot() {
    $('#gate-form').addEventListener('submit', (e) => {
      e.preventDefault();
      unlock($('#token').value);
    });
    $('#token-show').addEventListener('change', (e) => {
      $('#token').type = e.target.checked ? 'text' : 'password';
    });
    $('#signout').addEventListener('click', signOut);
    renderNav();
    if (state.token) unlock(state.token);
    else showGate();
  }

  boot();
})();
