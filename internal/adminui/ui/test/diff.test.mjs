// The line diff of two texts — run by `npm test`. The diff is a pure function:
// every case below is one text against another, and the script is played back
// on the first to give the second. The figures are measured on the host that
// runs the test and printed beside its name.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { CONTEXT, diffLines, linesOf, rowsOf } from '../src/diff.js'

// through plays the hunks on the text they were made from: every line that
// stands and every line added in its place, and none removed.
function through(from, hunks) {
  const a = linesOf(from)
  const out = []
  let at = 0
  const take = (lines) => {
    assert.equal(lines[0].n, at + 1, 'a run starts where the last ended')
    at += lines.length
  }
  for (const h of hunks) {
    if (h.kind === 'same') {
      take(h.lines)
      out.push(...h.lines.map((l) => l.text))
    } else if (h.kind === 'del') take(h.lines)
    else if (h.kind === 'add') out.push(...h.lines.map((l) => l.text))
    else {
      take(h.del)
      out.push(...h.add.map((l) => l.text))
    }
  }
  return [...out, ...a.slice(at)].join('\n')
}

const shape = (hunks) => hunks.map((h) => (h.kind === 'change' ? ['change', h.del.length, h.add.length] : [h.kind, (h.lines || []).length]))
const texts = (hunks, kind) => hunks.flatMap((h) => (h.kind === kind ? h.lines.map((l) => l.text) : []))

test('a line inserted', () => {
  const d = diffLines('one\ntwo\nthree\n', 'one\ntwo\n2.5\nthree\n')
  assert.deepEqual(shape(d.hunks), [['same', 2], ['add', 1], ['same', 1]])
  assert.deepEqual(texts(d.hunks, 'add'), ['2.5'])
  assert.equal(d.hunks[1].lines[0].n, 3, 'an added line is numbered in the second text')
  assert.deepEqual([d.added, d.removed, d.same], [1, 0, 3])
  assert.equal(through('one\ntwo\nthree\n', d.hunks), 'one\ntwo\n2.5\nthree')
})

test('a line removed', () => {
  const d = diffLines('one\ntwo\nthree\n', 'one\nthree\n')
  assert.deepEqual(shape(d.hunks), [['same', 1], ['del', 1], ['same', 1]])
  assert.deepEqual(texts(d.hunks, 'del'), ['two'])
  assert.equal(d.hunks[1].lines[0].n, 2, 'a removed line is numbered in the first text')
  assert.deepEqual([d.added, d.removed, d.same], [0, 1, 2])
})

test('a line edited is one removed and one added, side by side', () => {
  const d = diffLines('one\ntwo\nthree\n', 'one\nTWO\nthree\n')
  assert.deepEqual(shape(d.hunks), [['same', 1], ['change', 1, 1], ['same', 1]])
  assert.equal(d.hunks[1].del[0].text, 'two')
  assert.equal(d.hunks[1].add[0].text, 'TWO')
  assert.deepEqual([d.added, d.removed], [1, 1])
  const rows = rowsOf(d.hunks)
  assert.deepEqual(
    rowsOf(d.hunks)
      .map((r) => r.kind)
      .join(' '),
    'fold pair fold',
  )
})

test('a block moved is removed where it stood and added where it stands', () => {
  const head = Array.from({ length: 20 }, (_, i) => `Head line ${i}`)
  const tail = Array.from({ length: 20 }, (_, i) => `Tail line ${i}`)
  const block = ['## Use', '', 'Run it.']
  const from = [...head, ...block, ...tail]
  const to = [...head, ...tail, ...block]
  const d = diffLines(from.join('\n'), to.join('\n'))
  assert.deepEqual(texts(d.hunks, 'del'), block)
  assert.deepEqual(texts(d.hunks, 'add'), block)
  assert.deepEqual([d.added, d.removed, d.same], [block.length, block.length, head.length + tail.length])
  assert.equal(through(from.join('\n'), d.hunks), to.join('\n'))
})

test('a changed frontmatter key is one line changed, not the block', () => {
  const d = diffLines('type: How-to\ntitle: Old\nstatus: draft\n---\n', 'type: How-to\ntitle: New\nstatus: draft\n---\n')
  assert.deepEqual(shape(d.hunks), [['same', 1], ['change', 1, 1], ['same', 2]])
  assert.equal(d.hunks[1].del[0].text, 'title: Old')
  assert.equal(d.hunks[1].add[0].text, 'title: New')
})

test('CRLF against LF is the same text', () => {
  const d = diffLines('one\r\ntwo\r\nthree\r\n', 'one\ntwo\nthree\n')
  assert.deepEqual([d.added, d.removed, d.same], [0, 0, 3])
  assert.deepEqual(shape(d.hunks), [['same', 3]])
})

test('an empty version', () => {
  const added = diffLines('', 'one\ntwo\n')
  assert.deepEqual(shape(added.hunks), [['add', 2]])
  assert.deepEqual([added.added, added.removed, added.same], [2, 0, 0])
  const removed = diffLines('one\ntwo\n', '')
  assert.deepEqual(shape(removed.hunks), [['del', 2]])
  assert.deepEqual([removed.added, removed.removed, removed.same], [0, 2, 0])
  const none = diffLines('', '')
  assert.deepEqual(shape(none.hunks), [])
  assert.deepEqual([none.added, none.removed, none.same], [0, 0, 0])
})

test('a last line without a final newline is the same line', () => {
  const same = diffLines('one\ntwo', 'one\ntwo\n')
  assert.deepEqual([same.added, same.removed], [0, 0])
  const d = diffLines('one\ntwo\n', 'one\nTWO')
  assert.deepEqual(shape(d.hunks), [['same', 1], ['change', 1, 1]])
})

