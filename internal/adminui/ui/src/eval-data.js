// The Eval screen's arithmetic (/eval): the filter an address carries, the address the page asks, the rows of a
// page and the figures as the page draws them, the words of its states and the list after a page more. Pure
// functions over the answer of GET /api/admin/bundles/{slug}/eval — the base's figures and a page of its cases —
// so that the page writes none of these words or figures itself and the node tests hold them. Identifiers and
// numbers alone come through: never a content and never a question's text — the route selects none.
import { withInspect } from './inspect.js'

const enc = encodeURIComponent

// PAGE is what the screen asks of the route at a time: the route's own page (a hundred, when none is asked).
export const PAGE = 100

// The five results an address names. REGRESSED and UNRUN name no result a run writes: a case that regressed is one
// the last run did not solve — solved at the run before —, and unrun is the empty result's word in an address.
export const REGRESSED = 'regressed'
export const NOT_SOLVED = 'not_solved'
export const TARGET_MISSING = 'target_missing'
export const UNRUN = 'unrun'
export const SOLVED = 'solved'

// RESULTS is the switch of the filter, in the order the page's rows stand.
export const RESULTS = [REGRESSED, NOT_SOLVED, TARGET_MISSING, UNRUN, SOLVED]

// RESULT_WORDS names a result in the page's voice — the Misses block's words for their model.
export const RESULT_WORDS = {
  [SOLVED]: 'Solved at the last run',
  [NOT_SOLVED]: 'Not solved at the last run',
  [TARGET_MISSING]: 'Target missing from the base',
  [UNRUN]: 'Not run yet',
  [REGRESSED]: 'Regressed at the last run',
}

// HELP says what the page counts: the help line under the lede, on every view of the screen.
export const HELP =
  'A figure is the mark the last run over the reviewed set left on each regression case of the base: solved when its file is among the first five under its section. The page computes nothing.'

// NO_HISTORY stands where a history would: the tree keeps the last run’s mark alone, and one command writes it.
export const NO_HISTORY = 'No run before the last is kept. capsa eval run --cases <base> over the reviewed set writes each case’s mark anew.'

// The empty states: a base with no case, a base whose cases no run answered, and a filter whose page is empty.
export const NO_CASES = 'No regression case of this base yet'
export const NO_RUN = 'No run over the reviewed set yet'
export const EMPTY_FILTER = 'No case of this base stands so at the last run'

// word is a value as the route takes it back: its spaces, '' for anything that is not a string.
const word = (v) => (typeof v === 'string' ? v.trim() : '')

// at is a stamp of an answer: a string that stands, else null.
const at = (v) => (typeof v === 'string' && v ? v : null)

const n = (v) => (Number.isFinite(v) ? v : 0)

// filterOf is the screen's filter read from an address's query — the URL is the filter, as the catalogue's: the
// result (`result`; every case when absent or anything but the five). The page never asks a result the route
// refuses: one that is not of the five is left out.
export function filterOf(search) {
  const q = new URLSearchParams(String(search ?? ''))
  const result = word(q.get('result'))
  return { result: RESULTS.includes(result) ? result : '' }
}

// queryOf is the query of a filter: the result where one stands. Asked of the route (`own` is false), the page's
// bound stands beside it; the console's own address carries the filter alone.
function queryOf({ result }, own = false) {
  const q = new URLSearchParams()
  if (result) q.set('result', result)
  if (!own) q.set('limit', String(PAGE))
  return q
}

// evalURL is the route's address — the filter, the page's bound and, where a page stands after one, its cursor —
// asked inspected while the switch is on, as every read of the console.
export function evalURL(slug, filter, { cursor, inspect = false } = {}) {
  const q = queryOf(filter)
  if (cursor) q.set('cursor', cursor)
  return withInspect(`/api/admin/bundles/${enc(slug)}/eval?${q}`, inspect)
}

