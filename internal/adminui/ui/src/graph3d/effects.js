// The engine's effects: what a Replay's event leaves on the engine's stage —
// a comet from an actor's mark to its star, the ring a change leaves on the
// star, a search's pulse at the centre and a ray to each star its row kept —
// and the objects the scene adds for them; and an agent's walk: a read's beam,
// straight, the glow of the star it asked for in the actor's colour, a thread
// along the link a hop takes, a refined ask's pulse. The arithmetic is pure: a path by
// its progress, the tail behind it, a scale and an alpha by their time. The
// objects are made once for a graph and written into — a tail is written into
// its arrays, never made — and stand out of the scene's drawing until
// something is written into them: with no effect the scene draws what it drew.
// stepEffects writes a Replay's clock into them each frame it moves.
import * as THREE from 'three'
import { TAU } from '../stars.js'
import { BIRTH, CHANGE_MS, COMETS, DELETE, FLIGHT_MS, REFINED, REFINED_INK, THREADS, WRITE, haloAlpha, threadAlpha } from '../replay-field.js'
import { DIM, hitLife } from '../replay-data.js'

export { HALO_ALPHA, HOP_FADE, REFINED, REFINED_INK, THREADS, THREAD_ALPHA, haloAlpha, threadAlpha } from '../replay-field.js' // the walk's arithmetic is the still's too, and the still never imports three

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
export const BEAM_ALPHA = 1 // a beam's tail at its head: brighter than a comet's
export const BEAM_HEAD = 0.6 // a beam's head, as a share of a comet's
export const HALO = 3 // the glow of a star a read asked for, as a multiple of the star's radius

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

// placeLine writes where a beam stands at `q` of its way into out at o: on
// the line between its ends and lifted by nothing — a beam is straight, and
// the arc toward the camera is a comet's, a write's.
const placeLine = (q, from, to, out, o) => {
  for (let a = 0; a < 3; a++) out[o + a] = from[a] + (to[a] - from[a]) * q
}

// beamInto writes a beam's head at `p` of its way into out, its x, y and z:
// straight from `from` to `to`.
export function beamInto(p, from, to, out) {
  placeLine(between(p), from, to, out, 0)
  return out
}

