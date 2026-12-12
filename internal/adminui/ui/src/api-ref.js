// The page API reads the OpenAPI document the server answers at /api/openapi.json and draws it:
// a block a group of the routes. These are pure functions, each tested in test/api-ref.test.mjs;
// the page (api.jsx) draws what they return. Nothing of the document is bundled — the page loads
// it at run time, so what it shows is what the server serves.

// ANY is said of a route that stands behind no scope: every active token calls it.
export const ANY = 'any'

// HTTP_METHODS is what a path item holds as an operation; `parameters`, `summary` and the rest are not.
const HTTP_METHODS = ['get', 'put', 'post', 'patch', 'delete', 'head', 'options']

// scopeOf is the scope a route stands behind — read, write, admin — or «any» where the document names none.
export const scopeOf = (op) => op['x-scope'] || ANY

// groupDocument is the document's operations by group, in the order of the document's tags and in
// each the order of its paths — the page reads as the document does. A tag met first in a path is
// added at the end.
export function groupDocument(doc) {
  const groups = new Map()
  for (const tag of doc.tags || []) groups.set(tag.name, { tag: tag.name, operations: [] })
  for (const [path, item] of Object.entries(doc.paths || {})) {
    for (const method of HTTP_METHODS) {
      const op = item[method]
      if (!op) continue
      const tag = (op.tags && op.tags[0]) || 'other'
      if (!groups.has(tag)) groups.set(tag, { tag, operations: [] })
      groups.get(tag).operations.push({ ...op, method: method.toUpperCase(), path })
    }
  }
  return [...groups.values()]
}

// filterGroups keeps the routes whose path or summary holds every word of the query, in any case;
// a group left with none is not drawn. An empty query is every route.
export function filterGroups(groups, query) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return groups
  const keep = (op) => {
    const text = `${op.path} ${op.summary || ''}`.toLowerCase()
    return words.every((w) => text.includes(w))
  }
  return groups
    .map((g) => ({ ...g, operations: g.operations.filter(keep) }))
    .filter((g) => g.operations.length > 0)
}

// adminDoor is where a call from the console goes: the door that reads a session's cookie. The
// document's paths are /api/v1's, and /api/v1 reads a bearer alone — so the page writes each route
// under /api/admin, as the console's own screens do. A route of /api/v1 alone has no twin there,
// and the door answers 405 as it is.
export function adminDoor(path) {
  return path.replace(/^\/api\/v1(?=\/)/, '/api/admin')
}

// ApiRefError is what the page refuses before a call is sent: a parameter the path needs, a body
// that is not JSON. detail is shown as it is.
export class ApiRefError extends Error {
  constructor(detail) {
    super(detail)
    this.detail = detail
  }
}

// requestOf is the call «Try it» sends: the method; the URL under the admin door, its path
// parameters filled — a segment encoded apart, so a concept's path keeps its slashes — and the
// query parameters that were given a value; the body where the route takes one. values is keyed by
// a parameter's name, the body under `body`.
export function requestOf(op, values = {}) {
  const params = op.parameters || []
  let url = adminDoor(op.path)
  for (const p of params.filter((x) => x.in === 'path')) {
    const value = String(values[p.name] ?? '')
    if (value === '') throw new ApiRefError(`${p.name} is empty: the path needs it.`)
    const encoded = value.split('/').map(encodeURIComponent).join('/')
    url = url.split(`{${p.name}}`).join(encoded)
  }
  const filled = params.filter((p) => p.in === 'query' && values[p.name] !== undefined && values[p.name] !== '')
  const search = new URLSearchParams(filled.map((p) => [p.name, values[p.name]])).toString()
  return { method: op.method, url: search ? `${url}?${search}` : url, body: bodyOf(op, values.body) }
}

// bodyOf is the text of a call's body: undefined where the route takes none; the text as typed
// where it takes one — JSON, or nothing sent.
function bodyOf(op, text) {
  if (!op.requestBody) return undefined
  if (text === undefined || text.trim() === '') {
    if (op.requestBody.required) throw new ApiRefError('The body is empty: the route takes one.')
    return undefined
  }
  try {
    JSON.parse(text)
  } catch {
    throw new ApiRefError('The body is not JSON.')
  }
  return text
}

// answerView is what the page shows of an answer: its status, its content type and its body — a
// JSON body prettified, anything else as it came.
export function answerView(res) {
  const type = (res.contentType || '').split(';')[0]
  let body = res.text
  if (type === 'application/json' && res.text) {
    try {
      body = JSON.stringify(JSON.parse(res.text), null, 2)
    } catch {
      // Said JSON and not JSON: shown as it came.
    }
  }
  return { status: res.status, type, body }
}

// writes says whether a route writes or deletes — anything but a GET: the page asks before it is sent.
export const writes = (method) => method !== 'GET'

// confirmLine is the dialog's one line: the method and the path as they will be sent.
export const confirmLine = (request) => `${request.method} ${request.url}`

// asksSlug says whether a route asks for the base's slug typed before its call: where the document
// marks the operation `x-confirm: slug`.
export const asksSlug = (op) => op['x-confirm'] === 'slug'

// typeLabel names a schema's type as the document writes it: one, a list joined, an item's with its
// brackets.
export function typeLabel(schema) {
  if (!schema) return 'any'
  if (schema.anyOf) return schema.anyOf.map(typeLabel).join(' | ')
  if (Array.isArray(schema.type)) return schema.type.join(' | ')
  if (schema.type === 'array') return schema.items ? `${typeLabel(schema.items)}[]` : 'array'
  return schema.type || 'object'
}

// fieldsOf is the properties of a body's or of an answer's schema — a name, its type and what the
// document says of it — in the document's order; a list answers with its rows' properties. A
// schema with no properties of its own is an empty list.
export function fieldsOf(schema) {
  const of = (s) =>
    s && s.properties
      ? Object.entries(s.properties).map(([name, p]) => ({ name, type: typeLabel(p), description: p.description || '' }))
      : []
  const own = of(schema)
  if (own.length > 0) return own
  return schema && Array.isArray(schema.type) ? schema.type.flatMap((t) => (t === 'array' && schema.items ? of(schema.items) : [])) : []
}

// answersOf is the answers the document names for a route — the status, what it says of it and its
// schema — and the line it says of every error.
export function answersOf(op) {
  const entries = Object.entries(op.responses || {})
  return {
    ok: entries.filter(([status]) => status !== 'default').map(([status, r]) => ({ status, description: r.description || '', schema: contentSchema(r) })),
    errors: (op.responses && op.responses.default && op.responses.default.description) || '',
  }
}

// contentSchema is the JSON schema of an answer's or of a body's content, where it names one.
export const contentSchema = (r) => r.content && r.content['application/json'] && r.content['application/json'].schema
