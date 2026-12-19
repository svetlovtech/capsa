// The Trash screen's arithmetic (/trash): the addresses it asks, the day of a deletion in words, the line of a
// row — its days left, the reason it cannot be restored — the one line of the purge, and the list after a
// restore or a page more. Pure functions over the answer of GET /api/admin/bundles/{slug}/trash, so that the
// page writes none of these words itself and the node tests hold them.
import { withInspect } from './inspect.js'

const enc = encodeURIComponent

// PAGE is what the screen asks of the listing at a time: the route's own page (store.TrashPageLimit).
export const PAGE = 100

// path is a concept's address as the page names it by router.jsx's addressOf — each segment encoded on its
// own. A key ending in `.md` goes as its file's address (`one.md.md`): the server takes one suffix off.
const path = (address) => String(address || '').split('/').map(enc).join('/')

// trashURL is the listing's address — the page's bound and, where a page stands after one, its cursor — asked
// inspected while the switch is on, as every read of the console.
export function trashURL(slug, { cursor, inspect = false } = {}) {
  const q = new URLSearchParams({ limit: String(PAGE) })
  if (cursor) q.set('cursor', cursor)
  return withInspect(`/api/admin/bundles/${enc(slug)}/trash?${q}`, inspect)
}

// restoreURL is the address of the restore — the standing route, the one the delete's dialog and memory_restore
// write through — of a concept named by its address. One click, no confirmation: a restore loses nothing.
export const restoreURL = (slug, address) => `/api/admin/bundles/${enc(slug)}/restore/${path(address)}`

// rowName is a row's name: its title, and without one its last segment — a path with no title reads as what it
// is, never as an empty line.
export function rowName(row) {
  const t = String(row?.title || '').trim()
  if (t) return t
  const segs = String(row?.path || '').split('/').filter(Boolean)
  return segs.length ? segs[segs.length - 1] : String(row?.path || '')
}

// DAY is the formatter of the day of a deletion: the date in the browser's words and zone — a calendar day, not
// a stamp (When gives the age).
const DAY = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

// dayOf is the day a document was deleted on, or «—» for a time that is not one.
export function dayOf(at) {
  const d = new Date(at)
  return Number.isNaN(d.getTime()) ? '—' : DAY.format(d)
}

// leftWords is a row's days left to the purge, as the route counts them: the setting's days less the whole days
// of the delete, never below 0. Zero is the day the purge may take it — the worker's next pass.
export function leftWords(days) {
  if (days === 0) return 'Goes at the worker’s next pass'
  if (!Number.isFinite(days) || days < 0) return '—'
  return `${days} ${days === 1 ? 'day' : 'days'} left`
}

// reasonWords is why a row cannot be restored — the route's `reason`, in words. null for a row the restore
// takes, and for a reason the page does not know: the button stands on `restorable` alone.
const REASONS = {
  live: 'A live concept stands at this path: the restore would answer a conflict. Delete it first, if the one in the trash is the one to keep.',
  lease: 'A task’s live lease sits on it: it waits until the lease runs out.',
}
export const reasonWords = (reason) => REASONS[reason] || null

// purgeLine is the one line of what the purge will do, by the setting's days as the route answers them (30 is
// the default, read by the server and never typed here): the worker's pass takes a document for good — its
// chunks, its links and its versions — and the audit log keeps its row. The pass stands about once an hour; no
// route answers when the next one runs, so no date is promised. A server whose setting names no day purges
// nothing.
export function purgeLine(days) {
  if (!Number.isFinite(days) || days < 1)
    return 'No purge runs on this server: a deleted document stays in the trash until it is restored.'
  return `A deleted document stays in the trash for ${days} ${days === 1 ? 'day' : 'days'} after its deletion, then the worker’s pass takes it for good — its chunks, its links and its versions with it; the audit log keeps its row. The pass runs about once an hour. Nothing on this page purges.`
}

// withoutRow is the list after a restore: the row of the path leaves, once whatever page put it there.
export function withoutRow(rows, conceptPath) {
  return (Array.isArray(rows) ? rows : []).filter((r) => r?.path !== conceptPath)
}

// mergePage puts the page that follows over the rows shown, once each by path, in the route's order.
export function mergePage(shown, page) {
  const seen = new Set()
  const out = []
  for (const r of [...(Array.isArray(shown) ? shown : []), ...(Array.isArray(page?.concepts) ? page.concepts : [])]) {
    if (!r || seen.has(r.path)) continue
    seen.add(r.path)
    out.push(r)
  }
  return out
}

// nextOf is the cursor of the page that follows, or null when the answer names none: the list is whole.
export function nextOf(page) {
  return typeof page?.next_cursor === 'string' && page.next_cursor ? page.next_cursor : null
}

// restoreOne is the one click: one call of the restore route through `call` — the page passes api.post, a test its
// own, so the click is held without a browser — of a concept named by its address, answering what the route
// answered.
export const restoreOne = (call, slug, address) => call('POST', restoreURL(slug, address))

// basesOf is /trash's list: the bases the session is answered, by slug, a row without one left out.
export function basesOf(list) {
  return (Array.isArray(list) ? list : [])
    .map((b) => ({ slug: b?.slug, title: String(b?.title || '') }))
    .filter((b) => b.slug)
    .sort((a, b) => (a.slug < b.slug ? -1 : a.slug > b.slug ? 1 : 0))
}

// restoredWords is the line after a click: what came back and where it stands — its version grown by one, as
// the restore's answer says; the version is left out when the answer names none.
export function restoredWords(answer) {
  const v = Number.isInteger(answer?.version) ? answer.version : null
  return v !== null ? `live again in the base, at v${v}.` : 'live again in the base.'
}
