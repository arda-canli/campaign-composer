// Renders the film page frame by frame in headless Chrome over the DevTools protocol.
//   node render.mjs stills <outdir> <t1> <t2> ...   one JPEG per time, for review
//   node render.mjs video  <outdir> [fps]           every frame + the soundtrack, then ffmpeg makes composer-film.mp4
// The page exposes window.__render(t) (every pixel is a function of t) and window.__audio() (an offline WAV).
import { spawn, spawnSync } from 'node:child_process'
import { mkdirSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const [mode, outArg, ...rest] = process.argv.slice(2)
const out = resolve(outArg)
mkdirSync(out, { recursive: true })
const page = pathToFileURL(join(dirname(fileURLToPath(import.meta.url)), 'index.html')).href + '?export=1'
const CHROME = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const port = 9400 + Math.floor(Math.random() * 400)
const chrome = spawn(CHROME, ['--headless=new', `--remote-debugging-port=${port}`, `--user-data-dir=${join(out, '.profile')}`, '--hide-scrollbars', '--force-device-scale-factor=1', '--window-size=1920,1080', 'about:blank'], { stdio: 'ignore' })
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

let ws
for (let i = 0; i < 60; i++) {
  try {
    const list = await (await fetch(`http://127.0.0.1:${port}/json`)).json()
    ws = new WebSocket(list.find((x) => x.type === 'page').webSocketDebuggerUrl)
    await new Promise((ok, bad) => { ws.onopen = ok; ws.onerror = bad })
    break
  } catch { await sleep(250) }
}
let id = 0
const waiting = new Map()
ws.onmessage = (e) => { const m = JSON.parse(e.data); if (m.id && waiting.has(m.id)) { waiting.get(m.id)(m); waiting.delete(m.id) } }
const send = (method, params = {}) => new Promise((r) => { const i = ++id; waiting.set(i, r); ws.send(JSON.stringify({ id: i, method, params })) })
const evaluate = async (expression) => {
  const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
  if (r.result?.exceptionDetails) throw new Error(JSON.stringify(r.result.exceptionDetails).slice(0, 600))
  return r.result?.result?.value
}

await send('Emulation.setDeviceMetricsOverride', { width: 1920, height: 1080, deviceScaleFactor: 1, mobile: false })
await send('Page.enable')
await send('Page.navigate', { url: page })
for (let i = 0; i < 80 && !(await evaluate('!!window.__ready').catch(() => false)); i++) await sleep(250)
await evaluate('window.__ready')
await sleep(500)

const shoot = async (t, file) => {
  await evaluate(`__render(${t}); new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))`)
  const s = await send('Page.captureScreenshot', { format: 'jpeg', quality: 94, clip: { x: 0, y: 0, width: 1920, height: 1080, scale: 1 } })
  writeFileSync(file, Buffer.from(s.result.data, 'base64'))
}

if (mode === 'stills') {
  for (const t of rest) await shoot(+t, join(out, `t${String(t).padStart(5, '0')}.jpg`))
} else if (mode === 'video') {
  const fps = +(rest[0] || 30), dur = 70, frames = Math.round(dur * fps)
  mkdirSync(join(out, 'frames'), { recursive: true })
  const wav = await evaluate('__audio()')
  writeFileSync(join(out, 'soundtrack.wav'), Buffer.from(wav, 'base64'))
  for (let f = 0; f < frames; f++) {
    await shoot(f / fps, join(out, 'frames', `${String(f).padStart(5, '0')}.jpg`))
    if (f % 150 === 0) console.log(`frame ${f}/${frames}`)
  }
  const ff = spawnSync('ffmpeg', ['-y', '-loglevel', 'error', '-framerate', String(fps), '-i', join(out, 'frames', '%05d.jpg'), '-i', join(out, 'soundtrack.wav'),
    '-c:v', 'libx264', '-preset', 'slow', '-crf', '18', '-pix_fmt', 'yuv420p', '-c:a', 'aac', '-b:a', '192k', '-movflags', '+faststart', '-shortest', join(out, 'composer-film.mp4')], { stdio: 'inherit' })
  console.log('ffmpeg exit', ff.status)
}
ws.close()
chrome.kill()
