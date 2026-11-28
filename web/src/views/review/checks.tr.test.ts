import { describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { checkOf } from '@/test/composeFixtures'
import { issue } from '@/test/draftFixtures'
import { englishLeftovers } from '@/test/i18n'
import { checkItems, verdictOf, type VerdictState } from './checks'

// The checks bar and the verdict line, in Turkish: the same cases the English tests of the screen cover.

const copy = { sms_body: 'Selam {{first_name}}', email_subject: 'Konu', email_body: 'Gövde' }
const texts = (check: Parameters<typeof checkItems>[0], c = copy) => checkItems(check, c).map((i) => i.text)

describe('checkItems in Turkish', () => {
  it('says each check with the server\'s numbers', () => {
    setLocale('tr')
    const out = texts(checkOf({ worst_case: { sms_body: 150, email_subject: 60 } }))
    expect(out).toEqual(['SMS ≤ 160 her ad için · en kötü 150', 'Konu ≤ 80 · en kötü 60', 'Değişkenlerin hepsi tanınıyor', 'İzin filtresi açık'])
    expect(englishLeftovers(out.join(' '))).toEqual([])
  })

  it('says a length that is over the limit', () => {
    setLocale('tr')
    const out = texts(checkOf({ ok: false, issues: [issue('sms_body', 'too_long_worst_case', 'x')], worst_case: { sms_body: 163, email_subject: 60 } }))
    expect(out[0]).toBe('SMS: en uzun ad için 163 · 160 sınırını aşıyor')
  })

  it('says what is not known yet and what does not apply', () => {
    setLocale('tr')
    expect(texts(null)).toEqual(['SMS uzunluğu henüz denetlenmedi', 'Konu uzunluğu henüz denetlenmedi', 'Değişkenler henüz denetlenmedi', 'İzin filtresi açık'])
    expect(texts(null, { sms_body: '', email_subject: '', email_body: '' }).slice(0, 2)).toEqual(['Bu kampanyada SMS yok', 'Bu kampanyada e-posta yok'])
    const unsure = texts(checkOf({ worst_case: {} as never }))
    expect(unsure.slice(0, 2)).toEqual(['SMS uzunluğu henüz sayılmadı', 'Konu uzunluğu henüz sayılmadı'])
    const bad = texts(checkOf({ ok: false, issues: [issue('sms_body', 'unknown_variable', 'x'), issue('email_subject', 'x', 'y')], worst_case: {} as never }))
    expect(bad.slice(0, 2)).toEqual(['SMS için sorun var: alana bakın', 'Konu için sorun var: alana bakın'])
    expect(bad[2]).toBe('Bilinmeyen bir değişken ya da bozuk bir süslü parantez: işaretli alanlara bakın')
  })
})

const base: VerdictState = { composing: false, saving: false, checkState: 'idle', fresh: true, check: checkOf(), incomplete: false, dirty: false }

describe('verdictOf in Turkish', () => {
  it.each<[string, Partial<VerdictState>, string, boolean]>([
    ['scheduled', { scheduled: true }, 'Kampanya zamanlandığı için düzenleme duraklatıldı', false],
    ['composing', { composing: true }, 'Taslak yazılırken düzenleme duraklatıldı', false],
    ['saving', { saving: true }, 'Kaydediliyor…', false],
    ['check error', { checkState: 'error' }, 'Denetim çalıştırılamadı', true],
    ['pending', { checkState: 'pending' }, 'Denetleniyor…', false],
    ['problems', { check: checkOf({ ok: false, issues: [issue('a', 'b', 'c'), issue('d', 'e', 'f')] }) }, 'Devam etmek için 2 sorunu düzeltin', true],
    ['incomplete', { incomplete: true }, 'Devam etmek için bir kitle ve bir mesaj ekleyin', false],
    ['dirty', { dirty: true }, 'Devam etmek için değişikliklerinizi kaydedin', false],
    ['all good', {}, 'Tüm denetimler geçti', false],
  ])('%s', (_name, over, text, bad) => {
    setLocale('tr')
    expect(verdictOf({ ...base, ...over })).toEqual({ text, bad })
  })
})
