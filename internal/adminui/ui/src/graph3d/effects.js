// The engine's effects: what a Replay's event leaves on the engine's stage —
// a comet from an actor's mark to its star, the ring a change leaves on the
// star, a search's pulse at the centre and a ray to each star its row kept —
// and the objects the scene adds for them. The arithmetic is pure: a path by
// its progress, the tail behind it, a scale and an alpha by their time. The
// objects are made once for a graph and written into — a tail is written into
// its arrays, never made — and stand out of the scene's drawing until
// something is written into them: with no effect the scene draws what it drew.
import * as THREE from 'three'
import { TAU } from '../stars.js'
import { BIRTH, COMETS, DELETE, FLIGHT_MS, WRITE } from '../replay-field.js'

export const SEGMENTS = 12 // a comet's tail, in segments
export const TAIL = 0.25 // how far behind its head the tail reaches, as a share of the way
export const TAIL_ALPHA = 0.8 // the tail's alpha at its head, fading to nothing over its segments
export const ARC = 0.1 // the path stands off the line of its ends by this share of the way to the camera, at its middle
export const LIGHT = 1.6 // an effect's light, as a multiple of its colour: over the bloom's threshold while its alpha is high, so the bloom takes it
export const SWELL = 0.6 // a written star swells to 1.6 radii
export const RING_ALPHA = 0.8 // the ring a change leaves on a star
export const RING_TO = 5 // it travels from the star's radius to five
export const RING_SIDES = 48 // a ring is drawn as a polygon of so many sides
export const PULSE_MS = 500 // how long the pulse at the centre takes to leave
export const PULSE_FROM = 0.1 // the pulse's radius, from a tenth of its reach …
export const PULSE_ALPHA = 0.8
export const RAY_MS = 1000 // a ray from the centre fades in a second
export const RAY_ALPHA = 0.5
export const CIRCLE = 96 // the pulse's sides

const ease = (p) => 1 - (1 - p) ** 3
const between = (p) => (p < 0 ? 0 : p > 1 ? 1 : p)

// place writes where a comet stands at `q` of its way from `from` to `to` —
// each x, y, z in the scene's coordinates — into out at o: on the line
// between the ends, and lifted from that line's middle toward the camera by
// ARC of the way to it, by nothing at either end and most at the middle.
const place = (q, from, to, camera, out, o) => {
  const lift = ARC * Math.sin(Math.PI * between(q))
  for (let a = 0; a < 3; a++) out[o + a] = from[a] + (to[a] - from[a]) * q + (camera[a] - (from[a] + to[a]) / 2) * lift
}

// wayOf is how far a comet has gone at `t` milliseconds of its flight: eased,
// and whole past its end.
export const wayOf = (t) => ease(between(t / FLIGHT_MS))

// cometInto writes a comet's head at `p` of its way — a progress from 0 to 1
// — into out, its x, y and z. camera is where the camera stands.
export function cometInto(p, from, to, camera, out) {
  place(between(p), from, to, camera, out, 0)
  return out
}

// ink writes a colour as a line's four — r, g, b premultiplied by its alpha
// and by a light — into out at o.
export function ink(colour, alpha, light, out, o) {
  for (let a = 0; a < 3; a++) out[o + a] = colour[a] * light * alpha
  out[o + 3] = alpha
}

// tailInto writes a comet's tail behind its head at `p` of its way into the
// arrays the scene keeps: positions, x y z an end and two a segment; colours,
// r g b a an end. The segments run back along the path the comet has flown,
// from the head over the last TAIL of the way and no further than its start:
// the first is at TAIL_ALPHA and each is fainter, to nothing. The arrays are
// written into and given back: nothing is made.
export function tailInto(p, from, to, camera, colour, positions, colours) {
  const q = between(p)
  for (let s = 0; s < SEGMENTS; s++) {
    place(Math.max(0, q - (TAIL * s) / SEGMENTS), from, to, camera, positions, s * 6)
    place(Math.max(0, q - (TAIL * (s + 1)) / SEGMENTS), from, to, camera, positions, s * 6 + 3)
    const alpha = TAIL_ALPHA * (1 - (s + 0.5) / SEGMENTS)
    ink(colour, alpha, LIGHT, colours, s * 8)
    ink(colour, alpha, LIGHT, colours, s * 8 + 4)
  }
  return positions
}

