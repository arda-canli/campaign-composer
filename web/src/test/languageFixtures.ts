// What the language screens read (D-024): an audience split into Turkish and English speakers, a campaign with
// copy in both languages, and Claude's proposal for it. The numbers are made up but consistent: every channel
// number is at most the language's total.
import type { AltCopy, Audience, Campaign, LanguageCount, Proposal } from '@/api'
import { savedCampaign } from './composeFixtures'
import { proposalOf } from './draftFixtures'

export const TR: LanguageCount = { language: 'tr', total: 1034, sms: 900, email: 800 }
export const EN: LanguageCount = { language: 'en', total: 114, sms: 100, email: 90 }
export const LANGUAGES: LanguageCount[] = [TR, EN]

export const EN_SMS = 'Hi {{first_name}}, your cart is waiting! 30% off today with code SEPET30.'
export const EN_SUBJECT = '{{first_name}}, your cart is waiting: 30% off inside'
export const EN_BODY = 'Hi {{first_name}}, we kept the items in your cart. Finish today with SEPET30 for 30% off.'

export const altOf = (over: Partial<AltCopy> = {}): AltCopy => ({ language: 'en', sms_body: EN_SMS, email_subject: EN_SUBJECT, email_body: EN_BODY, ...over })

export const audienceOf = (over: Partial<Audience> = {}): Audience => ({
  total: 1284,
  sms: 1000,
  email: 890,
  both: 800,
  max_first_name_len: { sms: 9, email: 9 },
  non_gsm_names: { sms: 0, email: 0 },
  languages: LANGUAGES,
  ...over,
})

/** A saved campaign with Turkish main copy and English alternate copy. */
export const bilingual = (over: Partial<Campaign> = {}): Campaign =>
  savedCampaign({ language: 'tr', alt_copy: altOf(), audience: audienceOf(), ...over })

/** The same campaign with no alternate yet, for an audience that has English speakers. */
export const monolingual = (over: Partial<Campaign> = {}): Campaign => bilingual({ alt_copy: null, ...over })

/** Claude's proposal for the bilingual campaign. */
export const bilingualProposal = (over: Partial<Proposal> = {}): Proposal =>
  proposalOf({ language: 'tr', alt_language: 'en', alt_sms_body: EN_SMS, alt_email_subject: EN_SUBJECT, alt_email_body: EN_BODY, ...over })

// --- the report's numbers (D-024): the finished run of the mock's campaign, split by recipient language ---

/** SMS of the mock (1,102 queued) as Turkish and English speakers: the states add up to the channel's. */
export const SMS_LANGUAGES = [
  { language: 'tr', total: 1000, states: { delivered: 978, undelivered: 12, failed: 7, skipped: 3 } },
  { language: 'en', total: 102, states: { delivered: 98, undelivered: 2, failed: 2 } },
]
/** Email of the mock (968 queued). */
export const EMAIL_LANGUAGES = [
  { language: 'tr', total: 868, states: { delivered: 861, undelivered: 5, failed: 2 } },
  { language: 'en', total: 100, states: { delivered: 96, undelivered: 2, failed: 2 } },
]
/** Distinct customers: fewer than the messages, because one person can have both an SMS and an email. */
export const PEOPLE = { targeted: 1284, sent: 1247, delivered: 1201 }
