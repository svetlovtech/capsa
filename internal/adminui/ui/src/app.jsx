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

// REREAD_MS is the window in which a refusal reads the session again at most
// once.
export const REREAD_MS = 5000

// sessionDue says whether /me is read again at `now`, the last read being at
// `last`: a page's own ask — a write that can move the session — is read at
// once, however recent the last read was; anything else keeps the window.
export function sessionDue(last, now, own) {
  return own || now - last >= REREAD_MS
}

export default function App() {
  // session: 'checking' | 'form' | { failed } | { login, role, bases? }
  const [session, setSession] = useState('checking')
  const [route, navigate] = useRoute()
  // open: whether a session stands — read by reread, a callback made once.
  const open = useRef(false)
  open.current = Boolean(session && session.login)
  // read: the moment /me was last asked.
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

  // readAgain asks /me under the shell that stands: the page is kept and the
  // rail is drawn again. A session that ended is the form's, through api.js;
  // any other answer leaves the session as it was.
  const readAgain = useCallback(async () => {
    read.current = Date.now()
    try {
      setSession(await api.get('/api/admin/me'))
    } catch {
      // A 401 ended the session; the form says the rest.
    }
  }, [])

  // reread is what api.js calls, with what brought it. A page's own ask —
  // null, after a write that can move the session (sessionChanged) — is read
  // at once, however recent the last read was: the rail shows or hides a
  // plugin's section at the turn. A refusal's response (403, 404) keeps the
  // window, five seconds: a screen refused on many routes asks once, and a
  // concept that is not there (404) costs the same one read.
  const reread = useCallback((asked) => {
    if (open.current && sessionDue(read.current, Date.now(), asked === null)) readAgain()
  }, [readAgain])

  useEffect(() => onUnauthorized(() => setSession('form')), [])
  useEffect(() => onForbidden(reread), [reread])

  // Shown again — the tab back, the window back — the session is read again,
  // under the window.
  useEffect(() => {
    const shown = () => {
      if (document.visibilityState === 'visible') reread(true)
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
