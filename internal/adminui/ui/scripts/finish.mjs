// Finishes the build. Two things, in this order:
//
// 1. The licences. The minifier drops a package's @license comment, so the
//    notice of every package Vite bundles is written at the top of the
//    bundle itself: it travels with the binary. A new package in the bundle
//    is added to RUNTIME (and to ui_test.go, which checks each name).
// 2. The hash of this directory (ui/, without node_modules), written beside
//    the bundle: ../static/.build-hash. The Go test recomputes it, the same
//    way, so a committed bundle that does not match its sources fails there
//    — CI needs no Node, and a forgotten build cannot pass. The file begins
//    with a dot, so go:embed leaves it out of the binary.

import { createHash } from 'node:crypto'
import { readdir, readFile, writeFile } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const ui = fileURLToPath(new URL('..', import.meta.url))

async function filesUnder(dir, prefix = '') {
  const out = []
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const rel = prefix + entry.name
    if (entry.isDirectory()) {
      if (entry.name !== 'node_modules') out.push(...await filesUnder(path.join(dir, entry.name), rel + '/'))
    } else {
      out.push(rel)
    }
  }
  return out
}

// RUNTIME is every package Vite bundles into ../static/assets: those of
// package.json's dependencies and the ones they pull in, read from the lock
// file. The graph's chunk and the worker's carry the notice as the entry does.
const RUNTIME = ['gifenc', 'react', 'react-dom', 'scheduler', 'three']
const staticDir = path.join(ui, '..', 'static')
let notices = ''
for (const name of RUNTIME) {
  const dir = path.join(ui, 'node_modules', name)
  const pkg = JSON.parse(await readFile(path.join(dir, 'package.json'), 'utf8'))
  const license = (await readLicense(dir, name)).trim()
  if (license.includes('*/')) throw new Error(`${name}: its licence would end the comment`)
  notices += `@license ${name} ${pkg.version} (${pkg.license})
${license}

`
}
// A package's licence file is LICENSE — or LICENSE.md where it has no plain one
// (gifenc's); a package with neither fails the build.
async function readLicense(dir, name) {
  for (const file of ['LICENSE', 'LICENSE.md']) {
    try {
      return await readFile(path.join(dir, file), 'utf8')
    } catch (e) {
      if (e.code !== 'ENOENT') throw e
    }
  }
  throw new Error(`${name}: neither LICENSE nor LICENSE.md stands under its directory`)
}

for (const file of await readdir(path.join(staticDir, 'assets'))) {
  if (!file.endsWith('.js')) continue
  const full = path.join(staticDir, 'assets', file)
  await writeFile(full, `/*! ${notices}*/
` + (await readFile(full, 'utf8')))
}

const hash = createHash('sha256')
for (const file of (await filesUnder(ui)).sort()) {
  const data = await readFile(path.join(ui, file))
  hash.update(file).update('\n').update(String(data.length)).update('\n').update(data)
}
const digest = hash.digest('hex')
await writeFile(path.join(ui, '..', 'static', '.build-hash'), digest + '\n')
console.log(`built: the sources' hash is ${digest.slice(0, 12)}…`)
