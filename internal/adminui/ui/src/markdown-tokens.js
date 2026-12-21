// The tokens of a Markdown text, for the editor's highlight alone: the Editor
// of browse.jsx draws them as an overlay over its textarea. A reading subset
// of CommonMark — by lines, then between them: the frontmatter block, ATX and
// setext headings, emphasis and strong, code spans, fenced and indented code,
// links and images, list markers, block quotes, a thematic break.
//
// A token is a span of the text as it stands — [start, end) in the string's
// own units — with the tokens it holds: a heading carries the emphasis of its
// text, and nothing is read inside a code span or a code block. The module is
// pure: nothing here reads the page, and this is no parser of a file — the
// reader (reader.jsx) and the OKF consumer read a concept their own way.

const BLANK = /^[ \t]*$/
const FRONTMATTER_OPEN = /^\ufeff?---[ \t]*$/
const FRONTMATTER_CLOSE = /^---[ \t]*$/
const FENCE_OPEN = /^ {0,3}(`{3,}|~{3,})/
const FENCE_CLOSE = /^ {0,3}(`{3,}|~{3,})[ \t]*$/
const ATX = /^ {0,3}(#{1,6})(?:[ \t]+|$)/
const RULE = /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/
const SETEXT = /^ {0,3}(?:=+|-+)[ \t]*$/
const QUOTE = /^ {0,3}>/
const ITEM = /^ {0,3}(?:[-*+]|\d{1,9}[.)])(?=[ \t]|$)/
const INDENT = /^(?: {4}|\t)/
// An opener between the lines: an escape stands for its character, and is no
// opener at all.
const OPENER = /\\[\\`*_{}[\]()#+\-.!>~|]|(`+)|\*\*|__|\*|_|(!?\[)/g
// A link is read in two steps, each at its place: where the label ends — the
// first `]` or line break after the bracket — and whether a destination in
// parentheses follows that `]`.
const LABEL_END = /[\]\n]/g
const LINK_TAIL = /\]\([ \t]*(<[^>\s]*>|[^()\s]+)(?:[ \t]+(?:"[^"\n]*"|'[^'\n]*'))?[ \t]*\)/y
// The scan for a closer meets what stands for other things: an escape, the
// same class as OPENER's, and a run of backticks — a code span is skipped
// whole, so nothing inside it closes an emphasis.
const CLOSER = /\\[\\`*_{}[\]()#+\-.!>~|]|(`+)|\*+|_+/g
// No token is read inside one nested deeper than this: the text stands as it
// is, and the depth of the calls — here and in the overlay's walk — is bound
// whatever the text holds.
const MAX_NEST = 64

const isSpace = (ch) => ch !== undefined && /\s/.test(ch)
const isWord = (ch) => ch !== undefined && /[0-9A-Za-z]/.test(ch)
const token = (type, start, end, children = []) => ({ type, start, end, children })

// The characters the scans read since the last read: a test's measure of the
// work — never a clock, which a slow machine breaks (AGENTS.md's rule 8).
// Nothing on the page reads it.
let steps = 0

/** stepsTaken answers the characters the scans read since its last call and starts the count again. */
export function stepsTaken() {
  const n = steps
  steps = 0
  return n
}

// read is one step of a scan: what the expression found from where it stood
// — nothing, at the text's end. The characters read to get there are the
// work: a scan that starts again behind every opener reads the text again,
// and the count grows with it where a count of scans would stay linear.
function read(scan, text) {
  const from = scan.lastIndex
  const m = scan.exec(text)
  steps += (m ? m.index + m[0].length : text.length) - from
  return m
}

function linesOf(text) {
  const out = []
  const breaks = /\r\n|\n|\r/g
  let at = 0
  for (let m = breaks.exec(text); m; m = breaks.exec(text)) {
    out.push({ start: at, end: m.index })
    at = m.index + m[0].length
  }
  if (at < text.length) out.push({ start: at, end: text.length })
  return out
}

// codeEnd answers where the code span opening at s ends — the next run of
// backticks as long — or -1: an unclosed run is text.
function codeEnd(text, s, n, to) {
  const runs = /`+/g
  runs.lastIndex = s + n
  for (let m = read(runs, text); m && m.index < to; m = read(runs, text)) {
    if (m[0].length === n) return m.index + n
  }
  return -1
}

// canOpen says whether the marker at s opens an emphasis: its content starts
// with a non-space, and an underscore never splits a word.
const canOpen = (text, s, marker) =>
  !isSpace(text[s + marker.length]) && !(marker[0] === '_' && isWord(text[s - 1]))

// emphEnd answers where the emphasis opening at s with the marker ends, or
// -1 when no closer stands before to — and then none stands before to for
// any later opener of the same marker either. The closer is a run of the
// marker, closed by its last characters — the ones before may close an
// emphasis this one holds, as in `**a *b***`. An escape and a closed code
// span are passed over: `*see `a*b` here*` closes at its last asterisk.
function emphEnd(text, s, marker, to) {
  const n = marker.length
  const ch = marker[0]
  const scan = new RegExp(CLOSER.source, 'g')
  scan.lastIndex = s + n
  for (let m = read(scan, text); m && m.index < to; m = read(scan, text)) {
    if (m[0].startsWith('\\')) continue
    if (m[1]) {
      // An unclosed run is text, and the scan goes on after it.
      const e = codeEnd(text, m.index, m[1].length, to)
      if (e > 0) scan.lastIndex = e
      continue
    }
    if (m[0][0] !== ch) continue
    const end = Math.min(m.index + m[0].length, to)
    if (end - m.index < n) continue
    if (isSpace(text[m.index - 1])) continue
    if (ch === '_' && end === m.index + m[0].length && isWord(text[end])) continue
    return end
  }
  return -1
}

// labelOpens says whether the bracket whose label starts at from is the one
// the `]` at c closes: no unescaped `[` stands between them — `[x [y](z)`
// opens its link at the second bracket alone. An escape inside the label
// stands for its character and opens nothing.
function labelOpens(text, from, c) {
  const scan = /\\.|(?=\[)/g
  scan.lastIndex = from
  for (let m = read(scan, text); m && m.index < c; m = read(scan, text)) {
    if (!m[0]) return false
  }
  return true
}

// inline reads the spans between the lines of text[from, to): escapes, code
// spans, emphasis, strong, links and images — the rest is text. Its work is
// read once for its length: an opener that finds no closer says so for the
// later ones of its marker, and a label's end is found once for every bracket
// it answers.
function inline(text, from, to, depth = 0) {
  const out = []
  const scan = new RegExp(OPENER.source, 'g')
  scan.lastIndex = from
  // The markers whose first opener found no closer.
  const unmatched = new Set()
  // A label's end: the place found and the place asked of — any place between
  // the two has the same answer.
  let labelFrom = -1
  let labelAt = -1
  const labelEnd = (i) => {
    if (i < labelFrom || i > labelAt) {
      LABEL_END.lastIndex = i
      const m = read(LABEL_END, text)
      labelFrom = i
      labelAt = m && m.index < to ? m.index : to
    }
    return labelAt
  }
  for (let m = read(scan, text); m && m.index < to; m = read(scan, text)) {
    const s = m.index
    const [whole, ticks, bracket] = m
    if (whole.startsWith('\\')) continue
    if (ticks) {
      const e = codeEnd(text, s, ticks.length, to)
      if (e < 0) continue
      out.push(token('code', s, e))
      scan.lastIndex = e
    } else if (bracket) {
      // The label starts after the bracket, `[` or `![`.
      const open = s + bracket.length
      const c = labelEnd(open)
      if (text[c] !== ']' || !labelOpens(text, open, c)) continue
      LINK_TAIL.lastIndex = c
      const tail = LINK_TAIL.exec(text)
      // A link lies inside the range it is read in: one that runs past it —
      // the label of an emphasis, a line — is no link here.
      if (!tail || c + tail[0].length > to) continue
      const end = c + tail[0].length
      const image = bracket === '!['
      const nodes = image || depth >= MAX_NEST ? [] : inline(text, open, c, depth + 1)
      out.push(token(image ? 'image' : 'link', s, end, nodes))
      scan.lastIndex = end
    } else {
      let e = -1
      if (canOpen(text, s, whole) && !unmatched.has(whole)) {
        e = emphEnd(text, s, whole, to)
        if (e < 0) unmatched.add(whole)
      }
      if (e < 0) continue
      const inner = depth < MAX_NEST ? inline(text, s + whole.length, e - whole.length, depth + 1) : []
      out.push(token(whole.length === 2 ? 'strong' : 'em', s, e, inner))
      scan.lastIndex = e
    }
  }
  return out
}

// tokenize answers the tokens of a Markdown text in the order of their starts,
// each with the tokens it holds.
export function tokenize(text = '') {
  const out = []
  const lines = linesOf(text)
  // para is the lines of the paragraph being read: it ends where the next
  // line is not its text, and its last line may underline the ones before.
  const para = []
  const flush = () => {
    if (!para.length) return
    const first = lines[para[0]]
    const last = lines[para[para.length - 1]]
    if (para.length > 1 && SETEXT.test(text.slice(last.start, last.end))) {
      const body = lines[para[para.length - 2]]
      out.push(token('heading', first.start, body.end, inline(text, first.start, body.end)))
      out.push(token('heading', last.start, last.end))
    } else {
      out.push(...inline(text, first.start, last.end))
    }
    para.length = 0
  }
  // An indented code block runs over the indented lines after a blank one.
  let code = null
  const closeCode = () => {
    if (code) out.push(token('code', code.start, code.end))
    code = null
  }
  let fence = null
  // before is the kind of the line before: an indented line is code after a
  // blank one, the first, a block's end or another of its kind — never the
  // continuation of a paragraph, a list item or a quote.
  let before = 'start'
  let i = 0
  while (i < lines.length) {
    const line = lines[i]
    const s = text.slice(line.start, line.end)
    if (fence) {
      const close = FENCE_CLOSE.exec(s)
      if (close && close[1][0] === fence.char && close[1].length >= fence.len) {
        out.push(token('fence', fence.start, line.end))
        fence = null
        before = 'block'
      }
      i += 1
      continue
    }
    if (i === 0 && FRONTMATTER_OPEN.test(s)) {
      // The frontmatter runs to its closing line; unclosed, to the end.
      const bom = s.charCodeAt(0) === 0xfeff ? 1 : 0
      let close = -1
      for (let j = 1; j < lines.length; j++) {
        if (FRONTMATTER_CLOSE.test(text.slice(lines[j].start, lines[j].end))) {
          close = j
          break
        }
      }
      out.push(token('frontmatter', bom, close < 0 ? text.length : lines[close].end))
      i = close < 0 ? lines.length : close + 1
      before = 'block'
      continue
    }
    if (BLANK.test(s)) {
      flush()
      closeCode()
      before = 'blank'
      i += 1
      continue
    }
    const open = FENCE_OPEN.exec(s)
    if (open) {
      flush()
      closeCode()
      fence = { char: open[1][0], len: open[1].length, start: line.start }
      i += 1
      continue
    }
    const atx = ATX.exec(s)
    if (atx) {
      flush()
      closeCode()
      out.push(token('heading', line.start, line.end, inline(text, line.start + atx[0].length, line.end)))
      before = 'block'
      i += 1
      continue
    }
    const quote = QUOTE.exec(s)
    if (quote) {
      flush()
      closeCode()
      out.push(token('quote', line.start, line.start + quote[0].length))
      out.push(...inline(text, line.start + quote[0].length, line.end))
      before = 'quote'
      i += 1
      continue
    }
    const item = ITEM.exec(s)
    if (item && !RULE.test(s)) {
      flush()
      closeCode()
      out.push(token('marker', line.start, line.start + item[0].length))
      out.push(...inline(text, line.start + item[0].length, line.end))
      before = 'item'
      i += 1
      continue
    }
    if (SETEXT.test(s) && before === 'para') {
      para.push(i)
      flush()
      before = 'block'
      i += 1
      continue
    }
    if (RULE.test(s)) {
      flush()
      closeCode()
      out.push(token('rule', line.start, line.end))
      before = 'block'
      i += 1
      continue
    }
    if (INDENT.test(s) && (before === 'blank' || before === 'start' || before === 'block' || before === 'indent')) {
      if (before !== 'indent') code = { start: line.start }
      code.end = line.end
      before = 'indent'
      i += 1
      continue
    }
    closeCode()
    para.push(i)
    before = 'para'
    i += 1
  }
  if (fence) out.push(token('fence', fence.start, text.length))
  closeCode()
  flush()
  return out
}

const CLASSES = {
  frontmatter: 'tok-frontmatter',
  heading: 'tok-heading',
  strong: 'tok-strong',
  em: 'tok-em',
  code: 'tok-code',
  fence: 'tok-fence',
  marker: 'tok-marker',
  quote: 'tok-quote',
  rule: 'tok-rule',
  link: 'tok-link',
  image: 'tok-image',
}

// tokenClass is the class of a token's span in the overlay.
export const tokenClass = (type) => `tok ${CLASSES[type] || ''}`.trim()

// highlightNodes is the overlay's content: a run of text as { text }, a token
// as { type, nodes } holding its own — the whole text, in its order.
export function highlightNodes(text = '') {
  const walk = (tokens, from, to) => {
    const nodes = []
    let at = from
    for (const t of tokens) {
      if (at < t.start) nodes.push({ text: text.slice(at, t.start) })
      nodes.push({ type: t.type, nodes: walk(t.children, t.start, t.end) })
      at = t.end
    }
    if (at < to) nodes.push({ text: text.slice(at, to) })
    return nodes
  }
  return walk(tokenize(text), 0, text.length)
}

// followScroll sets the layer where the area is scrolled, so the two show the
// same lines: the overlay has no scroll of its own.
export function followScroll(area, layer) {
  if (!layer) return
  layer.scrollTop = area.scrollTop
  layer.scrollLeft = area.scrollLeft
}
