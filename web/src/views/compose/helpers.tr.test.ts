import { beforeEach, describe, expect, it } from 'vitest'
import { ApiError, ClientCode, type Issue } from '@/api'
import { setLocale } from '@/i18n'
import { newRun, reduceRun, type FailedValidation, type RunView } from '@/stores/composeRun'
import { ev, savedCampaign, checkOf } from '@/test/composeFixtures'
import { englishLeftovers } from '@/test/i18n'
import { outcomeNotice, problemNotice, type Notice, type NoticeContext } from './failures'
import { fieldLabel, issueText, ladderOf, repairedPhrase, repairNote } from './issues'
import { checksOf, chipsOf, fromProposal, fromSaved, warningText, warningTitle } from './proposal'
import { slipAside, slipRows, slipTitle } from './slip'
import { starters } from './starters'
import { runStatus } from './status'
import { tapesOf } from './tapes'
import { whoName } from './voice'

const STARTERS_KICKERS = ['Cart reminder · the example brief', 'Thank loyal shoppers', 'Birthday gift voucher']

beforeEach(() => setLocale('tr'))

const ctx = (over: Partial<NoticeContext> = {}): NoticeContext => ({ who: 'Claude', hasConversation: false, hasSaved: false, crmUp: null, ...over })
const run = (events: Parameters<typeof reduceRun>[1][], kind: 'brief' | 'message' | 'answer' = 'brief'): RunView => events.reduce(reduceRun, newRun(kind, 'x', 0))
const failed = (code: string, message: string, ...before: Parameters<typeof reduceRun>[1][]) => run([...before, ev.error(code, message), ev.done('failed')])
const words = (n: Notice) => [n.title, n.text, n.kept ?? '', n.status ?? '', ...n.actions.map((a) => a.label)].join(' ')
const issue = (field: string, message: string, code = 'too_long_worst_case'): Issue => ({ field, code, message })
const WORST = 'sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160'
const PLAIN = 'email_subject is 83 characters; the limit is 80'

describe('issues in Turkish', () => {
  it.each([
    ['sms_body', 'SMS'],
    ['email_subject', 'E-posta konusu'],
    ['email_body', 'E-posta içeriği'],
    ['alt_sms_body', 'Alternatif SMS'],
    ['name', 'Kampanya adı'],
    ['audience_summary', 'Özet'],
    ['channels', 'Kanallar'],
    ['language', 'Dil'],
    ['rule.conditions[0]', 'Kitle kuralı'],
    ['something_new', 'something_new'],
  ])('%s is "%s"', (field, label) => expect(fieldLabel(field)).toBe(label))

  it('a length reads the server English and says it in Turkish', () => {
    expect(issueText(issue('sms_body', WORST))).toBe('SMS 171/160 (en uzun ilk ad: 9 harf)')
    expect(issueText(issue('email_subject', PLAIN, 'too_long'))).toBe('E-posta konusu 83/80')
  })

  it('the language repairs say what they mean, an unknown message is the server text', () => {
    expect(issueText(issue('alt_language', 'x', 'missing_language_copy'))).toBe('Metin: kitlenin bir kısmı, metnin kapsamadığı bir dil konuşuyor')
    expect(issueText(issue('sms_body', 'sms_body: unknown variable {{nickname}}', 'unknown_variable'))).toBe('SMS: unknown variable {{nickname}}')
  })

  it('repair notes, the repaired phrase and the ladder labels', () => {
    const f: FailedValidation = { repair: 1, issues: [issue('sms_body', WORST)] }
    expect(repairNote(f, 'Claude')).toBe('1. taslak geçmedi: SMS 171/160 (en uzun ilk ad: 9 harf). Claude onarıyor (1 / 2).')
    expect(repairNote({ ...f, repair: 3 }, 'Claude')).toContain('Onarım hakkı kalmadı.')
    expect([0, 1, 2, 5].map(repairedPhrase)).toEqual([null, 'Bir kez onarıldı', 'İki kez onarıldı', '5 kez onarıldı'])
    expect(ladderOf([f, { repair: 2, issues: [issue('sms_body', WORST)] }])?.rungs.map((r) => r.label)).toEqual(['taslak 1', 'onarım 1'])
  })
})

