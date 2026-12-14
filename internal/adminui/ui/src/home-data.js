// The figures of Today's summary: sums over the rows the listing of bundles
// answered. Pure functions over the API's answer — nothing is read here — so
// `npm test` runs them.

// carries says whether a row carries the count of its edges: a server whose
// listing answered none leaves it out, and the row says nothing of edges.
const carries = (row) => Number.isFinite(row?.links)

// concepts is the sum of the rows' concepts: what «Concepts» shows over the
// bases the session is shown.
export const conceptsOf = (rows) => rows.reduce((n, row) => n + (row?.concepts ?? 0), 0)

// edges is the sum of the rows' `links`: a base's edges are the links that
// leave its concepts, and the summary shows their sum over the bases the
// session is shown. A row without the count adds nothing; no row carrying it
// is 0. The page keeps no value of its own.
export const edgesOf = (rows) => rows.reduce((n, row) => n + (carries(row) ? row.links : 0), 0)

// plural is a count's noun: the singular for one, the plural from two on.
const plural = (n, one, many) => (n === 1 ? one : many)

// lineOf is a base's line under its name in the list: its concepts, and its
// edges when the row carries them. count formats a figure as the page does.
export function lineOf(row, count = String) {
  const concepts = count(row.concepts) + ' ' + plural(row.concepts, 'concept', 'concepts')
  if (!carries(row)) return concepts
  return concepts + ' · ' + count(row.links) + ' ' + plural(row.links, 'edge', 'edges')
}
