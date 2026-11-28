import { describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { campaignOf, checkOf, savedCampaign } from '@/test/composeFixtures'
import { issue } from '@/test/draftFixtures'
import { appInfo, PACING } from '@/test/fixtures'
import { englishLeftovers } from '@/test/i18n'
import { pacingLines, pacingMain, pacingSmall, sheetRows } from './sheet'

// The sign-off sheet's rows in Turkish, for the cases the English tests cover.

const REACH = { sms: 1102, email: 968 }
const byKey = (rows: ReturnType<typeof sheetRows>) => Object.fromEntries(rows.map((r) => [r.key, r]))

describe('pacing in Turkish', () => {
  it('says the rate, the estimate and the cap', () => {
    setLocale('tr')
    const lines = pacingLines(['sms', 'email'], REACH, PACING)
    expect(pacingMain(lines)).toBe('SMS 1.102 · 90/s ≈ 13 sn · E-posta 968 · 90/s ≈ 11 sn')
    expect(pacingSmall(lines)).toBe('Üst sınır: kanal başına 100/s. Bu bir tahmindir: 429 yanıtı o kanalı Retry-After süresi dolana kadar duraklatır, sonra devam eder; bu yüzden daha uzun sürebilir.')
    const own = { sms_per_sec: 100, email_per_sec: 50, headroom: 0.1, target_sms_per_sec: 90, target_email_per_sec: 45.5 }
    const two = pacingLines(['sms', 'email'], REACH, own)
    expect(pacingMain(two)).toContain('E-posta 968 · 45,5/s')
    expect(pacingSmall(two).startsWith('Üst sınır: SMS için 100/s, e-posta için 50/s.')).toBe(true)
  })

  it('says when there is nothing to send or no rate', () => {
    setLocale('tr')
    expect(pacingMain(pacingLines([], REACH, PACING))).toBe('Gönderilecek bir şey yok')
    const none = pacingLines(['sms', 'email'], REACH, null)
    expect(pacingMain(none)).toBe('SMS 1.102 · E-posta 968')
    expect(pacingSmall(none)).toBe('Gönderim hızı alınamadı, bu yüzden süre tahmini yok.')
  })
})

describe('the sheet in Turkish', () => {
  it('has Turkish rows with no English left in them', () => {
    setLocale('tr')
    const rows = sheetRows({ campaign: savedCampaign(), check: checkOf(), app: appInfo() })
    const text = rows.flatMap((r) => [r.label, r.main, r.small]).join(' ')
    expect(englishLeftovers(text, ['sms-service', 'email-service'])).toEqual([])
    const by = byKey(rows)
    expect(rows.map((r) => r.label)).toEqual(['Hedef kitle', 'SMS', 'E-posta', 'Değişkenler', 'İzin', 'Hız ayarı', 'Teslimat', 'Zaman', 'Mod'])
    expect(by.audience!.main).toBe('1.284 kişi (toplam 5.000 müşteri)')
    expect(by.audience!.small).toContain('Kural denetlendi ve parametreli SQL\'e derlendi.')
    expect(by.sms!.main).toBe('1.102 alıcı · en kötü durum 121 / 160')
    expect(by.email!.main).toBe('968 alıcı · konu için en kötü durum 53 / 80')
    expect(by.consent!.main).toBe('Her gönderimden hemen önce yeniden denetlenir')
    expect(by.when!.main).toBe('İmzalanır imzalanmaz')
    expect(by.mode!.main).toBe('Demo · sağlayıcılar taklit')
    expect(by.mode!.small).toContain('gerçek kimseye mesaj gitmez')
  })

  it('says UAT, a missing channel, a schedule and an unchosen time', () => {
    setLocale('tr')
    const uat = byKey(sheetRows({ campaign: campaignOf({ channels: ['sms'] }), check: null, app: appInfo({ environment: 'uat' }) }))
    expect(uat.mode!.main).toBe('UAT · izin listesindeki gelen kutusuna gerçek e-posta')
    expect(uat.email!.main).toBe('Bu kampanyada yok')
    expect(uat.audience!.main).toBe('Henüz kitle sayılmadı')
    const open = byKey(sheetRows({ campaign: savedCampaign(), check: checkOf(), app: appInfo(), schedule: { at: null, now: new Date('2026-11-27T12:00:00Z') } }))
    expect(open.when!.main).toBe('Bir zaman seçin')
    expect(open.audience!.main).toContain('· tahmin')
    expect(open.sms!.main).toContain('(tahmin)')
    const set = byKey(sheetRows({ campaign: savedCampaign(), check: checkOf(), app: appInfo(), schedule: { at: '2026-11-28T09:05:00Z', now: new Date('2026-11-27T12:00:00Z') } }))
    expect(set.when!.main.startsWith('Zamanlandı: ')).toBe(true)
  })

  it('says the languages row', () => {
    setLocale('tr')
    const rows = byKey(
      sheetRows({
        campaign: savedCampaign({ language: 'tr', alt_copy: { language: 'en', sms_body: 'a', email_subject: 'b', email_body: 'c' } }),
        check: checkOf({ warnings: [{ code: 'missing_language_copy', message: 'x', languages: [{ language: 'en', total: 3, sms: 1, email: 1 }] }], issues: [issue('x', 'y', 'z')] }),
        app: appInfo(),
      }),
    )
    expect(rows.languages!.label).toBe('Diller')
    expect(rows.languages!.main.startsWith('Metin: Türkçe ve İngilizce')).toBe(true)
    expect(rows.languages!.small).toBe('İngilizce: 3 kişi. Bu kişiler ana metni alır.')
  })
})