describe('failures in Turkish (each frame)', () => {
  const exhausted = () => {
    const f = ev.validation(false, 1, [issue('sms_body', WORST)])
    const g = ev.validation(false, 2, [issue('sms_body', WORST)])
    return failed('invalid_after_repairs', 'x', ev.audience(), f, g)
  }

  it.each([
    ['declined', 'Claude declined this request (a health claim).', 'Claude bu brief\'i reddetti', 'Claude bu isteği reddetti (a health claim).'],
    ['declined', 'Claude declined this request.', 'Claude bu brief\'i reddetti', 'Claude bu isteği reddetti.'],
    ['llm_unavailable', 'The AI service is overloaded right now. Try again in a minute.', 'Yapay zekâ hizmeti yanıt vermiyor', 'Yapay zekâ hizmeti şu anda aşırı yüklü. Bir dakika sonra tekrar deneyin.'],
    ['llm_unavailable', 'The AI service is rate limited right now. Try again in a minute.', 'Yapay zekâ hizmeti yanıt vermiyor', 'Yapay zekâ hizmeti şu anda hız sınırına takıldı. Bir dakika sonra tekrar deneyin.'],
    ['llm_auth', 'The AI service rejected our credentials. Ask an administrator to check the API key.', 'Yapay zekâ hizmeti kimlik bilgilerimizi reddetti', 'Yapay zekâ hizmeti kimlik bilgilerimizi reddetti. Bir yöneticiden API anahtarını kontrol etmesini isteyin. Anahtar, .env içindeki ANTHROPIC_API_KEY: kontrol edin, api\'yi yeniden başlatın ve tekrar deneyin.'],
    ['llm_invalid_request', 'x', 'Yapay zekâ hizmeti isteği reddetti', 'Yapay zekâ hizmeti isteği reddetti. Bu bizim tarafımızda bir hata; lütfen bildirin.'],
    ['timeout', 'x', 'Bu çok uzun sürdü', 'Bu çok uzun sürdüğü için durduruldu. Tekrar deneyin veya brief\'i kısaltın.'],
    ['token_budget', 'x', 'Bu, bir kampanyanın kullanabileceğinden fazla yapay zekâ kapasitesi gerektirdi', 'Bu istek, bir kampanyanın kullanabileceğinden fazla yapay zekâ kapasitesi gerektirdi. Daha kısa ve basit bir brief deneyin.'],
    ['turn_budget', 'x', 'Adım sınırı içinde bitiremedi', 'Claude adım sınırı içinde bitiremedi. Daha net bir brief ile tekrar deneyin.'],
    ['output_limit', 'x', 'Yanıt yarıda kesildi', 'Claude yanıtı iki kez yarıda kesildi. Daha kısa bir brief deneyin.'],
    ['no_proposal', 'x', 'Öneri gelmedi', 'Claude bir öneriyle dönmedi. Brief\'i başka sözcüklerle yazmayı deneyin.'],
    ['unexpected_stop', 'x', 'Beklenmedik biçimde durdu', 'Claude beklenmedik biçimde durdu. Tekrar deneyin.'],
    ['invalid_json', 'x', 'Öneri okunamadı', 'Öneri okunamadı. Tekrar deneyin.'],
    ['internal', 'x', 'Bizim tarafta bir şeyler ters gitti', 'Bizim tarafta bir şeyler ters gitti. Tekrar deneyin.'],
    ['persist_failed', 'x', 'Bitti ama kaydedilmedi', 'Claude bitirdi ama sonuç kaydedilemedi. Tekrar deneyin.'],
    ['lease_lost', 'x', 'Bu çalışmanın yerini daha yeni biri aldı', 'Bu çalışmanın yerini daha yeni bir çalışma aldı; sonucu atıldı.'],
    ['not_draft', 'x', 'Kampanya, çalışırken değişti', 'Kampanya çalışma sırasında değiştiği için öneri kaydedilmedi.'],
    ['input_too_long', 'x', 'Olmadı', 'Metin 1000 karakterden uzun. Kısaltın.'],
  ])('%s is chosen by its code', (code, message, title, text) => {
    const n = outcomeNotice(failed(code, message), ctx())!
    expect(n.title).toBe(title)
    expect(n.text).toBe(text)
    expect(englishLeftovers(words(n), ['a health claim'])).toEqual([])
  })

  it('a code it does not know shows the server text', () => {
    expect(outcomeNotice(failed('brand_new', 'Something odd happened.'), ctx())!.text).toBe('Something odd happened.')
  })

  it('kept lines, actions and the mock voice', () => {
    const n = outcomeNotice(failed('llm_unavailable', 'x'), ctx({ who: 'Mock LLM', hasConversation: true, hasSaved: true }))!
    expect(n.kept).toBe('Taslağınız değişmedi.')
    expect(n.actions.map((a) => a.label)).toEqual(['Tekrar dene'])
    expect(outcomeNotice(failed('timeout', 'x'), ctx())!.kept).toBe('Brief\'iniz korundu. Hiçbir şey kaydedilmedi.')
    expect(outcomeNotice(failed('timeout', 'x'), ctx())!.actions.map((a) => a.label)).toEqual(['Brief\'i düzenle', 'Tekrar dene'])
    expect(outcomeNotice(failed('turn_budget', 'x'), ctx({ who: 'Mock LLM' }))!.text).toBe('Mock LLM adım sınırı içinde bitiremedi. Daha net bir brief ile tekrar deneyin.')
  })

  it('declined titles by kind, canceled and replaced', () => {
    const msg = [ev.error('declined', 'Claude declined this request.'), ev.done('failed')] as const
    expect(outcomeNotice(run([...msg], 'message'), ctx())!.title).toBe('Claude bu değişikliği reddetti')
    expect(outcomeNotice(run([...msg], 'answer'), ctx())!.title).toBe('Claude bu yanıtı reddetti')
    const c = outcomeNotice(run([ev.done('canceled')]), ctx({ hasSaved: true }))!
    expect(c.title).toBe('Durdurdunuz')
    expect(c.text).toBe('Durduruldu. Brief\'iniz korundu; hiçbir şey kaydedilmedi. Taslak önceki sürümünde kalır.')
    expect(outcomeNotice(failed('lease_lost', 'x'), ctx())!.actions.map((a) => a.label)).toEqual(['Yeniden yükle'])
  })

  it('invalid after repairs: the cause, what was kept and the edit actions', () => {
    const n = outcomeNotice(exhausted(), ctx({ hasSaved: true, hasConversation: true }))!
    expect(n.title).toBe('Öneri 2 onarımdan sonra hâlâ geçersiz')
    expect(n.text).toBe('SMS: 171 karakter (en uzun ilk ad: 9 harf); sınır 160.')
    expect(n.kept).toBe('Hiçbir şey onaylanmadı veya gönderilmedi, kayıtlı taslağınız da değişmedi. Brief\'iniz korundu, sayılan kitle de öyle: 1.284 kişi.')
    expect(n.actions.map((a) => a.label)).toEqual(['SMS\'i düzenle', 'Yeniden iste'])
    expect(englishLeftovers(words(n))).toEqual([])
  })

  it('crm down: every status line and the actions', () => {
    const r = failed('crm_unavailable', 'x')
    expect(outcomeNotice(r, ctx())!.status).toBe('crm kontrol ediliyor…')
    expect(outcomeNotice(r, ctx({ crmUp: true }))!.status).toBe('crm geri geldi. Hazır olduğunuzda tekrar deneyin.')
    const down = outcomeNotice(r, ctx({ crmUp: false }))!
    expect(down.status).toBe('crm her 5 saniyede bir kontrol ediliyor. Hâlâ kapalı.')
    expect(down.title).toBe('crm yanıt vermiyor')
    expect(down.text).toBe('Claude, sayamadığı kişiler için metin yazmaz.')
    expect(down.actions.map((a) => a.label)).toEqual(['Şimdi dene', 'Sistem durumu'])
  })

  it.each([
    [new ApiError({ status: 409, code: 'composing', detail: 'x' }), 'Claude bu kampanyayı zaten hazırlıyor'],
    [new ApiError({ status: 409, code: 'run_limit', detail: 'this campaign has reached its limit of 30 compose runs; start a new campaign' }), 'Bu kampanya tüm oluşturma çalıştırmalarını kullandı'],
    [new ApiError({ status: 409, code: 'not_draft', detail: 'only a draft can be composed' }), 'Bu kampanya artık taslak değil'],
    [new ApiError({ status: 503, code: 'busy', detail: 'x' }, { retryAfter: 3 }), 'Sunucu başkaları için taslak hazırlamakla meşgul'],
    [new ApiError({ status: 503, code: 'shutting_down', detail: 'x' }), 'Sunucu başkaları için taslak hazırlamakla meşgul'],
    [new ApiError({ status: 422, code: 'conversation_exists', detail: 'x' }), 'Bu kampanyanın zaten bir konuşması var'],
    [new ApiError({ status: 422, code: 'question_pending', detail: 'x' }), 'Claude yanıtınızı bekliyor'],
    [new ApiError({ status: 422, code: 'no_question', detail: 'x' }), 'Yanıtlanacak soru yok'],
    [new ApiError({ status: 422, code: 'no_conversation', detail: 'x' }), 'Henüz iyileştirilecek bir şey yok'],
    [new ApiError({ status: 0, code: ClientCode.Network }), 'Sunucuya ulaşamadık'],
    [new ApiError({ status: 0, code: ClientCode.StreamEnded }), 'Bağlantı koptu'],
    [new ApiError({ status: 404, code: 'not_found', detail: 'x' }), 'Bu kampanya artık yok'],
    [new ApiError({ status: 400, code: 'weird', detail: 'x' }), 'Başlamadı'],
  ])('a refused compose (%#): %s', (error, title) => {
    const n = problemNotice(error, ctx())
    expect(n.title).toBe(title)
    expect(englishLeftovers(words(n), ['x'])).toEqual([])
  })

  it('busy says when to come back', () => {
    expect(problemNotice(new ApiError({ status: 503, code: 'busy', detail: 'x' }, { retryAfter: 3 }), ctx()).text).toContain('3 sn sonra tekrar deneyin.')
  })
})

