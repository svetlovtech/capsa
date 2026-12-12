import { useCallback, useEffect, useRef, useState } from 'react'
import { api, onForbidden, onUnauthorized } from './api.js'
import { icon } from './icons.jsx'
import { Weave } from './weave.jsx'
import { Login } from './login.jsx'
import { NavContext, useRoute } from './router.jsx'
import { Shell } from './shell.jsx'
import { Failure, Loading } from './ui.jsx'

// The gate of the console: /api/admin/me says whether a session is open, and
// who holds it — the login, the role and, for a user, the bases they are given
// (access.js). The first screen is the login form; a 401 on any route returns
// to it. The session is read again when the page is shown again and when a
// route refuses a request (403) or answers 404 — a base the session is not
// given —, so a role or a grant that moved is seen at the next request, with
// the rail drawn again and nobody signed in again.
function Gate({ children }) {
  return (
    <main id="main" className="gate" tabIndex={-1}>
      <div className="gate-art">
        <Weave />
        <p>Shared memory for<br />your team<span>.</span></p>
      </div>
      <div className="gate-content">
        <p className="brand gate-brand">
          <span className="brand-mark">{icon('caps')}</span>capsa
        </p>
        {children}
      </div>
    </main>
  )
}

export default function App() {
  // session: 'checking' | 'form' | { failed } | { login, role, bases? }
  const [session, setSession] = useState('checking')
  const [route, navigate] = useRoute()
  // open: whether a session stands — read by reread, a callback made once.
  const open = useRef(false)
  open.current = Boolean(session && session.login)
  // read: the moment /me was last asked. A refusal re-reads the session at
  // most once in five seconds: a screen refused on many routes asks once, and
  // a concept that is not there (404) costs the same one read.
  const read = useRef(0)

  const check = useCallback(async () => {
    setSession('checking')
    read.current = Date.now()
    try {
      setSession(await api.get('/api/admin/me'))
    } catch (err) {
      setSession(err.status === 401 ? 'form' : { failed: err })
    }
  }, [])

  // reread asks /me again under the shell that stands: the page is kept and
  // the rail is drawn again. A session that ended is the form's, through
  // api.js; any other answer leaves the session as it was.
  const reread = useCallback(async () => {
    if (!open.current || Date.now() - read.current < 5000) return
    read.current = Date.now()
    try {
      setSession(await api.get('/api/admin/me'))
    } catch {
      // A 401 ended the session; the form says the rest.
    }
  }, [])

  useEffect(() => onUnauthorized(() => setSession('form')), [])
  useEffect(() => onForbidden(reread), [reread])

  // Shown again — the tab back, the window back — the session is read again.
  useEffect(() => {
    const shown = () => {
      if (document.visibilityState === 'visible') reread()
    }
    document.addEventListener('visibilitychange', shown)
    return () => document.removeEventListener('visibilitychange', shown)
  }, [reread])

  useEffect(() => {
    check()
  }, [check])

  return (
    <NavContext.Provider value={navigate}>
      <a className="skip" href="#main">
        Skip to content
      </a>
      {session === 'checking' && (
        <Gate>
          <Loading what="the session" />
        </Gate>
      )}
      {session.failed && (
        <Gate>
          <Failure error={session.failed} onRetry={check}>
            <p>The console and the login answer this machine alone. Open them on the server itself, or through the tunnel or the proxy in front of it.</p>
          </Failure>
        </Gate>
      )}
      {session === 'form' && (
        <Gate>
          <Login onSignedIn={check} />
        </Gate>
      )}
      {session.login && <Shell me={session} onSignOut={() => setSession('form')} route={route} />}
    </NavContext.Provider>
  )
}
