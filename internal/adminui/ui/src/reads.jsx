// The Reads screen: who read what in a base — by token, the callers that read its documents; by document, the
// listing by reads with each document's readers. Routes: /reads (the bases) and /reads/<slug>. The address is the
// screen's filter, as the Tree's: ?by=token | ?by=document (absent: document), and the narrowing beside it —
// ?token=<id> turns the callers' page to the documents one caller read, ?path=<path> the documents' page to the
// readers of one document — so a link to a view survives a reload.
//
// One read of the admin API (GET …/reads) brings identifiers and figures — never a text. The route is the
// administrator's alone, so the screen is: a member is told so and nothing is asked. A read is an answered call
// of the journal that named the document, within the retention; a document's shows in answers to searches are its
// own figures and name no caller. A page is a hundred and more by the cursor, which stays in the page's memory.
// Every string of the API is a text node.
import { useEffect, useState } from 'react'
import { api } from './api.js'
import { isAdmin, levelOn, NO_BASE, notGiven } from './access.js'
import { useInspect } from './inspect.jsx'
import { pathSegments } from './path-segments.jsx'
import { slugOf } from './review-data.js'
import { BASE, Link } from './router.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import {
  BY_DOCUMENT,
  BY_TOKEN,
  HELP,
  NEVER_READ,
  SIDES,
  SIDE_WORDS,
  browseURL,
  emptyOf,
  filterOf,
  ledeOf,
  mergePage,
  narrowed,
  nextOf,
  readsURL,
  rowsOf,
  screenURL,
} from './reads-data.js'
import { Failure, Loading, View, When } from './ui.jsx'
import './reads.css'

const enc = encodeURIComponent
const count = (n) => n.toLocaleString('en-US')

