// The engine's state per star — what a page's frame says of each star — and
// the scene with and without it. Run by `npm test`.
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import * as THREE from 'three'
import { paint, starState, unpixel, warmDue, warmDraws } from '../../src/graph3d/engine.js'
import { mountEffects, newEffects, stepEffects } from '../../src/graph3d/effects.js'
import { newEvents } from '../../src/replay-field.js' // a Replay's record, as its clock makes it

const engine = readFileSync(new URL('../../src/graph3d/engine.js', import.meta.url), 'utf8')

// The draw's own arrays, as out.nodes makes them: every star at rest.
const rest = (n) => ({ seen: new Float32Array(n).fill(1), grow: new Float32Array(n).fill(1), glow: new Float32Array(n).fill(1), warm: new Float32Array(n) })

test('a frame reaches the draw: a star not yet born is unseen, a deleted one hollow by its flag, a change grows it, a write glows and warms it; an array absent is at rest', () => {
  const draw = rest(4)
  const seen = starState({ seen: new Uint8Array([1, 0, 1, 1]), grow: new Float32Array([1, 1, 0.5, 1.5]), glow: new Float32Array([3, 1, 1, 2.5]), warm: new Float32Array([1, 0, 0, 0.75]) }, draw)
  assert.deepEqual([...draw.seen], [1, 0, 1, 1])
  assert.deepEqual([...draw.grow], [1, 1, 0.5, 1.5])
  assert.deepEqual([...draw.glow], [3, 1, 1, 2.5])
  assert.deepEqual([...draw.warm], [1, 0, 0, 0.75])
  assert.equal(seen, true, 'a star left the view: what is named follows')
  // A change alone, a glow alone: the rest of the frame stands as it was, and an absent array is the rest.
  starState({ glow: new Float32Array([1, 1, 1, 1]) }, draw)
  assert.deepEqual([...draw.seen], [1, 1, 1, 1], 'seen at rest is every star seen')
  assert.deepEqual([...draw.grow], [1, 1, 1, 1])
  assert.deepEqual([...draw.glow], [1, 1, 1, 1])
  assert.deepEqual([...draw.warm], [0, 0, 0, 0])
  // No state is the rest: what was written is taken back, and the change is told.
  assert.equal(starState({ seen: new Uint8Array([0, 0, 0, 0]) }, draw), true)
  assert.deepEqual([...draw.seen], [0, 0, 0, 0])
  assert.equal(starState(null, draw), true, 'the stars come back')
  assert.deepEqual([...draw.seen], [1, 1, 1, 1])
  assert.equal(starState(null, draw), false, 'at rest nothing changed')
})

test('with no state the draw is at rest, and the shaders read the state as factors of rest', () => {
  const draw = rest(228)
  for (const a of Object.values(draw)) assert.ok(a.buffer instanceof ArrayBuffer && a.length === 228)
  assert.deepEqual([...draw.seen].slice(0, 3), [1, 1, 1])
  // The radius is multiplied by the change and the seen flag, the halo by the glow, and the colour is mixed with a warm white by `warm`: at one and at zero each is an identity.
  assert.match(engine, /mv\.xy \+= position\.xy \* iSize \* \$\{QUAD\.toFixed\(1\)\} \* size \* iGrow;/)
  assert.match(engine, /if \(iSeen < 0\.5\) gl_Position = vec4\(0\.0, 0\.0, 2\.0, 1\.0\);/)
  assert.match(engine, /vec3 own = mix\(vColor, vec3\(1\.0, 0\.93, 0\.82\), vWarm\);/)
  assert.match(engine, /\) \* vGlow;/)
  assert.match(engine, /draw = \{ seen: new Float32Array\(n\)\.fill\(1\), grow: new Float32Array\(n\)\.fill\(1\), glow: new Float32Array\(n\)\.fill\(1\), warm: new Float32Array\(n\) \}/)
  // A hollow of the page's frame stands beside the node's own status, in the one place the flags are written.
  assert.match(engine, /flags\[i\] = \(nodes\[i\]\.status === 'deprecated' \|\| \(frameState && frameState\.hollow && frameState\.hollow\[i\]\) \? HOLLOW : 0\)/)
  assert.equal((engine.match(/\? HOLLOW : 0\)/g) || []).length, 1, 'the flags are written in one place alone')
  // A star the frame has not seen is under no pointer, and named by no label.
  assert.match(engine, /const pickMask = \(\) => \(frameState && frameState\.seen \? frameState\.seen : match\)/)
  assert.equal((engine.match(/starAt\(screen, [^\n]*?, pickMask\(\)\)/g) || []).length, 3, 'every ask of the pointer reads it')
  assert.match(engine, /dim\[i\] = lit\[i\] < 0\.5 \|\| \(frameState && frameState\.seen && !frameState\.seen\[i\]\) \? 1 : 0/)
})

