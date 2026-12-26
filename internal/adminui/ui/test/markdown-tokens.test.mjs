// The tokens of a Markdown text — run by `npm test`. A table of texts and
// their tokens: the frontmatter, a heading with emphasis, a fenced block with
// a link inside (not a link to highlight), a list, an unclosed fence, an empty
// text, one line, CRLF. The texts are invented for the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { followScroll, highlightNodes, stepsTaken, tokenClass, tokenize } from '../src/markdown-tokens.js'

// outline prints a text's tokens: a type and its span a line, the tokens it
// holds under it, and what each covers.
function outline(text) {
  const rows = []
  const walk = (tokens, depth) => {
    for (const t of tokens) {
      rows.push(`${'  '.repeat(depth)}${t.type}:${t.start}-${t.end} ${JSON.stringify(text.slice(t.start, t.end))}`)
      walk(t.children, depth + 1)
    }
  }
  walk(tokenize(text), 0)
  return rows.join('\n')
}

// plain joins the overlay's nodes back into the text they were made of.
function plain(nodes) {
  return nodes.map((n) => (n.type ? plain(n.nodes) : n.text)).join('')
}

const TABLE = [
  ['an empty text', '', ''],
  ['one line', 'just text', ''],
  [
    'the frontmatter, then a heading with emphasis',
    '---\ntype: How-to\ntitle: A\n---\n\n# A *title*\n',
    [
      'frontmatter:0-29 "---\\ntype: How-to\\ntitle: A\\n---"',
      'heading:31-42 "# A *title*"',
      '  em:35-42 "*title*"',
    ].join('\n'),
  ],
  [
    'a frontmatter with a byte-order mark',
    '\ufeff---\r\ntype: Note\r\n---',
    'frontmatter:1-21 "---\\r\\ntype: Note\\r\\n---"',
  ],
  ['an unclosed frontmatter runs to the end', '---\ntype: X\n', 'frontmatter:0-12 "---\\ntype: X\\n"'],
  [
    'a fenced block: a link and an emphasis inside are not read; the ones after are',
    '```md\nsee [x](y) and *em*\n```\n\n[a](b) and ![c](d.png "t")\n',
    [
      'fence:0-29 "```md\\nsee [x](y) and *em*\\n```"',
      'link:31-37 "[a](b)"',
      'image:42-57 "![c](d.png \\"t\\")"',
    ].join('\n'),
  ],
  ['an unclosed fence runs to the end', '```go\nfmt.Println("x")\n', 'fence:0-23 "```go\\nfmt.Println(\\"x\\")\\n"'],
  [
    'a fence closes on a line of its own character, as long or longer',
    '~~~~\n```\n~~~\n~~~~\n\nafter',
    'fence:0-17 "~~~~\\n```\\n~~~\\n~~~~"',
  ],
  [
    'a list: bullets, a number, the emphasis and the link of its items',
    '- one *two*\n- [three](four)\n1. five\n',
    [
      'marker:0-1 "-"',
      'em:6-11 "*two*"',
      'marker:12-13 "-"',
      'link:14-27 "[three](four)"',
      'marker:28-30 "1."',
    ].join('\n'),
  ],
  [
    'an emphasis across a line break of its paragraph',
    'x *a\nb* y',
    'em:2-7 "*a\\nb*"',
  ],
  [
    'setext headings: the lines under the line that underlines them',
    'Title\n=====\n\nText\nmore\n-----\n',
    [
      'heading:0-5 "Title"',
      'heading:6-11 "====="',
      'heading:13-22 "Text\\nmore"',
      'heading:23-28 "-----"',
    ].join('\n'),
  ],
  [
    'CRLF: a heading, a quote with emphasis, a thematic break',
    '# A\r\n\r\n> q *w* e\r\n\r\n***\r\n',
    [
      'heading:0-3 "# A"',
      'quote:7-8 ">"',
      'em:11-14 "*w*"',
      'rule:20-23 "***"',
    ].join('\n'),
  ],
  [
    'an indented code block after a blank line, and the one after a heading',
    'text\n\n    code **x**\n\n# H\n\tcode too\n',
    [
      'code:6-20 "    code **x**"',
      'heading:22-25 "# H"',
      'code:26-35 "\\tcode too"',
    ].join('\n'),
  ],
  [
    'code spans, strong over emphasis, an underscore inside a word',
    'a `code` **b *c*** snake_case_name and _e_ f',
    [
      'code:2-8 "`code`"',
      'strong:9-18 "**b *c***"',
      '  em:13-16 "*c*"',
      'em:39-42 "_e_"',
    ].join('\n'),
  ],
  ['an escape stands for its character', '\\*not em\\* and \\[x](y) and an unclosed `tick', ''],
  [
    'a link whose label holds emphasis; a bracket that opens no link',
    '[**bold** label](https://example.invalid/a) [x] (y)',
    [
      'link:0-43 "[**bold** label](https://example.invalid/a)"',
      '  strong:1-9 "**bold**"',
    ].join('\n'),
  ],
  [
    'an emphasis closes past a code span and past an escaped marker',
    '*see `a*b` here* and *see a\\*b here*',
    ['em:0-16 "*see `a*b` here*"', '  code:5-10 "`a*b`"', 'em:21-36 "*see a\\\\*b here*"'].join('\n'),
  ],
  // A link or an image that runs past the range it is read in is no link:
  // the emphasis ends at its closer, and the rest is text.
  ['a link past the end of its emphasis is text', '*[a*](b)', 'em:0-4 "*[a*"'],
  ['an image past the end of its emphasis is text', '*![a*](b)', 'em:0-5 "*![a*"'],
  [
    'a bracket inside a label opens the link; an escaped one does not',
    '[x [y](z) and [x \\[y](z)',
    ['link:3-9 "[y](z)"', 'link:14-24 "[x \\\\[y](z)"'].join('\n'),
  ],
]

