import { useCallback, useEffect, useState } from 'react'
import { api, onUnauthorized } from './api.js'
import { icon } from './icons.jsx'
import { Login } from './login.jsx'
import { NavContext, useRoute } from './router.jsx'
import { Shell } from './shell.jsx'
import { Failure, Loading } from './ui.jsx'

// The gate of the console: /api/admin/me says whether a session is open. The
// first screen is the login form; a 401 on any route returns to it.
function Gate({ children }) {
  return (
    <main id="main" className="gate" tabIndex={-1}>
      <p className="brand gate-brand">
        <span className="brand-mark">{icon('caps')}</span>
        capsa<span className="wordmark-sub">admin</span>
      </p>
      {children}
    </main>
  )
}

export default function App() {
  // session: 'checking' | 'form' | { failed } | { login }
  const [session, setSession] = useState('checking')
  const [route, navigate] = useRoute()

  const check = useCallback(async () => {
    setSession('checking')
    try {
      setSession(await api.get('/api/admin/me'))
    } catch (err) {
      setSession(err.status === 401 ? 'form' : { failed: err })
    }
  }, [])

  useEffect(() => onUnauthorized(() => setSession('form')), [])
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
      {session.login && <Shell login={session.login} onSignOut={() => setSession('form')} route={route} />}
    </NavContext.Provider>
  )
}
