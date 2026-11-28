import type { AppInfo, Audience, Campaign, Channel, Check, Pacing } from '@/api'
import { segments } from '@/components/ds/template'
import { format } from '@/motion'
import { durationText, sendSeconds } from '@/utils/estimate'
import { languageName, splitLine, uncoveredLine } from '@/utils/language'
import { scheduledAtText, untilText } from '@/utils/schedule'
import { common } from '@/i18n'
import { SMS_LIMIT, SUBJECT_LIMIT } from '../review/checks'
import { ruleWords } from '../review/serverText'
import { rate, rows as r } from './messages'

// The rows of the sign-off sheet (the approved app-approve.html), made of what the API says: the
// campaign, the server's check of it, and `/v1/app` (the customers, the pacing and the mode). A row
// states what the system promises or what the server counted; where it cannot say, it says less.

export interface PacingLine {
  channel: Channel
  recipients: number
  /** The rate the pacer aims at: the cap less its headroom. */
  perSec: number
  /** The most the channel may send in a second (S1). */
  cap: number
  /** An estimate in whole seconds; null when the server's rate is not known. */
  seconds: number | null
}

export interface SheetRow {
  key: string
  label: string
  main: string
  small: string
  /** The row names variables: they are drawn as tokens. */
  vars: string[] | null
  /** true: ticked, false: not, null: it does not apply or cannot be vouched for. */
  ok: boolean | null
}

const label = (channel: Channel): string => common().channel[channel]

export function pacingLines(channels: readonly Channel[], reach: { sms: number; email: number } | null, pacing: Pacing | null): PacingLine[] {
  return (['sms', 'email'] as const)
    .filter((channel) => channels.includes(channel))
    .map((channel) => {
      const recipients = reach?.[channel] ?? 0
      const perSec = pacing ? (channel === 'sms' ? pacing.target_sms_per_sec : pacing.target_email_per_sec) : 0
      const cap = pacing ? (channel === 'sms' ? pacing.sms_per_sec : pacing.email_per_sec) : 0
      return { channel, recipients, perSec, cap, seconds: pacing ? sendSeconds(recipients, perSec) : null }
    })
}

export function pacingMain(lines: readonly PacingLine[]): string {
  if (lines.length === 0) return r().nothing
  return lines
    .map((l) => {
      const who = `${label(l.channel)} ${format(l.recipients)}`
      return l.seconds === null || l.recipients === 0 ? who : r().at(who, rate(l.perSec), durationText(l.seconds))
    })
    .join(' · ')
}

export function pacingSmall(lines: readonly PacingLine[]): string {
  if (lines.some((l) => l.seconds === null)) return r().noRate
  const caps = lines.map((l) => l.cap)
  const cap =
    lines.length > 1 && caps[0] !== caps[1]
      ? r().capTwo(label(lines[0]!.channel), rate(lines[0]!.cap), label(lines[1]!.channel).toLowerCase(), rate(lines[1]!.cap))
      : r().capOne(rate(caps[0] ?? 0), lines.length > 1)
  return `${cap}${r().estimateTail}`
}

/** The allow-listed variables the copy uses, once each, in the order they first appear. */
export function variablesUsed(copy: readonly string[]): string[] {
  const names: string[] = []
  for (const text of copy) for (const s of segments(text)) if (s.kind === 'var' && !names.includes(s.name)) names.push(s.name)
  return names
}

/** A schedule the marketer has chosen: the instant (ISO) and the clock the sheet reads it against. */
export interface Schedule {
  /** The chosen instant (ISO); null while Schedule is chosen but the time is not usable yet. */
  at: string | null
  now: Date
}

function whenRow(schedule: Schedule | null): SheetRow {
  if (schedule === null) return { key: 'when', label: r().labels.when, main: r().now.main, small: r().now.small, vars: null, ok: true }
  if (schedule.at === null) return { key: 'when', label: r().labels.when, main: r().pick.main, small: r().pick.small, vars: null, ok: null }
  return {
    key: 'when',
    label: r().labels.when,
    main: r().scheduled.main(scheduledAtText(schedule.at, schedule.now), untilText(schedule.at, schedule.now)),
    small: r().scheduled.small,
    vars: null,
    ok: true,
  }
}

/**
 * The languages row (D-024): which languages the copy is in, how many people speak each (the server's count
 * of the audience), and who gets the main copy for want of one of their own (the check's own warning). It has
 * nothing to say, and is left out, when there is no alternate and no split to speak of.
 */
