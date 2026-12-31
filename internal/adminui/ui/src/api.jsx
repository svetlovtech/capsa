import { Fragment, useEffect, useState } from 'react'
import { adminDoor, answersOf, answerView, asksSlug, confirmLine, fieldsOf, filterGroups, groupDocument, requestOf, scopeOf, writes } from './api-ref.js'
import { api, raw } from './api.js'
import { icon } from './icons.jsx'
import { Alert, Dialog, Failure, Reading, View } from './ui.jsx'
import './api.css'

// The API page: the OpenAPI document of /api/v1 as this server answers it, loaded at run time
// (/api/openapi.json — nothing of it is bundled), a block a group of the routes. Each block is a
// route: the method, the path, its summary, the scope it stands behind, its parameters, the schema
// of its body and of its answers. «Try it» sends the call with the session's cookie to the admin
// door — /api/v1 reads a bearer alone (api-ref.js) — and shows the answer as it came. A write or a
// delete asks first in the dialog, naming the method and the path; the safe answer is focused. An
// error of the gate is an answer like another: shown with its status, never hidden.

const PART = 'application/json'

// Fields draws the properties of a body's or of an answer's schema, as the document names them.
function Fields({ title, schema }) {
  const fields = fieldsOf(schema)
  if (fields.length === 0) return null
  return (
    <>
      <h4 className="api-part">{title}</h4>
      <dl className="api-fields">
        {fields.map((f) => (
          <Fragment key={f.name}>
            <dt>
              <span className="mono">{f.name}</span>
              <span className="api-type">{f.type}</span>
            </dt>
            <dd>{f.description}</dd>
          </Fragment>
        ))}
      </dl>
    </>
  )
}

// Param is one parameter's field of «Try it»: a path's or a query's, typed as a string.
function Param({ param, value, onChange }) {
  const id = `try-${param.in}-${param.name}`
  return (
    <p className="field api-param">
      <label htmlFor={id}>
        <span className="mono">{param.name}</span>
        <span className="api-type">
          {param.in}
          {param.required ? ', required' : ''}
        </span>
      </label>
      <input id={id} value={value} onChange={(e) => onChange(param.name, e.target.value)} placeholder={param.description || param.name} />
    </p>
  )
}

// Operation is one route's block. asking is the request a write or a delete waits for in the
// dialog; typed is the slug that dialog asks for where the document says so.
function Operation({ op }) {
  const [open, setOpen] = useState(false)
  const [values, setValues] = useState({})
  const [asking, setAsking] = useState(null)
  const [typed, setTyped] = useState('')
  const [answer, setAnswer] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const params = op.parameters || []
  const body = op.requestBody && op.requestBody.content && op.requestBody.content[PART]
  const { ok, errors } = answersOf(op)
  const slugAsked = asksSlug(op) ? values.slug || '' : ''
  const set = (name, value) => setValues((v) => ({ ...v, [name]: value }))

  async function send(request) {
    setBusy(true)
    try {
      setAnswer(answerView(await raw(request.method, request.url, request.body)))
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  // tryIt makes the request and sends it — at once for a read, after the dialog for a write.
  function tryIt() {
    setError(null)
    setAnswer(null)
    let request
    try {
      request = requestOf(op, values)
    } catch (err) {
      setError(err)
      return
    }
    if (writes(op.method)) {
      setTyped('')
      setAsking(request)
      return
    }
    send(request)
  }

  function confirm() {
    const request = asking
    setAsking(null)
    send(request)
  }

  const bodyId = `body-${op.operationId}`
  return (
    <article className="api-op" aria-labelledby={`op-${op.operationId}`}>
      <h3 id={`op-${op.operationId}`} className="api-op-title">
        <span className={`api-method method-${op.method.toLowerCase()}`}>{op.method}</span>
        <span className="mono api-path">{op.path}</span>
      </h3>
      <p className="api-summary">
        {op.summary} <span className="chip">scope: {scopeOf(op)}</span>
      </p>
      {params.length > 0 && (
        <dl className="api-fields">
          <dt className="api-part">Parameters</dt>
          {params.map((p) => (
            <Fragment key={`${p.in}-${p.name}`}>
              <dt>
                <span className="mono">{p.name}</span>
                <span className="api-type">
                  {p.in} · {p.schema && p.schema.type}
                  {p.required ? ' · required' : ''}
                </span>
              </dt>
              <dd>{p.description}</dd>
            </Fragment>
          ))}
        </dl>
      )}
      <Fields title="Body" schema={body && body.schema} />
      {ok.map((a) => (
        <Fields key={a.status} title={`Answer ${a.status} — ${a.description}`} schema={a.schema} />
      ))}
      {errors && <p className="help">{errors}</p>}
      <button type="button" className="btn btn-quiet btn-sm" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? 'Hide the call' : 'Try it'}
      </button>
      {open && (
        <div className="api-try">
          {params.map((p) => (
            <Param key={`${p.in}-${p.name}`} param={p} value={values[p.name] || ''} onChange={set} />
          ))}
          {body && (
            <p className="field">
              <label htmlFor={bodyId}>
                Body <span className="api-type">JSON</span>
              </label>
              <textarea id={bodyId} className="mono" rows={6} value={values.body || ''} onChange={(e) => set('body', e.target.value)} placeholder="{ }" />
            </p>
          )}
          <p className="help">
            Sent with your session to <span className="mono">{adminDoor(op.path)}</span>
          </p>
          <button type="button" className="btn btn-primary" onClick={tryIt} disabled={busy}>
            {icon('arrow')}Send
          </button>
          {error && <Failure error={error} />}
          {answer && (
            <div className="api-answer" role="status">
              <p className="api-answer-head">
                <strong>{answer.status}</strong>
                {answer.type && <span className="api-type">{answer.type}</span>}
              </p>
              <pre className="mono">{answer.body || '(an empty body)'}</pre>
            </div>
          )}
        </div>
      )}
      {asking && (
        <Dialog
          title="Send the call?"
          onClose={() => setAsking(null)}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => setAsking(null)} autoFocus>
                Do not send
              </button>
              <button type="button" className="btn btn-danger" onClick={confirm} disabled={slugAsked !== '' && typed !== slugAsked}>
                Send
              </button>
            </>
          }
        >
          <p>
            <span className="mono api-path">{confirmLine(asking)}</span>
          </p>
          <p>It goes with your session and is audited under your login.</p>
          {slugAsked !== '' && (
            <p className="field">
              <label htmlFor="confirm-slug">
                Type the bundle&apos;s slug, <span className="mono">{slugAsked}</span>, to confirm
              </label>
              <input id="confirm-slug" autoComplete="off" value={typed} onChange={(e) => setTyped(e.target.value)} />
            </p>
          )}
        </Dialog>
      )}
    </article>
  )
}

