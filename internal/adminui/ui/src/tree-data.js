// The Tree screen's arithmetic (/tree): the filter an address carries, the address the page asks, a row's name
// and its share among the rows of its level, a size in words and the way to the rest of a cut page. Pure
// functions over the answer of GET /api/admin/bundles/{slug}/tree — the prefix asked and the levels under it, to
// the depth asked, each a folder's path with the documents under it and their bytes — so that the page writes
// none of these figures itself and the node tests hold them.
import { withInspect } from './inspect.js'

const enc = encodeURIComponent

// MAX_DEPTH is the deepest level the screen asks: the route's own grammar, 1 to 8.
export const MAX_DEPTH = 8

// DEPTH is the depth of an address that names none: the direct children of the prefix.
export const DEPTH = 1

// folderOf is a prefix as the route echoes it: a folder's path with a slash at its end, '' for the bundle's root.
export const folderOf = (prefix) => {
  const p = String(prefix ?? '').replace(/^\/+|\/+$/g, '')
  return p ? `${p}/` : ''
}

// inDepth says whether a depth is one the route answers: a whole number from 1 to MAX_DEPTH.
const inDepth = (depth) => Number.isInteger(depth) && depth >= 1 && depth <= MAX_DEPTH

// queryOf is the query of a filter: the prefix without its slash, the depth when it is not DEPTH alone when
// `own` asks so (the console's address leaves the default out; the route's always says it), and the cursor.
function queryOf({ prefix, depth, after, own }) {
  const q = new URLSearchParams()
  const folder = folderOf(prefix)
  if (folder) q.set('prefix', folder.slice(0, -1))
  if (inDepth(depth) && (!own || depth !== DEPTH)) q.set('depth', String(depth))
  if (after) q.set('after', after)
  const query = q.toString()
  return query ? `?${query}` : ''
}

// cursorOf is the cursor of an address as the route answers one — a folder's path with a slash at its end, or "/"
// for the root's row — and '' for anything else: the first page.
const cursorOf = (after) => {
  const a = String(after ?? '')
  return a === '/' || (a !== '' && folderOf(a) === a) ? a : ''
}

// filterOf is the screen's filter read from an address's query — the URL is the filter, as Browse's: the prefix
// (a folder, its last slash there or not), the depth and the cursor, the last prefix the page before showed. What
// the grammar refuses is the default and never an error: an address that makes sense of nothing shows the root at
// one level, its first page.
export function filterOf(search) {
  const q = new URLSearchParams(String(search ?? ''))
  const depth = Number(q.get('depth'))
  return { prefix: folderOf(q.get('prefix')).slice(0, -1), depth: inDepth(depth) ? depth : DEPTH, after: cursorOf(q.get('after')) }
}

// treeURL is the read's address — the filter, the depth always said, and where a page stands after one its
// cursor: the last prefix the page before showed — asked inspected while the switch is on, as every read of
// the console.
export function treeURL(slug, { prefix, depth = DEPTH, after, inspect = false } = {}) {
  return withInspect(`/api/admin/bundles/${enc(slug)}/tree${queryOf({ prefix, depth, after })}`, inspect)
}

// screenURL is the console's own address of a filter: a row opens its level by it, the way to the rest of a cut
// page goes by it, and a link to it survives a reload.
export const screenURL = (slug, filter = {}) => `/tree/${enc(slug)}${queryOf({ ...filter, own: true })}`

// nameOf is a row's name as the screen writes it: the folder's last segment; the root is the bundle itself,
// named by its slug.
export function nameOf(prefix, slug) {
  const segs = String(prefix ?? '').split('/').filter(Boolean)
  return segs.length ? segs[segs.length - 1] : String(slug ?? '')
}

// rowsOf is the answer's rows with their share: a row's bar is its bytes over the largest of the rows at its
// level — the same depth — so the rows of a level are compared among themselves, and the root, alone at its
// own, is whole. What is not a row is left out; the order is the route's, the paths'.
export function rowsOf(answer) {
  const count = (n) => (Number.isFinite(n) ? n : 0)
  const rows = (Array.isArray(answer?.rows) ? answer.rows : []).filter((r) => r && typeof r.prefix === 'string')
  const largest = new Map()
  for (const r of rows) largest.set(r.depth, Math.max(largest.get(r.depth) ?? 0, count(r.bytes)))
  return rows.map((r) => ({
    prefix: r.prefix,
    depth: Number.isInteger(r.depth) ? r.depth : 0,
    documents: count(r.documents),
    bytes: count(r.bytes),
    share: largest.get(r.depth) > 0 ? count(r.bytes) / largest.get(r.depth) : 0,
  }))
}

// STEPS is the ladder of a size in words: the bytes of documents as the database holds them, by 1024.
const STEPS = ['B', 'KiB', 'MiB', 'GiB', 'TiB']

// sizeOf is a size in words — a whole number of bytes to the thousand, then one figure past a KiB and none past
// a hundred of a step.
export function sizeOf(bytes) {
  let n = Number.isFinite(bytes) ? bytes : 0
  let step = 0
  while (n >= 1024 && step < STEPS.length - 1) {
    n /= 1024
    step += 1
  }
  return step === 0 ? `${n.toLocaleString('en-US')} B` : `${n.toFixed(n >= 100 ? 0 : 1)} ${STEPS[step]}`
}

// nextOf is the way to the rest of a cut page: the route's next_after, the last prefix the page showed; null on
// the last page.
export const nextOf = (answer) =>
  answer?.truncated && typeof answer.next_after === 'string' && answer.next_after ? answer.next_after : null
