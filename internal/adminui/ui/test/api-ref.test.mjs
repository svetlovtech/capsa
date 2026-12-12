import test from 'node:test'
import assert from 'node:assert/strict'
import { adminDoor, answerView, answersOf, asksSlug, confirmLine, fieldsOf, filterGroups, groupDocument, requestOf, scopeOf, writes } from '../src/api-ref.js'

// A document in the shape the server answers: two tags in its order, a path with two methods, a
// route behind no scope, a list answer and one that is an object or null.
const doc = {
  openapi: '3.1.0',
  tags: [{ name: 'concepts' }, { name: 'search' }],
  paths: {
    '/api/v1/bundles/{slug}/concepts/{path}': {
      parameters: [
        { name: 'slug', in: 'path', required: true, schema: { type: 'string' }, description: "the bundle's slug" },
        { name: 'path', in: 'path', required: true, schema: { type: 'string' }, description: "the concept's path" },
      ],
      get: { operationId: 'get-concept', summary: "One concept's current file", tags: ['concepts'], 'x-scope': 'read', parameters: [{ name: 'slug', in: 'path', required: true, schema: { type: 'string' } }], responses: { '200': { description: 'file', content: { 'application/json': { schema: { type: 'object', properties: { content: { type: 'string', description: 'the file' } } } } } }, default: { description: 'An error' } } },
      put: { operationId: 'put-concept', summary: "A concept's whole file, stored", tags: ['concepts'], 'x-scope': 'write',
        parameters: [
          { name: 'slug', in: 'path', required: true, schema: { type: 'string' } },
          { name: 'path', in: 'path', required: true, schema: { type: 'string' } },
        ],
        requestBody: { required: true, content: { 'application/json': { schema: { type: 'object', properties: { content: { type: 'string' }, expected_version: { type: ['integer', 'null'] } } } } } },
        responses: { '201': { description: 'stored' }, default: { description: 'An error' } } },
      },
    '/api/v1/search': { get: { operationId: 'search', summary: 'A search, the answer memory_search gives', tags: ['search'], 'x-scope': 'read',
      parameters: [{ name: 'q', in: 'query', schema: { type: 'string' } }, { name: 'limit', in: 'query', schema: { type: 'integer' } }],
      responses: { '200': { description: 'hits', content: { 'application/json': { schema: { type: ['null', 'array'], items: { type: 'object', properties: { slug: { type: 'string' }, hits: { type: 'array', items: { type: 'string' } } } } } } } } } } },
    '/api/v1/ping': { get: { operationId: 'ping', summary: 'Anyone', tags: ['after'], responses: { '200': { description: 'pong' } } } },
  },
}
const groups = groupDocument(doc)
const of = (id) => groups.flatMap((g) => g.operations).find((op) => op.operationId === id)

test('the document is grouped by its tags, in their order, and each group reads in the order of its paths', () => {
  assert.deepEqual(groups.map((g) => g.tag), ['concepts', 'search', 'after'], 'a tag met first in a path follows the listed ones')
  assert.deepEqual(groups[0].operations.map((op) => op.method), ['GET', 'PUT'], 'a path with two methods keeps both')
  assert.equal(of('search').path, '/api/v1/search')
  assert.equal(of('search').method, 'GET')
})

test('a route stands behind the scope the document names, or «any» where it names none', () => {
  assert.equal(scopeOf(of('put-concept')), 'write')
  assert.equal(scopeOf(of('ping')), 'any')
})

test('the filter keeps a route whose path or summary holds every word, in any case, and drops a group left with none', () => {
  assert.deepEqual(filterGroups(groups, ''), groups, 'an empty query is every route')
  assert.deepEqual(filterGroups(groups, '   '), groups)
  assert.deepEqual(filterGroups(groups, 'CURRENT file').flatMap((g) => g.operations.map((op) => op.operationId)), ['get-concept'])
  assert.deepEqual(filterGroups(groups, 'bundles').flatMap((g) => g.operations.map((op) => op.operationId)), ['get-concept', 'put-concept'])
  assert.deepEqual(filterGroups(groups, 'MEMORY_SEARCH').map((g, i) => g.tag), ['search'], 'the summary, in any case')
  assert.deepEqual(filterGroups(groups, 'concepts stored').flatMap((g) => g.operations.map((op) => op.operationId)), ['put-concept'], 'a word of the path and a word of the summary')
  assert.deepEqual(filterGroups(groups, 'nothing-here'), [], 'a group with no route left is not drawn')
})

