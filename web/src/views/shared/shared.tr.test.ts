import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { setLocale } from '@/i18n'
import { channelRun, perSecond, runStats } from '@/test/liveFixtures'
import { channelStats } from '@/test/fixtures'
import { provider } from '@/test/liveFixtures'
import { englishLeftovers } from '@/test/i18n'
import { CAUSES } from './causes'
import { deliveredPercent } from './counts'
import { oneDecimal, reasonText } from './messages'
import ThroughputCard from './ThroughputCard.vue'
import { bucketNote, busiestOf, plotLabel, verdictOf } from './throughput'

// The words shared by the live screen and the report, in Turkish (I18N-5).
beforeEach(() => setLocale('tr'))

describe('reasonText', () => {
  it.each([
    ['consent_revoked', 'Consent withdrawn before sending', 'Gönderimden önce izin geri çekildi'],
    ['30005', 'x', 'Bilinmeyen veya etkin olmayan telefon numarası'],
    ['bounced', 'x', 'E-posta geri döndü (adres yok veya posta alamıyor)'],
    ['http_422', 'x', 'Mesajlaşma servisi isteği reddetti (HTTP 422)'],
    ['', 'No reason was recorded', 'Neden kaydedilmedi'],
    ['something_new', 'The server says this', 'The server says this'],
    ['http_99999', 'The server says that', 'The server says that'],
  ])('%j is %j in Turkish', (code, server, want) => {
    expect(reasonText(code, server)).toBe(want)
  })

  it('keeps the server sentence for every code in English', () => {
    setLocale('en')
    expect(reasonText('consent_revoked', 'Consent withdrawn before sending')).toBe('Consent withdrawn before sending')
  })
})

describe('the shared helpers in Turkish', () => {
  it('names the retry causes, following the switch', () => {
    expect(CAUSES.map((c) => c.label)).toEqual(['429', '5xx veya okunamayan yanıt', 'zaman aşımı', 'bağlantı yok'])
    setLocale('en')
    expect(CAUSES.map((c) => c.label)).toEqual(['429', '5xx or unreadable answer', 'timeout', 'no connection'])
  })

  it('writes the delivered share with the percent sign first and a decimal comma', () => {
    expect(deliveredPercent({ queued: 0, sending: 0, accepted: 0, delivered: 978, undelivered: 22, failed: 0, skipped: 0 })).toBe('%97,8')
    expect(oneDecimal(12)).toBe('12,0')
  })

  it('words the verdict, the chart for a screen reader and the bucket note', () => {
    const busy = busiestOf(['sms', 'email'], runStats(channelRun({ rate: { bucket_seconds: 1, peak_per_second: 95, series: [] } }), channelRun({ rate: { bucket_seconds: 1, peak_per_second: 90, series: [] } })), provider({ sms: channelStats({ max_in_any_second: 96 }), email: channelStats({ max_in_any_second: 91 }) }))
    expect(verdictOf(busy, { sms: 100, email: 100 })).toEqual({ ok: true, text: 'Sınır hiç aşılmadı: en yoğun saniye 96/s, sınır 100/s.' })
    expect(verdictOf(busy, { sms: 90, email: 100 })?.text).toBe('Sınır aşıldı: SMS: en yüksek 96/s, sınır 90/s.')
    expect(plotLabel(busy, { sms: 100, email: 100 })).toBe('Saniyede kabul edilen mesajlar. SMS saniyede en çok 95 ve e-posta 90, sınır saniyede 100.')
    expect(plotLabel(busy, { sms: 100, email: 80 })).toContain(', sınırlar saniyede SMS 100 ve e-posta 80')
    expect(plotLabel([], {})).toBe('Saniyede kabul edilen mesajlar. Henüz hiçbiri kabul edilmedi.')
    const wide = (n: number) => ({ channel: 'sms' as const, run: channelRun({ rate: { bucket_seconds: n, peak_per_second: 1, series: [] } }) })
    expect(bucketNote([wide(1)])).toBeNull()
    expect(bucketNote([wide(5)])).toContain('gönderimin 5 sn süresini kapsar')
    expect(bucketNote([wide(5), { ...wide(10), channel: 'email' as const }])).toContain('(SMS: 5 sn, e-posta: 10 sn)')
  })
})

describe('ThroughputCard in Turkish', () => {
  const stats = runStats(channelRun({ rate: { bucket_seconds: 1, peak_per_second: 95, series: perSecond('2026-11-27T14:02:06Z', [90, 95, 80]) } }), null)
  const card = (over = {}) => mount(ThroughputCard, { props: { channels: ['sms'], stats, provider: provider(), gates: { sms: 100, email: 100 }, targets: { sms: 90, email: 90 }, ...over } })

  it('has its title, lines, table and verdict in Turkish and leaves no English', async () => {
    const w = card()
    const t = w.text().replace(/\s+/g, ' ')
    expect(t).toContain('Gönderim hızı · saniyede mesaj')
    expect(t).toContain('sınır 100/s')
    expect(t).toContain('hedef 90/s')
    expect(t).toContain('Sağlayıcıdaki en yoğun saniye')
    expect(t).toContain('Tablo olarak göster')
    await w.get('[data-lv="table-toggle"]').trigger('click')
    expect(w.text()).toContain('Tabloyu gizle')
    expect(w.get('[data-lv="table"]').text()).toContain('Saniye')
    expect(w.get('[data-lv="plot"]').attributes('aria-label')).toMatch(/^Saniyede kabul edilen mesajlar\./)
    expect(englishLeftovers(w.text())).toEqual([])
  })

  it('says what it is waiting for, and takes a title and aside from its screen', () => {
    expect(card({ stats: null }).get('[data-lv="plot-empty"]').text()).toBe('Gönderimin istatistikleri okunuyor…')
    expect(card({ stats: runStats(null, null) }).get('[data-lv="plot-empty"]').text()).toBe('Hız, ilk mesaj kabul edilince görünür.')
    expect(card({ title: 'Başlık', aside: 'not' }).text()).toContain('Başlık')
  })

  it('switches to English without a remount', async () => {
    const w = card()
    setLocale('en')
    await w.vm.$nextTick()
    expect(w.text()).toContain('Throughput · messages per second')
  })
})
