// The journal screen's arithmetic (/journal): the window's bound, the one
// request of a read, the merge of a poll's fresh rows, the figures of the
// rows shown, the class of an outcome and the key of the concept a call
// read. Pure functions over the answer of
// /api/admin/journal, so that the page writes none of their numbers itself
// and the node tests hold them.

// MAX_ROWS is what the screen shows at most: the window is the route's limit
// of 100, and the list never grows past it — the screen reads a window of
// the journal, never the whole of it.
export const MAX_ROWS = 100

// windowSince is the window's bound. The route pages forward from a cursor,
// so the screen reads the baseline first (limit 1, no since: its next is the
// head) and then asks for the rows after this bound: the head minus 100,
// never below 0.
export function windowSince(head) {
  return Math.max(0, head - MAX_ROWS)
}

// pageURL is one request to the route. since names the cursor; the baseline
// names none. A filter — the kind, a token's id, a bundle's slug — goes to
// the route's own filter, and the limit is the screen's one bound.
export function pageURL({ since, kind = '', token = '', bundle = '', limit = MAX_ROWS }) {
  const p = new URLSearchParams({ limit: String(limit) })
  if (since !== undefined && since !== null) p.set('since', String(since))
  if (kind) p.set('kind', kind)
  if (token) p.set('token', token)
  if (bundle) p.set('bundle', bundle)
  return `/api/admin/journal?${p}`
}

// mergeFresh puts a poll's rows over the shown ones, newest first, once each
// by seq, and drops the oldest past the window. The route answers a page
// oldest first; the poll's page is reversed here.
export function mergeFresh(fresh, shown) {
  const seen = new Set()
  const out = []
  for (const row of [...(fresh || []).slice().reverse(), ...(shown || [])]) {
    if (seen.has(row.seq)) continue
    seen.add(row.seq)
    out.push(row)
    if (out.length >= MAX_ROWS) break
  }
  return out
}

// nextCursor is where the next read resumes: the answer's head, even when
// the page came back empty. The route's own read writes no row of the
// journal, so a poll finds nothing and its page is empty — and its next is
// still the head it read; taking it keeps the cursor at the head, so the
// polling never feeds the list with the screen's own reads.
export function nextCursor(page, before) {
  const n = page?.next
  return typeof n === 'number' ? n : before
}

// targetOf reads a row's key — `target`, `slug/path`, the one concept a call
// read — as the browser's route wants it: the bundle and the path. A row that
// keeps none, or a key that is not one, is null: the page links nothing it
// cannot read.
export function targetOf(target) {
  if (typeof target !== 'string') return null
  const cut = target.indexOf('/')
  if (cut < 1) return null
  const slug = target.slice(0, cut)
  const path = target.slice(cut + 1)
  return path ? { slug, path } : null
}

// targetsOf reads a row's keys — `targets`, every document a call read, in
// the order answered, the first of them `target`; a row of the shape before the
// list keeps the one key alone — as the page and the Replay link them: the
// strings alone, in their order, and none for a row that read no concept.
export function targetsOf(row) {
  const own = Array.isArray(row?.targets) ? row.targets.filter((k) => typeof k === 'string' && k) : []
  if (own.length) return own
  return typeof row?.target === 'string' && row.target ? [row.target] : []
}

// outcomeOf is a row's outcome: the word a tool's row carries, or the class
// of an API row's three digits — 2xx and 3xx answered, 4xx refused, 5xx an
// error. Anything else reads as `other`.
export function outcomeOf(status) {
  if (status === 'answered' || status === 'is_error' || status === 'refused') return status
  const n = Number(status)
  if (!Number.isInteger(n) || n < 100 || n > 599) return 'other'
  if (n < 400) return 'answered'
  if (n < 500) return 'refused'
  return 'is_error'
}

// figures is the strip at the screen's head, of the rows shown — never of
// the whole journal: the calls by outcome, and the slowest of the window.
export function figures(rows) {
  const out = { calls: 0, answered: 0, refused: 0, errors: 0, slowestMs: 0 }
  for (const row of Array.isArray(rows) ? rows : []) {
    out.calls++
    const kind = outcomeOf(row?.status)
    if (kind === 'answered') out.answered++
    else if (kind === 'refused') out.refused++
    else if (kind === 'is_error') out.errors++
    if (Number.isFinite(row?.ms) && row.ms > out.slowestMs) out.slowestMs = row.ms
  }
  return out
}
