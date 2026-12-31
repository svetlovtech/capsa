// The graph on three: the scene, the worker and the frames. The page hands it
// a canvas, a layer for what is written over it and what it wants to know;
// nothing here is React's. Three objects are drawn — the hazes of the
// constellations (the communities of the lines, handed by the page), the
// stars, one instanced mesh of camera-facing quads under a shader of the
// house, and the lines, one LineSegments — through bloom from three's own
// addons. The base's sky is the scene's own background, made once at a load. The layout runs in a
// module worker, stepped by hand there; its posts are paced by the clock —
// about one a frame at sixty a second, none before the clock says so — so the
// graph is seen assembling itself and comes to rest in about the same time on
// every renderer and at every frame rate. A frame is rendered when something
// changed — a control, a hover, a post, the pulse of a selected star, the
// slow turn at rest and the glide of a tour — and never while nothing moves,
// while the tab is hidden or while the canvas is out of view. Nothing is made
// in a frame's path: the positions, the lights and the screen's places are
// written into arrays kept from the first, but for what the written layer
// costs: its placement makes what it writes (labels.js), so while the galaxy
// turns it is placed at most ten times a second — as slowly as the galaxy
// turns — and once more where an input stops it. At rest, with nothing opened
// — no star, no constellation, no search — and the pointer off the canvas,
// the galaxy turns about its linked stars — one turn in four minutes, thirty
// rendered frames a second at the most — until the first input; «Turn» starts
// it again where nothing is opened and no search stands. A tour flies from
// stop to stop, a glide and a dwell at each, and ends by any input, by Esc or
// at its end. Under reduced motion there is neither.
//
// A galaxy arrives (arrival.js). When the layout stands, the stars start at
// the centre of the linked stars and travel to their places — the nearest
// first, the farthest last, inside 1.2 seconds —, the lines fade in over the
// last half and the names come after the landing; any input lands the galaxy
// at once, and the turn at rest begins when the arrival is over. Behind the
// galaxy a distant field of faint points turns with the camera at a tenth of
// the orbit, so a drag reads as depth. While frames are drawn the named stars
// breathe and the sky's dome turns by a degree a minute. Under reduced motion
// none of it is: the galaxy stands whole at its first frame.
//
// Two things send the page back to the flat Map, each with its reason: a
// browser that gives no WebGL 2 context, and a context lost after it was
// made. A worker that fails is the third.
import * as THREE from 'three'
import { OrbitControls } from 'three/addons/controls/OrbitControls.js'
import { EffectComposer } from 'three/addons/postprocessing/EffectComposer.js'
import { RenderPass } from 'three/addons/postprocessing/RenderPass.js'
import { UnrealBloomPass } from 'three/addons/postprocessing/UnrealBloomPass.js'
import { OutputPass } from 'three/addons/postprocessing/OutputPass.js'
import { hueOf, radiusOf, RING } from '../stars.js'
import { ballOf, ballOfStars, dueThrough, extent, fitDistance, FOV, framedDistance, GLIDE_MS, glideStep, LONE, limitsOf, maskIsInput, newCurtain, newTurn, project, projectBall, rimOf, scaleOf, starAt, TURN_FRAME, TURN_LABEL_FRAME, turnable, turned, VIEW_ELEVATION } from './view.js'
import { CARD_HEIGHT, CARD_MIN_WIDTH, CONSTELLATION_RADIUS, placeLabels } from './labels.js'
import { hazeOf, lightAt } from './explore.js'
import { SKY_SIZE, skyOf, skyOffset, skyTurn } from './sky.js'
import { ARRIVAL_MS, arrivalStep, breath, FIELD_INK, FIELD_PARALLAX, FIELD_POINTS, FIELD_RADIUS, FIELD_SIZE, fieldCount, fieldPlaces, lineShare, planArrival } from './arrival.js'
import { mountEffects, newEffects, stepEffects } from './effects.js'
import { lineOnStage } from '../replay-field.js'
import { galaxyPaint, starScale } from './galaxy.js'

export const BLOOM = { strength: 0.6, radius: 0.5, threshold: 0.85 }
const QUAD = 1.6 // the quad's half-width, in radii: the halo's room
const HOLLOW = 1 // iFlag: a deprecated star, its middle the ground's
const TRUST = 2 // iFlag: the thin ring of a human-reviewed or verified star
const SELECTED = 4 // iFlag: the accent ring of the selected star
const PULSE_MS = 2400
const STAR = 1.2 // a star's radius on the canvas, as a multiple of the flat Map's
const INK_ALPHA = 0.28 // a link, in the page's ink
const NEAR_ALPHA = 0.5 // a near edge, in the ice colour
const LIT_ALPHA = 0.9 // a line of the neighbourhood lit
export const LINE_FADE = { from: 0.1, to: 0.2 } // a line's alpha by its length against the graph's spread
const HAZE = 0.125 // a haze's light at its centre: under the bloom's threshold, whatever the count
const HAZE_MIN = 3 // a community under three stars draws no haze
const HAZE_SPAN = 4 / 3 // a haze's half-width against its community's radius: a third beyond the farthest star
const HAZE_LIGHT = 0.75 // a haze's lightness and chroma in OKLCH; its hue is the sky's turned by the golden angle a rank
const HAZE_CHROMA = 0.13
const HAZE_TURN = 137.508
const TOUR_DWELL_MS = 2600 // how long the tour stands at a stop

// lineFade is the share of its alpha a line keeps by its length against the
// graph's spread: whole up to a tenth of it, falling to a fifth at the spread
// and no lower — a short line is a cluster's, a long one a crossing, and a
// crossing must stay legible. The lit neighbourhood is not faded.
export function lineFade(len, spread) {
  if (!(spread > 0)) return 1
  const at = len / spread
  if (at <= LINE_FADE.from) return 1
  return Math.max(LINE_FADE.to, 1 - ((at - LINE_FADE.from) * (1 - LINE_FADE.to)) / (1 - LINE_FADE.from))
}

// lineEnds writes the lines' ends from where the stars stand — every pair's
// two stars, the last as the first: a tour that says «1 link» draws it. The
// rest of `into`, past the pairs, is not the lines' and is not written.
export function lineEnds(pairs, positions, into) {
  for (const [e, [a, b]] of pairs.entries()) {
    into.set(positions.subarray(a * 3, a * 3 + 3), e * 6)
    into.set(positions.subarray(b * 3, b * 3 + 3), e * 6 + 3)
  }
  return into
}

// The quad a star is drawn in follows its light: a lit star keeps its radius
// and its halo; one at a half — the second ring at two hops — is two thirds of
// its radius with half its halo; one outside the lit set is a third of its
// radius and has no halo — a point, not a disc, so near the camera it does not
// cover the lit neighbourhood. The hover's dim and the search's take the same
// rule: both write the light.
const VERTEX = /* glsl */ `
attribute vec3 iPos;
attribute vec3 iColor;
attribute float iSize;
attribute float iFlag;
attribute float iLit;
attribute float iSeen;
attribute float iGrow;
attribute float iGlow;
attribute float iWarm;
uniform float uFit;
varying vec2 vUv;
varying vec3 vColor;
varying float vFlag;
varying float vLit;
varying float vDim;
varying float vGlow;
varying float vWarm;
void main() {
  float size = iLit >= 0.8 ? 1.0 : iLit >= 0.3 ? 0.6667 : 0.3333;
  vec4 mv = modelViewMatrix * vec4(iPos, 1.0);
  mv.xy += position.xy * iSize * ${QUAD.toFixed(1)} * size * iGrow;
  gl_Position = projectionMatrix * mv;
  // A star a page's frame has not seen is sent outside the clip volume.
  if (iSeen < 0.5) gl_Position = vec4(0.0, 0.0, 2.0, 1.0);
  vUv = position.xy * ${QUAD.toFixed(1)};
  vColor = iColor;
  vFlag = iFlag;
  vLit = iLit;
  vDim = clamp(1.3 - 0.5 * (-mv.z) / uFit, 0.35, 1.0);
  vGlow = iGlow;
  vWarm = iWarm;
}`
// A star's state — seen, its radius by a change (iGrow), its halo's light
// (iGlow) and how far its colour is turned to a white-warm (iWarm) — is the
// page's, and at rest it is no state: a one multiplies nothing away, a zero
// mixes nothing in, and the star is drawn as it is written here.
const FRAGMENT = /* glsl */ `
uniform vec3 uAccent;
uniform float uPulse;
varying vec2 vUv;
varying vec3 vColor;
varying float vFlag;
varying float vLit;
varying float vDim;
varying float vGlow;
varying float vWarm;
float band(float d, float a, float b) { return smoothstep(a - 0.03, a, d) - smoothstep(b, b + 0.03, d); }
void main() {
  float d = length(vUv);
  float hollow = mod(vFlag, 2.0);
  float trust = mod(floor(vFlag / 2.0), 2.0);
  float sel = mod(floor(vFlag / 4.0), 2.0);
  float edge = 1.0 - smoothstep(0.86, 1.0, d);
  float body = mix(1.0 - smoothstep(0.38, 0.9, d), edge * smoothstep(0.55, 0.66, d), hollow);
  float light = 1.0 - smoothstep(0.0, 0.7, d);
  vec3 own = mix(vColor, vec3(1.0, 0.93, 0.82), vWarm);
  vec3 col = mix(own, vec3(1.0), 0.5 * light * (1.0 - hollow)) * (1.0 + 0.5 * light);
  float ray = exp(-min(abs(vUv.x), abs(vUv.y)) * 19.0) * (1.0 - smoothstep(0.45, 1.58, d));
  float halo = (exp(-d * d * 1.6) + ray * 0.64) * (1.0 - body) * (1.0 - hollow) * (vLit >= 0.8 ? 1.0 : vLit >= 0.3 ? 0.5 : 0.0) * vGlow;
  float r = 1.0 + 0.12 * uPulse;
  float rings = max(trust * band(d, 1.28, 1.34), sel * band(d * r, 1.5, 1.6));
  float k = mix(0.1, 1.0, vLit) * vDim;
  gl_FragColor = vec4((col * body + vColor * halo + uAccent * rings) * k, (body + halo + rings) * k);
}`

