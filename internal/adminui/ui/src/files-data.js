// The Files screen's arithmetic (/files/<slug>): the addresses it asks, a page's rows after a page more, the
// words of a file's size, of a connection's state and of a sync's answer. Pure functions over the answers of
// GET /api/admin/bundles/{slug}/assets and …/connections, so that the page writes none of these words itself and
// the node tests hold them. The page asks the admin API alone, and never a file's bytes: no address here ends
// in a content query or in a hash.
import { withInspect } from './inspect.js'

const enc = encodeURIComponent

// PAGE is what the screen asks of the listing at a time: the route's own page (store.AssetPageLimit).
export const PAGE = 100

// base is the admin API's prefix of a base's routes.
const base = (slug) => `/api/admin/bundles/${enc(slug)}`

// assetsURL is the listing's address — the page's bound, the filters and, where a page stands after one, its
// cursor — asked inspected while the switch is on, as every read of the console. A filter that is empty asks
// nothing: the address carries no empty name.
export function assetsURL(slug, { cursor, state, connection, inspect = false } = {}) {
  const q = new URLSearchParams({ limit: String(PAGE) })
  if (state) q.set('state', state)
  if (connection) q.set('connection', String(connection))
  if (cursor) q.set('cursor', cursor)
  return withInspect(`${base(slug)}/assets?${q}`, inspect)
}

// connectionsURL is the address of a base's connections: one read, no cursor.
export const connectionsURL = (slug, { inspect = false } = {}) => withInspect(`${base(slug)}/connections`, inspect)

// connectionURL is a connection's own address — the pause, the resume, the secret and the forget go through it.
export const connectionURL = (slug, id) => `${base(slug)}/connections/${enc(id)}`

// syncURL is the address of «Sync now».
export const syncURL = (slug, id) => `${connectionURL(slug, id)}/sync`

// ASSET_STATES is every state the table keeps, as the route names it. A state outside this list is drawn as it
// came — never as one of these.
export const ASSET_STATES = ['pending', 'read', 'embedded', 'failed', 'gone']

// CONNECTION_STATES is every state a connection stands at, as the API names it.
export const CONNECTION_STATES = ['active', 'paused', 'refused']

// assetsOf is the page's rows: the answer's `assets`, or an empty list.
export const assetsOf = (page) => (Array.isArray(page?.assets) ? page.assets : [])

// mergePage puts the page that follows over the rows shown, once each by id, in the route's order.
export function mergePage(shown, page) {
  const seen = new Set()
  const out = []
  for (const r of [...(Array.isArray(shown) ? shown : []), ...assetsOf(page)]) {
    if (!r || seen.has(r.id)) continue
    seen.add(r.id)
    out.push(r)
  }
  return out
}

// nextOf is the cursor of the page that follows, or null when the answer names none: the list is whole.
export function nextOf(page) {
  return typeof page?.next_cursor === 'string' && page.next_cursor ? page.next_cursor : null
}

// connectionsOf is the panel's rows: the answer's `connections`, or an empty list.
export const connectionsOf = (answer) => (Array.isArray(answer?.connections) ? answer.connections : [])

// providersOf is the list the server names: the answer's `providers`, each once, in its order — never a list
// written here, which would lie the day a provider is added.
export const providersOf = (answer) => (Array.isArray(answer?.providers) ? answer.providers.map(String) : [])

// connectionTitle is what a row of a file says of its connection: the title of the connection whose id is the
// file's, else its kind (`upload`), else «no connection» — a connection forgotten leaves the id empty.
export function connectionTitle(row, connections) {
  const kind = String(row?.kind || 'no connection')
  if (!row?.connection_id) return kind === 'connection' ? 'no connection' : kind
  // The connections not read yet — their panel is loading, or failed — name no title: the row says a
  // connection, never that it is forgotten.
  if (!Array.isArray(connections)) return 'a connection'
  const c = connections.find((x) => x?.id === row.connection_id)
  if (!c) return 'a forgotten connection'
  const t = String(c.title || '').trim()
  return t || kind
}

