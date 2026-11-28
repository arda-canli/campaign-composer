import { beforeEach, describe, expect, it } from 'vitest'
import { ApiError, ClientCode, type Condition } from '@/api'
import { setLocale } from '@/i18n'
import { englishLeftovers } from '@/test/i18n'
import { crumbsFor } from './crumbs'
import { problemText } from './errors'
import { durationText } from './estimate'
import { languageName, languageNameOf, splitLine, uncoveredLine } from './language'
import { describeCondition } from './rule'
import { checkSendAt, inputValue, scheduleFailureLabel, scheduledAtText, untilText } from './schedule'

const local = (y: number, mo: number, d: number, h = 0, mi = 0, s = 0) => new Date(y, mo - 1, d, h, mi, s)
beforeEach(() => setLocale('tr'))

describe('crumbsFor in Turkish', () => {
  it('names the screens', () => {
    expect(crumbsFor('campaigns', {})).toEqual([{ label: 'Kampanyalar', current: true }])
    expect(crumbsFor('system', {})).toEqual([{ label: 'Sistem durumu', current: true }])
    expect(crumbsFor('new', {})[1]).toEqual({ label: 'Yeni kampanya', current: true })
    expect(crumbsFor('live', { id: 'abcdef0123' })).toEqual([
      { label: 'Kampanyalar', to: { name: 'campaigns' } },
      { label: 'Kampanya abcdef01' },
      { label: 'Canlı gönderim', current: true },
    ])
    expect(crumbsFor('message', { id: 'abcdef0123', mid: '99999999zz' }).at(-1)).toEqual({ label: 'Mesaj 99999999', current: true })
  })
})

describe('problemText in Turkish', () => {
  it('translates a code the API sends', () => {
    const e = new ApiError({ status: 409, code: 'conflict', detail: 'version is stale' })
    expect(problemText(e)).toMatch(/değişti/)
    expect(englishLeftovers(problemText(e))).toEqual([])
  })
  it('shows the server detail for a code it does not know', () => {
    expect(problemText(new ApiError({ status: 418, code: 'teapot', detail: 'short and stout' }))).toBe('short and stout')
  })
  it('is generic for a non-API error and for an unknown code without detail', () => {
    expect(problemText(new Error('boom'))).toBe('Bir şeyler ters gitti. Birazdan tekrar deneyin.')
    expect(problemText(new ApiError({ status: 500 }))).toBe('Bir şeyler ters gitti. Birazdan tekrar deneyin.')
  })
  it('knows the client codes', () => {
    expect(problemText(new ApiError({ status: 0, code: ClientCode.Network, detail: 'We could not reach' }))).toMatch(/ulaşamadık/)
    expect(problemText(new ApiError({ status: 502, code: ClientCode.UnexpectedResponse, detail: 'Bad Gateway' }))).toMatch(/okuyamadığımız/)
  })
  it.each(['invalid_request', 'invalid_draft', 'not_approvable', 'not_found', 'conflict', 'composing', 'scheduled', 'unavailable', 'internal', 'internal_error', 'unauthenticated', 'unauthorized', 'invalid_credentials', 'too_many_attempts', 'cross_site', 'too_many_streams', 'send_at_out_of_range', 'network', 'stream_ended', 'bad_stream'])(
    'has a Turkish sentence for %s with no English leftovers',
    (code) => {
      const text = problemText(new ApiError({ status: 400, code, detail: 'SERVER DETAIL' }))
      expect(text).not.toContain('SERVER DETAIL')
      expect(englishLeftovers(text)).toEqual([])
    },
  )
})

describe('durations and schedule in Turkish', () => {
  it.each([
    [0, 'bir saniyeden kısa'],
    [13, '13 sn'],
    [125, '2 dk 5 sn'],
    [600, '10 dk'],
    [4320, '1 sa 12 dk'],
    [7200, '2 sa'],
  ])('durationText(%s) is %s', (s, want) => {
    expect(durationText(s)).toBe(want)
  })

  it('words how far off a start is', () => {
    const now = local(2026, 11, 28, 12)
    const at = (ms: number) => new Date(now.getTime() + ms)
    expect(untilText(at(-5), now)).toBe('şimdi başlıyor')
    expect(untilText(at(30_000), now)).toBe('1 dakikadan kısa süre sonra')
    expect(untilText(at(5 * 60_000), now)).toBe('5 dk sonra')
    expect(untilText(at(2 * 3_600_000), now)).toBe('2 sa sonra')
    expect(untilText(at(3 * 86_400_000), now)).toBe('3 gün sonra')
  })

  it('writes the day and the clock', () => {
    const now = local(2026, 11, 28, 12)
    expect(scheduledAtText(local(2026, 12, 1, 9, 5), now)).toBe('1 Ara 09:05')
    expect(scheduledAtText(local(2027, 1, 3, 9, 5), now)).toBe('3 Oca 2027 09:05')
  })

  it('refuses a bad send time in words', () => {
    const now = local(2026, 11, 28, 12)
    const bad = (v: string) => {
      const r = checkSendAt(v, now)
      return r.ok ? '' : r.message
    }
    expect(bad('')).toBe('Tarih ve saat seçin.')
    expect(bad(inputValue(new Date(now.getTime() + 1000), true))).toBe('Şu andan en az 1 dakika sonrası için bir zaman seçin.')
    expect(bad(inputValue(new Date(now.getTime() + 31 * 86_400_000), true))).toBe('Şu andan en fazla 30 gün sonrası için bir zaman seçin.')
  })

  it('labels a schedule that did not start', () => {
    expect(scheduleFailureLabel('schedule_audience_empty')).toBe('Başlamadı: zamanı geldiğinde kimseye ulaşılamadı')
    expect(scheduleFailureLabel('schedule_crm_unavailable')).toBe('Başlamadı: müşteri veritabanı yanıt vermedi')
    expect(scheduleFailureLabel('schedule_rule_rejected')).toBe('Başlamadı: kitle kuralı artık geçerli değil')
  })
})

