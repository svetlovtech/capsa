// Hygiene's page of duplicates (/hygiene/<slug>/duplicates): the pure module — the address the page asks, the rows
// of an answer, the words of its states and of its one dialog. Pure functions over the answer of
// GET /api/admin/bundles/{slug}/hygiene/duplicates — one page of a base's pairs of near documents — so that the page
// writes none of these words or figures itself and the node tests hold them. Identifiers and figures alone come
// through: never a title, never a line of a body — the route selects none. The page's one write is a deprecation,
// and it is made by the curator's one spelling of it: requestOf(DUPLICATE, …) of curator-data.js, imported here and
// not copied.
import { DUPLICATE, requestOf } from './curator-data.js'
import { withInspect } from './inspect.js'

const enc = encodeURIComponent

// PAGE is what the page asks of the route at a time: the route's own page, a hundred.
export const PAGE = 100

// DEPRECATED is the status of a document that stands as another's replacement: it wears no button.
export const DEPRECATED = 'deprecated'

// HELP says what a pair is and what the weight is: the page's one line.
export const HELP =
  'A pair is two documents a near edge joins: the pass found each near the other by the vectors of their chunks. The weight is the cosine between one document’s mean vector and the other’s nearest chunk, 1 the nearest — a figure, never a verdict: no threshold stands behind it, and nothing is ruled from here. The heaviest first.'

// MERGE names where a merge is made — never from this page.
export const MERGE =
  'A merge is made in the curator’s mode of Browse, or by the tool memory_merge — not from this page. Nothing is deprecated from here without one confirmation, one document.'

// NO_EDGE is the state of a base with no near edge: the map's own words, naming the way the pass runs by hand.
export const NO_EDGE = 'No near edge yet — the pass makes them after the vectors. capsa index runs the pass by hand.'

// NO_IDENTITY is the state of an installation with no embeddings provider configured: no vector, so no edge.
export const NO_IDENTITY =
  'No near edge yet — the pass makes them after the vectors, and no embeddings provider is configured. CAPSA_EMBEDDINGS_BASE_URL names one; then capsa index runs the pass.'

// WRITER is the line to a session that may not write in the base: a deprecation is a writer's.
export const WRITER =
  'Deprecating a document is done by a member who may write in this bundle, or by an administrator. The trash is never taken from this page: a deprecation keeps the document readable.'

// The answers of the one write: written; changed — gone already, or changed since the page was read (404, 409): the
// dialog closes and the page is read again; refused — 403, nothing written, and the dialog says so; failed.
export const WRITTEN = 'written'
export const CHANGED = 'changed'
export const REFUSED = 'refused'
export const FAILED = 'failed'

const path = (v) => String(v ?? '')
const word = (v) => (typeof v === 'string' ? v.trim() : '')
const n = (v) => (Number.isFinite(v) ? v : 0)

// pageURL is the console's own address of a base's page: the way in from the base's summary.
export const pageURL = (slug) => `/hygiene/${enc(slug)}/duplicates`

// duplicatesURL is the route's address — the page's bound and, where a page stands after one, its cursor — asked
// inspected while the switch is on, as every read of the console. The address carries the route alone: no filter.
export function duplicatesURL(slug, { cursor, inspect = false } = {}) {
  const q = new URLSearchParams({ limit: String(PAGE) })
  if (cursor) q.set('cursor', cursor)
  return withInspect(`/api/admin/bundles/${enc(slug)}/hygiene/duplicates?${q}`, inspect)
}

// figuresOf is the base's figures: how many pairs stand, how many both ways, and whether an identity makes edges.
export function figuresOf(answer) {
  return { total: n(answer?.total), mutual: n(answer?.mutual), identity: answer?.identity === true }
}

// weightOf is the weight as the page prints it: three decimals — the figure the route answered, rounded once.
export const weightOf = (score) => (Number.isFinite(score) ? score.toFixed(3) : '—')

