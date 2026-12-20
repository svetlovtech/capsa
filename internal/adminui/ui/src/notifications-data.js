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

// JOURNAL_PAGES is how many pages one read of the journal asks at most: the
// route's cursor runs one way — forward from a cursor, the oldest row first —
// so the window is read by widening the start step by step, a page a step.
export const JOURNAL_PAGES = 5

// readJournal reads the journal's window. The baseline names the head; the
// rows are the API's alone, for an import is a route's call. The route pages
// forward and has no way back, so the read starts where the journal screen's
// window does and widens the start by MAX_ROWS for as long as the oldest row
// read is inside the window — up to JOURNAL_PAGES pages, each covering the
// rows up to the start of the step before it. `more` is true when the cap
// stopped the read inside the window: the rows kept are then a part of it,
// and the panel says so — never that the window is empty. A read that fails
// refuses the whole, and the group says so.
export async function readJournal(get, now = Date.now()) {
  const base = await get(pageURL({ limit: 1 }))
  const head = typeof base?.next === 'number' ? base.next : 0
  const rows = new Map()
  let since = windowSince(head)
  for (let pages = 1; ; pages++) {
    const page = await get(pageURL({ since, kind: 'api', limit: MAX_ROWS }))
    const entries = Array.isArray(page?.journal) ? page.journal : []
    for (const e of entries) if (e && Number.isInteger(e.seq)) rows.set(e.seq, e)
    const answer = { journal: [...rows.values()].sort((a, b) => a.seq - b.seq), next: head, more: false }
    // The window is covered when the oldest row read is before it — or the
    // start is the journal's beginning.
    if (since === 0 || (answer.journal.length > 0 && !inWindow(answer.journal[0].at, now))) return answer
    if (pages >= JOURNAL_PAGES) return { ...answer, more: true }
    since = Math.max(0, since - MAX_ROWS)
  }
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
// more: older expired leases may wait past the page. A row's key names its
// log too: a cursor is local to the log it was read from.
export function expiredLeases(feed, now = Date.now()) {
  const page = feed?.data
  const changes = Array.isArray(page?.changes) ? page.changes : []
  const rows = changes
    .filter((c) => c?.actor === JANITOR && inWindow(c.at, now))
    .map((c) => ({ key: `lease:${c.log ?? ''}:${c.cursor}`, bundle: c.bundle || '', path: c.path || '', at: c.at, version: c.version }))
  const oldest = changes[changes.length - 1]
  const more = Boolean(page?.has_more) && Boolean(oldest) && inWindow(oldest.at, now)
  return { rows, more, error: feed?.error || null }
}

// failedImports is the second group of the journal's window: the API rows
// of imports inside the window whose status is an error. The rows come
// oldest first, and `more` is the read's cut notice (readJournal): the
// journal's cursor runs one way, so a page that cannot say whether the
// window is covered says that it is cut.
export function failedImports(journal, now = Date.now()) {
  const page = journal?.data
  const entries = Array.isArray(page?.journal) ? page.journal : []
  const rows = entries
    .filter((e) => e?.kind === 'api' && IMPORT.test(String(e?.name || '')) && failed(e.status) && inWindow(e.at, now))
    .map((e) => ({ key: `import:${e.seq}`, bundle: e.bundle || '', at: e.at, status: String(e.status), seq: e.seq }))
  return { rows, more: page?.more === true, error: journal?.error || null }
}

// newMisses is the third group: the misses' rows of the window, each by the
// id of its newest ask. `hits` is what that ask found — nothing, or little:
// the route keeps a row for either. The row itself is kept for the way to the
// misses page — the page's memory alone (misses-data.js, handOff).
export function newMisses(misses) {
  const page = misses?.data
  const list = Array.isArray(page?.rows) ? page.rows : []
  const rows = list
    .filter((m) => m && m.entry != null)
    .map((m) => ({ key: `miss:${m.entry}`, words: String(m.query ?? ''), times: Number(m.times) || 0, hits: Number(m.results) || 0, bundle: m.bundle || '', at: m.last_at, row: m }))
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
