import { useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Dialog, Failure, View } from './ui.jsx'
import Home from './home.jsx'
import SearchScreen from './search.jsx'
import BrowseScreen from './browse.jsx'
import StateScreen from './state.jsx'
import BoardScreen from './board.jsx'
import QueueScreen from './queue.jsx'
import MapScreen from './map.jsx'
import PulseScreen from './pulse.jsx'
import LogsScreen from './logs.jsx'
import TokensScreen from './tokens.jsx'
import { ACTIVITY_SCREENS, MEMORY_SCREENS, SYSTEM_SCREENS } from './switcher.jsx'

// The navigation is by the users' tasks, not by the API: seven sections in the
// rail — the tasks of DESIGN.md's table, Today first — where nine listings
// stood. A section of two screens (Memory, Activity, System) keeps both routes
// as they were: the first is the section's own, the second stands beside it in
// `screens`, the rail marks the section on either, and the screen's switcher
// names the two (switcher.jsx). No path moved and no bookmark broke. The page
// as it was before — one page at /admin/legacy/ behind a pasted token — is gone.
export const SECTIONS = [
  { path: '/', label: 'Today', task: 'What happened since I was here.' },
  { path: '/search', label: 'Search', task: 'Is the search any good for Y; what the agent gets.' },
  {
    path: '/browse',
    label: 'Memory',
    screens: MEMORY_SCREENS,
    task: 'What is in it — find a concept, read it, fix it; a bundle at a glance.',
  },
  { path: '/board', label: 'Tasks', task: 'Who holds which task, until when; what is blocked by what.' },
  { path: '/queue', label: 'Notes', task: 'What did my agent remember; what waits, and triage it.' },
  {
    path: '/logs',
    label: 'Activity',
    screens: ACTIVITY_SCREENS,
    task: 'Who changed what, when; what the agents asked; is the memory alive.',
  },
  { path: '/state', label: 'System', screens: SYSTEM_SCREENS, task: 'Is it healthy; a token; a bundle.' },
]

// screensOf is a section's screens: its own route alone, or the two of its switcher.
const screensOf = (section) => section.screens || [{ path: section.path }]

// SCREENS maps every screen's path to its component: a section's second screen has one of its own.
const SCREENS = { '/search': SearchScreen, '/browse': BrowseScreen, '/map': MapScreen, '/board': BoardScreen, '/queue': QueueScreen, '/logs': LogsScreen, '/pulse': PulseScreen, '/state': StateScreen, '/tokens': TokensScreen }

// isScreen says whether a route is a screen's own or runs under it (/browse/<slug>/<path…>, /map/<slug>).
const isScreen = (route, path) => route === path || route.startsWith(path + '/')

// sectionOf is the section a route belongs to: the section's own screen, its
// second one (/map is Memory's), or a route under either. The nav marks the same.
export function sectionOf(route) {
  return SECTIONS.find((section) => screensOf(section).some((screen) => isScreen(route, screen.path)))
}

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

export function Shell({ login, onSignOut, route }) {
  const [asking, setAsking] = useState(false)
  const [error, setError] = useState(null)
  const section = sectionOf(route)
  // The screen is the route's own: /map is Memory's second screen.
  const screen = section && screensOf(section).find((s) => isScreen(route, s.path))
  const Screen = screen && SCREENS[screen.path]

  async function signOut() {
    setAsking(false)
    try {
      await api.post('/api/admin/logout')
      onSignOut()
    } catch (err) {
      setError(err)
    }
  }

  function cancel() {
    setAsking(false)
    setError(null)
  }

  let content
  if (route === '/') content = <Home sections={SECTIONS} />
  else if (Screen) content = <Screen route={route} />
  else content = <NotFound key="not-found" route={route} />

  return (
    <div className="shell">
      <aside className="rail">
        <p className="wordmark">
          {icon('caps')}
          capsa<span className="wordmark-sub">admin</span>
        </p>
        <nav aria-label="Sections">
          <ul className="nav">
            {SECTIONS.map((s) => (
              <li key={s.path}>
                <Link to={s.path} aria-current={s.path === (sectionOf(route) || {}).path ? 'page' : undefined}>
                  {s.label}
                </Link>
              </li>
            ))}
          </ul>
        </nav>
        <div className="rail-foot">
          <p className="who">
            Signed in as <span className="who-login">{login}</span>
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
      <main id="main" className="main" tabIndex={-1}>
        {error && <Failure error={error} />}
        {content}
      </main>
      {asking && (
        <Dialog
          title="End the session?"
          onClose={cancel}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={cancel} autoFocus>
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
