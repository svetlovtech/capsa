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

// attemptLine is the counts by attempt of the answer — its `attempts` — as one line: how many of the
// window's searches found nothing and how many weakly, their shares of the searches, and the recoveries, a
// search with hits after an empty ask of the same words, base, tool and mode. Each ask is a search of its
// own, whatever line its words are a word of: the list's own counts are of the lines. It comes back as
// parts, a figure and the words after it, so the screen draws each figure as a number and every word of the
// API as text. A window without a search — and an answer without the counts — has no line.
export function attemptLine(attempts, days) {
  if (!attempts || attempts.searches === 0) return []
  const figure = (n) => n.toLocaleString()
  const share = (rate) => `${(rate * 100).toFixed(1)} %`
  const window = attempts.searches === 1 ? ` search in the last ${days} days · ` : ` searches in the last ${days} days · `
  return [
    { figure: figure(attempts.searches), words: window },
    { figure: figure(attempts.empty), words: ` found nothing (${share(attempts.empty_rate)}) · ` },
    { figure: figure(attempts.weak), words: ` answered weakly (${share(attempts.weak_rate)}) · ` },
    { figure: figure(attempts.recovered), words: ' answered again with hits after an empty ask' },
  ]
}

// sentence is a line of parts as one reads it.
export function sentence(parts) {
  return parts.map((part) => part.figure + part.words).join('')
}

// MISS_CAVEAT is what a recovery does not prove: the sentence the screen carries under the counts when
// they hold one.
export const MISS_CAVEAT = 'A later result can reflect changed filters and does not prove relevance.'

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

// The reviewed set: the cases an editor kept from the misses of a base, asked again by
// `capsa eval run --cases <slug>` before a retrieval change. A case is kept from a logged
// search — the service reads the question, the base, the tool and the mode from the log — so
// a keep sends the entry's id, the intended file and, when one is chosen, its section alone.

// casesUrl is the reviewed set's one read: the cases of the base, oldest first.
export function casesUrl(slug) {
  return `/api/admin/eval/cases?bundle=${encodeURIComponent(slug)}`
}

// caseKeep is what a save sends. The question's text is never in it.
export function caseKeep(entry, path, section) {
  const body = { entry, path }
  if (section) body.section = section
  return body
}

// canKeep says whether a row of the misses offers the way: the session holds the admin scope, and the
// search was of one base that stands — a search of every base keeps no case, and neither does one of a
// base that is gone.
export function canKeep(row, admin) {
  return !!admin && !!row.bundle && !row.bundle_gone
}

// previewOf is what the dialog shows before Save — exactly what will be kept: the question, the base,
// the tool, the mode, the file and, when one is chosen, the section. A part is a label and a text: the
// words of the log are drawn as text nodes, never as markup.
export function previewOf(row, path, section) {
  const parts = [
    { label: 'Question', value: row.query },
    { label: 'Base', value: row.bundle },
    { label: 'Tool', value: row.tool },
    { label: 'Mode', value: row.mode },
    { label: 'File', value: path },
  ]
  if (section) parts.push({ label: 'Section', value: section })
  return parts
}

// The keep's reads, the identifiers alone in every address: the base's concepts (the listing route that
// stands), one concept's file — its headings are read of its body — and the log, by the row's tool and mode.
// A miss's row carries no id of a logged search, so the dialog finds the row's newest ask on the log's pages,
// newest first, and sends its id to the keep. The question's text is never in an address.
export function conceptsUrl(slug) {
  return `/api/admin/bundles/${encodeURIComponent(slug)}/concepts`
}

export function conceptUrl(slug, path) {
  return `${conceptsUrl(slug)}/${String(path).split('/').map(encodeURIComponent).join('/')}`
}

export function logUrl(tool, mode, before, limit) {
  const params = new URLSearchParams({ tool, mode, limit: String(limit) })
  if (before) params.set('before', String(before))
  return `/api/admin/queries?${params}`
}

export function caseUrl(id) {
  return `/api/admin/eval/cases/${id}`
}

// A page of the log and the pages a keep walks at most before it says the search is out of reach.
export const LOG_PAGE = 500
export const LOG_PAGES = 20

// sameInstant is whether two stamps of the API name one moment, whatever their offset.
export function sameInstant(a, b) {
  const x = new Date(a).getTime()
  return Number.isFinite(x) && x === new Date(b).getTime()
}

// entryOf is the row's newest ask on a page of the log: the entry of the row's words, tool, mode and
// moment — all four, for the same words are asked of another base too, and a keep takes the entry's
// base. null when the page has it not. The words are compared in the page's memory; they are sent nowhere.
export function entryOf(queries, row) {
  return (
    (queries || []).find((q) => q.query === row.query && q.tool === row.tool && q.mode === row.mode && sameInstant(q.created_at, row.last_at)) || null
  )
}

// ATX is a heading line as the file writes it: one to six hashes, a space or a tab, then the title.
const ATX = /^(#{1,6})([ \t].*)$/
const CLOSING = /[ \t]+#+$/

// headingsOf is a body's ATX headings, in order, as a keep accepts a section: a code fence keeps its `#`
// lines, a leading frontmatter is left out, and a closing run of hashes is not the title's.
export function headingsOf(content) {
  const lines = String(content || '').split(/\r\n|\n|\r/)
  const out = []
  let fence = false
  let front = lines[0] === '---'
  for (const line of lines) {
    if (front) {
      if (line === '---') front = false
      continue
    }
    if (/^(```|~~~)/.test(line)) {
      fence = !fence
      continue
    }
    const m = !fence && ATX.exec(line)
    if (!m) continue
    const title = line.slice(m[1].length).trim().replace(CLOSING, '').trim()
    if (title) out.push(title)
  }
  return out
}

// FILES_SHOWN bounds the picker's list: the base's concepts are many, and the words narrow them.
export const FILES_SHOWN = 50

// filesOf is the picker's list: the base's concepts whose path or title carries the words — in any case —
// and, with none, the first of them.
export function filesOf(concepts, words) {
  const w = String(words || '').trim().toLowerCase()
  const all = (concepts || []).filter((c) => c && c.path)
  const hit = w ? all.filter((c) => c.path.toLowerCase().includes(w) || String(c.title || '').toLowerCase().includes(w)) : all
  return hit.slice(0, FILES_SHOWN)
}

// fileLine is a concept as the picker writes it: its path, and the title after it when the file has one
// of its own.
export function fileLine(c) {
  return c.title && c.title !== c.path ? `${c.path} — ${c.title}` : c.path
}

// RESULT_WORDS is how the last run found a case, by its result as the route writes it; a case no run
// answered has the empty result.
const RESULT_WORDS = {
  '': 'Not run yet',
  solved: 'Solved at the last run',
  not_solved: 'Not solved at the last run',
  target_missing: 'Target missing from the base',
}

// caseLine is how a case stands after the last run over the reviewed set: a case that regressed — solved
// at the run before and not now — says so before anything else; a target gone from the base is named
// apart from a miss.
export function caseLine(c) {
  if (c.regressed) return 'Regressed at the last run'
  return RESULT_WORDS[c.result] ?? RESULT_WORDS['']
}
