import { flushPromises } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createMemoryHistory } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createAppRouter } from '@/router'
import { useSessionStore } from '@/stores/session'
import { jsonResponse, stubFetch } from '@/test/helpers'
import { CanvasRecorder } from '@/test/motionDom'
import { setReduced, useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import { useDialogStub } from '@/test/dialog'
import App from '@/App.vue'
import { COMPOSE_SCRIPT, LIVE_SCRIPT, LIVE_TOTALS } from './streamScript'

const env = useFrameClock()
useDialogStub()
const mountDs = useMounts()

// The gallery is a route of the app, so it is tested the way a reviewer meets it: through the
// router, inside the shell, signed in.
async function openGallery() {
  stubFetch((url) => (String(url) === '/v1/app' ? jsonResponse({ environment: 'demo', llm: { mode: 'demo', model: 'claude-opus-5-5' }, version: 'dev' }) : new Response(null, { status: 204 })))
  const pinia = createPinia()
  const session = useSessionStore(pinia)
  session.user = { username: 'elif', display_name: 'Elif K.', expires_at: '2026-11-28T09:00:00Z' }
  session.status = 'in'
  const router = createAppRouter({ history: createMemoryHistory(), pinia })
  await router.push('/app/dev/gallery')
  const w = mountDs(App, { global: { plugins: [pinia, router] } })
  await flushPromises()
  return w
}

beforeEach(() => {
  vi.useFakeTimers()
  // The constellation asks its canvas for a 2D context, which jsdom does not have.
  CanvasRecorder.install()
})

describe('the component gallery (FE2b row 6)', () => {
  it('opens in the app shell and says it is the dev gallery', async () => {
    const w = await openGallery()
    expect(w.find('.dp-shell main [data-testid="dev-gallery"]').exists()).toBe(true)
    expect(w.get('h1').text()).toContain('Components')
  })

  // Each component in each state the gallery mock shows.
  it.each([
    ['buttons: four variants', '.dp-btn--primary, .dp-btn--secondary, .dp-btn--ghost, .dp-btn--danger', 4],
    ['buttons: sizes and icon-only', '.dp-btn--lg, .dp-btn--sm, .dp-btn--icon', 3],
    ['a loading button', '.dp-btn .dp-spinner', 1],
    ['a disabled button that explains itself', '.dp-btn[aria-disabled="true"][data-dp-tip]', 1],
    ['a segmented control', '.dp-segmented', 1],
    ['an invalid field', '.dp-input[aria-invalid="true"]', 1],
    ['an input, a textarea, the voice and a select', '.dp-input, .dp-textarea, .dp-voice, .dp-select', 4],
    ['every campaign status', '.dp-status--draft, .dp-status--approving, .dp-status--sending, .dp-status--completed, .dp-status--failed, .dp-status--scheduled', 6],
    ['every message state', '.dp-state--queued, .dp-state--sending, .dp-state--accepted, .dp-state--delivered, .dp-state--undelivered, .dp-state--failed, .dp-state--skipped', 7],
    ['rule chips with the locked consent chip', '.dp-dies .dp-chip, .dp-dies .dp-chip--sys', 4],
    ['a known and an unknown variable', '.dp-var, .dp-var--invalid', 2],
    ['a table', '.dp-table-wrap .dp-table', 1],
    ['tabs', '.dp-tabs[role="tablist"]', 1],
    ['both channel meters', '.dp-meter--sms, .dp-meter--email', 2],
    ['a tally with the circled zero', '.dp-tally .dp-circle', 1],
    ['all five banner tones', '.dp-banner, .dp-banner--warning, .dp-banner--error, .dp-banner--mock, .dp-banner--ok', 5],
    ['the drawer', 'dialog.dp-drawer', 1],
    ['the empty state', '.dp-empty', 1],
    ['split-flaps', '.dp-flap--xl, .dp-flap--md.dp-flap--ink', 2],
    ['the signature and the stamp', '.dp-sig, .dp-stamp', 2],
    ['the circled zero', '.dp-circle', 2],
    ['the SMS counter', '.app-sms-counter', 1],
    ['the phone and the mail', '.dp-phone, .dp-mail', 2],
  ])('shows %s', async (_what, selector, atLeast) => {
    const w = await openGallery()
    expect(w.findAll(selector).length).toBeGreaterThanOrEqual(atLeast)
  })

  it('has a Replay button for every motion, the four stream-driven ones included', async () => {
    const w = await openGallery()
    const replays = w.findAll('[data-replay]').map((b) => b.attributes('data-replay'))
    expect(new Set(replays)).toEqual(new Set(['flap', 'punch', 'stamp', 'circle', 'slip', 'tape', 'conveyor', 'constellation']))
    expect(w.text()).not.toContain('FE2c') // nothing waits any more
  })

  it('Replay on the split-flaps counts them up again and they land exactly', async () => {
    const w = await openGallery()
    const flap = w.get('#gal-flap-aud')
    await w.get('[data-replay="flap"]').trigger('click')
    await env.clock.advance(300, 10)
    const mid = Number(flap.get('.dp-flap__cells').text().replace(/,/g, ''))
    expect(mid).toBeLessThan(1284)
    await env.clock.drain(10)
    expect(flap.get('.dp-sr').text()).toBe('1,284')
    expect(w.get('#gal-flap-clock .dp-sr').text()).toBe('14:02:18')
  })

  it('removing a rule chip re-counts the audience, and putting it back restores the count', async () => {
    const w = await openGallery()
    await env.clock.advance(2000, 10) // the entry punch-in
    const count = () => w.get('#gal-chip-count .dp-sr').text()
    expect(count()).toBe('1,284')
    await w.findAll('.dp-chip__x')[0]!.trigger('click')
    await env.clock.advance(1500, 10)
    expect(count()).not.toBe('1,284')
    const removed = Number(count().replace(/,/g, ''))
    expect(removed).toBeGreaterThan(1284)
    await w.findAll('.dp-chip__x')[0]!.trigger('click')
    await env.clock.advance(1500, 10)
    expect(count()).toBe('1,284')
  })

  it('"Try removing consent" shakes the system chip and says why in a toast', async () => {
    const w = await openGallery()
    await env.clock.advance(2000, 10)
    await w.get('#gal-try-sys').trigger('click')
    expect(document.querySelector('.dp-toasts .dp-toast')?.textContent).toContain('cannot be removed')
    expect(w.find('.dp-dies .dp-chip--sys').classes()).not.toContain('is-out')
  })

  it('the toast buttons show their tone in the shell\'s host', async () => {
    const w = await openGallery()
    await w.get('[data-toast="warning"]').trigger('click')
    expect(w.get('.dp-toasts .dp-toast--warning').text()).toContain('paused')
  })

  it('opens the inspector drawer', async () => {
    const w = await openGallery()
    await w.get('#gal-open-insp').trigger('click')
    expect((w.get('dialog.dp-drawer').element as HTMLDialogElement).open).toBe(true)
  })

  it('"Preview as" changes what the phone, the mail and the counter show', async () => {
    const w = await openGallery()
    const buttons = w.findAll('#gal-prev-as button')
    await buttons[2]!.trigger('click') // Gülşahnur
    expect(w.get('.dp-bubble').text()).toContain('Selam Gülşahnur,')
    expect(w.get('.dp-mail__subject').text()).toContain('Gülşahnur,')
  })

  it('the SMS counter flags an unknown variable typed into the template', async () => {
    const w = await openGallery()
    const field = w.get('#gal-gsm-in')
    await field.setValue('Selam {{last_name}}, indirim!')
    expect(w.get('#gal-gsm-in').attributes('aria-invalid')).toBe('true')
    // This field's own error (the page also shows a static invalid field above it).
    expect(field.element.closest('.dp-field')?.querySelector('.dp-error')?.textContent).toContain('last_name')
    await field.setValue('Selam {{first_name}}, indirim!')
    expect(w.get('#gal-gsm-in').attributes('aria-invalid')).toBeUndefined()
  })

  it('previews reduced motion for the whole page, and puts it back when the page goes away', async () => {
    const w = await openGallery()
    const toggle = w.get('#gal-reduce')
    expect(toggle.attributes('aria-pressed')).toBe('false')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-pressed')).toBe('true')
    expect(document.documentElement.hasAttribute('data-dp-reduced')).toBe(true)
    w.unmount()
    expect(document.documentElement.hasAttribute('data-dp-reduced')).toBe(false)
  })

  it('the page itself is light only: no theme toggle and no dark scheme (U10)', async () => {
    const w = await openGallery()
    expect(w.find('[aria-label*="theme" i], [data-theme]').exists()).toBe(false)
    expect(w.html()).not.toMatch(/dark/i)
  })
})

describe('the stream-driven components in the gallery (FE2c row 6)', () => {
  const FRAME = 33
  /** The scripted `done` and `error` step events due by `ms`. */
  const scriptedDone = (ms: number) => COMPOSE_SCRIPT.filter((e) => e.at <= ms && e.event.type === 'step' && e.event.phase !== 'start').length
  const section = (w: Awaited<ReturnType<typeof openGallery>>) => w.get('#gal-stream')
  const num = (text: string) => Number(text.replace(/[^0-9]/g, ''))

  it('has a section with each of the four in follow mode, and each in replay', async () => {
    const w = await openGallery()
    const s = section(w)
    for (const sel of ['.dp-slip', '.dp-receipt-unit', '.dp-conveyor', '.dp-constellation']) expect(s.findAll(sel).length, sel).toBeGreaterThanOrEqual(2)
    expect(w.get('.gal-toc').text()).toContain('Streams')
  })

  it('plays a compose run: the slip never shows a step done before its done event, the tape prints and tears, the audience lights', async () => {
    const w = await openGallery()
    const s = section(w)
    const t0 = env.clock.t
    await s.get('[data-play="compose"]').trigger('click')
    const slip = () => s.findAll('[data-stream="slip"] .dp-slip__row')
    const doneRows = () => slip().filter((r) => ['done', 'error'].includes(r.attributes('data-state') ?? '')).length
    const smsTape = () => s.get('[data-stream="tape-sms"] .dp-receipt__paper').text()
    let sawTear = false
    let maxRows = 0
    for (let t = 0; t < 12_000; t += FRAME) {
      await env.clock.frame(FRAME)
      const elapsed = env.clock.t - t0
      expect(doneRows(), `at ${elapsed} ms`).toBeLessThanOrEqual(scriptedDone(elapsed))
      maxRows = Math.max(maxRows, slip().length)
      if (s.find('[data-stream="tape-sms"] .app-tape__scrap').exists()) sawTear = true
    }
    expect(maxRows).toBe(4)
    expect(slip().map((r) => r.attributes('data-state'))).toEqual(['done', 'done', 'done', 'done'])
    expect(sawTear).toBe(true) // the first SMS was too long: the validator sent it back, and the tape tore off
    expect(smsTape()).toContain('SEPET30. Kaçırma, gece yarısı bitiyor.')
    expect(s.find('[data-stream="tape-sms"] .dp-receipt__cut').exists()).toBe(true)
    expect(s.get('[data-stream="tape-email-body"]').text()).toContain('Keyifli alışverişler!')
    const legend = (label: string) => num(s.findAll('[data-stream="constellation"] .dp-legend__item').find((i) => i.text().startsWith(label))!.get('b .dp-sr').text())
    expect(legend('Both')).toBe(786)
    expect(legend('Not in audience')).toBe(3716)
    expect(s.text()).toContain('Repaired')
  })

  it('plays a live send: each belt is never ahead of what the server said, and both end at their totals', async () => {
    const w = await openGallery()
    const s = section(w)
    await s.get('[data-play="live"]').trigger('click')
    const real = (c: 'sms' | 'email') => num(s.get(`[data-testid="real-${c}"]`).text())
    const belt = (c: 'sms' | 'email') => num(s.get(`[data-stream="conveyor-${c}"] .dp-conveyor__count > .dp-sr`).text())
    let sawPause = false
    for (let t = 0; t < 14_000; t += FRAME) {
      await env.clock.frame(FRAME)
      for (const c of ['sms', 'email'] as const) expect(belt(c), `${c} at ${t} ms`).toBeLessThanOrEqual(real(c))
      if (s.get('[data-stream="conveyor-sms"]').attributes('data-paused') !== undefined) sawPause = true
    }
    expect(sawPause).toBe(true)
    expect(belt('sms')).toBe(LIVE_TOTALS.sms)
    expect(belt('email')).toBe(LIVE_TOTALS.email)
    expect(real('sms')).toBe(LIVE_TOTALS.sms)
    expect(LIVE_SCRIPT.length).toBeGreaterThan(20)
  })

  it('Reset stops the script and puts every component back', async () => {
    const w = await openGallery()
    const s = section(w)
    await s.get('[data-play="compose"]').trigger('click')
    await s.get('[data-play="live"]').trigger('click')
    await env.clock.advance(2500, FRAME)
    expect(s.findAll('[data-stream="slip"] .dp-slip__row').length).toBeGreaterThan(0)
    await s.get('[data-reset="streams"]').trigger('click')
    await env.clock.advance(3000, FRAME)
    expect(s.findAll('[data-stream="slip"] .dp-slip__row')).toHaveLength(0)
    expect(num(s.get('[data-testid="real-sms"]').text())).toBe(0)
    expect(num(s.get('[data-stream="conveyor-sms"] .dp-conveyor__count > .dp-sr').text())).toBe(0)
    expect(env.clock.pending).toBe(0)
  })

  it('a Replay button runs that component\'s timed animation, and Play every demo runs them all', async () => {
    const w = await openGallery()
    await env.clock.advance(3000, 10)
    await w.get('[data-replay="conveyor"]').trigger('click')
    await env.clock.advance(300, 10)
    expect(env.clock.pending).toBeGreaterThan(0)
    await env.clock.drain(10)
    await w.get('[data-replay="slip"]').trigger('click')
    await env.clock.advance(100, 10)
    expect(w.findAll('[data-stream="slip-replay"] .dp-slip__row').some((r) => r.attributes('data-state') === 'running')).toBe(true)
    await env.clock.drain(10)
  })

  it('leaving the gallery in the middle of a script stops it: no frame is left and nothing breaks', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const w = await openGallery()
    const s = section(w)
    await s.get('[data-play="compose"]').trigger('click')
    await s.get('[data-play="live"]').trigger('click')
    await env.clock.advance(3000, FRAME)
    expect(env.clock.pending).toBeGreaterThan(0)
    w.unmount()
    // The page's own demos may have been waiting too; once they are done nothing is left.
    await env.clock.drain(FRAME)
    expect(env.clock.pending).toBe(0)
    expect(error).not.toHaveBeenCalled()
  })

  it('under reduced motion the streams still play and every component shows what it was told, without motion', async () => {
    const w = await openGallery()
    setReduced()
    const s = section(w)
    await s.get('[data-play="compose"]').trigger('click')
    await env.clock.advance(12_000, FRAME)
    expect(s.findAll('[data-stream="slip"] .dp-slip__row').map((r) => r.attributes('data-state'))).toEqual(['done', 'done', 'done', 'done'])
    expect(s.find('.app-tape__scrap').exists()).toBe(false)
  })
})
