import { useEffect, useState } from 'react'
import { api } from './api.js'
import { GROUPS, LEVELS } from './access.js'
import { SYSTEM_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Alert, Dialog, Failure, Loading, View, When } from './ui.jsx'
import './users.css'
import { cleanLogin, everyGroups, goneGrants, grantString, grantsBody, grantsProblem, namedGroups, newUserProblem, passwordProblem, roleProblem, ROLES, sessionsEnded, sentence } from './users-data.js'

// Users — the installation's users, for an administrator alone (docs/roles.md,
// «The installation»): who is signed in as what, the bases each is given and
// at what level, the door; and making a user, the password, the role, the
// bases, closing and opening the door. The routes are the command line's six
// calls over HTTP: the refusals and the audit rows are the server's. The form
// says a bound before it asks (users-data.js); a refusal the server answers is
// its detail as a sentence. The screen stands in the group Administration: a
// user's rail has none of it and the route lands them on their first screen
// (access.js).
//
// A password is typed unseen, is sent in the body alone and is kept in the
// state of one dialog: each dialog is mounted while it is open, so its fields
// are emptied when it closes — nothing reaches a storage, an address or a log.

// COLUMNS names the table's six columns: the head's cells, and the word a cell
// of the table carries (data-label) — under 760px a row is a card and the age
// names itself by it (users.css).
const COLUMNS = { login: 'Login', role: 'Role', bases: 'Bases', made: 'Made', door: 'Door', changes: 'Changes' }

// enterSubmits sends a form by Enter as a form with its own submit button is:
// the button of these forms stands in the dialog's actions, outside the form.
const enterSubmits = (event) => {
  if (event.key !== 'Enter' || ['SELECT', 'TEXTAREA', 'BUTTON'].includes(event.target.tagName) || ['checkbox', 'radio'].includes(event.target.type)) return
  event.preventDefault()
  event.currentTarget.requestSubmit()
}

// Grants is the bases a user is given: a row a base of the installation — a
// checkbox, the level and the tool groups. A base ticked is given at `write`,
// as the command line reads a bare slug, and names every group; «every group»
// untied names some, `memory` among them always: it is never refused to a
// grant that holds the base (users-data.js).
function Grants({ slugs, value, onChange, id }) {
  const given = new Map(value.map((grant) => [grant.slug, grant]))
  // set changes a grant by its patch — the level or the groups — or takes it
  // off with null; a grant changed keeps what it had.
  const set = (slug, patch) => {
    const now = given.get(slug)
    const next = patch === null ? null : { slug, level: 'write', ...now, ...patch }
    onChange([...value.filter((grant) => grant.slug !== slug), ...(next ? [next] : [])].sort((a, b) => a.slug.localeCompare(b.slug)))
  }
  return (
    <fieldset className="fields">
      <legend>The bases they are given</legend>
      {slugs.map((slug) => {
        const grant = given.get(slug)
        // named is what a narrowed grant names, all five as it is untied.
        const named = grant ? (namedGroups(grant.groups) ?? GROUPS.slice()) : []
        return (
          <div key={slug} className="fields-row">
            <label className="check">
              <input id={`${id}-given-${slug}`} type="checkbox" checked={grant !== undefined} onChange={(e) => set(slug, e.target.checked ? { level: 'write' } : null)} />
              <span className="mono">{slug}</span>
            </label>
            <label className="check">
              at
              <select
                value={grant?.level ?? ''}
                disabled={grant === undefined}
                aria-label={`The level on ${slug}`}
                onChange={(e) => set(slug, { level: e.target.value })}
              >
                <option value="">—</option>
                {LEVELS.map((one) => (
                  <option key={one} value={one}>
                    {one}
                  </option>
                ))}
              </select>
            </label>
            {grant && (
              <span className="check" role="group" aria-label={`The tool groups on ${slug}`}>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={everyGroups(grant.groups)}
                    onChange={(e) => set(slug, { groups: e.target.checked ? null : named })}
                  />
                  every group
                </label>
                {!everyGroups(grant.groups) &&
                  GROUPS.map((group) => (
                    <label className="check" key={group}>
                      <input
                        type="checkbox"
                        checked={named.includes(group)}
                        disabled={group === 'memory'}
                        onChange={(e) => set(slug, { groups: e.target.checked ? [...named, group] : named.filter((one) => one !== group) })}
                      />
                      {group}
                    </label>
                  ))}
              </span>
            )}
          </div>
        )
      })}
    </fieldset>
  )
}