describe('proposal words in Turkish', () => {
  it('the checks', () => {
    const p = fromProposal(ev.proposal())
    expect(checksOf(p).map((c) => c.text)).toEqual(['Şema geçerli', 'Kural izin verilen listede', 'SMS ≤ 160 her ad için · en kötü 121', 'Konu ≤ 80 · en kötü 53', 'Değişkenler tanınıyor', 'İzin filtresi açık'])
    const none = fromProposal(ev.proposal({ channels: ['email'], worst_case: {} }))
    expect(checksOf(none).map((c) => c.text)).toContain('Bu kampanyada SMS yok')
    expect(checksOf(none).map((c) => c.text)).toContain('Konu uzunluğu yeniden kontrol edilmedi')
    expect(checksOf({ ...p, issues: [issue('a', 'b'), issue('c', 'd')] })[0]!.text).toBe('Taslakta 2 sorun var')
    expect(checksOf({ ...p, copy: { ...p.copy, sms_body: 'Merhaba {{nick}}' } }).find((c) => c.key === 'vars')!.text).toBe('Bilinmeyen değişken: {{nick}}')
  })

  it('the consent chip', () => {
    expect(chipsOf(fromSaved(savedCampaign(), checkOf())!.rule).at(-1)!.label).toBe('izin: SMS / e-posta')
  })

  it('warning titles, and texts chosen by code with the server numbers read out', () => {
    expect(warningTitle('tiny_audience')).toBe('Çok küçük bir kitle')
    expect(warningTitle('nope')).toBe('Bakmaya değer')
    const w = (code: string, message: string) => ({ code, message })
    expect(warningText(w('tiny_audience', 'Only 12 people can be reached on the selected channels.'))).toBe('Seçili kanallarda ulaşılabilecek kişi sayısı yalnızca 12.')
    expect(warningText(w('brief_city_not_in_rule', 'The brief mentions Ankara, İzmir, but the audience rule has no city condition, so it reaches customers in every city.'))).toBe(
      'Brief\'te Ankara, İzmir geçiyor ama kitle kuralında şehir koşulu yok; bu yüzden her şehirdeki müşterilere ulaşır.',
    )
    expect(warningText(w('sms_ucs2', '7 of the people reached by SMS have a first name with characters outside GSM-7, so their SMS is sent as UCS-2: 70 characters per part instead of 160, and it takes 2 part(s).'))).toBe(
      'SMS ile ulaşılan kişilerden 7 kişinin adında GSM-7 dışı karakterler var; bu kişilerin SMS\'i UCS-2 olarak gönderilir: parça başına 160 yerine 70 karakter, 2 parça tutar.',
    )
    // A saved draft carries the campaign API's sentences (draft.go), not the composer's: they are Turkish too.
    expect(warningText(w('sms_ucs2', 'This SMS has characters outside the GSM alphabet (such as ç, ğ, ı, İ, ş), so it is sent as UCS-2: at most 70 characters per part.'))).not.toMatch(/This SMS/)
    expect(warningText(w('sms_ucs2', 'The SMS has characters outside GSM-7 (ü ı), so it is sent as UCS-2: 70 characters per part instead of 160, and it takes 2 part(s).'))).toContain('(ü ı)')
    expect(warningText(w('no_sms_audience', 'Nobody in this audience has consented to SMS, so the SMS would reach no one.'))).toBe('Bu kitlede kimse SMS iznini vermedi; SMS kimseye ulaşmaz.')
    expect(warningText(w('sms_multipart', 'This SMS needs 3 parts for the recipients with the longest names, and each part is billed.'))).toBe(
      'Bu SMS, en uzun adlı alıcılar için 3 parça gerektirir ve her parça ücretlendirilir.',
    )
    expect(warningText(w('alt_language_unused', 'The copy in "en" is not used: nobody on the selected channels speaks it.'))).toBe('İngilizce dilindeki metin kullanılmıyor: seçili kanallarda bunu konuşan kimse yok.')
    expect(warningText(w('missing_language_copy', 'Customers who speak English have no copy in their language and will get the main copy.'))).toBe(
      'İngilizce konuşan müşterilerin kendi dilinde metni yok; ana metni alacaklar.',
    )
    expect(warningText(w('something_new', 'Server words.'))).toBe('Server words.')
    expect(warningText(w('tiny_audience', 'Unexpected shape.'))).toBe('Unexpected shape.')
  })
})

