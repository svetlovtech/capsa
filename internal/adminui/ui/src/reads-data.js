// The Reads screen's arithmetic (/reads): the filter an address carries, the address the page asks, the rows of a
// page as the page draws them whatever side they came by, the words of its states and the list after a page more.
// Pure functions over the answer of GET /api/admin/bundles/{slug}/reads — by token: the callers that read the
// base's documents; by document: the listing by reads, each document with its readers — so that the page writes
// none of these figures or words itself and the node tests hold them. Identifiers and numbers alone come through:
// never a content, a query's text, a token's prefix or hash.
import { withInspect } from './inspect.js'

const enc = encodeURIComponent

// PAGE is what the screen asks of the route at a time: the route's own page (a hundred, when none is asked).
export const PAGE = 100

// BY_TOKEN and BY_DOCUMENT are the route's two sides: the rows are the callers that read the base, or its documents.
export const BY_TOKEN = 'token'
export const BY_DOCUMENT = 'document'

// SIDES is the switch of the sides, in the order the page names them.
export const SIDES = [BY_TOKEN, BY_DOCUMENT]

// SORT and ORDER are what the screen asks of the listing under the documents' side: by the last read, ascending —
// the listing counts a document never read the oldest, so it stands first.
export const SORT = 'last_read'
export const ORDER = 'asc'

// SIDE_WORDS names a side in the page's voice.
export const SIDE_WORDS = { [BY_TOKEN]: 'By token', [BY_DOCUMENT]: 'By document' }

// NEVER_READ is what a document with no reader says, beside its own figures: its shows in answers to searches are
// counted, and no caller is named.
export const NEVER_READ = 'never read by a named caller'

// EMPTY is the line of a side with no row: a base with no document, and a journal that names no caller that read
// the base within its retention. A narrowed page says the same of the one it names: its caller read nothing of
// the base, or nobody named read its document.
export const EMPTY = {
  [BY_DOCUMENT]: 'No document in this base yet',
  [BY_TOKEN]: 'No call has read a document of this base in the journal’s retention',
  [`${BY_TOKEN}.one`]: 'This caller read no document of this base in the journal’s retention',
}

// emptyOf is the line of a filter's page with no row.
export const emptyOf = (filter) => (narrowed(filter) ? (filter.by === BY_DOCUMENT ? NEVER_READ : EMPTY[`${BY_TOKEN}.one`]) : EMPTY[filter.by])

// HELP says what the page counts: the help line under the lede, on every view of the screen.
export const HELP =
  'A read here is an answered call of the journal that names the document, within the journal’s retention: a document fetched, or its file. A document’s shows in answers to searches are its shown — they name no caller.'

// word is a query's value as the route takes it back: its spaces, '' for anything that is not one.
const word = (v) => (typeof v === 'string' ? v.trim() : '')

// filterOf is the screen's filter read from an address's query — the URL is the filter, as the catalogue's: the
// side (`by`; the documents' when absent or anything but the tokens'), and the one narrowing the side takes — a
// caller's id under the tokens' side, a document's path (its edge slashes off) under the documents'. A narrowing
// the side does not take is left out: the route refuses a page narrowed twice, and the page never asks one.
export function filterOf(search) {
  const q = new URLSearchParams(String(search ?? ''))
  if (q.get('by') === BY_TOKEN) return { by: BY_TOKEN, token: word(q.get('token')), path: '' }
  return { by: BY_DOCUMENT, token: '', path: word(q.get('path')).replace(/^\/+|\/+$/g, '') }
}

// narrowed says whether a filter names one caller or one document: the page is flipped — one caller's documents,
// or one document's readers.
export const narrowed = (filter) => (filter?.by === BY_TOKEN ? Boolean(filter.token) : Boolean(filter.path))

