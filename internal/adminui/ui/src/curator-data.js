// The curator's mode of Browse: its state and its pure functions. In the mode the open document carries
// a bar of three verdicts — Current, Stale, Duplicate — each one write, and the catalogue's rows a
// checkbox: a mass of them takes Current or Stale after one confirmation, each document its own
// request in the catalogue's order — no route takes a list. The texts of the dialogs stand here, as
// the fold over the answers of a mass, and the one request a verdict makes. Nothing here reaches for
// the address or the API: the page passes `keyOf` (a concept's key as the route reads it back) and the
// call, and a test its own. A Task is never written by the mode.
export const CURRENT = 'current'
export const STALE = 'stale'
export const DUPLICATE = 'duplicate'

// VERDICTS is the bar's three, in its order; MASS is what a mass takes — a mass takes no Duplicate:
// each names its kept one.
export const VERDICTS = [
  { id: CURRENT, label: 'Current', what: 'confirmed current: a verified event is written, and a stale document gets a year' },
  { id: STALE, label: 'Stale', what: 'retired: deprecated, kept readable' },
  { id: DUPLICATE, label: 'Duplicate', what: 'joined into the document it duplicates, or superseded by it' },
]
export const MASS = [CURRENT, STALE]

// mayCheck says whether a row's checkbox stands: a Task's body is the task tools' to write.
export function mayCheck(row) {
  return Boolean(row) && row.type !== 'Task'
}

// toggleChecked is one row's checkbox.
export function toggleChecked(checked, path) {
  const next = new Set(checked)
  if (next.has(path)) next.delete(path)
  else next.add(path)
  return next
}

// standing keeps the checked paths that still stand among the rows and are no Task: a document the
// listing lost, or a Task, leaves the set.
export function standing(checked, rows) {
  const live = new Set((Array.isArray(rows) ? rows : []).filter(mayCheck).map((r) => r.path))
  return new Set([...checked].filter((p) => live.has(p)))
}

// checkedIn is the checked paths in the catalogue's order — the order a mass writes in.
export function checkedIn(checked, rows) {
  return (Array.isArray(rows) ? rows : []).map((r) => r.path).filter((p) => checked.has(p))
}

const base = (slug) => `/api/admin/bundles/${encodeURIComponent(slug)}`
const encPath = (p) => String(p || '').split('/').map(encodeURIComponent).join('/')

// requestOf is the one write a verdict makes of one document, and no write of the mode is unchecked: every
// request carries `expected_version` — the open document's own for Current, Stale and Supersede, the kept path's
// for a merge, each as the catalogue read it — and with no version there is no request (null): the document is
// named as changed, never written. Stale is the standing DELETE route with `superseded_by` — always present,
// empty when no replacement is named: absent, the route puts the document in the trash, and the mode never
// does. keyOf is passed by the page; the default is the path as written.
export function requestOf(verdict, slug, path, o = {}) {
  const key = (o.keyOf || encPath)(path)
  const b = base(slug)
  const version = known(o.version)
  if (verdict === CURRENT) return version && { method: 'POST', url: `${b}/verify/${key}`, body: { expected_version: version } }
  if (verdict === STALE) return version && retire(b, key, o.replacement, version)
  if (verdict === DUPLICATE && o.merge)
    return known(o.keepVersion) && { method: 'POST', url: `${b}/merge/${key}`, body: { keep: o.keep, expected_version: o.keepVersion } }
  if (verdict === DUPLICATE) return version && retire(b, key, o.keep, version)
  return null
}

// known is a version as the screen read it: one or more; anything else is none.
function known(version) {
  return version > 0 ? version : null
}

function retire(b, key, replacement, version) {
  const q = new URLSearchParams()
  q.set('superseded_by', String(replacement || '').trim())
  q.set('expected_version', String(version))
  return { method: 'DELETE', url: `${b}/concepts/${key}?${q}` }
}

// clean is a path typed in a field: trimmed, and its file's ending as the address reads it back.
export function clean(value) {
  return String(value || '').trim()
}

