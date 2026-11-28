import type { Campaign, Channel, Check, Issue, LanguageCount, ProposalEvent, Rule, Warning } from '@/api'
import { segments } from '@/components/ds/template'
import { describeCondition } from '@/utils/rule'

/** The two limits the spec sets (C1), after personalisation. The server enforces them; these only say what the worst case is measured against. */
export const SMS_LIMIT = 160
export const SUBJECT_LIMIT = 80

/**
 * What the proposal panel shows, from a run's `proposal` event or from a saved draft. Both carry
 * numbers the server computed (the count, the worst case, the SMS analysis); nothing here measures
 * the copy itself, so a counter on screen is always the server's.
 */
export interface ProposalView {
  /** `run`: just proposed by Claude, with its summary. `saved`: read back from the campaign, after a reload. */
  source: 'run' | 'saved'
  name: string
  rule: Rule
  description: string
  /** Claude's own words about the audience. Not stored: a saved draft has none. */
  summary: string | null
  channels: Channel[]
  /** The language of the main copy, `tr` or `en`; null when unknown. */
  language: string | null
  copy: { sms_body: string; email_subject: string; email_body: string }
  /** The language of the copy for the other part of the audience (D-024), null when there is none. */
  altLanguage: string | null
  altCopy: { sms_body: string; email_subject: string; email_body: string } | null
  /** `languages` is the audience split by language as the CRM counted it; null is unknown, which is not "nobody". */
  count: { total: number; sms: number; email: number; longestName: { sms: number; email: number }; languages: LanguageCount[] | null }
  worstCase: { sms_body?: number; email_subject?: number }
  sms: { encoding: 'GSM-7' | 'UCS-2'; parts: number; nonGsm: string[] } | null
  warnings: Warning[]
  /** Problems the server found in a saved draft. A proposal that arrived valid has none. */
  issues: Issue[]
  version: number
}

export function fromProposal(p: ProposalEvent): ProposalView {
  return {
    source: 'run',
    name: p.name,
    rule: p.rule,
    description: p.description,
    summary: p.audience_summary,
    channels: p.channels,
    language: p.language,
    copy: { sms_body: p.sms_body, email_subject: p.email_subject, email_body: p.email_body },
    altLanguage: p.alt_language === '' ? null : p.alt_language,
    altCopy: p.alt_language === '' ? null : { sms_body: p.alt_sms_body, email_subject: p.alt_email_subject, email_body: p.alt_email_body },
    count: { total: p.count.total, sms: p.count.sms, email: p.count.email, longestName: p.count.max_first_name_len, languages: p.count.languages },
    worstCase: p.worst_case,
    sms: p.sms ? { encoding: p.sms.encoding, parts: p.sms.parts, nonGsm: p.sms.non_gsm } : null,
    warnings: p.warnings,
    issues: [],
    version: p.version,
  }
}

/**
 * The draft a campaign has saved, with the server's check of it (null when the crm could not be
 * asked: then the numbers it would have given are simply not shown). Null for a campaign that has
 * no audience rule yet.
 */
export function fromSaved(c: Campaign, check: Check | null): ProposalView | null {
  if (!c.rule || c.rule.conditions.length === 0) return null
  const audience = check?.audience ?? c.audience
  return {
    source: 'saved',
    name: c.name,
    rule: c.rule,
    description: check?.rule_description || c.rule_description,
    summary: null,
    channels: c.channels,
    language: c.language,
    copy: { sms_body: c.sms_body, email_subject: c.email_subject, email_body: c.email_body },
    altLanguage: c.alt_copy?.language ?? null,
    altCopy: c.alt_copy ? { sms_body: c.alt_copy.sms_body, email_subject: c.alt_copy.email_subject, email_body: c.alt_copy.email_body } : null,
    count: {
      total: audience?.total ?? 0,
      sms: audience?.sms ?? 0,
      email: audience?.email ?? 0,
      longestName: audience?.max_first_name_len ?? { sms: 0, email: 0 },
      languages: audience?.languages ?? null,
    },
    worstCase: check?.worst_case ?? {},
    sms: check?.sms ? { encoding: check.sms.encoding, parts: check.sms.parts, nonGsm: [] } : null,
    warnings: check?.warnings ?? [],
    issues: check?.issues ?? [],
    version: c.version,
  }
}

