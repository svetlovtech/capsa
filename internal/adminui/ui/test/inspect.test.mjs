// The switch «Inspect» — its state and the address a read is asked of — run by `npm test`.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { inspecting, setInspect, subscribeInspect, withInspect } from '../src/inspect.js'

test('a read carries inspect=true while the switch is on — after the query the address has — and nothing while it is off', () => {
  const concept = '/api/admin/bundles/notes/concepts/one.md'
  assert.equal(withInspect(concept, false), concept)
  assert.equal(withInspect(concept, true), `${concept}?inspect=true`)
  const search = '/api/admin/search?q=a&limit=5&mode=word'
  assert.equal(withInspect(search, false), search)
  assert.equal(withInspect(search, true), `${search}&inspect=true`)
})

test('the switch is off at the start, one state for every page, and each change is told once to its readers', () => {
  assert.equal(inspecting(), false)
  let told = 0
  const stop = subscribeInspect(() => {
    told += 1
  })
  setInspect(true)
  setInspect(true)
  assert.equal(inspecting(), true)
  assert.equal(told, 1)
  setInspect(false)
  assert.equal(inspecting(), false)
  assert.equal(told, 2)
  stop()
  setInspect(true)
  assert.equal(told, 2)
  assert.equal(inspecting(), true)
  setInspect(false)
})


test('the facts under the reader — the chunks, a next page of them, the versions, one version — carry it the same way', () => {
  const facts = [
    ['/api/admin/bundles/notes/chunks/one.md', '?inspect=true'],
    ['/api/admin/bundles/notes/chunks/one.md?after=3', '&inspect=true'],
    ['/api/admin/bundles/notes/versions/one.md', '?inspect=true'],
    ['/api/admin/bundles/notes/version/2/one.md', '?inspect=true'],
  ]
  for (const [url, added] of facts) {
    assert.equal(withInspect(url, false), url)
    assert.equal(withInspect(url, true), url + added)
  }
})
