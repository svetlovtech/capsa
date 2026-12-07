import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Alert, Dialog, Failure, Loading, Panes, View } from './ui.jsx'
import './browse.css'
import './tokens.css'

// Tokens and bundles. A token is an agent's bearer — with the login, never a
// person's way in — minted once and revoked behind one question; a bundle is
// made here and deleted behind one question. This is the owner's desk.
//
// What is asked: /api/admin/tokens and /api/admin/bundles, once a mount and
// on a refresh — two routes, each one request, each a whole list. A minted
// token's plaintext lives in one dialog's memory alone: it is dropped when
// the dialog closes, it cannot be opened again, and nothing of it — no
// token, no session id — reaches a storage of the browser.

// The three scopes in the order the form lists them, each with what it
// opens — the words of the store's constants.
const SCOPES = [
  { name: 'read', help: 'memory_search, memory_get, memory_list' },
  { name: 'write', help: 'memory_put, memory_remember, memory_deprecate' },
  { name: 'admin', help: 'the admin API: tokens, bundles, logs' },
]

// The presets above the scopes: the least scope a token needs is one choice,
// and the checkboxes follow it. A checkbox set by hand leaves the choice — the
// preset is read back from the checkboxes, and any other set is «custom».
const PRESETS = [
  { name: 'reads only', scopes: ['read'] },
  { name: 'reads and writes', scopes: ['read', 'write'] },
  { name: 'custom', scopes: null },
]

const enc = encodeURIComponent

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')

// ordered is a token's scopes in the form's order: the API keeps them sorted
// by name, and a row reads as the form it was minted from.
function ordered(scopes) {
  const known = SCOPES.map((s) => s.name)
  return [...(scopes ?? [])].sort((a, b) => (known.includes(a) ? known.indexOf(a) : SCOPES.length) - (known.includes(b) ? known.indexOf(b) : SCOPES.length))
}

// when is a time of the API as a line of a table: ISO, UTC, to the minute.
function when(t) {
  const d = new Date(t)
  return t && !Number.isNaN(d.getTime()) ? d.toISOString().slice(0, 16).replace('T', ' ') + ' UTC' : '—'
}

// age is how long ago a time was, in words, to the larger unit.
function age(t) {
  const ms = Date.now() - new Date(t).getTime()
  if (!t || !Number.isFinite(ms) || ms < 45000) return 'just now'
  for (const [size, name] of [
    [86400000, 'day'],
    [3600000, 'hour'],
    [60000, 'minute'],
  ]) {
    if (ms >= size) {
      const n = Math.round(ms / size)
      return `${n} ${name}${n === 1 ? '' : 's'} ago`
    }
  }
  return 'just now'
}

// LastUsed is «never» for a token no request carried, and the time with its
// age for one some request did.
function LastUsed({ at }) {
  if (!at) return <span className="muted">never</span>
  return (
    <>
      {when(at)} <span className="muted">{age(at)}</span>
    </>
  )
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

// Minted is the one dialog that shows a token's plaintext. It cannot be
// opened again: the plaintext is this dialog's prop, and the screen drops it
// the moment the dialog closes. The field takes the focus, its token selected
// whole — a copy is one keystroke, and Enter on a close button would end the
// only showing of the secret.
function Minted({ minted, slugs, onClose }) {
  const [note, setNote] = useState('')
  const field = useRef(null)
  const bundles = minted.bundles ?? []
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
        <label htmlFor="tokens-minted">Token</label>
        <input
          ref={field}
          id="tokens-minted"
          className="mono secret"
          type="text"
          readOnly
          value={minted.token}
          autoComplete="off"
          spellCheck={false}
          aria-describedby="tokens-minted-note"
          onFocus={(e) => e.currentTarget.select()}
        />
        <p className="help" id="tokens-minted-note" role="status">
          {note}
        </p>
      </div>
      <p className="help">
        Scopes: {ordered(minted.scopes).join(', ') || 'read'}. Bundles: {bundles.length ? bundles.map((id) => slugs[id] ?? id).join(', ') : 'all'}.
      </p>
    </Dialog>
  )
}