// screenURL is the console's own address of a filter: a link to it survives a reload.
export const screenURL = (slug, filter) => {
  const query = queryOf(filter, true).toString()
  return `/eval/${enc(slug)}${query ? `?${query}` : ''}`
}

// searchURL is the Search page's address for a base — by its slug, an identifier alone: the Misses block there
// draws a case's question, which this page never does.
export const searchURL = (slug) => `/search?bundle=${enc(slug)}`

// browseURL is the catalogue's address of a document — the way a row's path leads. A key ending in `.md` goes as
// its file's address (`one.md.md`): the server takes one suffix off (router.jsx, addressOf).
export function browseURL(slug, key) {
  const k = String(key || '')
  const address = (/(^|\/)[^/]*\.md$/.test(k) ? `${k}.md` : k).split('/').map(enc).join('/')
  return `/browse/${enc(slug)}/${address}`
}

// LEDES names a filtered page's rows; the unfiltered page names the order of them all.
const LEDES = {
  [REGRESSED]: 'The cases that regressed at the last run — solved at the run before, not at the last —, each by its id.',
  [NOT_SOLVED]: 'The cases the last run did not solve — the ones that regressed first —, each by its id.',
  [TARGET_MISSING]: 'The cases whose target is gone from the base, each by its id.',
  [UNRUN]: 'The cases no run has answered — kept since the last run, or never run —, each by its id.',
  [SOLVED]: 'The cases the last run solved — the file among the first five under its section —, each by its id.',
}

// lede is the page's first line under its title: what the rows are, and in what order.
export const ledeOf = (filter) =>
  LEDES[filter.result] ??
  'This base’s regression cases as the last run left them — a case that regressed first, then the ones not solved, a target gone from the base, the ones no run answered, the solved; each by its id.'

// figuresOf is the base's figures, whatever the page's filter: every case by the result it stands at, the cases
// that regressed — among the ones not solved —, and when a run last wrote.
export function figuresOf(answer) {
  const f = answer?.figures && typeof answer.figures === 'object' ? answer.figures : {}
  return {
    cases: n(f.cases),
    solved: n(f.solved),
    notSolved: n(f.not_solved),
    targetMissing: n(f.target_missing),
    unrun: n(f.unrun),
    regressed: n(f.regressed),
    lastRunAt: at(f.last_run_at),
  }
}

// countOf is a result's figure: as long as the page the filter of that result draws.
export function countOf(figures, result) {
  switch (result) {
    case REGRESSED:
      return n(figures?.regressed)
    case NOT_SOLVED:
      return n(figures?.notSolved)
    case TARGET_MISSING:
      return n(figures?.targetMissing)
    case UNRUN:
      return n(figures?.unrun)
    case SOLVED:
      return n(figures?.solved)
  }
  return 0
}

// rowsOf is the answer's rows as the page draws them: identifiers, stamps and the last run's mark — never a
// question's text. A case no run answered stands as unrun, whatever its empty result. What is not a row is left
// out; the order is the route's.
export function rowsOf(answer) {
  return (Array.isArray(answer?.cases) ? answer.cases : [])
    .filter((r) => r && typeof r === 'object' && Number.isFinite(r.id))
    .map((r) => {
      const result = word(r.result)
      return {
        key: r.id,
        id: r.id,
        path: String(r.path ?? ''),
        section: word(r.section),
        tool: word(r.tool),
        mode: word(r.mode),
        keptBy: word(r.kept_by),
        keptAt: at(r.kept_at),
        result: RESULT_WORDS[result] ? result : UNRUN,
        resultAt: at(r.result_at),
        regressed: r.regressed === true,
      }
    })
}

// wordOf is how a case stands after the last run: one that regressed says so before anything else.
export const wordOf = (row) => (row.regressed ? RESULT_WORDS[REGRESSED] : RESULT_WORDS[row.result] ?? RESULT_WORDS[UNRUN])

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