const HAZE_VERTEX = /* glsl */ `
attribute vec3 iPos;
attribute vec3 iColor;
attribute float iSize;
attribute float iLit;
uniform float uFit;
uniform mat4 uRest; // the camera's view at the rest view
varying vec2 vUv;
varying vec3 vColor;
varying float vLit;
varying float vDim;
void main() {
  vec4 mv = modelViewMatrix * vec4(iPos, 1.0);
  mv.xy += position.xy * iSize;
  gl_Position = projectionMatrix * mv;
  vUv = position.xy;
  vColor = iColor;
  vLit = iLit;
  // A haze keeps at most the light it has at the rest view, wherever the
  // camera stands: at that view whole beyond half the fitted distance and as
  // the square of its depth nearer (view.js' hazeLight says it); and nearer
  // than its rest place the quad covers more of the stage, so its light is
  // spread over it as the square of the depths — a faint nebula of the ground
  // at every distance and under every state, never the ground itself.
  float rest = -(uRest * vec4(iPos, 1.0)).z;
  float atHand = clamp(rest / (0.5 * uFit), 0.0, 1.0);
  float nearer = clamp((-mv.z) / max(rest, 1e-6), 0.0, 1.0);
  vDim = clamp(1.3 - 0.5 * rest / uFit, 0.35, 1.0) * atHand * atHand * nearer * nearer;
}`
const HAZE_FRAGMENT = /* glsl */ `
varying vec2 vUv;
varying vec3 vColor;
varying float vLit;
varying float vDim;
void main() {
  float d = length(vUv);
  float a = exp(-d * d * 2.2) * (1.0 - smoothstep(0.75, 1.0, d)) * ${HAZE.toFixed(3)} * vLit * vDim;
  gl_FragColor = vec4(vColor * a, a);
}`
// The distant field: faint points on a sphere beyond the galaxy, one object
// made once at a load. A point is sized as the least star's would be at its
// depth — a fifth of it at the rest view —, and one under a pixel keeps a
// share of its ink, so it never flares to a whole pixel. The sky is behind it.
const FIELD_VERTEX = /* glsl */ `
uniform float uPx; // a point's diameter in the device's pixels at the fitted distance
uniform float uField; // the field's radius in the scene
varying float vShare;
void main() {
  vec4 mv = modelViewMatrix * vec4(position, 1.0);
  gl_Position = projectionMatrix * mv;
  gl_PointSize = uPx * uField / max(-mv.z, 1e-6);
  vShare = clamp(gl_PointSize, 0.0, 1.0);
}`
const FIELD_FRAGMENT = /* glsl */ `
uniform vec3 uInk;
varying float vShare;
void main() {
  float d = length(gl_PointCoord - 0.5) * 2.0;
  float a = (1.0 - smoothstep(0.0, 1.0, d)) * ${FIELD_INK.toFixed(1)} * vShare;
  gl_FragColor = vec4(uInk * a, a);
}`

// linear is a colour of the canvas's tokens in the shader's space: OKLCH to
// linear sRGB, clipped to the gamut. A hue is a type's place around the wheel.
export function linear(l, c, h) {
  const a = c * Math.cos((h * Math.PI) / 180)
  const b = c * Math.sin((h * Math.PI) / 180)
  const L = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const M = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const S = (l - 0.0894841775 * a - 1.291485548 * b) ** 3
  const clip = (v) => Math.max(0, Math.min(1, v))
  return [clip(4.0767416621 * L - 3.3077115913 * M + 0.2309699292 * S), clip(-1.2684380046 * L + 2.6097574011 * M - 0.3413193965 * S), clip(-0.0041960863 * L - 0.7034186147 * M + 1.707614701 * S)]
}

// paint reads the canvas's tokens once, into a plain record: a token of the
// page's is any CSS colour, so it is read through a pixel — the browser's
// own parser — and the star's are OKLCH's parts, as the flat Map reads them.
// The accent and the ring are the canvas's own overrides, as the flat map's
// dark canvas had them; the ice colour is the near edges'. poster is the
// canvas's poster as a 2D context takes it: the sky is painted over it.
export function paint(canvas) {
  const css = getComputedStyle(canvas)
  const token = (name) => css.getPropertyValue(name).trim()
  const px = document.createElement('canvas')
  px.width = px.height = 1
  const ctx = px.getContext('2d', { willReadFrequently: true })
  const srgb = (name) => {
    ctx.clearRect(0, 0, 1, 1)
    ctx.fillStyle = '#000'
    ctx.fillStyle = token(name) || '#000'
    ctx.fillRect(0, 0, 1, 1)
    const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data
    return new THREE.Color().setRGB(r / 255, g / 255, b / 255, THREE.SRGBColorSpace)
  }
  const num = (name, fallback) => parseFloat(token(name)) || fallback
  return {
    chroma: num('--star-chroma', 0.11),
    light: { stable: num('--star-stable-l', 0.6), draft: num('--star-draft-l', 0.8), gone: num('--star-gone-l', 0.66) },
    accent: srgb('--color-accent'),
    ink: srgb('--poster-ink'), // the stage is dark in both themes: its lines take the poster's ink
    ice: srgb('--graph-ice'),
    stage: srgb('--poster'),
    poster: token('--poster') || '#000',
    body: token('--font-body'),
    mono: token('--font-mono'),
  }
}

// starState writes what a page's frame says of its stars into the draw's
// arrays — `draw`, a star each: seen, grow, glow and warm. In `st` every
// array is optional and the state itself may be absent: one absent is at
// rest — seen, whole, at one, in its own colour. Returns whether what is
// seen changed, for what is named over the canvas follows it.
export function starState(st, draw) {
  let seen = false
  for (let i = 0; i < draw.seen.length; i++) {
    const was = draw.seen[i]
    draw.seen[i] = st && st.seen ? st.seen[i] : 1
    draw.grow[i] = st && st.grow ? st.grow[i] : 1
    draw.glow[i] = st && st.glow ? st.glow[i] : 1
    draw.warm[i] = st && st.warm ? st.warm[i] : 0
    if (was !== draw.seen[i]) seen = true
  }
  return seen
}

// warmDue says whether a frame asks for the warm frame (createGraph): the
// effects were not warmed yet, the layout is at rest — every post applied and
// no glide and no arrival —, and no Replay plays. A Replay's record says
// whether it plays; a graph with no Replay hands null. The galaxy turning of
// itself is a rest — a play, a glide and an arrival are what is not —, and so
// is the pointer over the canvas: nothing of either is read here. A layout
// still assembling is no rest, though its queue of posts stand empty: before
// the worker's first post, and between two of its batches, no frame asks.
export function warmDue(warmed, rest, clock, head, posts, glide, arrival) {
  return !warmed && rest && !(clock && clock.playing) && head >= posts && !glide && !arrival
}

// warmDraws says whether the warm frame draws now (createGraph): the effects
// are not warmed yet, the graph is live, its canvas in view, the tab shown,
// and at rest as at the ask — a play of the posts, a glide, an arrival,
// another graph's assembly or a Replay's play may have begun since the frame
// that asked for it, and a second warm frame may stand behind the first: a
// frame registered before the warm frame asks again. Where it draws nothing it
// is warm no sooner, and the next frame at rest asks again. The turn is not
// read: the warm frame draws over a turning galaxy as over a standing one.
export function warmDraws(warmed, live, inView, hidden, rest, clock, head, posts, glide, arrival) {
  return !warmed && live && inView && !hidden && rest && !(clock && clock.playing) && head >= posts && !glide && !arrival
}

// unpixel is where a point of the camera's own space stands in the scene —
// cx and cy across its view, d in front of it —, read through the camera's
// own matrix (e: its elements, in column order) and written into out. Nothing
// is made here.
export function unpixel(e, cx, cy, d, out) {
  const w = e[3] * cx + e[7] * cy - e[11] * d + e[15]
  for (let a = 0; a < 3; a++) out[a] = (e[a] * cx + e[4 + a] * cy - e[8 + a] * d + e[12 + a]) / w
  return out
}