// sameSet is two lists of scopes with the same members.
function sameSet(a, b) {
  return a.length === b.length && b.every((x) => a.includes(x))
}

// MintForm is the old page's form as it was — a name, the three scopes, and
// the bundles the token may touch — with the presets above the scopes. None
// checked means read. A name another token has is said beside the field —
// from this route a 409 is that and nothing else — and the form keeps what
// was typed: another name is one edit away, and no retry would help. The
// alert is the Name field's own: described by it, the field invalid for as
// long as it holds the rejected name, both gone when it is corrected.
function MintForm({ slugs, onMinted, onError }) {
  const [name, setName] = useState('')
  const [checked, setChecked] = useState(['read'])
  const [bundles, setBundles] = useState('')
  const [busy, setBusy] = useState(false)
  const [taken, setTaken] = useState(null)
  const preset = PRESETS.find((p) => p.scopes && sameSet(checked, p.scopes))?.name ?? 'custom'
  const nameTaken = taken !== null && name.trim() === taken

  async function submit(event) {
    event.preventDefault()
    setBusy(true)
    onError(null)
    setTaken(null)
    try {
      const out = await api.post('/api/admin/tokens', {
        name: name.trim(),
        scopes: SCOPES.filter((s) => checked.includes(s.name)).map((s) => s.name),
        bundles: bundles
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
      })
      setName('')
      setBundles('')
      onMinted(out)
    } catch (err) {
      if (err.status === 409) setTaken(name.trim())
      else onError(err, 'The token was not minted.')
    }
    setBusy(false)
  }

  return (
    <form onSubmit={submit}>
      <div className="field">
        <label htmlFor="tokens-name">Name</label>
        <input
          id="tokens-name"
          type="text"
          required
          maxLength={100}
          autoComplete="off"
          value={name}
          aria-invalid={nameTaken || undefined}
          aria-describedby={nameTaken ? 'tokens-name-help tokens-name-taken' : 'tokens-name-help'}
          onChange={(e) => setName(e.target.value)}
        />
        <p className="help" id="tokens-name-help">
          Shown in the audit trail. An agent's name, not a person's.
        </p>
      </div>
      {nameTaken && (
        <div id="tokens-name-taken">
          <Alert tone="warn">
            <p>
              <strong>The name “{taken}” is taken.</strong> Another token has it — choose another name and mint again.
            </p>
          </Alert>
        </div>
      )}
      <fieldset className="fields" aria-describedby="tokens-scopes-help">
        <legend>Scopes</legend>
        {PRESETS.map((p) => (
          <label key={p.name} className="check" title={p.scopes ? p.scopes.join(', ') : 'the scopes as they are checked'}>
            <input type="radio" name="tokens-preset" value={p.name} checked={preset === p.name} onChange={() => p.scopes && setChecked(p.scopes)} />
            {p.name}
          </label>
        ))}
      </fieldset>
      <fieldset className="fields" aria-label="The scopes, one by one" aria-describedby="tokens-scopes-help">
        {SCOPES.map((s) => (
          <label key={s.name} className="check" title={s.help}>
            <input
              type="checkbox"
              checked={checked.includes(s.name)}
              onChange={(e) => setChecked(e.target.checked ? [...checked, s.name] : checked.filter((c) => c !== s.name))}
            />
            {s.name}
          </label>
        ))}
      </fieldset>
      <p className="help" id="tokens-scopes-help">
        None checked means read.
      </p>
      <div className="field">
        <label htmlFor="tokens-bundles">Bundles</label>
        <input
          id="tokens-bundles"
          type="text"
          className="mono"
          autoComplete="off"
          spellCheck={false}
          list="tokens-known-bundles"
          placeholder="kb, repo"
          aria-describedby="tokens-bundles-help"
          value={bundles}
          onChange={(e) => setBundles(e.target.value)}
        />
        <datalist id="tokens-known-bundles">
          {slugs.map((slug) => (
            <option key={slug} value={slug} />
          ))}
        </datalist>
        <p className="help" id="tokens-bundles-help">
          Comma-separated slugs the token may touch; empty means all of them.
        </p>
      </div>
      <button type="submit" className="btn btn-primary" disabled={busy || name.trim() === ''}>
        Mint token
      </button>
    </form>
  )
}