describe('describeCondition in Turkish', () => {
  const CASES: Array<[Condition, string]> = [
    [{ type: 'attribute', field: 'city', op: 'in', values: ['İstanbul'] }, 'şehir: İstanbul'],
    [{ type: 'attribute', field: 'city', op: 'in', values: ['İstanbul', 'Ankara'] }, 'şehir: İstanbul, Ankara'],
    [{ type: 'attribute', field: 'city', op: 'not_in', values: ['İzmir'] }, 'şehir: İzmir hariç'],
    [{ type: 'attribute', field: 'language', op: 'not_in', values: ['İzmir', 'Ankara'] }, 'dil: İzmir, Ankara hariç'],
    [{ type: 'attribute', field: 'plan', op: 'in', values: ['pro'] }, 'plan: pro'],
    [{ type: 'number', field: 'age', op: 'gte', value: 25 }, 'yaş en az 25'],
    [{ type: 'number', field: 'age', op: 'lte', value: 40 }, 'yaş en fazla 40'],
    [{ type: 'event', event: 'cart_add', op: 'occurred_within_days', days: 30, min_count: 1 }, 'son 30 günde sepete ekledi'],
    [{ type: 'event', event: 'cart_add', op: 'occurred_within_days', days: 14, min_count: 2 }, 'son 14 günde en az 2 kez sepete ekledi'],
    [{ type: 'event', event: 'cart_add', op: 'not_occurred_within_days', days: 30 }, 'son 30 günde sepete ekleme yok'],
    [{ type: 'event', event: 'purchase', op: 'occurred_within_days', days: 1, min_count: 1 }, 'son 1 günde satın aldı'],
    [{ type: 'event', event: 'purchase', op: 'not_occurred_within_days', days: 30 }, 'son 30 günde satın alma yok'],
    [{ type: 'event', event: 'product_view', op: 'occurred_within_days', days: 7, min_count: 1 }, 'son 7 günde ürün görüntüledi'],
    [{ type: 'event', event: 'wishlist_add', op: 'not_occurred_within_days', days: 10 }, 'son 10 günde wishlist add yok'],
    [{ type: 'spend', op: 'gte', amount: 5000, days: 90 }, 'son 90 günde en az 5.000 TRY harcadı'],
    [{ type: 'spend', op: 'gte', amount: 1234567.5, days: 30 }, 'son 30 günde en az 1.234.567,50 TRY harcadı'],
    [{ type: 'customer', op: 'in', ids: ['a'] }, 'belirli bir müşteri'],
    [{ type: 'customer', op: 'in', ids: ['a', 'b'] }, 'belirli müşteriler (2)'],
  ]
  it.each(CASES)('%j', (c, want) => {
    expect(describeCondition(c)).toBe(want)
  })
  it('says so for an unknown kind', () => {
    expect(describeCondition({ type: 'future' as Condition['type'], op: 'in' })).toBe('tanınmayan bir koşul')
  })
})

describe('language words in Turkish', () => {
  it('names languages and the split', () => {
    expect(languageName('tr')).toBe('Türkçe')
    expect(languageName('en')).toBe('İngilizce')
    expect(languageName(null)).toBe('Dil kaydı yok')
    expect(languageNameOf(null)).toBe('kayıtlı dil yok')
    expect(splitLine([{ language: 'tr', total: 1034, sms: 1, email: 1 }, { language: 'en', total: 114, sms: 1, email: 1 }])).toBe('1.034 Türkçe · 114 İngilizce')
    expect(uncoveredLine([{ language: 'en', total: 114, sms: 1, email: 1 }])).toBe('İngilizce: 114 kişi')
  })
})
