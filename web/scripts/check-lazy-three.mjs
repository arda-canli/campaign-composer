// Fails when the production build breaks the landing page's loading promise (FE8, D-019):
//   1. three.js is in no chunk the app loads at start (the entry and everything it imports
//      statically), nor in the landing route's own chunk. It is fetched on demand, in its own chunk.
//   2. That chunk exists (a build that lost the scene would pass 1 trivially).
//   3. The landing route's own chunk stays small: it is the one JS cost of the front page beyond the
//      app shell (the design-system components it shares with the app screens are loaded once for both).
//
//   node scripts/check-lazy-three.mjs [dist-directory]     (default: dist)
//
// Exit 0: ok. 1: the promise is broken. 2: nothing to check (build first).
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { gzipSync } from 'node:zlib'

const root = process.argv[2] ?? join(fileURLToPath(new URL('..', import.meta.url)), 'dist')
// What three leaves in a minified bundle: its error and warning messages are prefixed with the class that raises them.
const THREE = /THREE\.(?:MathUtils|Vector[234]|Matrix[34]|WebGLRenderer|BufferGeometry|Object3D|Color|Quaternion|Euler):/
// The landing route's own chunk, in gzip bytes.
const LANDING_BUDGET = 30 * 1024

const index = join(root, 'index.html')
const assets = join(root, 'assets')
if (!existsSync(index) || !existsSync(assets)) {
  console.error(`check-lazy-three: nothing to check in ${root}; build first`)
  process.exit(2)
}

const chunks = new Map()
for (const name of readdirSync(assets)) if (/\.m?js$/.test(name)) chunks.set(name, readFileSync(join(assets, name), 'utf8'))
if (chunks.size === 0) {
  console.error(`check-lazy-three: no JavaScript in ${assets}; build first`)
  process.exit(2)
}

// A static import names its chunk right after `from` or `import`; a dynamic one is `import(`, so it is not matched.
const staticDeps = (text) => [...text.matchAll(/(?:\bfrom|\bimport)\s*["'`]\.\/([^"'`/]+\.m?js)["'`]/g)].map((m) => m[1]).filter((n) => chunks.has(n))
const closure = (starts, skip = new Set()) => {
  const seen = new Set()
  const stack = [...starts]
  while (stack.length > 0) {
    const name = stack.pop()
    if (seen.has(name) || skip.has(name) || !chunks.has(name)) continue
    seen.add(name)
    stack.push(...staticDeps(chunks.get(name)))
  }
  return seen
}

// What the page loads at start: the scripts index.html names, and everything they import statically.
const html = readFileSync(index, 'utf8')
const entries = [...html.matchAll(/<(?:script[^>]*\bsrc|link[^>]*\bhref)=["']\/?assets\/([^"']+\.m?js)["']/g)].map((m) => m[1])
if (entries.length === 0) {
  console.error('check-lazy-three: index.html names no script; is this a build?')
  process.exit(2)
}
const eager = closure(entries)

const problems = []
const withThree = [...chunks].filter(([, text]) => THREE.test(text)).map(([name]) => name)
for (const name of withThree) {
  if (eager.has(name)) problems.push(`${name}: contains three.js and is loaded at start (the entry chunk or a chunk it imports statically)`)
}
const landingName = [...chunks.keys()].find((n) => /^Landing[-.]/.test(n))
if (landingName && THREE.test(chunks.get(landingName))) {
  if (!eager.has(landingName)) problems.push(`${landingName}: the landing route's own chunk contains three.js, so it would load with the page and not on demand`)
}
if (withThree.length === 0) problems.push('no chunk contains three.js: the scene has nothing to load (the build lost it, or the marker the check looks for changed)')

const kb = (n) => (n / 1024).toFixed(1)
const gz = (name) => gzipSync(chunks.get(name)).length
let landingGz = 0
if (!landingName) problems.push('no Landing chunk found: is the route still lazy-loaded?')
else {
  landingGz = gz(landingName)
  if (landingGz > LANDING_BUDGET) problems.push(`${landingName}: ${kb(landingGz)} KB gzip, over the budget of ${kb(LANDING_BUDGET)} KB by ${kb(landingGz - LANDING_BUDGET)} KB`)
}

if (problems.length > 0) {
  console.error('check-lazy-three: the landing page does not load as promised:\n  ' + problems.join('\n  '))
  process.exit(1)
}

// The route's initial JS: the entry, plus the landing chunk and what it imports statically beyond the entry (design-system code the app screens share).
const entryGz = [...eager].reduce((n, name) => n + gz(name), 0)
const landingSet = closure([landingName], eager)
const landingTotal = [...landingSet].reduce((n, name) => n + gz(name), 0)
const threeGz = withThree.reduce((n, name) => n + gz(name), 0)
console.log(
  `check-lazy-three: ok. three.js is only in ${withThree.join(', ')} (${kb(threeGz)} KB gzip), not in the ${eager.size} chunk(s) loaded at start.\n` +
    `  landing route chunk ${landingName}: ${kb(landingGz)} KB gzip (budget ${kb(LANDING_BUDGET)} KB)\n` +
    `  landing initial JS without three: ${kb(entryGz + landingTotal)} KB gzip = app shell ${kb(entryGz)} KB + landing ${kb(landingTotal)} KB (landing chunk and the design-system chunks it imports)`,
)
