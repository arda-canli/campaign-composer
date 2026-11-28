import { ApiError, ClientCode } from '@/api'
import { defineMessages } from '@/i18n'

const m = defineMessages(
  {
    generic: 'Something went wrong on our side. Try again in a moment.',
    unreadable: 'The server sent an answer we could not read. Try again in a moment.',
    // The sentences of the problem codes the Go API sends. English keeps the server's own detail
    // (below), so this table is only read in Turkish; the type still demands both.
    codes: {} as Record<string, string>,
  },
  {
    generic: 'Bir şeyler ters gitti. Birazdan tekrar deneyin.',
    unreadable: 'Sunucudan okuyamadığımız bir yanıt geldi. Birazdan tekrar deneyin.',
    codes: {
      network: 'Sunucuya ulaşamadık. Bağlantınızı kontrol edip tekrar deneyin.',
      stream_ended: 'Bağlantı, yanıt tamamlanmadan kapandı. Tekrar deneyin.',
      bad_stream: 'Sunucudan gelen akış okunamadı. Tekrar deneyin.',
      invalid_request: 'İstek geçersiz. Bilgileri kontrol edip tekrar deneyin.',
      invalid_draft: 'Taslakta düzeltilmesi gereken yerler var.',
      not_approvable: 'Bu kampanya şimdilik onaylanamıyor.',
      not_found: 'Aradığınız kayıt bulunamadı.',
      conflict: 'Kampanya, siz işlem yaparken değişti. Sayfayı yenileyip tekrar deneyin.',
      composing: 'Claude bu kampanya üzerinde çalışıyor. Bitmesini bekleyin.',
      scheduled: 'Kampanya zamanlandı. Düzenlemek için önce zamanlamayı iptal edin.',
      unavailable: 'Hizmet şimdilik yanıt vermiyor. Birazdan tekrar deneyin.',
      internal: 'Bir şeyler ters gitti. Birazdan tekrar deneyin.',
      internal_error: 'Bir şeyler ters gitti. Birazdan tekrar deneyin.',
      unauthenticated: 'Oturumunuz sona erdi. Yeniden giriş yapın.',
      unauthorized: 'Oturumunuz sona erdi. Yeniden giriş yapın.',
      invalid_credentials: 'Kullanıcı adı veya şifre hatalı.',
      too_many_attempts: 'Çok fazla deneme yapıldı. Biraz bekleyip tekrar deneyin.',
      cross_site: 'İstek başka bir siteden geldiği için reddedildi.',
      too_many_streams: 'Çok fazla canlı bağlantı açık. Bir sekmeyi kapatıp tekrar deneyin.',
      send_at_out_of_range: 'Gönderim zamanı izin verilen aralığın dışında. Şu andan en az 1 dakika, en fazla 30 gün sonrasını seçin.',
    },
  },
)

/**
 * The sentence a screen shows for a failed call (D-018: never "Error 500"). In English a problem
 * document's `detail` is written for people, so it is shown as the server wrote it; in Turkish the
 * code the API sends picks a Turkish sentence, and a code this build does not know falls back to the
 * server's detail. Two cases have no such sentence and must not leak what they have instead: an answer
 * that was not a problem document (a proxy's HTML 502 carries only the status line) and a failure
 * that is not ours at all.
 */
export function problemText(error: unknown): string {
  if (!(error instanceof ApiError)) return m().generic
  if (error.code === ClientCode.UnexpectedResponse) return m().unreadable
  const known = m().codes
  if (Object.hasOwn(known, error.code)) return known[error.code]!
  return error.problem.detail || m().generic
}