// beamTailInto writes a beam's stroke behind its head at `p` of its way into
// the arrays the scene keeps, as a comet's tail: a dozen segments running
// back along the way, from the head over the last TAIL of it and no further
// than its start, the first at BEAM_ALPHA and each fainter — and straight.
export function beamTailInto(p, from, to, colour, positions, colours, at = 0) {
  const q = between(p)
  for (let s = 0; s < SEGMENTS; s++) {
    placeLine(Math.max(0, q - (TAIL * s) / SEGMENTS), from, to, positions, at * 3 + s * 6)
    placeLine(Math.max(0, q - (TAIL * (s + 1)) / SEGMENTS), from, to, positions, at * 3 + s * 6 + 3)
    const alpha = BEAM_ALPHA * (1 - (s + 0.5) / SEGMENTS)
    ink(colour, alpha, LIGHT, colours, at * 4 + s * 8)
    ink(colour, alpha, LIGHT, colours, at * 4 + s * 8 + 4)
  }
  return positions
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
export function tailInto(p, from, to, camera, colour, positions, colours, at = 0) {
  const q = between(p)
  for (let s = 0; s < SEGMENTS; s++) {
    place(Math.max(0, q - (TAIL * s) / SEGMENTS), from, to, camera, positions, at * 3 + s * 6)
    place(Math.max(0, q - (TAIL * (s + 1)) / SEGMENTS), from, to, camera, positions, at * 3 + s * 6 + 3)
    const alpha = TAIL_ALPHA * (1 - (s + 0.5) / SEGMENTS)
    ink(colour, alpha, LIGHT, colours, at * 4 + s * 8)
    ink(colour, alpha, LIGHT, colours, at * 4 + s * 8 + 4)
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
// the plane growing from a tenth of its reach to the whole of it, fading. A
// refined ask's — a search by the same token after an earlier one in its
// walk — is the smaller, by REFINED, and the brighter, by REFINED_INK.
export const pulseOf = (t, reach, refined = false) => reach * (PULSE_FROM + (1 - PULSE_FROM) * ease(between(t / PULSE_MS))) * (refined ? REFINED : 1)
export const pulseAlpha = (t, refined = false) => Math.min(1, PULSE_ALPHA * (1 - between(t / PULSE_MS)) * (refined ? REFINED_INK : 1))

// rayAlpha is a ray's by its time: a second, from RAY_ALPHA to nothing.
export const rayAlpha = (t) => RAY_ALPHA * (1 - between(t / RAY_MS))

// newEffects is what a scene keeps for its effects, made once for a graph of
// n stars and as many comets: a head and a tail a comet — a beam's too, for a
// beam is a comet's slot flown straight —, a ring a star — its scale and its
// alpha alone, for it stands where its star stands, in its colour —, a ray a
// star, the pulse at the centre, the glow of a star a read asked for — a
// colour and an alpha, for it stands where its star stands, at its size — and
// a thread for each of the THREADS links a hop may light at once. Every array
// starts at nothing, and is written into: made again only with the graph.
export function newEffects(n, comets = COMETS) {
  const ends = SEGMENTS * 2
  return {
    n,
    comets,
    head: { place: new Float32Array(comets * 3), colour: new Float32Array(comets * 4), size: new Float32Array(comets) },
    tail: { place: new Float32Array(comets * ends * 3), colour: new Float32Array(comets * ends * 4) },
    ring: { scale: new Float32Array(n), alpha: new Float32Array(n) },
    ray: { alpha: new Float32Array(n) },
    pulse: { reach: 0, alpha: 0 },
    halo: { colour: new Float32Array(n * 3), alpha: new Float32Array(n) },
    thread: { place: new Float32Array(THREADS * 6), colour: new Float32Array(THREADS * 8) },
    was: new Uint8Array(comets), // the comets that stood in the last step: a comet that landed is taken out once
    on: { head: false, tail: false, ring: false, ray: false, pulse: false, halo: false, thread: false }, // whether anything stands in each: an object with nothing in it is not drawn
  }
}

export const NEVER = -1e12 // a time nothing was ever at

// stepEffects writes what a Replay's clock holds into the arrays the effects'
// objects draw from. st is the clock's own state, read at `now` and never
// changed: comets — live, the star each reaches, its actor's mark on the
// canvas (mark, x y in pixels), its actor (-1: nobody's, the ink), whether it
// carries a search, when it left —, the change each star is under (flare:
// when it began and its kind), when a search's row lit each star (hit: at,
// its rank and the row's size), when the pulse left the centre (centre) and
// whether it was a refined ask's (refined), the glow of the stars reads asked
// for (halo: when each began, its actor and the event it lasts until), the
// threads along the links (thread: the event each was lit at, its two stars
// and its actor), and the event the clock is at (k). A comet's slot with
// `beam` set is a read's: its stroke is straight and to the centre when the
// star it asked for is none of the graph's.
// scene is what the engine knows and a page does not: where the stars stand
// (positions), where the camera stands (camera), where a pixel is in the
// scene at the depth of a star (world(x, y, star, out); -1 is the centre's
// depth), the actors' colours in linear light (a colour three of the array),
// the ink, the centre, the reach of the linked core and a head's radius in
// the scene's units. What stands is said in fx.on. Nothing is made.
export function stepEffects(fx, st, now, scene) {
  const on = fx.on
  on.head = on.tail = on.ring = on.ray = on.pulse = on.halo = on.thread = false
  const P = scene.positions
  if (st.comets) {
    const { live, star, mark, actor, search, start, beam } = st.comets
    for (let j = 0; j < fx.comets; j++) {
      if (!live[j]) {
        if (fx.was[j]) {
          fx.tail.colour.fill(0, j * SEGMENTS * 8, (j + 1) * SEGMENTS * 8)
          fx.head.colour.fill(0, j * 4, j * 4 + 4)
          fx.was[j] = 0
        }
        continue
      }
      fx.was[j] = 1
      const i = star[j]
      const straight = Boolean(beam && beam[j])
      if (search[j] || i < 0) {
        TO[0] = scene.centre[0]
        TO[1] = scene.centre[1]
        TO[2] = scene.centre[2]
      } else {
        TO[0] = P[i * 3]
        TO[1] = P[i * 3 + 1]
        TO[2] = P[i * 3 + 2]
      }
      scene.world(mark[j * 2], mark[j * 2 + 1], search[j] || i < 0 ? -1 : i, FROM)
      const a = actor[j] * 3
      for (let c = 0; c < 3; c++) COLOUR[c] = a < 0 ? scene.ink[c] : scene.actorColour[a + c]
      const p = wayOf(now - start[j])
      if (straight) beamTailInto(p, FROM, TO, COLOUR, fx.tail.place, fx.tail.colour, j * SEGMENTS * 2)
      else tailInto(p, FROM, TO, scene.camera, COLOUR, fx.tail.place, fx.tail.colour, j * SEGMENTS * 2)
      fx.head.place.set(straight ? beamInto(p, FROM, TO, HEAD_AT) : cometInto(p, FROM, TO, scene.camera, HEAD_AT), j * 3)
      ink(COLOUR, 1, LIGHT, fx.head.colour, j * 4)
      fx.head.size[j] = scene.headSize * (straight ? BEAM_HEAD : 1)
      on.head = on.tail = true
    }
  }
  // The glow of a star a read asked for: in its actor's colour, while the
  // clock is before the walk's next event and within the glow's time.
  if (st.halo) {
    fx.halo.alpha.fill(0)
    for (let i = 0; i < fx.n; i++) {
      const alpha = haloAlpha(now - st.halo.at[i], st.k >= 0 && st.k >= st.halo.until[i], Boolean(st.calm))
      const a = st.halo.actor[i] * 3
      if (!(alpha > 0) || a < 0 || !scene.actorColour) continue
      for (let c = 0; c < 3; c++) fx.halo.colour[i * 3 + c] = scene.actorColour[a + c]
      fx.halo.alpha[i] = alpha
      on.halo = true
    }
  }
  // A thread along the link of a hop: between its two stars as they stand
  // now, in its actor's colour, by the events since the hop.
  if (st.thread) {
    fx.thread.colour.fill(0)
    for (let j = 0; j < THREADS; j++) {
      if (!st.thread.live[j]) continue
      const alpha = threadAlpha(st.k - st.thread.event[j])
      const a = st.thread.actor[j] * 3
      if (!(alpha > 0) || a < 0 || !scene.actorColour) continue
      const x = st.thread.a[j] * 3
      const y = st.thread.b[j] * 3
      for (let c = 0; c < 3; c++) {
        fx.thread.place[j * 6 + c] = P[x + c]
        fx.thread.place[j * 6 + 3 + c] = P[y + c]
      }
      for (let c = 0; c < 3; c++) COLOUR[c] = scene.actorColour[a + c]
      ink(COLOUR, alpha, LIGHT, fx.thread.colour, j * 8)
      ink(COLOUR, alpha, LIGHT, fx.thread.colour, j * 8 + 4)
      on.thread = true
    }
  }
  if (st.flare)
    for (let i = 0; i < fx.n; i++) {
      const q = st.flare.kind[i] ? (now - st.flare.at[i]) / CHANGE_MS : 1
      if (q >= 0 && q < 1) {
        fx.ring.scale[i] = ringScale(q)
        fx.ring.alpha[i] = ringAlpha(q)
        on.ring = true
      } else fx.ring.alpha[i] = 0
    }
  if (st.hit)
    for (let i = 0; i < fx.n; i++) {
      const t = now - st.hit.at[i]
      if (t >= 0 && t < hitLife(st.hit.rank[i], st.hit.of[i])) {
        fx.ray.alpha[i] = rayAlpha(t) * (st.hit.dim && st.hit.dim[i] ? DIM : 1)
        on.ray = true
      } else fx.ray.alpha[i] = 0
    }
  const t = now - st.centre
  if (t >= 0 && t < PULSE_MS) {
    fx.pulse.reach = pulseOf(t, scene.reach, Boolean(st.refined))
    fx.pulse.alpha = pulseAlpha(t, Boolean(st.refined))
    on.pulse = true
  } else fx.pulse.alpha = 0
  return fx
}
const TO = new Float32Array(3)
const FROM = new Float32Array(3)
const HEAD_AT = new Float32Array(3)
const COLOUR = new Float32Array(3)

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

// HALO_VERTEX draws the glow of a star a read asked for: a soft disc about
// the star's own place, three times its size, in the actor's colour by the
// glow's alpha, lit — the bloom takes it. The disc is the head's.
const HALO_VERTEX = /* glsl */ `
attribute vec3 iPos;
attribute vec3 iColor;
attribute float iSize;
attribute float iAlpha;
varying vec2 vUv;
varying vec4 vColor;
void main() {
  vec4 mv = modelViewMatrix * vec4(iPos, 1.0);
  mv.xy += position.xy * iSize * ${HALO.toFixed(1)};
  gl_Position = projectionMatrix * mv;
  vUv = position.xy;
  vColor = vec4(iColor * iAlpha * ${LIGHT.toFixed(1)}, iAlpha);
}`
const QUAD = [-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, 1, 0]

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
  vColor = vec4(iColor * iAlpha * ${LIGHT.toFixed(1)}, iAlpha);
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
// RAY_VERTEX draws a ray from the centre to a star: the star's own place and
// colour, shared with the stars' mesh, by the ray's alpha, lit. The first end
// of each line is the centre.
const RAY_VERTEX = /* glsl */ `
attribute vec3 iPos;
attribute vec3 iColor;
attribute float iAlpha;
uniform vec3 uCentre;
varying vec4 vColor;
void main() {
  gl_Position = projectionMatrix * modelViewMatrix * vec4(mix(uCentre, iPos, position.x), 1.0);
  vColor = vec4(iColor * iAlpha * ${LIGHT.toFixed(1)}, iAlpha);
}`

// mountEffects adds the effects' objects to the scene, over the arrays of fx
// (newEffects), and gives back what the scene shows of them: each drawn only
// while something stands in it (fx.on), none frustum-culled. shared is the
// stars' mesh own place, colour and size attributes: a ring and a ray stand
// where their star stands, a ring at its size, in its colour, with no copy of
// their own. ink is the pulse's colour.
export function mountEffects(fx, scene, shared, ink = [1, 1, 1]) {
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
  const rays = new THREE.InstancedBufferGeometry()
  rays.setAttribute('position', new THREE.Float32BufferAttribute([0, 0, 0, 1, 0, 0], 3))
  rays.setAttribute('iPos', shared.iPos)
  rays.setAttribute('iColor', shared.iColor)
  rays.setAttribute('iAlpha', new THREE.InstancedBufferAttribute(fx.ray.alpha, 1))
  rays.instanceCount = fx.n
  const rayUniform = { value: new THREE.Vector3() }
  const ray = new THREE.LineSegments(rays, new THREE.ShaderMaterial({ vertexShader: RAY_VERTEX, fragmentShader: LINE_FRAGMENT, uniforms: { uCentre: rayUniform }, transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false }))
  ray.frustumCulled = false
  ray.renderOrder = 1
  ray.visible = false
  scene.add(ray)
  const pulse = new THREE.LineSegments(new THREE.BufferGeometry().setAttribute('position', new THREE.BufferAttribute(circle(CIRCLE, true), 3)), new THREE.LineBasicMaterial({ transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false }))
  pulse.material.color.setRGB(ink[0] * LIGHT, ink[1] * LIGHT, ink[2] * LIGHT)
  pulse.frustumCulled = false
  pulse.renderOrder = 1
  pulse.visible = false
  scene.add(pulse)
  const halos = new THREE.InstancedBufferGeometry()
  halos.setAttribute('position', new THREE.Float32BufferAttribute(QUAD, 3))
  halos.setIndex([0, 1, 2, 0, 2, 3])
  halos.setAttribute('iPos', shared.iPos)
  halos.setAttribute('iColor', new THREE.InstancedBufferAttribute(fx.halo.colour, 3))
  halos.setAttribute('iSize', shared.iSize)
  halos.setAttribute('iAlpha', new THREE.InstancedBufferAttribute(fx.halo.alpha, 1))
  halos.instanceCount = fx.n
  const halo = new THREE.Mesh(halos, new THREE.ShaderMaterial({ vertexShader: HALO_VERTEX, fragmentShader: HEAD_FRAGMENT, transparent: true, premultipliedAlpha: true, depthTest: false, depthWrite: false, blending: THREE.AdditiveBlending }))
  halo.frustumCulled = false
  halo.renderOrder = 1
  halo.visible = false
  scene.add(halo)
  const thread = lines(fx.thread.place, fx.thread.colour, THREADS * 2, 1)
  const objects = [tail, ray, head, ring, pulse, halo, thread]
  const before = new Map()
  const out = {
    tail,
    ray,
    head,
    ring,
    pulse,
    halo,
    thread,
    // warm shows every object for one frame with nothing to draw, and unwarm
    // puts back what stood. A program is linked and read by the driver at its
    // first use: in the warm frame that is the load's, not the first event's —
    // where the read stands before the first frames of a play.
    warm: () => {
      for (const m of objects) {
        const r = m.geometry.drawRange
        before.set(m, [m.visible, r.start, r.count])
        m.visible = true
        m.geometry.setDrawRange(0, 0)
      }
    },
    unwarm: () => {
      for (const m of objects) {
        const was = before.get(m)
        if (!was) continue
        m.visible = was[0]
        m.geometry.setDrawRange(was[1], was[2])
      }
      before.clear()
    },
    // show draws what stands in the effects and hides the rest, and places
    // what the scene says: the rays from the centre, the pulse about it. The
    // engine calls it before a frame, once for what was written since the last.
    show: (centre = [0, 0, 0]) => {
      tail.visible = fx.on.tail
      ray.visible = fx.on.ray
      head.visible = fx.on.head
      ring.visible = fx.on.ring
      pulse.visible = fx.on.pulse
      halo.visible = fx.on.halo
      thread.visible = fx.on.thread
      // The engine flags what it mounted by name; the walk's two are flagged here, each time something stands in them.
      if (fx.on.halo) for (const attr of [halos.attributes.iColor, halos.attributes.iAlpha]) attr.needsUpdate = true
      if (fx.on.thread) for (const attr of [thread.geometry.attributes.position, thread.geometry.attributes.color]) attr.needsUpdate = true
      if (fx.on.ray) rayUniform.value.set(centre[0], centre[1], centre[2])
      if (fx.on.pulse) {
        pulse.position.set(centre[0], centre[1], centre[2])
        pulse.scale.set(fx.pulse.reach, 1, fx.pulse.reach)
        pulse.material.opacity = fx.pulse.alpha
      }
    },
    dispose: () => {
      for (const m of [tail, ray, head, ring, pulse, halo, thread]) {
        scene.remove(m)
        m.geometry.dispose()
        m.material.dispose()
      }
    },
  }
  return out
}
