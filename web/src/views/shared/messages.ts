import { common, defineMessages, formatPercent, locale } from '@/i18n'

// The words the live screen, the report and the message receipt share: retry causes, the sentences around the
// throughput chart, the messages drawer, and the Turkish for the server's reason labels.

export const m = defineMessages(
  {
    causes: { rate_limited: '429', unavailable: '5xx or unreadable answer', timeout: 'timeout', network: 'no connection' },
    // A channel's name in the middle of a sentence: "the whole email channel".
    inline: { sms: 'SMS', email: 'email' },
    // English reads the server's own reason labels, so this table is only read in Turkish; the type still demands both.
    reasons: {} as Record<string, string>,
    noReason: 'No reason was recorded',
    httpRefused: (status: string) => `The messaging service refused the request (HTTP ${status})`,
    list: (items: readonly string[]) => (items.length > 1 ? `${items.slice(0, -1).join(', ')} and ${items.at(-1)}` : (items[0] ?? '')),
    throughputTitle: 'Throughput · messages per second',
    throughputAside: "limit and target per channel, from the app's own pacing",
    limitLabel: (n: string) => `limit ${n}/s`,
    targetLabel: (n: string) => `target ${n}/s`,
    busiest: (provider: string, ours: string) => `Busiest second at the provider: ${provider} · in our records ${ours}/s`,
    notReported: 'not reported',
    hideTable: 'Hide the table',
    showTable: 'Show as table',
    tableCaption: 'Messages accepted a second, per channel',
    second: 'Second',
    perSecond: (name: string) => `${name}/s`,
    perSecondAverage: (name: string, seconds: string) => `${name}/s (average over ${seconds} s)`,
    readingStats: "Reading the run's statistics…",
    plotEmpty: 'The rate appears when the first message is accepted.',
    over: (items: readonly string[]) => `Over the limit: ${items.join(', ')}.`,
    overItem: (name: string, peak: string, cap: string) => `${name} reached ${peak}/s against ${cap}/s`,
    held: (peak: string, cap: string) => `Never above the limit: the busiest second was ${peak}/s against ${cap}/s.`,
    plotNothing: 'Messages accepted a second. Nothing has been accepted yet.',
    peakFirst: (name: string, n: string) => `${name} peaked at ${n} a second`,
    peakNext: (name: string, n: string) => `${name} at ${n}`,
    plotLabel: (peaks: string, against: string) => `Messages accepted a second. ${peaks}${against}.`,
    againstOne: (n: string) => `, against a limit of ${n} a second`,
    againstMany: (items: readonly string[]) => `, against limits of ${items.join(' and ')} a second`,
    againstItem: (name: string, n: string) => `${name} ${n}`,
    barsOne: (seconds: string) => `Each bar covers ${seconds} s of the run and shows the average messages accepted a second.`,
    barsMany: (items: readonly string[]) => `Each bar shows the average messages accepted a second over ${items.join(' and ')}.`,
    barsItem: (seconds: string, name: string) => `${seconds} s for ${name}`,
    seconds: 's',
    drawer: {
      message: (id: string) => `Message ${id}`,
      messages: 'Messages',
      closeList: 'Close the list',
      back: 'Back to the list',
      opening: 'Opening the receipt…',
      cannotOpen: 'This message could not be opened',
      showThat: 'Show the messages that are',
      codeNote: (count: string | null, state: string) => `${count ?? 'Messages'} ended ${state} with `,
      messageCount: (n: number, formatted: string) => `${formatted} ${n === 1 ? 'message' : 'messages'}`,
      every: (state: string) => `Every ${state} message`,
      loading: 'Loading the messages…',
      listError: 'The list could not be read',
      tryAgain: 'Try again',
      noneInState: (channel: string, state: string) => `No ${channel} message is ${state} right now.`,
      noneWithCode: (channel: string, state: string, code: string) => `No ${channel} message ended ${state} with ${code}.`,
      caption: (channel: string, state: string) => `${channel} messages that are ${state}, newest first`,
      recipient: 'Recipient',
      state: 'State',
      attempts: 'Attempts',
      why: 'Why',
      openReceipt: (name: string, to: string) => `Open the receipt of ${name}, ${to}`,
      more: 'Show more',
      fullPage: 'Open the full page',
    },
    percentSpaced: (p: string) => p.replace('%', ' %'),
  },
  {
    causes: { rate_limited: '429', unavailable: '5xx veya okunamayan yanıt', timeout: 'zaman aşımı', network: 'bağlantı yok' },
    inline: { sms: 'SMS', email: 'e-posta' },
    reasons: {
      consent_revoked: 'Gönderimden önce izin geri çekildi',
      consent_unavailable: 'İzin zamanında kontrol edilemedi',
      pacer_unavailable: 'Zamanında gönderim sırası alınamadı',
      too_many_tries: 'Deneme sınırından sonra vazgeçildi',
      too_long_after_render: 'Müşterinin adı yerleştirilince metin çok uzun oldu',
      invalid_template: 'Mesaj metni kişiselleştirilemedi',
      provider_unavailable: 'Mesajlaşma servisi sürekli hata verdi',
      campaign_failed: 'Kampanya, bu mesaj gönderilmeden başarısız oldu',
      status_unknown: 'Teslim raporu hiç gelmedi',
      '30003': 'Telefona ulaşılamadı (kapalı veya kapsama alanı dışında)',
      '30005': 'Bilinmeyen veya etkin olmayan telefon numarası',
      bounced: 'E-posta geri döndü (adres yok veya posta alamıyor)',
      invalid_recipient: 'Geçersiz telefon numarası veya e-posta adresi',
      content_too_long: 'Mesaj kanal için çok uzundu',
      invalid_request: 'Mesajlaşma servisi isteği hatalı bularak reddetti',
      idempotency_key_required: 'İstekte çift gönderimi önleyen anahtar yoktu',
      idempotency_key_invalid: 'Çift gönderimi önleyen anahtar hatalıydı',
      idempotency_key_reused: 'Çift gönderimi önleyen anahtar başka bir mesaj için yeniden kullanıldı',
      rate_limited: 'Mesajlaşma servisi yavaşlamamızı istedi',
      unavailable: 'Mesajlaşma servisi kullanılamıyordu',
      not_found: 'Mesajlaşma servisi istenen kaydı bulamadı',
      unauthorized: 'Mesajlaşma servisi kimlik bilgilerimizi reddetti',
    },
    noReason: 'Neden kaydedilmedi',
    httpRefused: (status: string) => `Mesajlaşma servisi isteği reddetti (HTTP ${status})`,
    list: (items: readonly string[]) => (items.length > 1 ? `${items.slice(0, -1).join(', ')} ve ${items.at(-1)}` : (items[0] ?? '')),
    throughputTitle: 'Gönderim hızı · saniyede mesaj',
    throughputAside: 'kanal başına sınır ve hedef, uygulamanın kendi hız ayarından',
    limitLabel: (n: string) => `sınır ${n}/s`,
    targetLabel: (n: string) => `hedef ${n}/s`,
    busiest: (provider: string, ours: string) => `Sağlayıcıdaki en yoğun saniye: ${provider} · kayıtlarımızda ${ours}/s`,
    notReported: 'bildirilmedi',
    hideTable: 'Tabloyu gizle',
    showTable: 'Tablo olarak göster',
    tableCaption: 'Kanal başına saniyede kabul edilen mesajlar',
    second: 'Saniye',
    perSecond: (name: string) => `${name}/s`,
    perSecondAverage: (name: string, seconds: string) => `${name}/s (${seconds} sn ortalaması)`,
    readingStats: 'Gönderimin istatistikleri okunuyor…',
    plotEmpty: 'Hız, ilk mesaj kabul edilince görünür.',
    over: (items: readonly string[]) => `Sınır aşıldı: ${items.join(', ')}.`,
    overItem: (name: string, peak: string, cap: string) => `${name}: en yüksek ${peak}/s, sınır ${cap}/s`,
    held: (peak: string, cap: string) => `Sınır hiç aşılmadı: en yoğun saniye ${peak}/s, sınır ${cap}/s.`,
    plotNothing: 'Saniyede kabul edilen mesajlar. Henüz hiçbiri kabul edilmedi.',
    peakFirst: (name: string, n: string) => `${name} saniyede en çok ${n}`,
    peakNext: (name: string, n: string) => `${name} ${n}`,
    plotLabel: (peaks: string, against: string) => `Saniyede kabul edilen mesajlar. ${peaks}${against}.`,
    againstOne: (n: string) => `, sınır saniyede ${n}`,
    againstMany: (items: readonly string[]) => `, sınırlar saniyede ${items.join(' ve ')}`,
    againstItem: (name: string, n: string) => `${name} ${n}`,
    barsOne: (seconds: string) => `Her çubuk gönderimin ${seconds} sn süresini kapsar ve saniyede kabul edilen ortalama mesaj sayısını gösterir.`,
    barsMany: (items: readonly string[]) => `Her çubuk, saniyede kabul edilen ortalama mesaj sayısını gösterir (${items.join(', ')}).`,
    barsItem: (seconds: string, name: string) => `${name}: ${seconds} sn`,
    seconds: 'sn',
    drawer: {
      message: (id: string) => `Mesaj ${id}`,
      messages: 'Mesajlar',
      closeList: 'Listeyi kapat',
      back: 'Listeye dön',
      opening: 'Makbuz açılıyor…',
      cannotOpen: 'Bu mesaj açılamadı',
      showThat: 'Şu durumdaki mesajları göster',
      codeNote: (count: string | null, state: string) => `${count ?? 'Mesajlar'} ${state} durumunda bitti, kod: `,
      messageCount: (_n: number, formatted: string) => `${formatted} mesaj`,
      every: (state: string) => `Durumu ${state} olan tüm mesajlar`,
      loading: 'Mesajlar yükleniyor…',
      listError: 'Liste okunamadı',
      tryAgain: 'Tekrar dene',
      noneInState: (channel: string, state: string) => `Şu anda durumu ${state} olan ${channel} mesajı yok.`,
      noneWithCode: (channel: string, state: string, code: string) => `${state} durumunda ${code} koduyla biten ${channel} mesajı yok.`,
      caption: (channel: string, state: string) => `${channel} mesajları, durum: ${state}, en yeni önce`,
      recipient: 'Alıcı',
      state: 'Durum',
      attempts: 'Deneme',
      why: 'Neden',
      openReceipt: (name: string, to: string) => `${name} için makbuzu aç, ${to}`,
      more: 'Daha fazla göster',
      fullPage: 'Tam sayfayı aç',
    },
    percentSpaced: (p: string) => p,
  },
)