describe('the run in Turkish', () => {
  it('slip rows are named by tool, the count is added, an unknown tool keeps the server label', () => {
    const r = run([
      ev.step(1, 'count_audience', 'start', { summary: 'city is İstanbul' }),
      ev.step(1, 'count_audience', 'done', { summary: 'city is İstanbul', ms: 180 }),
      ev.audience(1685, 1400, 1250),
      ev.step(2, 'sample_audience', 'start', { summary: 'city is İstanbul' }),
      ev.step(3, 'find_customer', 'start', { summary: 'Look up a customer' }),
      ev.step(4, 'ask_marketer', 'start', { summary: 'Ask the marketer' }),
      ev.step(5, 'propose_campaign', 'start', { summary: 'Propose campaign' }),
      ev.step(6, 'future_tool', 'start', { summary: 'Server words' }),
    ])
    expect(slipRows(r, false).map((x) => x.label)).toEqual(['Kitleyi say · 1.685 kişi', 'Kitleden örnek al', 'Müşteri ara', 'Pazarlamacıya sor', 'Kampanya öner', 'Server words'])
    expect(r.slip[0]!.label).toBe('city is İstanbul')
  })

  it('stamps are words of the screen', () => {
    const r = run([ev.step(1, 'propose_campaign', 'start'), ev.step(1, 'propose_campaign', 'done'), ev.step(2, 'ask_marketer', 'start'), ev.step(2, 'ask_marketer', 'done'), ev.step(3, 'count_audience', 'start'), ev.step(3, 'count_audience', 'error')])
    expect(slipRows(r, false).map((x) => x.stamp)).toEqual(['geçerli', 'soruldu', 'başarısız'])
  })

  it('head, title and the status line', () => {
    const r = run([ev.step(1, 'count_audience', 'start'), ev.step(2, 'sample_audience', 'start')])
    expect(slipAside(r)).toBe('2 çağrı · tur 1 / en fazla 8')
    expect(slipTitle('Claude')).toBe('Claude · yönlendirme fişi')
    expect(slipTitle('The assistant')).toBe('Yönlendirme fişi')
    expect(whoName('The assistant')).toBe('Asistan')
    expect(whoName('Mock LLM')).toBe('Mock LLM')
    expect(runStatus(run([]), 'Claude', true)).toBe('Durduruluyor…')
    expect(runStatus(run([]), 'Claude', false)).toBe('Başlıyor…')
    expect(runStatus(run([ev.run()]), 'Claude', false)).toBe('Claude isteğinizi okuyor.')
    expect(runStatus(run([ev.run(), ev.step(1, 'count_audience', 'start')]), 'Claude', false)).toBe('Kitle sayılıyor.')
    expect(runStatus(run([ev.run(), ev.step(1, 'sample_audience', 'start')]), 'Claude', false)).toBe('Kitleden örnek alınıyor.')
    expect(runStatus(run([ev.run(), ev.step(1, 'find_customer', 'start')]), 'Claude', false)).toBe('Bir müşteri aranıyor.')
    expect(runStatus(run([ev.run(), ev.step(1, 'ask_marketer', 'start')]), 'Claude', false)).toBe('Size bir soru soruluyor.')
    expect(runStatus(run([ev.run(), ev.step(1, 'propose_campaign', 'start')]), 'Claude', false)).toBe('Claude öneriyi yazıyor.')
    expect(runStatus(run([ev.run(), ev.step(1, 'propose_campaign', 'start'), ev.draft('sms_body', 'a')]), 'Claude', false)).toBe('Claude SMS\'i yazıyor.')
    expect(runStatus(run([ev.run(), ev.step(1, 'propose_campaign', 'start'), ev.draft('email_body', 'a')]), 'Claude', false)).toBe('Claude e-postayı yazıyor.')
    expect(runStatus(run([ev.run(), ev.step(1, 'count_audience', 'done')]), 'Claude', false)).toBe('Claude sıradaki adım üzerinde çalışıyor.')
  })

  it('tape labels', () => {
    expect(tapesOf(run([ev.run()]), null).label).toBe('taslak 1')
    expect(tapesOf(null, fromSaved(savedCampaign(), checkOf()))!.label).toBe('kayıtlı v2')
  })

  it('the starters keep their Turkish briefs and name themselves in Turkish', () => {
    expect(starters().map((s) => s.kicker)).toEqual(['Sepet hatırlatma · vaka brief\'i', 'Sadık müşterilere teşekkür', 'Doğum günü hediye çeki'])
    setLocale('en')
    expect(starters().map((s) => s.kicker)).toEqual(STARTERS_KICKERS)
  })
})
