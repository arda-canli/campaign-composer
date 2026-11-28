import { describe, expect, it } from 'vitest'
import { setLocale } from '@/i18n'
import { issue, warning } from '@/test/draftFixtures'
import { issueText, ruleWords, warningText } from './serverText'

// What the server's check says, said in Turkish by its stable code. A code or a sentence this build
// does not know is shown as the server wrote it; English is always the server's own sentence.

const TOO_LONG = issue('sms_body', 'too_long', 'sms body is 170 characters, over the limit of 160')
const WORST = issue('sms_body', 'too_long_worst_case', 'sms body could reach 163 characters for the recipients with the longest values, over the limit of 160')

describe('issueText in English', () => {
  it('is the server sentence, whatever the code', () => {
    expect(issueText(TOO_LONG)).toBe(TOO_LONG.message)
    expect(issueText(issue('rule.conditions[0]', 'unknown_field', 'unknown field "x"'))).toBe('unknown field "x"')
  })
})

describe('issueText in Turkish', () => {
  const tr = (i: ReturnType<typeof issue>) => {
    setLocale('tr')
    return issueText(i)
  }

  it.each([
    [TOO_LONG, 'SMS metni 170 karakter; sınır 160.'],
    [WORST, 'SMS metni, en uzun değerlere sahip alıcılar için 163 karaktere ulaşabilir; sınır 160.'],
    [issue('email_subject', 'empty', 'email subject must not be empty'), 'E-posta konusu boş olamaz.'],
    [issue('alt_email_body', 'empty', 'alt email body must not be empty'), 'Alternatif e-posta gövdesi boş olamaz.'],
    [issue('name', 'empty', 'name must not be empty'), 'Kampanya adı boş olamaz.'],
    [issue('name', 'too_long', 'name must be at most 80 characters, got 85'), 'Kampanya adı en fazla 80 karakter olabilir; girilen: 85.'],
    [issue('sms_body', 'invalid', 'sms body must not contain NUL characters'), 'SMS metni NUL karakteri içeremez.'],
    [issue('sms_body', 'unknown_variable', 'unknown variable "city" (allowed: first_name)'), 'SMS metni: bilinmeyen değişken "city" (izin verilenler: first_name).'],
    [issue('sms_body', 'malformed_template', '"{{" is never closed with "}}"'), 'SMS metni: "{{" hiçbir zaman "}}" ile kapatılmamış.'],
    [issue('sms_body', 'malformed_template', '"}}" has no matching "{{"'), 'SMS metni: "}}" için eşleşen "{{" yok.'],
    [issue('sms_body', 'malformed_template', '"{{a b}}" is not a valid variable: use {{name}} with letters, digits and underscores'), 'SMS metni: "{{a b}}" geçerli bir değişken değil; harf, rakam ve alt çizgiyle {{name}} biçimini kullanın.'],
    [issue('alt_sms_body', 'copy_mismatch', 'alt_sms_body is empty but its channel is in use; write the SMS text'), 'Alternatif SMS metni boş ama kanalı kullanılıyor; SMS metnini yazın.'],
    [issue('alt_email_subject', 'copy_mismatch', 'alt_email_subject is empty but its channel is in use; write the email subject'), 'Alternatif e-posta konusu boş ama kanalı kullanılıyor; e-posta konusunu yazın.'],
    [issue('alt_email_body', 'copy_mismatch', 'alt_email_body must be empty because its channel is not in use'), 'Alternatif e-posta gövdesi boş olmalı, çünkü kanalı kullanılmıyor.'],
    [issue('alt_language', 'invalid', 'alt language must differ from the language of the main copy'), 'Alternatif dil, ana metnin dilinden farklı olmalı.'],
    [issue('alt_language', 'invalid', 'alt language must be "tr" or "en"'), 'Alternatif dil "tr" veya "en" olmalı.'],
    [issue('language', 'invalid', 'language must be "tr" or "en"'), 'Dil "tr" veya "en" olmalı.'],
  ])('%j', (i, expected) => {
    expect(tr(i)).toBe(expected)
  })

  it('shows the server sentence for a code it does not know, and for a sentence of a known code that has another shape', () => {
    expect(tr(issue('rule.conditions[0]', 'unknown_field', 'unknown field "x"'))).toBe('unknown field "x"')
    expect(tr(issue('sms_body', 'too_long', 'something we have not seen'))).toBe('something we have not seen')
    expect(tr(issue('sms_body', 'brand_new_code', 'Brand new.'))).toBe('Brand new.')
  })

  it('keeps the server sentence for a field this build does not know, whatever the code', () => {
    expect(tr(issue('whatever', 'empty', 'whatever must not be empty'))).toBe('whatever must not be empty')
    expect(tr(issue('rule.conditions', 'empty', 'a rule needs at least one condition'))).toBe('a rule needs at least one condition')
  })
})

