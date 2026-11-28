import { beforeEach, describe, expect, it } from 'vitest'
import type { Snapshot } from '@/api'
import { setLocale } from '@/i18n'
import { channelCounts } from '@/test/fixtures'
import { channelRun, liveSnapshot, paused, provider, running, runStats } from '@/test/liveFixtures'
import { channelStats } from '@/test/fixtures'
import { pauseEntries, retryEntries, skipEntries, statusEntries } from './log'
import { pressOf } from './press'
import { signalOf, type SignalInput } from './signal'
import { tallyItems } from './tallies'

// The live helpers in Turkish (I18N-5): the same cases as their English tests, worded in Turkish.
beforeEach(() => setLocale('tr'))

const GATES = { sms: 100, email: 100 }
const counts = channelCounts({ queued: 50, delivered: 10 }, { queued: 20, delivered: 5 })
const sig = (over: Partial<SignalInput> = {}, c = counts) => signalOf({ status: 'sending', counts: c, pacing: { sms: running, email: running }, channels: ['sms', 'email'], gates: GATES, finishedAt: null, ...over })

describe('signalOf in Turkish', () => {
  it.each([
    ['approving', { status: 'approving' as const }, 'Onaylandı.', 'Mesajlar kuyruğa alınıyor; kuyruğa alınır alınmaz baskı makinesi başlar.'],
    ['failed', { status: 'failed' as const }, 'Baskı makinesi durdu.', 'Daha fazla mesaj gönderilmedi.'],
    ['sending', {}, 'Gönderiliyor.', 'SMS en fazla 100/s · e-posta en fazla 100/s. İzin, her gönderimden hemen önce yeniden kontrol edilir.'],
    ['one gate', { channels: ['email' as const], gates: { sms: 100, email: 80 } }, 'Gönderiliyor.', 'E-posta en fazla 80/s. İzin, her gönderimden hemen önce yeniden kontrol edilir.'],
    ['both paused', { pacing: { sms: paused('2026-11-27T14:02:21Z'), email: paused('2026-11-27T14:02:21Z') } }, 'SMS ve e-posta duraklatıldı · sağlayıcı yavaşlamamızı istedi (429).', 'İki kanal da bekliyor.'],
    ['with providers', {}, 'Her şey sağlayıcılarda.', 'Son teslim raporları bekleniyor.'],
  ])('%s', (name, over, lead, rest) => {
    const input = name === 'with providers' ? sig(over, channelCounts({ accepted: 5, delivered: 10 }, { accepted: 3 })) : name === 'approving' ? sig(over, channelCounts()) : sig(over)
    expect(input).toMatchObject({ lead, rest })
  })

  it('a finished run says when, and a run with no end time still reads whole', () => {
    expect(sig({ status: 'completed', finishedAt: '2026-11-27T14:02:20Z' }).lead).toMatch(/^Bitiş: \d\d:\d\d:\d\d\.$/)
    expect(sig({ status: 'completed' }).lead).toBe('Bitti.')
  })

  it('a single pause names the channel that waits and the one that goes on', () => {
    const s = sig({ pacing: { sms: paused('2026-11-27T14:02:21.120Z'), email: running } })
    expect(s.lead).toBe('SMS duraklatıldı · sağlayıcı yavaşlamamızı istedi (429).')
    expect(s.rest).toMatch(/^SMS kanalının tamamı bekliyor · bitiş \d\d:\d\d:\d\d\.120\. E-posta devam ediyor\.$/)
  })
})

describe('pressOf in Turkish', () => {
  const input = (over = {}) => ({ counts: channelCounts({ queued: 5 }).sms, pacing: running, status: 'sending' as const, reach: 0, ...over })
  it.each([
    ['stopped', { status: 'failed' as const }, 'durdu'],
    ['done', { counts: channelCounts({ delivered: 5 }).sms }, 'bitti'],
    ['paused', { pacing: paused('2026-11-27T14:02:21Z') }, 'duraklatıldı'],
    ['queued', {}, 'kuyrukta'],
    ['sending', { counts: channelCounts({ queued: 5, accepted: 5 }).sms }, 'gönderiliyor'],
    ['drained', { counts: channelCounts({ accepted: 5, delivered: 1 }).sms }, 'boşaldı'],
  ])('%s', (_n, over, word) => {
    expect(pressOf('sms', input(over)).word.text).toBe(word)
  })
  it('a pause reads in Turkish with its time, or with the status when the time is not known', () => {
    expect(pressOf('sms', input({ pacing: paused('2026-11-27T14:02:21.120Z') })).pauseText).toMatch(/^DURAKLATILDI · bitiş \d\d:\d\d:\d\d\.120$/)
    expect(pressOf('sms', input({ pacing: { paused: true, paused_until: null } })).pauseText).toBe('DURAKLATILDI · 429')
  })
})

