import { defineMessages } from '@/i18n'

// The words of the app shell and of the pieces that sit beside it (the scheduled banner).
export const shell = defineMessages(
  {
    skip: 'Skip to the content',
    rail: 'App',
    main: 'Main',
    breadcrumb: 'Breadcrumb',
    nav: { campaigns: 'Campaigns', new: 'New campaign', system: 'Health' },
    envDemo: 'providers mocked · nothing reaches a real person',
    envUat: 'real email to the allowlisted inbox · SMS mocked',
    mockLlm: 'mock LLM',
    signedInAs: (name: string) => `Signed in as ${name}`,
    signedInLabel: 'Signed in as',
    account: 'Account',
    signOut: 'Sign out',
    mockBannerTitle: 'Mock LLM',
    mockBannerText: 'A scripted stand-in drafts proposals; validation, sending and tracking are real.',
    envErrorTitle: 'We could not read the environment',
    envErrorText: 'Composer cannot tell whether this is the demo or UAT, so check before you send anything.',
    retry: 'Retry',
  },
  {
    skip: 'İçeriğe geç',
    rail: 'Uygulama',
    main: 'Ana menü',
    breadcrumb: 'Sayfa yolu',
    nav: { campaigns: 'Kampanyalar', new: 'Yeni kampanya', system: 'Sistem durumu' },
    envDemo: 'sağlayıcılar mock · gerçek kimseye ulaşmaz',
    envUat: 'gerçek e-posta yalnızca izinli adrese gider · SMS mock',
    mockLlm: 'mock LLM',
    signedInAs: (name: string) => `Oturum açan: ${name}`,
    signedInLabel: 'Oturum açan',
    account: 'Hesap',
    signOut: 'Çıkış yap',
    mockBannerTitle: 'Mock LLM',
    mockBannerText: 'Taslakları gerçek Claude değil, önceden yazılmış bir senaryo hazırlıyor; doğrulama, gönderim ve takip ise gerçek.',
    envErrorTitle: 'Ortam okunamadı',
    envErrorText: 'Composer bunun demo mu UAT mı olduğunu bilemiyor; bir şey göndermeden önce kontrol edin.',
    retry: 'Tekrar dene',
  },
)

export const scheduled = defineMessages(
  {
    title: (when: string, until: string) => `Scheduled for ${when} (${until}).`,
    titleBare: 'Scheduled.',
    text: 'Cancel the schedule to edit.',
    cancel: 'Cancel schedule',
  },
  {
    title: (when: string, until: string) => `${when} için zamanlandı (${until}).`,
    titleBare: 'Zamanlandı.',
    text: 'Düzenlemek için zamanlamayı iptal edin.',
    cancel: 'Zamanlamayı iptal et',
  },
)