// dialogOf is the confirmation a verdict opens: its title, its lines and the words of its button —
// the path and, where one is named, the replacement or the kept one. Duplicate has two ways, and the
// lines say what each does.
export function dialogOf(verdict, { path, replacement = '', keep = '' } = {}) {
  if (verdict === CURRENT)
    return {
      title: 'Confirm this document current?',
      body: [`${path} gets a verified event under your login.`, 'A stale document — its stale_after passed — gets a year from to-day; one that is not stale keeps its stale_after as written.'],
      confirm: 'Current',
    }
  if (verdict === STALE)
    return {
      title: 'Retire this document?',
      body: [
        `${path} is deprecated and kept readable — never put in the trash from here.`,
        replacement ? `It names ${replacement} as what replaces it: a session asking for the old path finds that one.` : 'It names no replacement.',
      ],
      confirm: replacement ? 'Retire, superseded' : 'Retire with no replacement',
    }
  if (verdict === DUPLICATE)
    return {
      title: 'This document duplicates another',
      body: [
        `${path} is the duplicate. ${keep} is kept.`,
        'Merge into it: the kept one takes this document’s blocks byte for byte, every link to this path is rewritten to the kept one, and this document is deprecated naming it.',
        'Supersede by it: nothing is copied — this document is deprecated naming the kept one, its text standing as it is.',
      ],
      confirm: 'Merge into it',
      other: 'Supersede by it',
    }
  return null
}

// massDialog is the one confirmation a mass opens: the count, the first five paths and what each
// write does.
export function massDialog(verdict, paths) {
  const list = Array.isArray(paths) ? paths : []
  const five = list.slice(0, 5)
  const lines =
    verdict === STALE
      ? ['Each document is deprecated and kept readable, with no replacement named. The trash is never taken from here.']
      : ['Each document gets a verified event under your login; a stale one gets a year from to-day.']
  if (list.length > 5) lines.push(`${list.length - 5} more after these.`)
  return {
    title: `${VERDICTS.find((v) => v.id === verdict)?.label || verdict} — ${list.length} ${list.length === 1 ? 'document' : 'documents'}?`,
    body: lines,
    paths: five,
    confirm: verdict === STALE ? 'Retire them' : 'Confirm them current',
  }
}

// The answers of a mass: written, already (gone or changed since — 404 or 409: skipped and named), or
// failed. The run stops at the first failure: the rest is offered to go on.
export const WRITTEN = 'written'
export const ALREADY = 'already'
export const FAILED = 'failed'

export function outcomeOf(status) {
  if (status === 404 || status === 409) return ALREADY
  if (status >= 200 && status < 300) return WRITTEN
  return FAILED
}

// snapshotted is the checked rows as the screen holds them when a confirmation opens: each path with the
// version the catalogue read then. The dialog dispatches these same items — a reload of the catalogue under
// it (a single verdict's answer) changes none — so a write never goes without the version it was confirmed
// with.
export function snapshotted(paths, rows) {
  const version = new Map((Array.isArray(rows) ? rows : []).map((r) => [r.path, r.version]))
  return (Array.isArray(paths) ? paths : []).map((path) => ({ path, version: version.get(path) }))
}

// massItems parts a snapshot into what is asked and what is not: an item with no version — its row was not in
// the listing when the confirmation opened — is never an unchecked write. It stands among the answers as
// changed from the start, with no request.
export function massItems(items) {
  const all = Array.isArray(items) ? items : []
  const asked = all.filter((i) => i.version > 0)
  const changed = all.filter((i) => !(i.version > 0)).map((i) => ({ path: i.path, outcome: ALREADY, reason: null, answer: null }))
  return { asked, changed }
}

// reasonOf words a refusal: the status and the route's detail; a network failure is its own line.
export function reasonOf(error, path) {
  const status = error?.status
  const detail = error?.detail || `HTTP ${status}.`
  return `${path}: capsa answered ${status} — ${detail}`
}

// runMass asks each path in turn, in the order given, and tells onStep the answers so far after each.
// ask(path) answers { outcome, reason? }. A failure ends the run where it stands; the rest is restOf. So does
// gone — asked after each answer: the screen that showed the run left under the request in flight, which has
// ended; no next one goes, and the answers are returned as they stand.
export async function runMass(paths, ask, onStep = () => {}, gone = () => false) {
  const answers = []
  for (const path of Array.isArray(paths) ? paths : []) {
    const a = (await ask(path)) || { outcome: FAILED, reason: `${path}: no answer` }
    answers.push({ path, outcome: a.outcome, reason: a.reason || null, answer: a.answer })
    onStep([...answers])
    if (a.outcome === FAILED || gone()) break
  }
  return answers
}

// tally is the bar's figures: written, already, failed.
export function tally(answers) {
  const t = { written: 0, already: 0, failed: 0 }
  for (const a of Array.isArray(answers) ? answers : []) if (a.outcome in t) t[a.outcome] += 1
  return t
}

