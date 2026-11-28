import type { Condition, Issue, Warning } from '@/api'
import { locale } from '@/i18n'
import { languageName } from '@/utils/language'
import { describeCondition } from '@/utils/rule'

// The server's sentences about a draft (internal/content, internal/campaign/api/draft.go), said in
// Turkish by their stable `code`. The English UI shows the server's own text unchanged. A code this
// build does not know, or a known code whose sentence has another shape than the one read here, also
// shows the server's text: it is the truth, only not translated. Nothing here is parsed for logic.

const FIELDS_TR: Readonly<Record<string, string>> = {
  sms_body: 'SMS metni',
  email_subject: 'E-posta konusu',
  email_body: 'E-posta gövdesi',
  alt_sms_body: 'Alternatif SMS metni',
  alt_email_subject: 'Alternatif e-posta konusu',
  alt_email_body: 'Alternatif e-posta gövdesi',
  alt_language: 'Alternatif dil',
  language: 'Dil',
  name: 'Kampanya adı',
}
const fieldName = (field: string): string | null => (Object.hasOwn(FIELDS_TR, field) ? FIELDS_TR[field]! : null)

const WHAT_TR: Readonly<Record<string, string>> = {
  'the SMS text': 'SMS metnini',
  'the email subject': 'e-posta konusunu',
  'the email body': 'e-posta gövdesini',
}

const TOO_LONG = /^.+ is (\d+) characters, over the limit of (\d+)$/
const WORST_CASE = /^.+ could reach (\d+) characters for the recipients with the longest values, over the limit of (\d+)$/
const NAME_TOO_LONG = /^name must be at most (\d+) characters, got (\d+)$/
const NUL = /^.+ must not contain NUL characters$/
const UNKNOWN_VARIABLE = /^unknown variable ("[^"]*") \(allowed: (.*)\)$/
const INVALID_VARIABLE = /^("[^"]*") is not a valid variable: use \{\{name\}\} with letters, digits and underscores$/
const EMPTY_BUT_USED = /^\S+ is empty but its channel is in use; write (.+)$/
const FILLED_BUT_UNUSED = /^\S+ must be empty because its channel is not in use$/

const ALT_LANGUAGE_TR: Readonly<Record<string, string>> = {
  'alt language must be "tr" or "en"': 'Alternatif dil "tr" veya "en" olmalı.',
  'alt language must differ from the language of the main copy': 'Alternatif dil, ana metnin dilinden farklı olmalı.',
  'language must be "tr" or "en"': 'Dil "tr" veya "en" olmalı.',
}

function issueTr(issue: Issue): string | null {
  // A field this build does not know (a rule's path, a brief) keeps the server's sentence: it says more than a guessed label.
  const label = fieldName(issue.field)
  if (label === null) return null
  const text = issue.message
  switch (issue.code) {
    case 'empty':
      return `${label} boş olamaz.`
    case 'too_long': {
      const name = NAME_TOO_LONG.exec(text)
      if (issue.field === 'name' && name) return `${label} en fazla ${name[1]} karakter olabilir; girilen: ${name[2]}.`
      const long = TOO_LONG.exec(text)
      return long ? `${label} ${long[1]} karakter; sınır ${long[2]}.` : null
    }
    case 'too_long_worst_case': {
      const worst = WORST_CASE.exec(text)
      return worst ? `${label}, en uzun değerlere sahip alıcılar için ${worst[1]} karaktere ulaşabilir; sınır ${worst[2]}.` : null
    }
    case 'unknown_variable': {
      const unknown = UNKNOWN_VARIABLE.exec(text)
      return unknown ? `${label}: bilinmeyen değişken ${unknown[1]} (izin verilenler: ${unknown[2]}).` : null
    }
    case 'malformed_template': {
      if (text === '"{{" is never closed with "}}"') return `${label}: "{{" hiçbir zaman "}}" ile kapatılmamış.`
      if (text === '"}}" has no matching "{{"') return `${label}: "}}" için eşleşen "{{" yok.`
      const bad = INVALID_VARIABLE.exec(text)
      return bad ? `${label}: ${bad[1]} geçerli bir değişken değil; harf, rakam ve alt çizgiyle {{name}} biçimini kullanın.` : null
    }
    case 'copy_mismatch': {
      const empty = EMPTY_BUT_USED.exec(text)
      if (empty && Object.hasOwn(WHAT_TR, empty[1]!)) return `${label} boş ama kanalı kullanılıyor; ${WHAT_TR[empty[1]!]} yazın.`
      return FILLED_BUT_UNUSED.test(text) ? `${label} boş olmalı, çünkü kanalı kullanılmıyor.` : null
    }
    case 'invalid':
      if (NUL.test(text)) return `${label} NUL karakteri içeremez.`
      return ALT_LANGUAGE_TR[text] ?? null
    default:
      return null
  }
}