// rowsOf is the answer's pairs as the page draws them — identifiers and figures alone, never a title: two paths, the
// weight, whether the edge stands each way, each document's version and status. What is not a pair is left out; the
// order is the route's.
export function rowsOf(answer) {
  return (Array.isArray(answer?.pairs) ? answer.pairs : [])
    .filter((p) => p && typeof p === 'object' && path(p.a) && path(p.b))
    .map((p) => ({
      key: `${path(p.a)}|${path(p.b)}`,
      a: path(p.a),
      b: path(p.b),
      score: n(p.score),
      weight: weightOf(p.score),
      both: p.both === true,
      aVersion: n(p.a_version),
      aStatus: word(p.a_status),
      bVersion: n(p.b_version),
      bStatus: word(p.b_status),
    }))
}

// documentsOf is a pair's two documents, each as the page's cell takes it: its path, its version, its status, and
// the other's path — what a deprecation names as the replacement.
export const documentsOf = (row) => [
  { path: row.a, version: row.aVersion, status: row.aStatus, other: row.b },
  { path: row.b, version: row.bVersion, status: row.bStatus, other: row.a },
]

// mayRetire says whether a document wears the button: one whose version the page read, and not one already deprecated
// — that stands as the other's replacement.
export const mayRetire = (doc) => Boolean(doc) && doc.version > 0 && doc.status !== DEPRECATED

// keyOf is a concept's key as the route reads it back: one ending in `.md` is asked for by its file's address — a
// key named as it stands would lose a suffix at the server (the router's addressOf).
const keyOf = (key) => (/(^|\/)[^/]*\.md$/.test(key) ? `${key}.md` : key)

// deprecateOf is the page's one request: the standing DELETE route of a concept, as the curator spells a deprecation
// — `superseded_by` always present, so the document is deprecated and kept readable and the trash is never taken,
// and `expected_version` the one the page read. With no version there is no request (null): the document is named as
// changed, never written.
export const deprecateOf = (slug, doc) => requestOf(DUPLICATE, slug, doc.path, { keyOf, version: doc.version, keep: doc.other })

// deprecateDialog is the confirmation the page opens — its own words, not the curator's dialogOf, which speaks of a
// merge: this page copies nothing.
export function deprecateDialog(doc) {
  return {
    title: `Deprecate ${doc.path}, superseded by ${doc.other}?`,
    body: [
      `${doc.path} is deprecated and kept readable, naming ${doc.other} as what replaces it. Nothing is copied: its text stands as it is.`,
      'The trash is never taken from this page. The page is read again afterwards.',
    ],
    confirm: 'Deprecate, superseded by the other',
  }
}

// outcomeOf is how a write stands: written; changed — gone already, or changed since the page was read (404, 409);
// refused — 403, nothing written; failed — anything else.
export function outcomeOf(status) {
  if (status >= 200 && status < 300) return WRITTEN
  if (status === 404 || status === 409) return CHANGED
  if (status === 403) return REFUSED
  return FAILED
}

// lineOf is what the page says after its write ended the dialog: a deprecation written, or one that wrote nothing
// because the document is gone already or changed since the page was read. Nothing for a refusal that stays in the
// dialog.
export function lineOf(outcome, doc) {
  if (outcome === WRITTEN) return `${doc.path} is deprecated, superseded by ${doc.other}. The page is read again.`
  if (outcome === CHANGED) return `${doc.path} is gone already, or changed since the page was read — nothing was written. The page is read again.`
  return null
}

// mergePage puts the page that follows over the rows shown, once each by its key, in the route's order.
export function mergePage(shown, rows) {
  const seen = new Set()
  const out = []
  for (const r of [...(Array.isArray(shown) ? shown : []), ...(Array.isArray(rows) ? rows : [])]) {
    if (!r || seen.has(r.key)) continue
    seen.add(r.key)
    out.push(r)
  }
  return out
}

// nextOf is the cursor of the page that follows, or null when the answer names none: the list is whole.
export const nextOf = (answer) => (typeof answer?.next_cursor === 'string' && answer.next_cursor ? answer.next_cursor : null)
