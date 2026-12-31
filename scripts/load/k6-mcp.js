// scripts/load/k6-mcp.js — the load of capsa's door /mcp, as the agents call it.
//
// Two scenarios, two profiles of a token, over the streamable HTTP transport
// of the revision 2026-07-28: stateless — no session, no handshake; the
// protocol version and the method travel in headers and in _meta, as
// scripts/smoke.sh sends them.
//   reader   — memory_search (a limit and a fields projection, as most of the
//              searches are made), then memory_get with a batch of five paths
//   curator  — memory_store of a note, memory_edit appending to it, then a
//              task created, claimed, noted and completed: the three calls of
//              the agents' bookkeeping, and the create a claim needs to have
//              an open task under any number of workers
// The bearer is K6_TOKEN: never in the tree, never printed, never in a tag.
//
// Settings (the environment): K6_BASE_URL (the server's base address, with no
// path), K6_TOKEN (read and write), K6_BUNDLE (default smoke: testdata/smoke
// imported), K6_SEARCH_MODE (the search's mode; unset: the server's default —
// the hybrid, which falls to the words where no provider is set), READER_VUS
// and CURATOR_VUS (virtual users a scenario; default 3 and 2: five workers),
// DURATION (the time at the full count; default 1m), THINK (the pause between
// two iterations; default 1s). K6_SUMMARY names a file the summary is written
// to as JSON; the console gets aggregates alone.
//
// Run it through `make load`, which starts a throwaway installation (as
// scripts/smoke.sh does) unless CAPSA_SERVER_URL names a server: k6 is not
// vendored, and the image is pinned by digest there. Against a server of your
// own, K6_TOKEN is a token of it with read and write, and its bundle must hold
// testdata/smoke under K6_BUNDLE.

import http from 'k6/http';
import { check, sleep } from 'k6';
import { Counter, Trend } from 'k6/metrics';

const BASE = (__ENV.K6_BASE_URL || '').replace(/\/+$/, '');
const TOKEN = __ENV.K6_TOKEN || '';
const BUNDLE = __ENV.K6_BUNDLE || 'smoke';
const MODE = __ENV.K6_SEARCH_MODE || '';
const READER_VUS = Number(__ENV.READER_VUS || 3);
const CURATOR_VUS = Number(__ENV.CURATOR_VUS || 2);
const DURATION = __ENV.DURATION || '1m';
const THINK = Number(__ENV.THINK || 1);

// The three documents of testdata/smoke: the batch reads the search's hits and
// pads itself with these to five.
const FIXTURE_PATHS = ['concepts/harbor-lighthouse', 'concepts/deploys', 'concepts/telemetry-pipeline'];
// A word of each document of the fixture, as the profile of `capsa eval session` searches.
const QUERY = 'lighthouse telemetry rollout';
const READS = 5;

if (!BASE) throw new Error('K6_BASE_URL is required: the server\'s base address, e.g. http://127.0.0.1:8116');
if (!TOKEN) throw new Error('K6_TOKEN is required: a bearer with read and write, never printed');
if (READER_VUS < 1) throw new Error('READER_VUS is at least 1');

export const options = {
  scenarios: {
    reader: {
      executor: 'ramping-vus',
      exec: 'reader',
      startTime: '0s',
      stages: [
        { target: READER_VUS, duration: '10s' },
        { target: READER_VUS, duration: DURATION },
        { target: 0, duration: '5s' },
      ],
      gracefulRampDown: '5s',
      tags: { scenario: 'reader' },
    },
    curator: {
      executor: 'ramping-vus',
      exec: 'curator',
      startTime: '0s',
      stages: [
        { target: CURATOR_VUS, duration: '10s' },
        { target: CURATOR_VUS, duration: DURATION },
        { target: 0, duration: '5s' },
      ],
      gracefulRampDown: '5s',
      tags: { scenario: 'curator' },
    },
  },
  thresholds: {
    // The owner's question: the p95 of a search under five workers, under a second.
    'http_req_duration{tool:memory_search}': ['p(95)<1000'],
    // A call answered in error is not a fast call: the error rates are thresholds too.
    'tool_errors': ['rate<0.01'],
    http_req_failed: ['rate<0.01'],
    checks: ['rate>=0.99'],
  },
  summaryTrendStats: ['avg', 'min', 'med', 'p(90)', 'p(95)', 'p(99)', 'max'],
  discardResponseBodies: false,
};