describe('warningText', () => {
  const tr = (w: ReturnType<typeof warning>) => {
    setLocale('tr')
    return warningText(w)
  }

  it('is the server sentence in English', () => {
    expect(warningText(warning('no_rule', 'No audience yet: describe who should receive this campaign.'))).toBe('No audience yet: describe who should receive this campaign.')
  })

  it.each([
    [warning('no_rule', 'x'), 'Henüz hedef kitle yok: bu kampanyayı kimlerin alacağını tarif edin.'],
    [warning('no_copy', 'x'), 'Henüz mesaj yok: bir SMS ya da e-posta yazın.'],
    [warning('no_sms_audience', 'x'), 'Bu kitlede kimse SMS iznini vermedi, bu yüzden SMS kimseye ulaşmaz.'],
    [warning('no_email_audience', 'x'), 'Bu kitlede kimse e-posta iznini vermedi, bu yüzden e-posta kimseye ulaşmaz.'],
    [warning('sms_multipart', 'This SMS needs 3 parts for the recipients with the longest names, and each part is billed.'), 'Bu SMS, en uzun adlı alıcılar için 3 parça tutuyor ve her parça ücretlendirilir.'],
    [
      warning('sms_ucs2', '12 of the people reached by SMS have a first name with characters outside the GSM alphabet (such as ç, ğ, ı, İ, ş): their SMS is sent as UCS-2, at most 70 characters per part.'),
      'SMS ile ulaşılan 12 kişinin adı GSM alfabesi dışında karakterler içeriyor (ç, ğ, ı, İ, ş gibi): bunların SMS\'i UCS-2 olarak gönderilir, parça başına en çok 70 karakter.',
    ],
    [
      warning('sms_ucs2', 'This audience was counted before its first names were checked for characters outside the GSM alphabet (such as ç, ğ, ı, İ, ş), so UCS-2 is assumed for the worst case: at most 70 characters per part.'),
      'Bu kitle, adları GSM alfabesi dışındaki karakterler için denetlenmeden önce sayıldı; bu yüzden en kötü durumda UCS-2 varsayılıyor: parça başına en çok 70 karakter.',
    ],
    [
      warning('sms_ucs2', 'This SMS has characters outside the GSM alphabet (such as ç, ğ, ı, İ, ş), so it is sent as UCS-2: at most 70 characters per part.'),
      'Bu SMS, GSM alfabesi dışında karakterler içeriyor (ç, ğ, ı, İ, ş gibi); bu yüzden UCS-2 olarak gönderilir: parça başına en çok 70 karakter.',
    ],
    [
      { ...warning('missing_language_copy', 'Customers who speak en have no copy in their language and will get the main copy.'), languages: [{ language: 'en', total: 114, sms: 100, email: 90 }] },
      'Dili İngilizce olan müşterilerin kendi dillerinde metni yok; ana metni alacaklar.',
    ],
  ])('%j', (w, expected) => {
    expect(tr(w)).toBe(expected)
  })

  it('shows the server sentence for a code it does not know, and for a known code with a shape it cannot read', () => {
    expect(tr(warning('brief_city_not_in_rule', 'The brief mentions Ankara.'))).toBe('The brief mentions Ankara.')
    expect(tr(warning('sms_multipart', 'Several parts.'))).toBe('Several parts.')
  })
})

describe('ruleWords', () => {
  const conditions = [
    { type: 'attribute' as const, field: 'city', op: 'in' as const, values: ['İstanbul'] },
    { type: 'event' as const, event: 'purchase', op: 'not_occurred_within_days' as const, days: 30, min_count: 1 },
  ]

  it('is the server sentence in English and the UI\'s own wording of the conditions in Turkish', () => {
    expect(ruleWords(conditions, 'city is İstanbul and no purchase in the last 30 days')).toBe('city is İstanbul and no purchase in the last 30 days')
    setLocale('tr')
    expect(ruleWords(conditions, 'x')).toBe('şehir: İstanbul ve son 30 günde satın alma yok')
    expect(ruleWords([], 'server words')).toBe('server words')
    expect(ruleWords(null, 'server words')).toBe('server words')
  })
})