// swellOf is the multiplier of a star's radius over its change, p of the way
// through it: a birth grows from nothing, a write swells to 1.6 radii and
// returns, a delete shrinks to nothing and leaves its hollow ring.
export function swellOf(kind, p) {
  const q = between(p)
  if (kind === BIRTH) return ease(q)
  if (kind === WRITE) return 1 + SWELL * Math.sin(Math.PI * q)
  if (kind === DELETE) return 1 - ease(q)
  return 1
}

// ringScale and ringAlpha are a ring by its time: from the star's radius to
// five, fading from RING_ALPHA to nothing.
export const ringScale = (p) => 1 + (RING_TO - 1) * ease(between(p))
export const ringAlpha = (p) => RING_ALPHA * (1 - between(p))

// pulseOf and pulseAlpha are the pulse at the centre by its time: a ring in
// the plane growing from a tenth of its reach to the whole of it, fading.
export const pulseOf = (t, reach) => reach * (PULSE_FROM + (1 - PULSE_FROM) * ease(between(t / PULSE_MS)))
export const pulseAlpha = (t) => PULSE_ALPHA * (1 - between(t / PULSE_MS))

// rayAlpha is a ray's by its time: a second, from RAY_ALPHA to nothing.
export const rayAlpha = (t) => RAY_ALPHA * (1 - between(t / RAY_MS))

// newEffects is what a scene keeps for its effects, made once for a graph of
// n stars and as many comets: a head and a tail a comet, a ring a star — its
// scale and its alpha alone, for it stands where its star stands, in its
// colour —, a ray a star and the pulse at the centre. Every array starts at
// nothing, and is written into: made again only with the graph.
export function newEffects(n, comets = COMETS) {
  const ends = SEGMENTS * 2
  return {
    n,
    comets,
    head: { place: new Float32Array(comets * 3), colour: new Float32Array(comets * 4), size: new Float32Array(comets) },
    tail: { place: new Float32Array(comets * ends * 3), colour: new Float32Array(comets * ends * 4) },
    ring: { scale: new Float32Array(n), alpha: new Float32Array(n) },
    ray: { place: new Float32Array(n * 6), colour: new Float32Array(n * 8) },
    pulse: { at: 0, reach: 0, alpha: 0 },
    on: { head: false, tail: false, ring: false, ray: false, pulse: false }, // whether anything stands in each: an object with nothing in it is not drawn
  }
}

const LINE_VERTEX = /* glsl */ `
attribute vec3 iPos;
attribute vec4 iColor;
varying vec4 vColor;
void main() {
  vec4 mv = modelViewMatrix * vec4(iPos, 1.0);
  gl_Position = projectionMatrix * mv;
  vColor = iColor;
}`
const LINE_FRAGMENT = /* glsl */ `
varying vec4 vColor;
void main() { gl_FragColor = vColor; }`

const HEAD_VERTEX = /* glsl */ `
attribute vec3 iPos;
attribute vec4 iColor;
attribute float iSize;
varying vec2 vUv;
varying vec4 vColor;
void main() {
  vec4 mv = modelViewMatrix * vec4(iPos, 1.0);
  mv.xy += position.xy * iSize;
  gl_Position = projectionMatrix * mv;
  vUv = position.xy;
  vColor = iColor;
}`
const HEAD_FRAGMENT = /* glsl */ `
varying vec2 vUv;
varying vec4 vColor;
void main() {
  float d = length(vUv);
  float a = exp(-d * d * 3.0) * (1.0 - smoothstep(0.8, 1.0, d));
  gl_FragColor = vec4(vColor.rgb * a, vColor.a * a);
}`

// RING_VERTEX draws a ring about its star, facing the camera: the star's own
// place and size — shared with the stars' mesh — widened by the ring's scale,
// in the star's own colour by the ring's alpha, lit.
const RING_VERTEX = /* glsl */ `
attribute vec3 iPos;
attribute vec3 iColor;
attribute float iSize;
attribute float iScale;
attribute float iAlpha;
varying vec4 vColor;
void main() {
  vec4 mv = modelViewMatrix * vec4(iPos, 1.0);
  mv.xy += position.xy * iSize * iScale;
  gl_Position = projectionMatrix * mv;
  vColor = vec4(iColor * iAlpha * ${LIGHT}, iAlpha);
}`
const RING_FRAGMENT = /* glsl */ `
varying vec4 vColor;
void main() { gl_FragColor = vColor; }`

