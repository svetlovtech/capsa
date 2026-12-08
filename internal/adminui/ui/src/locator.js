// The palette's finding: pure functions, and no React in the module. The
// palette (palette.jsx) reads the index — the bundles and every bundle's
// concepts, whatever their status — and draws what these order: a query in
// its writings, a concept's score against each, the rows in their groups and
// the matched part of a text. Nothing here asks the server.

// bare is a path or a query without markdown's extension: a concept's route
// is its path, and a query may be typed as the file's name.
export const bare = (text) => String(text || '').replace(/\.md$/i, '')

// A Cyrillic letter with a Latin twin — the capital and the small one.
const LOOK_ALIKE = {
  А: 'A', В: 'B', С: 'C', Е: 'E', Н: 'H', К: 'K', М: 'M', О: 'O', Р: 'P', Т: 'T', Х: 'X', У: 'Y',
  а: 'a', в: 'b', с: 'c', е: 'e', н: 'h', к: 'k', м: 'm', о: 'o', р: 'p', т: 't', х: 'x', у: 'y',
}
const CYRILLIC = /[А-Яа-яЁё]/

// foldLookAlikes reads a query typed on the wrong writing: the letters that
// have a Latin twin become it. It applies to a path or an identifier — the
// query has a digit, a dash, an underscore or a slash — and only when every
// Cyrillic letter of it has a twin: a Russian word is left alone, and null
// answers then.
export function foldLookAlikes(query) {
  const s = String(query || '').trim()
  if (!s || !/[\d\-_/]/.test(s)) return null
  let out = ''
  for (const ch of s) {
    if (LOOK_ALIKE[ch]) out += LOOK_ALIKE[ch]
    else if (CYRILLIC.test(ch)) return null
    else out += ch
  }
  return out
}

// The keys of a keyboard written in Cyrillic (ЙЦУКЕН): the Latin letter or
// sign of each key and the Cyrillic one beside it.
const KEY = {
  q: 'й', w: 'ц', e: 'у', r: 'к', t: 'е', y: 'н', u: 'г', i: 'ш', o: 'щ', p: 'з', '[': 'х', ']': 'ъ',
  a: 'ф', s: 'ы', d: 'в', f: 'а', g: 'п', h: 'р', j: 'о', k: 'л', l: 'д', ';': 'ж', "'": 'э',
  z: 'я', x: 'ч', c: 'с', v: 'м', b: 'и', n: 'т', m: 'ь', ',': 'б', '.': 'ю', '`': 'ё',
}
const KEY_OF = Object.fromEntries(Object.entries(KEY).map(([latin, cyrillic]) => [cyrillic, latin]))
const LATIN_LETTER = /[A-Za-z]/

// relayout reads a query typed on the other keyboard: an all-Cyrillic query
// as the Latin of the same keys (кгт is run), an all-Latin one as the
// Cyrillic of them. A query in both writings at once, or with no letter,
// has no other reading: null.
export function relayout(query) {
  const s = String(query || '').trim().toLowerCase()
  const letters = [...s].filter((ch) => CYRILLIC.test(ch) || LATIN_LETTER.test(ch))
  if (!letters.length) return null
  const cyrillic = letters.every((ch) => CYRILLIC.test(ch))
  const latin = letters.every((ch) => LATIN_LETTER.test(ch))
  if (!cyrillic && !latin) return null
  return [...s].map((ch) => (cyrillic ? KEY_OF[ch] : KEY[ch]) || ch).join('')
}

// queryVariants is the query as typed, then each other writing it reads as —
// the look-alikes, then the layout — each only when it differs from the ones
// before it, in lower case. The ones after the first find only what the ones
// before did not (locateConcepts, findRows), so their rows come after the
// as-typed ones.
export function queryVariants(query) {
  const typed = String(query || '').trim().toLowerCase()
  if (!typed) return []
  const out = [typed]
  for (const other of [foldLookAlikes(typed), relayout(typed)]) {
    if (other && !out.includes(other)) out.push(other)
  }
  return out
}

// A concept's score against one variant of the query; the lower the better.
// 0: the path equals it. 1: the file's name begins with it. 2: the path
// contains it. 3: the title contains it. 4: every word of it is in the title,
// the path or the description. null: the concept is not found by it.
export function scoreConcept(concept, variant) {
  const q = bare(variant)
  if (!q) return null
  const path = bare(concept.path).toLowerCase()
  const name = path.slice(path.lastIndexOf('/') + 1)
  if (path === q) return 0
  if (name.startsWith(q)) return 1
  if (path.includes(q)) return 2
  const title = String(concept.title || '').toLowerCase()
  if (title.includes(q)) return 3
  const description = String(concept.description || '').toLowerCase()
  const words = q.split(/\s+/).filter(Boolean)
  if (words.length && words.every((w) => title.includes(w) || path.includes(w) || description.includes(w))) return 4
  return null
}

