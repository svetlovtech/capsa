// The widgets under the open work on Today — apart from their drawing: what
// each keeps of the API's answer and the addresses of their reads. Pure
// functions and strings — nothing is read here — so `npm test` runs them.
//
// Three cards, each fed by what stands: the documents first written in the
// week, from the one route that counts them (`GET /api/admin/recent`); the
// leases that ran out and were not released, from every bundle's board — the
// board's own word for a lease (`health`) tells one that ran out from a live
// one; and the stale concepts, from every bundle's hygiene. The week's misses
// are the card that stands third in the first row: it reads the misses of
// seven days and is not drawn twice. Every read carries `inspect` as the
// console's switch stands: with it on, the call leaves no row in the journal.

import { withInspect } from './inspect.js'

// WEEK is the window of the new documents, in days.
export const WEEK = 7
// NEW_SHOWN and LEASES_SHOWN are how many rows a card shows, at most.
export const NEW_SHOWN = 5
export const LEASES_SHOWN = 3
// BOARD_PAGE is how many cards of a lane the card reads of a bundle's board: the largest page a board answers, so that
// the leases it counts are the lane's own wherever the lane holds fewer. A lane that holds more says so (`more`).
export const BOARD_PAGE = 200

const enc = encodeURIComponent

// recentUrl is the new documents' one read: the week's window. The route is the whole installation's — an administrator's.
export function recentUrl(inspect) {
  return withInspect(`/api/admin/recent?days=${WEEK}`, inspect)
}

// boardUrl is a bundle's board as the card of the leases reads it.
export function boardUrl(slug, inspect) {
  return withInspect(`/api/admin/bundles/${enc(slug)}/tasks/board?limit=${BOARD_PAGE}`, inspect)
}

// hygieneUrl is a bundle's hygiene, where its stale concepts are counted.
export function hygieneUrl(slug, inspect) {
  return withInspect(`/api/admin/bundles/${enc(slug)}/hygiene`, inspect)
}

// dayOf is a stamp the page can read, or null: a time the page cannot read stands nowhere.
const dayOf = (at) => {
  const t = new Date(at).getTime()
  return Number.isFinite(t) ? t : null
}

// ranOut is what the card keeps of the bundles whose boards answered: every task in progress whose lease ran out — the
// board's own word, `health: ran_out`; a task in progress that holds no lease at all is not one —, the latest to run
// out first, at most LEASES_SHOWN rows. `count` is over the cards the boards answered; `partial` says that a lane of
// Needs a look — the lane such a task stands in — holds cards past its page, so the count may be short of the lane's.
export function ranOut(answered) {
  const all = []
  let partial = false
  for (const { slug, board } of answered) {
    for (const lane of board?.lanes ?? []) {
      if (lane.lane === 'attention' && lane.more) partial = true
      for (const card of lane?.cards ?? []) {
        if (card.health === 'ran_out') all.push({ slug, card })
      }
    }
  }
  const ranAt = (row) => dayOf(row.card.lease?.expires_at) ?? Number.NEGATIVE_INFINITY
  const sort = all.map((row, i) => ({ row, i, at: ranAt(row) }))
  sort.sort((a, b) => b.at - a.at || a.i - b.i)
  return { rows: sort.slice(0, LEASES_SHOWN).map((x) => x.row), count: all.length, partial }
}

// staleOf is the stale concepts by bundle over the bundles whose hygiene answered: the bundles with any named, the
// worst first; a tie keeps the listing's order.
export function staleOf(answered) {
  return answered
    .filter(({ hygiene }) => (hygiene?.stale ?? 0) > 0)
    .sort((a, b) => b.hygiene.stale - a.hygiene.stale)
    .map(({ slug, hygiene }) => ({ slug, stale: hygiene.stale }))
}

// newOf is the week's new documents as the route answered them: the rows shown — at most NEW_SHOWN, in the route's
// order, the newest first — and the count by bundle, the largest first. An answer that is not one is empty, never a
// throw.
export function newOf(data) {
  const rows = (Array.isArray(data?.newest) ? data.newest : []).slice(0, NEW_SHOWN)
  const byBundle = (Array.isArray(data?.by_bundle) ? data.by_bundle : []).slice().sort((a, b) => (b?.concepts ?? 0) - (a?.concepts ?? 0))
  return { days: data?.days ?? WEEK, concepts: data?.concepts ?? 0, rows, byBundle }
}

// ofBundles reads the state of a card over the bundles' listing and one answer of each bundle: `listed` says the
// listing answered; `list` is its rows (none until then); `answered` is the bundles whose route answered, with what it
// answered; `failed` the bundles whose read failed; `pending` says a read is still on its way. An answer that is not an
// object is kept as it came — a card reads of it what it can.
export function ofBundles(q) {
  const listed = Array.isArray(q?.bundles)
  const list = listed ? q.bundles : []
  const answers = list.map((b) => ({ slug: b.slug, ...(q.answers?.get(b.slug) ?? {}) }))
  return {
    listed,
    list,
    answered: answers.filter((b) => b.data !== undefined),
    failed: answers.filter((b) => b.error),
    pending: answers.length > answers.filter((b) => b.data !== undefined || b.error).length,
  }
}

// words of the cards, as the tests read them.
export const QUIET_NEW = `Nothing was first written in the last ${WEEK} days.`
export const QUIET_LEASES = 'No lease has run out.'
export const QUIET_STALE = 'No concept is stale in the bases you reach.'
export const ADMIN_NEW = 'The documents first written in the week are an administrator’s read.'
export const PARTIAL_LEASES = 'Counted over the cards the boards answer — a lane holds more than this card reads.'
