import { useContext, useEffect, useRef, useState } from 'react'
import { api, sessionChanged } from './api.js'
import { isAdmin, levelOn, notGiven, NO_BASE, refused } from './access.js'
import { Link, NavContext } from './router.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Alert, Dialog, Failure, Loading, View, When } from './ui.jsx'
import { addProblem, cleanLogin, deletion, grantProblem, groupsInWords, levelsToGive, membersToToken, ownedBases, recordProblem, removeProblem, scopeChoices, tokenBody, tokenProblem } from './base-data.js'
import { sentence } from './users-data.js'

// Memory, Bases (/base, /base/<slug>): the bases the session owns, and one
// base's own hand — the members and their levels, the record, the tokens
// restricted to it, the deletion (docs/roles.md, «Giving a level»). The six
// lines are an owner's and an administrator's: a member below `owner` is told
// so in a line, a base not given is never asked (access.js). The forms do
// what the bounds do (base-data.js): an owner gives `read` and `write` alone,
// moves no owner's grant and takes no owner off, their own included, and
// deletes under the slug typed again; an administrator does each. A refusal
// the server still answers is its detail as a sentence. No token is revoked
// here: a token is its account's and an administrator's, on Tokens.

const enc = encodeURIComponent

// enterSubmits sends a form by Enter as a form with its own submit button is:
// the button of these forms stands in the dialog's actions, outside the form.
const enterSubmits = (event) => {
  if (event.key !== 'Enter' || ['SELECT', 'TEXTAREA', 'BUTTON'].includes(event.target.tagName) || ['checkbox', 'radio'].includes(event.target.type)) return
  event.preventDefault()
  event.currentTarget.requestSubmit()
}

// useRead reads one route once and again on reload.
function useRead(url) {
  const [data, setData] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    setError(null)
    api.get(url).then(
      (d) => live && setData(d),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [url, tick])
  return { data, error, reload: () => setTick((n) => n + 1) }
}

// copy puts the text on the clipboard, or says to do it by hand — the field
// is selected either way.
async function copy(text, report) {
  try {
    await navigator.clipboard.writeText(text)
    report('Copied.')
  } catch {
    report('The browser refused the copy: the token is selected — copy it by hand.')
  }
}

