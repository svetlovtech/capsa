import { useContext, useEffect, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { isAdmin, isScreen, landsOn, roleInWords, screensOf, sectionsFor } from './access.js'
import { icon } from './icons.jsx'
import { Link, NavContext, replaceRoute } from './router.jsx'
import { Dialog, Failure, View } from './ui.jsx'
import Home from './home.jsx'
import SearchScreen from './search.jsx'
import BrowseScreen from './browse.jsx'
import StateScreen from './state.jsx'
import BoardScreen from './board.jsx'
import MapScreen from './map.jsx'
import HygieneScreen from './hygiene.jsx'
import ReviewScreen from './review.jsx'
import PulseScreen from './pulse.jsx'
import ReplayScreen from './replay.jsx'
import LogsScreen from './logs.jsx'
import JournalScreen from './journal.jsx'
import TokensScreen from './tokens.jsx'
import UsersScreen from './users.jsx'
import BasesScreen from './base.jsx'
import ApiScreen from './api.jsx'
import { ACTIVITY_SCREENS, MEMORY_SCREENS, SYSTEM_SCREENS } from './switcher.jsx'
import { Palette } from './palette.jsx'
import { BarNews, FootRelease, useRelease } from './release.jsx'

// The navigation is by the users' tasks, not by the API: seven sections in the
// rail — the tasks of DESIGN.md's table, Today first — where nine listings
// stood. A section of four screens (Activity and Memory) or three (System)
// keeps every route as it was: the first is the
// section's own, the others stand beside it in `screens`, the rail marks the
// section on any of them, and the screen's switcher names them (switcher.jsx).
// No path moved and no bookmark broke. The page
// as it was before — one page at /admin/legacy/ behind a pasted token — is gone.
//
// The rail draws the sections in three groups, each with an icon (icons.jsx),
// under a top bar that names where the person is: the section, then its
// screen where the switcher has more than one, and the instance's address at
// the right.
//
// Under 760px the rail is one control (styles.css): «Menu · <the current
// section>» in the bar's one row, opening these as a list under it; over
// it the control is not drawn and the rail shows the list. Escape closes the
// list and returns the focus to the control; a choice closes it, and the focus
// goes to the screen's heading. The control's aria-expanded says the state.
//
// The rail is drawn by the session's role (access.js): an administrator sees
// every section, a user the sections in which they work and never the
// Administration. The shell is given /me's answer as `me`.
const SECTIONS = [
  { path: '/', label: 'Today', glyph: 'today', task: 'What happened since I was here.' },
  { path: '/search', label: 'Search', glyph: 'search', task: 'Is the search any good for Y; what the agent gets.' },
  {
    path: '/browse',
    label: 'Memory',
    glyph: 'stack',
    screens: MEMORY_SCREENS,
    task: 'What is in it — find a concept, read it, fix it; a bundle at a glance.',
  },
  { path: '/board', label: 'Tasks', glyph: 'tasks', task: 'Who holds which task, until when; what is blocked by what.' },
  {
    path: '/logs',
    label: 'Activity',
    glyph: 'activity',
    screens: ACTIVITY_SCREENS,
    task: 'Who changed what, when; what the agents asked; is the memory alive.',
  },
  { path: '/state', label: 'System', glyph: 'system', screens: SYSTEM_SCREENS, task: 'Is it healthy; a token; a bundle.' },
  // API is the reference of the HTTP API — the document as the server answers it (api.jsx).
  { path: '/api', label: 'API', glyph: 'api', task: 'What a route of the HTTP API takes and answers; send a call.' },
]

// GROUPS is the rail's three groups, in the order of the navigation.
const GROUPS = [
  { label: 'Workspace', paths: ['/', '/search', '/browse'] },
  { label: 'Operations', paths: ['/board', '/logs'] },
  { label: 'Administration', paths: ['/state', '/api'] },
]

// sectionOf is the section a route belongs to, among the session's sections:
// the section's own screen, a screen beside it (/map and /hygiene are
// Memory's), or a route under any. The nav marks the same.
function sectionOf(route, sections) {
  return sections.find((section) => screensOf(section).some((screen) => isScreen(route, screen.path)))
}

// railGroups is the rail's groups with the session's sections in each, in the
// order of the navigation; a group left with none is not drawn — a user's rail
// has no Administration (access.js).
function railGroups(sections) {
  return GROUPS.map((group) => ({ label: group.label, items: sections.filter((s) => group.paths.includes(s.path)) })).filter(
    (group) => group.items.length > 0,
  )
}

// SCREENS maps every screen's path to its component: a section's second and third screens have one of their own.
const SCREENS = { '/search': SearchScreen, '/base': BasesScreen, '/browse': BrowseScreen, '/map': MapScreen, '/hygiene': HygieneScreen, '/review': ReviewScreen, '/board': BoardScreen, '/logs': LogsScreen, '/pulse': PulseScreen, '/replay': ReplayScreen, '/journal': JournalScreen, '/state': StateScreen, '/tokens': TokensScreen, '/users': UsersScreen, '/api': ApiScreen }

function NotFound({ route }) {
  return (
    <View title="Not found">
      <p className="lede">
        No screen lives at <code>{route}</code>.
      </p>
      <Link to="/" className="btn btn-primary">
        Back to the start
      </Link>
    </View>
  )
}

// Shell is the console around a screen, for the session `me` — /me's answer:
// the login, the role and the bases. The rail is drawn by the role (access.js):
// an administrator sees every section, a user the sections in which they work.
// A route a session is not shown is taken to their first screen, and the
// address gives way to it — Back does not return to what was refused.
export function Shell({ me, onSignOut, route }) {
  const navigate = useContext(NavContext)
  const [asking, setAsking] = useState(false)
  const [error, setError] = useState(null)
  // menuOpen: the narrow screen's list of sections, opened by its one control.
  const [menuOpen, setMenuOpen] = useState(false)
  const menuControl = useRef(null)
  // palette: the palette's dialog, opened by its shortcuts or by «Find…»
  // (palette.jsx). backToMenu: the narrow menu's control, which takes the
  // focus back when the palette it opened closes — the item that opened it
  // is not drawn then.
  const [palette, setPalette] = useState(false)
  const backToMenu = useRef(null)
  // The session's sections, and the route the console draws for them: their
  // own, or — for a route of a section they are not shown — their first screen.
  const sections = useMemo(() => sectionsFor(me, SECTIONS, GROUPS), [me])
  const shown = landsOn(route, me, SECTIONS, GROUPS)
  useEffect(() => {
    if (shown === route) return
    replaceRoute(shown)
    // navigate is the router's, made again at every render of the application.
    navigate(shown)
  }, [route, shown])
  const section = sectionOf(shown, sections)
  // The release check is the installation's: read for an administrator alone
  // (release.jsx); State asks a check through it, and the foot says what that
  // check read.
  const release = useRelease(isAdmin(me))
  // The screen is the route's own: /map, /hygiene and /review are Memory's, beside its first.
  const screen = section && screensOf(section).find((s) => isScreen(shown, s.path))
  // The top bar names the screen only where the section has more than one.
  const crumb = screen && screensOf(section).length > 1 ? screen.label : null
  const Screen = screen && SCREENS[screen.path]

  // A route change closes the list and the palette: a choice made, the back
  // button, a link of the screen — the bar is one row again.
  useEffect(() => {
    setMenuOpen(false)
    setPalette(false)
  }, [route])

  // The palette's shortcuts: Ctrl+K (⌘K on a Mac) opens it anywhere and
  // closes it again; / opens it when the focus is not in a text control. A
  // dialog of another question stays alone.
  useEffect(() => {
    function key(event) {
      const showing = document.querySelector('dialog[open]')
      if ((event.ctrlKey || event.metaKey) && !event.altKey && event.key.toLowerCase() === 'k') {
        if (showing && !showing.classList.contains('palette')) return
        event.preventDefault()
        setPalette((open) => !open)
        return
      }
      if (event.key !== '/' || event.ctrlKey || event.metaKey || event.altKey || showing) return
      if (event.target instanceof Element && event.target.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"])')) return
      event.preventDefault()
      setPalette(true)
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  }, [])

  useEffect(() => {
    if (palette || !backToMenu.current) return
    backToMenu.current.focus()
    backToMenu.current = null
  }, [palette])

  // escape closes the list from a link in it, and the focus returns to the
  // control — the browser's own for a menu.
  function escape(event) {
    if (event.key !== 'Escape') return
    event.preventDefault()
    setMenuOpen(false)
    menuControl.current.focus()
  }

  // chose: a click on a link of the list closes it. The focus was on that
  // link, which is not drawn now; a route's change moves it to the view's
  // heading (View in ui.jsx) and the screen already open gets it there.
  function chose(event) {
    if (!event.target.closest('a')) return
    setMenuOpen(false)
    requestAnimationFrame(() => {
      if (document.activeElement === document.body) document.getElementById('view-title')?.focus()
    })
  }

  // «Find…» in the narrow menu's list: the list closes and the palette opens.
  function findFromMenu() {
    setMenuOpen(false)
    backToMenu.current = menuControl.current
    setPalette(true)
  }

  // The question closes on the answer of a sign-out that failed, said in the
  // view; while the request is in flight the dialog stays, locked.
  const [leaving, setLeaving] = useState(false)
  async function signOut() {
    if (leaving) return
    setLeaving(true)
    try {
      await api.post('/api/admin/logout')
      onSignOut()
    } catch (err) {
      setError(err)
      setAsking(false)
    }
    setLeaving(false)
  }

  function cancel() {
    setAsking(false)
    setError(null)
  }

  let content
  if (shown === '/') content = <Home sections={sections} me={me} />
  else if (Screen) content = <Screen route={shown} release={release} me={me} />
  else content = <NotFound key="not-found" route={shown} />

  const current = (sectionOf(shown, sections) || {}).path
  return (
    <div className="shell">
      <aside className={menuOpen ? 'rail menu-open' : 'rail'}>
        <div className="rail-brand">
          <p className="brand">
            <span className="brand-mark">{icon('caps')}</span>
            capsa<span className="wordmark-sub">admin</span>
          </p>
          <button
            type="button"
            className="btn btn-quiet rail-menu"
            aria-expanded={menuOpen}
            aria-controls="sections"
            ref={menuControl}
            onClick={() => setMenuOpen((open) => !open)}
          >
            {section ? `Menu · ${section.label}` : 'Menu'}
          </button>
        </div>
        <nav id="sections" className="rail-nav" aria-label="Sections" onKeyDown={escape} onClick={chose}>
          {railGroups(sections).map((group) => (
            <div className="nav-group" key={group.label}>
              <p>{group.label}</p>
              <ul className="nav">
                {group.items.map((s) => (
                  <li key={s.path}>
                    <Link to={s.path} aria-current={s.path === current ? 'page' : undefined}>
                      {icon(s.glyph)}
                      {s.label}
                    </Link>
                  </li>
                ))}
              </ul>
            </div>
          ))}
          <ul className="nav">
            <li className="rail-find-menu">
              <button type="button" className="btn btn-quiet" onClick={findFromMenu}>
                Find…
              </button>
            </li>
          </ul>
          <button type="button" className="btn btn-quiet rail-find" onClick={() => setPalette(true)}>
            Find…<kbd className="kbd">Ctrl K</kbd>
          </button>
        </nav>
        <div className="rail-foot">
          <p className="who">
            Signed in as <span className="who-login">{me.login}</span> · {roleInWords(me)}
            <FootRelease release={release} />
          </p>
          <button
            type="button"
            className="btn btn-quiet"
            onClick={() => {
              setError(null)
              setAsking(true)
            }}
          >
            {icon('out')}Sign out
          </button>
        </div>
      </aside>
      <div className="workspace">
        <header className="topbar">
          <p className="location">
            {crumb ? (
              <>
                {section.label} <span aria-hidden="true">/</span> <strong>{crumb}</strong>
              </>
            ) : (
              <strong>{section ? section.label : 'capsa'}</strong>
            )}
          </p>
          <BarNews release={release} />
          <p className="instance">{window.location.host}</p>
        </header>
        <main id="main" className="main" tabIndex={-1}>
          {error && <Failure error={error} />}
          {content}
        </main>
      </div>
      {palette && <Palette sections={sections} onClose={() => setPalette(false)} />}
      {asking && (
        <Dialog
          title="End the session?"
          onClose={cancel}
          locked={leaving}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={cancel} autoFocus disabled={leaving}>
                Stay signed in
              </button>
              <button type="button" className="btn btn-danger" onClick={signOut}>
                End the session
              </button>
            </>
          }
        >
          <p>The cookie of this browser is cleared. The agents' tokens are not touched.</p>
        </Dialog>
      )}
    </div>
  )
}
