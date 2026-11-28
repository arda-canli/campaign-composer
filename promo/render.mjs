#!/usr/bin/env node
/**
 * Renders promo/stage.html deterministically at 1920x1080 @ 30fps using
 * parallel headless Chrome CDP pipe workers (zero TCP sockets, works offline).
 */
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

const CHROME = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const STAGE_URL = pathToFileURL(path.resolve('promo/stage.html')).href + '?capture=1'
const FRAMES_DIR = '/tmp/composer-promo-frames'
const FPS = 30
const DURATION = 86.0
const TOTAL_FRAMES = Math.round(DURATION * FPS) // 2580 frames
const WORKERS = 4

fs.rmSync(FRAMES_DIR, { recursive: true, force: true })
fs.mkdirSync(FRAMES_DIR, { recursive: true })

class CdpPipe {
  constructor(proc) {
    this.proc = proc
    this.nextId = 1
    this.pending = new Map()
    this.buf = ''
    proc.stdio[4].on('data', (chunk) => {
      this.buf += chunk.toString('utf8')
      let idx
      while ((idx = this.buf.indexOf('\0')) !== -1) {
        const raw = this.buf.slice(0, idx)
        this.buf = this.buf.slice(idx + 1)
        if (!raw) continue
        const msg = JSON.parse(raw)
        if (msg.id && this.pending.has(msg.id)) {
          const { resolve, reject } = this.pending.get(msg.id)
          this.pending.delete(msg.id)
          if (msg.error) reject(new Error(msg.error.message))
          else resolve(msg.result)
        }
      }
    })
  }
  send(method, params = {}, sessionId = undefined) {
    const id = this.nextId++
    const payload = { id, method, params }
    if (sessionId) payload.sessionId = sessionId
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject })
      this.proc.stdio[3].write(JSON.stringify(payload) + '\0')
    })
  }
}

async function runWorker(workerIdx, startFrame, endFrame) {
  const userDir = `/tmp/chrome-promo-w${workerIdx}`
  fs.rmSync(userDir, { recursive: true, force: true })
  const proc = spawn(
    CHROME,
    [
      '--headless=new',
      '--no-sandbox',
      '--disable-crash-reporter',
      '--disable-background-timer-throttling',
      '--disable-renderer-backgrounding',
      '--allow-file-access-from-files',
      `--user-data-dir=${userDir}`,
      '--remote-debugging-pipe',
      '--window-size=1920,1200',
      '--force-device-scale-factor=1',
      '--hide-scrollbars',
      'about:blank',
    ],
    { stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'] },
  )

  const cdp = new CdpPipe(proc)
  try {
    const { targetInfos } = await cdp.send('Target.getTargets')
    const page = targetInfos.find((t) => t.type === 'page')
    if (!page) throw new Error('No page target')
    const { sessionId } = await cdp.send('Target.attachToTarget', { targetId: page.targetId, flatten: true })

    await cdp.send('Emulation.setDeviceMetricsOverride', {
      width: 1920,
      height: 1080,
      deviceScaleFactor: 1,
      mobile: false,
    }, sessionId)
    await cdp.send('Page.enable', {}, sessionId)
    await cdp.send('Page.navigate', { url: STAGE_URL }, sessionId)

    // Wait for page + self-hosted fonts to be ready
    for (let attempt = 0; attempt < 100; attempt++) {
      const res = await cdp.send('Runtime.evaluate', {
        expression: 'document.readyState === "complete" && typeof window.renderAt === "function"',
        returnByValue: true,
      }, sessionId)
      if (res.result?.value === true) break
      await new Promise((r) => setTimeout(r, 50))
    }
    await cdp.send('Runtime.evaluate', {
      expression: 'document.fonts.ready.then(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))))',
      awaitPromise: true,
      returnByValue: true,
    }, sessionId)
    // Warm up the compositor to the exact 1920x1080 emulated viewport before capturing frame 0
    await cdp.send('Runtime.evaluate', { expression: `window.renderAt(${(startFrame / FPS).toFixed(6)})` }, sessionId)
    await cdp.send('Page.captureScreenshot', { format: 'jpeg', quality: 50 }, sessionId)

    for (let f = startFrame; f < endFrame; f++) {
      const t = f / FPS
      await cdp.send('Runtime.evaluate', {
        expression: `window.renderAt(${t.toFixed(6)})`,
      }, sessionId)
      const { data } = await cdp.send('Page.captureScreenshot', {
        format: 'jpeg',
        quality: 94,
      }, sessionId)
      const outPath = path.join(FRAMES_DIR, `frame_${String(f).padStart(5, '0')}.jpg`)
      fs.writeFileSync(outPath, Buffer.from(data, 'base64'))
      if ((f - startFrame + 1) % 150 === 0 || f === endFrame - 1) {
        console.log(`[worker ${workerIdx}] ${f - startFrame + 1}/${endFrame - startFrame} frames`)
      }
    }
  } finally {
    proc.kill('SIGKILL')
    fs.rmSync(userDir, { recursive: true, force: true })
  }
}

const t0 = Date.now()
const chunk = Math.ceil(TOTAL_FRAMES / WORKERS)
const jobs = []
for (let w = 0; w < WORKERS; w++) {
  const s = w * chunk
  const e = Math.min(TOTAL_FRAMES, s + chunk)
  if (s < e) jobs.push(runWorker(w, s, e))
}
await Promise.all(jobs)
console.log(`Rendered ${TOTAL_FRAMES} frames in ${((Date.now() - t0) / 1000).toFixed(1)}s`)
