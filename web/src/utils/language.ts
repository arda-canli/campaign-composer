import type { AltCopy, Channel, LanguageCount } from '@/api'
import { format } from '@/motion'

// Copy per recipient language (D-024), as the screens say it. Every number here is the server's; this
// only words it and mirrors the server's choice of copy (domain.CopyFor) for the live preview of text
// the server has not saved yet.

const NAMES: Readonly<Record<string, string>> = { tr: 'Turkish', en: 'English' }

/** A language code in words; a code the product does not write in is shown as its code, not guessed at. */
export function languageName(code: string | null): string {
  if (code === null || code === '') return 'No language recorded'
  return NAMES[code] ?? code.toUpperCase()
}

/** The same, for the middle of a sentence. */
export function languageNameOf(code: string | null): string {
  return code === null || code === '' ? 'no recorded language' : languageName(code)
}

/** "1,034 Turkish · 114 English"; null when the server did not give a split (unknown is not "nobody"). */
export function splitLine(languages: readonly LanguageCount[] | null | undefined): string | null {
  if (!languages || languages.length === 0) return null
  return languages.map((l) => `${format(l.total)} ${languageName(l.language)}`).join(' · ')
}

/** "English: 114 people", for the languages a `missing_language_copy` warning lists. */
export function uncoveredLine(languages: readonly LanguageCount[] | null | undefined): string | null {
  if (!languages || languages.length === 0) return null
  return languages.map((l) => `${languageName(l.language)}: ${format(l.total)} ${l.total === 1 ? 'person' : 'people'}`).join(' · ')
}

const filled = (s: string): boolean => s.trim() !== ''

/** Whether the alternate holds a channel's whole copy: the SMS text, or the subject and the body together. */
export function altCovers(alt: Pick<AltCopy, 'sms_body' | 'email_subject' | 'email_body'>, channel: Channel): boolean {
  return channel === 'sms' ? filled(alt.sms_body) : filled(alt.email_subject) && filled(alt.email_body)
}

/**
 * Which copy a person gets for a channel: the alternate's when it is in their language and holds that
 * channel whole, the main copy otherwise. Never a mix of the two (domain.CopyFor).
 */
export function copyChoice(language: string | null, channel: Channel, alt: AltCopy | null): 'primary' | 'alt' {
  return alt !== null && language !== null && language !== '' && language === alt.language && altCovers(alt, channel) ? 'alt' : 'primary'
}
