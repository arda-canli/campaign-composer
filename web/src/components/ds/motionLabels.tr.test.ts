import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { setLocale } from '@/i18n'
import { englishLeftovers } from '@/test/i18n'
import { useFrameClock } from '@/test/motionEnv'
import { useMounts } from '@/test/mounting'
import DpConveyor from './DpConveyor.vue'
import DpDie from './DpDie.vue'
import DpRoutingSlip from './DpRoutingSlip.vue'
import DpToastHost from './DpToastHost.vue'
import { useToast } from './useToast'

// The English the motion modules write themselves, in Turkish: the wrappers pass the words in.
const env = useFrameClock()
const mountDs = useMounts()
beforeEach(() => setLocale('tr'))

const labels = (w: { element: Element }) => [...w.element.querySelectorAll('[aria-label]')].map((e) => e.getAttribute('aria-label') ?? '')
const spoken = (w: { text: () => string; element: Element }) => [w.text(), ...labels(w)].join(' ')

const rows = [
  { key: 'a', tool: 'count', label: 'Kitleyi say', state: 'done' as const },
  { key: 'b', tool: 'find', label: 'Müşteri ara', state: 'error' as const },
  { key: 'c', tool: 'x', label: 'Bekleyen', state: 'pending' as const },
  { key: 'd', tool: 'y', label: 'Çalışan', state: 'running' as const },
]

describe('the routing slip in Turkish', () => {
  it('follow mode: stamps and the words a screen reader adds', () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: rows } })
    expect(w.findAll('.dp-slip__stamp').map((s) => s.text())).toEqual(['bitti', 'başarısız', 'bitti', 'bitti'])
    expect(w.findAll('.dp-slip__body > .dp-sr').map((s) => s.text())).toEqual([', bitti', ', başarısız', ', bekliyor', ', çalışıyor'])
    expect(englishLeftovers(spoken(w))).toEqual([])
  })

  it('replay mode: the stamps', () => {
    const w = mountDs(DpRoutingSlip, { props: { mode: 'replay', steps: rows.slice(0, 2) } })
    expect(w.findAll('.dp-slip__stamp').map((s) => s.text())).toEqual(['bitti', 'başarısız'])
  })

  it('a row that names its own stamp keeps it', () => {
    const w = mountDs(DpRoutingSlip, { props: { steps: [{ ...rows[0]!, stamp: 'OK' }] } })
    expect(w.get('.dp-slip__stamp').text()).toBe('OK')
  })

  it('a locale change while mounted repaints the rows', async () => {
    setLocale('en')
    const w = mountDs(DpRoutingSlip, { props: { steps: rows } })
    expect(w.findAll('.dp-slip__stamp').map((s) => s.text())).toEqual(['done', 'failed', 'done', 'done'])
    setLocale('tr')
    await nextTick()
    expect(w.findAll('.dp-slip__stamp').map((s) => s.text())).toEqual(['bitti', 'başarısız', 'bitti', 'bitti'])
    expect(w.findAll('.dp-slip__body > .dp-sr')[2]!.text()).toBe(', bekliyor')
  })
})

describe('the conveyor in Turkish', () => {
  it('follow mode: the belt, the tickets, the held ticket, the jam and RESUMED', async () => {
    const w = mountDs(DpConveyor, { props: { channel: 'sms', total: 1102, sent: 100, onTicket: vi.fn() } })
    await env.clock.advance(100, 16)
    expect(w.get('.dp-conveyor__belt').attributes('aria-label')).toBe('SMS gönderimleri, en yenisi solda')
    const first = labels(w).find((l) => l.startsWith('Mesaj'))
    expect(first).toMatch(/^Mesajlar? #\d{4}.*, SMS\. Denetçide aç$/)
    await w.setProps({ sent: 205 })
    await env.clock.advance(2000, 16)
    expect(labels(w).some((l) => l.includes(', gönderiliyor'))).toBe(true)
    await w.setProps({ paused: true })
    await env.clock.advance(300, 16)
    expect(w.get('.dp-conveyor__jam').text()).toBe('DURAKLATILDI · Retry-After')
    expect(labels(w).some((l) => l.includes(', beklemede'))).toBe(true)
    await w.setProps({ paused: false })
    expect(w.get('.dp-conveyor__jam').text()).toBe('DEVAM ETTİ')
    expect(englishLeftovers(spoken(w))).toEqual([])
  })

  it('a sending ticket and the email channel', async () => {
    const w = mountDs(DpConveyor, { props: { channel: 'email', total: 1102, sent: 3, onTicket: vi.fn() } })
    await env.clock.advance(100, 16)
    expect(labels(w).some((l) => l.includes('e-posta') && l.includes(', gönderiliyor'))).toBe(true)
    expect(w.get('.dp-conveyor__belt').attributes('aria-label')).toBe('e-posta gönderimleri, en yenisi solda')
  })

  it('replay mode: a retried ticket and the default jam', async () => {
    const w = mountDs(DpConveyor, { props: { mode: 'replay', channel: 'sms', total: 200, sent: 0, ratePerSec: 100, pauseAt: 0.5, pauseFor: 0.4, retryTickets: [2], onTicket: vi.fn() } })
    await nextTick()
    const play = (w.vm as unknown as { play: () => Promise<boolean> }).play()
    await env.clock.advance(300, 10)
    expect(labels(w).some((l) => l.includes(', yeniden denendi'))).toBe(true)
    expect(w.text()).toContain('503 ↻ yeniden')
    await env.clock.advance(300, 10)
    expect(w.get('.dp-conveyor__jam').text()).toBe('DURAKLATILDI · Retry-After 0.4s')
    await env.clock.drain(10)
    await play
  })

  it('a locale change while mounted relabels the belt and its tickets', async () => {
    setLocale('en')
    const w = mountDs(DpConveyor, { props: { channel: 'sms', total: 1102, sent: 100, onTicket: vi.fn() } })
    await env.clock.advance(100, 16)
    expect(w.get('.dp-conveyor__belt').attributes('aria-label')).toBe('sms sends, newest on the left')
    setLocale('tr')
    await nextTick()
    expect(w.get('.dp-conveyor__belt').attributes('aria-label')).toBe('SMS gönderimleri, en yenisi solda')
    expect(labels(w).filter((l) => l.startsWith('Mesaj')).length).toBeGreaterThan(0)
    expect(labels(w).some((l) => l.startsWith('Message'))).toBe(false)
  })
})

describe('the rule chip and the toast in Turkish', () => {
  it('the remove button keeps its Turkish name after the entry punch, and the restore name after a removal', async () => {
    const w = mountDs(DpDie, { props: { index: 0, label: 'şehir: İstanbul', enter: 'punch' } })
    await env.clock.drain(10)
    expect(w.get('.dp-chip__x').attributes('aria-label')).toBe('Kuralı kaldır: şehir: İstanbul')
    await w.setProps({ removed: true })
    await env.clock.drain(10)
    expect(w.get('.dp-chip__x').attributes('aria-label')).toBe('Kuralı geri ekle: şehir: İstanbul')
    await w.setProps({ removed: false })
    await env.clock.drain(10)
    expect(w.get('.dp-chip__x').attributes('aria-label')).toBe('Kuralı kaldır: şehir: İstanbul')
  })

  it('the toast closes with a Turkish label', () => {
    vi.useFakeTimers()
    const w = mountDs(DpToastHost)
    useToast().show('Kaydedildi.', { tone: 'ok' })
    expect(w.get('.dp-toast__close').attributes('aria-label')).toBe('Kapat')
    vi.useRealTimers()
  })
})
