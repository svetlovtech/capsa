import test from 'node:test'
import assert from 'node:assert/strict'
import {
  FEED_LIMIT,
  JANITOR,
  MISSES_LIMIT,
  WINDOW_DAYS,
  centreOf,
  everyKey,
  expiredLeases,
  failedImports,
  feedURL,
  inWindow,
  isSeen,
  markSeen,
  missReadURL,
  newMisses,
  readAll,
  readJournal,
  seenKey,
  unseen,
} from '../src/notifications-data.js'

// Every login, slug and question below is invented for the test.
const DAY = 86400000
const NOW = Date.parse('2026-12-20T10:00:00Z')
const at = (days) => new Date(NOW - days * DAY).toISOString()

const change = (cursor, days, actor = 'agent', rest = {}) => ({ cursor, at: at(days), kind: 'concept.put', actor, bundle: 'ops', path: 'tasks/a', version: 2, ...rest })
const entry = (seq, days, status = '500', rest = {}) => ({ seq, at: at(days), token_id: 't1', actor: 'agent', kind: 'api', name: 'POST /api/v1/bundles/{slug}/import', bundle: 'ops', status, ms: 9, ...rest })
const miss = (entryId, times) => ({ query: `words ${entryId}`, bundle: 'ops', tool: 'memory_search', mode: 'hybrid', times, results: 0, entry: entryId, last_at: at(1) })

const answers = (rest = {}) => ({ feed: { data: { changes: [], has_more: false } }, journal: { data: { journal: [], has_more: false } }, misses: { data: { rows: [], more: false } }, ...rest })

const memory = () => {
  const rows = new Map()
  return { getItem: (k) => rows.get(k) ?? null, setItem: (k, v) => rows.set(k, String(v)) }
}

test('the window is seven days, and the three reads name their bounds', () => {
  assert.equal(WINDOW_DAYS, 7)
  assert.equal(feedURL(), `/api/admin/changes?newest&limit=${FEED_LIMIT}`)
  assert.match(missReadURL(), new RegExp(`^/api/admin/queries/misses\\?days=7&limit=${MISSES_LIMIT}`))
})

test('the window: a row of eight days ago is out, one of six in; a time that does not parse is out', () => {
  assert.equal(inWindow(at(6), NOW), true)
  assert.equal(inWindow(at(8), NOW), false)
  assert.equal(inWindow('not a time', NOW), false)
  assert.equal(inWindow(at(7), NOW), true)
})

test('the journal is read as its screen reads it: the baseline names the head, then the API rows after the bound', async () => {
  const asked = []
  const get = async (url) => {
    asked.push(url)
    return url === '/api/admin/journal?limit=1' ? { journal: [], next: 5042 } : { journal: [entry(5041, 0)], next: 5042, has_more: false }
  }
  const page = await readJournal(get)
  assert.deepEqual(asked, ['/api/admin/journal?limit=1', '/api/admin/journal?limit=100&since=4942&kind=api'])
  assert.equal(page.journal.length, 1)
})

test('three groups from three answers: an expired lease, a failed import and a new miss', () => {
  const centre = centreOf(
    answers({
      feed: { data: { changes: [change(9, 0.5, JANITOR)], has_more: false }, error: null },
      journal: { data: { journal: [entry(77, 1)], has_more: false }, error: null },
      misses: { data: { rows: [miss(31, 4)], more: false }, error: null },
    }),
    NOW,
  )
  assert.deepEqual(centre.leases.rows, [{ key: 'lease:9', bundle: 'ops', path: 'tasks/a', at: at(0.5), version: 2 }])
  assert.deepEqual(centre.imports.rows, [{ key: 'import:77', bundle: 'ops', at: at(1), status: '500', seq: 77 }])
  assert.equal(centre.misses.rows[0].key, 'miss:31')
  assert.equal(centre.misses.rows[0].times, 4)
  assert.equal(centre.misses.rows[0].words, 'words 31')
  assert.equal(centre.misses.rows[0].row.entry, 31)
  for (const name of ['leases', 'imports', 'misses']) assert.equal(centre[name].more, false, name)
})

test('the window holds each group: a row of eight days ago is out, one of six in', () => {
  const centre = centreOf(
    answers({
      feed: { data: { changes: [change(9, 6, JANITOR), change(8, 8, JANITOR)], has_more: false } },
      journal: { data: { journal: [entry(77, 8), entry(76, 6)], has_more: false } },
      misses: { data: { rows: [], more: false } },
    }),
    NOW,
  )
  assert.deepEqual(centre.leases.rows.map((r) => r.key), ['lease:9'])
  assert.deepEqual(centre.imports.rows.map((r) => r.key), ['import:76'])
})

test('the janitor\u2019s actor alone: a release by a token is not an expired lease, and another kind of its write is not one', () => {
  const centre = centreOf(
    answers({
      feed: { data: { changes: [change(9, 0.1, JANITOR), change(10, 0.2, 'token:worker'), change(11, 0.3, JANITOR.replace('janitor', 'index'))], has_more: false } },
    }),
    NOW,
  )
  assert.deepEqual(centre.leases.rows.map((r) => r.key), ['lease:9'])
})