export interface CheckItem {
  key: 'schema' | 'rule' | 'sms' | 'subject' | 'vars' | 'consent'
  /** null: it does not apply, or the server did not say. */
  ok: boolean | null
  text: string
}

function unknownVariables(copy: ProposalView['copy']): string[] {
  const names = new Set<string>()
  for (const text of Object.values(copy)) for (const s of segments(text)) if (s.kind === 'unknown') names.add(s.raw)
  return [...names]
}

function limitCheck(key: 'sms' | 'subject', on: boolean, worst: number | undefined, limit: number): CheckItem {
  const label = key === 'sms' ? 'SMS' : 'Subject'
  if (!on) return { key, ok: null, text: key === 'sms' ? 'No SMS in this campaign' : 'No email in this campaign' }
  if (worst === undefined) return { key, ok: null, text: `${label} length not re-checked` }
  return { key, ok: worst <= limit, text: `${label} ≤ ${limit}${key === 'sms' ? ' for every name' : ''} · worst ${worst}` }
}

/**
 * The checks under the proposal, each read from what the proposal carries: the worst case of the
 * server's own count for the two limits, the allow-list of variables against the copy that is on
 * screen, the rule's own conditions. A check the server gave no number for is not claimed.
 */
export function checksOf(p: ProposalView): CheckItem[] {
  const unknown = unknownVariables(p.copy)
  return [
    { key: 'schema', ok: p.issues.length === 0, text: p.issues.length === 0 ? 'Schema valid' : `Draft has ${p.issues.length} ${p.issues.length === 1 ? 'problem' : 'problems'}` },
    { key: 'rule', ok: p.rule.conditions.length > 0, text: 'Rule allow-listed' },
    limitCheck('sms', p.channels.includes('sms'), p.worstCase.sms_body, SMS_LIMIT),
    limitCheck('subject', p.channels.includes('email'), p.worstCase.email_subject, SUBJECT_LIMIT),
    { key: 'vars', ok: unknown.length === 0, text: unknown.length === 0 ? 'Variables known' : `Unknown variable: ${unknown.join(', ')}` },
    // The crm adds the consent filter to every count, so a count on screen has it; the check says so.
    { key: 'consent', ok: true, text: 'Consent filter on' },
  ]
}

const WARNING_TITLES: Readonly<Record<string, string>> = {
  brief_city_not_in_rule: 'The rule may be wider than you asked',
  tiny_audience: 'A very small audience',
  sms_ucs2: 'The SMS goes out as UCS-2',
  sms_multipart: 'The SMS takes several parts',
  no_sms_audience: 'Nobody can get the SMS',
  no_email_audience: 'Nobody can get the email',
  missing_language_copy: 'Some people get the main copy',
  // The review screen shows the check of a draft that may have no audience or no message yet.
  no_rule: 'No audience yet',
  no_copy: 'No message yet',
}

/** A warning's heading. The server's sentence under it is shown as written. */
export const warningTitle = (code: string): string => WARNING_TITLES[code] ?? 'Worth a look'

export interface ChipSpec {
  key: string
  label: string
  system?: boolean
  lang?: string
}

const TURKISH = /[çğıİöşüÇĞÖŞÜ]/

/** The rule as chips: its conditions in the server's order, then the consent chip the system adds (A2). */
export function chipsOf(rule: Rule): ChipSpec[] {
  const chips = rule.conditions.map((c, i): ChipSpec => {
    const label = describeCondition(c)
    return { key: `${i}:${label}`, label, ...(TURKISH.test(label) && { lang: 'tr' }) }
  })
  return [...chips, { key: 'consent', label: 'consent: SMS / email', system: true }]
}
