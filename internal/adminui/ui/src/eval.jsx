// The Eval screen: the quality of the search in a base, as the last run over its reviewed set left it. Routes:
// /eval (the bases) and /eval/<slug>. The address is the screen's filter, as the Reads': ?result=regressed |
// not_solved | target_missing | unrun | solved (absent: every case, in their order) — so a link to a view
// survives a reload.
//
// One read of the admin API (GET …/eval) brings the base's figures and a page of its cases — identifiers and
// figures alone, never a question's text. The route is the administrator's alone, so the screen is: a member is
// told so and nothing is asked. A figure is the mark the last `capsa eval run --cases <base>` left on each case
// of the base; no run before the last is kept. The page computes nothing, starts no run and sends no write. A
// page is a hundred and more by the cursor, which stays in the page's memory. Every string of the API is a text
// node.
import { useEffect, useState } from 'react'
import { api } from './api.js'
import { isAdmin, levelOn, NO_BASE, notGiven } from './access.js'
import {
  EMPTY_FILTER,
  HELP,
  NO_CASES,
  NO_HISTORY,
  NO_RUN,
  RESULT_WORDS,
  RESULTS,
  browseURL,
  countOf,
  evalURL,
  figuresOf,
  filterOf,
  ledeOf,
  mergePage,
  nextOf,
  rowsOf,
  screenURL,
  searchURL,
  wordOf,
} from './eval-data.js'
import { withInspect } from './inspect.js'
import { useInspect } from './inspect.jsx'
import { pathSegments } from './path-segments.jsx'
import { slugOf } from './review-data.js'
import { BASE, Link } from './router.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Failure, Loading, View, When } from './ui.jsx'
import './eval.css'

const enc = encodeURIComponent
const count = (n) => n.toLocaleString('en-US')