test('a failed import is an API row of the import route whose status is an error: a 2xx and a 4xx are not failures, another route is not an import', () => {
  const centre = centreOf(
    answers({
      journal: {
        data: {
          journal: [entry(1, 1, '500'), entry(2, 1, '503'), entry(3, 1, '409'), entry(4, 1, '200'), entry(5, 1, '500', { kind: 'tool', name: 'memory_search' }), entry(6, 1, '500', { name: 'POST /api/admin/bundles/{slug}/concepts/{path...}' })],
          has_more: false,
        },
      },
    }),
    NOW,
  )
  assert.deepEqual(centre.imports.rows.map((r) => [r.key, r.status]), [['import:1', '500'], ['import:2', '503']])
})

test('«more» when the page is cut: the oldest row kept is still inside the window and the route says more; outside it, or at the page\u2019s end, the group is whole', () => {
  const feed = (changes, has_more) => centreOf(answers({ feed: { data: { changes, has_more } } }), NOW).leases
  assert.equal(feed([change(9, 6, JANITOR), change(8, 6.5, 'agent')], true).more, true)
  assert.equal(feed([change(9, 6, JANITOR), change(8, 8, 'agent')], true).more, false)
  assert.equal(feed([change(9, 6, JANITOR)], false).more, false)
  const journal = (rows, has_more) => centreOf(answers({ journal: { data: { journal: rows, has_more } } }), NOW).imports
  assert.equal(journal([entry(1, 6, '200'), entry(2, 1, '500')], true).more, true)
  assert.equal(journal([entry(1, 8, '200'), entry(2, 6, '500')], true).more, false)
  assert.equal(journal([entry(1, 6, '200')], false).more, false)
  assert.equal(centreOf(answers({ misses: { data: { rows: [miss(1, 2)], more: true } } })).misses.more, true)
})

test('a route that fails leaves its group empty with its error, and the other two standing', async () => {
  const refused = new Error('HTTP 500.')
  const get = async (url) => {
    if (url.includes('/changes')) return { changes: [change(9, 0.5, JANITOR)], has_more: false }
    if (url.includes('/journal')) throw refused
    return { rows: [miss(31, 4)], more: false }
  }
  const centre = centreOf(await readAll(get), NOW)
  assert.equal(centre.leases.rows.length, 1)
  assert.equal(centre.imports.error, refused)
  assert.equal(centre.imports.rows.length, 0)
  assert.equal(centre.misses.rows.length, 1)
})

test('the seen keys are keyed by the login and the row\u2019s key, and never by a miss\u2019s words', () => {
  assert.equal(seenKey('ada', 'lease:9'), 'capsa.notifications.seen.ada.lease:9')
  assert.equal(seenKey('a.b', 'miss:31'), 'capsa.notifications.seen.a%2Eb.miss:31')
  const storage = memory()
  const centre = centreOf(answers({ misses: { data: { rows: [miss(31, 4)] } } }))
  assert.ok(!JSON.stringify([...everyKey(centre)]).includes('words'))
  assert.equal(isSeen(storage, 'ada', 'miss:31'), false)
  markSeen(storage, 'ada', everyKey(centre))
  assert.equal(isSeen(storage, 'ada', 'miss:31'), true)
  assert.equal(isSeen(storage, 'bo', 'miss:31'), false)
})

test('the count is of the rows not yet seen, by group and their sum; «Mark all seen» empties it', () => {
  const storage = memory()
  const centre = centreOf(
    answers({
      feed: { data: { changes: [change(9, 0.5, JANITOR), change(8, 1, JANITOR)], has_more: false } },
      journal: { data: { journal: [entry(77, 1)], has_more: false } },
      misses: { data: { rows: [miss(31, 4), miss(30, 2)], more: false } },
    }),
    NOW,
  )
  assert.deepEqual(unseen(centre, storage, 'ada'), { leases: 2, imports: 1, misses: 2, total: 5 })
  markSeen(storage, 'ada', ['lease:9'])
  assert.deepEqual(unseen(centre, storage, 'ada'), { leases: 1, imports: 1, misses: 2, total: 4 })
  markSeen(storage, 'ada', everyKey(centre))
  assert.deepEqual(unseen(centre, storage, 'ada'), { leases: 0, imports: 0, misses: 0, total: 0 })
  assert.deepEqual(unseen(centre, storage, 'bo'), { leases: 2, imports: 1, misses: 2, total: 5 })
})

test('a storage that refuses is no failure: nothing is seen, and marking changes nothing', () => {
  const refused = { getItem() { throw new Error('refused') }, setItem() { throw new Error('refused') } }
  assert.equal(isSeen(refused, 'ada', 'lease:9'), false)
  const centre = centreOf(answers({ feed: { data: { changes: [change(9, 0.5, JANITOR)] } } }), NOW)
  assert.doesNotThrow(() => markSeen(refused, 'ada', everyKey(centre)))
  assert.equal(unseen(centre, refused, 'ada').total, 1)
})

test('an answer of no rows and no error is three empty groups', () => {
  const centre = centreOf(answers(), NOW)
  for (const name of ['leases', 'imports', 'misses']) {
    assert.deepEqual(centre[name].rows, [], name)
    assert.equal(centre[name].error, null, name)
  }
  assert.equal(unseen(centre, memory(), 'ada').total, 0)
})
