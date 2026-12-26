// The Replay's two scenes, derived — run by `npm test`. The module is pure:
// nothing is asked and nothing is imported, so the cases are read under node
// alone — the three of the stage, the way back and the words. What no test
// measures is named in DESIGN.md: a frame's time of either scene, the look at
// 390 and in the dark scheme, a real refusal of WebGL 2.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { ENGINE, FLAT, FLAT_SCENE, SCENE_2D, SCENE_3D, SCENES, SCENE_NAMES, choseScene, shownScene, stageOf } from '../src/replay-flat.js'

// The engine's three answers, and none.
const ANSWERS = ['webgl', 'lost', 'chunk']
const NONE = [null, ...ANSWERS]

test('the module is a leaf: nothing is imported, nothing is asked', () => {
  const src = readFileSync(fileURLToPath(new URL('../src/replay-flat.js', import.meta.url)), 'utf8')
  assert.doesNotMatch(src, /^import /m)
  assert.doesNotMatch(src, /\b(document|window|fetch|localStorage|sessionStorage)\b/)
})

test('the stage of a choice and the engine’s answer: the engine’s for 3D and no answer alone, the still’s field for every other pair', () => {
  assert.equal(stageOf(SCENE_3D, null), ENGINE)
  for (const answer of ANSWERS) assert.equal(stageOf(SCENE_3D, answer), FLAT, `3D and ${answer}`)
  for (const answer of NONE) assert.equal(stageOf(SCENE_2D, answer), FLAT, `2D and ${answer}`)
})

test('the select shows the scene that stands: the choice, or 2D while an answer forces the still’s field', () => {
  assert.equal(shownScene(SCENE_3D, null), SCENE_3D)
  for (const answer of ANSWERS) assert.equal(shownScene(SCENE_3D, answer), SCENE_2D, `3D and ${answer}`)
  for (const answer of NONE) assert.equal(shownScene(SCENE_2D, answer), SCENE_2D, `2D and ${answer}`)
})

test('the way back: a choice forgets the engine’s answer, and «3D» asks the engine again', () => {
  assert.deepEqual(choseScene(SCENE_3D), { scene: SCENE_3D, fallback: null })
  assert.deepEqual(choseScene(SCENE_2D), { scene: SCENE_2D, fallback: null })
  // After a refusal the way back stands the engine's stage again, with no answer — a second refusal is told by its line again.
  for (const answer of ANSWERS) {
    assert.equal(stageOf(SCENE_3D, answer), FLAT, `3D and ${answer}`)
    const back = choseScene(SCENE_3D)
    assert.equal(stageOf(back.scene, back.fallback), ENGINE, `back from ${answer}`)
  }
  // The flat one by choice: no answer stands, so no line does.
  const flat = choseScene(SCENE_2D)
  assert.equal(stageOf(flat.scene, flat.fallback), FLAT)
  assert.equal(flat.fallback, null)
  // A value that is neither scene is 3D.
  for (const value of ['map', '', undefined, '3D']) assert.equal(choseScene(value).scene, SCENE_3D, String(value))
})

test('the words: two scenes, their names, and the flat one in one sentence', () => {
  assert.deepEqual(SCENES, ['3d', '2d'])
  assert.ok(Object.isFrozen(SCENES) && Object.isFrozen(SCENE_NAMES), 'kept from the start')
  assert.deepEqual(SCENE_NAMES, { '3d': '3D', '2d': '2D' })
  assert.equal(SCENES.length, Object.keys(SCENE_NAMES).length, 'a name for each scene')
  assert.match(FLAT_SCENE, /^[A-Z].*[.?!]$/)
  assert.equal((FLAT_SCENE.match(/[.?!](?=\s|$)/g) || []).length, 1, 'one sentence')
  for (const said of ['still’s field', 'same events', 'no WebGL', 'Follow and Fit', 'free camera']) assert.ok(FLAT_SCENE.includes(said), said)
})
