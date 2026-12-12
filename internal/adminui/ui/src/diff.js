// A line diff of two texts: a pure function of its arguments, with no
// dependency and no model. A line is compared without its ending, so a file
// written with CRLF stands as the same file as one written with LF, and a
// last line without a final newline as the same line.
//
// The edit script is Myers': the shortest one, searched from both ends at
// once in a space that grows with the lines and not with their product. A
// range of more than LIMIT lines is first cut at the lines that stand once in
// each text (the patience anchors) and each gap is searched as a range of its
// own; a search is started only where it cannot cost more than BUDGET steps,
// and two ranges too far apart for that with no line to cut at are one
// removal followed by one addition. The same two texts always give the same
// script.

// The most steps one search may take. Two ranges of n and m lines differ in at
// least (n + m) / 2 lines, so a search costs at least (n + m)² / 2 steps and
// is started only under this number.
const BUDGET = 4_000_000

// A range of more lines than this, both together, is first cut at its
// anchors: a search walks from its first change, and a change in one line of
// a long range would make it walk the whole.
const LIMIT = 400

const BREAK = /\r\n|\n|\r/

// linesOf is the text as its lines, each without its ending. An empty text has
// none.
export function linesOf(text) {
  if (text === '') return []
  const out = text.split(BREAK)
  if (out[out.length - 1] === '') out.pop()
  return out
}

// snake finds where the forward and the backward search of two ranges meet:
// the lines from (sx, sy) to (x, y) stand in both, counted from the ranges'
// starts. The ranges differ at both ends and neither is empty.
function snake(a, a0, n, b, b0, m) {
  const offset = n + m
  const delta = n - m
  const odd = delta % 2 !== 0
  const vf = new Int32Array(2 * offset + 2)
  const vb = new Int32Array(2 * offset + 2)
  vf[offset + 1] = 0
  vb[offset + 1] = 0
  for (let d = 0; d <= offset >> 1; d++) {
    for (let k = -d; k <= d; k += 2) {
      const c = offset + k
      let x = k === -d || (k !== d && vf[c - 1] < vf[c + 1]) ? vf[c + 1] : vf[c - 1] + 1
      let y = x - k
      const sx = x
      const sy = y
      while (x < n && y < m && a[a0 + x] === b[b0 + y]) {
        x++
        y++
      }
      vf[c] = x
      if (odd && k >= delta - (d - 1) && k <= delta + (d - 1) && x + vb[offset + delta - k] >= n) return { sx, sy, x, y }
    }
    for (let k = -d; k <= d; k += 2) {
      const c = offset + k
      let x = k === -d || (k !== d && vb[c - 1] < vb[c + 1]) ? vb[c + 1] : vb[c - 1] + 1
      let y = x - k
      const sx = x
      const sy = y
      while (x < n && y < m && a[a0 + n - 1 - x] === b[b0 + m - 1 - y]) {
        x++
        y++
      }
      vb[c] = x
      if (!odd && k >= delta - d && k <= delta + d && x + vf[offset + delta - k] >= n) {
        return { sx: n - x, sy: m - y, x: n - sx, y: m - sy }
      }
    }
  }
  // Not reached: the searches meet before d leaves the ranges' half.
  return { sx: 0, sy: 0, x: 0, y: 0 }
}

// anchors are the patience anchors of two ranges: the lines that stand once
// in each, as pairs (i, j) of their places — the longest chain that rises in
// both. Ties keep the chain found first.
function anchors(a, a0, a1, b, b0, b1) {
  const inA = new Map()
  for (let i = a0; i < a1; i++) inA.set(a[i], (inA.get(a[i]) || 0) + 1)
  // The place in b of each line that stands once in a, while it is seen once in b.
  const place = new Map()
  for (let j = b0; j < b1; j++) {
    if (inA.get(b[j]) !== 1) continue
    if (place.has(b[j])) place.delete(b[j])
    else place.set(b[j], j)
  }
  const is = []
  const js = []
  for (let i = a0; i < a1; i++) {
    if (place.has(a[i]) && inA.get(a[i]) === 1) {
      is.push(i)
      js.push(place.get(a[i]))
    }
  }
  // The last pair of the chain of each length seen so far, and the pair
  // before each pair on its chain.
  const tails = []
  const before = new Int32Array(is.length).fill(-1)
  for (let p = 0; p < is.length; p++) {
    let lo = 0
    let hi = tails.length
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      if (js[tails[mid]] < js[p]) lo = mid + 1
      else hi = mid
    }
    if (lo > 0) before[p] = tails[lo - 1]
    if (lo === tails.length) tails.push(p)
    else tails[lo] = p
  }
  const chain = []
  for (let p = tails.length > 0 ? tails[tails.length - 1] : -1; p >= 0; p = before[p]) chain.push([is[p], js[p]])
  return chain.reverse()
}

