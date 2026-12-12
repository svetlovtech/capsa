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