test('the effects add seven objects to the scene, each out of the drawing until something stands in it, over the arrays made once', () => {
  const scene = new THREE.Scene()
  scene.add(new THREE.Object3D()) // what the scene drew before
  const before = scene.children.length
  const fx = newEffects(228)
  const shared = { iPos: new THREE.InstancedBufferAttribute(new Float32Array(228 * 3), 3), iColor: new THREE.InstancedBufferAttribute(new Float32Array(228 * 3), 3), iSize: new THREE.InstancedBufferAttribute(new Float32Array(228), 1) }
  const shown = mountEffects(fx, scene, shared, [0.9, 0.9, 0.9])
  assert.equal(scene.children.length, before + 7)
  shown.show()
  assert.equal(scene.children.filter((o) => o.visible).length, 1, 'with nothing written the scene draws what it drew')
  assert.equal(scene.children.filter((o) => o.visible)[0].type, 'Object3D')
  // A tail is drawn from the arrays it was written into: the same buffer, never a copy.
  assert.equal(shown.tail.geometry.attributes.position.array, fx.tail.place)
  assert.equal(shown.tail.geometry.attributes.color.array, fx.tail.colour)
  assert.equal(shown.ray.geometry.attributes.iAlpha.array, fx.ray.alpha)
  assert.equal(shown.ray.geometry.attributes.iPos, shown.ring.geometry.attributes.iPos, 'a ray and a ring stand where their star stands')
  assert.equal(shown.ring.geometry.attributes.iScale.array, fx.ring.scale)
  assert.equal(shown.ring.geometry.attributes.iPos.itemSize, 3, 'a ring stands where its star stands')
  assert.equal(shown.ring.geometry.attributes.iColor.itemSize, 3, 'in its colour')
  assert.equal(shown.ring.geometry.attributes.iSize.itemSize, 1, 'at its size')
  // The walk's: the glow of a star a read asked for stands where its star stands, a thread over its own arrays.
  assert.equal(shown.halo.geometry.attributes.iPos, shown.ring.geometry.attributes.iPos, 'a glow stands where its star stands')
  assert.equal(shown.halo.geometry.attributes.iColor.array, fx.halo.colour)
  assert.equal(shown.thread.geometry.attributes.position.array, fx.thread.place)
  assert.equal(shown.thread.geometry.attributes.color.array, fx.thread.colour)
  assert.equal(shown.tail.geometry.drawRange.count, 96 * 12 * 2)
  assert.equal(shown.ray.geometry.instanceCount, 228)
  for (const o of [shown.tail, shown.ray, shown.head, shown.ring, shown.pulse]) assert.equal(o.frustumCulled, false)
  fx.on.tail = true
  fx.on.pulse = true
  shown.show()
  assert.equal(scene.children.filter((o) => o.visible).length, 3)
  assert.equal(shown.tail.visible, true)
  assert.equal(shown.head.visible, false)
  assert.equal(shown.pulse.visible, true)
  shown.dispose()
  assert.equal(scene.children.length, before, 'taken out whole')
})

