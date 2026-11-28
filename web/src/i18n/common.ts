import { defineMessages } from './messages'

// Words several areas share. An area with its own phrasing keeps it in its own messages.ts; the
// glossary in docs/plan/i18n-plan.md fixes the Turkish.
export const common = defineMessages(
  {
    channel: { sms: 'SMS', email: 'Email' },
    campaignState: {
      draft: 'draft',
      composing: 'composing',
      approving: 'approving',
      scheduled: 'scheduled',
      sending: 'sending',
      completed: 'completed',
      failed: 'failed',
    },
    messageState: {
      queued: 'queued',
      sending: 'sending',
      accepted: 'accepted',
      delivered: 'delivered',
      undelivered: 'undelivered',
      failed: 'failed',
      skipped: 'skipped',
    },
    retry: 'Retry',
    cancel: 'Cancel',
    close: 'Close',
    save: 'Save',
    edit: 'Edit',
    reset: 'Reset',
    none: 'none',
  },
  {
    channel: { sms: 'SMS', email: 'E-posta' },
    campaignState: {
      draft: 'taslak',
      composing: 'oluşturuluyor',
      approving: 'onaylanıyor',
      scheduled: 'zamanlandı',
      sending: 'gönderiliyor',
      completed: 'tamamlandı',
      failed: 'başarısız',
    },
    messageState: {
      queued: 'kuyrukta',
      sending: 'gönderiliyor',
      accepted: 'kabul edildi',
      delivered: 'teslim edildi',
      undelivered: 'teslim edilemedi',
      failed: 'başarısız',
      skipped: 'atlandı',
    },
    retry: 'Tekrar dene',
    cancel: 'İptal',
    close: 'Kapat',
    save: 'Kaydet',
    edit: 'Düzenle',
    reset: 'Sıfırla',
    none: 'yok',
  },
)

/** A campaign or message state in words; a state this build does not know is shown as the server sent it. */
export function stateLabel(kind: 'campaign' | 'message', state: string): string {
  const table: Record<string, string> = kind === 'campaign' ? common().campaignState : common().messageState
  return Object.hasOwn(table, state) ? table[state]! : state
}
