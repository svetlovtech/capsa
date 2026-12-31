// The release check's pure functions — run by `npm test` (node --test, no
// dependency). Every version below is fictional.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { newsOf, releaseURL, shortVersion, versionOf, waitSeconds } from '../src/release.js'

test('a release is linked only under the project’s releases, by https', () => {
  const page = 'https://github.com/svetlovtech/capsa/releases/tag/v0.4.1'
  assert.equal(releaseURL(page), page)
  // The scheme and the host are the URL’s own: another case is the same page.
  assert.equal(releaseURL('HTTPS://GITHUB.com/svetlovtech/capsa/releases/tag/v0.4.1'), page)
  for (const url of [
    'http://github.com/svetlovtech/capsa/releases/tag/v0.4.1',
    'https://github.com/svetlovtech/capsa/releases',
    'https://github.com/svetlovtech/capsa/releases/../../other/tag/v0.4.1',
    'https://github.com/svetlovtech/other/releases/tag/v0.4.1',
    'https://github.com/svetlovtech/capsa/releases.evil.example/tag/v0.4.1',
    'https://github.com.evil.example/svetlovtech/capsa/releases/tag/v0.4.1',
    'https://user@github.com/svetlovtech/capsa/releases/tag/v0.4.1',
    'https://github.com\\@evil.example/svetlovtech/capsa/releases/tag/v0.4.1',
    'javascript:alert(1)',
    '/svetlovtech/capsa/releases/tag/v0.4.1',
    'v0.4.1',
    '',
    null,
    undefined,
    42,
  ]) {
    assert.equal(releaseURL(url), null, String(url))
  }
})

test('a tag is said without its v; one that was not read is «a newer release»', () => {
  assert.equal(versionOf('v0.4.1'), '0.4.1')
  assert.equal(versionOf('0.4.1'), '0.4.1')
  assert.equal(versionOf('dev'), 'dev')
  assert.equal(versionOf(''), 'a newer release')
  assert.equal(versionOf(undefined), 'a newer release')
})

test('a pseudo-version is said short in the rail: the release and eight of its commit; a release is as it is', () => {
  assert.equal(shortVersion('0.13.1-0.20261231010327-4b28fd2ff541'), '0.13.1-4b28fd2f')
  assert.equal(shortVersion('0.13.1'), '0.13.1')
  assert.equal(shortVersion('dev'), 'dev')
  assert.equal(shortVersion(undefined), undefined)
})

test('Retry-After is read in whole seconds; absent or unreadable it is the throttle’s minute', () => {
  assert.equal(waitSeconds('42'), 42)
  assert.equal(waitSeconds('41.2'), 42)
  assert.equal(waitSeconds(7), 7)
  assert.equal(waitSeconds(null), 60)
  assert.equal(waitSeconds('soon'), 60)
  assert.equal(waitSeconds('-5'), 60)
  assert.equal(waitSeconds(0), 60)
})

test('the news is a check that ended well and read a greater version', () => {
  assert.equal(newsOf({ state: 'ok', newer: true }), true)
  assert.equal(newsOf({ state: 'ok', newer: false }), false)
  assert.equal(newsOf({ state: 'failed', newer: true }), false)
  assert.equal(newsOf({ state: 'unchecked', newer: false }), false)
  assert.equal(newsOf({ state: 'off' }), false)
  assert.equal(newsOf(null), false)
  assert.equal(newsOf(undefined), false)
})