/** A channel's name: opening a sentence or heading, "Email" (Turkish "E-posta"), or inside one, "email" ("e-posta"). */
export function channelWord(channel: 'sms' | 'email', opening = true): string {
  return opening ? common().channel[channel] : m().inline[channel]
}

/**
 * What an error code means in words. English (and a code this build has no Turkish for) shows the server's own label,
 * which is the sentence the report has always shown; Turkish chooses its sentence by the code.
 */
export function reasonText(code: string, serverLabel: string): string {
  if (locale() !== 'tr') return serverLabel
  const table = m().reasons
  if (code === '') return m().noReason
  if (Object.hasOwn(table, code)) return table[code]!
  const http = /^http_(\d{3})$/.exec(code)
  return http ? m().httpRefused(http[1]!) : serverLabel
}

/** A number written the way JavaScript prints it ("95.3"), with the language's decimal separator. */
export function decimalText(n: number): string {
  return locale() === 'tr' ? String(n).replace('.', ',') : String(n)
}

/** One decimal, with the language's separator: 12.0 or 12,0. */
export function oneDecimal(n: number): string {
  const text = n.toFixed(1)
  return locale() === 'tr' ? text.replace('.', ',') : text
}

/** "97.8%" or "%97,8": the share of delivered over sent. */
export const share = (part: number, whole: number): string => formatPercent((part / whole) * 100, 1)
