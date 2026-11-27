// Fails when a production build contains anything of the dev-only component gallery (FE2b):
// its chunk, its route path or its markup. The route is registered only when
// import.meta.env.DEV, which Vite replaces with false in a build, so none of it should be there.
//
//   node scripts/check-no-gallery.mjs [dist-directory]     (default: dist)
import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = process.argv[2] ?? join(fileURLToPath(new URL('..', import.meta.url)), 'dist')
// The gallery's route path and the data-testid on its root: strings that survive minification.
const TRACES = ['dev/gallery', 'dev-gallery']
const TEXT = /\.(js|mjs|css|html|json|map|txt)$/

function* files(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name)
    if (entry.isDirectory()) yield* files(path)
    else yield path
  }
}

const problems = []
let checked = 0
let list
try {
  list = [...files(root)]
} catch {
  console.error(`check-no-gallery: cannot read ${root}; build first`)
  process.exit(2)
}
for (const file of list) {
  checked++
  const name = relative(root, file)
  if (/gallery/i.test(name)) problems.push(`${name}: a file named for the gallery`)
  if (!TEXT.test(file)) continue
  const text = readFileSync(file, 'utf8')
  for (const trace of TRACES) if (text.includes(trace)) problems.push(`${name}: contains "${trace}"`)
}

if (checked === 0) {
  console.error(`check-no-gallery: nothing to check in ${root}; build first`)
  process.exit(2)
}
if (problems.length > 0) {
  console.error('check-no-gallery: the build contains the dev gallery:\n  ' + problems.join('\n  '))
  process.exit(1)
}
console.log(`check-no-gallery: ok, none of the dev gallery is in ${root} (${checked} files checked)`)