// useBundles reads the installation's bases — the list of /eval, inspected while the switch is on.
function useBundles(inspect) {
  const [st, setSt] = useState({ data: null, error: null, tick: 0 })
  useEffect(() => {
    let live = true
    setSt((s) => ({ ...s, data: null, error: null }))
    api.get(withInspect('/api/admin/bundles', inspect)).then(
      (d) => live && setSt((s) => ({ ...s, data: d })),
      (e) => live && setSt((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [st.tick, inspect])
  return { data: st.data, error: st.error, reload: () => setSt((s) => ({ ...s, tick: s.tick + 1 })) }
}

// EvalHead is /eval: the bases, each a way into its eval.
function EvalHead({ me }) {
  const inspect = useInspect()
  const bundles = useBundles(inspect)
  const admin = isAdmin(me)
  return (
    <View title="Eval">
      <p className="lede">The quality of the search in a base, as the last run over its reviewed set left it — every regression case by its result. Choose a base to open its eval.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="help">{HELP}</p>
      {bundles.error && <Failure error={bundles.error} onRetry={bundles.reload} />}
      {Array.isArray(bundles.data) && bundles.data.length === 0 && (
        <p className="state">{admin ? <>No bundle yet. A first concept, stored, makes the first.</> : NO_BASE}</p>
      )}
      {Array.isArray(bundles.data) && bundles.data.length > 0 && (
        <ul className="eval-bases">
          {bundles.data.map((b) => (
            <li key={b.slug}>
              <Link to={`/eval/${enc(b.slug)}`} className="mono">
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

// Cell is a column's text with its second line under it — an id under a path, a stamp under a login — never a
// style attribute.
function Cell({ main, under }) {
  return (
    <span className="eval-cell">
      {main}
      {under && <span className="eval-sub">{under}</span>}
    </span>
  )
}

// Table is the rows of the cases under their columns.
function Table({ head, children }) {
  return (
    <div className="table-wrap">
      <table className="eval-table">
        <thead>
          <tr>
            {head.map((h) => (
              <th key={h} scope="col">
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

// None is a column the row leaves empty.
const None = () => <span className="eval-sub">—</span>

// BundleEval is /eval/<slug>: the base's figures, the filter's rows and the page after them.
function BundleEval({ slug, me }) {
  const inspect = useInspect()
  // The filter is the URL's: read at the mount and at Back, written by Open.
  const [filter, setFilterState] = useState(() => filterOf(window.location.search))
  useEffect(() => {
    const onPop = () => setFilterState(filterOf(window.location.search))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  const url = evalURL(slug, filter, { inspect })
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
        setRows(rowsOf(d))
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
      const page = await api.get(evalURL(slug, filter, { cursor: next, inspect }))
      setRows((shown) => mergePage(shown, rowsOf(page)))
      setNext(nextOf(page))
      setMore({ loading: false, error: null })
    } catch (e) {
      setMore({ loading: false, error: e })
    }
  }

  const title = `Eval · ${slug}`
  if (!admin)
    return (
      <View title={title}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          The eval of a base is an administrator’s read. <Link to={`/browse/${enc(slug)}`}>The catalogue of {slug}</Link> lists its documents.
        </p>
      </View>
    )
  const loaded = st.url === url ? st : { data: null, error: null }
  if (!loaded.data && !loaded.error)
    return (
      <View title={title}>
        <Loading what="the eval of the base" />
      </View>
    )
  if (loaded.error)
    return (
      <View title={title}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        {loaded.error.status === 404 ? (
          <p className="state" role="status">
            {slug} is no base of this installation, or is no more. <Link to="/eval">The list of bases</Link>.
          </p>
        ) : (
          <Failure error={loaded.error} onRetry={reload} />
        )}
      </View>
    )

  const figures = figuresOf(loaded.data)
  const whole = !filter.result
  return (
    <View title={title}>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="lede">{ledeOf(filter)}</p>
      {whole && figures.cases === 0 ? (
        <p className="state" role="status">
          {NO_CASES}. <Link to={searchURL(slug)}>The Search page of {slug}</Link> keeps a logged miss as a case.
        </p>
      ) : (
        <>
          <nav className="eval-figures" aria-label="The cases by the result of the last run">
            {RESULTS.map((result) => (
              <Open key={result} to={screenURL(slug, { result })} onOpen={open} current={filter.result === result}>
                <span className="num eval-figure-value">{count(countOf(figures, result))}</span>
                <span className="eval-figure-term">{RESULT_WORDS[result]}</span>
              </Open>
            ))}
          </nav>
          <p className="eval-run">
            {figures.lastRunAt ? (
              <>
                The last run wrote <When at={figures.lastRunAt} />.{' '}
              </>
            ) : (
              <>{NO_RUN}. </>
            )}
            <Link to={searchURL(slug)}>A case’s question is drawn on the Search page</Link>.
          </p>
          <p className="help">
            {HELP} {NO_HISTORY}
          </p>
          {rows.length === 0 && (
            <p className="state" role="status">
              {whole ? NO_RUN : EMPTY_FILTER}
            </p>
          )}
          {rows.length > 0 && (
            <Table head={['Document', 'Section', 'Tool', 'Mode', 'Kept', 'Last run']}>
              {rows.map((row) => (
                <tr key={row.key} className="eval-row">
                  <td>
                    <Cell
                      main={
                        <Link to={browseURL(slug, row.path)} className="mono eval-name">
                          {pathSegments(row.path, 'eval-seg')}
                        </Link>
                      }
                      under={<span className="mono">#{row.id}</span>}
                    />
                  </td>
                  <td>{row.section || <None />}</td>
                  <td>{row.tool || <None />}</td>
                  <td>{row.mode || <None />}</td>
                  <td>
                    <Cell main={row.keptBy || '—'} under={row.keptAt ? <When at={row.keptAt} /> : null} />
                  </td>
                  <td>
                    <Cell
                      main={<span className={row.regressed ? 'eval-regressed' : undefined}>{wordOf(row)}</span>}
                      under={row.resultAt ? <When at={row.resultAt} /> : null}
                    />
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
        </>
      )}
    </View>
  )
}

export default function EvalScreen({ route, me }) {
  const slug = slugOf(route.split('/')[2])
  // A base the session is not given is never asked: the line says so, with the way back (docs/roles.md).
  if (slug && levelOn(me, slug) === null)
    return (
      <View title={`Eval · ${slug}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {notGiven(slug)} <Link to="/eval">The list of bases</Link>.
        </p>
      </View>
    )
  return slug ? <BundleEval key={slug} slug={slug} me={me} /> : <EvalHead me={me} />
}