// The errors a tool answered: a counter a threshold holds, as a share of all the calls.
const toolErrors = new Counter('tool_errors');
// The mode the search answered in — the server's default is read from the
// answer: `fts` when the words alone answered, `vector`, `hybrid` — and the
// answers that fell back from the default.
const searchModes = { fts: new Counter('search_mode_fts'), hybrid: new Counter('search_mode_hybrid'), vector: new Counter('search_mode_vector') };
const searchFallbacks = new Counter('search_fallback');
// A trend of the wall time of a call, by tool: the summary reads these, as a
// threshold reads the one of the search.
const TOOLS = ['memory_search', 'memory_get', 'memory_store', 'memory_edit', 'task_create', 'task_claim', 'task_note', 'task_update'];
const toolMs = {};
for (const tool of TOOLS) toolMs[tool] = new Trend(`call_ms_${tool}`);

let nextID = 0;

// rpc posts one tools/call and returns the tool's answer as an object: the
// text of the first content part parsed as JSON. The request is tagged by the
// tool, so a threshold can name one. A refusal — an HTTP status that is not
// 200, a JSON-RPC error, a tool's isError — returns { error }; the text of an
// answer never reaches a tag, a check's name or a log line.
function rpc(tool, args) {
  const id = ++nextID;
  const body = JSON.stringify({
    jsonrpc: '2.0',
    id,
    method: 'tools/call',
    params: {
      name: tool,
      arguments: args,
      _meta: {
        'io.modelcontextprotocol/protocolVersion': '2026-07-28',
        'io.modelcontextprotocol/clientInfo': { name: 'k6', version: '0' },
        'io.modelcontextprotocol/clientCapabilities': {},
      },
    },
  });
  const res = http.post(`${BASE}/mcp`, body, {
    headers: {
      Authorization: `Bearer ${TOKEN}`,
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
      'MCP-Protocol-Version': '2026-07-28',
      'Mcp-Method': 'tools/call',
      'Mcp-Name': tool,
    },
    tags: { tool },
    responseCallback: http.expectedStatuses(200),
  });
  if (res.status !== 200) {
    toolErrors.add(1, { tool, kind: `http_${res.status}` });
    toolMs[tool].add(res.timings.duration);
    return { error: `http ${res.status}` };
  }
  toolMs[tool].add(res.timings.duration);
  let envelope;
  const text = typeof res.body === 'string' ? res.body : '';
  if (text.trimStart().startsWith('{')) {
    envelope = res.json();
  } else {
    // An answer in server-sent events: the data: line of this request's id.
    const line = text.split('\n').find((l) => l.startsWith('data:') && l.includes(`"id":${id}`));
    if (!line) {
      toolErrors.add(1, { tool, kind: 'no_answer' });
      return { error: 'no answer in the stream' };
    }
    envelope = JSON.parse(line.slice(5).trim());
  }
  if (envelope.error) {
    toolErrors.add(1, { tool, kind: `rpc_${envelope.error.code}` });
    return { error: `rpc ${envelope.error.code}` };
  }
  const result = envelope.result || {};
  if (result.isError) {
    toolErrors.add(1, { tool, kind: 'tool' });
    return { error: 'the tool answered an error' };
  }
  const part = (result.content || [])[0] || {};
  if (typeof part.text !== 'string') return {};
  try {
    return JSON.parse(part.text);
  } catch (e) {
    toolErrors.add(1, { tool, kind: 'not_json' });
    return { error: 'the answer is not JSON' };
  }
}

// call makes one call of a tool and checks it answered without an error.
function call(tool, args) {
  const out = rpc(tool, args);
  check(out, { [`${tool}: answered`]: (o) => o.error === undefined }, { tool });
  return out;
}