test('a pixel of the canvas is read back into the scene at the depth it is asked for, through the camera read the other way', () => {
  const camera = new THREE.PerspectiveCamera(50, 2, 0.1, 100)
  camera.position.set(0, 0, 10)
  camera.lookAt(0, 0, 0)
  camera.updateMatrixWorld()
  const e = camera.matrixWorld.elements
  const out = new Float32Array(3)
  const at = (cx, cy, d) => [...unpixel(e, cx, cy, d, out)]
  assert.deepEqual(at(0, 0, 10).map((v) => Math.abs(v).toFixed(9)), ['0.000000000', '0.000000000', '0.000000000'], 'the target: ten before the camera')
  assert.deepEqual(at(0, 0, 4).map((v) => v.toFixed(9)), ['0.000000000', '0.000000000', '6.000000000'], 'a point in front of the camera is nearer by its depth')
  assert.deepEqual(at(1.5, -0.25, 4).map((v) => v.toFixed(9)), ['1.500000000', '-0.250000000', '6.000000000'])
  assert.equal(unpixel(e, 1, 1, 1, out), out)
})

test('a page\'s clock is stepped into the effects before every frame that is drawn, and only while one stands', () => {
  assert.match(engine, /replay\(\) \{\},/, 'a page without WebGL 2 calls it unharmed')
  assert.match(engine, /out\.replay = \(st\) => \{\n    clockState = st\n    need\(\)\n  \}/)
  assert.equal((engine.match(/stepReplay\(\)\n\s+composer\.render\(\)/g) || []).length, 2, 'every drawing of a frame steps it first')
  assert.match(engine, /if \(!clockState \|\| !fx \|\| !n\) return\n/)
  assert.match(engine, /clockState = null \/\/ and no clock of a page's/)
  // The scene a step is given: the engine's own knowledge, and nothing made in it but a record of actors once.
  assert.match(engine, /if \(st\.actors && st\.actors !== actors\) \{/)
  assert.match(engine, /headSize: HEAD \/ scaleOf\(height\),/)
})

test('a quiet hover names no card and dims nothing: the option is read wherever the hover names, lights or inks', () => {
  assert.equal((engine.match(/const over = quiet\(\) \? -1 : hovered/g) || []).length, 3, 'the layer, the light and the lines')
  assert.match(engine, /const quiet = \(\) => Boolean\(options\.quiet\)/)
  assert.match(engine, /placeLabels\(\{ screen, hubs, hovered: over,/)
  assert.match(engine, /if \(over >= 0\) \{\n      const w = Math\.min\(width - 36,/)
  assert.match(engine, /const byChoice = over >= 0 \? \(nbr\[i\] \? 1 : 0\.1\)/)
  assert.match(engine, /\* \(over >= 0 \|\| hood\(\) \|\| picked\(\) \? 0\.1 : 1\)/)
})

test('a galaxy arrives and lands: its rest is told at the landing, any input lands it, nothing moves at perfect rest, and under reduced motion it never begins', () => {
  // It begins at the layout's rest, after the galaxy is fitted, sized and lit — and before its names, its layer and the page's rest.
  assert.match(engine, /if \(beginArrival\(post\.positions\)\) return \/\/ the galaxy arrives: its rest is told when it lands\n      curtain\.rest\(\)/)
  assert.match(engine, /if \(!motionOn \|\| !arriveWanted \|\| quiet\(\) \|\| !n\) return false/)
  assert.match(engine, /ink\.opacity = lineShare\(ms\)/)
  assert.match(engine, /if \(ms >= ARRIVAL_MS\) endArrival\(\)/)
  assert.match(engine, /hazeMesh\.visible = Boolean\(haze\) && haze\.instanceCount > 0\n    arrival = null\n    curtain\.rest\(\)/)
  // Any input lands it: the canvas's own, a control of the page — the turn, the zoom, the orbit and the pan — and reduced motion switched on.
  assert.match(engine, /arriveWanted = false \/\/ an input before the layout\'s rest: the galaxy will stand whole at it\n    endArrival\(\) \/\/ and under the arrival: the stars at their places at once/)
  assert.equal((engine.match(/endArrival\(\) \/\/ /g) || []).length, 6, 'the input, the turn, the zoom, the orbit, the pan and reduced motion')
  assert.match(engine, /out\.land = endArrival/)
  assert.match(engine, /land\(\) \{\},/, 'a page without WebGL 2 calls it unharmed')
  // At perfect rest no frame is asked for: the arrival asks while it lasts and never after; the names and the turn wait for its end.
  assert.match(engine, /if \(head < posts\.length \|\| glide \|\| arrival \|\| \(selected >= 0 && motionOn\)\) raf = requestAnimationFrame\(frame\)/)
  assert.match(engine, /const need = \(\) => \{\n    if \(live && inView && !document\.hidden && !raf\) raf = requestAnimationFrame\(frame\)\n  \}/)
  assert.match(engine, /const free = \(\) => turnable\(\{ rest: atRest && !arrival, shown: head >= posts\.length, selected, chosen, match \}\)/)
  assert.match(engine, /if \(!n \|\| !atRest \|\| arrival\) return \/\/ the names come after the landing/)
  assert.match(engine, /options\.onPhase\('rest'\)\n    wake\(\)\n    reportTurn\(\)\n  \}/)
  // Nothing in a frame's path is made: the arrays of a graph are made once — the arrival's two at its rest, the breathing's two with the graph — and the field's one at a load.
  assert.match(engine, /if \(!lag \|\| lag\.length !== n\) \{\n      start = new Float32Array\(n \* 3\)\n      lag = new Float32Array\(n\)\n    \}/)
  assert.match(engine, /glow = new Float32Array\(n\)\.fill\(1\)\n    labelled = new Int32Array\(n\)/)
  // The stars a label stands on are kept under a name of their own: relabel names a star `named` — a number —, and an array of
  // that name was shadowed there and threw at every landing in a browser, where no test of the source could see it.
  assert.match(engine, /for \(const l of labels\) if \(l\.i !== undefined\) labelled\[namedCount\+\+\] = l\.i/)
  assert.doesNotMatch(engine, /named\[/, 'nothing is indexed under the name relabel gives a star')
  assert.match(engine, /const fieldArray = new Float32Array\(FIELD_POINTS \* 3\)/)
  assert.match(engine, /stars\.setAttribute\('iGlow', new THREE\.InstancedBufferAttribute\(glow, 1\)\)/)
  assert.match(engine, /glow\.set\(draw\.glow\) \/\/ the halos at the page\'s own: a frame writes the breathing again/)
  // The scene gained one object — the field, made once and drawn first of the scene's own — and keeps what it drew.
  assert.match(engine, /const field = new THREE\.Points\(fieldGeometry, fieldMaterial\)\n  field\.frustumCulled = false\n  field\.renderOrder = -2\n  field\.visible = false\n  scene\.add\(field\)/)
  assert.equal((engine.match(/scene\.add\(/g) || []).length, 4, 'the stars, the hazes, the lines and the field')
  assert.equal((engine.match(/fieldGeometry\.dispose\(\)\n    fieldMaterial\.dispose\(\)/g) || []).length, 1, 'disposed on unmount')
  assert.match(engine, /field\.scale\.setScalar\(FIELD_RADIUS \* fit\)/)
  assert.match(engine, /sky\.wrapS = THREE\.MirroredRepeatWrapping/)
  // A frame's path: the arrival's step, the field's place, the breathing and the drift make nothing.
  const body = (from, to) => engine.slice(engine.indexOf(from), engine.indexOf(to))
  for (const [from, to, what] of [
    ['const placeField = () => {', '  // breathe draws', 'the field'],
    ['const breathe = (t) => {', '  // drift turns', 'the breathing'],
    ['const drift = (t) => {', '  // surround is', 'the drift'],
    ['const endArrival = () => {', '  const frame = (t) => {', 'the landing'],
    ['const frame = (t) => {', '  // turnBy is', 'the frame'],
  ]) {
    const path = body(from, to)
    assert.ok(path.length > 100, what)
    assert.doesNotMatch(path, /new [A-Z]|\[\.\.\.|\.map\(|\.filter\(|\.slice\(|Array\.from/, `${what} makes nothing that grows with the frames`)
  }
  assert.equal((engine.match(/surround\(t\)\n\s+stepReplay\(\)/g) || []).length, 2, 'every drawing of a frame draws the field, the breathing and the drift first')
})

test('the warm frame is asked for at a rest alone and is warm once it drew: a Replay that plays is no rest, and a frame out of the view draws nothing', () => {
  const clock = newEvents(6, 2)
  assert.equal(warmDue(false, clock, 3, 3, null, null), true, 'the frame after the first at rest, a Replay standing')
  assert.equal(warmDue(false, null, 3, 3, null, null), true, 'a graph with no Replay')
  clock.playing = 1
  assert.equal(warmDue(false, clock, 3, 3, null, null), false, 'a play runs: no warm frame')
  clock.playing = 0
  assert.equal(warmDue(false, clock, 2, 3, null, null), false, 'a post is not applied yet')
  assert.equal(warmDue(false, clock, 3, 3, { to: 1 }, null), false, 'a glide runs')
  assert.equal(warmDue(false, clock, 3, 3, null, { at: 1 }), false, 'an arrival runs')
  assert.equal(warmDue(true, clock, 3, 3, null, null), false, 'warm already')
  // The warm frame draws while the graph is live, its canvas in view, the tab shown and no Replay plays —
  // a play may have begun since the frame that asked for it. Where it draws nothing, it is warm no sooner.
  assert.equal(warmDraws(true, true, false, clock), true, 'in view, the Replay standing')
  assert.equal(warmDraws(true, true, false, null), true, 'a graph with no Replay')
  assert.equal(warmDraws(true, false, false, clock), false, 'out of the view')
  assert.equal(warmDraws(true, true, true, clock), false, 'the tab hidden')
  clock.playing = 1
  assert.equal(warmDraws(true, true, false, clock), false, 'a play begun since the frame that asked for it')
  clock.playing = 0
  assert.equal(warmDraws(false, true, false, clock), false, 'the graph is gone')
  // Neither decision reads the pointer over the canvas or the galaxy's turn: a turning frame and a frame under
  // a pointer, a drag of a hand, are frames at rest — the turn holds under a pointer, the warm does not.
  for (const name of ['warmDue', 'warmDraws']) {
    const decision = engine.match(new RegExp(`export function ${name}\\([^\\n]*\\n[^}]*\\n\\}`))[0]
    assert.doesNotMatch(decision, /pointer|down|turning|hovered/, `${name} reads nothing of the pointer or of the turn`)
  }
  // The engine's frames are wired so: a frame at rest that drew asks — after composer.render(), the turning
  // frame's too, before its return — and nowhere else; the warm frame draws by warmDraws and is warm only after
  // it drew, so out of the view, hidden, or with a play begun since the frame that asked for it, it is asked
  // for again.
  assert.equal((engine.match(/requestAnimationFrame\(warmFrame\)/g) || []).length, 1, 'the warm frame is asked for in one place alone')
  assert.match(engine, /const askWarm = \(\) => \{\n\s+if \(shown && warmDue\(warmed, clockState, head, posts\.length, glide, arrival\)\) \{\n\s+requestAnimationFrame\(warmFrame\)\n\s+\}\n\s+\}/)
  assert.equal((engine.match(/composer\.render\(\)\n\s+askWarm\(\)/g) || []).length, 2, 'asked after the two draws at rest alone: the turning frame\'s and the still one\'s')
  assert.equal((engine.match(/\baskWarm\(\)/g) || []).length, 2, 'askWarm is called in the two branches alone')
  assert.match(engine, /\} else if \(turning\(\)\) \{[\s\S]*?\n\s+composer\.render\(\)\n\s+askWarm\(\)\n\s+raf = requestAnimationFrame\(frame\)\n\s+return\n\s+\} else if/, 'a turning frame that drew asks before it returns')
  assert.match(engine, /const frame = \(t\) => \{\n\s+raf = 0\n\s+if \(!live \|\| !inView \|\| document\.hidden\) return\n/, 'out of the view or hidden, a frame draws nothing and asks nothing')
  assert.match(engine, /const io = new IntersectionObserver\(\(\[entry\]\) => \{\n\s+inView = entry\.isIntersecting\n\s+if \(inView\) need\(\)\n\s+\}\)/, 'the canvas back in view asks for a frame')
  assert.match(engine, /const warmFrame = \(\) => \{\n\s+if \(!warmDraws\(live, inView, document\.hidden, clockState\)\) return\n\s+shown\.warm\(\)\n\s+composer\.render\(\)\n\s+shown\.unwarm\(\)\n\s+warmed = true\n\s+\}/)
  assert.equal((engine.match(/warmed = true/g) || []).length, 1, 'warm in one place alone: after the draw')
})

test('out of the view and back: under a play the canvas is warm at the first frame at rest after it, in a turn at the next frame, and a frame out of the view asks again', () => {
  // The canvas's frames through the engine's two decisions alone, never its drawing. A frame is one word:
  // `rest` or `turn` — a frame at rest, the galaxy still or turning of itself —, `play` — a frame while the
  // Replay plays —, `pointer` — a frame at rest under a pointer or a drag of a hand —, `out` — the canvas
  // out of the view —, `hidden` — the tab hidden. The frame that asked for the warm frame registers it first,
  // so in the next frame it draws before the frame; a frame out of the view or hidden draws nothing.
  const standing = newEvents(6, 2)
  const playing = newEvents(6, 2)
  playing.playing = 1
  const walk = (frames) => {
    let warmed = false
    let asked = false
    const told = []
    frames.forEach((f, at) => {
      if (asked) {
        asked = false
        if (warmDraws(true, f !== 'out', f === 'hidden', f === 'play' ? playing : standing)) {
          warmed = true
          told.push(`${at}: warm`)
        } else {
          told.push(`${at}: cold`)
        }
      }
      if (f === 'out' || f === 'hidden') return
      if (warmDue(warmed, f === 'play' ? playing : standing, 3, 3, null, null)) {
        asked = true
        told.push(`${at}: asks`)
      }
    })
    return told
  }
  for (const [frames, told, what] of [
    [['rest', 'rest', 'rest'], ['0: asks', '1: warm'], 'the first frame at rest asks, the next is warm, and warm asks no more'],
    [['rest', 'out', 'rest', 'rest'], ['0: asks', '1: cold', '2: asks', '3: warm'], 'a frame out of the view draws nothing, and the next at rest asks again'],
    [['rest', 'hidden', 'rest', 'rest'], ['0: asks', '1: cold', '2: asks', '3: warm'], 'a hidden tab draws nothing, and the next at rest asks again'],
    [['rest', 'play', 'rest', 'rest'], ['0: asks', '1: cold', '2: asks', '3: warm'], 'a play begun since the frame that asked: no warm, and the first frame at rest after it asks'],
    [['rest', 'out', 'out', 'play', 'play', 'play', 'rest', 'rest'], ['0: asks', '1: cold', '6: asks', '7: warm'], 'back in view under a play: no frame of the play asks, the first at rest after it does'],
    [['rest', 'out', 'out', 'turn', 'turn', 'turn'], ['0: asks', '1: cold', '3: asks', '4: warm'], 'back in view in a turn: the turning frame asks, the next is warm'],
    [['rest', 'out', 'out', 'pointer', 'pointer'], ['0: asks', '1: cold', '3: asks', '4: warm'], 'back in view under a pointer or a drag: the frame asks, the next is warm'],
  ]) {
    assert.deepEqual(walk(frames), told, what)
  }
})

test('the sky is painted over the canvas\'s poster: the tokens carry it as a 2D context takes it, and the sky is asked for it', () => {
  const had = { cs: globalThis.getComputedStyle, doc: globalThis.document }
  // A 1-pixel context that answers the poster's bytes, and a canvas that gives it.
  const px = { clearRect() {}, fillRect() {}, getImageData: () => ({ data: [20, 22, 29, 255] }) }
  globalThis.getComputedStyle = () => ({ getPropertyValue: (name) => (name === '--poster' ? ' #14161d' : '') })
  globalThis.document = { createElement: () => ({ getContext: () => px }) }
  try {
    const tokens = paint({})
    assert.equal(tokens.poster, '#14161d')
    assert.equal(tokens.stage.getHex(), 0x14161d)
  } finally {
    for (const [key, was] of [['getComputedStyle', had.cs], ['document', had.doc]]) {
      if (was === undefined) delete globalThis[key]
      else globalThis[key] = was
    }
  }
  assert.match(engine, /skyPaint\(ctx, canvas\.width, canvas\.height, skyOf\(slug\), tokens\.poster\)/)
})
