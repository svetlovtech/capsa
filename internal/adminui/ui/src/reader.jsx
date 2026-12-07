// The reader's building blocks, carried from the page as it was before:
// a reading subset of CommonMark as DOM nodes, the frontmatter as a list, a
// file split into its parts, and a task's lifecycle in words. Nothing here
// reaches for an HTML sink — every string is a text node (the policy has no
// unsafe-inline, and ui_test.go guards the bundle).
import { Fragment, useId } from 'react'
import { BASE, Link } from './router.jsx'

// browseTo is the route of a concept in the browser, under the console's
// base: its bundle and its path, each segment its own.
export function browseTo(slug, path) {
  return `/browse/${encodeURIComponent(slug)}/${String(path || '').split('/').map(encodeURIComponent).join('/')}`
}

// browsePath is the same route as an address.
export function browsePath(slug, path) {
  return BASE + browseTo(slug, path)
}

const INLINE_CODE = /(`[^`\n]+`)/
const INLINE_LINK = /(\[[^\]\n]+\]\([^)\s]+(?:\s+"[^"]*")?\))/
const INLINE_EMPH = /(\*\*[^*\n]+\*\*|__[^_\n]+__|\*[^*\s][^*\n]*?\*|_[^_\s][^_\n]*?_)/
const ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/
const HEADING = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/
const FENCE = /^\s{0,3}(`{3,}|~{3,})\s*([\w+#.-]*)\s*$/
const RULE = /^\s{0,3}([-*_])(\s*\1){2,}\s*$/

// The lifecycle of a Task in the OKF status field. A task without a status
// reads as stable, which for a task is open.
const TASK_STATUSES = { stable: 'open', open: 'open', in_progress: 'in progress', done: 'done', failed: 'failed', cancelled: 'cancelled' }

// statusWord is a concept's status as a chip says it: for a Task its
// lifecycle, in words.
export function statusWord(status, type) {
  const raw = status || 'unknown'
  return type === 'Task' && TASK_STATUSES[raw] ? TASK_STATUSES[raw] : raw
}

// statusKind is the chip's tone — a second signal only: the word says the
// rest.
export function statusKind(status, type) {
  const raw = status || 'unknown'
  if (raw === 'deprecated' || raw === 'stale') return 'warn'
  if (type === 'Task' && raw === 'done') return 'ok'
  if (type === 'Task' && raw === 'failed') return 'danger'
  return ''
}

// isCurrent says whether a concept is current knowledge — the store's own
// rule of a listing: draft or stable, and not a Task, whose status is a
// lifecycle and so never one of the two.
export function isCurrent(status, type) {
  return type !== 'Task' && (status === 'draft' || status === 'stable')
}

// conceptLink resolves a markdown link against the concept it sits in: a
// bundle-relative path to a .md file, or to a path without an extension (an
// OKF concept id). Anything else — other schemes, anchors, files of another
// kind — answers null: the console cannot open it.
export function conceptLink(href, fromPath) {
  const clean = String(href).split('#')[0].trim()
  if (!clean || /^[a-z][a-z0-9+.-]*:/i.test(clean)) return null
  const last = clean.replace(/\\/g, '/').split('/').pop()
  const ext = /\.[a-z0-9]+$/i.exec(last)
  if (ext && ext[0].toLowerCase() !== '.md') return null
  const dir = fromPath ? fromPath.split('/').slice(0, -1).join('/') + '/' : ''
  const joined = clean.startsWith('/') ? clean : dir + clean
  const out = []
  for (const seg of joined.replace(/\\/g, '/').split('/')) {
    if (!seg || seg === '.') continue
    if (seg === '..') out.pop()
    else out.push(seg)
  }
  return out.join('/').replace(/\.md$/i, '')
}

// splitFile separates a concept's frontmatter block from its body.
export function splitFile(content) {
  const match = /^\ufeff?---\r?\n([\s\S]*?)\r?\n---[ \t]*(?:\r?\n|$)/.exec(content)
  if (!match) return { frontmatter: '', body: content }
  return { frontmatter: match[1], body: content.slice(match[0].length) }
}

// frontmatterValue is the scalar value of a top-level key of a frontmatter
// block, with its quotes dropped; undefined when the key is absent.
export function frontmatterValue(raw, key) {
  for (const line of String(raw || '').split('\n')) {
    const top = /^([^\s:#][^:]*):(?:\s+(.*))?$/.exec(line)
    if (top && top[1] === key) return (top[2] || '').trim().replace(/^["'](.*)["']$/, '$1')
  }
  return undefined
}

// derivedFrom is the episodes a concept was written from (x-capsa-derived-from):
// their ids, inline or as a list under the key.
export function derivedFrom(raw) {
  const lines = String(raw || '').split('\n')
  for (let i = 0; i < lines.length; i++) {
    const m = /^x-capsa-derived-from:(.*)$/.exec(lines[i])
    if (!m) continue
    const ids = m[1].match(/\d+/g) || []
    if (ids.length) return ids
    for (let j = i + 1; j < lines.length && /^\s+-\s*/.test(lines[j]); j++) {
      const id = /\d+/.exec(lines[j])
      if (id) ids.push(id[0])
    }
    return ids
  }
  return []
}

// Frontmatter is the frontmatter block as a key/value list: a top-level key
// and its scalar value, then every indented line beneath it in monospace, in
// order and indented as written.
export function Frontmatter({ raw }) {
  const rows = []
  raw.split('\n').forEach((line) => {
    if (!line.trim() || /^(#|---)/.test(line.trim())) return
    const top = /^([^\s:#][^:]*):(?:\s+(.*))?$/.exec(line)
    if (top) {
      rows.push(
        <dt className="mono" key={`k${rows.length}`}>
          {top[1]}
        </dt>,
        <dd className="fm-value" key={`v${rows.length}`}>
          {top[2] || ''}
        </dd>,
      )
      return
    }
    // A nested line joins the value before it as a line of its own.
    const depth = line.match(/^ */)[0].length
    rows.push(
      <div className="fm-line mono" data-depth={Math.min(Math.round(depth / 2), 6)} key={`n${rows.length}`}>
        {line.trim()}
      </div>,
    )
  })
  return <dl className="doc-facts doc-facts-wide fm">{rows}</dl>
}

// inlineNodes is a run of text with its inline code, links and emphasis.
// Elements carry keys; strings are text nodes.
function inlineNodes(text, ctx, st) {
  const out = []
  const add = (node) => out.push(<Fragment key={st.k()}>{node}</Fragment>)
  for (const part of text.split(INLINE_CODE)) {
    if (part.length >= 2 && part.startsWith('`') && part.endsWith('`')) {
      add(<code>{part.slice(1, -1)}</code>)
      continue
    }
    for (const piece of part.split(INLINE_LINK)) {
      const link = /^\[([^\]\n]+)\]\(([^)\s]+)(?:\s+"([^"]*)")?\)$/.exec(piece)
      if (link) {
        add(linkNode(link[1], link[2], link[3], ctx, st))
        continue
      }
      for (const bit of piece.split(INLINE_EMPH)) {
        const emph = /^(\*\*|__)(.+)\1$/.exec(bit) || /^(\*|_)(.+)\1$/.exec(bit)
        if (emph) {
          const Tag = emph[1].length === 2 ? 'strong' : 'em'
          add(<Tag>{emph[2]}</Tag>)
        } else if (bit) out.push(bit)
      }
    }
  }
  return out
}

// linkNode is a markdown link: one to a concept of the same bundle opens it
// in the reader (a link, so it works without the router); an http, https or
// mailto address opens in a new tab; anything else stays text beside its
// address.
function linkNode(label, href, title, ctx, st) {
  const target = ctx.slug ? conceptLink(href, ctx.basePath) : null
  if (target) {
    return (
      <Link className="link" to={browseTo(ctx.slug, target)}>
        {inlineNodes(label, ctx, st)}
      </Link>
    )
  }
  if (/^(https?:|mailto:)/i.test(href)) {
    return (
      <a href={href} target="_blank" rel="noopener noreferrer" title={title || undefined}>
        {inlineNodes(label, ctx, st)}
      </a>
    )
  }
  return (
    <>
      {inlineNodes(label, ctx, st)}
      <span className="muted"> ({href})</span>
    </>
  )
}

// listBlock reads one list from lines at i; nested lists are those indented
// deeper than its first item. Answers the node and the index after it.
function listBlock(lines, i, ctx, st) {
  const first = ITEM.exec(lines[i])
  const indent = first[1].length
  const ordered = /\d/.test(first[2][0])
  const items = []
  let item = null
  let text = []
  let open = false
  const close = () => {
    if (open && item) item.push(...inlineNodes(text.join(' '), ctx, st))
    open = false
    text = []
  }
  while (i < lines.length) {
    const m = ITEM.exec(lines[i])
    if (m && m[1].length === indent && /\d/.test(m[2][0]) === ordered) {
      close()
      item = []
      items.push(item)
      text = [m[3]]
      open = true
      i++
      continue
    }
    if (m && m[1].length > indent && item) {
      close()
      const sub = listBlock(lines, i, ctx, st)
      item.push(sub.node)
      i = sub.next
      continue
    }
    if (!lines[i].trim()) {
      // A blank line ends the list unless an indented line follows.
      if (i + 1 < lines.length && /^\s+\S/.test(lines[i + 1])) {
        i++
        continue
      }
      break
    }
    if (/^\s+\S/.test(lines[i]) && item) {
      text.push(lines[i].trim())
      open = true
      i++
      continue
    }
    break
  }
  close()
  const Tag = ordered ? 'ol' : 'ul'
  return {
    node: (
      <Tag key={st.k()}>
        {items.map((content, n) => (
          <li key={n}>{content}</li>
        ))}
      </Tag>
    ),
    next: i,
  }
}

// depthsUsed are the heading depths a document uses, smallest first — a
// quote's headings included, a fenced block's not. The depths are ranked as
// they stand in the document: a depth is always above a deeper one, and a
// depth the document skipped leaves no hole in the levels.
function depthsUsed(lines) {
  const used = new Set()
  let fence = ''
  for (const raw of lines) {
    const line = raw.replace(/^\s{0,3}> ?/, '')
    const f = FENCE.exec(line)
    if (f) {
      if (!fence) fence = f[1][0]
      else if (f[1][0] === fence) fence = ''
      continue
    }
    if (fence) continue
    const h = HEADING.exec(line)
    if (h) used.add(h[1].length)
  }
  return [...used].sort((a, b) => a - b)
}

// titleHeadingAt is the line a body opens with when that line is a heading
// saying the concept's title — blank lines alone may come before it; -1
// otherwise. The page names the title above the body, so the heading would
// say it twice; one of another text, or one further down, stays.
function titleHeadingAt(lines, title) {
  if (typeof title !== 'string' || !title.trim()) return -1
  let i = 0
  while (i < lines.length && !lines[i].trim()) i++
  const h = i < lines.length ? HEADING.exec(lines[i]) : null
  return h && h[2] === title.trim() ? i : -1
}

// focusHeading moves the focus to the heading a contents link names, after
// the browser has scrolled to it.
function focusHeading(event) {
  const id = event.currentTarget.getAttribute('href').slice(1)
  requestAnimationFrame(() => document.getElementById(id)?.focus())
}

// Toc is the table of contents of a rendered body: the headings as links.
export function Toc({ headings, titleId }) {
  return (
    <nav className="toc" aria-labelledby={titleId}>
      <h3 id={titleId}>On this page</h3>
      <ol>
        {headings.map((h) => (
          <li className={`toc-l${h.level}`} key={h.id}>
            <a href={`#${h.id}`} onClick={focusHeading}>
              {h.text}
            </a>
          </li>
        ))}
      </ol>
    </nav>
  )
}

// useBody renders a markdown body through the reading subset — ATX
// headings, fenced code, lists nested by indentation, quotes, rules and
// paragraphs; inline code, links, bold and italic — and answers its nodes
// and its headings [{level, id, text}] for a table of contents. What it
// does not know stays as text. base is the level the document's shallowest
// heading renders at (3: under the view's h1 and a section's h2). title is
// the concept's, as the page names it above the body: a body that opens with
// a heading of the same text does not draw it — nor list it in the contents —
// and the headings under it close up a level.
function useBody(body, slug, path, base = 3, title) {
  // useId keeps the heading ids unique when two bodies share a page.
  const uid = useId().replace(/[^a-zA-Z0-9]/g, '')
  // st.n keys the nodes; st.h numbers the heading ids — a quote's headings
  // take numbers too, so no id is twice on the page.
  const st = { n: 0, h: 0, k: () => `n${st.n++}` }
  const ctx = { slug, basePath: path }
  const lines = String(body).replace(/\r\n?/g, '\n').split('\n')
  const titled = titleHeadingAt(lines, title)
  const depths = depthsUsed(titled < 0 ? lines : lines.filter((_, i) => i !== titled))
  // base is the level of the document's shallowest depth; a depth not seen
  // (none, after depthsUsed) is the deepest.
  const levelOf = (depth) => {
    const at = depths.indexOf(depth)
    return at < 0 ? 6 : Math.min(base + at, 6)
  }
  const headings = []

  const render = (src, top) => {
    const out = []
    let para = []
    let i = 0
    const flush = () => {
      if (!para.length) return
      out.push(<p key={st.k()}>{inlineNodes(para.join(' '), ctx, st)}</p>)
      para = []
    }
    while (i < src.length) {
      // The heading of the title, at the top of the body alone: nothing
      // comes before it but blank lines, so there is nothing to flush.
      if (top && i === titled) {
        i++
        continue
      }
      const line = src[i]
      const fence = FENCE.exec(line)
      if (fence) {
        flush()
        const buf = []
        i++
        const end = new RegExp('^\\s{0,3}' + fence[1][0] + '{' + fence[1].length + ',}\\s*$')
        while (i < src.length && !end.test(src[i])) buf.push(src[i++])
        i++
        out.push(
          <pre className="code" data-lang={fence[2] || undefined} key={st.k()}>
            <code>{buf.join('\n')}</code>
          </pre>,
        )
        continue
      }
      const h = HEADING.exec(line)
      if (h) {
        flush()
        const level = levelOf(h[1].length)
        const id = `sec-${uid}-${++st.h}`
        const Tag = `h${level}`
        out.push(
          <Tag id={id} tabIndex={-1} key={st.k()}>
            {inlineNodes(h[2], ctx, st)}
          </Tag>,
        )
        // Only the body's own headings make the contents; a quote's are
        // rendered where they sit.
        if (top) headings.push({ level, id, text: h[2] })
        i++
        continue
      }
      if (RULE.test(line)) {
        flush()
        out.push(<hr key={st.k()} />)
        i++
        continue
      }
      if (/^\s{0,3}>/.test(line)) {
        flush()
        const buf = []
        while (i < src.length && /^\s{0,3}>/.test(src[i])) buf.push(src[i++].replace(/^\s{0,3}> ?/, ''))
        out.push(<blockquote key={st.k()}>{render(buf, false)}</blockquote>)
        continue
      }
      if (/^\s*([-*+]|\d+[.)])\s+\S/.test(line)) {
        flush()
        const found = listBlock(src, i, ctx, st)
        out.push(found.node)
        i = found.next
        continue
      }
      if (!line.trim()) {
        flush()
        i++
        continue
      }
      para.push(line.trim())
      i++
    }
    flush()
    return out
  }

  const nodes = render(lines, true)
  return { nodes, headings }
}

// Body is a markdown body without its table of contents.
export function Body({ body, slug, path, base }) {
  const { nodes } = useBody(body, slug, path, base)
  return <div className="reader">{nodes}</div>
}

// Reader is a concept's body: the text, with a table of contents beside it
// when two headings or more earn one (sticky on wide screens, a row of chips
// under 960px — styles.css). title is the concept's: a body that opens with
// it as a heading does not say it twice.
export function Reader({ body, slug, path, title }) {
  const { nodes, headings } = useBody(body, slug, path, 3, title)
  const titleId = `toc-${useId().replace(/[^a-zA-Z0-9]/g, '')}`
  if (headings.length < 2) return <div className="reader">{nodes}</div>
  return (
    <div className="reader-grid">
      <Toc headings={headings} titleId={titleId} />
      <div className="reader">{nodes}</div>
    </div>
  )
}