// sizeWords is a file's size in bytes as the page shows it — the bytes in the browser's words; the number is
// formatted by the page, tabular. «—» for a size that is not one.
export function sizeWords(size) {
  if (!Number.isFinite(size) || size < 0) return '—'
  return `${new Intl.NumberFormat(undefined).format(size)} B`
}

// pathSegments is a file's path as its source knows it, cut for the drawing: the segments without the empty
// ones, each as it came — the page renders them as text.
export const pathSegments = (p) => String(p || '').split('/').filter(Boolean)

// hasDocument says whether a row has a document to go to: a concept's path, and not one the source lost — its
// concept is in the trash.
export const hasDocument = (row) => Boolean(row?.concept_path) && row?.state !== 'gone'

// cursorWords is the cursor's place as the page says it: when it last moved, or that no pass has kept one yet.
export function cursorWords(cursorAt) {
  if (!cursorAt) return 'No pass has kept a cursor yet'
  const d = new Date(cursorAt)
  return Number.isNaN(d.getTime()) ? 'No pass has kept a cursor yet' : `Cursor last moved ${d.toISOString()}`
}

// syncWords is the line after «Sync now»: the counts the route answered, in words.
export function syncWords(counts) {
  const n = (v) => (Number.isInteger(v) && v >= 0 ? v : 0)
  const changes = n(counts?.changes)
  const created = n(counts?.created)
  const updated = n(counts?.updated)
  const gone = n(counts?.gone)
  return `${changes} ${changes === 1 ? 'change' : 'changes'} — ${created} new, ${updated} changed, ${gone} gone`
}

// filesTo is the console's address of a base's page under a filter: the filter is the address's — a bookmark
// keeps it — and the cursor never stands in it.
export function filesTo(slug, { state, connection } = {}) {
  const q = new URLSearchParams()
  if (state) q.set('state', state)
  if (connection) q.set('connection', String(connection))
  const s = q.toString()
  return `/files/${enc(slug)}${s ? `?${s}` : ''}`
}

// filterOf reads the page's filter from its address — ?state= one of the five and ?connection= an id — and
// drops what the route would refuse; the page asks nothing ill-formed.
export function filterOf(search) {
  const q = new URLSearchParams(String(search || ''))
  const state = q.get('state')
  const connection = q.get('connection')
  return {
    state: ASSET_STATES.includes(state) ? state : '',
    connection: /^[1-9]\d*$/.test(connection || '') ? connection : '',
  }
}

// mimeTypesOf is the field of the mime types as the door takes it: split by commas and lines, each trimmed,
// the empty ones out.
export const mimeTypesOf = (text) =>
  String(text || '')
    .split(/[\n,]/)
    .map((t) => t.trim())
    .filter(Boolean)

// maxMBOf is the field of the bound as the door takes it: the whole megabytes typed, 0 for what is not one.
export function maxMBOf(text) {
  const t = String(text || '').trim()
  return /^\d+$/.test(t) ? Number(t) : 0
}

// secretOf is the field of a secret as the door takes it: the provider's JSON as it was typed. What is not
// JSON is a problem said in the dialog; the text is dropped with the call that carried it.
export function secretOf(text) {
  const t = String(text || '').trim()
  if (!t) return { problem: 'The secret is due: the provider’s JSON, as its page gives it.' }
  try {
    return { value: JSON.parse(t) }
  } catch {
    return { problem: 'The secret is not JSON: paste it as the provider gives it.' }
  }
}

// newSecretBody is the body that gives a refused connection its new secret: the secret, and the state
// `active`. The store makes a row active only where the body's state says so — without it a refused row stays
// refused, with neither Sync nor Resume — and a row made active is due for a pass now. What the body leaves
// out stays the connection's.
export const newSecretBody = (value) => ({ secret: value, state: 'active' })

// basesOf is /files's list: the bases the session is answered, by slug, a row without one left out.
export function basesOf(list) {
  return (Array.isArray(list) ? list : [])
    .map((b) => ({ slug: b?.slug, title: String(b?.title || '') }))
    .filter((b) => b.slug)
    .sort((a, b) => (a.slug < b.slug ? -1 : a.slug > b.slug ? 1 : 0))
}
