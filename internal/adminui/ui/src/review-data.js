// The Review's arithmetic, pure and tried by `npm test`: which bundles' reviews a session is
// answered, the pages of a reason's walk, and the slug of an address. The screen (review.jsx)
// draws what these answer.
import { hasGroup, isAdmin } from './access.js'

// readableOf is the line of the slugs whose review the session is answered — a bundle's review is
// a lint, and the list is read once. null for every bundle: an administrator reads every base
// whatever grant /me still carries (a member promoted keeps the grants of their bases), and has
// every group. A string and never an array: an array is new at every render, and the list would
// be read again without end.
export function readableOf(me) {
  const mine = Array.isArray(me?.bases) ? me.bases : []
  if (isAdmin(me) || mine.length === 0) return null
  return mine.filter((b) => hasGroup(me, b.slug, 'lint')).map((b) => b.slug).join('\n')
}

// withoutLint is the session's grants that name no `lint` group — the bundles whose review is not
// asked, named in a line under the list. None for an administrator, who has every group.
export const withoutLint = (me) => (Array.isArray(me?.bases) ? me.bases : []).filter((b) => !hasGroup(me, b.slug, 'lint'))

// asked is the list's bundles whose review is read: every one when readable is null, the line's
// slugs otherwise.
export function asked(list, readable) {
  return (Array.isArray(list) ? list : []).filter((b) => readable === null || readable.split('\n').includes(b.slug))
}

// FIRST is a reason's first page: no cursor, the place 0.
const FIRST = { cursors: [null], at: 0 }

// pagesOf is the pages of a reason: those read under it, and the first page alone under any
// other. A reason's change lets the pages of the one before go: opened again, a reason starts at
// its first page — the walk of one reason is never continued under another.
export function pagesOf(pages, reason) {
  return pages?.reason === reason ? pages : { reason, ...FIRST }
}

// turned is the pages after a step to a page read before (Previous): the history stays the
// reason's own.
export function turned(pages, reason, to) {
  return { reason, cursors: pagesOf(pages, reason).cursors, at: to }
}

// advanced is the pages after Next: the cursor the route answered for the page shown ends the
// history, and the page it opens is the next one.
export function advanced(pages, reason, cursor) {
  const mine = pagesOf(pages, reason)
  return { reason, cursors: [...mine.cursors.slice(0, mine.at + 1), cursor], at: mine.at + 1 }
}

// slugOf is the slug named by the part of an address after the screen's — '' for one that does
// not decode (/review/%FF): no bundle is asked and the list is shown, for a throw in a render
// takes the console down with it. Map reads its address the same way.
export function slugOf(part) {
  try {
    return part ? decodeURIComponent(part) : ''
  } catch {
    return ''
  }
}

// SOURCE_CHANGED is the review's seventh reason — a note whose source of the same base was written
// after the note's last write — the key the route answers it by; REVIEWED, the list that asks for
// its marked candidates in place of its open ones.
export const SOURCE_CHANGED = 'source_changed'
export const REVIEWED = 'reviewed'

// The words of a mark, as the route takes them; CONFIRMED is the one a dialog opens on — the
// route's own default.
export const CONFIRMED = 'confirmed'
export const DISMISSED = 'dismissed'

// walkKey is what the pages of a reason are kept under: the reason alone, or with the list when
// the address names one — the open candidates and the reviewed of source_changed are two walks.
export function walkKey(reason, list) {
  return list && reason === SOURCE_CHANGED ? `${reason}/${list}` : reason
}

// listQuery reads the route's query for the list: REVIEWED when the address names it under the
// reason it is of; '' otherwise, so a list the route would refuse is never asked.
export function listQuery(search, reason) {
  const asked = new URLSearchParams(search).get('list')
  return reason === SOURCE_CHANGED && asked === REVIEWED ? REVIEWED : ''
}

// sourceLine is a candidate's line of the reason source_changed, from its figures: how many of the
// note's sources changed, the days since the oldest of those writes (from one day on) and whether
// the link history is certain — the note's version before the one that stands already carried the
// link — or incomplete. The words are figures: a link alone does not prove the note incorrect.
export function sourceLine(f) {
  const n = f?.sources_changed
  const parts = [Number.isInteger(n) ? `${count(n)} ${n === 1 ? 'source' : 'sources'} changed` : 'sources changed']
  const days = f?.oldest_change_days
  if (Number.isInteger(days) && days > 0) parts.push(`oldest change ${count(days)} ${days === 1 ? 'day' : 'days'} ago`)
  parts.push(f?.certain === false ? 'link history incomplete' : 'link history certain')
  return parts.join(' · ')
}

// markBody is what POST …/review/seen takes: the note's path and version, the digest of its changed
// sources as the page carried them — the revisions the mark is for — and the word. The sources are not
// sent: a note's links are bounded by nothing, and the server reads them again and compares the digest.
// A candidate of another reason, or one with no digest, answers null: there is nothing to mark.
export function markBody(c, word = CONFIRMED) {
  const f = (Array.isArray(c?.reasons) ? c.reasons : []).find((r) => r.rule === SOURCE_CHANGED)?.figures
  if (!c?.path || !(c.version > 0) || typeof f?.digest !== 'string' || !/^[0-9a-f]{64}$/.test(f.digest)) return null
  return {
    path: c.path,
    version: c.version,
    digest: f.digest,
    mark: word === DISMISSED ? DISMISSED : CONFIRMED,
  }
}

// markedUrl is the address the mark on a note is cleared at: the note's path as the query's.
export function markedUrl(slug, path) {
  return `/api/admin/bundles/${encodeURIComponent(slug)}/review/seen?path=${encodeURIComponent(path)}`
}

// MARK tells a mark's refusal on the error the page says over the list — the note or a source was
// written since the page was read — from a failed clear, the other error it says there.
export const MARK = 'mark'

// refusedMark is the error of a mark the route refused (409), in the page's own words: whatever the
// route answered, the candidate is read again and stands as it is now.
export function refusedMark() {
  return {
    of: MARK,
    status: 409,
    detail: 'The note or a source was written since the page was read. The candidate stands as it is now.',
  }
}

// errorAfterMark is what the page shows over the list once a mark is saved: nothing when it showed a
// mark's refusal — the conflict is of nothing that stands — and the same error when it showed a failed
// clear. That failure is another operation's: a candidate marked meanwhile must not take it from the
// administrator it was asked of.
export function errorAfterMark(shown) {
  return shown?.of === MARK ? null : shown
}

// count is a figure as the console writes it everywhere: a thousands separator, a dash for none.
function count(n) {
  return typeof n === 'number' ? n.toLocaleString('en-US') : '—'
}