test('two equal texts have no line changed', () => {
  const d = diffLines('a\nb\n', 'a\nb\n')
  assert.deepEqual(shape(d.hunks), [['same', 2]])
  assert.deepEqual([d.added, d.removed], [0, 0])
})

test('the same two texts give the same diff', () => {
  const from = Array.from({ length: 400 }, (_, i) => `line ${i % 37} ${i}`).join('\n')
  const to = from.replace('line 5 42', 'changed').replace('line 3 77\n', '')
  assert.deepEqual(diffLines(from, to), diffLines(from, to))
  assert.equal(diffLines(from, to).removed, 2)
})

// A generator with a fixed seed: the pairs are the same on every run.
function* rnd(seed) {
  let x = seed
  for (;;) {
    x = (x * 1103515245 + 12345) & 0x7fffffff
    yield x
  }
}

// lcs is the longest common subsequence of two short lists of lines, by the
// table every textbook shows — the figure the shortest script is held to.
function lcs(a, b) {
  const row = new Array(b.length + 1).fill(0)
  for (let i = 1; i <= a.length; i++) {
    const next = [0]
    for (let j = 1; j <= b.length; j++) next[j] = a[i - 1] === b[j - 1] ? row[j - 1] + 1 : Math.max(row[j], next[j - 1])
    row.splice(0, row.length, ...next)
  }
  return row[b.length]
}

test('the script is valid and the shortest on many pairs of short texts', () => {
  const gen = rnd(20261212)
  for (let caseNo = 0; caseNo < 3000; caseNo++) {
    const words = caseNo % 3 === 0 ? ['a', 'b'] : caseNo % 3 === 1 ? ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h'] : ['a', 'b', 'c']
    const make = () => Array.from({ length: gen.next().value % 9 }, () => words[gen.next().value % words.length])
    const a = make()
    const b = make()
    const from = a.join('\n')
    const d = diffLines(from, b.join('\n'))
    assert.equal(through(from, d.hunks), b.join('\n'), `case ${caseNo} plays back`)
    const shortest = a.length + b.length - 2 * lcs(a, b)
    assert.equal(d.added + d.removed, shortest, `case ${caseNo} is the shortest script`)
  }
})

test('two texts too far apart for the search still give a valid script', () => {
  // All lines distinct and shuffled: no patience anchor in order, and the
  // search is over its budget.
  const n = 3000
  const a = Array.from({ length: n }, (_, i) => `line ${i}`)
  const b = [...a].reverse()
  const d = diffLines(a.join('\n'), b.join('\n'))
  assert.equal(through(a.join('\n'), d.hunks), b.join('\n'))
  assert.ok(d.added + d.removed <= 2 * n)
  // Two texts with nothing in common: every line removed and every line
  // added, as one change.
  const other = Array.from({ length: n }, (_, i) => `other ${i}`)
  const far = diffLines(a.join('\n'), other.join('\n'))
  assert.deepEqual(shape(far.hunks), [['change', n, n]])
  assert.equal(through(a.join('\n'), far.hunks), other.join('\n'))
})

test('a long run of the lines that stand in both is folded in its middle, three kept at each end', () => {
  const a = Array.from({ length: 21 }, (_, i) => `line ${i}`)
  const to = a.map((line, i) => (i === 0 || i === 20 ? `${line} changed` : line))
  const d = diffLines(a.join('\n'), to.join('\n'))
  const rows = rowsOf(d.hunks, () => false, CONTEXT)
  assert.deepEqual(
    rows.map((r) => r.kind).join(' '),
    'pair same same same fold same same same pair',
  )
  assert.deepEqual([rows[4].count, rows[4].n, rows[1].line.n, rows[7].line.n], [13, 5, 2, 20])
  // Opened, the fold stays as the way to close it and the whole run is drawn
  // under it; without a context the run is one fold.
  const opened = rowsOf(d.hunks, () => true, CONTEXT)
  assert.equal(opened.length, 22)
  assert.deepEqual([opened[1].open, opened[1].count, opened[1].n], [true, 19, 2])
  assert.deepEqual(
    rowsOf(d.hunks, () => false)
      .map((r) => r.kind)
      .join(' '),
    'pair fold pair',
  )
})

test('a document of 5,000 lines is diffed in under 50 ms', (t) => {
  const a = Array.from({ length: 5000 }, (_, i) => `Line ${i} of the document: the text stands here, with a word or two.\n`)
  const from = a.join('')
  const to = a
    .map((line, i) => (i % 397 === 100 ? line.replace('stands', 'stood') : i % 613 === 200 ? '' : i % 509 === 300 ? `${line}Inserted after ${i}.\n` : line))
    .join('')
  const expected = diffLines(from, to)
  assert.ok(expected.added > 5 && expected.removed > 5)
  assert.equal(through(from, expected.hunks), linesOf(to).join('\n'))
  // The best of five runs: a host shared with other work slows one run and
  // not the diff.
  let best = Infinity
  for (let i = 0; i < 5; i++) {
    const t0 = process.hrtime.bigint()
    diffLines(from, to)
    const ms = Number(process.hrtime.bigint() - t0) / 1e6
    if (ms < best) best = ms
  }
  t.diagnostic(`5,000 lines, ${expected.added} added and ${expected.removed} removed: ${best.toFixed(2)} ms`)
  assert.ok(best < 50, `the diff took ${best.toFixed(1)} ms`)
})
