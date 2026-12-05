// Every request to the admin API: same-origin, carrying the session's cookie,
// the API's {detail} read on an error. A 401 on any route ends the session —
// the shell returns to the form. Nothing sensitive is kept in the browser: no
// token, no session id and no query ever reaches a storage or a URL.

let sessionEnded = () => {}
let bearer = ''

// Bearer-only installations keep the credential in this page's memory.
export function setBearer(token) {
  bearer = token
}

// onUnauthorized names what a 401 does while a session is open.
export function onUnauthorized(fn) {
  sessionEnded = fn
}

export class ApiError extends Error {
  constructor(status, detail, retryAfter = null) {
    super(detail)
    this.status = status
    this.detail = detail
    this.retryAfter = retryAfter
  }
}

function detailOf(data, status) {
  if (data && typeof data.detail === 'string') return data.detail
  if (status === 0) return 'The server may be down, or the tunnel closed.'
  return `HTTP ${status}.`
}

// request sends one call. session: false is the login's own — its 401 is an
// answer to show, not the end of a session.
async function request(method, url, body, { session = true, token = bearer } = {}) {
  const headers = {}
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (token && url.startsWith('/api/admin/')) headers.Authorization = 'Bearer ' + token
  let res
  try {
    res = await fetch(url, {
      method,
      credentials: 'same-origin',
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, detailOf(null, 0))
  }
  const text = await res.text()
  let data = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      // An answer that is not JSON: its status says what it is.
    }
  }
  if (res.ok) return data
  if (res.status === 401 && session && token === bearer) sessionEnded()
  throw new ApiError(res.status, detailOf(data, res.status), res.headers.get('Retry-After'))
}

export const api = {
  get: (url, options) => request('GET', url, undefined, options),
  delete: (url) => request('DELETE', url),
  put: (url, body) => request('PUT', url, body),
  post: (url, body, options) => request('POST', url, body, options),
}