// Passwords is the password typed twice. `id` names the two fields.
function Passwords({ id, password, again, set }) {
  return (
    <>
      <div className="field">
        <label htmlFor={`${id}-password`}>Password</label>
        <input id={`${id}-password`} type="password" autoComplete="new-password" value={password} onChange={(e) => set({ password: e.target.value })} />
        <p className="help">8 to 1024 bytes. It is shown nowhere and sent once.</p>
      </div>
      <div className="field">
        <label htmlFor={`${id}-again`}>Password, again</label>
        <input id={`${id}-again`} type="password" autoComplete="new-password" value={again} onChange={(e) => set({ again: e.target.value })} />
      </div>
    </>
  )
}

// NewUserDialog makes a user.
function NewUserDialog({ slugs, onDone, onClose }) {
  const [form, setForm] = useState({ login: '', password: '', again: '', role: 'user', grants: [] })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const set = (patch) => setForm((old) => ({ ...old, ...patch }))
  const problem = newUserProblem(form, slugs)

  async function submit(event) {
    event.preventDefault()
    if (problem || busy) return
    setBusy(true)
    setError(null)
    try {
      const user = await api.post('/api/admin/users', { login: cleanLogin(form.login), password: form.password, role: form.role, bundles: grantsBody(form.role, form.grants) })
      onDone(user.role === 'admin' ? `${user.login} is made an administrator: they hold every base.` : `${user.login} is made a user, given their bases.`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title="New user"
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="users-new" className="btn btn-primary" disabled={busy || Boolean(problem)}>
            Make user
          </button>
        </>
      }
    >
      <form id="users-new" onSubmit={submit} onKeyDown={enterSubmits}>
        {error && (
          <Alert tone="danger">
            <p>The user was not made.</p>
            <p>{sentence(error.detail)}</p>
          </Alert>
        )}
        <div className="field">
          <label htmlFor="users-new-login">Login</label>
          <input id="users-new-login" type="text" className="mono" autoComplete="off" spellCheck={false} value={form.login} onChange={(e) => set({ login: e.target.value })} />
          <p className="help">Letters, digits, «.», «_», «@» and «-». It is stored lowercase.</p>
        </div>
        <Passwords id="users-new" password={form.password} again={form.again} set={set} />
        <fieldset className="fields">
          <legend>Role</legend>
          {ROLES.map((role) => (
            <div key={role} className="field">
              <input id={`users-new-role-${role}`} type="radio" name="users-new-role" checked={form.role === role} onChange={() => set({ role })} />
              <label htmlFor={`users-new-role-${role}`}>{role === 'admin' ? 'administrator — holds every base' : 'user — given their bases'}</label>
            </div>
          ))}
        </fieldset>
        {form.role === 'user' && <Grants id="users-new" slugs={slugs} value={form.grants} onChange={(grants) => set({ grants })} />}
        {problem && (
          <p className="help" role="status">
            {problem}
          </p>
        )}
      </form>
    </Dialog>
  )
}

// PasswordDialog replaces a user's password; their sessions end.
function PasswordDialog({ user, onDone, onClose }) {
  const [password, setPassword] = useState('')
  const [again, setAgain] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const problem = passwordProblem(password, again)

  async function submit(event) {
    event.preventDefault()
    if (problem || busy) return
    setBusy(true)
    setError(null)
    try {
      const answer = await api.put(`/api/admin/users/${encodeURIComponent(user.login)}/password`, { password })
      onDone(`${answer.login}'s password is replaced: ${sessionsEnded(answer.sessions_ended)}.`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`The password of ${user.login}`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="users-password" className="btn btn-primary" disabled={busy || Boolean(problem)}>
            Replace password
          </button>
        </>
      }
    >
      <form id="users-password" onSubmit={submit} onKeyDown={enterSubmits}>
        <p className="help">Their sessions end: they sign in again with the new password.</p>
        {error && (
          <Alert tone="danger">
            <p>{sentence(error.detail)}</p>
          </Alert>
        )}
        <Passwords id="users-password" password={password} again={again} set={(patch) => patch.password !== undefined ? setPassword(patch.password) : setAgain(patch.again)} />
        {problem && (
          <p className="help" role="status">
            {problem}
          </p>
        )}
      </form>
    </Dialog>
  )
}

// RoleDialog makes a user an administrator or the other way.
function RoleDialog({ user, users, onDone, onClose }) {
  const [choice, setChoice] = useState(user.role)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const problem = roleProblem(user, choice, users)

  async function submit(event) {
    event.preventDefault()
    if (problem || busy) return
    setBusy(true)
    setError(null)
    try {
      await api.put(`/api/admin/users/${encodeURIComponent(user.login)}/role`, { role: choice })
      onDone(choice === 'admin' ? `${user.login} is made an administrator: they hold every base.` : `${user.login} is made a user.`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`The role of ${user.login}`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="users-role" className="btn btn-primary" disabled={busy || Boolean(problem)}>
            Change role
          </button>
        </>
      }
    >
      <form id="users-role" onSubmit={submit} onKeyDown={enterSubmits}>
        {error && (
          <Alert tone="danger">
            <p>{sentence(error.detail)}</p>
          </Alert>
        )}
        <fieldset className="fields">
          <legend>Role</legend>
          {ROLES.map((one) => (
            <div key={one} className="field">
              <input id={`users-role-${one}`} type="radio" name="users-role" checked={choice === one} onChange={() => setChoice(one)} />
              <label htmlFor={`users-role-${one}`}>{one === 'admin' ? 'administrator — holds every base' : 'user — given their bases'}</label>
            </div>
          ))}
        </fieldset>
        {problem && (
          <p className="help" role="status">
            {problem}
          </p>
        )}
      </form>
    </Dialog>
  )
}

// BundlesDialog replaces the bases a user is given, each at a level.
function BundlesDialog({ user, slugs, onDone, onClose }) {
  const [grants, setGrants] = useState(user.bases || [])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const problem = grantsProblem('user', grants, slugs)
  const gone = goneGrants(grants, slugs)

  async function submit(event) {
    event.preventDefault()
    if (problem || busy) return
    setBusy(true)
    setError(null)
    try {
      await api.put(`/api/admin/users/${encodeURIComponent(user.login)}/bundles`, { bundles: grantsBody('user', grants) })
      const left = gone.length === 0 ? '' : ` ${gone.map((grant) => grant.slug).join(', ')} — no longer in the installation — ${gone.length === 1 ? 'is' : 'are'} taken off.`
      onDone(`${user.login}'s bases are replaced.${left}`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`The bases of ${user.login}`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="users-bundles" className="btn btn-primary" disabled={busy || Boolean(problem)}>
            Replace bases
          </button>
        </>
      }
    >
      <form id="users-bundles" onSubmit={submit} onKeyDown={enterSubmits}>
        <p className="help">The list replaces the bases they are given. A user keeps at least one. A grant that names every group gives the installation&apos;s five; untie it to name some.</p>
        {error && (
          <Alert tone="danger">
            <p>{sentence(error.detail)}</p>
          </Alert>
        )}
        <Grants id="users-bundles" slugs={slugs} value={grants} onChange={setGrants} />
        {problem && (
          <p className="help" role="status">
            {problem}
          </p>
        )}
      </form>
    </Dialog>
  )
}

// DoorDialog closes a user's door — their sessions end — or opens it again.
function DoorDialog({ user, onDone, onClose }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const closing = !user.disabled_at

  async function change() {
    setBusy(true)
    setError(null)
    try {
      const answer = await api.put(`/api/admin/users/${encodeURIComponent(user.login)}/disabled`, { disabled: closing })
      onDone(closing ? `${answer.login}'s door is closed: ${sessionsEnded(answer.sessions_ended)}.` : `${answer.login} may sign in again.`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`${closing ? 'Close' : 'Open'} the door of ${user.login}?`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus disabled={busy}>
            Keep it as it is
          </button>
          <button type="button" className={closing ? 'btn btn-danger' : 'btn btn-primary'} onClick={change} disabled={busy}>
            {closing ? 'Close the door' : 'Open the door'}
          </button>
        </>
      }
    >
      <p className="help">{closing ? 'Their sessions end now. They sign in again only after the door is opened.' : 'They may sign in again with their password.'}</p>
      {error && (
        <Alert tone="danger">
          <p>{sentence(error.detail)}</p>
        </Alert>
      )}
    </Dialog>
  )
}

export default function UsersScreen() {
  const [data, setData] = useState(null)
  const [error, setError] = useState(null)
  const [note, setNote] = useState(null)
  // dialog: 'new' | { kind: 'password' | 'role' | 'bundles' | 'door', user }
  const [dialog, setDialog] = useState(null)

  async function load() {
    setError(null)
    try {
      const [users, bundles] = await Promise.all([api.get('/api/admin/users'), api.get('/api/admin/bundles')])
      setData({ users: users.users || [], slugs: (Array.isArray(bundles) ? bundles : []).map((base) => base.slug).sort() })
    } catch (err) {
      setError(err)
    }
  }

  useEffect(() => {
    load()
  }, [])

  // done closes a dialog with its news, and the list is read again.
  function done(news) {
    setDialog(null)
    setNote(news)
    load()
  }

  const open = dialog && dialog !== 'new' && dialog.user

  return (
    <View title="Users">
      <p className="lede">Who signs in as what, and the bases each is given. The first user is made by the command line; the others are made here.</p>
      <ScreenSwitch screens={SYSTEM_SCREENS} />
      {error && error.status !== 403 && (
        <Failure error={error} onRetry={load}>
          <p>The users were not read.</p>
        </Failure>
      )}
      {error && error.status === 403 && <Alert tone="info">The users are the installation's: only an administrator reads and changes them.</Alert>}
      {!error && !data && <Loading what="the users" />}
      {data && (
        <>
          {note && <Alert tone="info">{note}</Alert>}
          <div className="table-wrap table-users">
            <table className="table">
              <thead>
                <tr>
                  {Object.values(COLUMNS).map((name) => (
                    <th scope="col" key={name}>
                      {name}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {data.users.map((user) => (
                  <tr key={user.login}>
                    <td className="mono" data-label={COLUMNS.login}>
                      {user.login}
                    </td>
                    <td data-label={COLUMNS.role}>{user.role === 'admin' ? 'administrator' : 'user'}</td>
                    <td data-label={COLUMNS.bases}>
                      {user.role === 'admin' ? (
                        <span className="muted">every base</span>
                      ) : (
                        <span className="chips">
                          {(user.bases || []).map((grant) => (
                            <span key={grant.slug} className="chip">
                              {grantString(grant)}
                            </span>
                          ))}
                        </span>
                      )}
                    </td>
                    <td data-label={COLUMNS.made}>
                      <When at={user.created_at} />
                    </td>
                    <td data-label={COLUMNS.door}>{user.disabled_at ? <span className="chip chip-danger">closed</span> : <span className="chip chip-ok">open</span>}</td>
                    <td data-label={COLUMNS.changes}>
                      <button type="button" className="btn btn-quiet btn-sm" onClick={() => setDialog({ kind: 'password', user })} aria-label={`The password of ${user.login}`}>
                        Password
                      </button>
                      <button type="button" className="btn btn-quiet btn-sm" onClick={() => setDialog({ kind: 'role', user })} aria-label={`The role of ${user.login}`}>
                        Role
                      </button>
                      <button type="button" className="btn btn-quiet btn-sm" onClick={() => setDialog({ kind: 'bundles', user })} disabled={user.role === 'admin'} aria-label={`The bases of ${user.login}`}>
                        Bases
                      </button>
                      <button type="button" className="btn btn-quiet btn-sm" onClick={() => setDialog({ kind: 'door', user })} aria-label={`${user.disabled_at ? 'Open' : 'Close'} the door of ${user.login}`}>
                        {user.disabled_at ? 'Enable' : 'Disable'}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="help">
            <button type="button" className="btn btn-primary" onClick={() => setDialog('new')}>
              New user
            </button>
          </p>
        </>
      )}
      {dialog === 'new' && <NewUserDialog slugs={data ? data.slugs : []} onDone={done} onClose={() => setDialog(null)} />}
      {open && dialog.kind === 'password' && <PasswordDialog user={open} onDone={done} onClose={() => setDialog(null)} />}
      {open && dialog.kind === 'role' && <RoleDialog user={open} users={data ? data.users : []} onDone={done} onClose={() => setDialog(null)} />}
      {open && dialog.kind === 'door' && <DoorDialog user={open} onDone={done} onClose={() => setDialog(null)} />}
      {open && dialog.kind === 'bundles' && <BundlesDialog user={open} slugs={data ? data.slugs : []} onDone={done} onClose={() => setDialog(null)} />}
    </View>
  )
}