// DeleteBundle is the one destructive mass operation of the console: it asks
// for the bundle's slug to be typed, and the button stays closed until the
// two agree. What is typed is this dialog's alone — it goes with the dialog,
// so a bundle opened next starts from an empty field.
function DeleteBundle({ bundle, busy, error, onClose, onRemove }) {
  const [typed, setTyped] = useState('')
  const field = useRef(null)
  useEffect(() => {
    field.current?.focus()
  }, [])
  const sure = typed.trim() === bundle.slug
  return (
    <Dialog
      title="Delete bundle?"
      onClose={onClose}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose}>
            Keep it
          </button>
          <button type="button" className="btn btn-danger" onClick={onRemove} disabled={busy || !sure}>
            Delete bundle
          </button>
        </>
      }
    >
      <p>
        Delete “{bundle.slug}”? Its {count(bundle.concepts)} concepts, {count(bundle.chunks)} chunks and {count(bundle.episodes_waiting)} waiting
        episodes go with it.
      </p>
      <p className="help">
        The export is the portable copy: <code>capsa export</code> first, <code>capsa import</code> where it is wanted. Episodes do not travel.
      </p>
      <div className="field">
        <label htmlFor="tokens-delete-slug">
          Type the slug to confirm: <span className="mono">{bundle.slug}</span>
        </label>
        <input
          ref={field}
          id="tokens-delete-slug"
          type="text"
          className="mono"
          autoComplete="off"
          spellCheck={false}
          aria-describedby="tokens-delete-slug-note"
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
        />
        <p className="help" id="tokens-delete-slug-note">
          {sure ? 'The slug matches: the button is open.' : 'The button opens when the slug matches.'}
        </p>
      </div>
      {error && (
        <Failure error={error} onRetry={onRemove}>
          {error.status === 404 && <p>The bundle is gone already — another session deleted it. Close this and refresh the table.</p>}
          {error.status === 403 && <p>This sign-in may not delete that bundle. The bundle stays as it is.</p>}
        </Failure>
      )}
    </Dialog>
  )
}

// NewBundle makes an empty bundle; its files come in by `capsa import`.
function NewBundle({ onCreated, onError }) {
  const [slug, setSlug] = useState('')
  const [title, setTitle] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event) {
    event.preventDefault()
    setBusy(true)
    onError(null)
    try {
      await api.post('/api/admin/bundles', { slug: slug.trim(), title: title.trim(), description: '' })
      setSlug('')
      setTitle('')
      onCreated()
    } catch (err) {
      onError(err, 'The bundle was not made.')
    }
    setBusy(false)
  }

  return (
    <form onSubmit={submit}>
      <div className="field">
        <label htmlFor="tokens-slug">Slug</label>
        <input
          id="tokens-slug"
          type="text"
          className="mono"
          required
          autoComplete="off"
          spellCheck={false}
          aria-describedby="tokens-slug-help"
          value={slug}
          onChange={(e) => setSlug(e.target.value)}
        />
        <p className="help" id="tokens-slug-help">
          Lowercase letters, digits and dashes: the bundle's name in every path and token.
        </p>
      </div>
      <div className="field">
        <label htmlFor="tokens-title">Title</label>
        <input id="tokens-title" type="text" value={title} onChange={(e) => setTitle(e.target.value)} />
        <p className="help">Blank means the slug.</p>
      </div>
      <button type="submit" className="btn btn-primary" disabled={busy || slug.trim() === ''}>
        Create bundle
      </button>
    </form>
  )
}

