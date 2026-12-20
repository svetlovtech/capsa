// The marking of a hit's snippet on the Search page: the query's terms, marked where they stand whole in the
// snippet. A pure function of the snippet and the query — no tokeniser of the service's own and no call: the
// rule is the one the word search's tokeniser is documented by, read by the console for the page alone. The
// marks are React children (search.jsx), never an HTML string: the CSP allows no inline script and the console
// renders no markup of its own.

// A term is a run of Unicode letters and digits: everything else separates — `_`, `-` and an apostrophe included
// — camelCase is not split, and a run of Han or kana is one term. Lowercased, each once, in their order.
const RUN = /[\p{L}\p{N}]+/gu

// MARKS is the most marks a snippet carries: the rest of its terms stand unmarked.
export const MARKS = 50

// termsOf is the query's terms: each once, lowercased, in their order. A query with no letters and digits has none.
export function termsOf(query) {
  const out = []
  const seen = new Set()
  for (const run of String(query ?? '').match(RUN) ?? []) {
    const term = run.toLowerCase()
    if (!seen.has(term)) {
      seen.add(term)
      out.push(term)
    }
  }
  return out
}

// piecesOf cuts text into strings and marks — a mark is { mark }, the term as it stands in the text — with at
// most MARKS marks. A term is marked where it stands whole: the run it is in is the term itself, whatever its
// case — the characters before and after a run are never letters or digits. No prefix and no stemming: `status`
// does not mark `statuses`, and a Han term inside a longer run of Han is not whole. A text with no term is one
// piece, the text itself; an empty text is none.
export function piecesOf(text, query) {
  const s = String(text ?? '')
  const terms = new Set(termsOf(query))
  const out = []
  let marks = 0
  let at = 0
  for (const m of s.matchAll(RUN)) {
    if (marks === MARKS || !terms.has(m[0].toLowerCase())) continue
    if (m.index > at) out.push(s.slice(at, m.index))
    out.push({ mark: m[0] })
    marks += 1
    at = m.index + m[0].length
  }
  if (at < s.length) out.push(s.slice(at))
  return out
}

// readWords is a hit's counters in words: how many times the document was opened, how many times a search's
// answer showed it — by both legs — and use, a direct read weighed like one first place. «Never opened» where a
// successful read found no row: a document never read has no counters. «Counters unavailable» where the read
// failed (the answer's `reads_unavailable`): no hit carries its counters then, and a count that could not be read
// is never «never opened».
export function readWords(reads, unavailable = false) {
  if (unavailable) return 'Counters unavailable'
  if (!reads) return 'never opened'
  return `opened ${reads.opened} · shown ${reads.shown} · use ${reads.use}`
}
