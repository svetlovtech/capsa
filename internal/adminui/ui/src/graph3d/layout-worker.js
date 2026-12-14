// The layout in a module worker. The page hands it the stars and their
// lines; the worker steps the layout by hand — the simulation's own timer is
// never started — and posts the positions every few ticks until rest, so the
// graph is seen assembling itself.
//
// The message that starts it carries `every`, the ticks between two posts.
// Under reduced motion the page sends 0: the positions at rest alone, posted
// once. A post is { positions: Float32Array, tick, ticks, rest }, its buffer
// transferred.
import { newLayout } from './layout.js'

self.onmessage = (e) => {
  const { n, pairs, every = 4 } = e.data
  const layout = newLayout(n, new Int32Array(pairs))
  const post = (rest) => {
    const positions = layout.positions()
    self.postMessage({ positions, tick: layout.tick, ticks: layout.ticks, rest }, [positions.buffer])
  }
  if (every) {
    while (!layout.step()) if (layout.tick % every === 0) post(false)
  } else {
    while (!layout.step());
  }
  post(true)
}
