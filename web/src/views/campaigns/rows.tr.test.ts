import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { audience, stateCounts, summary } from '@/test/fixtures'
import { englishLeftovers } from '@/test/i18n'
import { FILTERS, progressNote, statusPhrase, type Row } from './rows'

const row = (over: Parameters<typeof summary>[0] = {}, extra: Partial<Row> = {}): Row => ({ ...summary(over), counts: null, failure_reason: null, live_at: null, ...extra })
const NOW = new Date('2026-11-27T12:00:00Z')

beforeEach(() => setLocale('tr'))

describe('the Campaigns helpers in Turkish', () => {
  it('names the filters', () => {
    expect(FILTERS.map((f) => f.label)).toEqual(['Tümü', 'Gönderiliyor', 'Zamanlandı', 'Sizi bekleyen', 'Tamamlandı', 'Başarısız'])
  })

  it.each([
    ['composing', row({ status: 'draft', composing: true, audience: audience(10) }), 'oluşturuluyor…', false],
    ['no audience', row({ status: 'draft' }), 'henüz hedef kitle yok · brief yazmak için açın', false],
    ['proposal ready', row({ status: 'draft', audience: audience(1284) }), '1.284 kişi · Claude’un önerisi incelenmeye hazır', false],
    ['signed off', row({ status: 'approving', audience: audience(398) }), '398 kişi · onaylandı, mesajlar kuyruğa alınıyor', false],
    ['sending', row({ status: 'sending', audience: audience(1) }), '1 kişi · şimdi gönderiliyor', false],
    ['completed', row({ status: 'completed', audience: audience(4210) }), '4.210 kişi · bitti', false],
    ['failed', row({ status: 'failed' }), 'bitmeden durdu · ne olduğunu görmek için açın', true],
    ['failed with a reason', row({ status: 'failed' }, { failure_reason: 'crm_down' }), 'durdu: crm_down', true],
    ['scheduled without a time', row({ status: 'scheduled' }), 'Zamanlandı', false],
    ['a schedule that did not start', row({ status: 'draft', audience: audience(5) }, { failure_reason: 'schedule_crm_unavailable' }), 'Başlamadı: müşteri veritabanı yanıt vermedi · taslağınız saklandı, yeniden zamanlamak için açın', true],
  ])('the sentence under a name: %s', (_name, r, text, bad) => {
    expect(statusPhrase(r, NOW)).toEqual({ text, bad })
  })

  it('says when a scheduled campaign starts, in Turkish', () => {
    const r = row({ status: 'scheduled', audience: audience(5), send_at: '2026-11-27T14:00:00Z' })
    const text = statusPhrase(r, NOW).text
    expect(text.startsWith('Zamanlandı · 27 Kas ')).toBe(true)
    expect(text).toMatch(/· 2 sa sonra$/)
  })

  it.each([
    ['composing', row({ status: 'draft', composing: true }), 'oluşturuluyor…'],
    ['proposal ready', row({ status: 'draft', audience: audience(5) }), 'öneri hazır'],
    ['no proposal', row({ status: 'draft' }), 'henüz öneri yok'],
    ['scheduled', row({ status: 'scheduled' }), 'zamanını bekliyor'],
    ['queuing', row({ status: 'sending' }), 'kuyruğa alınıyor…'],
    ['completed', row({ status: 'completed', totals: stateCounts({ delivered: 4117, undelivered: 93, skipped: 3 }) }), '4.213 mesaj · 3 atlandı'],
    ['completed, none skipped', row({ status: 'completed', totals: stateCounts({ delivered: 10 }) }), '10 mesaj'],
    ['failed after sending some', row({ status: 'failed', totals: stateCounts({ failed: 12, delivered: 8 }) }), '8 gönderildi · toplam 20'],
    ['failed, nothing sent', row({ status: 'failed' }), '0 gönderildi'],
  ])('the progress cell: %s', (_name, r, text) => {
    expect(progressNote(r)).toBe(text)
  })

  it('leaves no English function word in any of them', () => {
    const all = [row({ status: 'draft' }), row({ status: 'sending', audience: audience(3) }), row({ status: 'failed' })]
    const text = all.flatMap((r) => [statusPhrase(r, NOW).text, progressNote(r)]).join(' ')
    expect(englishLeftovers(text)).toEqual([])
  })
})
