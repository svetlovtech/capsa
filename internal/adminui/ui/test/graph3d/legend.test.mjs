import test from 'node:test'
import assert from 'node:assert/strict'
import { CONSTELLATIONS, HUBS, captionOf, hubsOf, keptOf, listOf, listed, maskOf, matchOf, pathSaid, readKinds, saidOf, sentences, writeKinds } from '../../src/graph3d/legend.js'
import { placeSearch, rawOf, readPlace, searchOf } from '../../src/graph3d/explore.js'

const star = (path, type, links = 0, title = '') => ({ path, title, type, links_in: links, links_out: 0 })
// Nine stars of four kinds, one of them unlinked.
const nodes = [
  star('a/one', 'Note', 3, 'One'),
  star('b/two', 'Decision', 7, 'Two'),
  star('c/three', 'Note', 0),
  star('d/four', 'Note', 5, 'Four'),
  star('e/five', 'Skill', 5, 'Five'),
  star('f/six', 'Decision', 1, 'Six'),
  star('g/seven', 'Note', 2, 'Seven'),
  star('h/eight', 'Concept', 9, 'Eight'),
  star('i/nine', 'Note', 5, 'Nine'),
]

test('the mask of a set of kinds: none pressed is every star, one its stars, two both, a kind the base lacks nothing', () => {
  assert.equal(maskOf(nodes, []), null, 'no kind pressed: every star, and no mask to hand')
  assert.equal(maskOf(nodes, null), null)
  assert.deepEqual(maskOf(nodes, ['Decision']), [false, true, false, false, false, true, false, false, false])
  assert.deepEqual(maskOf(nodes, ['Note', 'Decision']), [true, true, true, true, false, true, true, false, true])
  assert.equal(maskOf(nodes, ['Note', 'Skill', 'Decision', 'Concept']).every(Boolean), true, 'every kind pressed: every star')
  assert.equal(maskOf(nodes, ['Task']), null, 'a kind the base lacks alone is as nothing pressed')
  assert.deepEqual(maskOf(nodes, ['Task', 'Skill']), [false, false, false, false, true, false, false, false, false], 'and beside another it adds no star')
})

test('the search and the kinds combine: a star is kept that both keep; one alone is its own; none is nothing', () => {
  const kinds = maskOf(nodes, ['Note'])
  const seven = searchOf(nodes, 'seven') // g/seven alone, by its title and its path
  const two = searchOf(nodes, 'two') // b/two alone, a Decision
  assert.equal(keptOf(null, null), null)
  assert.equal(keptOf(seven, null), seven, 'no kind pressed: the search alone')
  assert.equal(keptOf(null, kinds), kinds, 'no query: the kinds alone')
  assert.deepEqual(keptOf(seven, kinds), [false, false, false, false, false, false, true, false, false], 'a Note the search finds is kept')
  assert.deepEqual(keptOf(two, kinds), nodes.map(() => false), 'a Decision the search finds is left out by the kinds')
  assert.deepEqual(keptOf(seven, kinds), seven.map((s, i) => Boolean(s && kinds[i])), 'both: what the search and the kinds keep')
  assert.deepEqual(keptOf([true, false, true], [true, true, false]), [true, false, false])
  // The page reads its match at every star: with no query and no kind pressed it is an array still — every star kept — and
  // never the null the scene is given (a page that read that null as an array rendered nothing).
  const every = searchOf(nodes, '')
  assert.deepEqual(matchOf('', every, null), every, 'nothing pressed: every star')
  assert.deepEqual(matchOf('  ', every, null), every, 'a blank query is no query')
  assert.deepEqual(matchOf('', every, kinds), kinds, 'the kinds alone')
  assert.deepEqual(matchOf('seven', seven, null), seven, 'the search alone')
  assert.deepEqual(matchOf('seven', seven, kinds), seven.map((s, i) => Boolean(s && kinds[i])), 'both: what the search and the kinds keep')
})

