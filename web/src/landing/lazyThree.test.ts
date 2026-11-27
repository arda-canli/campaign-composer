// FE8 row 5: three.js is in its own lazy chunk and nowhere else. The build runs
// scripts/check-lazy-three.mjs over dist/; here it is run over small fake builds, one per way the
// promise can break, so the check is known to fail when it should and to pass when it should.
import { spawnSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'

const SCRIPT = join(__dirname, '..', '..', 'scripts', 'check-lazy-three.mjs')
// What three leaves in a minified bundle: its error messages are prefixed with the class that raises them.
const THREE = 'function a(){console.warn(`THREE.MathUtils: Invalid component type.`);console.error(`THREE.WebGLRenderer: Error creating WebGL context.`)}export{a as t};'

const dirs: string[] = []
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true })
})

/** A fake dist/: index.html naming the entry, and the chunks given (name -> source). */
function build(chunks: Record<string, string>, entry = 'index-AAAA.js'): string {
  const dir = mkdtempSync(join(tmpdir(), 'lazy-three-'))
  dirs.push(dir)
  mkdirSync(join(dir, 'assets'))
  writeFileSync(join(dir, 'index.html'), `<!doctype html><html><head><script type="module" crossorigin src="/assets/${entry}"></script></head><body><div id="app"></div></body></html>`)
  for (const [name, source] of Object.entries(chunks)) writeFileSync(join(dir, 'assets', name), source)
  return dir
}

function check(dir: string): { code: number | null; out: string } {
  const r = spawnSync(process.execPath, [SCRIPT, dir], { encoding: 'utf8' })
  return { code: r.status, out: r.stdout + r.stderr }
}

// The shape of a real build: the entry imports a few shared chunks statically; the landing route
// is a dynamic import of the entry; the cloud's chunk is a dynamic import of the landing chunk.
const entry = 'import{r as o}from"./shared-BBBB.js";const routes=[()=>import(`./Landing-CCCC.js`)];o();'
const shared = 'export const r=()=>1;'
const landing = 'import{r as o}from"./shared-BBBB.js";export default{load:()=>import(`./sceneKit-DDDD.js`)};o();'

describe('check-lazy-three', () => {
  it('passes a build where three is only in a chunk that is only reached by a dynamic import', () => {
    const r = check(build({ 'index-AAAA.js': entry, 'shared-BBBB.js': shared, 'Landing-CCCC.js': landing, 'sceneKit-DDDD.js': THREE }))
    expect(r.code).toBe(0)
    expect(r.out).toContain('ok')
    expect(r.out).toContain('sceneKit-DDDD.js')
  })

  it('fails when the entry chunk contains three', () => {
    const r = check(build({ 'index-AAAA.js': entry + THREE, 'shared-BBBB.js': shared, 'Landing-CCCC.js': landing, 'sceneKit-DDDD.js': THREE }))
    expect(r.code).toBe(1)
    expect(r.out).toContain('index-AAAA.js')
    expect(r.out).toMatch(/entry|eager|loaded at start/i)
  })

  it('fails when a chunk the entry imports statically contains three (it is loaded with the app)', () => {
    const r = check(build({ 'index-AAAA.js': entry, 'shared-BBBB.js': shared + THREE, 'Landing-CCCC.js': landing, 'sceneKit-DDDD.js': THREE }))
    expect(r.code).toBe(1)
    expect(r.out).toContain('shared-BBBB.js')
  })

  it('fails when three is in the landing route\'s own chunk (it would load with the page, not on demand)', () => {
    const r = check(build({ 'index-AAAA.js': entry, 'shared-BBBB.js': shared, 'Landing-CCCC.js': landing + THREE }))
    expect(r.code).toBe(1)
    expect(r.out).toContain('Landing-CCCC.js')
  })

  it('fails when there is no three chunk at all (the scene would have nothing to load)', () => {
    const r = check(build({ 'index-AAAA.js': entry, 'shared-BBBB.js': shared, 'Landing-CCCC.js': landing }))
    expect(r.code).toBe(1)
    expect(r.out).toMatch(/no chunk|missing/i)
  })

  it('fails when the landing\'s own code is over its budget (gzip), and says by how much', () => {
    // incompressible filler: random-looking text of about 40 KB gzip
    // (a seeded generator with good high bits: a plain LCG's low bits repeat, and repeats gzip away)
    let seed = 7
    const next = () => {
      seed = (seed + 0x6d2b79f5) | 0
      let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296
    }
    let filler = ''
    for (let i = 0; i < 80_000; i++) filler += String.fromCharCode(48 + Math.floor(next() * 74))
    const r = check(build({ 'index-AAAA.js': entry, 'shared-BBBB.js': shared, 'Landing-CCCC.js': landing + `const filler=${JSON.stringify(filler)};`, 'sceneKit-DDDD.js': THREE }))
    expect(r.code).toBe(1)
    expect(r.out).toMatch(/over|budget/i)
  })

  it('does not mistake a dynamic import for a static one: a chunk only the entry imports dynamically is not loaded at start', () => {
    const r = check(build({ 'index-AAAA.js': 'const x=()=>import(`./sceneKit-DDDD.js`);', 'Landing-CCCC.js': 'export default 1;', 'sceneKit-DDDD.js': THREE }))
    expect(r.code).toBe(0)
  })

  it('refuses to guess when there is nothing to check', () => {
    expect(check(join(tmpdir(), 'no-such-dist-dir')).code).toBe(2)
  })
})