// TokensTable lists the tokens: what each may call and where, when it was
// made and used last, and the revoke behind its question.
function TokensTable({ tokens, slugs, onRevoke }) {
  if (tokens.length === 0) return <p className="state">No tokens yet. Mint one for an agent on the left.</p>
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Prefix</th>
            <th scope="col">Scopes</th>
            <th scope="col">Bundles</th>
            <th scope="col">Created</th>
            <th scope="col">Last used</th>
            <th scope="col">Status</th>
            <th scope="col">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {tokens.map((t) => {
            const ids = t.bundle_ids ?? []
            return (
              <tr key={t.id}>
                <td className="nowrap">{t.name}</td>
                <td className="mono">{t.prefix}</td>
                <td>
                  <span className="chips">
                    {ordered(t.scopes).map((s) => (
                      <span key={s} className="chip" title={SCOPES.find((x) => x.name === s)?.help ?? s}>
                        {s}
                      </span>
                    ))}
                  </span>
                </td>
                <td>
                  {ids.length === 0 ? (
                    <span className="muted">all</span>
                  ) : (
                    <span className="chips">
                      {ids.map((id) => (
                        <span key={id} className="chip" title={slugs[id] ? undefined : 'not among the bundles listed: deleted, or not this sign-in’s to see'}>
                          {slugs[id] ?? id}
                        </span>
                      ))}
                    </span>
                  )}
                </td>
                <td className="nowrap">{when(t.created_at)}</td>
                <td className="nowrap">
                  <LastUsed at={t.last_used_at} />
                </td>
                <td className="nowrap">
                  {t.revoked_at ? (
                    <>
                      <span className="chip chip-danger">revoked</span> <span className="muted">{when(t.revoked_at)}</span>
                    </>
                  ) : (
                    <span className="chip chip-ok">active</span>
                  )}
                </td>
                <td className="nowrap">
                  {t.revoked_at ? (
                    <span className="muted">—</span>
                  ) : (
                    <button type="button" className="btn btn-quiet btn-sm" onClick={() => onRevoke(t)} aria-label={`Revoke ${t.name}`}>
                      Revoke
                    </button>
                  )}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

// BundlesTable lists the bundles with their counts: the concepts, the chunks
// (indexed of all) and the episodes waiting in the queue.
function BundlesTable({ bundles, onDelete }) {
  if (bundles.length === 0) return <p className="state">No bundle yet. Create one on the left, or import a directory with `capsa import`.</p>
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Slug</th>
            <th scope="col">Title</th>
            <th scope="col" className="num">
              Concepts
            </th>
            <th scope="col" className="num">
              Chunks indexed
            </th>
            <th scope="col" className="num">
              Episodes waiting
            </th>
            <th scope="col">Created</th>
            <th scope="col">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {bundles.map((b) => (
            <tr key={b.id}>
              <td className="nowrap">
                <Link to={`/browse/${enc(b.slug)}`} className="mono">
                  {b.slug}
                </Link>
              </td>
              <td>{b.title}</td>
              <td className="num">{count(b.concepts)}</td>
              <td className="num">
                {count(b.indexed)} <span className="muted">of {count(b.chunks)}</span>
              </td>
              <td className="num">{b.episodes_waiting > 0 ? <span className="chip chip-warn">{count(b.episodes_waiting)}</span> : '0'}</td>
              <td className="nowrap">{when(b.created_at)}</td>
              <td className="nowrap">
                <button type="button" className="btn btn-quiet btn-sm" onClick={() => onDelete(b)} aria-label={`Delete ${b.slug}`}>
                  Delete
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export default function TokensScreen() {
  const [tokens, setTokens] = useState(null)
  const [bundles, setBundles] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  const [minted, setMinted] = useState(null)
  const [revoking, setRevoking] = useState(null)
  const [deleting, setDeleting] = useState(null)
  const [actionError, setActionError] = useState(null)
  const [busy, setBusy] = useState(false)

  // useLists is two reads a refresh; key is what reads again.
  const key = tick
  useEffect(() => {
    let live = true
    api.get('/api/admin/tokens').then(
      (d) => live && setTokens(d?.tokens ?? []),
      (e) => live && setError(e),
    )
    api.get('/api/admin/bundles').then(
      (d) => live && setBundles(Array.isArray(d) ? d : []),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [key])

  const slugs = {}
  for (const b of bundles ?? []) slugs[b.id] = b.slug
  const slugList = (bundles ?? []).map((b) => b.slug).sort()

  const refresh = useCallback(() => setTick((n) => n + 1), [])

  async function revoke() {
    setBusy(true)
    setActionError(null)
    try {
      await api.del(`/api/admin/tokens/${enc(revoking.id)}`)
      setRevoking(null)
      refresh()
    } catch (err) {
      setActionError(err)
    }
    setBusy(false)
  }

  async function remove() {
    setBusy(true)
    setActionError(null)
    try {
      await api.del(`/api/admin/bundles/${enc(deleting.slug)}`)
      setDeleting(null)
      refresh()
    } catch (err) {
      setActionError(err)
    }
    setBusy(false)
  }

  const fail = (err) => setError(err)
  const pending = tokens === null || bundles === null

  return (
    <View title="Tokens">
      <p className="lede">
        Bearer tokens for agents: the plaintext is shown once, at its minting. The bundles with what each holds. Nothing of a token stays in this
        browser.
      </p>
      <div className="state-actions">
        <button type="button" className="btn btn-quiet" onClick={refresh}>
          {icon('refresh')}Refresh
        </button>
      </div>
      {error && <Failure error={error} onRetry={() => (pending ? refresh() : setError(null))} />}
      {pending && !error && <Loading what="the tokens and the bundles" />}
      {!pending && (
        <Panes
          aside={
            <>
              <h2>Mint a token</h2>
              <p className="help">Scopes say what the token may call; bundles say where.</p>
              <MintForm
                slugs={slugList}
                onMinted={(out) => {
                  setMinted(out)
                  refresh()
                }}
                onError={fail}
              />
              <h2>New bundle</h2>
              <NewBundle onCreated={refresh} onError={fail} />
              <h2>The portable copy</h2>
              <p className="help">
                The files are what travels: <code>capsa export</code> here, <code>capsa import</code> there. Episodes, tokens and the logs do not
                travel — a bundle deleted here takes its waiting notes with it.
              </p>
            </>
          }
        >
          <h2>Tokens</h2>
          <TokensTable tokens={tokens} slugs={slugs} onRevoke={(t) => (setActionError(null), setRevoking(t))} />
          <h2>Bundles</h2>
          <BundlesTable bundles={bundles} onDelete={(b) => (setActionError(null), setDeleting(b))} />
        </Panes>
      )}
      {minted && <Minted minted={minted} slugs={slugs} onClose={() => setMinted(null)} />}
      {revoking && (
        <Dialog
          title="Revoke token?"
          onClose={() => setRevoking(null)}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => setRevoking(null)} autoFocus>
                Keep it
              </button>
              <button type="button" className="btn btn-danger" onClick={revoke} disabled={busy}>
                Revoke token
              </button>
            </>
          }
        >
          <p>
            Revoke “{revoking.name}”? The agents using it stop working at once: from now on capsa answers 403 to it. The token’s row stays,
            marked revoked, and its audit rows stay.
          </p>
          {actionError && (
            <Failure error={actionError} onRetry={revoke}>
              {actionError.status === 404 && <p>The token is not there anymore. Close this and refresh the table.</p>}
            </Failure>
          )}
        </Dialog>
      )}
      {deleting && (
        <DeleteBundle key={deleting.id} bundle={deleting} busy={busy} error={actionError} onClose={() => setDeleting(null)} onRemove={remove} />
      )}
    </View>
  )
}
