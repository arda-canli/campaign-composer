import type { Channel, ProviderStats, RunChannelStats, RunStats } from '@/api'
import { format } from '@/motion'
import { CHANNEL_NAME, figuresOf } from './figures'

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

const plural = (n: number, one: string, many = `${one}s`): string => `${format(n)} ${n === 1 ? one : many}`
const sum = (runs: Sent, pick: (run: RunChannelStats) => number): number => runs.reduce((n, { run }) => n + pick(run), 0)
const names = (channels: readonly Channel[]): string => channels.map((c) => CHANNEL_NAME[c]).join(' and ')

function capClaim({ channel, run }: Sent[number], input: ClaimsInput, so: string): Claim {
  const name = CHANNEL_NAME[channel]
  const cap = input.caps?.[channel]
  const peak = input.provider?.[channel]?.max_in_any_second ?? null
  const base = { key: `cap-${channel}`, source: 'measured at the provider · sliding 1 s window' }
  if (cap === undefined) return { ...base, ok: false, text: `${name} cap unknown: the app has not said what it is` }
  if (peak === null) {
    return { ...base, ok: false, text: `${name} busiest second not reported by the provider · our own records show ${format(run.rate.peak_per_second)}/s` }
  }
  if (peak > cap) return { ...base, ok: false, text: `${name} reached ${format(peak)}/s against a cap of ${format(cap)}/s` }
  return { ...base, ok: true, text: `${name} never above ${format(cap)}/s${so} · busiest second ${format(peak)}/s` }
}

function finalClaim(sent: Sent): Claim {
  const source = 'the states of each channel · …/stats'
  const figures = sent.map(({ run }) => figuresOf(run))
  const total = sum(sent, (r) => r.total)
  const final = figures.reduce((n, f) => n + f.final, 0)
  const counted = sum(sent, (r) => Object.values(r.states).reduce((n, v) => n + (v ?? 0), 0))
  if (counted !== total) return { key: 'final', ok: false, source, text: `The states add up to ${format(counted)}, not the ${format(total)} queued` }
  if (final === total) return { key: 'final', ok: true, source, text: `Every message has one final state · ${format(final)} of ${format(total)}` }
  const open = [
    [sum(sent, (r) => r.states.queued ?? 0), 'queued'],
    [sum(sent, (r) => r.states.sending ?? 0), 'sending'],
    [figures.reduce((n, f) => n + f.awaiting, 0), 'awaiting a delivery report'],
  ] as const
  const parts = open.filter(([n]) => n > 0).map(([n, what]) => `${format(n)} ${what}`)
  return { key: 'final', ok: false, source, text: `${format(final)} of ${format(total)} messages have a final state · ${parts.join(' · ')}` }
}

function duplicatesClaim(sent: Sent, provider: ProviderStats | null, so: string): Claim {
  const source = 'measured at the provider · retries from the attempt record'
  const retries = sum(sent, (r) => r.retries)
  const silent = sent.map((s) => s.channel).filter((c) => provider?.[c] == null)
  if (silent.length > 0) return { key: 'duplicates', ok: false, source, text: `Duplicates not measured: ${names(silent)} did not report · ${plural(retries, 'retry', 'retries')}` }
  const duplicates = sent.reduce((n, s) => n + (provider?.[s.channel]?.duplicate_recipients ?? 0), 0)
  return { key: 'duplicates', ok: duplicates === 0, source, text: `${plural(duplicates, 'duplicate')} across ${plural(retries, 'retry', 'retries')}${so}` }
}

function consentClaim(sent: Sent, so: string): Claim {
  const source = 'skipped messages and their reasons · …/stats'
  const reasons = sent.flatMap(({ run }) => run.reasons)
  const skipped = sum(sent, (r) => r.states.skipped ?? 0)
  const unchecked = reasons.filter((r) => r.code === 'consent_unavailable').reduce((n, r) => n + r.count, 0)
  const why = [...new Set(reasons.filter((r) => r.state === 'skipped').map((r) => r.label))].join(' · ')
  const count = skipped === 0 ? 'none skipped' : `${format(skipped)} skipped${so}${why ? ` · ${why}` : ''}`
  if (unchecked > 0) {
    const lead = `Consent could not be checked in time for ${plural(unchecked, 'message')}: they were failed, not sent`
    return { key: 'consent', ok: false, source, text: skipped === 0 ? lead : `${lead} · ${format(skipped)} skipped` }
  }
  return { key: 'consent', ok: true, source, text: `Consent re-checked at send · ${count}` }
}

function reportsClaim(sent: Sent, so: string): Claim {
  const source = 'delivery reports applied and late · …/stats'
  const applied = sum(sent, (r) => r.reports.applied)
  const stale = sum(sent, (r) => r.reports.stale)
  const ended = sent.reduce((n, { run }) => n + figuresOf(run).delivered + figuresOf(run).undelivered, 0)
  // A message reaches delivered or undelivered only through an applied report, so these two are the same number.
  if (applied !== ended) return { key: 'reports', ok: false, source, text: `${plural(applied, 'delivery report')} applied for ${format(ended)} delivered or undelivered messages` }
  const late = stale === 0 ? '0 arrived late' : `${format(stale)} arrived late and were ignored`
  // "Applied", not "verified": a lost callback is made up by the reconciler, which applies the provider's own answer.
  return { key: 'reports', ok: true, source, text: `${plural(applied, 'delivery report')} applied${so}: signed callbacks, plus the reconciler for any lost ones · ${late}` }
}

/** The claims in the mock's order: the cap per channel, one final state, duplicates, consent, delivery reports. */
export function claimsOf(input: ClaimsInput): Claim[] {
  const sent: Sent = input.channels.flatMap((channel) => {
    const run = input.stats.channels[channel]
    return run ? [{ channel, run }] : []
  })
  if (sent.length === 0) return []
  const so = input.finished ? '' : ' so far'
  return [...sent.map((s) => capClaim(s, input, so)), finalClaim(sent), duplicatesClaim(sent, input.provider, so), consentClaim(sent, so), reportsClaim(sent, so)]
}