// useBundles reads the installation's bases — the list of /reads.
function useBundles() {
  const [st, setSt] = useState({ data: null, error: null, tick: 0 })
  useEffect(() => {
    let live = true
    setSt((s) => ({ ...s, data: null, error: null }))
    api.get('/api/admin/bundles').then(
      (d) => live && setSt((s) => ({ ...s, data: d })),
      (e) => live && setSt((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [st.tick])
  return { data: st.data, error: st.error, reload: () => setSt((s) => ({ ...s, tick: s.tick + 1 })) }
}

// ReadsHead is /reads: the bases, each a way into its reads.
function ReadsHead({ me }) {
  const bundles = useBundles()
  const admin = isAdmin(me)
  return (
    <View title="Reads">
      <p className="lede">Who read what in a base — the callers that read its documents, or its documents with the callers that read each. Choose a base to open its reads.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="help">{HELP}</p>
      {bundles.error && <Failure error={bundles.error} onRetry={bundles.reload} />}
      {Array.isArray(bundles.data) && bundles.data.length === 0 && (
        <p className="state">{admin ? <>No bundle yet. A first concept, stored, makes the first.</> : NO_BASE}</p>
      )}
      {Array.isArray(bundles.data) && bundles.data.length > 0 && (
        <ul className="reads-bases">
          {bundles.data.map((b) => (
            <li key={b.slug}>
              <Link to={`/reads/${enc(b.slug)}`} className="mono">
                {b.slug}
              </Link>
              <span>{b.title || '—'} · {count(b.concepts || 0)} concepts</span>
            </li>
          ))}
        </ul>
      )}
      {!bundles.data && !bundles.error && <Loading what="the bundles" />}
    </View>
  )
}

// Open is a link that opens a view of the screen: the address is its filter and a history row stands behind it,
// so Back returns to the view before. A modified click is the browser's, as every link of the console.
function Open({ to, onOpen, className, current, children }) {
  return (
    <a
      href={BASE + to}
      aria-current={current ? 'true' : undefined}
      className={className}
      onClick={(event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
        event.preventDefault()
        onOpen(to)
      }}
    >
      {children}
    </a>
  )
}

// Cell is a column's text with its second line under it — an id under a caller's name — never a style attribute.
function Cell({ main, under }) {
  return (
    <span className="reads-cell">
      {main}
      {under && <span className="reads-sub">{under}</span>}
    </span>
  )
}

// Caller is a reader's cell: the name as the journal spells it — the way to the documents it read where the
// journal gives it an id — and its id under it. A session stands by its name alone.
function Caller({ row, slug, onOpen }) {
  const name = row.actor || row.id
  const main = row.id ? (
    <Open to={screenURL(slug, { by: BY_TOKEN, token: row.id })} onOpen={onOpen} className="reads-name">
      {name}
    </Open>
  ) : (
    <span className="reads-name">{name}</span>
  )
  return <Cell main={main} under={row.id && row.id !== name ? row.id : null} />
}

// Document is a document's cell: its path, a link to Browse, broken between its segments as every path is.
function Document({ row, slug }) {
  return (
    <span className="reads-cell">
      <Link to={browseURL(slug, row.path)} className="mono reads-name">
        {pathSegments(row.path, 'reads-seg')}
      </Link>
    </span>
  )
}

const NUM = new Set(['Documents', 'Reads', 'Opened', 'Shown', 'Readers'])

// Table is the rows of a view under their columns: a figure right-aligned and tabular.
function Table({ head, children }) {
  return (
    <div className="table-wrap">
      <table className="reads-table">
        <thead>
          <tr>
            {head.map((h) => (
              <th key={h} scope="col" className={NUM.has(h) ? 'num' : undefined}>
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  )
}

// BundleReads is /reads/<slug>: the side asked, its narrowing, and the rows.
function BundleReads({ slug, me }) {
  const inspect = useInspect()
  // The filter is the URL's: read at the mount and at Back, written by Open.
  const [filter, setFilterState] = useState(() => filterOf(window.location.search))
  useEffect(() => {
    const onPop = () => setFilterState(filterOf(window.location.search))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  const url = readsURL(slug, filter, { inspect })
  const admin = isAdmin(me)
  const [st, setSt] = useState({ url: '', data: null, error: null, tick: 0 })
  const [rows, setRows] = useState([])
  const [next, setNext] = useState(null)
  const [more, setMore] = useState({ loading: false, error: null })
  useEffect(() => {
    // The read is the administrator's alone: a member is told so below, and nothing is asked.
    if (!admin) return
    let live = true
    setRows([])
    setNext(null)
    setMore({ loading: false, error: null })
    api.get(url).then(
      (d) => {
        if (!live) return
        setRows(rowsOf(d, filter))
        setNext(nextOf(d))
        setSt((s) => ({ ...s, url, data: d, error: null }))
      },
      (e) => live && setSt((s) => ({ ...s, url, data: null, error: e })),
    )
    return () => {
      live = false
    }
  }, [url, st.tick, admin])
  const reload = () => setSt((s) => ({ ...s, tick: s.tick + 1 }))
  const open = (to) => {
    window.history.pushState(null, '', BASE + to)
    setFilterState(filterOf(to.slice(to.indexOf('?') + 1)))
  }
  const loadMore = async () => {
    setMore({ loading: true, error: null })
    try {
      const page = await api.get(readsURL(slug, filter, { cursor: next, inspect }))
      setRows((shown) => mergePage(shown, rowsOf(page, filter)))
      setNext(nextOf(page))
      setMore({ loading: false, error: null })
    } catch (e) {
      setMore({ loading: false, error: e })
    }
  }

  const title = `Reads · ${slug}`
  if (!admin)
    return (
      <View title={title}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          The reads of a base are an administrator’s read. <Link to={`/browse/${enc(slug)}`}>The catalogue of {slug}</Link> lists its documents.
        </p>
      </View>
    )
  const loaded = st.url === url ? st : { data: null, error: null }
  if (!loaded.data && !loaded.error)
    return (
      <View title={title}>
        <Loading what="the reads of the base" />
      </View>
    )
  if (loaded.error)
    return (
      <View title={title}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        {loaded.error.status === 404 ? (
          <p className="state" role="status">
            {slug} is no base of this installation, or is no more. <Link to="/reads">The list of bases</Link>.
          </p>
        ) : (
          <Failure error={loaded.error} onRetry={reload} />
        )}
      </View>
    )

  const one = narrowed(filter)
  // The rows are callers' — by token, or the readers of the one document — or documents': the listing, or one caller's.
  const callers = one ? filter.by === BY_DOCUMENT : filter.by === BY_TOKEN
  return (
    <View title={title}>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="lede">{ledeOf(filter)}</p>
      <nav className="reads-side" aria-label="The side the rows are by">
        {SIDES.map((side) => (
          <Open key={side} to={screenURL(slug, { by: side })} onOpen={open} current={filter.by === side}>
            {SIDE_WORDS[side]}
          </Open>
        ))}
        {one && (
          <Open to={screenURL(slug, { by: filter.by })} onOpen={open} className="reads-whole">
            {filter.by === BY_TOKEN ? 'All tokens' : 'All documents'}
          </Open>
        )}
      </nav>
      <p className="help">{HELP}</p>
      {rows.length === 0 && (
        <p className="state" role="status">
          {emptyOf(filter)}
        </p>
      )}
      {rows.length > 0 && callers && (
        <Table head={one && filter.by === BY_DOCUMENT ? ['Reader', 'Reads', 'Last read'] : ['Reader', 'Documents', 'Reads', 'Last read']}>
          {rows.map((row) => (
            <tr key={row.key} className="reads-row">
              <td>
                <Caller row={row} slug={slug} onOpen={open} />
              </td>
              {!(one && filter.by === BY_DOCUMENT) && <td className="num">{count(row.documents)}</td>}
              <td className="num">{count(row.reads)}</td>
              <td>{row.last_read_at ? <When at={row.last_read_at} /> : <span className="reads-quiet">never</span>}</td>
            </tr>
          ))}
        </Table>
      )}
      {rows.length > 0 && !callers && filter.by === BY_TOKEN && (
        <Table head={['Document', 'Reads', 'Last read']}>
          {rows.map((row) => (
            <tr key={row.key} className="reads-row">
              <td>
                <Document row={row} slug={slug} />
              </td>
              <td className="num">{count(row.reads)}</td>
              <td>
                <When at={row.last_read_at} />
              </td>
            </tr>
          ))}
        </Table>
      )}
      {rows.length > 0 && !callers && filter.by === BY_DOCUMENT && (
        <Table head={['Document', 'Opened', 'Shown', 'Readers']}>
          {rows.map((row) => (
            <tr key={row.key} className="reads-row">
              <td>
                <Document row={row} slug={slug} />
              </td>
              <td className="num">{count(row.opened)}</td>
              <td className="num">{count(row.shown)}</td>
              <td>
                {row.readers > 0 ? (
                  <Open to={screenURL(slug, { by: BY_DOCUMENT, path: row.path })} onOpen={open} className="reads-name num">
                    {count(row.readers)}
                  </Open>
                ) : (
                  <span className="reads-quiet">{NEVER_READ}</span>
                )}
              </td>
            </tr>
          ))}
        </Table>
      )}
      {next && (
        <div className="state-actions">
          <button type="button" className="btn btn-quiet" onClick={loadMore} disabled={more.loading}>
            {more.loading ? 'Loading…' : 'More'}
          </button>
        </div>
      )}
      {more.error && <Failure error={more.error} onRetry={loadMore} />}
    </View>
  )
}

export default function ReadsScreen({ route, me }) {
  const slug = slugOf(route.split('/')[2])
  // A base the session is not given is never asked: the line says so, with the way back (docs/roles.md).
  if (slug && levelOn(me, slug) === null)
    return (
      <View title={`Reads · ${slug}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {notGiven(slug)} <Link to="/reads">The list of bases</Link>.
        </p>
      </View>
    )
  return slug ? <BundleReads key={slug} slug={slug} me={me} /> : <ReadsHead me={me} />
}
