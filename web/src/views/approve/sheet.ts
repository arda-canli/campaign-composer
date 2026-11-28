import type { AppInfo, Audience, Campaign, Channel, Check, Pacing } from '@/api'
import { segments } from '@/components/ds/template'
import { format } from '@/motion'
import { durationText, sendSeconds } from '@/utils/estimate'
import { languageName, splitLine, uncoveredLine } from '@/utils/language'
import { scheduledAtText, untilText } from '@/utils/schedule'
import { SMS_LIMIT, SUBJECT_LIMIT } from '../review/checks'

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

const LABEL: Record<Channel, string> = { sms: 'SMS', email: 'Email' }
const rate = (n: number) => String(+n.toFixed(1))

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
  if (lines.length === 0) return 'Nothing to send'
  return lines
    .map((l) => {
      const who = `${LABEL[l.channel]} ${format(l.recipients)}`
      return l.seconds === null || l.recipients === 0 ? who : `${who} at ${rate(l.perSec)}/s ≈ ${durationText(l.seconds)}`
    })
    .join(' · ')
}

export function pacingSmall(lines: readonly PacingLine[]): string {
  if (lines.some((l) => l.seconds === null)) return 'The send rate was not available, so there is no time estimate.'
  const caps = lines.map((l) => l.cap)
  const cap =
    lines.length > 1 && caps[0] !== caps[1]
      ? `Capped at ${rate(lines[0]!.cap)}/s for ${LABEL[lines[0]!.channel]} and ${rate(lines[1]!.cap)}/s for ${LABEL[lines[1]!.channel].toLowerCase()}.`
      : `Capped at ${rate(caps[0] ?? 0)}/s${lines.length > 1 ? ' per channel' : ''}.`
  return `${cap} An estimate: a 429 pauses that channel until Retry-After, then it resumes, so it can take longer.`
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
  if (schedule === null) return { key: 'when', label: 'When', main: 'Right after you sign', small: 'Sending starts as soon as the audience is queued.', vars: null, ok: true }
  if (schedule.at === null) return { key: 'when', label: 'When', main: 'Choose a time', small: 'Pick a date and time from 1 minute to 30 days ahead.', vars: null, ok: null }
  return {
    key: 'when',
    label: 'When',
    main: `Scheduled for ${scheduledAtText(schedule.at, schedule.now)} (${untilText(schedule.at, schedule.now)})`,
    small: "Signing now does not queue anything. When the time comes the audience is counted again and each person's consent is checked at that moment.",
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
  const copy = main && alt ? `Copy in ${main} and ${alt}` : alt ? `Copy in the main language and ${alt}` : main ? `Copy in ${main} only` : 'Main copy only'
  const uncovered = uncoveredLine(check?.warnings.find((w) => w.code === 'missing_language_copy')?.languages)
  return {
    key: 'languages',
    label: 'Languages',
    main: [copy, split, split !== null && estimate ? 'estimate' : null].filter(Boolean).join(' · '),
    small: uncovered ? `${uncovered} get the ${main ?? 'main'} copy.` : 'Each person is sent the copy in their own language.',
    vars: null,
    ok: uncovered ? null : true,
  }
}

export function sheetRows(input: { campaign: Campaign; check: Check | null; app: AppInfo | null; schedule?: Schedule | null }): SheetRow[] {
  const { campaign: c, check, app, schedule = null } = input
  const audience = check?.audience ?? c.audience
  const issues = check?.issues ?? []
  const touches = (prefix: string) => issues.some((i) => i.field === prefix || i.field.startsWith(`${prefix}.`) || i.field.startsWith(`${prefix}_`))
  const words = check?.rule_description || c.rule_description
  const letters = (channel: Channel) => (audience?.max_first_name_len[channel] ? `the longest first name has ${audience.max_first_name_len[channel]} letters` : '')
  const smsOn = c.channels.includes('sms')
  const emailOn = c.channels.includes('email')

  const total = audience ? `${format(audience.total)} people${app?.customers ? ` of ${format(app.customers)}` : ''}` : 'No audience counted yet'
  // What is counted now is what a scheduled send is judged against today; the send counts again when it starts.
  const estimate = schedule !== null

  const smsWorst = check?.worst_case.sms_body
  const sms = check?.sms
  const smsSmall = [sms ? `${sms.encoding} · ${sms.parts} ${sms.parts === 1 ? 'part' : 'parts'}` : '', letters('sms')].filter(Boolean).join(' · ')
  const emailWorst = check?.worst_case.email_subject

  const lines = pacingLines(c.channels, audience, app?.pacing ?? null)
  const pacingKnown = app !== null && lines.length > 0 && lines.every((l) => l.seconds !== null)

  const mode = app?.environment
  const languages = languagesRow(c, audience, check, estimate)
  return [
    {
      key: 'audience',
      label: 'Audience',
      main: estimate && audience ? `${total} · estimate` : total,
      small: [estimate ? 'An estimate, counted again when it starts.' : '', [words, 'Rule checked, compiled to parameterised SQL.'].filter(Boolean).join(' · ')].filter(Boolean).join(' '),
      vars: null,
      ok: audience === null ? null : audience.total > 0 && !touches('rule'),
    },
    {
      key: 'sms',
      label: 'SMS',
      main: !smsOn ? 'Not in this campaign' : `${format(audience?.sms ?? 0)} recipients${estimate ? ' (estimate)' : ''}${smsWorst === undefined ? '' : ` · worst case ${smsWorst} / ${SMS_LIMIT}`}`,
      small: smsOn ? smsSmall : '',
      vars: null,
      ok: !smsOn || smsWorst === undefined ? null : smsWorst <= SMS_LIMIT && !touches('sms_body'),
    },
    {
      key: 'email',
      label: 'Email',
      main: !emailOn ? 'Not in this campaign' : `${format(audience?.email ?? 0)} recipients${estimate ? ' (estimate)' : ''}${emailWorst === undefined ? '' : ` · subject worst case ${emailWorst} / ${SUBJECT_LIMIT}`}`,
      small: emailOn ? letters('email') : '',
      vars: null,
      ok: !emailOn || emailWorst === undefined ? null : emailWorst <= SUBJECT_LIMIT && !touches('email_subject') && !touches('email_body'),
    },
    ...(languages ? [languages] : []),
    {
      key: 'variables',
      label: 'Variables',
      main: '',
      small: 'Allow-listed. Limits were checked after personalisation, for the longest first name.',
      vars: variablesUsed([c.sms_body, c.email_subject, c.email_body, ...(c.alt_copy ? [c.alt_copy.sms_body, c.alt_copy.email_subject, c.alt_copy.email_body] : [])]),
      ok: check === null ? null : !issues.some((i) => i.code === 'unknown_variable' || i.code === 'malformed_template'),
    },
    { key: 'consent', label: 'Consent', main: 'Re-checked right before each send', small: 'Anyone who withdraws after you sign is skipped, never sent.', vars: null, ok: true },
    {
      key: 'pacing',
      label: 'Pacing',
      main: pacingMain(lines),
      small: estimate ? `${pacingSmall(lines)} Worked out from the estimate of the audience.` : pacingSmall(lines),
      vars: null,
      ok: pacingKnown ? true : null,
    },
    {
      key: 'delivery',
      label: 'Delivery',
      main: 'One message per person per channel',
      small: 'Idempotency key per campaign · recipient · channel. Retries back off with jitter and reuse the key.',
      vars: null,
      ok: true,
    },
    whenRow(schedule),
    {
      key: 'mode',
      label: 'Mode',
      main: mode === 'demo' ? 'Demo · providers mocked' : mode === 'uat' ? 'UAT · real email to the allowlisted inbox' : '—',
      small:
        mode === 'demo'
          ? 'sms-service and email-service run in mock mode. Recipients are seeded at example.com; nothing reaches a real person.'
          : mode === 'uat'
            ? 'email-service sends through the real provider, only to allowlisted recipients; sms-service stays in mock mode.'
            : '',
      vars: null,
      ok: mode === undefined ? null : true,
    },
  ]
}
