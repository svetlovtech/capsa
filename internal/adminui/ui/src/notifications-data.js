// The notification centre's arithmetic: the three reads, the window, the seen
// keys and the count — pure functions over the answers of three routes that
// stand (the change feed, the journal and the misses), run by `npm test`
// (node --test, no dependency). The centre stores nothing on the server and
// asks nothing on a timer: it is read once when the shell mounts and again
// when its panel opens. What was seen is the browser's memory alone. The
// misses' words are content: they are drawn as text nodes and never reach a
// storage — the key of a miss is its entry's id, never its words.

import { MAX_ROWS, pageURL, windowSince } from './journal-data.js'
import { missUrl } from './misses-data.js'

// The window: seven days.
export const WINDOW_DAYS = 7
export const WINDOW_MS = WINDOW_DAYS * 86400000

// FEED_LIMIT and MISSES_LIMIT are what one read asks of its route: the feed's
// newest page, and the misses' first page.
export const FEED_LIMIT = 200
export const MISSES_LIMIT = 20

// JANITOR is the audit actor of the lease janitor: its write puts a task back
// to open as a new version.
export const JANITOR = 'process:lease-janitor'

// IMPORT is a journal row's name for an import over the HTTP API — the
// route's pattern as the journal names it.
const IMPORT = /^POST \/api\/(?:admin|v1)\/bundles\/\{slug\}\/import$/

// feedURL is the change feed's newest page: the newest rows first, has_more
// when older ones wait.
export const feedURL = () => `/api/admin/changes?newest&limit=${FEED_LIMIT}`

// missReadURL is the misses' first page of the window, read as the misses page reads it.
export const missReadURL = () => missUrl(WINDOW_DAYS, MISSES_LIMIT)

// readJournal reads the journal's window as the journal screen does: the
// baseline names the head, then the rows after the bound — the API's alone,
// for an import is a route's call. A read that fails refuses the whole, and
// the group says so.
export async function readJournal(get) {
  const base = await get(pageURL({ limit: 1 }))
  const head = typeof base?.next === 'number' ? base.next : 0
  return get(pageURL({ since: windowSince(head), kind: 'api', limit: MAX_ROWS }))
}

// readAll asks the three routes at once and answers each as it came: a
// route's answer in `data`, its failure in `error` — one that fails leaves
// the other two standing.
export async function readAll(get) {
  const settled = await Promise.allSettled([get(feedURL()), readJournal(get), get(missReadURL())])
  const one = (s) => (s.status === 'fulfilled' ? { data: s.value, error: null } : { data: null, error: s.reason })
  const [feed, journal, misses] = settled.map(one)
  return { feed, journal, misses }
}

// inWindow says whether a row's time stands inside the window: a row of six
// days ago is in, one of eight days out. A time that does not parse is out.
export function inWindow(at, now = Date.now()) {
  const t = new Date(at).getTime()
  return Number.isFinite(t) && now - t <= WINDOW_MS
}

// failed is an import row's failure: the route's answer of the class of an
// error (5xx). A refusal (4xx) is not a failure — nothing was changed.
const failed = (status) => Number(status) >= 500 && Number(status) <= 599

// expiredLeases is the first group of the feed's newest page: the rows
// inside the window whose actor is the janitor's. The group is cut — `more`
// — when the page's oldest row is still inside the window and the feed says
// more: older expired leases may wait past the page.
export function expiredLeases(feed, now = Date.now()) {
  const page = feed?.data
  const changes = Array.isArray(page?.changes) ? page.changes : []
  const rows = changes
    .filter((c) => c?.actor === JANITOR && inWindow(c.at, now))
    .map((c) => ({ key: `lease:${c.cursor}`, bundle: c.bundle || '', path: c.path || '', at: c.at, version: c.version }))
  const oldest = changes[changes.length - 1]
  const more = Boolean(page?.has_more) && Boolean(oldest) && inWindow(oldest.at, now)
  return { rows, more, error: feed?.error || null }
}

// failedImports is the second group of the journal's window: the API rows
// of imports inside the window whose status says the failure. The page comes
// oldest first, so its first row is the oldest.
export function failedImports(journal, now = Date.now()) {
  const page = journal?.data
  const entries = Array.isArray(page?.journal) ? page.journal : []
  const rows = entries
    .filter((e) => e?.kind === 'api' && IMPORT.test(String(e?.name || '')) && failed(e.status) && inWindow(e.at, now))
    .map((e) => ({ key: `import:${e.seq}`, bundle: e.bundle || '', at: e.at, status: String(e.status), seq: e.seq }))
  const oldest = entries[0]
  const more = Boolean(page?.has_more) && Boolean(oldest) && inWindow(oldest.at, now)
  return { rows, more, error: journal?.error || null }
}

// newMisses is the third group: the misses' rows of the window, each by the
// id of its newest ask. The row itself is kept for the way to the misses
// page — the page's memory alone (misses-data.js, handOff).
export function newMisses(misses) {
  const page = misses?.data
  const list = Array.isArray(page?.rows) ? page.rows : []
  const rows = list
    .filter((m) => m && m.entry != null)
    .map((m) => ({ key: `miss:${m.entry}`, words: String(m.query ?? ''), times: Number(m.times) || 0, bundle: m.bundle || '', at: m.last_at, row: m }))
  return { rows, more: Boolean(page?.more || page?.next_cursor), error: misses?.error || null }
}

// centreOf is the panel's model: three groups, each with its rows, whether
// it is cut, and its error.
export function centreOf(answers, now = Date.now()) {
  return {
    leases: expiredLeases(answers?.feed, now),
    imports: failedImports(answers?.journal, now),
    misses: newMisses(answers?.misses),
  }
}

// What was seen: the browser's storage, one key by the login and the row's
// key — never the words of a miss. `memory` is that storage, or null where the
// browser refuses it; it is reached here alone, so a key is made by seenKey
// and by nothing else. A storage that refuses keeps the count as it stands.
export function memory() {
  try {
    return globalThis.localStorage
  } catch {
    return null
  }
}

export const SEEN_PREFIX = 'capsa.notifications.seen'
// A login's dot is escaped, so the key's parts never run into one another.
const part = (text) => encodeURIComponent(text).replace(/\./g, '%2E')
export const seenKey = (login, key) => `${SEEN_PREFIX}.${part(login)}.${key}`

export function isSeen(storage, login, key) {
  try {
    return storage.getItem(seenKey(login, key)) === '1'
  } catch {
    return false
  }
}

export function markSeen(storage, login, keys) {
  try {
    for (const key of keys) storage.setItem(seenKey(login, key), '1')
  } catch {
    // The rows stay to see; nothing else changes.
  }
}

// unseen is the count of the rows not yet seen: by group, and their sum — the
// rows the three reads kept, and the page computes no other number.
export function unseen(centre, storage, login) {
  const out = { leases: 0, imports: 0, misses: 0, total: 0 }
  for (const name of Object.keys(out).filter((n) => n !== 'total')) {
    for (const row of centre?.[name]?.rows || []) {
      if (!isSeen(storage, login, row.key)) {
        out[name]++
        out.total++
      }
    }
  }
  return out
}

// everyKey is the key of every row of the centre — what «Mark all seen» marks.
export const everyKey = (centre) => Object.values(centre || {}).flatMap((group) => (group?.rows || []).map((row) => row.key))
