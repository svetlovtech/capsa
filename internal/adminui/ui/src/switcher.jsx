import { Link, routeOf } from './router.jsx'
import './switcher.css'

// Three sections carry more screens than one — Memory, Activity, System — and
// the rail gives each one name: the switcher is its links under the lede,
// each with the screen's own name (the heading keeps it too), the one the
// route opens marked. Activity is four — The feed, Pulse, Replay and
// Journal; System is four — State, Tokens, Users and Plugins. A section's route is its first screen's;
// the others stand beside it, and the rail marks the section on any of them
// (shell.jsx reads these). No path moved: a bookmark of any opens its section.
// Memory is ten — Catalogue, Graph, Tree, Hygiene, Bases, Review (DESIGN.md, «Review»), Trash, Files, Reads and Eval.
export const MEMORY_SCREENS = [
  { path: '/browse', label: 'Catalogue' },
  { path: '/map', label: 'Graph' },
  { path: '/tree', label: 'Tree' },
  { path: '/hygiene', label: 'Hygiene' },
  { path: '/base', label: 'Bases' },
  { path: '/review', label: 'Review' },
  { path: '/trash', label: 'Trash' },
  { path: '/files', label: 'Files' },
  { path: '/reads', label: 'Reads' },
  { path: '/eval', label: 'Eval' },
]
export const ACTIVITY_SCREENS = [
  { path: '/logs', label: 'The feed' },
  { path: '/pulse', label: 'Pulse' },
  { path: '/replay', label: 'Replay' },
  { path: '/journal', label: 'Journal' },
]
export const SYSTEM_SCREENS = [
  { path: '/state', label: 'State' },
  { path: '/tokens', label: 'Tokens' },
  { path: '/users', label: 'Users' },
  { path: '/plugins', label: 'Plugins' },
]

// isScreen says whether a route is a screen's own or runs under it
// (/browse/<slug>/<path…>, /map/<slug>, /hygiene/<slug>, /base/<slug>, /trash/<slug>).
const isScreen = (route, path) => route === path || route.startsWith(path + '/')

// ScreenSwitch is a section's switcher: its screens by name, the current one
// marked (aria-current, as the rail marks a section), each a link to its
// screen. The route is the address's, which the router keeps in step with it,
// so a screen names its section and nothing else.
export function ScreenSwitch({ screens, route = routeOf(window.location.pathname) }) {
  return (
    <ul className="screen-switch">
      {screens.map((s) => (
        <li key={s.path}>
          <Link to={s.path} aria-current={isScreen(route, s.path) ? 'page' : undefined}>
            {s.label}
          </Link>
        </li>
      ))}
    </ul>
  )
}