// circle is a ring of `sides` segments in a plane, as the ends of its lines:
// in the camera's plane for a ring (x, y), in the galaxy's for the pulse (x, z).
function circle(sides, flat) {
  const p = new Float32Array(sides * 6)
  for (let s = 0; s < sides; s++) {
    const a = (TAU * s) / sides
    const b = (TAU * (s + 1)) / sides
    p.set(flat ? [Math.cos(a), 0, Math.sin(a), Math.cos(b), 0, Math.sin(b)] : [Math.cos(a), Math.sin(a), 0, Math.cos(b), Math.sin(b), 0], s * 6)
  }
  return p
}

// mountEffects adds the effects' objects to the scene, over the arrays of fx
// (newEffects), and gives back what the scene shows of them: each drawn only
// while something stands in it (fx.on), none frustum-culled. shared is the
// stars' mesh own place, colour and size attributes: a ring stands where its
// star stands, at its size, in its colour, with no copy of its own.
export function mountEffects(fx, scene, shared) {
  const line = () => new THREE.LineBasicMaterial({ vertexColors: true, transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false })
  const lines = (place, colour, count, order) => {
    const g = new THREE.BufferGeometry()
    g.setAttribute('position', new THREE.BufferAttribute(place, 3))
    g.setAttribute('color', new THREE.BufferAttribute(colour, 4))
    g.setDrawRange(0, count)
    const m = new THREE.LineSegments(g, line())
    m.frustumCulled = false
    m.renderOrder = order
    m.visible = false
    scene.add(m)
    return m
  }
  const tail = lines(fx.tail.place, fx.tail.colour, fx.comets * SEGMENTS * 2, 1)
  const ray = lines(fx.ray.place, fx.ray.colour, fx.n * 2, 1)
  const heads = new THREE.InstancedBufferGeometry()
  heads.setAttribute('position', new THREE.Float32BufferAttribute([-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, 1, 0], 3))
  heads.setIndex([0, 1, 2, 0, 2, 3])
  heads.setAttribute('iPos', new THREE.InstancedBufferAttribute(fx.head.place, 3))
  heads.setAttribute('iColor', new THREE.InstancedBufferAttribute(fx.head.colour, 4))
  heads.setAttribute('iSize', new THREE.InstancedBufferAttribute(fx.head.size, 1))
  heads.instanceCount = fx.comets
  const head = new THREE.Mesh(heads, new THREE.ShaderMaterial({ vertexShader: HEAD_VERTEX, fragmentShader: HEAD_FRAGMENT, transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false, blending: THREE.AdditiveBlending }))
  head.frustumCulled = false
  head.renderOrder = 2
  head.visible = false
  scene.add(head)
  const rings = new THREE.InstancedBufferGeometry()
  rings.setAttribute('position', new THREE.BufferAttribute(circle(RING_SIDES, false), 3))
  rings.setAttribute('iPos', shared.iPos)
  rings.setAttribute('iColor', shared.iColor)
  rings.setAttribute('iSize', shared.iSize)
  rings.setAttribute('iScale', new THREE.InstancedBufferAttribute(fx.ring.scale, 1))
  rings.setAttribute('iAlpha', new THREE.InstancedBufferAttribute(fx.ring.alpha, 1))
  rings.instanceCount = fx.n
  const ring = new THREE.LineSegments(rings, new THREE.ShaderMaterial({ vertexShader: RING_VERTEX, fragmentShader: RING_FRAGMENT, transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false }))
  ring.frustumCulled = false
  ring.renderOrder = 1
  ring.visible = false
  scene.add(ring)
  const pulse = new THREE.LineSegments(new THREE.BufferGeometry().setAttribute('position', new THREE.BufferAttribute(circle(CIRCLE, true), 3)), new THREE.LineBasicMaterial({ transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false }))
  pulse.frustumCulled = false
  pulse.renderOrder = 1
  pulse.visible = false
  scene.add(pulse)
  const out = {
    tail,
    ray,
    head,
    ring,
    pulse,
    // show draws what stands in the effects and hides the rest: called by the
    // engine before a frame, once for what was written since the last.
    show: () => {
      tail.visible = fx.on.tail
      ray.visible = fx.on.ray
      head.visible = fx.on.head
      ring.visible = fx.on.ring
      pulse.visible = fx.on.pulse
    },
    dispose: () => {
      for (const m of [tail, ray, head, ring, pulse]) {
        scene.remove(m)
        m.geometry.dispose()
        m.material.dispose()
      }
    },
  }
  return out
}
