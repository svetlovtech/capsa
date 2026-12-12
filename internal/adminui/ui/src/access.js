// What a session is shown in the console, read from GET /api/admin/me: the
// login, the role in the installation — `admin` or `user` — and, for a user,
// the bases they are given, each with its level: `read`, `write` or `owner`
// (docs/roles.md). Pure functions over that answer, so the rail, a screen's
// first route and a form's bounds are the same on every page and are tried by
// `npm test`.

export const ADMIN = 'admin'

// LEVELS is the order of the levels: a grant's level stands for every one
// before it — an owner reads and stores, a writer reads.
export const LEVELS = ['read', 'write', 'owner']

// isAdmin: an administrator's session holds every base and every route of the
// installation, whatever bases /me names.
export const isAdmin = (me) => Boolean(me) && me.role === ADMIN

// levelOn is the session's level on a base: an administrator's is `owner` on
// every base — they give that level, so they hold what it holds — and a
// member's is their grant's. null for a base the session is not given.
export function levelOn(me, slug) {
  if (isAdmin(me)) return 'owner'
  const grant = (me?.bases || []).find((base) => base.slug === slug)
  return grant ? grant.level : null
}

// holds says whether the session's level on a base stands for the one asked:
// an administrator holds every level on every base.
export function holds(me, slug, level) {
  const have = levelOn(me, slug)
  return have !== null && LEVELS.indexOf(have) >= LEVELS.indexOf(level)
}

// ownsBases: whether the session owns at least one of the bases named — a
// screen of an owner's stands on one of those.
export function ownsAny(me, slugs) {
  return (slugs || []).some((slug) => holds(me, slug, 'owner'))
}

// ADMINISTRATION is the rail's group a user is never shown: its screens are
// the installation's (DESIGN.md, «The navigation»).
const ADMINISTRATION = 'Administration'

// sectionsFor is the rail: every section for an administrator, and for a user
// the sections in which they work — never the Administration. The order is
// the table's.
export function sectionsFor(me, sections, groups) {
  if (isAdmin(me)) return sections.slice()
  const hidden = new Set(groups.filter((group) => group.label === ADMINISTRATION).flatMap((group) => group.paths))
  return sections.filter((section) => !hidden.has(section.path))
}

// screensOf is a section's screens: its own route alone, or those of its switcher.
export const screensOf = (section) => section.screens || [{ path: section.path }]

// isScreen says whether a route is a screen's own or runs under it
// (/browse/<slug>/<path…>, /map/<slug>).
export const isScreen = (route, path) => route === path || route.startsWith(path + '/')

// within says whether a route is one of the sections named: a section's own
// screen, a screen beside it, or a route under any of them.
export function within(route, sections) {
  return sections.some((section) => screensOf(section).some((screen) => isScreen(route, screen.path)))
}

// firstRoute is where a session starts and where a route they are not shown
// is taken: the first screen of their rail.
export function firstRoute(me, sections, groups) {
  return sectionsFor(me, sections, groups)[0].path
}

// landsOn is the route the console draws for a session: the route itself when
// it is one of their screens; otherwise their first screen — a user who types
// /tokens is taken there, never to a failure. An unknown route stays the
// page's own: the console offers the way home.
export function landsOn(route, me, sections, groups) {
  const mine = sectionsFor(me, sections, groups)
  if (within(route, mine)) return route
  return within(route, sections) ? firstRoute(me, sections, groups) : route
}

// roleInWords names the role in the console's voice, for the rail's foot.
export function roleInWords(me) {
  return isAdmin(me) ? 'administrator' : 'member'
}

// NO_BASE is what a screen with no base says to a user: a bundle is made on Tokens by an administrator, and a
// user is never led to that form (DESIGN.md, «The states»: an empty state names one way forward).
export const NO_BASE = 'No base is given to you yet: an administrator makes one, or an owner of one gives it.'

// memberStatus is the figures of a user's Today, made of what their session is
// answered: their bases, each with its counts (GET /api/admin/bundles), and
// their sums — the two the hero and the health sentence read — where an
// administrator reads the installation's from /status, a route a user is not
// answered. null until the bases are read.
export function memberStatus(bases) {
  if (!Array.isArray(bases)) return null
  const sum = (key) => bases.reduce((n, row) => n + (Number(row[key]) || 0), 0)
  return { member: true, bundles: bases, chunks_total: sum('chunks'), chunks_indexed: sum('indexed') }
}
