// The lines System — State and the Search screen draw of /status: the reranker
// and the tool groups. Pure functions of the status's fields, so that the page
// writes none of their words itself and the node tests hold them.

const state = (on) => (on ? 'on' : 'off')
// A clause is one unbreakable word-group, so that a narrow figure wraps the
// line between the switches and never inside one.
const tight = (text) => text.replaceAll(' ', '\u00a0')

// switches is a configured reranker's two switches as the server has them.
export function switches(rerank) {
  return `${tight(`the words: ${state(rerank?.words)}`)} · ${tight(`the vectors: ${state(rerank?.vector)}`)}`
}

// defaultChoice says what the Search screen's Default sends each leg to: the
// server's switches, never words of the page's own.
export function defaultChoice(status) {
  const rerank = status?.rerank
  return rerank ? `Default — ${state(rerank.words)} for the words, ${state(rerank.vector)} for the vectors` : 'Default'
}

// toolGroups is the line of the installation's tool groups, in the order the
// status gives them; the core group alone is said by what it is. A status
// without the list draws nothing.
export function toolGroups(status) {
  const names = status?.tools
  if (!Array.isArray(names) || names.length === 0) return null
  const said = names.map((name) => (names.length === 1 && name === 'core' ? 'core — the five tools every agent needs' : name))
  return `Tool groups: ${said.join(' · ')}`
}