// createGraph makes the scene on `canvas`; `layer` is where the titles and
// the hovered star's card are written. The options are the page's ear:
// onHover(i) under the pointer (-1 for none), onOpen(i) for a click on a
// star, onPhase('running' | 'rest' | 'failed'), progress(0..1) while the
// layout runs, onFallback(reason) and facts(i), the hovered star's line;
// quiet — a hover names no card and dims nothing (the Replay's).
export function createGraph(canvas, layer, options) {
  const out = {
    nodes() {},
    lines() {},
    match() {},
    constellations() {},
    select() {},
    frame() {},
    hops() {},
    focus() {},
    fit() {},
    zoom() {},
    orbit() {},
    pan() {},
    motion() {},
    turn() {},
    tour() {},
    input() {},
    land() {},
    state() {},
    replay() {},
    dispose() {},
  }
  let renderer
  try {
    renderer = new THREE.WebGLRenderer({ canvas, antialias: true, powerPreference: 'high-performance' })
  } catch {
    options.onFallback('webgl')
    return out
  }
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2))
  const reduced = window.matchMedia('(prefers-reduced-motion: reduce)')
  let motionOn = !reduced.matches
  let live = true
  let inView = true
  let raf = 0
  let moved = false // the person moved the camera: a post no longer refits it
  let width = 1
  let height = 1
  let fit = 1
  let n = 0
  let nodes = []
  let radii = null
  let island = null // a star with no line: framed apart at rest
  let positions = null // the instance attribute: x, y, z a star
  let screen = null // x, y, the radius on the canvas and the distance, a star
  let lit = null // what each instance is drawn at
  let nbr = null // the active star's neighbourhood: the star and its one-hop neighbours
  let ring = null // the neighbours' neighbours, lit at two hops
  let dim = null // what is drawn under a half: named by no label
  let chosen = null // a constellation the legend chose: its stars lit, the rest dimmed
  let frameState = null // the state a page gives its stars (out.state): a hollow is the frame's, beside the node's own status
  let draw = null // the draw's own: seen, grow, glow and warm, a star each
  let fx = null // the effects' arrays (effects.js), made with a graph
  let shown = null // the effects' objects, as the scene shows them
  let warmed = false // the effects' programs were made in a frame of the load (warmFrame), set once that frame drew
  let clockState = null // a Replay's clock (out.replay): what stands is stepped into the effects before every frame
  let actors = null // the actors whose colours were made: a new record of them is made again
  let actorColour = new Float32Array(0) // an actor's colour, three of the array, in linear light
  const camAt = new Float32Array(3) // where the camera stands, as a step reads it
  const HEAD = 3.5 // a comet's head, in pixels of the canvas
  let focusMask = null // the mask a constellation's stars are written into
  let tourMask = null // the mask a tour's constellation is written into: the page's own keeps its buffer
  let maskTaken = false // the page's first search mask was taken: it is no input
  let hops = 0 // how far an opened star's neighbourhood is lit
  const frameBall = new Float32Array(4) // the ball a flight frames
  const glideFrom = new Float32Array(4) // a glide's start: the target and the distance
  const glideTo = new Float32Array(4) // its end
  const glideDir = new THREE.Vector3() // the direction the camera looks from, kept through a glide
  let glide = null // a glide under way: the clock of its first frame; null at rest
  const turn = newTurn() // whether the galaxy turns at rest of itself, and whether «Turn» stands pressed
  let turnedAt = 0 // the clock of the turn's last rendered frame
  let placedAt = 0 // the clock of the written layer's last placement while the galaxy turns
  let visit = -1 // the star the tour stops at: its neighbourhood lit as an opened star's, at one hop
  let pageChosen = null // the constellation the page chose, given back when a tour ends
  let tour = null // a tour under way: its stops and the stop it is at
  let dwell = 0 // the clock of the rest at a stop
  let pairs = []
  let near = false
  let match = null
  let hovered = -1
  let selected = -1
  let hubs = [] // the stars by their links, the most linked first
  let sky = null // the base's sky, a texture made once at a graph's load
  let skyHue = 0 // its hue: a haze's is this turned by the golden angle a rank
  let arrival = null // the arrival under way: the clock of its first frame and the places the stars travel to; null once landed
  let arriveWanted = true // no input came before the layout's rest: the galaxy arrives; after one it stands whole
  let start = null // where each star begins its travel, x y and z: made once for a graph
  let lag = null // when each star's travel begins, in milliseconds: made once for a graph
  let glow = null // what each star's halo is drawn at: the page's glow by the breathing of a named star
  let labelled = null // the stars a label stands on: breathed while frames are drawn
  let namedCount = 0
  let driftAt = 0 // the clock of the last frame drawn: the sky turns between two of them
  let driftDeg = 0 // how far the sky's dome has turned, in degrees
  let groups = [] // the constellations, as the page found them: the biggest first
  let names = null // their names by community, as the page read them from the hubs' titles
  let hazeGroups = [] // those of three stars and more, each with its ball and its place on the canvas
  let linkedCentre = null // the linked stars' centre at rest, x y and z: a constellation is named away from it
  const linkedBall = new Float32Array(4) // the centre as a ball, to be put on the canvas
  const centrePlace = new Float32Array(4) // its place on the canvas
  let worker = null
  let posts = []
  let head = 0
  let clock = 0 // the frame that found the first post waiting: the posts are due by the clock from it
  let atRest = false
  let pulse = 0
  const tokens = paint(canvas)
  const scene = new THREE.Scene()
  scene.background = tokens.stage.clone()
  const camera = new THREE.PerspectiveCamera(FOV, 1, 0.1, 100)
  camera.position.set(0, 0.33, 0.94)
  const controls = new OrbitControls(camera, canvas)
  controls.enableDamping = false
  controls.minPolarAngle = 0.05
  controls.maxPolarAngle = Math.PI - 0.05
  const composer = new EffectComposer(renderer)
  const bloom = new UnrealBloomPass(new THREE.Vector2(1, 1), BLOOM.strength, BLOOM.radius, BLOOM.threshold)
  composer.addPass(new RenderPass(scene, camera))
  composer.addPass(bloom)
  composer.addPass(new OutputPass())
  const uniform = { uFit: { value: 1 }, uRest: { value: new THREE.Matrix4() }, uAccent: { value: tokens.accent }, uPulse: { value: 0 } }
  const stars = new THREE.InstancedBufferGeometry()
  stars.setAttribute('position', new THREE.Float32BufferAttribute([-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, 1, 0], 3))
  stars.setIndex([0, 1, 2, 0, 2, 3])
  const material = new THREE.ShaderMaterial({ vertexShader: VERTEX, fragmentShader: FRAGMENT, uniforms: uniform, transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false })
  const mesh = new THREE.Mesh(stars, material)
  mesh.frustumCulled = false
  mesh.renderOrder = 1
  scene.add(mesh)
  // The hazes: a quad a constellation, additive and faint, drawn first —
  // under the lines and the stars — and hidden until the graph is at rest.
  let haze = null
  const hazeMaterial = new THREE.ShaderMaterial({ vertexShader: HAZE_VERTEX, fragmentShader: HAZE_FRAGMENT, uniforms: uniform, transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false, blending: THREE.AdditiveBlending })
  const hazeMesh = new THREE.Mesh(new THREE.InstancedBufferGeometry(), hazeMaterial)
  hazeMesh.frustumCulled = false
  hazeMesh.renderOrder = -1
  hazeMesh.visible = false
  scene.add(hazeMesh)
  // The distant field: one object made once at a load, its one array written
  // again for a base — the count by the stage — and out of the drawing until
  // a graph stands. Drawn first of all the scene's own: the sky is the
  // renderer's background, behind it.
  const fieldGeometry = new THREE.BufferGeometry()
  const fieldArray = new Float32Array(FIELD_POINTS * 3)
  fieldGeometry.setAttribute('position', new THREE.BufferAttribute(fieldArray, 3))
  const fieldUniform = { uPx: { value: 0 }, uField: { value: FIELD_RADIUS }, uInk: { value: tokens.ink } }
  const fieldMaterial = new THREE.ShaderMaterial({ vertexShader: FIELD_VERTEX, fragmentShader: FIELD_FRAGMENT, uniforms: fieldUniform, transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false })
  const field = new THREE.Points(fieldGeometry, fieldMaterial)
  field.frustumCulled = false
  field.renderOrder = -2
  field.visible = false
  scene.add(field)
  let fieldAt = '' // the count and the hue the places were last written for
  const wires = new THREE.BufferGeometry()
  const ink = new THREE.LineBasicMaterial({ vertexColors: true, transparent: true, depthTest: false, depthWrite: false })
  const linesMesh = new THREE.LineSegments(wires, ink)
  linesMesh.frustumCulled = false
  scene.add(linesMesh)
  const matrix = new THREE.Matrix4()
  const offset = new THREE.Vector3()
  const spherical = new THREE.Spherical()
  const panBy = new THREE.Vector3()

  // A quiet hover (a page's option) names no star and dims nothing: the
  // page writes its own line under the canvas. The hover is found and
  // reported all the same, and a click opens.
  const quiet = () => Boolean(options.quiet)
  // The written layer: a pool of spans, shown as they are used.
  const spans = []
  const span = (k, cls) => {
    if (!spans[k]) {
      spans[k] = document.createElement('span')
      spans[k].className = cls
      layer.appendChild(spans[k])
    }
    return spans[k]
  }
  const hide = (k) => {
    const s = spans[k]
    if (s) s.hidden = true
  }
  const place = (s, box, text) => {
    s.hidden = false
    if (text && s.textContent !== text) s.textContent = text
    s.style.transform = `translate(${Math.round(box.x)}px, ${Math.round(box.y)}px)`
    if (box.w !== undefined) s.style.width = `${Math.round(box.w)}px`
  }
  // The layer is hidden while the graph assembles and while the camera is
  // moved by hand, and shown at rest: newCurtain says which stands.
  const curtain = newCurtain()
  const showLayer = () => layer.classList.toggle('is-moving', curtain.hidden)
  const ruler = document.createElement('canvas').getContext('2d')
  const measure = (text, font) => {
    ruler.font = font
    return ruler.measureText(text).width
  }
  // relabel writes what stands over the canvas. The card first, then the
  // labels labels.js claims; what is not used is hidden.
  const relabel = () => {
    if (!n || !atRest || arrival) return // the names come after the landing
    const title = (i) => nodes[i].title || nodes[i].path
    const over = quiet() ? -1 : hovered // the star the layer names as hovered
    // A constellation is named by its hub's title, as the page read it.
    const name = (g) => (names && names[g.id]) || title(g.hub)
    const body = `600 13px ${tokens.body}`
    const mono = `12px ${tokens.mono}`
    let used = 1 // the card's place is the first; the labels follow it
    let card = null
    if (over >= 0) {
      const w = Math.min(width - 36, Math.max(CARD_MIN_WIDTH, Math.max(measure(title(hovered), body), measure(nodes[hovered].path, mono)) + 20))
      card = { w, h: CARD_HEIGHT }
    }
    // A constellation is named beside its outermost star, as projectAll
    // placed it on the canvas, away from the linked centre: the six biggest
    // after the hubs, labels.js says which stand. The name's width is the
    // width of the text the layer writes.
    const seen = []
    for (const h of hazeGroups) {
      if (!(h.place[3] > 0) || h.place[2] < CONSTELLATION_RADIUS) continue
      if (chosen && chosen[h.group.hub]) continue // a constellation chosen is named by the legend alone
      const o = h.rim * 4
      if (!(screen[o + 3] > 0)) continue
      seen.push({ hub: h.group.hub, id: h.group.id, size: h.group.size, x: screen[o], y: screen[o + 1], r: screen[o + 2], cx: centrePlace[0], cy: centrePlace[1], rad: h.place[2], d: screen[o + 3], w: measure(`${name(h.group)} · ${h.group.size}`, body) + 8 })
    }
    // An opened star is named whatever dims it — by a search whose query
    // stands after a pick of the finder, as after a walk of the trail.
    const named = selected >= 0 ? selected : visit // the star whose neighbourhood is named: the page's, else the tour's
    const { labels, card: box } = placeLabels({ screen, hubs, hovered: over, selected: named, kin: kinOf(named), match, dim, pinned: selected >= 0 ? (hops > 0 ? selected : -1) : visit, width, height, measure: (i) => measure(title(i), body) + 8, card, constellations: seen })
    if (box) {
      // The card is one box of three lines: the title, the path and the facts.
      if (!spans[0]) {
        spans[0] = document.createElement('span')
        spans[0].className = 'graph-card'
        for (const cls of ['graph-card-title', 'graph-card-path', 'graph-card-facts']) {
          const line = document.createElement('span')
          line.className = cls
          spans[0].appendChild(line)
        }
        layer.appendChild(spans[0])
      }
      const [head, where, facts] = spans[0].children
      head.textContent = title(hovered)
      where.textContent = nodes[hovered].path
      facts.textContent = options.facts(hovered)
      place(spans[0], box)
    } else hide(0)
    for (const l of labels) {
      const s = span(used++, 'graph-label' + (l.kind === 'kin' ? ' is-kin' : l.kind === 'constellation' ? ' is-constellation' : ''))
      place(s, l, l.kind === 'constellation' ? `${(names && names[l.community]) || title(l.hub)} · ${l.size}` : title(l.i))
    }
    for (let k = used; k < spans.length; k++) hide(k)
    // The stars a label stands on breathe while frames are drawn; one that
    // lost its label stands at its own glow again. The next frame writes both.
    if (glow) for (let k = 0; k < namedCount; k++) glow[labelled[k]] = draw.glow[labelled[k]]
    namedCount = 0
    for (const l of labels) if (l.i !== undefined) labelled[namedCount++] = l.i
    if (glow) stars.attributes.iGlow.needsUpdate = true
  }
  // kinOf is a star's neighbours over the lines on the canvas.
  const kinOf = (i) => {
    const out = []
    if (i < 0) return out
    for (const [a, b] of pairs) {
      if (a === i) out.push(b)
      else if (b === i) out.push(a)
    }
    return out
  }

  // focusOf is the star whose neighbourhood is lit: the hovered one, else the
  // selected one.
  const focusOf = () => (hovered >= 0 ? hovered : visit >= 0 ? visit : selected)

  // The pointer: a hover is the star under it, a click without a drag opens it.
  // Its last place on the canvas is kept: a camera moved by the engine — a
  // glide, a fit — moves the stars under a pointer that did not move, and the
  // hover is read again there (rehover), so no star stays hovered that is not
  // under the pointer and the hubs are named again when none is.
  let pointer = null
  let down = null
  const hoverAt = (i) => {
    if (i === hovered) return
    hovered = i
    relight()
    relabel()
    options.onHover(i)
  }
  const rehover = () => {
    if (!pointer || !atRest || !n) return
    hoverAt(starAt(screen, pointer.x, pointer.y, pickMask()))
  }
  // pickMask is what a pointer may find: the frame's seen stars where a
  // page's frame stands — a star not yet born is under no pointer —, else the
  // search's matches.
  const pickMask = () => (frameState && frameState.seen ? frameState.seen : match)
  // turning says whether the galaxy turns now: at rest, of itself or by
  // «Turn», with nothing opened — no star, no constellation, no search — and
  // the pointer not over the canvas; never under reduced motion, never while
  // the layout runs or a tour does.
  // free says whether the page lets the galaxy turn: at rest with its layout
  // shown, nothing opened, no search. The pointer is not the page's.
  const free = () => turnable({ rest: atRest && !arrival, shown: head >= posts.length, selected, chosen, match })
  // reportTurn tells the page how «Turn» stands — pressed, and pressable:
  // where the page lets the galaxy turn, or under a tour, which a press ends.
  // Where the galaxy would not turn the page disables the button, so it is
  // never pressed for nothing. The page is told on a change alone: the page
  // asks at every render.
  let toldTurn = { pressed: null, can: null }
  const reportTurn = () => {
    const pressed = turn.pressed
    const can = Boolean(tour) || free()
    if (pressed === toldTurn.pressed && can === toldTurn.can) return
    toldTurn = { pressed, can }
    options.onTurn(pressed, can)
  }
  const turning = () => !tour && turn.on && motionOn && free() && !pointer && hovered < 0
  // wake asks for a frame when the galaxy turns: the turn keeps the frames
  // coming while it lasts.
  const wake = () => {
    if (turning()) need()
  }
  // byInput is any input — a pointer down, a wheel or a key on the canvas, a
  // control of the page: it ends the turn, «Turn» left unpressed, and a tour
  // where the input took it.
  const byInput = () => {
    arriveWanted = false // an input before the layout's rest: the galaxy will stand whole at it
    endArrival() // and under the arrival: the stars at their places at once
    const turned_ = turnedAt > 0 // the galaxy was turning: its names are placed once more where it stands
    turn.input()
    turnedAt = 0
    if (tour) endTour(false)
    else if (turned_) relabel()
    reportTurn()
  }
  // projectAll writes the screen's places and the lines' ends from where the
  // camera stands.
  const projectAll = () => {
    if (!n) return
    camera.updateMatrixWorld()
    matrix.multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse)
    project(positions, radii, matrix, scaleOf(height), width, height, screen)
    for (const h of hazeGroups) projectBall(h.ball, matrix, scaleOf(height), width, height, h.place)
    if (linkedCentre) projectBall(linkedBall, matrix, scaleOf(height), width, height, centrePlace)
    lineEnds(pairs, positions, wires.attributes.position.array)
    wires.attributes.position.needsUpdate = true
  }

  // opened says whether the page's choice lights the canvas with nothing
  // under the pointer: an opened star's hops, or a constellation chosen. A
  // hover keeps its own rule over both.
  const opened = () => hovered < 0 && hops > 0 && selected >= 0
  const picked = () => hovered < 0 && Boolean(chosen)
  // hood says whether a neighbourhood is lit as an opened star's at one hop:
  // the opened star's, or the star the tour stops at.
  const hood = () => opened() || visit >= 0
  // relight says at what each star and each line is drawn: the search's
  // matches, the hover's neighbourhood, the selection's ring, the hops of an
  // opened star, and a line's length against the graph's spread. An opened
  // star's neighbourhood and a constellation chosen are lit whatever the
  // search — the query that found a star stands after its pick, and the
  // search dims what the choice leaves, never the choice's own. Called on a
  // change, never in a frame of its own.
  const relight = () => {
    if (!n) return
    const focus = focusOf()
    nbr.fill(0)
    if (focus >= 0) {
      nbr[focus] = 1
      for (const j of kinOf(focus)) nbr[j] = 1
    }
    // At two hops the neighbours' neighbours are lit too, at a half.
    ring.fill(0)
    if (opened() && hops === 2)
      for (const j of kinOf(selected))
        for (const k of kinOf(j)) if (!nbr[k]) ring[k] = 1
    const kept = hood() || picked()
    const over = quiet() ? -1 : hovered // a quiet hover lights nothing down
    const flags = stars.attributes.iFlag.array
    for (let i = 0; i < n; i++) {
      const bySearch = match ? (match[i] ? 1 : 0.1) : 1
      const byChoice = over >= 0 ? (nbr[i] ? 1 : 0.1) : chosen ? (chosen[i] ? 1 : 0.1) : hood() ? (nbr[i] ? 1 : ring[i] ? 0.5 : 0.1) : 1
      lit[i] = lightAt(bySearch, byChoice, kept)
      dim[i] = lit[i] < 0.5 || (frameState && frameState.seen && !frameState.seen[i]) ? 1 : 0
      flags[i] = (nodes[i].status === 'deprecated' || (frameState && frameState.hollow && frameState.hollow[i]) ? HOLLOW : 0) | (RING.has(nodes[i].trust_tier) ? TRUST : 0) | (i === selected ? SELECTED : 0)
    }
    stars.attributes.iLit.needsUpdate = true
    stars.attributes.iFlag.needsUpdate = true
    inkHaze()
    inkLines()
  }
  // inkHaze says at what each haze is drawn (hazeOf, pure): whole, under a
  // search the share of its stars that match, nothing under an opened star's
  // hops, and its own alone under a constellation chosen.
  const inkHaze = () => {
    if (!haze) return
    const lit = haze.attributes.iLit.array
    const state = { match, opened: hood(), chosen }
    for (let k = 0; k < hazeGroups.length; k++) lit[k] = hazeOf(hazeGroups[k].group.stars, state)
    haze.attributes.iLit.needsUpdate = true
  }
  // writeHaze gives the constellations their attributes from the positions as
  // they stand: a haze a community of three stars and more, at the centre of
  // its stars, as wide as a third beyond the farthest of them, tinted at a
  // hue of its own. Called when the graph comes to rest and when the
  // communities change — never in a frame's path.
  const writeHaze = () => {
    if (haze) haze.dispose()
    haze = new THREE.InstancedBufferGeometry()
    const kept = groups.filter((g) => g.size >= HAZE_MIN)
    // A constellation's outermost star is the one farthest from the linked centre.
    const linked = ballOf(positions, island)
    linkedCentre = linked.centre
    linkedBall.set([...linked.centre, 0])
    const pos = new Float32Array(kept.length * 3)
    const size = new Float32Array(kept.length)
    const colour = new Float32Array(kept.length * 3)
    hazeGroups = kept.map((g, k) => {
      const ball = new Float32Array(4)
      ballOfStars(positions, g.stars, ball)
      pos.set(ball.subarray(0, 3), k * 3)
      size[k] = ball[3] * HAZE_SPAN
      colour.set(linear(HAZE_LIGHT, HAZE_CHROMA, (skyHue + k * HAZE_TURN) % 360), k * 3)
      return { group: g, ball, place: new Float32Array(4), rim: rimOf(positions, g.stars, linkedCentre) }
    })
    haze.setAttribute('position', new THREE.Float32BufferAttribute([-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, 1, 0], 3))
    haze.setIndex([0, 1, 2, 0, 2, 3])
    haze.setAttribute('iPos', new THREE.InstancedBufferAttribute(pos, 3))
    haze.setAttribute('iColor', new THREE.InstancedBufferAttribute(colour, 3))
    haze.setAttribute('iSize', new THREE.InstancedBufferAttribute(size, 1))
    haze.setAttribute('iLit', new THREE.InstancedBufferAttribute(new Float32Array(kept.length), 1))
    haze.instanceCount = kept.length
    hazeMesh.geometry = haze
    hazeMesh.visible = atRest && kept.length > 0
    inkHaze()
  }
  // inkLines says at what each line is drawn: the lines of the lit
  // neighbourhood in the accent — of the hovered star; of an opened star,
  // every line among its lit stars, and to its second ring at a half; of a
  // constellation chosen, among its stars — the rest by the search, the hover
  // and their length against the graph's spread. Nothing changes the search, the hover,
  // the selection or the lines without a relight, so what this reads of them
  // stands. A post of the layout moves the lines and nothing else, and each
  // is followed by this alone — a line is dimmed as it is seen to lengthen,
  // not when the graph comes to rest. A page's frame decides whether a line
  // is on the stage at all (lineOnStage): one with an end the frame has not
  // seen — a Replay's star not yet born — is drawn at nothing, whatever the
  // neighbourhood; the still leaves the same line out.
  const inkLines = () => {
    const focus = focusOf()
    const over = quiet() ? -1 : hovered // a quiet hover dims no line
    const c = wires.attributes.color.array
    const base = near ? tokens.ice : tokens.ink
    const alpha = near ? NEAR_ALPHA : INK_ALPHA
    const spread = extent(positions) // the graph's spread, a line's length read against it
    const seen = frameState && draw ? draw.seen : null
    for (const [e, [a, b]] of pairs.entries()) {
      const toRing = opened() && hops === 2 && ((ring[a] && nbr[b]) || (nbr[a] && ring[b]))
      const joined = picked() ? chosen[a] && chosen[b] : hood() ? (nbr[a] && nbr[b]) || toRing : (a === focus && nbr[b]) || (b === focus && nbr[a])
      const both = !match || (match[a] && match[b])
      const o = a * 3
      const p = b * 3
      const fade = joined ? 1 : lineFade(Math.hypot(positions[o] - positions[p], positions[o + 1] - positions[p + 1], positions[o + 2] - positions[p + 2]), spread)
      const k = (joined ? toRing ? LIT_ALPHA / 2 : LIT_ALPHA : alpha * fade * (match ? (both ? 1 : 0.1) : 1) * (over >= 0 || hood() || picked() ? 0.1 : 1)) * lineOnStage(seen, a, b)
      const col = joined ? tokens.accent : base
      c[e * 8] = c[e * 8 + 4] = col.r
      c[e * 8 + 1] = c[e * 8 + 5] = col.g
      c[e * 8 + 2] = c[e * 8 + 6] = col.b
      c[e * 8 + 3] = c[e * 8 + 7] = k
    }
    wires.attributes.color.needsUpdate = true
  }

  // writeField writes the field's places for the base's hue at the count the
  // stage allows, into the array made once: again when either changes.
  const writeField = () => {
    const count = fieldCount(width, window.devicePixelRatio || 1)
    const at = `${count}:${skyHue}`
    if (at === fieldAt) return
    fieldAt = at
    fieldPlaces(count, skyHue, fieldArray)
    fieldGeometry.setDrawRange(0, count)
    fieldGeometry.attributes.position.needsUpdate = true
  }
  // sizeField says how large a point of the field is: a fifth of the least
  // star's radius at the rest view, in the device's pixels.
  const sizeField = () => {
    if (!n || !radii) return
    let least = Infinity
    for (let i = 0; i < n; i++) if (radii[i] < least) least = radii[i]
    fieldUniform.uPx.value = Number.isFinite(least) ? (2 * FIELD_SIZE * least * scaleOf(height) * renderer.getPixelRatio()) / fit : 0
  }
  // placeField sets the field against the camera at a parallax: it follows
  // nine tenths of the camera's orbit from the rest view and of the target's
  // way, so it turns by a tenth of the orbit and reads as depth behind the
  // galaxy. Its radius is the fitted distance's (refit).
  const fieldBase = new THREE.Vector3()
  const fieldDir = new THREE.Vector3()
  const fieldQ = new THREE.Quaternion()
  const restDir = new THREE.Vector3(0, Math.sin(VIEW_ELEVATION), Math.cos(VIEW_ELEVATION))
  const placeField = () => {
    if (!n) return
    const follow = 1 - FIELD_PARALLAX
    field.position.set(fieldBase.x + (controls.target.x - fieldBase.x) * follow, fieldBase.y + (controls.target.y - fieldBase.y) * follow, fieldBase.z + (controls.target.z - fieldBase.z) * follow)
    fieldDir.copy(camera.position).sub(controls.target).normalize()
    fieldQ.setFromUnitVectors(restDir, fieldDir)
    field.quaternion.identity().slerp(fieldQ, follow)
  }
  // breathe draws the named stars' halos while frames are drawn: each at its
  // own glow by a tenth more and less over four seconds, in the phase of its
  // index. At rest no frame is asked for, and nothing breathes.
  const breathe = (t) => {
    if (!namedCount || !glow) return
    for (let k = 0; k < namedCount; k++) {
      const i = labelled[k]
      glow[i] = draw.glow[i] * breath(i, n, t, motionOn)
    }
    stars.attributes.iGlow.needsUpdate = true
  }
  // drift turns the sky's dome while frames are drawn — a degree a minute of
  // the time between two drawn frames (sky.js) — and never under reduced motion.
  const drift = (t) => {
    if (sky) {
      if (driftAt) driftDeg = skyTurn(driftDeg, t - driftAt, motionOn)
      sky.offset.x = skyOffset(driftDeg)
    }
    driftAt = t
  }
  // surround is what stands around the galaxy by the frame's clock, before a
  // frame is drawn. At perfect rest no frame is asked for, so none of it moves.
  const surround = (t) => {
    placeField()
    breathe(t)
    drift(t)
  }
  // beginArrival starts the arrival at the layout's rest: the stars stand at
  // their starts and travel to `places` — the worker's own array, kept —, the
  // lines hidden, and the hazes, the names, the page's rest and the turn
  // wait for the landing. Nothing begins under reduced motion, after an
  // input, or on a quiet stage — the Replay's, whose still covers the engine
  // until rest —: the galaxy stands whole, and false is answered. The arrays
  // are made once for a graph.
  const beginArrival = (places) => {
    arrival = null
    if (!motionOn || !arriveWanted || quiet() || !n) return false
    if (!lag || lag.length !== n) {
      start = new Float32Array(n * 3)
      lag = new Float32Array(n)
    }
    planArrival(places, linkedCentre, start, lag)
    arrivalStep(0, start, places, lag, positions)
    stars.attributes.iPos.needsUpdate = true
    ink.opacity = 0
    hazeMesh.visible = false
    arrival = { at: 0, places }
    return true
  }
  // endArrival lands the galaxy — by the arrival's end and by any input: the
  // stars at their places, the lines whole, the hazes shown, the layer and
  // its names placed, the page told the graph is at rest, and the turn at
  // rest free to begin.
  const endArrival = () => {
    if (!arrival) return
    positions.set(arrival.places)
    stars.attributes.iPos.needsUpdate = true
    ink.opacity = 1
    hazeMesh.visible = Boolean(haze) && haze.instanceCount > 0
    arrival = null
    curtain.rest()
    showLayer()
    projectAll()
    rehover()
    relabel()
    options.onPhase('rest')
    wake()
    reportTurn()
  }
  const frame = (t) => {
    raf = 0
    if (!live || !inView || document.hidden) return
    if (head < posts.length) {
      if (!clock) clock = t
      const through = dueThrough(posts, head, t - clock)
      while (head < posts.length && head <= through) apply(head++)
      pulse = 0
    } else if (glide) {
      // A glide: the target and the distance eased over its span, then the
      // layer is shown again.
      if (!glide.at) glide.at = t
      const k = glideStep((t - glide.at) / GLIDE_MS)
      glideTo_(k)
      pulse = 0
      if (k >= 1) {
        glide = null
        curtain.end()
        showLayer()
        projectAll() // the labels are placed by the view the glide ends in
        rehover()
        relabel()
        if (tour) restAt() // the tour stands at the stop it reached
      }
    } else if (arrival) {
      // The arrival: each star travels from its start toward its place, the
      // lines fade in over the last half, and the last frame lands it.
      if (!arrival.at) arrival.at = t
      const ms = Math.min(t - arrival.at, ARRIVAL_MS)
      arrivalStep(ms, start, arrival.places, lag, positions)
      stars.attributes.iPos.needsUpdate = true
      ink.opacity = lineShare(ms)
      pulse = 0
      if (ms >= ARRIVAL_MS) endArrival()
    } else if (turning()) {
      // The turn renders at most thirty frames a second — a frame that comes
      // sooner renders nothing — and the written layer is placed at most ten
      // times a second, and once at the turn's first frame: the names stay
      // beside their stars, as slowly as they move.
      if (turnedAt && t - turnedAt < TURN_FRAME) {
        raf = requestAnimationFrame(frame)
        return
      }
      const first = !turnedAt
      turnBy(turnedAt ? Math.min((t - turnedAt) / 1000, 1 / 20) : 0)
      turnedAt = t
      uniform.uPulse.value = 0
      projectAll()
      if (first || t - placedAt >= TURN_LABEL_FRAME) {
        relabel()
        placedAt = t
      }
      surround(t)
      stepReplay()
      composer.render()
      askWarm()
      raf = requestAnimationFrame(frame)
      return
    } else if (selected >= 0 && motionOn) pulse = 0.5 - 0.5 * Math.cos((t * 2 * Math.PI) / PULSE_MS)
    uniform.uPulse.value = pulse
    projectAll()
    surround(t)
    stepReplay()
    composer.render()
    askWarm()
    if (head < posts.length || glide || arrival || (selected >= 0 && motionOn)) raf = requestAnimationFrame(frame)
  }
  // askWarm asks for the warm frame after a frame at rest drew — the turning
  // frame's too: the galaxy turning of itself is a rest for the warm (no play
  // runs, no glide, no arrival), and a canvas back in view in a turn is warm
  // at its next frame. The effects' programs are made once, in the frame after
  // the first at rest (effects.js: warm). A Replay that plays is no rest: the
  // warm is asked for again at the frame at rest that comes after the play.
  // A frame that drew nothing asks nothing.
  const askWarm = () => {
    if (shown && warmDue(warmed, atRest, clockState, head, posts.length, glide, arrival)) {
      requestAnimationFrame(warmFrame)
    }
  }
  // warmFrame draws the effects shown and empty, once — their programs are
  // linked and read here, at the load, not at the first event of a play, where
  // each read stands before a frame — and then the frame at rest again with
  // what stands in them: a glow or a thread a page wrote while the warm
  // waited — a Replay paused on a read — stays on the canvas after it, under
  // reduced motion too, where no frame of a turn follows to draw it. Both
  // draws are one frame's: the browser shows the second alone. The frame is
  // warm once it drew: out of the view, hidden, or with the rest gone since
  // the frame that asked for it — a glide, a play or another graph begun —,
  // nothing is drawn, and the next frame at rest asks again.
  const warmFrame = () => {
    if (!warmDraws(warmed, live, inView, document.hidden, atRest, clockState, head, posts.length, glide, arrival)) return
    shown.warm()
    composer.render()
    shown.unwarm()
    composer.render()
    warmed = true
  }
  // turnBy is the turn's step: the camera about the centre of its linked
  // stars — the controls' target at rest — by the turn's share of `dt`, its
  // distance and its elevation kept.
  const turnBy = (dt) => {
    offset.copy(camera.position).sub(controls.target)
    spherical.setFromVector3(offset)
    spherical.theta = turned(spherical.theta, dt)
    offset.setFromSpherical(spherical)
    camera.position.copy(controls.target).add(offset)
    camera.lookAt(controls.target)
  }
  // glideTo_ puts the camera at the share k of a glide: the target between
  // its start and its end, the distance between theirs on its own scale — the
  // geometric mean, as a zoom is — from the direction the glide began with.
  const glideTo_ = (k) => {
    const a = glideFrom
    const b = glideTo
    controls.target.set(a[0] + (b[0] - a[0]) * k, a[1] + (b[1] - a[1]) * k, a[2] + (b[2] - a[2]) * k)
    camera.position.copy(glideDir).multiplyScalar(a[3] * (b[3] / a[3]) ** k).add(controls.target)
    camera.lookAt(controls.target)
  }
  // sizeStars gives every star its world radius from the canvas's height and
  // the fitted distance, so a star covers on the canvas what its chunks say:
  // less in a dense graph or a narrow view. It is read
  // again when the graph is at rest, whose extent the seed's did not know.
  const sizeStars = () => {
    const shrink = starScale(n, width, height)
    for (let i = 0; i < n; i++) radii[i] = (radiusOf(nodes[i]) * STAR * shrink * fit) / scaleOf(height)
    stars.attributes.iSize.needsUpdate = true
    sizeField() // the field is sized against the least star
  }
  // apply takes a post of the worker's: the stars move to its positions and
  // the lines' ink follows their lengths; at rest the graph is fitted, sized
  // and named. The posts are paced by the clock (view.js' dueThrough): none
  // before its tick is due — about one a frame at sixty a second — and every
  // one due in a frame that takes long, so the graph comes to rest in about
  // the same time on every renderer.
  const apply = (k) => {
    const post = posts[k]
    positions.set(post.positions)
    stars.attributes.iPos.needsUpdate = true
    if (post.rest) {
      atRest = true
      posts = []
      head = 0
      clock = 0
      reportTurn() // the galaxy at rest: «Turn» is pressable where nothing is opened
      if (moved) refit(true, ball())
      else fitAll()
      sizeStars()
      writeHaze()
      relight()
      // The labels and the card are placed from the screen's places: these are
      // read again first — the rest positions, under the camera as it stands
      // and at the rest sizes — for a drag that moved the camera keeps it, its
      // fit alone read again above, and the screen held the last frame's
      // projection, a post or a pause old.
      projectAll()
      if (beginArrival(post.positions)) return // the galaxy arrives: its rest is told when it lands
      curtain.rest()
      showLayer()
      relabel()
      options.onPhase('rest')
      wake()
    } else {
      inkLines()
      options.progress(post.tick / post.ticks)
    }
  }
  const need = () => {
    if (live && inView && !document.hidden && !raf) raf = requestAnimationFrame(frame)
  }
  // At rest the camera frames the linked stars — the islands stand on a shell
  // beyond — in three quarters of the canvas's smaller dimension, from a
  // third of the way up from the plane: a view with depth. While the graph
  // assembles, the whole ball is kept in view from wherever the camera is.
  const ball = () => (atRest ? ballOf(arrival ? arrival.places : positions, island) : null)
  const refit = (keep, frame = null) => {
    fit = frame ? framedDistance(frame.radius, width, height) : fitDistance(extent(positions), width / height)
    uniform.uFit.value = fit
    field.scale.setScalar(FIELD_RADIUS * fit) // the field: three times the sky's radius, as the galaxy is framed
    fieldUniform.uField.value = FIELD_RADIUS * fit
    sizeField()
    const { near: lo, far: hi, min, max } = limitsOf(fit)
    camera.near = lo
    camera.far = hi
    camera.updateProjectionMatrix()
    controls.minDistance = min
    controls.maxDistance = max
    if (!keep) {
      if (frame) {
        controls.target.set(frame.centre[0], frame.centre[1], frame.centre[2])
        offset.set(0, Math.sin(VIEW_ELEVATION), Math.cos(VIEW_ELEVATION))
      } else {
        offset.copy(camera.position).sub(controls.target)
      }
      offset.setLength(fit)
      camera.position.copy(controls.target).add(offset)
      controls.update()
      // The rest view is where the camera stands now: a haze keeps the light
      // it has from here wherever the camera is flown.
      camera.updateMatrixWorld()
      uniform.uRest.value.copy(camera.matrixWorldInverse)
      fieldBase.copy(controls.target) // the field stands about the rest view's centre
    }
  }

  out.nodes = (list, ends, slug = '') => {
    nodes = list
    n = nodes.length
    paintSky(slug)
    arrival = null
    arriveWanted = true
    namedCount = 0
    writeField()
    atRest = false
    moved = false
    hovered = -1
    selected = -1
    frameState = null // a new graph: no frame of a page's stands over it
    clockState = null // and no clock of a page's
    reportTurn() // a new graph: nothing turns until it is at rest
    if (worker) worker.terminate()
    posts = []
    head = 0
    clock = 0
    ink.opacity = 1
    field.visible = n > 0
    if (!n) return
    const pairs32 = new Int32Array(ends.length * 2)
    ends.forEach(([a, b], i) => pairs32.set([a, b], i * 2))
    pairs = ends
    groups = []
    names = null
    hazeGroups = []
    linkedCentre = null
    hazeMesh.visible = false
    island = new Uint8Array(n).fill(1)
    for (const [a, b] of ends) {
      island[a] = 0
      island[b] = 0
    }
    fit = fitDistance(6 * Math.sqrt(n), width / height)
    const shrink = starScale(n, width, height)
    radii = new Float32Array(n)
    for (let i = 0; i < n; i++) radii[i] = (radiusOf(nodes[i]) * STAR * shrink * fit) / scaleOf(height)
    positions = new Float32Array(n * 3)
    const colours = new Float32Array(n * 3)
    for (let i = 0; i < n; i++) {
      const node = nodes[i]
      const l = node.status === 'deprecated' ? tokens.light.gone : node.status === 'draft' ? tokens.light.draft : tokens.light.stable
      colours.set(linear(l, tokens.chroma, hueOf(node.type)), i * 3)
      // The seed, until the worker's first post: the layout's own spiral, so
      // no star is seen at the centre.
      const z = 1 - (2 * (i + 0.5)) / n
      const r = 6 * Math.sqrt(n) * Math.sqrt(1 - z * z)
      const golden = Math.PI * (3 - Math.sqrt(5))
      positions.set([r * Math.cos(i * golden), r * Math.sin(i * golden), 6 * Math.sqrt(n) * z], i * 3)
    }
    screen = new Float32Array(n * 4)
    hubs = nodes.map((_, i) => i).sort((a, b) => nodes[b].links_in + nodes[b].links_out - nodes[a].links_in - nodes[a].links_out)
    lit = new Float32Array(n)
    nbr = new Uint8Array(n)
    ring = new Uint8Array(n)
    dim = new Uint8Array(n)
    focusMask = new Uint8Array(n)
    tourMask = new Uint8Array(n)
    chosen = null
    hops = 0
    glide = null
    stars.dispose()
    stars.setAttribute('iPos', new THREE.InstancedBufferAttribute(positions, 3))
    stars.setAttribute('iColor', new THREE.InstancedBufferAttribute(colours, 3))
    stars.setAttribute('iSize', new THREE.InstancedBufferAttribute(radii, 1))
    stars.setAttribute('iFlag', new THREE.InstancedBufferAttribute(new Float32Array(n), 1))
    stars.setAttribute('iLit', new THREE.InstancedBufferAttribute(lit, 1))
    // The state a page's frame gives the stars, at rest: every star seen,
    // whole, at one and in its own colour — the draw's own arrays, written
    // into by out.state. And the effects' objects over the graph's arrays,
    // out of the drawing until something stands in them.
    draw = { seen: new Float32Array(n).fill(1), grow: new Float32Array(n).fill(1), glow: new Float32Array(n).fill(1), warm: new Float32Array(n) }
    // The halo each star is drawn at is the page's glow (draw.glow) by the breathing of a named star, written while frames are drawn; and the stars a label stands on, at most n. Its name is not `named`: relabel has a star of its own so called, and a name shadowed there threw at every landing.
    glow = new Float32Array(n).fill(1)
    labelled = new Int32Array(n)
    start = null // the arrival's arrays are made at the rest, once for a graph
    lag = null
    stars.setAttribute('iSeen', new THREE.InstancedBufferAttribute(draw.seen, 1))
    stars.setAttribute('iGrow', new THREE.InstancedBufferAttribute(draw.grow, 1))
    stars.setAttribute('iGlow', new THREE.InstancedBufferAttribute(glow, 1))
    stars.setAttribute('iWarm', new THREE.InstancedBufferAttribute(draw.warm, 1))
    if (shown) shown.dispose()
    fx = newEffects(n)
    shown = mountEffects(fx, scene, stars.attributes)
    warmed = false
    stars.instanceCount = n
    wires.dispose()
    wires.setAttribute('position', new THREE.BufferAttribute(new Float32Array(pairs.length * 6), 3))
    wires.setAttribute('color', new THREE.BufferAttribute(new Float32Array(pairs.length * 8), 4))
    curtain.assemble()
    showLayer()
    refit(false)
    relight()
    options.onPhase('running')
    options.progress(0)
    need()
    try {
      worker = new Worker(new URL('./layout-worker.js', import.meta.url), { type: 'module' })
    } catch {
      options.onPhase('failed')
      return
    }
    worker.onmessage = (e) => {
      if (!live) return
      posts.push(e.data)
      need()
    }
    worker.onerror = () => {
      if (live) options.onPhase('failed')
    }
    worker.postMessage({ n, pairs: pairs32, every: motionOn ? 4 : 0 }, [pairs32.buffer])
  }
  // paintSky makes the base's sky — the poster whole and its two nebulae,
    // from the base's name — into a texture, once at a graph's load: the
    // scene's own background, drawn by the renderer and made in no frame.
    // The poster is the canvas's own, as its text: a 2D context keeps its
    // last colour when it is given none, and the sky stood black.
  const paintSky = (slug) => {
    if (sky) sky.dispose()
    sky = null
    scene.background = tokens.stage.clone()
    const canvas = document.createElement('canvas')
    canvas.width = SKY_SIZE[0]
    canvas.height = SKY_SIZE[1]
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    galaxyPaint(ctx, slug, tokens.poster)
    sky = new THREE.CanvasTexture(canvas)
    sky.colorSpace = THREE.SRGBColorSpace
    sky.wrapS = THREE.MirroredRepeatWrapping // the dome's turn slides the texture beside its mirror: no seam is seen
    scene.background = sky
    skyHue = skyOf(slug).hue
    driftDeg = 0 // a base's dome starts where its sky was painted
    driftAt = 0
  }
  out.lines = (list, isNear) => {
    pairs = list
    near = isNear
    if (!n) return
    wires.setAttribute('position', new THREE.BufferAttribute(new Float32Array(pairs.length * 6), 3))
    wires.setAttribute('color', new THREE.BufferAttribute(new Float32Array(pairs.length * 8), 4))
    projectAll()
    relight()
    relabel()
    need()
  }
  out.constellations = (labels, list) => {
    if (list === groups && labels === names) return // the page asks at every render: the same answer changes nothing
    groups = Array.isArray(list) ? list : []
    names = labels || null
    if (!atRest || !n) return
    writeHaze()
    projectAll()
    relabel()
    need()
  }
  out.match = (m) => {
    if (maskIsInput(maskTaken, match, m)) byInput() // the first mask is the page's, no input; one after none is a search begun
    maskTaken = true
    match = m
    relight()
    relabel()
    need()
    wake()
    reportTurn()
  }
  out.select = (i) => {
    if (i !== selected) byInput()
    selected = i
    relight()
    relabel()
    need()
    wake()
    reportTurn()
  }
  // endGlide stops a glide where it stands: a drag or a control took the camera.
  const endGlide = () => {
    if (!glide) return
    glide = null
    curtain.end()
    showLayer()
  }
  // out.frame flies the camera to the stars named — their ball in three
  // quarters of the canvas's smaller dimension, a star with no line alone as a
  // ball of a tenth of the graph's spread — from the direction it looks from
  // now, eased over the glide's span. Under reduced motion it jumps. The
  // limits of the controls and the stars' sizes stand as they were.
  const fly = (indices) => {
    if (!n || !atRest || !indices || !indices.length) return
    moved = true
    ballOfStars(positions, indices, frameBall)
    glideFrom[0] = controls.target.x
    glideFrom[1] = controls.target.y
    glideFrom[2] = controls.target.z
    glideFrom[3] = camera.position.distanceTo(controls.target)
    glideTo[0] = frameBall[0]
    glideTo[1] = frameBall[1]
    glideTo[2] = frameBall[2]
    glideTo[3] = framedDistance(Math.max(frameBall[3], extent(positions) * LONE), width, height)
    glideDir.copy(camera.position).sub(controls.target).normalize()
    controls.minDistance = Math.min(controls.minDistance, glideTo[3])
    if (!motionOn) {
      glideTo_(1)
      projectAll()
      need()
      return
    }
    glide = { at: 0 }
    curtain.start()
    showLayer()
    need()
  }
  out.frame = (indices) => {
    byInput()
    fly(indices)
  }
  // restAt is the tour's rest at the stop it reached: the whole dwell by the
  // clock — nothing is rendered while it stands — then the next stop, or the
  // whole galaxy again at the end.
  const restAt = () => {
    dwell = setTimeout(() => {
      dwell = 0
      tour.at++
      if (tour.at >= tour.stops.length) endTour(true)
      else nextStop()
    }, TOUR_DWELL_MS)
  }
  // nextStop frames the stop the tour is at — a glide — and lights its stars:
  // a constellation as one chosen is, a star as an opened star's neighbourhood
  // at one hop. The caption is the page's.
  const nextStop = () => {
    const stop = tour.stops[tour.at]
    chosen = null
    visit = -1
    if (stop.kind === 'star') visit = stop.star
    else {
      tourMask.fill(0)
      for (const i of stop.stars) tourMask[i] = 1
      chosen = tourMask // the tour's own mask: the page's constellation, if one was chosen, keeps its buffer
    }
    options.onTour(stop)
    relight()
    fly(stop.stars)
  }
  // endTour ends a tour. At its end and by Esc the whole galaxy is shown
  // again, as Fit shows it; by an input the camera stays where it took it.
  // Nothing is left opened either way: the page's constellation, if one was
  // chosen, is lit again.
  const endTour = (whole) => {
    if (dwell) clearTimeout(dwell)
    dwell = 0
    tour = null
    visit = -1
    chosen = pageChosen
    options.onTour(null)
    if (whole) fitAll()
    else endGlide()
    relight()
    relabel()
    need()
    reportTurn()
  }
  // out.tour runs a tour — the stops tour.js answers — or ends the one under
  // way, whatever became of the stops the page holds: null, as Esc, the whole
  // galaxy again; pressed anew, it ends where it stands. Under reduced
  // motion, at a graph not at rest or with no stop, there is no tour.
  out.tour = (stops) => {
    if (tour) return endTour(!stops)
    byInput()
    if (!stops || !stops.length || !n || !atRest || !motionOn) return
    tour = { stops, at: 0 }
    nextStop()
    reportTurn() // under a tour «Turn» is pressable: it ends the tour
  }
  // out.turn is «Turn»: pressed, the galaxy turns again — the whole of it, as
  // Fit shows it, when the camera had been moved —; pressed again, it stands
  // still. A tour under way ends first. Where the page holds the galaxy —
  // a search, an opened star, a constellation chosen — the page disables the
  // button: pressed, it would stand over a galaxy that stands still.
  out.turn = () => {
    if (!motionOn || !n) return
    endArrival() // a control lands the galaxy, and the turn begins where it stands
    if (tour) endTour(false)
    const pressed = free() ? turn.press() : turn.input()
    reportTurn()
    turnedAt = 0
    if (pressed && moved) fitAll()
    wake()
  }
  out.input = byInput
  // out.land ends the arrival where it stands — the stars at their places —
  // and nothing else: for a page whose own controls take an input the canvas
  // never sees. The turn and a tour are not the page's to end by it.
  out.land = endArrival
  // out.state is the state a page gives its stars — what its frame says of
  // each: seen, hollow, grow, glow and warm, a star each, any of them absent
  // (at rest). Called between two frames, never in one: the arrays are
  // written into, the flags are lit again for the hollow, the names are
  // placed again when what is seen changed, and a frame is asked for. With no
  // state the stars are as they were written.
  out.state = (st) => {
    frameState = st
    if (!n || !draw) return
    const seen = starState(st, draw)
    glow.set(draw.glow) // the halos at the page's own: a frame writes the breathing again
    for (const name of ['iSeen', 'iGrow', 'iGlow', 'iWarm']) stars.attributes[name].needsUpdate = true
    relight()
    if (seen) relabel()
    need()
  }
  // out.hops lights the opened star's neighbourhood: 0 — its ring and its
  // lines, nothing dimmed; 1 — the star and its neighbours over the lines,
  // the rest at a tenth; 2 — the neighbours' neighbours at a half too.
  out.hops = (k) => {
    const to = k === 2 ? 2 : k === 1 ? 1 : 0
    if (to === hops || !n) return // the page asks at every render: the same answer changes nothing
    byInput()
    hops = to
    relight()
    relabel()
    need()
    wake()
  }
  // out.focus lights a constellation — the stars named, the rest at a tenth —
  // until null. A change is the legend's, an input.
  out.focus = (indices) => {
    let next = null
    if (indices && indices.length && n) {
      focusMask.fill(0)
      for (const i of indices) if (i >= 0 && i < n) focusMask[i] = 1
      next = focusMask
    }
    if (next !== pageChosen) byInput()
    pageChosen = next
    if (!tour) chosen = next
    if (!n) return
    relight()
    relabel()
    need()
    wake()
    reportTurn()
  }
  // stepReplay writes a Replay's clock into the effects' arrays and shows
  // what stands in them, before a frame: the scene as the step needs it and
  // the page has not — the stars' places, the camera, a pixel of the canvas
  // read back into the scene at the depth of the star it goes to, the
  // actors' colours (made once for a record of them), the linked stars'
  // centre and the reach of their core, a head's radius. Nothing is made
  // here but what a new record of actors makes once.
  const stepReplay = () => {
    if (!clockState || !fx || !n) return
    const st = clockState
    if (st.actors && st.actors !== actors) {
      actors = st.actors
      actorColour = new Float32Array(st.actors.hue.length * 3)
      for (const [j, hue] of st.actors.hue.entries()) actorColour.set(linear(tokens.light.stable, tokens.chroma, hue), j * 3)
    }
    camAt[0] = camera.position.x
    camAt[1] = camera.position.y
    camAt[2] = camera.position.z
    const e = camera.matrixWorld.elements
    const v = camera.matrixWorldInverse.elements
    const tan = Math.tan(((FOV / 2) * Math.PI) / 180)
    const centre = linkedCentre || [controls.target.x, controls.target.y, controls.target.z]
    stepEffects(fx, st, performance.now(), {
      positions,
      camera: camAt,
      world: (x, y, star, out) => {
        // The depth of the star the comet goes to — the distance to the target for a search —, and the pixel at it.
        const o = star * 3
        const d = star < 0 ? camera.position.distanceTo(controls.target) : -(v[2] * positions[o] + v[6] * positions[o + 1] + v[10] * positions[o + 2] + v[14])
        const cx = ((2 * x) / width - 1) * tan * camera.aspect * d
        const cy = (1 - (2 * y) / height) * tan * d
        unpixel(e, cx, cy, d, out)
      },
      actorColour,
      ink: [tokens.ink.r, tokens.ink.g, tokens.ink.b],
      centre,
      reach: linkedBall[3],
      headSize: HEAD / scaleOf(height),
    })
    for (const m of [shown.tail, shown.ray, shown.head, shown.ring]) for (const attr of Object.values(m.geometry.attributes)) attr.needsUpdate = true
    shown.show(centre)
  }
  // out.replay is a page's clock: what stands in it is stepped into the
  // effects before every frame — comets, the change each star is under, the
  // stars a search's row lit and the pulse —, and a frame is asked for. null
  // takes it away. The clock is the page's own; nothing here steps it. The
  // record says whether the clock plays: the warm frame waits for a rest.
  out.replay = (st) => {
    clockState = st
    need()
  }
  // fitAll is what Fit does: the whole galaxy again, as the rest view frames
  // it.
  const fitAll = () => {
    if (!n) return
    endGlide()
    moved = false
    if (!atRest) controls.target.set(0, 0, 0)
    refit(false, ball())
    projectAll()
    rehover()
    relabel()
    need()
    wake()
  }
  out.fit = () => {
    byInput()
    fitAll()
  }
  out.zoom = (f) => {
    if (!n) return
    endArrival() // a control lands the galaxy
    if (tour) endTour(false) // a control takes the camera: the tour ends where it stands
    endGlide()
    moved = true
    offset.copy(camera.position).sub(controls.target).multiplyScalar(1 / f)
    if (offset.length() < controls.minDistance) offset.setLength(controls.minDistance)
    if (offset.length() > controls.maxDistance) offset.setLength(controls.maxDistance)
    camera.position.copy(controls.target).add(offset)
    camera.lookAt(controls.target)
    projectAll()
    relabel()
    need()
  }
  out.orbit = (dx, dy) => {
    if (!n) return
    endArrival() // a control lands the galaxy
    endGlide()
    moved = true
    offset.copy(camera.position).sub(controls.target)
    spherical.setFromVector3(offset)
    spherical.theta -= (2 * Math.PI * dx) / height
    spherical.phi = Math.max(0.05, Math.min(Math.PI - 0.05, spherical.phi - (2 * Math.PI * dy) / height))
    offset.setFromSpherical(spherical)
    camera.position.copy(controls.target).add(offset)
    camera.lookAt(controls.target)
    projectAll()
    relabel()
    need()
  }
  out.pan = (dx, dy) => {
    if (!n) return
    endArrival() // a control lands the galaxy
    endGlide()
    moved = true
    const unit = (2 * Math.tan(((FOV / 2) * Math.PI) / 180) * camera.position.distanceTo(controls.target)) / height
    panBy.set(-dx * unit, dy * unit, 0).applyQuaternion(camera.quaternion)
    controls.target.add(panBy)
    camera.position.add(panBy)
    projectAll()
    relabel()
    need()
  }
  out.motion = (on) => {
    motionOn = on
    turnedAt = 0
    if (!on) endArrival() // under reduced motion a galaxy stands whole
    if (!on && tour) endTour(false) // under reduced motion no tour runs: its dwell and its glide end with it
    need()
    wake()
  }
  // The size follows the box; the canvas mounts with its data.
  const resize = () => {
    width = Math.max(1, canvas.clientWidth)
    height = Math.max(1, canvas.clientHeight)
    renderer.setSize(width, height, false)
    composer.setSize(width, height)
    camera.aspect = width / height
    writeField()
    if (n) {
      refit(moved, ball())
      sizeStars()
    }
    need()
  }
  const ro = new ResizeObserver(resize)
  ro.observe(canvas)
  const io = new IntersectionObserver(([entry]) => {
    inView = entry.isIntersecting
    if (inView) need()
  })
  io.observe(canvas)
  const visibility = () => (document.hidden ? undefined : need())
  document.addEventListener('visibilitychange', visibility)
  const lost = (e) => {
    e.preventDefault()
    options.onFallback('lost')
  }
  canvas.addEventListener('webglcontextlost', lost)
  canvas.addEventListener('wheel', byInput, { passive: true })
  // A key of the canvas is an input. Escape under a tour is the tour's own end
  // — the whole galaxy fitted — and goes no further: read as an input, it
  // would leave the camera at the stop, and the page, told the tour is over,
  // would clear a constellation or a query beside it.
  const keyed = (e) => {
    if (e.key === 'Escape' && tour) {
      e.stopPropagation()
      return endTour(true)
    }
    byInput()
  }
  canvas.addEventListener('keydown', keyed)
  controls.addEventListener('change', () => need())
  controls.addEventListener('start', () => {
    glide = null // a drag takes the camera: the glide ends where it stands
    curtain.start()
    showLayer()
  })
  controls.addEventListener('end', () => {
    moved = true
    projectAll()
    curtain.end()
    showLayer()
    relabel()
    need()
  })
  // The pointer: a hover is the star under it, a click without a drag opens it.
  canvas.addEventListener('pointerdown', (e) => {
    byInput()
    // Shift makes the left button pan, as the right one does.
    controls.mouseButtons.LEFT = e.shiftKey ? THREE.MOUSE.PAN : THREE.MOUSE.ROTATE
    if (e.button === 0) down = { x: e.clientX, y: e.clientY }
  })
  canvas.addEventListener('pointermove', (e) => {
    if (tour) byInput() // a pointer on the canvas ends a tour
    if (down || e.pointerType === 'touch' || !atRest) return
    const rect = canvas.getBoundingClientRect()
    pointer = { x: e.clientX - rect.left, y: e.clientY - rect.top }
    hoverAt(starAt(screen, pointer.x, pointer.y, pickMask()))
    need()
  })
  canvas.addEventListener('pointerup', (e) => {
    if (!down || e.button !== 0) return
    const still = Math.hypot(e.clientX - down.x, e.clientY - down.y) < 4
    down = null
    if (!still || !atRest) return
    const rect = canvas.getBoundingClientRect()
    const i = starAt(screen, e.clientX - rect.left, e.clientY - rect.top, pickMask())
    options.onOpen(i)
  })
  canvas.addEventListener('pointerleave', () => {
    pointer = null
    wake()
    if (hovered >= 0 && !down) {
      hovered = -1
      relight()
      relabel()
      options.onHover(-1)
      need()
    }
  })
  resize()
  out.dispose = () => {
    live = false
    if (raf) cancelAnimationFrame(raf)
    if (worker) worker.terminate()
    ro.disconnect()
    io.disconnect()
    document.removeEventListener('visibilitychange', visibility)
    canvas.removeEventListener('webglcontextlost', lost)
    canvas.removeEventListener('wheel', byInput)
    canvas.removeEventListener('keydown', keyed)
    if (dwell) clearTimeout(dwell)
    controls.dispose()
    stars.dispose()
    wires.dispose()
    if (haze) haze.dispose()
    if (shown) shown.dispose()
    hazeMaterial.dispose()
    fieldGeometry.dispose()
    fieldMaterial.dispose()
    if (sky) sky.dispose()
    material.dispose()
    ink.dispose()
    composer.dispose()
    renderer.dispose()
    renderer.forceContextLoss()
    layer.replaceChildren()
  }
  return out
}
