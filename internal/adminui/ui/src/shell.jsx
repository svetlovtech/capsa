import { useEffect, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Brand } from './identity.jsx'
import { Link } from './router.jsx'
import { Dialog, Failure, View } from './ui.jsx'
import Overview from './overview.jsx'
import Search from './search.jsx'
import Browse from './browse.jsx'
import Board from './board.jsx'
import Queue from './queue.jsx'
import State from './state.jsx'
import Logs from './logs.jsx'
import Tokens from './tokens.jsx'

const GROUPS = [
  ['Workspace', [
    { path: '/', label: 'Overview', icon: 'overview', Screen: Overview },
    { path: '/browse', label: 'Browse', icon: 'folder', Screen: Browse, restricted: true },
    { path: '/search', label: 'Search', icon: 'search', Screen: Search, restricted: true },
  ]],
  ['Operations', [
    { path: '/board', label: 'Task board', icon: 'board', Screen: Board },
    { path: '/queue', label: 'Episode queue', icon: 'queue', Screen: Queue },
  ]],
  ['Administration', [
    { path: '/state', label: 'Instance state', icon: 'pulse', Screen: State },
    { path: '/logs', label: 'Logs', icon: 'logs', Screen: Logs },
    { path: '/tokens', label: 'Access tokens', icon: 'key', Screen: Tokens },
  ]],
]
const pages = GROUPS.flatMap(([, items]) => items)

export function Shell({ session, onSignOut, route }) {
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const [menu, setMenu] = useState(false)
  const home = session.restricted ? '/browse' : '/'
  const current = route === '/' ? home : route
  const page = pages.find(({ path }) => current === path || current.startsWith(path + '/'))
  const Screen = page && (!session.restricted || page.restricted) ? page.Screen : null
  const groups = GROUPS.map(([name, items]) => [name, items.filter((p) => !session.restricted || p.restricted)])
  useEffect(() => setMenu(false), [route])
  async function signOut() {
    setBusy(true)
    try {
      if (!session.bearer) await api.post('/api/admin/logout')
      onSignOut()
    } catch (err) {
      setError(err)
      setAsking(false)
      setBusy(false)
    }
  }
  return (
    <div className="shell">
      <aside className="rail">
        <div className="rail-brand">
          <Link to={home} aria-label="capsa console home"><Brand /></Link>
          <button className="btn menu-toggle" type="button" aria-expanded={menu} aria-controls="sections" onClick={() => setMenu(!menu)}>
            {icon(menu ? 'close' : 'menu')} Menu
          </button>
        </div>
        <div id="sections" className={'rail-body' + (menu ? ' is-open' : '')}>
          <nav aria-label="Sections">
            {groups.map(([group, items]) => items.length > 0 && (
              <div className="nav-group" key={group}>
                <p>{group}</p>
                <ul className="nav">
                  {items.map((entry) => <li key={entry.path}><Link to={entry.path} onNavigate={() => setMenu(false)} aria-current={entry === page ? 'page' : undefined}>
                    {icon(entry.icon)}{entry.label}
                  </Link></li>)}
                </ul>
              </div>
            ))}
          </nav>
          <div className="rail-foot">
            <a className="classic" href="/admin/legacy/">{icon('external')}Classic console</a>
            <div className="account">
              <span className="avatar" aria-hidden="true">{session.login.slice(0, 1).toUpperCase()}</span>
              <span className="account-name"><strong>{session.login}</strong><small>{session.restricted ? 'Bundle access' : 'Administrator'}</small></span>
              <button className="btn icon-button" type="button" aria-label="Sign out" title="Sign out" onClick={() => { setError(null); setAsking(true) }}>{icon('out')}</button>
            </div>
          </div>
        </div>
      </aside>
      <div className="workspace">
        <header className="topbar">
          <span className="location">{icon('console')} Console <span aria-hidden="true">/</span> <strong>{page?.label || 'Unknown page'}</strong></span>
          <span className="instance">{icon('server')} {window.location.host}</span>
        </header>
        <main id="main" className="main" tabIndex={-1}>
          {error && <Failure error={error} />}
          {Screen ? <Screen route={current} restricted={session.restricted} /> :
            <View title={page ? 'Access limited' : 'Page not found'}>
              <p className="lede">{page ? 'Your token has access to selected bundles.' : 'There is no console screen at this address.'}</p>
              <Link to={home} className="btn btn-primary">Return to workspace</Link>
            </View>}
        </main>
      </div>
      {asking && <Dialog title="Sign out of capsa?" onClose={() => { if (!busy) setAsking(false) }}
        actions={<><button type="button" className="btn" disabled={busy} onClick={() => setAsking(false)} autoFocus>Stay signed in</button>
          <button type="button" className="btn btn-primary" disabled={busy} onClick={signOut}>Sign out</button></>}>
        <p>You’ll need to sign in again to open this workspace.</p>
      </Dialog>}
    </div>
  )
}
