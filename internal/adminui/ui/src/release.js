// The release check's answer as the console reads it (/api/admin/update):
// the one link the page makes of it, and the server's throttle. Pure
// functions, run by `npm test` (test/release.test.mjs). The page calls GitHub
// nowhere: a link to a release is the browser's own.

// RELEASES is where a release's page is: an address under it, by https, is
// the link the line makes. Anything else is said and never linked.
const RELEASES = 'https://github.com/svetlovtech/capsa/releases/'

// THE THROTTLE is the server's own: a check asked inside a minute of the last
// one is refused.
const THROTTLE_SECONDS = 60

// releaseURL is the release's page, or null. The address is read as a URL
// first, so what it says after a dot-segment, a backslash or in another case
// is what the browser would open; the page's origin and user are never in it.
export function releaseURL(url) {
  if (typeof url !== 'string') return null
  let at
  try {
    at = new URL(url)
  } catch {
    return null
  }
  return at.href.startsWith(RELEASES) && !at.username && !at.password ? at.href : null
}

// versionOf is a tag as a line says it: the `v` GitHub's tag carries is off.
// A tag that was not read is «a newer release».
export function versionOf(tag) {
  return typeof tag === 'string' && tag ? tag.replace(/^v/, '') : 'a newer release'
}

// shortVersion is the running version as the rail's foot says it: a
// pseudo-version — `0.13.1-0.20261231010327-4b28fd2ff541`, the build of a
// commit no tag names — keeps its release and the first eight of its commit,
// and the whole of it is the element's title. Any other version is as it is.
export function shortVersion(version) {
  const m = typeof version === 'string' && version.match(/^(\d+\.\d+\.\d+)-0\.\d{14}-([0-9a-f]{7,40})$/)
  return m ? `${m[1]}-${m[2].slice(0, 8)}` : version
}

// waitSeconds is Retry-After in whole seconds. Absent or unreadable, it is
// the throttle's minute.
export function waitSeconds(retryAfter) {
  const seconds = Number(retryAfter)
  return Number.isFinite(seconds) && seconds > 0 ? Math.ceil(seconds) : THROTTLE_SECONDS
}

// newsOf says whether the answer carries a newer release: a check that
// ended well and read a greater version.
export function newsOf(update) {
  return Boolean(update && update.state === 'ok' && update.newer)
}
