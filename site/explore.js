// The site serves a static, reproducible example. The console uses its own
// authenticated graph and never imports the sample notes or rankings.
;(() => {
  const notes = window.capsaGalaxyNotes
  const sky = window.capsaSky
  const index = new Map(notes.map(([id], i) => [id, i]))
  const edges = notes.flatMap((row, i) => row[4].map(id => [i, index.get(id)]))
  const layout = sky.layout(notes.length, edges)
  const match = notes.map(() => true)
  const title = i => notes[i][1]
  const colours = { Project: '#ffba85', Print: '#c5a2ff', Field: '#78dfce', Design: '#8abdff' }
  // Cosines for the top 20 paragraphs per question. Mean pooling over
  // MiniLM-L6-v2 WordPiece outputs, L2-normalised, rounded to four places.
  const questions = [["What image did we pick for the book jacket?",[["guide-cover",0.4736],["ridge-palette",0.3963],["ridge-photo",0.3656],["type-proof",0.3609],["cover-proof",0.3604],["station-sketch",0.3421],["edition-desk",0.3376],["next-edition",0.3264],["canal-bricks",0.3228],["contents",0.3186],["archive-copy",0.3142],["photo-credit",0.3135],["thank-you-note",0.3128],["ridge-silhouette",0.3086],["print-run",0.2829],["contact-sheet",0.281],["cover-lettering",0.2769],["trail-guide",0.2741],["dawn-sketch",0.2701],["printer-brief",0.2642]]],
    ["Where do we meet for the walk?",[["trailhead",0.5306],["ridge-walk",0.4478],["trail-guide",0.4252],["field-notebook",0.3892],["meeting-photo",0.3874],["route-copy",0.3861],["contents",0.365],["thank-you-note",0.3131],["ridge-photo",0.2672],["map-key",0.2406],["train-copy",0.2288],["corrections-list",0.2239],["clock-detail",0.2236],["walk-list",0.2115],["blossom-sketch",0.2031],["body-leading",0.1918],["orchard-spread",0.1773],["comment-slips",0.1757],["reader-letter",0.1722],["edition-desk",0.1713]]],
    ["How many copies can we sell?",[["print-run",0.5668],["packing-count",0.4636],["contributors",0.3831],["edition-desk",0.3091],["printer-brief",0.3021],["cover-proof",0.2969],["proof-envelope",0.2794],["insert-tray",0.2518],["delivery-slip",0.2181],["press-sheet",0.2071],["next-edition",0.206],["archive-copy",0.1962],["type-proof",0.1852],["thank-you-note",0.1826],["photo-credit",0.1767],["contents",0.1726],["trail-guide",0.1701],["comment-slips",0.1699],["proof-deadline",0.1661],["folded-dummy",0.1504]]]]

  const stop = new Set('what did we for the where do how many can'.split(' '))
  const words = text => text.toLowerCase().match(/[a-z0-9]+/g) || []
  const paragraphs = notes.map(row => words(row[3]))
  const avg = paragraphs.reduce((sum, a) => sum + a.length, 0) / notes.length

  function bm25(terms) {
    const scores = notes.map((_, i) => [i, 0])
    for (const word of terms) {
      const freq = paragraphs.map(tokens => tokens.filter(t => t === word).length)
      const df = freq.filter(Boolean).length
      const weight = Math.log(1 + (notes.length - df + 0.5) / (df + 0.5))
      for (const [i] of scores) {
        const norm = 1.2 * (0.25 + 0.75 * paragraphs[i].length / avg)
        scores[i][1] += weight * freq[i] * 2.2 / (freq[i] + norm)
      }
    }
    return scores.filter(row => row[1] > 0).sort((a, b) => b[1] - a[1]).slice(0, 20)
  }

  function combine(lists) {
    const scores = new Map()
    for (const list of lists) {
      list.forEach(([i], rank) => scores.set(i, (scores.get(i) || 0) + 1 / (61 + rank)))
    }
    return [...scores].sort((a, b) => b[1] - a[1])
  }

  const find = selector => document.querySelector('#explore ' + selector)
  const panel = document.getElementById('sky-demo')
  const canvas = find('#sky')
  const dropdown = find('select')
  const scene = sky.create(canvas, 'galaxy-disk.webp')
  const pause = find('#sky-pause')
  const expand = find('#sky-expand')
  const screen = find('.observatory')
  const reduced = matchMedia('(prefers-reduced-motion: reduce)')
  let playing = !reduced.matches
  function motion(on) {
    playing = on
    scene.motion(on)
    pause.classList.toggle('paused', !on)
    pause.title = on ? 'Pause motion' : 'Play motion'
    pause.setAttribute('aria-label', pause.title)
  }
  motion(playing)
  pause.addEventListener('click', () => motion(!playing))
  reduced.addEventListener('change', () => motion(!reduced.matches))
  find('#sky-reset').addEventListener('click', () => scene.reset())
  expand.hidden = !document.fullscreenEnabled
  expand.addEventListener('click', async () => {
    try {
      if (document.fullscreenElement === screen) await document.exitFullscreen()
      else await screen.requestFullscreen()
    } catch {
      expand.hidden = true
    }
  })
  document.addEventListener('fullscreenchange', () => {
    expand.title = document.fullscreenElement === screen ? 'Exit full screen' : 'Full screen'
    expand.setAttribute('aria-label', expand.title)
  })
  const button = (text, handle) => {
    const item = document.createElement('button')
    item.type = 'button'
    item.textContent = text
    item.addEventListener('click', handle)
    return item
  }
  let engine = 'vector', question = 0, active = 0, terms, results
  let view
  const hits = []
  const radius = i => Math.min(5, 2.6 + Math.sqrt(notes[i][4].length) * 0.9)
  function paint() {
    scene.update({
      width: canvas.clientWidth, height: canvas.clientHeight, layout, view, edges,
      active, emphasis: results.map(([i]) => i), match, title, radius,
      color: i => colours[notes[i][2]],
    })
  }
  function resize() {
    const w = canvas.clientWidth, h = canvas.clientHeight
    const dpr = Math.min(2, window.devicePixelRatio || 1)
    canvas.width = Math.round(w * dpr)
    canvas.height = Math.round(h * dpr)
    view = sky.fit(w, h - 65)
    view.ty += 30
    paint()
  }

  function select(i) {
    active = i
    dropdown.value = String(i)
    const [id, name, , excerpt] = notes[i]
    const source = find('#sky-source')
    const folder = ['guide-cover', 'print-run', 'proof-deadline'].includes(id) ? 'example' : 'galaxy'
    source.href = folder + '/' + id + '.md'
    source.textContent = name
    find('#sky-excerpt').replaceChildren(...excerpt.split(/([a-z0-9]+)/i).map(text => {
      if (engine === 'vector' || !terms.includes(text.toLowerCase())) return text
      const mark = document.createElement('mark')
      mark.textContent = text
      return mark
    }))
    const related = new Set()
    for (const [a, b] of edges) {
      if (a === i) related.add(b)
      if (b === i) related.add(a)
    }
    const neighbours = find('#sky-neighbours')
    const hadFocus = neighbours.contains(document.activeElement)
    neighbours.replaceChildren(...[...related].map(j => button(title(j), () => select(j))))
    if (hadFocus) source.focus({ preventScroll: true })
    for (const [j, item] of hits) item.setAttribute('aria-pressed', i === j)
    if (view) paint()
  }

  function search() {
    const [query, cosines] = questions[question]
    terms = words(query).filter(t => !stop.has(t))
    const lexical = bm25(terms)
    const vector = cosines.map(([id, score]) => [index.get(id), score])
    const ranking = engine === 'words' ? lexical : engine === 'vector' ? vector : combine([lexical, vector])
    results = ranking.slice(0, 3)
    find('#technique').textContent = {
      words: 'BM25 rewards exact words. Rarer matches count more. Look for the highlights below.',
      vector: ['“Book jacket” finds the cover, even though the note uses different words.',
        'A question about meeting finds the landmark where the group starts.',
        'The print run and the reserved copies explain how many are for sale.'][question],
      both: 'Hybrid combines the two rankings. A note earns points from each list it appears in.',
    }[engine]
    queryButtons.forEach((item, i) => item.setAttribute('aria-pressed', question === i))
    for (const item of engines) item.setAttribute('aria-pressed', item.dataset.engine === engine)
    hits.length = 0
    const items = results.map(([i, score]) => {
      const row = document.createElement('li')
      const link = button(title(i), () => select(i))
      const value = document.createElement('span')
      value.textContent = score.toFixed(engine === 'both' ? 4 : 3)
      link.append(value)
      hits.push([i, link])
      row.append(link)
      return row
    })
    find('.matches').replaceChildren(...items)
    select(results[0][0])
  }

  const queryButtons = questions.map(([text], i) => button(text, () => { question = i; search() }))
  find('.queries').append(...queryButtons)
  const engines = panel.querySelectorAll('[data-engine]')
  engines.forEach(tab => tab.addEventListener('click', () => { engine = tab.dataset.engine; search() }))
  find('#sky-count').textContent = notes.length + ' notes · ' + edges.length + ' links'
  for (const i of [...index.values()].sort((a, b) => title(a).localeCompare(title(b)))) {
    dropdown.add(new Option(title(i), String(i)))
  }
  dropdown.addEventListener('change', () => select(Number(dropdown.value)))
  let drag = null
  canvas.addEventListener('pointerdown', event => {
    if (!event.isPrimary || event.button !== 0) return
    drag = { id: event.pointerId, x: event.clientX, y: event.clientY, moved: false }
    canvas.setPointerCapture(event.pointerId)
    scene.grab(true)
  })
  canvas.addEventListener('pointermove', event => {
    if (!drag || drag.id !== event.pointerId) return
    const dx = event.clientX - drag.x, dy = event.clientY - drag.y
    if (!drag.moved && Math.hypot(dx, dy) < 5) return
    drag.moved = true
    scene.turn(dx, dy)
    drag.x = event.clientX
    drag.y = event.clientY
  })
  canvas.addEventListener('pointerup', event => {
    if (!drag || drag.id !== event.pointerId) return
    const { left, top } = canvas.getBoundingClientRect()
    const target = drag.moved ? -1 : scene.at(event.clientX-left, event.clientY-top, event.pointerType === 'touch' ? 8 : 0)
    if (target >= 0) select(target)
  })
  canvas.addEventListener('lostpointercapture', event => {
    if (drag?.id === event.pointerId) {
      drag = null
      scene.grab(false)
    }
  })
  canvas.addEventListener('keydown', event => {
    if (event.key === 'Home') scene.reset()
    else if (event.key === 'ArrowLeft') scene.turn(-25, 0)
    else if (event.key === 'ArrowRight') scene.turn(25, 0)
    else if (event.key === 'ArrowUp') scene.turn(0, 25)
    else if (event.key === 'ArrowDown') scene.turn(0, -25)
    else return
    event.preventDefault()
  })
  panel.hidden = false
  search()
  resize()
  new ResizeObserver(resize).observe(canvas)
  document.fonts.ready.then(resize)
})()
