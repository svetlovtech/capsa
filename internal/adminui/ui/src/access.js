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

// given lists the bases a session is given — null for an administrator, whose
// every base is theirs.
export const given = (me) => (isAdmin(me) ? null : (me?.bases || []).map((base) => base.slug))

// ADMINISTRATION is the rail's group a user is never shown: its screens are
// the installation's (DESIGN.md, «The navigation»).
const ADMINISTRATION = 'Administration'

// sectionsFor is the rail: every section for an administrator, and for a user
// the sections in which they work — never the Administration; and for both, a
// section of a plugin only while /me names the plugin among those that are on
// (docs/plugins.md). The order is the table's.
export function sectionsFor(me, sections, groups) {
  const on = me?.plugins || []
  const live = sections.filter((section) => !section.plugin || on.includes(section.plugin))
  if (isAdmin(me)) return live
  const hidden = new Set(groups.filter((group) => group.label === ADMINISTRATION).flatMap((group) => group.paths))
  return live.filter((section) => !hidden.has(section.path))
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

// seesNotifications says whether the session's rail names the three screens
// the notification centre leads to — the feed, the journal and the misses
// page (Search) — so every row it shows has its way open. The routes answer
// each session what it may read: an administrator the installation's, a
// member their own calls and the rows of the bases they own.
export function seesNotifications(me, sections, groups) {
  const mine = sectionsFor(me, sections, groups)
  return ['/logs', '/journal', '/search'].every((path) => within(path, mine))
}

// mayUse says whether the session is answered the routes of a screen on a
// base: the level they need, and the tool group they are of — a grant may
// name groups that leave one out, and its route is 403, naming the group.
export const mayUse = (me, slug, level, group) => holds(me, slug, level) && hasGroup(me, slug, group)

const WHO = { read: 'a reader', write: 'a writer', owner: 'an owner' }

// refused is the line a screen says when mayUse is false, and null when it is
// true: what names the screen's routes («the board») and by who does the thing
// for a level below the need.
export function refused(me, slug, level, group, what, by = '') {
  if (mayUse(me, slug, level, group)) return null
  const have = levelOn(me, slug)
  if (have === null) return notGiven(slug)
  if (!hasGroup(me, slug, group))
    return `Your grant on ${slug} names no \`${group}\` group, so ${what} is not answered to you. An owner of the base or an administrator gives the group.`
  return `You are ${WHO[have]} of ${slug}: ${what} is ${by}.`
}

// notGiven is the line of a base the session is not given — the API's 404 on a
// route naming a base — never a failure page.
export const notGiven = (slug) => `${slug} is not given to you, or is no more. An owner of the base or an administrator gives it.`

// GROUPS is the installation's tool groups, in the order of the catalog
// (docs/roles.md, «The tools of a grant»). A grant that names no group has
// every one of them.
export const GROUPS = ['memory', 'tasks', 'lint', 'core', 'literal']

// The tool groups of a grant. hasGroup says whether the session's grant on a
// base gives one, as the door holds it: a grant that names no group gives
// every group of the installation, `memory` is never refused to a grant that
// holds the base — named or not —, and an administrator has every group on
// every base. A base not given gives none.
export function hasGroup(me, slug, group) {
  if (isAdmin(me)) return true
  const grant = (me?.bases || []).find((base) => base.slug === slug)
  return Boolean(grant) && (group === 'memory' || !Array.isArray(grant.groups) || grant.groups.includes(group))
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
