import { useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Dialog, Failure, Panes, View } from './ui.jsx'
import SearchScreen from './search.jsx'
import BrowseScreen from './browse.jsx'
import StateScreen from './state.jsx'
import BoardScreen from './board.jsx'
import QueueScreen from './queue.jsx'
import MapScreen from './map.jsx'
import PulseScreen from './pulse.jsx'

// The navigation is by the three users' tasks, not by the API: a section
// each, with a route of its own. A section whose screen is not
// built yet says so and links the old page, which keeps it until then
// (it stays at /admin/legacy/).
export const SECTIONS = [
  { path: '/search', label: 'Search', task: 'Run the query an agent sent and read each hit: its score, its source, its latency.' },
  { path: '/browse', label: 'Browse', task: 'Is it healthy, what is in it: the bundles, a concept, its chunks and versions, the editor.' },
  { path: '/board', label: 'Board', task: 'Who holds which task, until when, and what is blocked by what.' },
  { path: '/queue', label: 'Queue', task: 'What waits to be consolidated, and with which candidates.' },
  { path: '/map', label: 'Map', task: 'What is in a bundle at a glance: its concepts as stars, its links as lines, its islands.' },
  { path: '/pulse', label: 'Pulse', task: 'Is the memory alive: who writes, when, how much, and what the queries fail to find.' },
  { path: '/state', label: 'State', task: 'The figures of the instance and the state of its indexing.' },
  { path: '/logs', label: 'Logs', task: 'The change feed, the audit rows and what the agents asked.' },
  { path: '/tokens', label: 'Tokens', task: 'Mint a token for an agent, revoke one; make or delete a bundle.' },
]

// SCREENS maps a section's path to its screen; a section without an entry is
// pending. The screens arrive one step at a time.
const SCREENS = { '/search': SearchScreen, '/browse': BrowseScreen, '/board': BoardScreen, '/queue': QueueScreen, '/map': MapScreen, '/pulse': PulseScreen, '/state': StateScreen }

// sectionOf is the section a route belongs to: the section's own path, or a
// screen's route under it (/browse/<slug>/<path…>). The nav marks the same.
export function sectionOf(route) {
  return SECTIONS.find((s) => s.path === route || route.startsWith(s.path + '/'))
}

function Home() {
  return (
    <View title="capsa admin">
      <p className="lede">One installation, {SECTIONS.length} sections by the task each answers.</p>
      <ul className="contents">
        {SECTIONS.map((section) => (
          <li key={section.path}>
            <Link to={section.path}>{section.label}</Link>
            <span>{section.task}</span>
          </li>
        ))}
      </ul>
    </View>
  )
}

function Pending({ section }) {
  return (
    <View title={section.label}>
      <p className="lede">{section.task}</p>
      <Panes
        aside={
          <>
            <h2>Not here yet</h2>
            <p>This screen is being built. The old page has this today, behind a token pasted into it.</p>
          </>
        }
      >
        <h2>Until then</h2>
        <p>The old page opens in this tab. Its token stays in that tab alone.</p>
        <a className="btn btn-primary" href="/admin/legacy/">
          Open the old page
        </a>
      </Panes>
    </View>
  )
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
  const Screen = section && SCREENS[section.path]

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
  if (route === '/') content = <Home />
  else if (Screen) content = <Screen route={route} />
  else if (section) content = <Pending key={section.path} section={section} />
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
