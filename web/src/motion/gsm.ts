import { nfc } from './dom'

export type SmsEncoding = 'GSM-7' | 'UCS-2'

export interface SmsAnalysis {
  /** Characters: code points, after NFC. */
  chars: number
  encoding: SmsEncoding
  /** Septets (GSM-7) or UTF-16 code units (UCS-2). */
  units: number
  /** Messages it takes; 0 for empty text. */
  parts: number
  /** The distinct characters that forced UCS-2, in order of first use. */
  nonGsm: string[]
  /** The extension-table characters used (each costs 2 septets). */
  ext: string[]
  /** Units in one single-part message: 160 septets or 70 units. */
  single: number
  /** Units per part in a multipart message: 153 or 67. */
  perPart: number
}

// GSM 03.38 default alphabet (127 characters; ESC excluded) and the extension table.
// Note: Ç is in the basic table, ç is not; ğ Ğ ı İ ş Ş are not GSM at all.
const GSM_BASIC =
  '@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !"#¤%&\'()*+,-./0123456789:;<=>?' + '¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà'
const GSM_EXT = '\f^{}\\[~]|€'
const BASIC = new Set(Array.from(GSM_BASIC))
const EXT = new Set(Array.from(GSM_EXT))

/**
 * Real SMS analysis of the text as it will be sent (render variables first).
 * Characters are code points after NFC. GSM-7 when every character is in the GSM 03.38 basic
 * table or its extension table (extension characters cost 2 septets); otherwise UCS-2, counted
 * in UTF-16 code units. One part holds 160 septets (GSM-7) or 70 units (UCS-2); a multipart
 * message holds 153 or 67 per part, and an escape pair or surrogate pair is never split.
 * Empty text has 0 parts.
 *
 * This is the one piece of logic that must agree with the Go side (internal/content AnalyzeSMS).
 */
export function counterGSM(text: string): SmsAnalysis {
  const s = nfc(text)
  const cps = Array.from(s)
  const nonGsm: string[] = []
  const ext: string[] = []
  const seenN = new Set<string>()
  const seenE = new Set<string>()
  let septets = 0
  for (const c of cps) {
    if (BASIC.has(c)) septets += 1
    else if (EXT.has(c)) {
      septets += 2
      if (!seenE.has(c)) {
        seenE.add(c)
        ext.push(c)
      }
    } else if (!seenN.has(c)) {
      seenN.add(c)
      nonGsm.push(c)
    }
  }
  const gsm = nonGsm.length === 0
  const units = gsm ? septets : s.length
  const single = gsm ? 160 : 70
  const perPart = gsm ? 153 : 67
  let parts = 0
  if (units > 0 && units <= single) parts = 1
  else if (units > single) {
    parts = 1
    let used = 0
    for (const c of cps) {
      const w = gsm ? (EXT.has(c) ? 2 : 1) : c.length
      if (used + w > perPart) {
        parts++
        used = 0
      }
      used += w
    }
  }
  return { chars: cps.length, encoding: gsm ? 'GSM-7' : 'UCS-2', units, parts, nonGsm, ext, single, perPart }
}