test('the address carries the set of kinds — written, read, each once — with the star and the hops', () => {
  assert.deepEqual(readKinds('Note,Decision'), ['Note', 'Decision'])
  assert.deepEqual(readKinds('Note,Note, Decision'), ['Note', 'Decision'], 'a kind stands once')
  assert.deepEqual(readKinds('Note,,,'), ['Note'], 'an empty one is out')
  assert.deepEqual(readKinds(null), [])
  assert.equal(writeKinds(['Note', 'Decision']), 'Note,Decision')
  assert.equal(writeKinds([]), '')
  assert.equal(writeKinds(['A/B', 'C & D']), 'A%2FB,C%20%26%20D', 'a kind is encoded as a path is')
  assert.equal(placeSearch({ star: '', near: false, hop: 0, kinds: ['Note', 'Decision'] }), 'kind=Note,Decision')
  assert.equal(placeSearch({ star: 'ops/deploy', near: true, hop: 1, kinds: ['Note'] }), 'star=ops%2Fdeploy&near=1&hop=1&kind=Note', 'combined with star= and hop=')
  assert.equal(placeSearch({ star: 'a', near: false, hop: 0, kinds: [] }), 'star=a', 'no kind pressed writes nothing')
  assert.deepEqual(readPlace('?kind=Note,Decision&star=a%20b&hop=2'), { star: 'a b', near: false, hop: 2, to: '', kinds: ['Note', 'Decision'] })
  assert.deepEqual(readPlace('?star=a'), { star: 'a', near: false, hop: 0, to: '', kinds: [] }, 'no kind in the address: none pressed')
  assert.deepEqual(readPlace(placeSearch({ star: 'a/b', near: false, hop: 0, to: '', kinds: ['Note', 'Decision'] })).kinds, ['Note', 'Decision'], 'what is written is read back')
  // A kind the base lacks is dropped: the set keeps what the stars have.
  const kept = (kinds) => kinds.filter((k) => nodes.some((n) => n.type === k))
  assert.deepEqual(kept(readPlace('?kind=Note,Task').kinds), ['Note'])
  assert.deepEqual(kept(readPlace('?kind=Task').kinds), [], 'and alone: nothing pressed')
})

test('a comma inside a kind is written encoded and is no separator: the list is split before each kind is decoded', () => {
  assert.equal(writeKinds(['A,B', 'Note']), 'A%2CB,Note')
  assert.deepEqual(readKinds('A%2CB,Note'), ['A,B', 'Note'])
  assert.deepEqual(readPlace(placeSearch({ star: '', near: false, hop: 0, to: '', kinds: ['A,B', 'Note'] })).kinds, ['A,B', 'Note'], 'what is written is read back')
  assert.deepEqual(readPlace('?kind=A%2CB&star=a%20b'), { star: 'a b', near: false, hop: 0, to: '', kinds: ['A,B'] }, 'a kind with a comma, a star as before')
  assert.deepEqual(readKinds('Note%2CDecision,Note'), ['Note,Decision', 'Note'], 'each decoded apart')
  assert.deepEqual(readKinds('Note+Decision'), ['Note Decision'], 'a plus is a space, as a browser reads the address')
  assert.deepEqual(readKinds(rawOf('?kind=Task&other=x', 'kind')), ['Task'], 'the list ends at the next parameter')
  assert.equal(rawOf('?star=a&kind=Note,Decision', 'kind'), 'Note,Decision')
  assert.equal(rawOf('?kind=A%2CB&hop=1', 'kind'), 'A%2CB', 'the value as it stands, encoded')
  assert.equal(rawOf('?star=a', 'kind'), null, 'not there')
  assert.equal(rawOf('?kind', 'kind'), '', 'there and empty')
})

test('the list says what it holds: all kinds, one kind, several', () => {
  assert.equal(captionOf([]), 'Every star of the map, all kinds, as the API answers it, with its counts')
  assert.equal(captionOf(null), captionOf([]))
  assert.equal(captionOf(['Note']), 'The stars of the kind Note as the API answers them, with their counts')
  assert.equal(captionOf(['Note', 'Decision']), 'The stars of the kinds Note and Decision as the API answers them, with their counts')
  assert.equal(captionOf(['Note', 'Decision', 'Skill']), 'The stars of the kinds Note, Decision and Skill as the API answers them, with their counts')
  assert.equal(saidOf([]), '', 'no kind pressed: the canvas says nothing of kinds')
  assert.equal(saidOf(['Note']), 'Kinds: Note.')
  assert.equal(saidOf(['Note', 'Decision']), 'Kinds: Note, Decision.')
  assert.equal(sentences(['Map of notes.', saidOf([]), 'The list below contains the same notes.']), 'Map of notes. The list below contains the same notes.', 'no kind pressed: the kinds leave no gap in the name')
  assert.equal(sentences(['Graph of notes.', saidOf(['Note']), 'Tab to choose a note.']), 'Graph of notes. Kinds: Note. Tab to choose a note.')
  assert.equal(listed(['Note']), 'Note')
  assert.equal(listed(['Note', 'Decision']), 'Note and Decision')
  assert.equal(listed(['Note', 'Decision', 'Skill', 'Concept']), 'Note, Decision, Skill and Concept')
})

