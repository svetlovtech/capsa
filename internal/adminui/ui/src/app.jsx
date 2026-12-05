import { useCallback, useEffect, useState } from 'react'
import { api, onUnauthorized, setBearer } from './api.js'
import { Brand, IndexStack } from './identity.jsx'
import { Login } from './login.jsx'
import { NavContext, useRoute } from './router.jsx'
import { Shell } from './shell.jsx'
import { Failure, Loading } from './ui.jsx'

function Gate({ children }) {
  return <main id="main" className="gate" tabIndex={-1}>
    <div className="gate-intro">
      <Brand />
      <IndexStack />
      <div className="gate-caption"><strong>Knowledge workspace</strong><span>{window.location.host}</span></div>
    </div>
    <div className="gate-content">{children}</div>
  </main>
}

export default function App() {
  const [session, setSession] = useState('checking')
  const [tokenMode, setTokenMode] = useState(false)
  const [route, navigate] = useRoute()
  const signOut = useCallback(() => { setBearer(''); setSession('form') }, [])

  const check = useCallback(async () => {
    setSession('checking')
    try {
      const user = await api.get('/api/admin/me', { session: false })
      setSession(user?.login ? user : { failed: { detail: 'The session response did not identify a user.' } })
    } catch (err) {
      if (err.status === 404 || err.status === 405) {
        setTokenMode(true)
        setSession('form')
      } else setSession(err.status === 401 ? 'form' : { failed: err })
    }
  }, [])

  async function openWithToken(token) {
    const options = { token, session: false }
    await api.get('/api/admin/bundles', options)
    let restricted = false
    try {
      await api.get('/api/admin/status', options)
    } catch (err) {
      if (err.status !== 403) throw err
      restricted = true
    }
    setBearer(token)
    setSession({ login: 'Admin token', bearer: true, restricted })
  }
  useEffect(() => onUnauthorized(signOut), [signOut])
  useEffect(() => { check() }, [check])

  return <NavContext.Provider value={navigate}>
    <a className="skip" href="#main">Skip to content</a>
    {session.login ? <Shell session={session} route={route} onSignOut={signOut} /> :
      <Gate>
        {session === 'checking' && <Loading what="your workspace" />}
        {session.failed && <Failure error={session.failed} onRetry={check} />}
        {session === 'form' && <Login tokenMode={tokenMode} onToken={openWithToken} onSignedIn={check} />}
      </Gate>}
  </NavContext.Provider>
}
