/* capsa admin console: vanilla ES2020, no framework, no build step.
   The page talks to the admin API under /api/admin on its own origin. The
   admin token lives in session storage and goes out only as a bearer header.
   Every string that comes from the API is rendered through textContent; the
   page never builds markup from data. */
(function () {
  'use strict';

  const API = '/api/admin';
  const HEALTH = '/healthz';
  const STORE_KEY = 'capsa.admin.token';
  const MAX_CONCEPTS = 500;
  const EPISODE_LIMIT = 50;

  const SECTIONS = [
    { id: 'overview', label: 'Overview' },
    { id: 'bundles', label: 'Bundles' },
    { id: 'tokens', label: 'Tokens' },
    { id: 'queries', label: 'Queries' },
    { id: 'audit', label: 'Audit' },
  ];
  const SCOPES = ['read', 'write', 'admin'];

  const state = {
    token: readToken(),
    section: 'gate', // gate | a section id | bundle
    health: null,
    stats: null,
    bundles: [],
    bundle: '', // the open bundle's slug
    filter: { prefix: '', deprecated: false },
    concept: null, // the open concept view
    minted: null, // the token just created, plaintext included
    queryLimit: 50,
    auditLimit: 50,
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

  function statusChip(status) {
    const text = status || 'unknown';
    return chip(text, text === 'deprecated' || text === 'stale' ? 'warn' : '');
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
    const classes = (c, th) => [c.num ? 'num' : '', c.actions ? 'actions' : '', c.nowrap ? 'nowrap' : '']
      .filter(Boolean).join(' ') || undefined;
    const head = el('tr', null, ...columns.map((c) => el('th', { class: classes(c, true), scope: 'col' }, c.label)));
    const body = el('tbody', null, ...rows.map((cells) => el('tr', null,
      ...cells.map((cell, i) => el('td', { class: classes(columns[i], false) }, cell)))));
    return el('div', { class: 'table-wrap' },
      el('table', { class: 'table' + (cls ? ' ' + cls : '') }, el('thead', null, head), body));
  }

  function emptyNode(...parts) {
    return el('p', { class: 'empty' }, ...parts);
  }

  function loadingNode(label) {
    return el('p', { class: 'loading', role: 'status' }, el('span', { class: 'spinner', 'aria-hidden': 'true' }), label);
  }

  /* ---------- alerts ---------- */

  function alertNode(kind, message, detail, region) {
    const iconName = kind === 'notice' ? 'i-info' : 'i-alert';
    const node = el('div', { class: 'alert alert-' + kind, role: kind === 'error' ? 'alert' : 'status' },
      icon(iconName),
      el('div', { class: 'alert-body' }, message, detail ? [' ', el('span', { class: 'muted' }, detail)] : null),
      el('button', { type: 'button', class: 'icon-btn', 'aria-label': 'Dismiss', onclick: () => node.remove() },
        icon('i-close')));
    region.append(node);
    while (region.children.length > 3) region.firstElementChild.remove();
    return node;
  }

  const mainAlerts = () => $('#alerts');

  function notify(kind, message, detail, region = mainAlerts()) {
    return alertNode(kind, message, detail, region);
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

  /* ---------- navigation ---------- */

  function isActive(id) {
    return state.section === id || (state.section === 'bundle' && id === 'bundles');
  }

  function renderNav() {
    $('#nav').replaceChildren(...SECTIONS.map((s) => el('li', null, el('button', {
      type: 'button', class: 'nav-link', 'data-section': s.id,
      'aria-current': isActive(s.id) ? 'page' : undefined,
      onclick: () => navigate(s.id),
    }, s.label))));
  }

  function navigate(section, opts = {}) {
    if (section !== state.section) clearAlerts();
    if (opts.bundle !== undefined && opts.bundle !== state.bundle) {
      state.bundle = opts.bundle;
      state.filter = { prefix: '', deprecated: false };
      state.concept = null;
    }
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
      case 'overview': return renderOverview(view);
      case 'bundles': return renderBundles(view);
      case 'bundle': return renderBundle(view, ticket);
      case 'tokens': return renderTokens(view);
      case 'queries': return renderQueries(view);
      case 'audit': return renderAudit(view);
      default: return undefined;
    }
  }

  /* ---------- gate ---------- */

  function showGate(message) {
    state.section = 'gate';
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
    state.bundles = [];
    state.minted = null;
    state.concept = null;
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

  async function unlock(token) {
    const button = $('#gate-submit');
    token = token.trim();
    button.disabled = true;
    button.textContent = 'Checking';
    try {
      const stats = await api('/stats', { token });
      writeToken(token);
      state.stats = stats;
      state.section = '';
      enterConsole();
      navigate('overview');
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

  /* ---------- overview ---------- */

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

  function healthNode() {
    const status = state.health ? pick(state.health, 'status') : null;
    if (!state.health) return chip('unreachable', 'danger');
    return chip(status || 'unknown', status === 'ok' ? 'ok' : 'warn');
  }

  function renderTally(node, stats) {
    const bundles = pick(stats, 'bundles') || [];
    const sum = (key) => bundles.reduce((n, b) => n + (Number(pick(b, key)) || 0), 0);
    const item = (term, value) => el('div', null, el('dt', null, term), el('dd', null, value));
    node.replaceChildren(
      item('Status', healthNode()),
      item('Version', state.health ? pick(state.health, 'version') || '—' : '—'),
      item('Service', state.health ? pick(state.health, 'service') || '—' : '—'),
      item('Tokens', fmtInt(pick(stats, 'tokens'))),
      item('Bundles', fmtInt(bundles.length)),
      item('Concepts', fmtInt(sum('concepts'))),
      item('Pending chunks', fmtInt(sum('pending_chunks'))),
    );
  }

  function bundlesTable(container, bundles, opts = {}) {
    if (!bundles.length) {
      container.append(emptyNode('No bundles yet. Create the first one under Bundles.',
        state.section === 'bundles' ? null : el('button', { type: 'button', class: 'link', onclick: () => navigate('bundles') }, 'Go to Bundles')));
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

  async function renderOverview(view) {
    view.append(pageHead('Overview', 'What this instance holds and how agents use it.', [refreshButton()]));
    const tally = el('dl', { class: 'tally', 'aria-label': 'Instance at a glance' });
    const bundlesBody = el('div', { class: 'zone-body' });
    const queriesBody = el('div', { class: 'zone-body' });
    view.append(tally,
      zone('Bundles', 'Knowledge bases as OKF bundles', bundlesBody),
      zone('Queries by tool', 'Aggregates of the query log', queriesBody));
    tally.append(loadingNode('Loading the overview'));
    await loadHealth();
    const stats = await fetchInto(tally, 'overview', 'Loading the overview', () => api('/stats'), () => render());
    if (!stats) return;
    state.stats = stats;
    state.bundles = pick(stats, 'bundles') || [];
    renderTally(tally, stats);
    bundlesTable(bundlesBody, state.bundles);
    queryStatsTable(queriesBody, pick(stats, 'queries') || []);
  }

  /* ---------- bundles ---------- */

  async function loadBundles(container) {
    const bundles = await fetchInto(container, 'bundles', 'Loading bundles', () => api('/bundles'), () => loadBundles(container));
    if (!bundles) return;
    state.bundles = bundles;
    bundlesTable(container, bundles, { deletable: true });
  }

  function newBundleForm(container, listContainer) {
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
        form.reset();
        slug.focus();
        if (document.contains(listContainer)) await loadBundles(listContainer);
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
        if (state.section === 'bundles') {
          const list = $('#bundle-list');
          if (list) await loadBundles(list);
        } else if (state.section === 'overview') {
          render();
        }
      },
    });
  }

  function findBundle(slug) {
    return state.bundles.find((b) => pick(b, 'slug') === slug);
  }

  async function ensureBundles() {
    if (state.bundles.length) return state.bundles;
    try {
      state.bundles = (await api('/bundles')) || [];
    } catch (err) {
      fail(err, 'Loading bundles');
    }
    return state.bundles;
  }

  async function renderBundles(view) {
    view.append(pageHead('Bundles', 'Each knowledge base is an OKF bundle of markdown concepts.', [refreshButton()]));
    const formBody = el('div', { class: 'zone-body' });
    const list = el('div', { class: 'zone-body', id: 'bundle-list' });
    view.append(zone('New bundle', 'An empty bundle; agents and the CLI fill it', formBody), zone('All bundles', '', list));
    newBundleForm(formBody, list);
    await loadBundles(list);
  }

  /* ---------- bundle detail ---------- */

  function renderConceptList(container, concepts, docPane) {
    if (!concepts.length) {
      container.replaceChildren(emptyNode('No concepts under this prefix.',
        state.filter.deprecated ? null : 'Deprecated ones appear with the toggle on.'));
      return;
    }
    const withUpdated = concepts.some((c) => has(c, 'UpdatedAt', 'updated_at'));
    // A compact catalogue row: the path with its type and version beneath,
    // the status, and when it changed. Five columns do not fit the pane.
    const columns = [{ label: 'Path' }, { label: 'Status' }];
    if (withUpdated) columns.push({ label: 'Updated', nowrap: true });
    const rows = concepts.map((c) => {
      const path = pick(c, 'Path', 'path') || '';
      const open = Boolean(state.concept && pick(state.concept, 'path') === path);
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
        statusChip(pick(c, 'Status', 'status')),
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
          el('label', { class: 'check' }, deprecated, 'Include deprecated'))),
      list);
    zoneEl.setAttribute('aria-labelledby', titleId);
    await fetchList();
    if (state.concept && pick(state.concept, 'bundle') === slug) {
      renderDoc(docPane, state.concept);
    } else {
      docPane.replaceChildren(emptyNode('Choose a concept from the list to read it here.'));
    }
  }

  async function openConcept(docPane, path) {
    const url = '/bundles/' + enc(state.bundle) + '/concepts/' + encPath(path);
    const view = await fetchInto(docPane, 'concept', 'Loading concept', () => api(url), () => openConcept(docPane, path));
    if (!view) return;
    state.concept = view;
    renderDoc(docPane, view);
    const heading = docPane.querySelector('.doc-title');
    if (heading) heading.focus();
    document.querySelectorAll('.list-table tbody tr').forEach((tr) => {
      const open = tr.dataset.path === path;
      tr.classList.toggle('is-open', open);
      const button = tr.querySelector('.path');
      if (button) button.setAttribute('aria-current', open ? 'true' : 'false');
    });
  }

  // frontmatterOf reads the concept's frontmatter block: a field when the
  // API has one, else the opening --- block of the content.
  function frontmatterOf(view, content) {
    const raw = pick(view, 'frontmatter', 'Frontmatter');
    if (raw !== undefined) return typeof raw === 'string' ? raw : JSON.stringify(raw, null, 2);
    const match = /^---\r?\n([\s\S]*?)\r?\n---[ \t]*(?:\r?\n|$)/.exec(content);
    return match ? match[1] : '';
  }

  function docSection(title, ...body) {
    return el('section', null, el('h3', null, title), ...body);
  }

  function copyRow(text, node) {
    return el('div', { class: 'copy-row' }, node, copyButton(() => text));
  }

  function renderDoc(pane, view) {
    const path = pick(view, 'path') || '';
    const content = pick(view, 'content') || '';
    const frontmatter = frontmatterOf(view, content);
    const neighbors = pick(view, 'neighbors') || [];
    const tags = pick(view, 'tags');
    const facts = [];
    const fact = (term, value) => {
      if (value) facts.push(el('dt', null, term), el('dd', null, value));
    };
    fact('Description', pick(view, 'description'));
    fact('Tags', Array.isArray(tags) && tags.length ? tags.join(', ') : null);
    fact('Superseded by', pick(view, 'superseded_by'));
    fact('Stale after', pick(view, 'stale_after') ? timeNode(pick(view, 'stale_after')) : null);
    const links = neighbors.map((n) => {
      const nPath = pick(n, 'Path', 'path') || '';
      const out = pick(n, 'Out', 'out');
      const direction = out === undefined ? '' : out ? ' · outgoing' : ' · incoming';
      return el('li', null,
        el('button', { type: 'button', class: 'link', onclick: () => openConcept(pane, nPath) }, nPath),
        el('span', { class: 'muted' }, ' ' + (pick(n, 'Kind', 'kind') || 'link') + direction));
    });
    pane.replaceChildren(el('article', { class: 'doc' },
      el('header', { class: 'doc-head' },
        el('p', { class: 'doc-path' }, path),
        el('h2', { class: 'doc-title', tabindex: '-1' }, pick(view, 'title') || pathLeaf(path)),
        el('div', { class: 'doc-meta' },
          chip(pick(view, 'type') || 'concept'),
          statusChip(pick(view, 'status')),
          pick(view, 'stale') === true ? chip('stale', 'warn') : null,
          el('span', null, 'trust tier ' + (pick(view, 'trust_tier') || '—')),
          el('span', null, 'version ' + fmtInt(pick(view, 'version'))))),
      facts.length ? el('dl', { class: 'doc-facts' }, ...facts) : null,
      docSection('Frontmatter',
        copyRow(frontmatter, frontmatter ? el('pre', null, frontmatter) : el('p', { class: 'muted' }, 'No frontmatter block.'))),
      docSection('Content', copyRow(content, el('pre', null, content))),
      links.length ? docSection('Neighbors', el('ul', { class: 'neighbors' }, ...links)) : null));
  }

  async function loadEpisodes(zoneEl) {
    const slug = state.bundle;
    const body = el('div', { class: 'zone-body' });
    zoneEl.replaceChildren(
      zoneHead('episodes-title', 'Episodes', el('p', { class: 'zone-sub' }, 'Raw memories, the newest ' + EPISODE_LIMIT)),
      body);
    zoneEl.setAttribute('aria-labelledby', 'episodes-title');
    const data = await fetchInto(body, 'episodes', 'Loading episodes',
      () => api('/bundles/' + enc(slug) + '/episodes?limit=' + EPISODE_LIMIT), () => loadEpisodes(zoneEl));
    if (!data) return;
    const episodes = pick(data, 'episodes') || [];
    if (!episodes.length) {
      body.append(emptyNode('No episodes yet. Agents add them through memory_remember.'));
      return;
    }
    body.append(table([
      { label: '#', num: true }, { label: 'Happened' }, { label: 'Actor' }, { label: 'Content' },
    ], episodes.map((ep) => [
      fmtInt(pick(ep, 'ID', 'id')),
      timeNode(pick(ep, 'HappenedAt', 'happened_at')),
      el('span', { class: 'mono' }, pick(ep, 'Actor', 'actor') || '—'),
      el('div', { class: 'pre-cell' }, pick(ep, 'Content', 'content') || ''),
    ])));
  }

  async function renderBundle(view, ticket) {
    const slug = state.bundle;
    view.append(
      el('nav', { class: 'crumbs', 'aria-label': 'Breadcrumb' },
        el('button', { type: 'button', class: 'link', onclick: () => navigate('bundles') }, 'Bundles'),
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

  /* ---------- tokens ---------- */

  function tokenForm(container) {
    const name = el('input', { id: 'tk-name', type: 'text', required: true, maxlength: 100, autocomplete: 'off' });
    const boxes = SCOPES.map((scope) => el('label', { class: 'check' },
      el('input', { type: 'checkbox', value: scope, checked: scope === 'read' }), scope));
    const bundles = el('input', {
      id: 'tk-bundles', type: 'text', class: 'mono', autocomplete: 'off', spellcheck: 'false', placeholder: 'kb, repo',
    });
    const button = el('button', { type: 'submit', class: 'btn btn-primary' }, 'Create token');
    const form = el('form', { class: 'form-grid' },
      field('tk-name', 'Name', name, 'Shown in logs and the audit trail.'),
      el('fieldset', { class: 'fieldset' }, el('legend', null, 'Scopes'), el('div', { class: 'checks' }, ...boxes),
        el('p', { class: 'help' }, 'None checked means read.')),
      field('tk-bundles', 'Bundles', bundles, 'Comma-separated slugs the token may touch; empty means all.'),
      el('div', { class: 'form-actions' }, button));
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      if (!form.reportValidity()) return;
      button.disabled = true;
      button.textContent = 'Creating';
      try {
        const scopes = boxes.map((box) => box.querySelector('input')).filter((b) => b.checked).map((b) => b.value);
        const slugs = bundles.value.split(',').map((s) => s.trim()).filter(Boolean);
        state.minted = await api('/tokens', { method: 'POST', body: { name: name.value.trim(), scopes, bundles: slugs } });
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
          + '. Bundles: ' + (bundleIDs.length ? bundleIDs.map((id) => String(id).slice(0, 8)).join(', ') : 'all') + '.')));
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
            const short = String(bid).slice(0, 8);
            return el('span', { class: 'chip', title: String(bid) }, short);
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
    view.append(pageHead('Queries', 'The newest searches agents ran, newest first.',
      [limitSelect('queries', state.queryLimit, (n) => { state.queryLimit = n; render(); }), refreshButton()]));
    const body = el('div', { class: 'zone-body' });
    view.append(zone('Query log', '', body));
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