test('the hubs are the eight most linked, ties in path order; fewer when the base has fewer, none without a link', () => {
  assert.deepEqual(
    hubsOf(nodes).map((h) => [nodes[h.i].path, h.links]),
    [
      ['h/eight', 9],
      ['b/two', 7],
      ['d/four', 5],
      ['e/five', 5],
      ['i/nine', 5],
      ['a/one', 3],
      ['g/seven', 2],
      ['f/six', 1],
    ],
    'nine stars, eight linked: the eight, and the unlinked one is no hub',
  )
  assert.equal(HUBS, 8)
  // Twenty linked stars of one count: the eight first in path order.
  const alike = Array.from({ length: 20 }, (_, k) => star(`p/${String(k).padStart(2, '0')}`, 'Note', 4))
  assert.deepEqual(
    hubsOf(alike).map((h) => alike[h.i].path),
    ['p/00', 'p/01', 'p/02', 'p/03', 'p/04', 'p/05', 'p/06', 'p/07'],
    'ties in path order, eight at the most',
  )
  assert.deepEqual(hubsOf(nodes.slice(0, 3)).map((h) => h.links), [7, 3], 'two linked stars: two hubs')
  assert.deepEqual(hubsOf([star('a', 'Note'), star('b', 'Note')]), [], 'no link: no hub')
  assert.deepEqual(hubsOf([]), [])
})

test('the constellations are listed by size, ten at the most, a tie in the order given', () => {
  assert.equal(CONSTELLATIONS, 10)
  const group = (id, size) => ({ id, hub: id, stars: Array.from({ length: size }, (_, k) => k), size })
  const found = [group(0, 4), group(1, 12), group(2, 4), group(3, 30), group(4, 7)]
  assert.deepEqual(listOf(found).map((g) => g.id), [3, 1, 4, 0, 2], 'the biggest first, the two of four as they came')
  assert.deepEqual(listOf(found).map((g) => g.size), [30, 12, 7, 4, 4])
  const many = Array.from({ length: 14 }, (_, k) => group(k, k + 1))
  assert.deepEqual(listOf(many).map((g) => g.id), [13, 12, 11, 10, 9, 8, 7, 6, 5, 4], 'fourteen constellations: the ten biggest')
  assert.deepEqual(listOf([]), [])
  assert.equal(found.length, 5, 'the list given is not changed')
  assert.equal(found[0].id, 0)
})

test('the caption of a path counts the hops when it is found and never says «no path» when it is not', () => {
  assert.equal(pathSaid(true, { hops: 3, bound: 8 }), '3 hops, within 8')
  assert.equal(pathSaid(true, { hops: 1, bound: 8 }), '1 hop, within 8')
  assert.equal(pathSaid(true, { hops: 0, bound: 8 }), 'the same star')
  assert.equal(pathSaid(false, { bound: 8 }), 'No path within 8 hops', 'the bound ended the walk')
  assert.equal(
    pathSaid(false, { bound: 8, truncated: true, drawn: 5000, total: 5183 }),
    'No path within 8 hops — the map draws 5000 of 5183 stars, and a path may run through one left out',
    'the map cut: said beside the bound',
  )
  assert.notEqual(pathSaid(false, { bound: 8, truncated: true, drawn: 2000, total: 3000 }), 'No path', 'never «no path» alone')
  assert.equal(
    pathSaid(false, { bound: 8, undrawn: true, truncated: true, drawn: 2000, total: 5183 }),
    'No path within 8 hops — the second star is not among the stars the map draws',
    'a second star the map does not draw is named, before the cut',
  )
})
