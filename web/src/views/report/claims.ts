import type { Channel, ProviderStats, RunChannelStats, RunStats } from '@/api'
import { format } from '@/motion'
import { reasonText } from '../shared/messages'
import { CHANNEL_NAME, figuresOf } from './figures'
import { m } from './messages'

// The claims strip of the report (S1, S2, A2, F5): what this run proves. A claim is green only when a number the
// server sent proves it; otherwise it is amber and shows that number. Nothing is assumed: a number the server could
// not give (a provider that did not answer, a cap the app has not said) makes the claim amber, never green.

export interface Claim {
  key: string
  /** The number proves it. */
  ok: boolean
  text: string
  /** Where the number comes from, for the reviewer. */
  source: string
}

export interface ClaimsInput {
  channels: readonly Channel[]
  stats: RunStats
  provider: ProviderStats | null
  /** The cap of /v1/app per channel; null until the app has answered. */
  caps: Partial<Record<Channel, number>> | null
  finished: boolean
}

type Sent = Array<{ channel: Channel; run: RunChannelStats }>

const sum = (runs: Sent, pick: (run: RunChannelStats) => number): number => runs.reduce((n, { run }) => n + pick(run), 0)
const names = (channels: readonly Channel[]): string => channels.map((c) => CHANNEL_NAME[c]).join(m().and)

function capClaim({ channel, run }: Sent[number], input: ClaimsInput, so: string): Claim {
  const name = CHANNEL_NAME[channel]
  const cap = input.caps?.[channel]
  const peak = input.provider?.[channel]?.max_in_any_second ?? null
  const base = { key: `cap-${channel}`, source: m().claim.capSource }
  if (cap === undefined) return { ...base, ok: false, text: m().claim.capUnknown(name) }
  if (peak === null) {
    return { ...base, ok: false, text: m().claim.peakMissing(name, format(run.rate.peak_per_second)) }
  }
  if (peak > cap) return { ...base, ok: false, text: m().claim.over(name, format(peak), format(cap)) }
  return { ...base, ok: true, text: m().claim.held(name, format(cap), so, format(peak)) }
}

function finalClaim(sent: Sent): Claim {
  const source = m().claim.finalSource
  const figures = sent.map(({ run }) => figuresOf(run))
  const total = sum(sent, (r) => r.total)
  const final = figures.reduce((n, f) => n + f.final, 0)
  const counted = sum(sent, (r) => Object.values(r.states).reduce((n, v) => n + (v ?? 0), 0))
  if (counted !== total) return { key: 'final', ok: false, source, text: m().claim.mismatch(format(counted), format(total)) }
  if (final === total) return { key: 'final', ok: true, source, text: m().claim.allFinal(format(final), format(total)) }
  const open = [
    [sum(sent, (r) => r.states.queued ?? 0), m().claim.queued],
    [sum(sent, (r) => r.states.sending ?? 0), m().claim.sending],
    [figures.reduce((n, f) => n + f.awaiting, 0), m().claim.awaiting],
  ] as const
  const parts = open.filter(([n]) => n > 0).map(([n, say]) => say(format(n)))
  return { key: 'final', ok: false, source, text: m().claim.someFinal(format(final), format(total), parts.join(' · ')) }
}

function duplicatesClaim(sent: Sent, provider: ProviderStats | null, so: string): Claim {
  const source = m().claim.dupSource
  const retries = sum(sent, (r) => r.retries)
  const silent = sent.map((s) => s.channel).filter((c) => provider?.[c] == null)
  if (silent.length > 0) return { key: 'duplicates', ok: false, source, text: m().claim.dupSilent(names(silent), m().n.retry(retries)) }
  const duplicates = sent.reduce((n, s) => n + (provider?.[s.channel]?.duplicate_recipients ?? 0), 0)
  return { key: 'duplicates', ok: duplicates === 0, source, text: m().claim.dups(m().n.duplicate(duplicates), m().n.retry(retries), so) }
}

function consentClaim(sent: Sent, so: string): Claim {
  const source = m().claim.consentSource
  const reasons = sent.flatMap(({ run }) => run.reasons)
  const skipped = sum(sent, (r) => r.states.skipped ?? 0)
  const unchecked = reasons.filter((r) => r.code === 'consent_unavailable').reduce((n, r) => n + r.count, 0)
  const why = [...new Set(reasons.filter((r) => r.state === 'skipped').map((r) => reasonText(r.code, r.label)))].join(' · ')
  const count = skipped === 0 ? m().claim.noneSkipped : m().claim.skipped(format(skipped), so, why)
  if (unchecked > 0) {
    const lead = m().claim.unchecked(m().n.message(unchecked))
    return { key: 'consent', ok: false, source, text: skipped === 0 ? lead : m().claim.uncheckedAnd(lead, format(skipped)) }
  }
  return { key: 'consent', ok: true, source, text: m().claim.consentOk(count) }
}

function reportsClaim(sent: Sent, so: string): Claim {
  const source = m().claim.reportsSource
  const applied = sum(sent, (r) => r.reports.applied)
  const stale = sum(sent, (r) => r.reports.stale)
  const ended = sent.reduce((n, { run }) => n + figuresOf(run).delivered + figuresOf(run).undelivered, 0)
  // A message reaches delivered or undelivered only through an applied report, so these two are the same number.
  if (applied !== ended) return { key: 'reports', ok: false, source, text: m().claim.reportsOff(m().n.report(applied), format(ended)) }
  const late = stale === 0 ? m().claim.noLate : m().claim.late(format(stale))
  // "Applied", not "verified": a lost callback is made up by the reconciler, which applies the provider's own answer.
  return { key: 'reports', ok: true, source, text: m().claim.reportsOk(m().n.report(applied), so, late) }
}

/** The claims in the mock's order: the cap per channel, one final state, duplicates, consent, delivery reports. */
export function claimsOf(input: ClaimsInput): Claim[] {
  const sent: Sent = input.channels.flatMap((channel) => {
    const run = input.stats.channels[channel]
    return run ? [{ channel, run }] : []
  })
  if (sent.length === 0) return []
  const so = input.finished ? '' : m().soFar
  return [...sent.map((s) => capClaim(s, input, so)), finalClaim(sent), duplicatesClaim(sent, input.provider, so), consentClaim(sent, so), reportsClaim(sent, so)]
}