export default function ApiScreen() {
  const [doc, setDoc] = useState(null)
  const [error, setError] = useState(null)
  const [query, setQuery] = useState('')
  const [refresh, setRefresh] = useState(0)

  // The document is read once a mount and on a refresh: it is the server's own, never kept here.
  useEffect(() => {
    let live = true
    api
      .get('/api/openapi.json')
      .then(
        (data) => live && setDoc(data),
        (err) => live && setError(err),
      )
    return () => {
      live = false
    }
  }, [refresh])

  const groups = doc ? filterGroups(groupDocument(doc), query) : []
  const routes = groups.reduce((n, g) => n + g.operations.length, 0)
  return (
    <View title="API">
      <p className="lede">
        The HTTP API as this server answers it: the routes of /api/v1 with their parameters and the schema of their bodies and answers. A call from this page goes with your
        session to the admin door.
      </p>
      <p className="field api-filter">
        <label htmlFor="api-filter">Find a route</label>
        <input id="api-filter" type="search" value={query} placeholder="A word of the path or of the summary" onChange={(e) => setQuery(e.target.value)} />
      </p>
      {error && <Failure error={error} onRetry={() => setRefresh(refresh + 1)} />}
      {!doc && !error && <Reading what="the API's document" />}
      {doc && groups.length === 0 && <Alert tone="info">No route&apos;s path or summary holds «{query}».</Alert>}
      {doc && groups.length > 0 && (
        <p className="help">
          {routes} {routes === 1 ? 'route' : 'routes'} in {groups.length} {groups.length === 1 ? 'group' : 'groups'}.
        </p>
      )}
      {doc && groups.length > 1 && (
        <nav className="api-contents" aria-label="The groups of the routes">
          <ul>
            {groups.map((g) => (
              <li key={g.tag}>
                <a href={`#group-${g.tag}`}>
                  {g.tag} <small>{g.operations.length}</small>
                </a>
              </li>
            ))}
          </ul>
        </nav>
      )}
      {doc &&
        groups.map((g) => (
          <section key={g.tag} className="api-group" aria-labelledby={`group-${g.tag}`}>
            <h2 id={`group-${g.tag}`} className="api-group-title">
              {g.tag}
            </h2>
            {g.operations.map((op) => (
              <Operation key={`${op.method}-${op.path}`} op={op} />
            ))}
          </section>
        ))}
    </View>
  )
}