// queryOf is the query of a filter: the side always said, the narrowing where one stands, and — asked of the route
// (`own` is false) — the listing's own order under the documents' side alone; a narrowed page is the journal's. The
// console's own address leaves the order out: the screen asks it, and an address carries the filter alone.
function queryOf({ by, token, path }, own = false) {
  const q = new URLSearchParams({ by })
  if (by === BY_TOKEN && token) q.set('token', token)
  if (by === BY_DOCUMENT) {
    if (path) q.set('path', path)
    else if (!own) {
      q.set('sort', SORT)
      q.set('order', ORDER)
    }
  }
  return q
}

// readsURL is the route's address — the filter, the page's bound and, where a page stands after one, its cursor —
// asked inspected while the switch is on, as every read of the console.
export function readsURL(slug, filter, { cursor, inspect = false } = {}) {
  const q = queryOf(filter)
  q.set('limit', String(PAGE))
  if (cursor) q.set('cursor', cursor)
  return withInspect(`/api/admin/bundles/${enc(slug)}/reads?${q}`, inspect)
}

// screenURL is the console's own address of a filter: a reader's name opens its documents by it, a document's
// readers by it, and the switch and the way back to the whole side; a link to it survives a reload.
export const screenURL = (slug, filter) => {
  const query = queryOf(filter, true).toString()
  return `/reads/${enc(slug)}${query ? `?${query}` : ''}`
}

// browseURL is the catalogue's address of a document — the way a row's path leads. A key ending in `.md` goes as
// its file's address (`one.md.md`): the server takes one suffix off (router.jsx, addressOf).
export function browseURL(slug, key) {
  const k = String(key || '')
  const address = (/(^|\/)[^/]*\.md$/.test(k) ? `${k}.md` : k).split('/').map(enc).join('/')
  return `/browse/${enc(slug)}/${address}`
}

// lede is the page's first line under its title: what the rows are, and in what order.
export function ledeOf(filter) {
  if (filter.by === BY_TOKEN)
    return filter.token
      ? `The documents one caller read in this base, the most reads first — the caller ${filter.token}.`
      : 'The callers that read this base’s documents, the most reads first; a token that read nothing of it stands last.'
  return filter.path
    ? `The callers that read ${filter.path} in this base, the most reads first.`
    : 'This base’s documents by their reads — one nobody read is the oldest and stands first — each with the callers that read it.'
}

// rowsOf is the answer's rows as the page draws them, whatever side they came by: the callers that read the base
// (their id, the name as the journal spells it, the documents each read), the documents with their own figures —
// opened, shown (both legs of the search; they name no caller) — and their readers, one caller's documents, or
// one document's readers. A session stands by the journal alone, under its actor with no id. What is not a row is
// left out; the order is the route's.
export function rowsOf(answer, filter) {
  const n = (v) => (Number.isFinite(v) ? v : 0)
  const list = (v) => (Array.isArray(v) ? v : []).filter((r) => r && typeof r === 'object')
  const at = (v) => (typeof v === 'string' && v ? v : null)
  const caller = (r) => ({ key: word(r.token_id) || String(r.actor ?? ''), id: word(r.token_id), actor: String(r.actor ?? '') })
  const callers = (rows) => rows.filter((r) => caller(r).key).map((r) => ({ ...caller(r), reads: n(r.reads), last_read_at: at(r.last_read_at) }))
  if (filter.by === BY_TOKEN) {
    if (filter.token)
      return list(answer?.documents)
        .filter((r) => typeof r.path === 'string')
        .map((r) => ({ key: r.path, path: r.path, reads: n(r.reads), last_read_at: at(r.last_read_at) }))
    return callers(list(answer?.readers)).map((row, i) => ({ ...row, documents: n(list(answer?.readers)[i]?.documents) }))
  }
  if (filter.path) return callers(list(answer?.readers))
  return list(answer?.documents)
    .filter((r) => typeof r.path === 'string')
    .map((r) => ({
      key: r.path,
      path: r.path,
      opened: n(r.reads?.opened),
      shown: n(r.reads?.shown_vector) + n(r.reads?.shown_word),
      readers: n(r.readers),
    }))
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
