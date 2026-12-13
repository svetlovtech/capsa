// What the agents asked and did not find, apart from its drawing — pure
// functions, run by `npm test` (node --test, no dependency). A row of the list
// is a line of the answer of `GET /api/admin/queries/misses`: the words, the
// base by its slug or `bundle_gone` when the base was deleted, the tool, the
// mode and the counts. The words are content: they reach Search through the
// page's memory alone — never an address, a link or a history row.

// The windows of Search's block: seven days, as the card and the hook read
// them, and thirty.
export const MISS_DAYS = [7, 30]

// missUrl is the list's one read: the window, the page's bound and the cursor.
export function missUrl(days, limit, cursor) {
  const params = new URLSearchParams({ days: String(days), limit: String(limit) })
  if (cursor) params.set('cursor', cursor)
  return `/api/admin/queries/misses?${params}`
}

// legsOf is where the playground runs a row's words again: the leg the search
// was logged in — the log names the word search `fts` — and both legs for any
// other mode, the hybrid's among them.
export function legsOf(mode) {
  const leg = String(mode || '').split('+')[0]
  if (leg === 'fts' || leg === 'word') return ['word']
  if (leg === 'vector') return ['vector']
  return ['vector', 'word']
}

// askOf is what a row asks of the playground: its words, the legs its search
// was logged with and its own base. A search of every base, and one of a base
// that is gone, asks every base. A row runs with these as they are — never
// with what a render has or has not yet left in the screen's fields.
export function askOf(row) {
  return { text: row.query, legs: legsOf(row.mode), bundle: row.bundle || '' }
}

// joined is what the block shows of the pages read so far: the counts and the
// window of the first page — the window's, whatever page was read last —, the
// rows of every page in their order, and the continuation of the LAST page:
// the next page starts after the page the list ends with, and More is gone
// when that page is the last. No pages is nothing read.
export function joined(pages) {
  if (pages.length === 0) return null
  const { next_cursor, ...first } = pages[0]
  return { ...first, next_cursor: pages[pages.length - 1].next_cursor, rows: pages.flatMap((p) => p.rows) }
}

// The way from Today's card to Search: the words wait in the page's memory
// until the screen mounts and takes them.
let waiting = null

export function handOff(row) {
  waiting = askOf(row)
}

export function takeAsk() {
  const ask = waiting
  waiting = null
  return ask
}
