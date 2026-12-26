// The Replay's two scenes and the stage that stands — derived, and pure:
// nothing here asks anything and nothing is imported. The scene is the
// person's choice at the «Scene» select — `3d`, the engine, the default, or
// `2d`, the still's field — and the answer is the engine's (`fallback`: null
// while it answered nothing; `webgl`, `lost` or `chunk`). The stage is one of
// both: the engine's while 3D is chosen and nothing is answered; the still's
// field whenever 2D is chosen or the engine refused, whatever was chosen. The
// walk is one for both scenes — the same events, the same clock — so the
// scenes differ by the stage alone, and in 2D the engine's chunk is never
// imported: no WebGL is asked.

export const SCENE_3D = '3d'
export const SCENE_2D = '2d'
export const SCENES = Object.freeze([SCENE_3D, SCENE_2D])

// The two stages.
export const ENGINE = 'engine'
export const FLAT = 'flat'

// The names at the select.
export const SCENE_NAMES = Object.freeze({ [SCENE_3D]: '3D', [SCENE_2D]: '2D' })

// The stage that stands for a choice and the engine's answer.
export function stageOf(scene, fallback) {
  return scene === SCENE_3D && !fallback ? ENGINE : FLAT
}

// What the select shows — the scene that stands: the choice while the engine
// answered nothing; 2D while an answer forces the still's field, whatever was
// chosen.
export function shownScene(scene, fallback) {
  return stageOf(scene, fallback) === ENGINE ? SCENE_3D : SCENE_2D
}

// The state after a choice at the select: the scene chosen and no answer — a
// choice forgets the engine's. «3D» asks the engine again, as the Map's «3D»
// does: a second refusal is told by its line again. «2D» keeps no line: the
// still's field stands by choice. A value that is neither is 3D.
export function choseScene(value) {
  return { scene: SCENES.includes(value) ? value : SCENE_3D, fallback: null }
}

// The flat scene, said in one sentence where it stands by choice — what it is
// and what the 3D scene adds.
export const FLAT_SCENE = 'Scene 2D draws the still’s field with the same events over it and asks no WebGL; the 3D scene adds the free camera, Follow and Fit, the hubs’ labels, the bloom and the depth.'
