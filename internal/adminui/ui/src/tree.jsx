// The tree: a base's folders with the count of the documents under each and
// their bytes — where the weight of a base stands, before any search. Routes:
// /tree (the bases) and /tree/<slug>. The address is the screen's filter, as
// Browse's: ?prefix=<folder> and ?depth=<1 to 8> — a row opens its level, and
// a link to a level survives a reload.
//
// One read of the admin API (GET …/tree) brings identifiers and figures —
// never a text. The route is the administrator's alone, so the screen is: a
// member is told so and nothing is asked. A document is what the catalogue
// shows — live, of a current status, never a Task — and its bytes are its
// content's as the database holds them; an asset's are its file's own. A row
// is a folder: its name, the documents under it, their size in words and a
// bar of its share among the rows of its level — the width through a custom
// property the style object sets, never a style attribute. Every string of
// the API is a text node.
import { useEffect, useState } from 'react'
import { api } from './api.js'
import { isAdmin, levelOn, NO_BASE, notGiven } from './access.js'
import { useInspect } from './inspect.jsx'
import { pathSegments } from './path-segments.jsx'
import { slugOf } from './review-data.js'
import { BASE, Link } from './router.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { DEPTH, MAX_DEPTH, filterOf, folderOf, nameOf, nextOf, rowsOf, screenURL, sizeOf, treeURL } from './tree-data.js'
import { Failure, Loading, View } from './ui.jsx'
import './tree.css'

const enc = encodeURIComponent
const DEPTHS = Array.from({ length: MAX_DEPTH }, (_, i) => i + 1)
const count = (n) => n.toLocaleString('en-US')

// useBundles reads the installation's bases — the list of /tree.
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

// TreeHead is /tree: the bases, each a way into its tree.
function TreeHead({ me }) {
  const bundles = useBundles()
  const admin = isAdmin(me)
  return (
    <View title="Tree">
      <p className="lede">Each base by its folders — the documents under each and their weight — before any search. Choose a base to open its tree one level at a time.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="help">A folder&apos;s size is its documents&apos;: a text as the database holds it, an asset as its file. A row opens the level under it.</p>
      {bundles.error && <Failure error={bundles.error} onRetry={bundles.reload} />}
      {Array.isArray(bundles.data) && bundles.data.length === 0 && (
        <p className="state">{admin ? <>No bundle yet. A first concept, stored, makes the first.</> : NO_BASE}</p>
      )}
      {Array.isArray(bundles.data) && bundles.data.length > 0 && (
        <ul className="tree-bases">
          {bundles.data.map((b) => (
            <li key={b.slug}>
              <Link to={`/tree/${enc(b.slug)}`} className="mono">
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

// Open is a link that opens a level of the tree: the address is its filter
// and a history row stands behind it, so Back returns to the level above. A
// modified click is the browser's, as every link of the console.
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

// BundleTree is /tree/<slug>: the depth asked, the way up, and the rows.
function BundleTree({ slug, me }) {
  const inspect = useInspect()
  // The filter is the URL's: read at the mount and at Back, written by Open.
  const [filter, setFilterState] = useState(() => filterOf(window.location.search))
  useEffect(() => {
    const onPop = () => setFilterState(filterOf(window.location.search))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  const { prefix, depth, after: cursor } = filter
  const url = treeURL(slug, { prefix, depth, after: cursor, inspect })
  const admin = isAdmin(me)
  const [st, setSt] = useState({ url: '', data: null, error: null, tick: 0 })
  useEffect(() => {
    // The read is the administrator's alone: a member is told so below, and nothing is asked.
    if (!admin) return
    let live = true
    api.get(url).then(
      (d) => live && setSt((s) => ({ ...s, url, data: d, error: null })),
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

  const title = `Tree · ${slug}`
  if (!admin)
    return (
      <View title={title}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          The tree of a base is an administrator&apos;s read. <Link to={`/browse/${enc(slug)}`}>The catalogue of {slug}</Link> lists its folders.
        </p>
      </View>
    )
  const loaded = st.url === url ? st : { data: null, error: null }
  if (!loaded.data && !loaded.error)
    return (
      <View title={title}>
        <Loading what="the tree of the base" />
      </View>
    )
  if (loaded.error)
    return (
      <View title={title}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        {loaded.error.status === 404 ? (
          <p className="state" role="status">
            {slug} is no base of this installation, or is no more. <Link to="/tree">The list of bases</Link>.
          </p>
        ) : (
          <Failure error={loaded.error} onRetry={reload} />
        )}
      </View>
    )

  const data = loaded.data
  const rows = rowsOf(data)
  const after = nextOf(data)
  const parent = prefix.split('/').slice(0, -1).join('/')
  return (
    <View title={title}>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="lede">
        {prefix ? (
          <>
            The level under <span className="mono">{pathSegments(prefix, 'tree-seg')}</span>, {depth === 1 ? 'one level deep' : `${depth} levels deep`}.
          </>
        ) : (
          <>The folders of the base, {depth === 1 ? 'one level deep' : `${depth} levels deep`}.</>
        )}
        {prefix && (
          <>
            {' '}
            <Open to={screenURL(slug, { prefix: parent, depth })} onOpen={open}>
              Up one level
            </Open>
          </>
        )}
      </p>
      <nav className="tree-depth" aria-label="How deep the tree is shown">
        Depth
        {DEPTHS.map((n) => (
          <Open key={n} to={screenURL(slug, { prefix, depth: n })} onOpen={open} current={n === depth}>
            {n}
          </Open>
        ))}
      </nav>
      {rows.length === 0 && (
        <p className="state" role="status">
          No document under {prefix ? 'this folder' : 'this base'} yet.
        </p>
      )}
      {rows.length > 0 && (
        <div className="table-wrap">
          <table className="tree-table">
            <thead>
              <tr>
                <th scope="col">Folder</th>
                <th scope="col" className="num">
                  Documents
                </th>
                <th scope="col" className="num">
                  Size
                </th>
                <th scope="col">Among its level</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.prefix} className="tree-row">
                  <td>
                    <span className="tree-indent" style={{ '--depth': row.depth }}>
                      <Open to={screenURL(slug, { prefix: row.prefix, depth })} onOpen={open} className="tree-name" current={folderOf(row.prefix) === folderOf(prefix)}>
                        {nameOf(row.prefix, slug)}
                      </Open>
                      <span className="mono tree-path">{pathSegments(row.prefix, 'tree-seg')}</span>
                    </span>
                  </td>
                  <td className="num">{count(row.documents)}</td>
                  <td className="num">{sizeOf(row.bytes)}</td>
                  <td>
                    <span className="tree-bar" aria-hidden="true" style={{ '--share': `${(row.share * 100).toFixed(2)}%` }} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {after && (
        <p className="state tree-more" role="status">
          {cursor ? 'The next' : 'The first'} {count(rows.length)} folders of this level.{' '}
          <Open to={screenURL(slug, { prefix, depth, after })} onOpen={open}>
            More
          </Open>
        </p>
      )}
    </View>
  )
}

export default function TreeScreen({ route, me }) {
  const slug = slugOf(route.split('/')[2])
  // A base the session is not given is never asked: the line says so, with the way back (docs/roles.md).
  if (slug && levelOn(me, slug) === null)
    return (
      <View title={`Tree · ${slug}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {notGiven(slug)} <Link to="/tree">The list of bases</Link>.
        </p>
      </View>
    )
  return slug ? <BundleTree key={slug} slug={slug} me={me} /> : <TreeHead me={me} />
}