/** One of the check's issues, for the marketer: Turkish when the code and sentence are known, the server's own text otherwise. */
export function issueText(issue: Issue): string {
  return (locale() === 'tr' ? issueTr(issue) : null) ?? issue.message
}

const MULTIPART = /^This SMS needs (\d+) parts for the recipients with the longest names, and each part is billed\.$/
const UCS2_NAMES = /^(\d+) of the people reached by SMS have a first name with characters outside the GSM alphabet /
const UCS2_UNKNOWN = /^This audience was counted before its first names were checked /
const UCS2_TEXT = /^This SMS has characters outside the GSM alphabet /

function warningTr(w: Warning): string | null {
  switch (w.code) {
    case 'no_rule':
      return 'Henüz hedef kitle yok: bu kampanyayı kimlerin alacağını tarif edin.'
    case 'no_copy':
      return 'Henüz mesaj yok: bir SMS ya da e-posta yazın.'
    case 'no_sms_audience':
      return 'Bu kitlede kimse SMS iznini vermedi, bu yüzden SMS kimseye ulaşmaz.'
    case 'no_email_audience':
      return 'Bu kitlede kimse e-posta iznini vermedi, bu yüzden e-posta kimseye ulaşmaz.'
    case 'sms_multipart': {
      const parts = MULTIPART.exec(w.message)
      return parts ? `Bu SMS, en uzun adlı alıcılar için ${parts[1]} parça tutuyor ve her parça ücretlendirilir.` : null
    }
    case 'sms_ucs2': {
      const names = UCS2_NAMES.exec(w.message)
      if (names) return `SMS ile ulaşılan ${names[1]} kişinin adı GSM alfabesi dışında karakterler içeriyor (ç, ğ, ı, İ, ş gibi): bunların SMS'i UCS-2 olarak gönderilir, parça başına en çok 70 karakter.`
      if (UCS2_UNKNOWN.test(w.message)) return 'Bu kitle, adları GSM alfabesi dışındaki karakterler için denetlenmeden önce sayıldı; bu yüzden en kötü durumda UCS-2 varsayılıyor: parça başına en çok 70 karakter.'
      return UCS2_TEXT.test(w.message) ? 'Bu SMS, GSM alfabesi dışında karakterler içeriyor (ç, ğ, ı, İ, ş gibi); bu yüzden UCS-2 olarak gönderilir: parça başına en çok 70 karakter.' : null
    }
    case 'missing_language_copy': {
      const languages = w.languages ?? []
      if (languages.length === 0) return null
      return `Dili ${languages.map((l) => languageName(l.language)).join(', ')} olan müşterilerin kendi dillerinde metni yok; ana metni alacaklar.`
    }
    default:
      return null
  }
}

/** One of the check's warnings, for the marketer: Turkish when the code and sentence are known, the server's own text otherwise. */
export function warningText(w: Warning): string {
  return (locale() === 'tr' ? warningTr(w) : null) ?? w.message
}

/**
 * The rule in words. The server writes it in English (segment.Describe, the conditions joined by " and ");
 * in Turkish the same conditions are worded by the UI's own describeCondition, the way the chips are, so a
 * line never mixes the two. Without conditions the server's text is all there is.
 */
export function ruleWords(conditions: readonly Condition[] | null | undefined, serverWords: string): string {
  if (locale() !== 'tr' || !conditions || conditions.length === 0) return serverWords
  return conditions.map(describeCondition).join(' ve ')
}
