import { createContext, useContext, useEffect, useState } from 'react'

// The console is mounted at /admin and a route is the path under it, kept in
// the History API so that a link to a screen survives a reload. A route's
// state is the URL — and no URL carries a query or a token. What follows a
// route — a fragment naming a row (#again-<id>) or a chunk (#chunk-<ord>) —
// is not the route: the screen reads it and the router keeps it in the address.
export const BASE = '/admin'

export function routeOf(pathname) {
  let route = pathname.startsWith(BASE) ? pathname.slice(BASE.length) : pathname
  route = route.split(/[#?]/)[0]
  if (!route.startsWith('/')) route = '/' + route
  return route.length > 1 ? route.replace(/\/+$/, '') : route
}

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

// A screen with unsaved work — the editor — registers a guard while its text
// is dirty; every link of the console asks through it before the route
// changes. The browser's own confirm, as the old page asked.
let leaveGuard = null
export function setLeaveGuard(fn) {
  leaveGuard = fn
}

// Link is a link first — it works without the router's JavaScript path — and
// a route change under the normal click. A modified click is the browser's.
export function Link({ to, children, ...rest }) {
  const navigate = useContext(NavContext)
  return (
    <a
      href={BASE + to}
      onClick={(event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
        event.preventDefault()
        if (leaveGuard && !leaveGuard()) return
        navigate(to)
      }}
      {...rest}
    >
      {children}
    </a>
  )
}