test('a Markdown text is read into the tokens it holds', () => {
  for (const [name, text, expected] of TABLE) {
    assert.equal(outline(text), expected, name)
  }
})

test('the tokens cover their text and hold what lies inside them', () => {
  for (const [, text] of TABLE) {
    const walk = (tokens, outer) => {
      let end = outer ? outer.start : 0
      for (const t of tokens) {
        assert.ok(t.start >= end, 'a token starts after the one before it ends')
        assert.ok(t.end > t.start, 'a token is never empty')
        if (outer) assert.ok(t.start >= outer.start && t.end <= outer.end, 'a token lies inside the one that holds it')
        walk(t.children, t)
        end = t.end
      }
    }
    walk(tokenize(text), null)
  }
})

test('the overlay is the whole text, in its order, and a token is a span of its class', () => {
  assert.deepEqual(highlightNodes('# *a* b\n'), [
    {
      type: 'heading',
      nodes: [{ text: '# ' }, { type: 'em', nodes: [{ text: '*a*' }] }, { text: ' b' }],
    },
    { text: '\n' },
  ])
  for (const [, text] of TABLE) assert.equal(plain(highlightNodes(text)), text)
  const types = new Set()
  const collect = (tokens) => {
    for (const t of tokens) {
      types.add(t.type)
      collect(t.children)
    }
  }
  for (const [, text] of TABLE) collect(tokenize(text))
  assert.deepEqual(
    [...types].sort(),
    ['code', 'em', 'fence', 'frontmatter', 'heading', 'image', 'link', 'marker', 'quote', 'rule', 'strong'],
  )
  for (const type of types) assert.equal(tokenClass(type), `tok tok-${type}`)
})

// depthOf is how deep the first token is nested.
const depthOf = (tokens) => (tokens.length ? 1 + depthOf(tokens[0].children) : 0)

test('nothing is read inside one nested deeper than the bound, and the text stands whole', () => {
  // 32 asterisks are eight strong, one inside the other.
  assert.equal(
    outline('x ' + '*'.repeat(32)),
    [
      'strong:2-34 "********************************"',
      '  strong:4-32 "****************************"',
      '    strong:6-30 "************************"',
      '      strong:8-28 "********************"',
      '        strong:10-26 "****************"',
      '          strong:12-24 "************"',
      '            strong:14-22 "********"',
      '              strong:16-20 "****"',
    ].join('\n'),
  )
  const stars = 'x ' + '*'.repeat(16000)
  const tokens = tokenize(stars)
  // The token at the bound's depth is the last one read: nothing is read
  // inside it.
  assert.equal(depthOf(tokens), 65)
  assert.equal(plain(highlightNodes(stars)), stars)
})

// A line of unmatched brackets and a paragraph of openers with no closer are
// read once for their length — the editor reads its text at every edit. The
// measure is the characters the scans read, never a clock: read once, each
// text is read twice — once for its openers and once for its label's end or
// its closer — and the work it forbids — every one scanning the rest — grows
// with the square (2026-12-21, Node v22: 64,000 brackets read 127,999
// characters and 32,000 openers 191,999, against some 2,000 and 1,500
// million with the cache of either scan off).
test('a long line of unmatched brackets and a paragraph of openers are read once for their length', () => {
  for (const text of ['['.repeat(64000), '*a '.repeat(32000)]) {
    stepsTaken()
    const nodes = highlightNodes(text)
    assert.deepEqual(nodes, [{ text }])
    const read = stepsTaken()
    assert.ok(read <= 8 * text.length, `read once, the text is read a few times over: ${read} for ${text.length}`)
  }
})

test('the layer follows the area it is drawn over, and nothing follows a layer that is not there', () => {
  const layer = { scrollTop: 0, scrollLeft: 0 }
  followScroll({ scrollTop: 40, scrollLeft: 7 }, layer)
  assert.deepEqual(layer, { scrollTop: 40, scrollLeft: 7 })
  followScroll({ scrollTop: 0, scrollLeft: 0 }, layer)
  assert.deepEqual(layer, { scrollTop: 0, scrollLeft: 0 })
  assert.doesNotThrow(() => followScroll({ scrollTop: 1, scrollLeft: 0 }, null))
})
