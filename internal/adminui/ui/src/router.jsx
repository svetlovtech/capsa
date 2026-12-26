import { createContext, useContext, useEffect, useState } from 'react'

// The console is mounted at /admin and a route is the path under it, kept in
// the History API so that a link to a screen survives a reload. A route is
// never read from a query, and no URL carries a token. A query may follow a
// route — Pulse's ?day=, the catalogue's ?prefix= — and the URL is then that
// screen's filter: a link's query is kept in the address, and the screen
// reads it and writes it itself. What follows a route — a fragment naming a
// row (#again-<id>) or a chunk (#chunk-<ord>) — is not the route: the screen
// reads it and the router keeps it in the address.
export const BASE = '/admin'

export function routeOf(pathname) {
  let route = pathname.startsWith(BASE) ? pathname.slice(BASE.length) : pathname
  route = route.split(/[#?]/)[0]
  if (!route.startsWith('/')) route = '/' + route
  if (route.length > 1) route = route.replace(/\/+$/, '')
  // An export's directory and an OKF link name a concept with its file's
  // extension (/browse/<slug>/<path>.md); the console's route is the path.
  // ".md" alone: an OKF bundle's files are markdown, and nothing else is
  // named with an extension the console opens.
  return route.replace(/([^/])\.md$/, '$1')
}

// addressOf is a concept's key as a link or a read names it, so that it reads
// back as that key: itself — no suffix comes off a name that has none — unless
// the key ends in `.md`. Such a key — a concept whose file is `one.md.md` —
// named as it stands reads the concept `one`: the router, and the server, take
// one suffix off. Named by its file's address, `one.md.md`, one comes off and
// the key stays, `one.md`.
export const addressOf = (key) => (/(^|\/)[^/]*\.md$/.test(key) ? `${key}.md` : key)

export function useRoute() {
  const [route, setRoute] = useState(() => routeOf(window.location.pathname))
  useEffect(() => {
    const onPop = () => setRoute(routeOf(window.location.pathname))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  return [
    route,
    (next) => {
      const url = BASE + next
      const to = routeOf(url)
      // A fragment is part of the address, not of the route: it is pushed
      // when it differs, even on the route the console is on.
      const fragment = url.includes('#') ? url.slice(url.indexOf('#')) : ''
      const moved = to !== routeOf(window.location.pathname)
      if (moved || (fragment && window.location.hash !== fragment)) window.history.pushState(null, '', url)
      setRoute(to)
    },
  ]
}

export const NavContext = createContext(() => {})

// replaceRoute changes the address without a history row: a route a session is
// not shown gives way to their first screen, and Back does not return to it.
export function replaceRoute(next) {
  window.history.replaceState(null, '', BASE + routeOf(next))
}

// A screen with unsaved work — the editor — registers a guard while its text
// is dirty; every link of the console asks through it before the route
// changes. The browser's own confirm, as the old page asked.
let leaveGuard = null
export function setLeaveGuard(fn) {
  leaveGuard = fn
}

// Link is a link first — it works without the router's JavaScript path — and
// a route change under the normal click. A modified click is the browser's.
export function Link({ to, children, onNavigate, ...rest }) {
  const navigate = useContext(NavContext)
  return (
    <a
      href={BASE + to}
      onClick={(event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
        event.preventDefault()
        if (leaveGuard && !leaveGuard()) return
        // onNavigate is the accepted-navigation signal: a caller hands something over here and nowhere
        // earlier — a modified click is the browser's, and a refused navigation leaves it be.
        if (onNavigate) onNavigate(to)
        navigate(to)
      }}
      {...rest}
    >
      {children}
    </a>
  )
}