// solve appends the script of two ranges of lines to out: one integer a line,
// its two low bits saying that a line stands in both (0), was removed (1) or
// was added (2). A line that stands or was removed is named by its place in a,
// an added one by its place in b.
function solve(a, a0, a1, b, b0, b1, out) {
  while (a0 < a1 && b0 < b1 && a[a0] === b[b0]) {
    out.push(a0 << 2)
    a0++
    b0++
  }
  let tail = 0
  while (a1 - tail > a0 && b1 - tail > b0 && a[a1 - tail - 1] === b[b1 - tail - 1]) tail++
  a1 -= tail
  b1 -= tail
  const n = a1 - a0
  const m = b1 - b0
  if (n === 0 || m === 0) {
    for (let i = a0; i < a1; i++) out.push((i << 2) | 1)
    for (let j = b0; j < b1; j++) out.push((j << 2) | 2)
  } else {
    // A short range is searched. A long one is first cut at its anchors, and
    // each gap between two is solved as a range of its own.
    const chain = n + m > LIMIT ? anchors(a, a0, a1, b, b0, b1) : []
    const split = chain.length === 0 && n * n + 2 * n * m + m * m <= 2 * BUDGET ? snake(a, a0, n, b, b0, m) : null
    if (split && (split.sx > 0 || split.sy > 0) && (split.sx < n || split.sy < m)) {
      solve(a, a0, a0 + split.sx, b, b0, b0 + split.sy, out)
      for (let i = split.sx; i < split.x; i++) out.push((a0 + i) << 2)
      solve(a, a0 + split.x, a1, b, b0 + split.y, b1, out)
    } else if (chain.length > 0) {
      let i = a0
      let j = b0
      for (const [ai, bj] of chain) {
        solve(a, i, ai, b, j, bj, out)
        out.push(ai << 2)
        i = ai + 1
        j = bj + 1
      }
      solve(a, i, a1, b, j, b1, out)
    } else {
      // Nothing in common that could cut the range, and too far apart for the
      // search: every line removed, every line added.
      for (let p = a0; p < a1; p++) out.push((p << 2) | 1)
      for (let q = b0; q < b1; q++) out.push((q << 2) | 2)
    }
  }
  const end = a1 + tail
  for (; a1 < end; a1++) out.push(a1 << 2)
}

// hunksOf turns a script into hunks: a run of the lines that stand in both
// (`same`), lines only removed (`del`) or only added (`add`), and a line
// changed (`change`: the lines removed and the lines added that stand at one
// place — removed first). Each line carries its number in its version, from 1.
function hunksOf(script, a, b) {
  const hunks = []
  let del = null
  let add = null
  const close = () => {
    if (del && add) hunks.push({ kind: 'change', del, add })
    else if (del) hunks.push({ kind: 'del', lines: del })
    else if (add) hunks.push({ kind: 'add', lines: add })
    del = null
    add = null
  }
  for (const code of script) {
    const i = code >>> 2
    switch (code & 3) {
      case 0: {
        close()
        const last = hunks[hunks.length - 1]
        if (last && last.kind === 'same') last.lines.push({ n: i + 1, text: a[i] })
        else hunks.push({ kind: 'same', lines: [{ n: i + 1, text: a[i] }] })
        break
      }
      case 1:
        ;(del ??= []).push({ n: i + 1, text: a[i] })
        break
      default:
        ;(add ??= []).push({ n: i + 1, text: b[i] })
    }
  }
  close()
  const count = (lines) => lines.length
  let added = 0
  let removed = 0
  let same = 0
  for (const h of hunks) {
    if (h.kind === 'same') same += count(h.lines)
    else if (h.kind === 'del') removed += count(h.lines)
    else if (h.kind === 'add') added += count(h.lines)
    else {
      removed += count(h.del)
      added += count(h.add)
    }
  }
  return { hunks, added, removed, same }
}

// diffLines is the diff of two texts, from the first to the second: its hunks
// in order, and the count of the lines added, removed and the same.
export function diffLines(from, to) {
  const a = linesOf(from)
  const b = linesOf(to)
  const script = []
  solve(a, 0, a.length, b, 0, b.length, script)
  return hunksOf(script, a, b)
}

// CONTEXT is how many of the lines that stand in both are drawn at each end
// of a run the screen folds: a change is read where it sits.
export const CONTEXT = 3

// rowsOf lays the hunks out as the screen draws them. A run of the lines that
// stand in both is one fold, opened by isOpen (its number in the diff is its
// name); a change is read as rows — a line removed and the line added in its
// place side by side, the rest alone — and what is only removed or only added
// is a row a line. A row comes in one of the kinds `fold`, `same`, `pair`,
// `del` and `add`. A closed run longer than twice context keeps its first and
// its last context lines and folds what is between (a fold says its count and
// the number of its first line); without a context the whole run is the fold.
// An open run is its fold — the way to close it — and under it every line.
export function rowsOf(hunks, isOpen = () => false, context = 0) {
  const rows = []
  let fold = 0
  const kept = (line) => rows.push({ kind: 'same', line })
  for (const h of hunks) {
    if (h.kind === 'same') {
      const { lines } = h
      if (isOpen(fold)) {
        rows.push({ kind: 'fold', fold, open: true, count: lines.length, n: lines[0].n })
        for (const line of lines) kept(line)
      } else if (lines.length <= 2 * context) for (const line of lines) kept(line)
      else {
        for (const line of lines.slice(0, context)) kept(line)
        rows.push({ kind: 'fold', fold, count: lines.length - 2 * context, n: lines[context].n })
        for (const line of lines.slice(lines.length - context)) kept(line)
      }
      fold++
    } else if (h.kind === 'change') {
      const both = Math.min(h.del.length, h.add.length)
      for (let i = 0; i < both; i++) rows.push({ kind: 'pair', del: h.del[i], add: h.add[i] })
      for (let i = both; i < h.del.length; i++) rows.push({ kind: 'del', line: h.del[i] })
      for (let i = both; i < h.add.length; i++) rows.push({ kind: 'add', line: h.add[i] })
    } else {
      for (const line of h.lines) rows.push({ kind: h.kind, line })
    }
  }
  return rows
}