function languagesRow(c: Campaign, audience: Audience | null, check: Check | null, estimate: boolean): SheetRow | null {
  const split = splitLine(audience?.languages)
  if (c.alt_copy === null && split === null) return null
  const main = c.language ? languageName(c.language) : null
  const alt = c.alt_copy ? languageName(c.alt_copy.language) : null
  const copy = main && alt ? r().copy.both(main, alt) : alt ? r().copy.altOnly(alt) : main ? r().copy.mainOnly(main) : r().copy.none
  const uncovered = uncoveredLine(check?.warnings.find((w) => w.code === 'missing_language_copy')?.languages)
  return {
    key: 'languages',
    label: r().labels.languages,
    main: [copy, split, split !== null && estimate ? r().copy.estimate : null].filter(Boolean).join(' · '),
    small: uncovered ? r().copy.uncovered(uncovered, main) : r().copy.each,
    vars: null,
    ok: uncovered ? null : true,
  }
}

export function sheetRows(input: { campaign: Campaign; check: Check | null; app: AppInfo | null; schedule?: Schedule | null }): SheetRow[] {
  const { campaign: c, check, app, schedule = null } = input
  const audience = check?.audience ?? c.audience
  const issues = check?.issues ?? []
  const touches = (prefix: string) => issues.some((i) => i.field === prefix || i.field.startsWith(`${prefix}.`) || i.field.startsWith(`${prefix}_`))
  const words = ruleWords(c.rule?.conditions, check?.rule_description || c.rule_description)
  const letters = (channel: Channel) => (audience?.max_first_name_len[channel] ? r().letters(audience.max_first_name_len[channel]) : '')
  const smsOn = c.channels.includes('sms')
  const emailOn = c.channels.includes('email')

  const total = audience ? r().total(audience.total, app?.customers || null) : r().noAudience
  // What is counted now is what a scheduled send is judged against today; the send counts again when it starts.
  const estimate = schedule !== null

  const smsWorst = check?.worst_case.sms_body
  const sms = check?.sms
  const smsSmall = [sms ? r().parts(sms.encoding, sms.parts) : '', letters('sms')].filter(Boolean).join(' · ')
  const emailWorst = check?.worst_case.email_subject

  const lines = pacingLines(c.channels, audience, app?.pacing ?? null)
  const pacingKnown = app !== null && lines.length > 0 && lines.every((l) => l.seconds !== null)

  const mode = app?.environment
  const languages = languagesRow(c, audience, check, estimate)
  return [
    {
      key: 'audience',
      label: r().labels.audience,
      main: estimate && audience ? `${total}${r().estimateMark}` : total,
      small: [estimate ? r().estimateNote : '', [words, r().ruleChecked].filter(Boolean).join(' · ')].filter(Boolean).join(' '),
      vars: null,
      ok: audience === null ? null : audience.total > 0 && !touches('rule'),
    },
    {
      key: 'sms',
      label: r().labels.sms,
      main: !smsOn ? r().notInCampaign : r().recipients(audience?.sms ?? 0, estimate, smsWorst === undefined ? '' : r().smsWorst(smsWorst, SMS_LIMIT)),
      small: smsOn ? smsSmall : '',
      vars: null,
      ok: !smsOn || smsWorst === undefined ? null : smsWorst <= SMS_LIMIT && !touches('sms_body'),
    },
    {
      key: 'email',
      label: r().labels.email,
      main: !emailOn ? r().notInCampaign : r().recipients(audience?.email ?? 0, estimate, emailWorst === undefined ? '' : r().subjectWorst(emailWorst, SUBJECT_LIMIT)),
      small: emailOn ? letters('email') : '',
      vars: null,
      ok: !emailOn || emailWorst === undefined ? null : emailWorst <= SUBJECT_LIMIT && !touches('email_subject') && !touches('email_body'),
    },
    ...(languages ? [languages] : []),
    {
      key: 'variables',
      label: r().labels.variables,
      main: '',
      small: r().variablesSmall,
      vars: variablesUsed([c.sms_body, c.email_subject, c.email_body, ...(c.alt_copy ? [c.alt_copy.sms_body, c.alt_copy.email_subject, c.alt_copy.email_body] : [])]),
      ok: check === null ? null : !issues.some((i) => i.code === 'unknown_variable' || i.code === 'malformed_template'),
    },
    { key: 'consent', label: r().labels.consent, main: r().consent.main, small: r().consent.small, vars: null, ok: true },
    {
      key: 'pacing',
      label: r().labels.pacing,
      main: pacingMain(lines),
      small: estimate ? `${pacingSmall(lines)}${r().estimateAudience}` : pacingSmall(lines),
      vars: null,
      ok: pacingKnown ? true : null,
    },
    {
      key: 'delivery',
      label: r().labels.delivery,
      main: r().delivery.main,
      small: r().delivery.small,
      vars: null,
      ok: true,
    },
    whenRow(schedule),
    {
      key: 'mode',
      label: r().labels.mode,
      main: mode === 'demo' ? r().mode.demo : mode === 'uat' ? r().mode.uat : '—',
      small: mode === 'demo' ? r().mode.demoSmall : mode === 'uat' ? r().mode.uatSmall : '',
      vars: null,
      ok: mode === undefined ? null : true,
    },
  ]
}
