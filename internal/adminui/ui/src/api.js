// Every request to the admin API: same-origin, carrying the session's cookie,
// the API's {detail} read on an error. A 401 on any route ends the session —
// the shell returns to the form. Nothing sensitive is kept in the browser: no
// token, no session id and no query ever reaches a storage or a URL.

let sessionEnded = () => {}
let sessionRefused = () => {}

// onUnauthorized names what a 401 does while a session is open.
export function onUnauthorized(fn) {
  sessionEnded = fn
}

// onForbidden names what a 403 and a 404 do while a session is open: the
// session is read again, so a grant or a role that moved is drawn at once — a
// base the session is not given is answered 404, as an unknown one. The page
// that was refused still shows the refusal in its own line.
export function onForbidden(fn) {
  sessionRefused = fn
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
async function request(method, url, body, { session = true } = {}) {
  let res
  try {
    res = await fetch(url, {
      method,
      credentials: 'same-origin',
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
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
  if (res.status === 401 && session) sessionEnded()
  if ((res.status === 403 || res.status === 404) && session) sessionRefused(res)
  throw new ApiError(res.status, detailOf(data, res.status), res.headers.get('Retry-After'))
}

// sessionChanged asks for the session's read again after a write that can move
// it — a base the session owned is deleted: the rail is drawn again, and a
// member whose last base went is signed out by the 401 of that read.
export function sessionChanged() {
  sessionRefused(null)
}

export const api = {
  get: (url) => request('GET', url),
  put: (url, body) => request('PUT', url, body),
  patch: (url, body) => request('PATCH', url, body),
  post: (url, body, options) => request('POST', url, body, options),
  del: (url) => request('DELETE', url),
}

// raw sends one call of the API page's «Try it» and answers it as it came —
// the status, the content type and the text — for the page to show. The
// fetch is the request's: same-origin, the session's cookie. A 401 ends the
// session as on every route; a network failure is the request's own answer.
export async function raw(method, url, body) {
  let res
  try {
    res = await fetch(url, {
      method,
      credentials: 'same-origin',
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body,
    })
  } catch {
    throw new ApiError(0, detailOf(null, 0))
  }
  const text = await res.text()
  if (res.status === 401) sessionEnded()
  return { status: res.status, contentType: res.headers.get('Content-Type'), text }
}

// probe sends one GET and answers what its headers say — the status, the
// content type and the length — keeping no body: one that answered is
// released unread, and one that refused is read for its detail, answered as
// error, an ApiError. The session is told as on every route: a 401 ends it,
// and a 403 or a 404 reads it again — told before the refusal's body is read,
// for one that broke off is no reason to keep a session the server ended.
export async function probe(url) {
  let res
  try {
    res = await fetch(url, { credentials: 'same-origin' })
  } catch {
    throw new ApiError(0, detailOf(null, 0))
  }
  if (res.status === 401) sessionEnded()
  if (res.status === 403 || res.status === 404) sessionRefused(res)
  let data = null
  if (res.ok) {
    try {
      await res.body?.cancel()
    } catch {
      // The bytes are the door's to release.
    }
  } else {
    let text
    try {
      text = await res.text()
    } catch {
      // The answer broke off before its detail could be read.
      throw new ApiError(0, detailOf(null, 0))
    }
    try {
      data = JSON.parse(text)
    } catch {
      // An answer that is not JSON: its status says what it is.
    }
  }
  return {
    ok: res.ok,
    status: res.status,
    type: res.headers.get('Content-Type'),
    length: res.headers.get('Content-Length'),
    error: res.ok ? null : new ApiError(res.status, detailOf(data, res.status), res.headers.get('Retry-After')),
  }
}