// RecordDialog changes the title and the description of the base; the slug
// never changes.
function RecordDialog({ slug, row, onDone, onClose }) {
  const [title, setTitle] = useState(row?.title ?? slug)
  const [description, setDescription] = useState(row?.description ?? '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const problem = recordProblem(title)

  async function submit(event) {
    event.preventDefault()
    if (problem || busy) return
    setBusy(true)
    setError(null)
    try {
      await api.patch(`/api/admin/bundles/${enc(slug)}`, { title: title.trim(), description })
      onDone(`The record of ${slug} is saved. The slug stays.`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`The record of ${slug}`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="base-record" className="btn btn-primary" disabled={busy || Boolean(problem)}>
            Save the record
          </button>
        </>
      }
    >
      <form id="base-record" onSubmit={submit} onKeyDown={enterSubmits}>
        {error && (
          <Alert tone="danger">
            <p>{sentence(error.detail)}</p>
          </Alert>
        )}
        <div className="field">
          <label htmlFor="base-record-title">Title</label>
          <input id="base-record-title" type="text" value={title} onChange={(e) => setTitle(e.target.value)} />
          <p className="help">The slug, <span className="mono">{slug}</span>, never changes.</p>
        </div>
        <div className="field">
          <label htmlFor="base-record-description">Description</label>
          <textarea id="base-record-description" rows={4} value={description} onChange={(e) => setDescription(e.target.value)} />
        </div>
        {problem && (
          <p className="help" role="status">
            {problem}
          </p>
        )}
      </form>
    </Dialog>
  )
}

// AddMemberDialog gives a user the base at a level — or changes the grant of
// one who holds it already, as the route does.
function AddMemberDialog({ me, slug, members, onDone, onClose }) {
  const [form, setForm] = useState({ login: '', level: 'write' })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const set = (patch) => setForm((old) => ({ ...old, ...patch }))
  const known = (members || []).find((member) => member.login === cleanLogin(form.login))
  const problem = addProblem(me, form.login, form.level) ?? grantProblem(me, known, form.level)

  async function submit(event) {
    event.preventDefault()
    if (problem || busy) return
    setBusy(true)
    setError(null)
    try {
      const member = await api.put(`/api/admin/bundles/${enc(slug)}/members/${enc(cleanLogin(form.login))}`, { level: form.level })
      onDone(`${member.login} is given ${slug} at ${member.level}.`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`Add a member to ${slug}`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="base-add" className="btn btn-primary" disabled={busy || Boolean(problem)}>
            Give the base
          </button>
        </>
      }
    >
      <form id="base-add" onSubmit={submit} onKeyDown={enterSubmits}>
        {error && (
          <Alert tone="danger">
            <p>{sentence(error.detail)}</p>
          </Alert>
        )}
        <div className="field">
          <label htmlFor="base-add-login">Login</label>
          <input id="base-add-login" type="text" className="mono" autoComplete="off" spellCheck={false} value={form.login} onChange={(e) => set({ login: e.target.value })} />
          <p className="help">A user the installation already has, made on Users. An administrator’s account is never a member.</p>
        </div>
        <div className="field">
          <label htmlFor="base-add-level">Level</label>
          <select id="base-add-level" value={form.level} onChange={(e) => set({ level: e.target.value })}>
            {levelsToGive(me).map((level) => (
              <option key={level} value={level}>
                {level}
              </option>
            ))}
          </select>
          {!isAdmin(me) && <p className="help">An owner gives read and write: owner is an administrator’s to give. A member given here holds every tool group.</p>}
        </div>
        {problem && (
          <p className="help" role="status">
            {problem}
          </p>
        )}
      </form>
    </Dialog>
  )
}

// LevelDialog changes the level of one member's grant; one grant in one
// write, the member's other bases as they were.
function LevelDialog({ me, slug, member, onDone, onClose }) {
  const [level, setLevel] = useState(member.level === 'owner' ? '' : member.level)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const problem = grantProblem(me, member, level) ?? (level === member.level ? 'Choose another level.' : null)

  async function submit(event) {
    event.preventDefault()
    if (problem || busy) return
    setBusy(true)
    setError(null)
    try {
      const stored = await api.put(`/api/admin/bundles/${enc(slug)}/members/${enc(member.login)}`, { level })
      onDone(`${stored.login} is given ${slug} at ${stored.level}.`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`The level of ${member.login} on ${slug}`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="base-level" className="btn btn-primary" disabled={busy || Boolean(problem)}>
            Change level
          </button>
        </>
      }
    >
      <form id="base-level" onSubmit={submit} onKeyDown={enterSubmits}>
        {error && (
          <Alert tone="danger">
            <p>{sentence(error.detail)}</p>
          </Alert>
        )}
        <div className="field">
          <label htmlFor="base-level-choice">Level</label>
          <select id="base-level-choice" value={level} onChange={(e) => setLevel(e.target.value)}>
            {level === '' && (
              <option value="">
                owner — an administrator’s to give
              </option>
            )}
            {levelsToGive(me).map((one) => (
              <option key={one} value={one}>
                {one}
              </option>
            ))}
          </select>
          <p className="help">Their other bases stand as they were. A member left with no base is refused: the sentence says so.</p>
        </div>
        {problem && (
          <p className="help" role="status">
            {problem}
          </p>
        )}
      </form>
    </Dialog>
  )
}

// RemoveDialog takes one member off the base, behind the console's confirm.
function RemoveDialog({ slug, member, onDone, onClose }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)

  async function remove() {
    setBusy(true)
    setError(null)
    try {
      await api.del(`/api/admin/bundles/${enc(slug)}/members/${enc(member.login)}`)
      onDone(`${member.login} is taken off ${slug}. Their other bases stand as they were.`)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`Take ${member.login} off ${slug}?`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus disabled={busy}>
            Keep them
          </button>
          <button type="button" className="btn btn-danger" onClick={remove} disabled={busy}>
            Take off
          </button>
        </>
      }
    >
      <p className="help">They lose the base at their next request, with nobody signing in again.</p>
      {error && (
        <Alert tone="danger">
          <p>{sentence(error.detail)}</p>
        </Alert>
      )}
    </Dialog>
  )
}

// TokenDialog makes a token for a member at read or at write, restricted to
// this base alone and never `admin`.
function TokenDialog({ slug, members, onMinted, onClose }) {
  const offered = membersToToken(members)
  const [form, setForm] = useState({ login: offered[0]?.login ?? '', name: '', scopes: ['read'] })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const member = offered.find((one) => one.login === form.login) ?? null
  const problem = tokenProblem(member, form)

  // choose takes another member: their scopes start at `read`.
  function choose(login) {
    setForm((old) => ({ ...old, login, scopes: ['read'] }))
  }

  async function submit(event) {
    event.preventDefault()
    if (problem || busy || !member) return
    setBusy(true)
    setError(null)
    try {
      const out = await api.post('/api/admin/tokens', tokenBody(slug, member, form))
      onMinted(out)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`A token for a member of ${slug}`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="base-token" className="btn btn-primary" disabled={busy || Boolean(problem)}>
            Make the token
          </button>
        </>
      }
    >
      <form id="base-token" onSubmit={submit} onKeyDown={enterSubmits}>
        {error && (
          <Alert tone="danger">
            <p>{sentence(error.detail)}</p>
          </Alert>
        )}
        <div className="field">
          <label htmlFor="base-token-login">For</label>
          <select id="base-token-login" value={form.login} onChange={(e) => choose(e.target.value)}>
            {offered.map((one) => (
              <option key={one.login} value={one.login}>
                {one.login} · {one.level}
              </option>
            ))}
          </select>
          <p className="help">A member at read or at write — never an owner. The token is theirs, restricted to this base alone, and no tool group beyond what they hold.</p>
        </div>
        <div className="field">
          <label htmlFor="base-token-name">Name</label>
          <input id="base-token-name" type="text" autoComplete="off" value={form.name} onChange={(e) => setForm((old) => ({ ...old, name: e.target.value }))} />
          <p className="help">Shown in the audit trail. An agent’s name, not a person’s.</p>
        </div>
        <fieldset className="fields">
          <legend>Scopes</legend>
          {scopeChoices(member).map((choice) => (
            <div key={choice.join(' ')} className="field">
              <input id={`base-token-${choice.join('-')}`} type="radio" name="base-token-scopes" checked={form.scopes.join(' ') === choice.join(' ')} onChange={() => setForm((old) => ({ ...old, scopes: choice }))} />
              <label htmlFor={`base-token-${choice.join('-')}`}>{choice.length === 1 ? 'read' : 'read and write'}</label>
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

// Minted is the one showing of a token's plaintext: the screen drops it the
// moment the dialog closes.
function Minted({ minted, slug, onClose }) {
  const [note, setNote] = useState('')
  const field = useRef(null)
  useEffect(() => {
    field.current?.focus()
  }, [])
  return (
    <Dialog
      title={`Token “${minted.name}” minted`}
      onClose={onClose}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose}>
            I stored it — close
          </button>
          <button type="button" className="btn btn-primary" onClick={() => copy(minted.token, setNote)}>
            Copy token
          </button>
        </>
      }
    >
      <Alert tone="warn">Shown once. Store it now: after this dialog closes, capsa cannot display it again.</Alert>
      <div className="field">
        <label htmlFor="base-minted">Token</label>
        <input
          ref={field}
          id="base-minted"
          className="mono secret"
          type="text"
          readOnly
          value={minted.token}
          autoComplete="off"
          spellCheck={false}
          aria-describedby="base-minted-note"
          onFocus={(e) => e.currentTarget.select()}
        />
        <p className="help" id="base-minted-note" role="status">
          {note}
        </p>
      </div>
      <p className="help">Scopes: {(minted.scopes ?? []).join(', ')}. Base: {slug}.</p>
    </Dialog>
  )
}

// DeleteDialog deletes the base with everything in it: the slug typed again
// — an owner's hand must, an administrator's may leave the field empty.
function DeleteDialog({ me, slug, onDone, onClose }) {
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const ask = deletion(me, slug, typed)

  async function remove() {
    if (ask.problem || busy) return
    setBusy(true)
    setError(null)
    try {
      await api.del(ask.url)
      onDone()
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title={`Delete ${slug}?`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus disabled={busy}>
            Keep the base
          </button>
          <button type="button" className="btn btn-danger" onClick={remove} disabled={busy || Boolean(ask.problem)}>
            Delete the base
          </button>
        </>
      }
    >
      <p className="help">The base goes with everything in it. The export is the portable copy: <code>capsa export</code> first.</p>
      {error && (
        <Alert tone="danger">
          <p>{sentence(error.detail)}</p>
        </Alert>
      )}
      <div className="field">
        <label htmlFor="base-delete-slug">Type the slug again</label>
        <input id="base-delete-slug" type="text" className="mono" autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} />
        <p className="help" role="status">
          {ask.problem ?? (isAdmin(me) ? 'The slug typed again, or nothing: an administrator may delete without it.' : 'The slug typed again.')}
        </p>
      </div>
    </Dialog>
  )
}

// Members is the list of the base's members and the hand on each grant.
function Members({ me, slug, list, onDialog }) {
  return (
    <section aria-labelledby="base-members-title">
      <h2 id="base-members-title">Members</h2>
      {list.length === 0 && <p className="state">No member yet. Add one: a user at read or at write.</p>}
      {list.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Login</th>
                <th scope="col">Level</th>
                <th scope="col">Tool groups</th>
                <th scope="col">Account made</th>
                <th scope="col">Changes</th>
              </tr>
            </thead>
            <tbody>
              {list.map((member) => {
                // An owner's hand reaches no grant at owner: no Level, no Take off.
                const level = isAdmin(me) || member.level !== 'owner'
                const take = removeProblem(me, member) === null
                return (
                  <tr key={member.login}>
                    <td className="mono">
                      {member.login}
                      {member.login === me.login && ' · you'}
                    </td>
                    <td>{member.level}</td>
                    <td>{groupsInWords(member.groups)}</td>
                    <td>
                      <When at={member.created_at} />
                    </td>
                    <td>
                      {!level && !take && <span className="muted">an administrator’s</span>}
                      {level && (
                        <button type="button" className="btn btn-quiet btn-sm" onClick={() => onDialog({ kind: 'level', member })} aria-label={`The level of ${member.login}`}>
                          Level
                        </button>
                      )}
                      {take && (
                        <button type="button" className="btn btn-quiet btn-sm" onClick={() => onDialog({ kind: 'remove', member })} aria-label={`Take ${member.login} off`}>
                          Take off
                        </button>
                      )}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
      <p className="help">
        <button type="button" className="btn btn-primary" onClick={() => onDialog('add')}>
          Add a member
        </button>
      </p>
    </section>
  )
}

// TokensOfBase is the list of the live tokens restricted to the base alone.
function TokensOfBase({ slug, list, offered, onDialog }) {
  return (
    <section aria-labelledby="base-tokens-title">
      <h2 id="base-tokens-title">Tokens of the base</h2>
      {list.length === 0 && <p className="state">No token is restricted to this base alone.</p>}
      {list.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">For</th>
                <th scope="col">Scopes</th>
                <th scope="col">Made</th>
                <th scope="col">Last used</th>
              </tr>
            </thead>
            <tbody>
              {list.map((token) => (
                <tr key={token.id}>
                  <td>{token.name}</td>
                  <td className="mono">{token.user_login ?? 'the installation'}</td>
                  <td>{(token.scopes ?? []).join(', ')}</td>
                  <td>
                    <When at={token.created_at} />
                  </td>
                  <td>
                    <When at={token.last_used_at} none="never" />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="help">A token is revoked by its own account, and by an administrator on Tokens: nobody revokes one from here.</p>
      {offered.length === 0 && <p className="help">No member is at read or at write: a token is made for them alone, never for an owner.</p>}
      {offered.length > 0 && (
        <p className="help">
          <button type="button" className="btn btn-primary" onClick={() => onDialog('token')}>
            Token for a member
          </button>
        </p>
      )}
    </section>
  )
}

// BaseList is /base: the bases the session owns, a row each.
function BaseList({ me, note }) {
  const q = useRead('/api/admin/bundles')
  const mine = ownedBases(me, q.data)
  const none = (me.bases || []).length === 0
  return (
    <View title="Bases">
      <p className="lede">The bases you own: who is in them and at what level, their record, the tokens restricted to them.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      {note && <Alert tone="info">{note}</Alert>}
      {q.error && (
        <Failure error={q.error} onRetry={q.reload}>
          <p>The bases were not read.</p>
        </Failure>
      )}
      {!q.error && !q.data && <Loading what="the bases" />}
      {q.data && mine.length === 0 && (
        <p className="state">
          {isAdmin(me) ? (
            <>
              No base yet. <Link to="/tokens">New bundle</Link> is the way in.
            </>
          ) : none ? (
            NO_BASE
          ) : (
            'You own no base yet: an administrator gives owner.'
          )}
        </p>
      )}
      {q.data && mine.length > 0 && <BaseTable mine={mine} />}
    </View>
  )
}

// BaseTable is the list's rows: a base, its title, its description, its count.
function BaseTable({ mine }) {
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Base</th>
            <th scope="col">Title</th>
            <th scope="col">Description</th>
            <th scope="col">Concepts</th>
          </tr>
        </thead>
        <tbody>
          {mine.map((row) => (
            <tr key={row.slug}>
              <td className="mono">
                <Link to={`/base/${enc(row.slug)}`}>{row.slug}</Link>
              </td>
              <td>{row.title}</td>
              <td>{row.description || <span className="muted">—</span>}</td>
              <td className="num">{typeof row.concepts === 'number' ? row.concepts.toLocaleString('en-US') : '—'}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

// BaseRecord is /base/<slug>: one base under the session's hand.
function BaseRecord({ me, slug, onDeleted, onOpen }) {
  const members = useRead(`/api/admin/bundles/${enc(slug)}/members`)
  const tokens = useRead(`/api/admin/bundles/${enc(slug)}/tokens`)
  const listing = useRead('/api/admin/bundles')
  const [note, setNote] = useState(null)
  // dialog: 'record' | 'add' | 'token' | 'delete' | { kind: 'level' | 'remove', member }
  const [dialog, setDialog] = useState(null)
  const [minted, setMinted] = useState(null)
  useEffect(() => {
    onOpen()
  }, [])
  const row = (Array.isArray(listing.data) ? listing.data : []).find((base) => base.slug === slug)
  const list = Array.isArray(members.data?.members) ? members.data.members : []
  const offered = membersToToken(list)
  const refresh = () => {
    members.reload()
    tokens.reload()
    listing.reload()
  }
  // done closes a dialog with its news, and the base is read again.
  function done(news) {
    setDialog(null)
    setNote(news)
    refresh()
  }
  const open = typeof dialog === 'object' && dialog ? dialog : null

  return (
    <View title={`Bases · ${slug}`}>
      <p className="lede">The members of the base and their levels, its record, the tokens restricted to it — an owner’s hand, or an administrator’s.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="help">
        <Link to="/base">All bases</Link>
      </p>
      {note && <Alert tone="info">{note}</Alert>}
      {members.error && (
        <Failure error={members.error} onRetry={refresh}>
          <p>The members were not read.</p>
        </Failure>
      )}
      {tokens.error && (
        <Failure error={tokens.error} onRetry={tokens.reload}>
          <p>The tokens of the base were not read.</p>
        </Failure>
      )}
      {!members.error && !members.data && <Loading what={`the members of ${slug}`} />}
      {members.data && <HandOfBase me={me} slug={slug} row={row} list={list} tokens={Array.isArray(tokens.data?.tokens) ? tokens.data.tokens : []} offered={offered} onDialog={setDialog} />}
      {dialog === 'record' && <RecordDialog slug={slug} row={row} onDone={done} onClose={() => setDialog(null)} />}
      {dialog === 'add' && <AddMemberDialog me={me} slug={slug} members={list} onDone={done} onClose={() => setDialog(null)} />}
      {dialog === 'token' && <TokenDialog slug={slug} members={list} onMinted={setMinted} onClose={() => setDialog(null)} />}
      {dialog === 'delete' && (
        <DeleteDialog
          me={me}
          slug={slug}
          onDone={() => {
            setDialog(null)
            sessionChanged()
            onDeleted(`${slug} is deleted, with everything in it.`)
          }}
          onClose={() => setDialog(null)}
        />
      )}
      {open && dialog.kind === 'level' && <LevelDialog me={me} slug={slug} member={open.member} onDone={done} onClose={() => setDialog(null)} />}
      {open && dialog.kind === 'remove' && <RemoveDialog slug={slug} member={open.member} onDone={done} onClose={() => setDialog(null)} />}
      {minted && (
        <Minted
          minted={minted}
          slug={slug}
          onClose={() => {
            setMinted(null)
            setDialog(null)
            refresh()
          }}
        />
      )}
    </View>
  )
}

// HandOfBase is the base read: its record, its members, its tokens and its
// life — each under the session's hand.
function HandOfBase({ me, slug, row, list, tokens, offered, onDialog }) {
  return (
    <>
      <section aria-labelledby="base-record-heading">
        <h2 id="base-record-heading">{row?.title ?? slug}</h2>
        <p>{row?.description || <span className="muted">No description.</span>}</p>
        <p className="help">
          The base is <span className="mono">{slug}</span>.{' '}
          <button type="button" className="btn btn-quiet btn-sm" onClick={() => onDialog('record')}>
            The record
          </button>
        </p>
      </section>
      <Members me={me} slug={slug} list={list} onDialog={onDialog} />
      <TokensOfBase slug={slug} list={tokens} offered={offered} onDialog={onDialog} />
      <section aria-labelledby="base-life-title">
        <h2 id="base-life-title">The life of the base</h2>
        <p className="help">
          <button type="button" className="btn btn-danger" onClick={() => onDialog('delete')}>
            Delete this base
          </button>
        </p>
      </section>
    </>
  )
}

// Bases is the screen: the bases the session owns, then one base's. A base
// the session is not given is never asked; below `owner` the sentence says
// who the hand is, and — the base being the session's to read — the page
// offers the way onward: its catalogue, which is what a reader came for.
export default function Bases({ route, me }) {
  const navigate = useContext(NavContext)
  const [note, setNote] = useState(null)
  const rest = route.slice('/base'.length).replace(/^\//, '')
  const slug = rest ? rest.split('/')[0] : ''
  if (!slug) return <BaseList me={me} note={note} />
  const name = decodeURIComponent(slug)
  const given = levelOn(me, name) !== null
  const line = levelOn(me, name) === null ? notGiven(name) : refused(me, name, 'owner', 'memory', 'the members, the record and the tokens of a base', 'an owner’s and an administrator’s')
  if (line)
    return (
      <View title={`Bases · ${name}`}>
        {/* The order of every screen: the heading, its sentence, the switcher. */}
        <p className="lede" role="status">
          {line}
        </p>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state">
          {given && (
            <>
              <Link to={`/browse/${enc(name)}`}>The catalogue of {name}</Link> has its concepts.{' '}
            </>
          )}
          <Link to="/base">All bases</Link>.
        </p>
      </View>
    )
  return (
    <BaseRecord
      key={slug}
      me={me}
      slug={name}
      onOpen={() => setNote(null)}
      onDeleted={(news) => {
        setNote(news)
        navigate('/base')
      }}
    />
  )
}
