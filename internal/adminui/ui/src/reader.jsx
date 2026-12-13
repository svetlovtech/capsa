// The reader's building blocks, carried from the page as it was before:
// a reading subset of CommonMark as DOM nodes, the frontmatter as a list, a
// file split into its parts, and a task's lifecycle in words. Nothing here
// reaches for an HTML sink — every string is a text node (the policy has no
// unsafe-inline, and ui_test.go guards the bundle).
import { Fragment, useEffect, useId, useState } from 'react'
import { Link } from './router.jsx'
import { api } from './api.js'
import { Failure } from './ui.jsx'

// browseTo is the route of a concept in the browser, under the console's
// base: its bundle and its path, each segment its own.
export function browseTo(slug, path) {
  return `/browse/${encodeURIComponent(slug)}/${String(path || '').split('/').map(encodeURIComponent).join('/')}`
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
function conceptLink(href, fromPath) {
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
  return <dl className="doc-facts">{rows}</dl>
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
function Toc({ headings, titleId }) {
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
function Body({ body, slug, path, base }) {
  const { nodes } = useBody(body, slug, path, base)
  return <div className="reader">{nodes}</div>
}

// A Document keeps its source's hash and the reader that read it in two keys
// of its frontmatter; the door of files answers the bytes by the hash, under
// the type it came with. What a browser shows in a tab is opened; the rest —
// HTML and SVG always, which would run under the console's origin — is saved.
const SOURCE_SHA = 'x-capsa-source-sha256'
const SOURCE_READER = 'x-capsa-source-reader'
const SHA256 = /^[0-9a-f]{64}$/
const SHOWN = /^(application\/pdf|image\/(png|jpeg|gif|webp)|text\/plain)(\s*;|$)/
const PICTURE = /^image\//
const NO_TEXT = /^no text was read\b/
// EXTENSION names a saved original under its type: one for every type a reader
// takes a text from. Any other type is saved as .bin — never by the stem alone,
// which no program knows how to open.
const EXTENSION = {
  'application/pdf': 'pdf',
  'application/vnd.openxmlformats-officedocument.wordprocessingml.document': 'docx',
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet': 'xlsx',
  'text/html': 'html',
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/gif': 'gif',
  'image/webp': 'webp',
  'text/plain': 'txt',
}

// scalar is a top-level key, or the plain or quoted value after it, as YAML
// reads it: a quoted one is what stands between its quotes, where a # is a
// character; a plain one ends where a comment begins — a # after a space, or
// at the start.
function scalar(text) {
  const s = String(text || '').trim()
  const quote = s.charAt(0)
  if (quote !== '"' && quote !== "'") return s.replace(/(^|\s)#.*$/s, '').trim()
  const end = s.indexOf(quote, 1)
  return end < 0 ? s.slice(1) : s.slice(1, end)
}

// sourceKeys reads a frontmatter as a Document's: its source's hash and the
// reader, or null for a concept that is not a Document or keeps no hash. A
// key is read as the server reads one — quoted, or followed by a comment —
// so a Document it stores is a Document here.
export function sourceKeys(frontmatter) {
  let type = ''
  let sha256 = ''
  let reader = ''
  for (const line of String(frontmatter).split('\n')) {
    const top = /^([^\s:#][^:]*):(?:\s+(.*))?$/.exec(line)
    if (!top) continue
    const key = scalar(top[1])
    const value = scalar(top[2])
    if (key === 'type') type = value
    else if (key === SOURCE_SHA) sha256 = value
    else if (key === SOURCE_READER) reader = value
  }
  return type === 'Document' && SHA256.test(sha256) ? { sha256, reader } : null
}

// sourceName is what a saved original is called: the concept's path is the
// source's name without its extension, which the store keeps nowhere else, and
// the type's is put back — .bin for a type the table does not know.
export function sourceName(path, type) {
  const stem = String(path || '').replace(/\.md$/i, '').split('/').pop() || 'source'
  return `${stem}.${EXTENSION[String(type || '').split(';')[0].trim().toLowerCase()] || 'bin'}`
}

// grouped is a count as a person reads it: the thousands apart.
function grouped(n) {
  return /^\d+$/.test(String(n)) ? String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ',') : String(n ?? '')
}

// useSource is a Document's source, learned by the reader itself — the pages
// pass a body and not the frontmatter. The concept's view gives the two keys;
// the door of files is asked for the type and the size alone, its bytes
// released unread. A hash the door does not know is said, not hidden; a door
// that failed is said apart from the concept, whose read is the page's own,
// with the way to ask it again. The first render draws nothing of it: a
// concept that is not a Document never asks the door.
function useSource(slug, path, body) {
  const [source, setSource] = useState(null)
  const [attempt, again] = useState(0)
  useEffect(() => {
    setSource(null)
    if (!slug || !path) return undefined
    let live = true
    const base = `/api/admin/bundles/${encodeURIComponent(slug)}`
    const concept = `${base}/concepts/${String(path).split('/').map(encodeURIComponent).join('/')}`
    const ask = async () => {
      let keys
      try {
        const view = await api.get(concept)
        if (!live) return
        keys = sourceKeys(splitFile(view.content).frontmatter)
        if (!keys) return
      } catch {
        // The page's own reads say a failure of the server; this one adds nothing.
        return
      }
      // From here a failure is the original's own: the concept was read.
      let answer
      try {
        const res = await fetch(`${base}/files/${keys.sha256}`, { credentials: 'same-origin' })
        if (res.ok) {
          try {
            await res.body?.cancel()
          } catch {
            // The bytes are the door's to release.
          }
          answer = { type: res.headers.get('Content-Type') || '', size: res.headers.get('Content-Length') }
        } else {
          // A failed answer carries no file: its small body is read, so released.
          const failed = await refusal(res)
          answer = res.status === 404 ? { missing: true } : { failed }
        }
      } catch {
        // The request did not reach the server, or its answer broke off.
        answer = { failed: UNREACHED }
      }
      if (live) setSource({ ...keys, ...answer })
    }
    ask()
    return () => {
      live = false
    }
  }, [slug, path, attempt])
  return sourceView(source, slug, path, body, () => again((n) => n + 1))
}

// UNREACHED is a request that did not reach the server, in the words api.js
// gives it.
const UNREACHED = { status: 0, detail: 'The server may be down, or the tunnel closed.' }

// refusal is the door's failed answer as the console shows one: its status and
// the API's detail, or the status alone when the body says none.
async function refusal(res) {
  let data = null
  try {
    data = JSON.parse(await res.text())
  } catch {
    // An answer that is not JSON: its status says what it is.
  }
  return { status: res.status, detail: data && typeof data.detail === 'string' ? data.detail : `HTTP ${res.status}.` }
}

// sourceView is what Source is given for the door's answer: nothing for none;
// a source the store does not hold and a door that failed as they stand — the
// failure with the way to ask it again — before one asks them for a type,
// which they have not; and the facts of a source that stands.
export function sourceView(source, slug, path, body, onRetry) {
  if (!source) return null
  if (source.missing) return { ...source, slug }
  if (source.failed) return { ...source, slug, onRetry }
  // The type as the door answers it is the fact; its base names the file.
  const base = source.type.split(';')[0].trim()
  return {
    ...source,
    slug,
    name: sourceName(path, base),
    // A picture, or a scan no reader took text from: the body says it first.
    noText: PICTURE.test(base) || NO_TEXT.test(String(body).trimStart()),
  }
}

// Source is what the reader says of a Document's original: the way to it —
// «Open the original», a new tab where a browser shows the type, a saved file
// where it does not — and the facts the door answers: the name, the bytes,
// the type, the hash and the reader. A source the store does not hold says so
// in one sentence; a door of files that failed after the concept was read
// says so with its status and the way to ask it again.
export function Source({ source }) {
  const id = `source-${useId().replace(/[^a-zA-Z0-9]/g, '')}`
  if (source.missing) {
    return (
      <section className="source" aria-labelledby={id}>
        <h3 id={id} className="source-title">The original</h3>
        <p className="help">The original is not stored here: nothing answers its hash at the door of files, so there is nothing to open.</p>
      </section>
    )
  }
  if (source.failed) {
    return (
      <section className="source" aria-labelledby={id}>
        <h3 id={id} className="source-title">The original</h3>
        <Failure error={source.failed} onRetry={source.onRetry}>
          <p>The original was not read.</p>
        </Failure>
      </section>
    )
  }
  const shown = SHOWN.test(source.type)
  const facts = [
    ['name', source.name],
    ['bytes', grouped(source.size)],
    ['type', source.type || 'unknown'],
    ['SHA-256', source.sha256],
  ]
  if (source.reader) facts.push(['read by', source.reader])
  return (
    <section className="source" aria-labelledby={id}>
      <h3 id={id} className="source-title">The original</h3>
      <p className="source-way">
        <a
          className="link"
          href={`/api/admin/bundles/${encodeURIComponent(source.slug)}/files/${source.sha256}`}
          target={shown ? '_blank' : undefined}
          rel={shown ? 'noopener noreferrer' : undefined}
          download={shown ? undefined : source.name}
        >
          Open the original
        </a>
        <span className="muted"> · {shown ? 'opens in a new tab' : 'saves the file: a browser shows no tab of this type'}</span>
      </p>
      {source.noText && (
        <p className="help">
          No text was read from this source — a picture, or a scan with no text layer. An OCR of the operator&rsquo;s makes a Markdown file of
          the text; stored under this concept&rsquo;s path, it becomes this concept&rsquo;s text.
        </p>
      )}
      <dl className="doc-facts">
        {facts.map(([key, value]) => (
          <Fragment key={key}>
            <dt className="mono">{key}</dt>
            <dd className={key === 'name' || key === 'read by' ? undefined : 'fm-value'}>{value}</dd>
          </Fragment>
        ))}
      </dl>
    </section>
  )
}

// Reader is a concept's body: the text, with a table of contents beside it
// when two headings or more earn one (sticky on wide screens, a row of chips
// under 960px — styles.css). title is the concept's: a body that opens with
// it as a heading does not say it twice. A Document's original, when the
// store holds its source, is opened from above the text.
export function Reader({ body, slug, path, title }) {
  const { nodes, headings } = useBody(body, slug, path, 3, title)
  const titleId = `toc-${useId().replace(/[^a-zA-Z0-9]/g, '')}`
  const source = useSource(slug, path, body)
  return (
    <>
      {source && <Source source={source} />}
      {headings.length < 2 ? (
        <div className="reader">{nodes}</div>
      ) : (
        <div className="reader-grid">
          <Toc headings={headings} titleId={titleId} />
          <div className="reader">{nodes}</div>
        </div>
      )}
    </>
  )
}
