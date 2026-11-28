// The one campaign the landing story tells (docs/design/final/landing.html), as data. Every number
// the page prints comes from here, so the story cannot contradict itself: the legend's groups sum
// to the audience, the channels are the groups they contain, and the send's outcome adds up to its
// channel. example.test.ts asserts those sums. None of it is real: the names, the counts and the
// clock times are invented, and the page says so.

export interface RuleChip {
  label: string
  lang?: string
  system?: boolean
}

export interface LogLine {
  at: string
  text: string
  kind: 'ok' | 'err' | 'human'
}

export const EXAMPLE = {
  label: 'example data',
  /** Customers in the CRM, and the points of the audience cloud. */
  population: 5000,
  /** The audience after 0, 1, 2, 3 and 4 rule conditions: city, cart_add, no purchase, then the system's consent. */
  levels: [5000, 2300, 1702, 1381, 1284] as readonly number[],
  audience: {
    people: 1284,
    /** Consented to both channels, to SMS only, to email only. */
    both: 786,
    smsOnly: 316,
    emailOnly: 182,
    /** Reachable by each channel: both plus its own only. */
    sms: 1102,
    email: 968,
    outside: 3716,
  },
  /** One message per person per consented channel: what the approval queues. */
  messages: 2070,
  /** The per-channel cap (S1), messages a second. */
  rate: 100,
  /** The marketer who wrote the brief and signs the proof. */
  marketer: { name: 'Zeynep K.', role: 'CRM marketing' },
  brief: {
    at: '13:58',
    text: "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.",
    chars: 137,
  },
  rule: [
    { label: 'city = İstanbul', lang: 'tr' },
    { label: 'cart_add in last 30 days' },
    { label: 'no purchase in last 30 days' },
    { label: 'consent: SMS / email', system: true },
  ] as readonly RuleChip[],
  copy: {
    name: 'Zeynep',
    /** The longest first name in the audience: it sets the worst case (C1). */
    longestName: 'Gülşahnur',
    sms: 'Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor.',
    subject: '{{first_name}}, sepetin seni bekliyor: %30 indirim içeride',
    body: 'Merhaba {{first_name}},\n\nsepetine eklediğin ürünleri unutmadık. Bugün gece yarısına kadar SEPET30 koduyla %30 indirimli tamamlayabilirsin.\n\nKeyifli alışverişler!',
    smsChars: 118,
    smsWorst: 121,
    smsParts: 2,
    subjectChars: 50,
  },
  run: {
    proofReadyAt: '14:02:04',
    approvedAt: '14:02:05',
    startedAt: '14:02:06',
    endedAt: '14:02:18',
    /** Seconds into the run when the SMS provider answers 429, and how long Retry-After holds the channel. */
    pauseAt: 5,
    pauseFor: 1,
    /** Newest first, as the live log shows it. */
    log: [
      { at: '14:02:12', text: 'sms · resumed', kind: 'ok' },
      { at: '14:02:11', text: 'sms · 429 Too Many Requests · channel paused 1 s', kind: 'err' },
      { at: '14:02:09', text: 'email · 503 · retry 2/5 in 0.8 s', kind: 'err' },
      { at: '14:02:05', text: 'campaign approved by Zeynep K. · 2,070 messages queued', kind: 'human' },
    ] as readonly LogLine[],
  },
  /** The SMS channel's outcome at the end of the run. */
  tally: { delivered: 1079, undelivered: 14, failed: 9, retried: 37, duplicates: 0 },
}