test('a call from the page goes to the admin door, where a session is read', () => {
  assert.equal(adminDoor('/api/v1/bundles'), '/api/admin/bundles')
  assert.equal(adminDoor('/api/v1/bundles/x/concepts/a/b'), '/api/admin/bundles/x/concepts/a/b')
  assert.equal(adminDoor('/api/v1'), '/api/v1', 'the prefix alone is not rewritten')
})

test('the body of a call: the path filled a segment apart, the query parameters that have a value, the body as typed', () => {
  const search = requestOf(of('search'), { q: 'деплой & fin', limit: '' })
  assert.equal(search.method, 'GET')
  assert.equal(search.url, '/api/admin/search?q=%D0%B4%D0%B5%D0%BF%D0%BB%D0%BE%D0%B9+%26+fin', 'an empty parameter is not sent')
  assert.equal(search.body, undefined, 'a route with no body sends none')
  assert.deepEqual(requestOf(of('search'), { q: 'x', limit: 5 }), { method: 'GET', url: '/api/admin/search?q=x&limit=5', body: undefined })

  const stored = requestOf(of('put-concept'), { slug: 'ops', path: 'howto/a b.md', body: '{"content":"x"}' })
  assert.equal(stored.url, '/api/admin/bundles/ops/concepts/howto/a%20b.md', "a concept's path keeps its slashes")
  assert.equal(stored.method, 'PUT')
  assert.equal(stored.body, '{"content":"x"}', 'the body as typed, never rewritten')

  assert.throws(() => requestOf(of('put-concept'), { path: 'howto/x', body: '{}' }), /slug is empty/, 'a path parameter the path needs')
  assert.throws(() => requestOf(of('put-concept'), { slug: 'ops', path: 'howto/x', body: ' not json ' }), /not JSON/)
  assert.throws(() => requestOf(of('put-concept'), { slug: 'ops', path: 'howto/x', body: '' }), /body is empty/, 'a body the route needs')
})

test('an answer is shown with its status, its content type and its body: JSON prettified, text as it is', () => {
  const view = answerView({ status: 200, contentType: 'application/json; charset=utf-8', text: '{"a":[1,2]}' })
  assert.deepEqual(view, { status: 200, type: 'application/json', body: '{\n  "a": [\n    1,\n    2\n  ]\n}' })
  assert.deepEqual(answerView({ status: 404, contentType: 'application/json', text: '{"detail":"no bundle"}' }), { status: 404, type: 'application/json', body: '{\n  "detail": "no bundle"\n}' })
  assert.deepEqual(answerView({ status: 200, contentType: 'text/plain', text: 'as it came' }), { status: 200, type: 'text/plain', body: 'as it came' })
  assert.deepEqual(answerView({ status: 200, contentType: 'application/json', text: 'not json' }), { status: 200, type: 'application/json', body: 'not json' }, 'said JSON and not JSON: as it came')
  assert.deepEqual(answerView({ status: 204, contentType: null, text: '' }), { status: 204, type: '', body: '' })
})

test('a write or a delete asks before it is sent, naming the method and the path; the slug is typed where the document says so', () => {
  assert.equal(writes('GET'), false)
  for (const m of ['PUT', 'POST', 'PATCH', 'DELETE']) assert.equal(writes(m), true, m)
  assert.equal(confirmLine({ method: 'PUT', url: '/api/admin/bundles/ops/concepts/x' }), 'PUT /api/admin/bundles/ops/concepts/x')
  assert.equal(asksSlug(of('put-concept')), false)
  assert.equal(asksSlug({ 'x-confirm': 'slug' }), true)
})

test('the fields of a body and of an answer are named as the document names them', () => {
  const [answer] = answersOf(of('put-concept')).ok
  assert.equal(answer.status, '201')
  const body = of('put-concept').requestBody.content['application/json'].schema
  assert.deepEqual(fieldsOf(body), [
    { name: 'content', type: 'string', description: '' },
    { name: 'expected_version', type: 'integer | null', description: '' },
  ])
  const search = answersOf(of('search'))
  assert.equal(search.errors, '')
  assert.deepEqual(fieldsOf(search.ok[0].schema), [
    { name: 'slug', type: 'string', description: '' },
    { name: 'hits', type: 'string[]', description: '' },
  ], 'a list that may be null answers with the fields of its rows')
  assert.deepEqual(fieldsOf({ type: 'string' }), [])
})