describe('the event log in Turkish', () => {
  const snap = (over: Partial<Snapshot> = {}) => liveSnapshot(channelCounts({ delivered: 10 }, { delivered: 5 }), over)
  it('words a status change', () => {
    expect(statusEntries('approving', snap({ status: 'sending', materialized_at: '2026-11-27T14:02:06Z' }))[0]!.text).toBe('gönderim başladı · 15 mesaj kuyruğa alındı')
    expect(statusEntries('scheduled', snap({ status: 'approving' }))[0]!.text).toContain('zamanı geldi')
    expect(statusEntries('sending', snap({ status: 'failed', failure_reason: undefined }))[0]!.text).toBe('kampanya başarısız · sunucu nedenini belirtmedi')
    expect(statusEntries('sending', liveSnapshot(channelCounts(), { status: 'completed' }))[0]!.text).toBe('kampanya tamamlandı · gönderilecek kimse yoktu')
  })
  it('words a pause, a skip and a retry', () => {
    const until = '2026-11-27T14:02:21.120Z'
    expect(pauseEntries({ sms: false, email: false }, snap({ pacing: { sms: paused(until), email: running } }))[0]!.text).toMatch(/^SMS · duraklatıldı · sağlayıcı yavaşlamamızı istedi \(429\) · bitiş /)
    expect(skipEntries({ sms: 0, email: 0 }, snap({ counts: channelCounts({ skipped: 2 }) }))[0]!.text).toBe('SMS · +2 atlandı · onaydan sonra izin geri çekildi')
    const was = runStats(channelRun(), null)
    const now = runStats(channelRun({ retries_by_cause: { rate_limited: 2, unavailable: 1, timeout: 0, network: 0, replays: 1 } }), null)
    const out = retryEntries(was, now).map((e) => e.text)
    expect(out).toEqual(['SMS · +3 yeniden deneme · 2 × 429 · 1 × 5xx veya okunamayan yanıt', 'SMS · +1 tekrar yanıt · servis anahtarı zaten kabul etmişti, hiçbir şey iki kez gönderilmedi'])
  })
})

describe('tallyItems in Turkish', () => {
  it('words each tile and its small line', () => {
    const items = tallyItems({ counts: channelCounts({ delivered: 90, failed: 2, skipped: 1, accepted: 5 }, {}), stats: null, provider: null, finished: false })
    expect(items.map((i) => i.label)).toEqual(['Sağlayıcılara gönderilen', 'Teslim edilen', 'Yeniden deneme', 'Mükerrer'])
    expect(items[0]!.sub).toBe('2 başarısız · 1 atlandı (izin geri çekildi)')
    expect(items[1]!.sub).toBe('teslim oranı %94,7 · 5 rapor bekleniyor')
    expect(items[2]!.sub).toBe('okunuyor…')
    expect(items[3]!.sub).toBe('henüz okunmadı')
  })
  it('words the quiet cases and an unreported provider', () => {
    const quiet = tallyItems({ counts: channelCounts(), stats: runStats(channelRun(), channelRun()), provider: provider({ sms: null, email: channelStats() }), finished: true })
    expect(quiet.map((i) => i.sub)).toEqual(['henüz gönderilen yok', 'henüz teslim raporu yok', 'gerekmedi', 'sağlayıcıda ölçüldü · SMS: bildirilmedi'])
    const open = tallyItems({ counts: channelCounts({ delivered: 3 }), stats: runStats(channelRun(), channelRun()), provider: provider(), finished: false })
    expect(open[0]!.sub).toBe('başarısız veya atlanan yok')
    expect(open[2]!.sub).toBe('şimdiye kadar yok')
  })
})