// scoreTexts is a row's score against one variant over the texts it is found
// by — a screen by its label and its section's task, a bundle by its slug,
// its title and its description. 0: a text equals it. 1: one begins with it.
// 2: one contains it. 3: its words are spread over them.
export function scoreTexts(texts, variant) {
  const q = bare(variant)
  if (!q) return null
  const lower = texts.map((t) => String(t || '').toLowerCase()).filter(Boolean)
  if (lower.includes(q)) return 0
  if (lower.some((t) => t.startsWith(q))) return 1
  if (lower.some((t) => t.includes(q))) return 2
  const words = q.split(/\s+/).filter(Boolean)
  if (words.length && words.every((w) => lower.some((t) => t.includes(w)))) return 3
  return null
}

// newer sorts two index rows by `updated_at`, the newest first; a row
// without one is the oldest. The stamps are one format — the API's.
const newer = (a, b) => String(b.updated_at || '').localeCompare(String(a.updated_at || ''))

// A hit is an index row with what found it: its score, the variant that
// found it (`tier`: 0 as typed) and the needles its row marks the matched
// part with — the variant, or the variant's words when the score is the
// last one (`last`).
function hit(item, score, tier, variant, last) {
  const words = bare(variant).split(/\s+/).filter(Boolean)
  return { item, score, tier, needles: score === last ? words : [bare(variant)] }
}

// locateConcepts is the order of the concepts a query finds: as typed first,
// then the other writings, each finding only what the ones before it did
// not; within a writing the score, then a current concept before one that is
// not, then the newest `updated_at`.
export function locateConcepts(concepts, variants) {
  const found = new Map()
  variants.forEach((variant, tier) => {
    for (const concept of concepts) {
      const key = `${concept.bundle}/${concept.path}`
      if (found.has(key)) continue
      const score = scoreConcept(concept, variant)
      if (score !== null) found.set(key, hit(concept, score, tier, variant, 4))
    }
  })
  return [...found.values()].sort(
    (a, b) => a.tier - b.tier || a.score - b.score || Number(Boolean(b.item.current)) - Number(Boolean(a.item.current)) || newer(a.item, b.item),
  )
}

// findRows is locateConcepts for the rows found by their texts alone — the
// screens, the bundles — in the order of the list on a tie.
export function findRows(items, textsOf, variants) {
  const found = new Map()
  variants.forEach((variant, tier) => {
    for (const item of items) {
      if (found.has(item)) continue
      const score = scoreTexts(textsOf(item), variant)
      if (score !== null) found.set(item, hit(item, score, tier, variant, 3))
    }
  })
  return [...found.values()].sort((a, b) => a.tier - b.tier || a.score - b.score)
}

// A page of the palette: each group's most, and twelve rows in all.
export const MOST = { screens: 5, bundles: 3, concepts: 8, all: 12 }

// fit is what the palette draws of what a query found: the screens and the
// bundles to their most, the concepts to theirs and to the rows left.
export function fit(screens, bundles, concepts, max = MOST.all) {
  const s = screens.slice(0, MOST.screens)
  const b = bundles.slice(0, MOST.bundles)
  const c = concepts.slice(0, Math.min(MOST.concepts, Math.max(0, max - s.length - b.length)))
  return { screens: s, bundles: b, concepts: c }
}

// rowsOf is the page's rows in the order the list draws them and the
// keyboard walks them: the screens, the bundles, the concepts.
export const rowsOf = (page) => [...page.screens, ...page.bundles, ...page.concepts]

// splitMatch cuts a text around the first needle it contains: [before, the
// matched part, after], or null when it contains none. The needles are the
// hit's — as typed before another writing — and the case is ignored.
export function splitMatch(text, needles) {
  const s = String(text || '')
  const lower = s.toLowerCase()
  for (const needle of needles || []) {
    const q = bare(needle)
    if (!q) continue
    const at = lower.indexOf(q)
    if (at >= 0) return [s.slice(0, at), s.slice(at, at + q.length), s.slice(at + q.length)]
  }
  return null
}