export function barWords(answers) {
  const t = tally(answers)
  return `${t.written} written · ${t.already} already · ${t.failed} failed`
}

export function firstFailure(answers) {
  return (Array.isArray(answers) ? answers : []).find((a) => a.outcome === FAILED) || null
}

// skipped is the documents gone or changed since — named by the bar.
export function skipped(answers) {
  return (Array.isArray(answers) ? answers : []).filter((a) => a.outcome === ALREADY)
}

// restOf is what «Continue with the rest» takes: the queue's paths no answer names.
export function restOf(queue, answers) {
  const done = new Set((Array.isArray(answers) ? answers : []).map((a) => a.path))
  return (Array.isArray(queue) ? queue : []).filter((p) => !done.has(p))
}

// restItems is what «Continue with the rest» takes of a mass: its items whose path no answer names.
export function restItems(mass) {
  const rest = restOf(mass?.queue, mass?.answers)
  return (Array.isArray(mass?.items) ? mass.items : []).filter((i) => rest.includes(i.path))
}

// The masses, one record a bundle — the queue, the answers, whether it runs — kept for the screen that shows them.
// A run stopped by a route change that left its screen stays here with the rest, and the bar carries it when the
// mode is entered again. A screen mounted while a run's request is still in flight — Back and Forward inside one
// request — reads the record as it stands and is told of every write after it, as the screen that began the run was:
// the figures and the rest reach the screen that came back, never the one that left alone. The session's own;
// nothing of it reaches the server.
const masses = new Map()
const watching = new Set()

// massOf is a bundle's record, or null.
export const massOf = (slug) => masses.get(slug) || null

// watchMass is told of every write of a record: the slug and the record as it stands, null when it is dropped.
export function watchMass(fn) {
  watching.add(fn)
  return () => {
    watching.delete(fn)
  }
}

// putMass writes a bundle's record — null drops it — and tells every watching screen.
export function putMass(slug, mass) {
  const next = mass || null
  if (next) masses.set(slug, next)
  else masses.delete(slug)
  for (const fn of watching) fn(slug, next)
  return next
}

// stateWords is the open document's standing in the bar: stale, deprecated, or current.
export function stateWords(view) {
  if (!view) return ''
  if (view.stale) return 'Stale — its stale_after has passed or cannot be read. Stale does not mean false.'
  if (view.status === 'deprecated') return view.superseded_by ? `Deprecated — superseded by ${view.superseded_by}.` : 'Deprecated — no replacement named.'
  return 'Current.'
}

// lineOf is what the page says over the next document once a verdict is written.
export function lineOf(verdict, answer, { replacement = '', keep = '' } = {}) {
  if (verdict === CURRENT) return `Confirmed current — version ${answer?.version ?? 'as it stands'}.`
  if (verdict === DUPLICATE && answer && typeof answer === 'object' && 'sections' in answer)
    return `Merged into ${keep} — ${answer.sections} ${answer.sections === 1 ? 'section' : 'sections'} taken, ${answer.relinked} ${answer.relinked === 1 ? 'document' : 'documents'} relinked.`
  const by = keep || replacement
  return by ? `Retired — superseded by ${by}.` : 'Retired — deprecated, no replacement named.'
}

// nextOf is the row after a path among the rows as the screen holds them — sorted and filtered — or null
// at the end, and where the path is not among them. The mode's walk after a verdict follows it.
export function nextOf(rows, path) {
  const list = Array.isArray(rows) ? rows : []
  const i = list.findIndex((r) => r.path === path)
  return i >= 0 ? list[i + 1] || null : null
}

// twinsOf is a start for the kept one's field: the review's shared_title candidates that share the open
// document's title, once case and whitespace are normalised; none sharing it, the other candidates as they
// stand — a way in, never a proof. The review's candidates carry no title: each is joined to the
// catalogue's by its path (rows), and one the catalogue does not know keeps what it came with.
export function twinsOf(candidates, path, title, rows = []) {
  const norm = (s) => String(s || '').toLowerCase().replace(/\s+/g, ' ').trim()
  const titles = new Map((Array.isArray(rows) ? rows : []).map((r) => [r.path, r.title]))
  const others = (Array.isArray(candidates) ? candidates : [])
    .filter((c) => c?.path && c.path !== path)
    .map((c) => (c.title === undefined ? { ...c, title: titles.get(c.path) } : c))
  const same = title ? others.filter((c) => norm(c.title) === norm(title)) : []
  return (same.length ? same : others).map((c) => c.path)
}
