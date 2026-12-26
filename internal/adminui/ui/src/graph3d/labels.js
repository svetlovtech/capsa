// Which stars carry a label on the canvas, and where: pure. The engine hands
// the stars as the camera sees them and measures the titles; this says which
// label stands and in which box, so none is over another or over the edge.
// A label is a title beside its star. The hovered star's card is placed first
// and every label keeps clear of it. The selected star and its neighbours
// are named before the hubs — the eight most linked, named at rest alone —
// and a hub is named only while its star is larger than six pixels on the
// canvas and no labelled star stands within a label's height of it: the core
// is not crowded. The most linked star is the one hub named whatever the
// crowd around it: a graph at rest names its centre. A star drawn dim — by a
// search, by the hops of an opened star, by a constellation chosen — is named
// by no label. A constellation is named after the hubs, at rest alone:
// the six biggest, each beside its outermost star — on the side away from
// the centre of the linked stars, as an atlas writes its figures at the rim
// — and only while its radius on the canvas is forty pixels or more and its
// hub is not dimmed. Its name carries its count of stars: the text the layer
// writes is the text whose width it was given. It keeps clear of every label,
// of the card and of the edge, and stands or is dropped — it is not moved.

export const HUB_LABELS = 8
export const CONSTELLATION_LABELS = 6
export const CONSTELLATION_RADIUS = 40 // a constellation's radius on the canvas, in pixels, under which it is not named
export const LABEL_MIN = 6 // a star's radius on the canvas, in pixels
export const LABEL_HEIGHT = 16
export const CARD_HEIGHT = 58
export const CARD_MIN_WIDTH = 200
const GAP = 6 // between a star and what is written beside it
const EDGE = 4 // kept clear of the canvas's edge
const PAD = 2 // between two boxes

const over = (a, b) => a.x < b.x + b.w + PAD && a.x + a.w + PAD > b.x && a.y < b.y + b.h + PAD && a.y + a.h + PAD > b.y
const inside = (b, width, height) =>
  b.x >= EDGE && b.y >= EDGE && b.x + b.w <= width - EDGE && b.y + b.h <= height - EDGE

// cardAt is where the hovered star's card stands: beside the star on its
// right and inside the canvas — on its left when the right has no room, and
// never off the top or the bottom.
export function cardAt(x, y, r, w, h, width, height) {
  let bx = x + r + GAP
  if (bx + w > width - EDGE) bx = x - r - GAP - w
  bx = Math.max(EDGE, Math.min(bx, width - w - EDGE))
  const by = Math.max(EDGE, Math.min(y - h / 2, height - h - EDGE))
  return { x: bx, y: by, w, h }
}

// constellationBoxes is where a constellation's name may stand: beside its
// outermost star as a star's label is, a gap away from its radius — on the
// side away from the linked centre first, then on the other.
const constellationBoxes = (c) => {
  const y = c.y - LABEL_HEIGHT / 2
  const right = { x: c.x + c.r + GAP, y, w: c.w, h: LABEL_HEIGHT }
  const left = { x: c.x - c.r - GAP - c.w, y, w: c.w, h: LABEL_HEIGHT }
  return c.x >= c.cx ? [right, left] : [left, right]
}

// placeLabels takes the stars as the canvas sees them (x, y, the radius on
// the canvas and the distance from the camera, four a star), the stars by
// links — the most linked first — and what is lit: the hovered star, the
// selected one and its neighbours, and the search's matches; dim marks every
// star drawn under a half. measure gives a title's width; card is the hovered
// star's box when one is hovered. pinned is a star named whatever dims it —
// the opened star at one hop or two. It
// answers the labels that stand, in their order of claim, and the card's
// place. A star behind the camera is nowhere. constellations are the
// communities as the canvas sees them — their hub, their outermost star's
// x, y and radius, the linked centre's x and y, the radius of the community,
// the distance of the star and the width of the name — the biggest first;
// their labels come last, at rest alone.
export function placeLabels({ screen, hubs = [], hovered = -1, selected = -1, kin = [], match = null, dim = null, pinned = -1, width, height, measure, card = null, constellations = [] }) {
  const taken = []
  let box = null
  if (hovered >= 0 && card && screen[hovered * 4 + 3] > 0) {
    box = cardAt(screen[hovered * 4], screen[hovered * 4 + 1], screen[hovered * 4 + 2], card.w, card.h, width, height)
    taken.push(box)
  }
  const labels = []
  const named = new Uint8Array(screen.length / 4)
  const placed = [] // the stars a label stands on
  // claim names a star: lead is the most linked, which no crowd keeps unnamed;
  // whatever says a dimmed star is named all the same.
  const claim = (i, kind, lead = false, whatever = false) => {
    if (i < 0 || named[i] || (!whatever && ((match && !match[i]) || (dim && dim[i])))) return
    const o = i * 4
    if (!(screen[o + 3] > 0) || screen[o + 2] < LABEL_MIN) return
    if (kind === 'hub' && !lead && placed.some((j) => Math.hypot(screen[j * 4] - screen[o], screen[j * 4 + 1] - screen[o + 1]) < LABEL_HEIGHT)) return
    const w = measure(i)
    const y = screen[o + 1] - LABEL_HEIGHT / 2
    for (const b of [
      { x: screen[o] + screen[o + 2] + GAP, y, w, h: LABEL_HEIGHT },
      { x: screen[o] - screen[o + 2] - GAP - w, y, w, h: LABEL_HEIGHT },
    ]) {
      if (!inside(b, width, height) || taken.some((t) => over(b, t))) continue
      named[i] = 1
      placed.push(i)
      taken.push(b)
      labels.push({ i, kind, ...b })
      return
    }
  }
  if (selected >= 0) {
    claim(selected, 'kin', false, selected === pinned)
    for (const j of kin) claim(j, 'kin')
  }
  if (hovered < 0 && selected < 0)
    for (const [rank, i] of hubs.entries()) {
      if (labels.length >= HUB_LABELS) break
      claim(i, 'hub', rank === 0)
    }
  if (hovered < 0 && selected < 0) {
    let named = 0
    for (const c of constellations) {
      if (named >= CONSTELLATION_LABELS) break
      if (!(c.d > 0) || !(c.rad >= CONSTELLATION_RADIUS)) continue
      if ((match && !match[c.hub]) || (dim && dim[c.hub])) continue
      for (const b of constellationBoxes(c)) {
        if (!inside(b, width, height) || taken.some((t) => over(b, t))) continue
        taken.push(b)
        labels.push({ hub: c.hub, community: c.id, size: c.size, kind: 'constellation', ...b })
        named++
        break
      }
    }
  }
  return { labels, card: box }
}