// The reader: a search, then a batch of five reads — the hits the search
// answered, padded with the fixture's documents to five paths.
export function reader() {
  const args = { bundle: BUNDLE, query: QUERY, limit: READS, fields: ['path', 'title', 'heading', 'score', 'snippet'] };
  if (MODE) args.mode = MODE;
  const found = call('memory_search', args);
  if (typeof found.mode === 'string' && searchModes[found.mode]) searchModes[found.mode].add(1);
  if (found.fallback_reason) searchFallbacks.add(1);
  const paths = [];
  for (const hit of (found.hits || [])) {
    if (hit && typeof hit.path === 'string' && paths.length < READS) paths.push(hit.path);
  }
  for (let i = 0; paths.length < READS; i++) paths.push(FIXTURE_PATHS[i % FIXTURE_PATHS.length]);
  call('memory_get', { bundle: BUNDLE, items: paths.map((path) => ({ path })) });
  sleep(THINK);
}

// The curator: a note stored and appended to, a task created, claimed, noted
// and completed. Every path carries the user and its iteration — a module's
// counter is one virtual user's — so two workers never write one file.
let iteration = 0;
export function curator() {
  const n = `${__VU}-${++iteration}`;
  const note = `load/notes/k6-${n}`;
  const task = `tasks/k6-load-${n}`;
  call('memory_store', {
    bundle: BUNDLE,
    path: note,
    content: `---\ntype: Note\ntitle: "Load note ${n}"\nstatus: draft\n---\n# Load note ${n}\n\nWritten by the load test's curator: a word of each document, ${QUERY}.\n`,
  });
  call('memory_edit', { bundle: BUNDLE, path: note, section: 'After the run', append: true, content: 'Appended by the load test\'s curator: a second write of the same file.' });
  call('task_create', { bundle: BUNDLE, path: task, title: `Load task ${n}`, body: 'A task the load test makes to claim.' });
  call('task_claim', { bundle: BUNDLE, path: task });
  call('task_note', { bundle: BUNDLE, path: task, text: 'Measured: the claim, this note and the completion are three calls of the curator.' });
  call('task_update', { bundle: BUNDLE, path: task, action: 'complete' });
  sleep(THINK);
}

// handleSummary prints aggregates alone — the count and the percentiles of
// every tool's duration — and writes the whole summary as JSON where
// K6_SUMMARY names a file. No answer, no path of a concept and no token is in
// either: the summary holds the metrics k6 keeps.
export function handleSummary(data) {
  const rows = [];
  for (const tool of TOOLS) {
    const m = data.metrics[`call_ms_${tool}`];
    if (!m) continue;
    const v = m.values;
    rows.push(`  ${tool.padEnd(14)} p50 ${ms(v.med).padStart(9)}  p95 ${ms(v['p(95)']).padStart(9)}  p99 ${ms(v['p(99)']).padStart(9)}  max ${ms(v.max).padStart(9)}`);
  }
  const failed = data.metrics.http_req_failed ? data.metrics.http_req_failed.values.rate : 0;
  const errors = data.metrics.tool_errors ? data.metrics.tool_errors.values.count : 0;
  const passed = data.metrics.checks ? data.metrics.checks.values.passes : 0;
  const checksFailed = data.metrics.checks ? data.metrics.checks.values.fails : 0;
  const calls = data.metrics.http_reqs ? data.metrics.http_reqs.values.count : 0;
  const secs = data.state ? data.state.testRunDurationMs / 1000 : 0;
  let text = `load of ${BASE}: readers ${READER_VUS}, curators ${CURATOR_VUS}, ${DURATION} at the full count, bundle ${BUNDLE}\n`;
  for (const row of rows) text += row + '\n';
  text += `  ${calls} calls in ${secs.toFixed(1)} s, http failed ${pct(failed)}, tool errors ${errors}, checks ${passed} passed ${checksFailed} failed\n`;
  const modes = [];
  for (const [mode, counter] of Object.entries(searchModes)) {
    const m = data.metrics[counter.name];
    if (m && m.values.count > 0) modes.push(`${mode} ${m.values.count}`);
  }
  const fb = data.metrics.search_fallback;
  text += `  searches answered in: ${modes.join(', ') || 'none'}${fb && fb.values.count ? `, ${fb.values.count} of them a fallback` : ''}\n`;
  return {
    stdout: text,
    [__ENV.K6_SUMMARY || 'k6-summary.json']: JSON.stringify(data, null, 1),
  };
}

function ms(v) {
  return `${Number(v).toFixed(1)} ms`;
}

function pct(v) {
  return `${(100 * Number(v)).toFixed(2)} %`;
}
