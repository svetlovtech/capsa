// The open work of Today's card: what each bundle's board answered, put in the
// card's order. Pure functions over the API's answer — nothing is read here —
// so `npm test` runs them.

// ROWS is how many tasks the card shows, at most. PAGE is how many cards a
// lane the card reads of a bundle's board, as the every-bundle Board does.
export const ROWS = 8
export const PAGE = 10

// workOf is what the card keeps of a bundle's board: the tasks in progress and the open ones
// the read shows — Ready, Waiting and those of Needs a look — and how many each is. The rows
// are the cards the read shows; the count of Needs a look is the server's, by status over the
// whole lane, so a task past its page is counted too.
export function workOf(board) {
  const lane = (name) => (board?.lanes ?? []).find((l) => l.lane === name)
  const cards = (name) => lane(name)?.cards ?? []
  const attention = lane('attention')?.attention ?? {}
  return {
    held: [...cards('in_progress'), ...cards('attention').filter((c) => c.status === 'in_progress')],
    open: [...cards('ready'), ...cards('waiting'), ...cards('attention').filter((c) => c.status === 'open')],
    inProgress: (lane('in_progress')?.count ?? 0) + (attention.in_progress ?? 0),
    openCount: ['ready', 'waiting'].reduce((n, name) => n + (lane(name)?.count ?? 0), 0) + (attention.open ?? 0),
  }
}

// claimAt is when a lease was taken. A task in progress without a lease, or
// with a time the page cannot read, stands after every claim the page can date.
function claimAt(card) {
  const t = new Date(card.lease?.claimed_at ?? NaN).getTime()
  return Number.isFinite(t) ? t : Number.MAX_SAFE_INTEGER
}

// rows is the card's rows over the bundles that answered: the tasks in
// progress first, the oldest claim first; then the open ones in the board's
// order (`rank`). The sort is stable, so on a tie the bundles' order stays.
// At most ROWS.
export function rowsOf(answered) {
  const held = []
  const open = []
  for (const { slug, work } of answered) {
    for (const card of work.held) held.push({ slug, card })
    for (const card of work.open) open.push({ slug, card })
  }
  held.sort((a, b) => claimAt(a.card) - claimAt(b.card))
  open.sort((a, b) => (a.card.rank ?? 0) - (b.card.rank ?? 0))
  return [...held, ...open].slice(0, ROWS)
}

// totals is the heading line over the bundles that answered: how many tasks
// are in progress and how many are open — the columns' counts, not the rows.
export function totalsOf(answered) {
  const totals = { inProgress: 0, open: 0 }
  for (const { work } of answered) {
    totals.inProgress += work.inProgress
    totals.open += work.openCount
  }
  return totals
}

// countsLine says whether the card writes its heading line, «N in progress · M
// open»: when a task is somewhere. With no task anywhere the card has one line
// instead, «No task is open» — a count of zeros says nothing.
export const countsLine = (totals) => totals.inProgress + totals.open > 0

// leftOut is, a bundle, how many of its tasks the card does not show: the two
// columns' counts less the rows of that bundle among the card's. A bundle that
// shows all of them is not named.
export function leftOut(answered, rows) {
  const shown = new Map()
  for (const { slug } of rows) shown.set(slug, (shown.get(slug) ?? 0) + 1)
  return answered
    .map(({ slug, work }) => ({ slug, more: work.inProgress + work.openCount - (shown.get(slug) ?? 0) }))
    .filter((bundle) => bundle.more > 0)
}
