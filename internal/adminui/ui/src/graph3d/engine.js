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
// changed — a control, a hover, a post, the pulse of a selected star — and
// never while nothing moves, while the tab is hidden or while the canvas is
// out of view. Nothing is made in a frame's path: the positions, the lights
// and the screen's places are written into arrays kept from the first.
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
import { ballOf, ballOfStars, dueThrough, extent, fitDistance, FOV, framedDistance, limitsOf, newCurtain, project, projectBall, rimOf, scaleOf, starAt, VIEW_ELEVATION } from './view.js'
import { CARD_HEIGHT, CARD_MIN_WIDTH, CONSTELLATION_RADIUS, placeLabels } from './labels.js'
import { SKY_SIZE, skyOf } from './sky.js'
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

const VERTEX = /* glsl */ `
attribute vec3 iPos;
attribute vec3 iColor;
attribute float iSize;
attribute float iFlag;
attribute float iLit;
uniform float uFit;
varying vec2 vUv;
varying vec3 vColor;
varying float vFlag;
varying float vLit;
varying float vDim;
void main() {
  vec4 mv = modelViewMatrix * vec4(iPos, 1.0);
  mv.xy += position.xy * iSize * ${QUAD};
  gl_Position = projectionMatrix * mv;
  vUv = position.xy * ${QUAD};
  vColor = iColor;
  vFlag = iFlag;
  vLit = iLit;
  vDim = clamp(1.3 - 0.5 * (-mv.z) / uFit, 0.35, 1.0);
}`
const FRAGMENT = /* glsl */ `
uniform vec3 uAccent;
uniform float uPulse;
varying vec2 vUv;
varying vec3 vColor;
varying float vFlag;
varying float vLit;
varying float vDim;
float band(float d, float a, float b) { return smoothstep(a - 0.03, a, d) - smoothstep(b, b + 0.03, d); }
void main() {
  float d = length(vUv);
  float hollow = mod(vFlag, 2.0);
  float trust = mod(floor(vFlag / 2.0), 2.0);
  float sel = mod(floor(vFlag / 4.0), 2.0);
  float edge = 1.0 - smoothstep(0.86, 1.0, d);
  float body = mix(1.0 - smoothstep(0.38, 0.9, d), edge * smoothstep(0.55, 0.66, d), hollow);
  float light = 1.0 - smoothstep(0.0, 0.7, d);
  vec3 col = mix(vColor, vec3(1.0), 0.5 * light * (1.0 - hollow)) * (1.0 + 0.5 * light);
  float ray = exp(-min(abs(vUv.x), abs(vUv.y)) * 19.0) * (1.0 - smoothstep(0.45, 1.58, d));
  float halo = (exp(-d * d * 1.6) + ray * 0.64) * (1.0 - body) * (1.0 - hollow);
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
  vDim = clamp(1.3 - 0.5 * (-mv.z) / uFit, 0.35, 1.0);
}`
const HAZE_FRAGMENT = /* glsl */ `
varying vec2 vUv;
varying vec3 vColor;
varying float vLit;
varying float vDim;
void main() {
  float d = length(vUv);
  float a = exp(-d * d * 2.2) * (1.0 - smoothstep(0.75, 1.0, d)) * ${HAZE} * vLit * vDim;
  gl_FragColor = vec4(vColor * a, a);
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
// dark canvas had them; the ice colour is the near edges'.
function paint(canvas) {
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
    body: token('--font-body'),
    mono: token('--font-mono'),
  }
}

// createGraph makes the scene on `canvas`; `layer` is where the titles and
// the hovered star's card are written. The options are the page's ear:
// onHover(i) under the pointer (-1 for none), onOpen(i) for a click on a
// star, onPhase('running' | 'rest' | 'failed'), progress(0..1) while the
// layout runs, onFallback(reason) and facts(i), the hovered star's line.
export function createGraph(canvas, layer, options) {
  const out = {
    nodes() {},
    lines() {},
    match() {},
    constellations() {},
    select() {},
    fit() {},
    zoom() {},
    orbit() {},
    pan() {},
    motion() {},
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
  let nbr = null // the active star's neighbourhood
  let pairs = []
  let near = false
  let match = null
  let hovered = -1
  let selected = -1
  let hubs = [] // the stars by their links, the most linked first
  let sky = null // the base's sky, a texture made once at a graph's load
  let skyHue = 0 // its hue: a haze's is this turned by the golden angle a rank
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
  const uniform = { uFit: { value: 1 }, uAccent: { value: tokens.accent }, uPulse: { value: 0 } }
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
  const wires = new THREE.BufferGeometry()
  const ink = new THREE.LineBasicMaterial({ vertexColors: true, transparent: true, depthTest: false, depthWrite: false })
  const linesMesh = new THREE.LineSegments(wires, ink)
  linesMesh.frustumCulled = false
  scene.add(linesMesh)
  const matrix = new THREE.Matrix4()
  const offset = new THREE.Vector3()
  const spherical = new THREE.Spherical()
  const panBy = new THREE.Vector3()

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
    if (!n || !atRest) return
    const title = (i) => nodes[i].title || nodes[i].path
    // A constellation is named by its hub's title, as the page read it.
    const name = (g) => (names && names[g.id]) || title(g.hub)
    const body = `600 13px ${tokens.body}`
    const mono = `12px ${tokens.mono}`
    let used = 1 // the card's place is the first; the labels follow it
    let card = null
    if (hovered >= 0) {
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
      const o = h.rim * 4
      if (!(screen[o + 3] > 0)) continue
      seen.push({ hub: h.group.hub, id: h.group.id, size: h.group.size, x: screen[o], y: screen[o + 1], r: screen[o + 2], cx: centrePlace[0], cy: centrePlace[1], rad: h.place[2], d: screen[o + 3], w: measure(`${name(h.group)} · ${h.group.size}`, body) + 8 })
    }
    const { labels, card: box } = placeLabels({ screen, hubs, hovered, selected, kin: kinOf(selected), match, width, height, measure: (i) => measure(title(i), body) + 8, card, constellations: seen })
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
  const focusOf = () => (hovered >= 0 ? hovered : selected)

  // projectAll writes the screen's places and the lines' ends from where the
  // camera stands.
  const projectAll = () => {
    if (!n) return
    camera.updateMatrixWorld()
    matrix.multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse)
    project(positions, radii, matrix, scaleOf(height), width, height, screen)
    for (const h of hazeGroups) projectBall(h.ball, matrix, scaleOf(height), width, height, h.place)
    if (linkedCentre) projectBall(linkedBall, matrix, scaleOf(height), width, height, centrePlace)
    const p = wires.attributes.position.array
    for (let e = 0; e + 1 < pairs.length; e++) {
      const [a, b] = pairs[e]
      p[e * 6] = positions[a * 3]
      p[e * 6 + 1] = positions[a * 3 + 1]
      p[e * 6 + 2] = positions[a * 3 + 2]
      p[e * 6 + 3] = positions[b * 3]
      p[e * 6 + 4] = positions[b * 3 + 1]
      p[e * 6 + 5] = positions[b * 3 + 2]
    }
    wires.attributes.position.needsUpdate = true
  }

  // relight says at what each star and each line is drawn: the search's
  // matches, the hover's neighbourhood, the selection's ring, and a line's
  // length against the graph's spread. Called on a change, never in a frame
  // of its own.
  const relight = () => {
    if (!n) return
    const focus = focusOf()
    nbr.fill(0)
    if (focus >= 0) {
      nbr[focus] = 1
      for (const j of kinOf(focus)) nbr[j] = 1
    }
    const flags = stars.attributes.iFlag.array
    for (let i = 0; i < n; i++) {
      lit[i] = (match ? (match[i] ? 1 : 0.1) : 1) * (hovered >= 0 ? (nbr[i] ? 1 : 0.1) : 1)
      flags[i] = (nodes[i].status === 'deprecated' ? HOLLOW : 0) | (RING.has(nodes[i].trust_tier) ? TRUST : 0) | (i === selected ? SELECTED : 0)
    }
    stars.attributes.iLit.needsUpdate = true
    stars.attributes.iFlag.needsUpdate = true
    inkHaze()
    inkLines()
  }
  // inkHaze says at what each haze is drawn: whole, and under a search the
  // share of its stars that match.
  const inkHaze = () => {
    if (!haze) return
    const lit = haze.attributes.iLit.array
    hazeGroups.forEach((h, k) => {
      if (!match) {
        lit[k] = 1
        return
      }
      let hit = 0
      for (const i of h.group.stars) if (match[i]) hit++
      lit[k] = h.group.size ? hit / h.group.size : 0
    })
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
  // neighbourhood in the accent, the rest by the search, the hover and their
  // length against the graph's spread. Nothing changes the search, the hover,
  // the selection or the lines without a relight, so what this reads of them
  // stands. A post of the layout moves the lines and nothing else, and each
  // is followed by this alone — a line is dimmed as it is seen to lengthen,
  // not when the graph comes to rest.
  const inkLines = () => {
    const focus = focusOf()
    const c = wires.attributes.color.array
    const base = near ? tokens.ice : tokens.ink
    const alpha = near ? NEAR_ALPHA : INK_ALPHA
    const spread = extent(positions) // the graph's spread, a line's length read against it
    for (let e = 0; e + 1 < pairs.length; e++) {
      const [a, b] = pairs[e]
      const joined = (a === focus && nbr[b]) || (b === focus && nbr[a])
      const both = !match || (match[a] && match[b])
      const o = a * 3
      const p = b * 3
      const fade = joined ? 1 : lineFade(Math.hypot(positions[o] - positions[p], positions[o + 1] - positions[p + 1], positions[o + 2] - positions[p + 2]), spread)
      const k = joined ? LIT_ALPHA : alpha * fade * (match ? (both ? 1 : 0.1) : 1) * (hovered >= 0 ? 0.1 : 1)
      const col = joined ? tokens.accent : base
      c[e * 8] = c[e * 8 + 4] = col.r
      c[e * 8 + 1] = c[e * 8 + 5] = col.g
      c[e * 8 + 2] = c[e * 8 + 6] = col.b
      c[e * 8 + 3] = c[e * 8 + 7] = k
    }
    wires.attributes.color.needsUpdate = true
  }

  const frame = (t) => {
    raf = 0
    if (!live || !inView || document.hidden) return
    if (head < posts.length) {
      if (!clock) clock = t
      const through = dueThrough(posts, head, t - clock)
      while (head < posts.length && head <= through) apply(head++)
      pulse = 0
    } else if (selected >= 0 && motionOn) pulse = 0.5 - 0.5 * Math.cos((t * 2 * Math.PI) / PULSE_MS)
    uniform.uPulse.value = pulse
    projectAll()
    composer.render()
    if (head < posts.length || (selected >= 0 && motionOn)) raf = requestAnimationFrame(frame)
  }
  // sizeStars gives every star its world radius from the canvas's height and
  // the fitted distance, so a star covers on the canvas what its chunks say:
  // less in a dense graph or a narrow view. It is read
  // again when the graph is at rest, whose extent the seed's did not know.
  const sizeStars = () => {
    const shrink = starScale(n, width, height)
    for (let i = 0; i < n; i++) radii[i] = (radiusOf(nodes[i]) * STAR * shrink * fit) / scaleOf(height)
    stars.attributes.iSize.needsUpdate = true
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
      if (moved) refit(true, ball())
      else out.fit()
      sizeStars()
      writeHaze()
      relight()
      // The labels and the card are placed from the screen's places: these are
      // read again first — the rest positions, under the camera as it stands
      // and at the rest sizes — for a drag that moved the camera keeps it, its
      // fit alone read again above, and the screen held the last frame's
      // projection, a post or a pause old.
      projectAll()
      curtain.rest()
      showLayer()
      relabel()
      options.onPhase('rest')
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
  const ball = () => (atRest ? ballOf(positions, island) : null)
  const refit = (keep, frame = null) => {
    fit = frame ? framedDistance(frame.radius, width, height) : fitDistance(extent(positions), width / height)
    uniform.uFit.value = fit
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
    }
  }

  out.nodes = (list, ends, slug = '') => {
    nodes = list
    n = nodes.length
    paintSky(slug)
    atRest = false
    moved = false
    hovered = -1
    selected = -1
    if (worker) worker.terminate()
    posts = []
    head = 0
    clock = 0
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
    stars.dispose()
    stars.setAttribute('iPos', new THREE.InstancedBufferAttribute(positions, 3))
    stars.setAttribute('iColor', new THREE.InstancedBufferAttribute(colours, 3))
    stars.setAttribute('iSize', new THREE.InstancedBufferAttribute(radii, 1))
    stars.setAttribute('iFlag', new THREE.InstancedBufferAttribute(new Float32Array(n), 1))
    stars.setAttribute('iLit', new THREE.InstancedBufferAttribute(lit, 1))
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
    scene.background = sky
    skyHue = skyOf(slug).hue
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
    match = m
    relight()
    relabel()
    need()
  }
  out.select = (i) => {
    selected = i
    relight()
    relabel()
    need()
  }
  out.fit = () => {
    if (!n) return
    moved = false
    if (!atRest) controls.target.set(0, 0, 0)
    refit(false, ball())
    projectAll()
    relabel()
    need()
  }
  out.zoom = (f) => {
    if (!n) return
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
    need()
  }
  // The size follows the box; the canvas mounts with its data.
  const resize = () => {
    width = Math.max(1, canvas.clientWidth)
    height = Math.max(1, canvas.clientHeight)
    renderer.setSize(width, height, false)
    composer.setSize(width, height)
    camera.aspect = width / height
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
  controls.addEventListener('change', () => need())
  controls.addEventListener('start', () => {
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
  let down = null
  canvas.addEventListener('pointerdown', (e) => {
    // Shift makes the left button pan, as the right one does.
    controls.mouseButtons.LEFT = e.shiftKey ? THREE.MOUSE.PAN : THREE.MOUSE.ROTATE
    if (e.button === 0) down = { x: e.clientX, y: e.clientY }
  })
  canvas.addEventListener('pointermove', (e) => {
    if (down || e.pointerType === 'touch' || !atRest) return
    const rect = canvas.getBoundingClientRect()
    const i = starAt(screen, e.clientX - rect.left, e.clientY - rect.top, match)
    if (i !== hovered) {
      hovered = i
      relight()
      relabel()
      options.onHover(i)
      need()
    }
  })
  canvas.addEventListener('pointerup', (e) => {
    if (!down || e.button !== 0) return
    const still = Math.hypot(e.clientX - down.x, e.clientY - down.y) < 4
    down = null
    if (!still || !atRest) return
    const rect = canvas.getBoundingClientRect()
    const i = starAt(screen, e.clientX - rect.left, e.clientY - rect.top, match)
    options.onOpen(i)
  })
  canvas.addEventListener('pointerleave', () => {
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
    controls.dispose()
    stars.dispose()
    wires.dispose()
    if (haze) haze.dispose()
    hazeMaterial.dispose()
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
