// What a bundle's row says of its manifest: the keys an import keeps from the
// frontmatter of the bundle's index.md under `manifest` in its `settings`. Pure
// functions over the API's answer — nothing is read here — so `npm test` runs
// them.

// READ_ONLY is the one policy a manifest states in words; an absent key and
// `writable` are the same to the store.
export const READ_ONLY = 'read_only'

// mapping is an object that is not a list, or null.
const mapping = (value) => (value !== null && typeof value === 'object' && !Array.isArray(value) ? value : null)

// stored is a bundle's manifest as its settings hold it; null when the bundle
// has none — never imported with one, or a last import that said nothing.
function stored(bundle) {
  return mapping(mapping(mapping(bundle?.settings)?.manifest))
}

// pairsOf is the mapping in the name order of its fields: a frontmatter field
// and the kind of the edge a path in it makes. A field without a kind is not
// a pair.
export function pairsOf(bundle) {
  const links = mapping(stored(bundle)?.links)
  if (!links) return []
  return Object.keys(links)
    .filter((field) => typeof links[field] === 'string' && links[field] !== '')
    .sort()
    .map((field) => [field, links[field]])
}

// isReadOnly says whether the bundle's manifest makes it read-only.
export function isReadOnly(bundle) {
  return stored(bundle)?.write === READ_ONLY
}

// manifestOf is what a row says; `says` is whether it says anything at all.
export function manifestOf(bundle) {
  const pairs = pairsOf(bundle)
  const readOnly = isReadOnly(bundle)
  return { pairs, readOnly, says: readOnly || pairs.length > 0 }
}
