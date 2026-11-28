import { defineMessages, locale } from '@/i18n'
import { languageName } from '@/utils/language'

// Every word the Compose screen writes itself. Sentences the server wrote (a run's `error.message`, an
// issue's `message`, a warning) are chosen by their stable `code` in Turkish where the code is known
// (internal/composer/failures.go, internal/composer/runner, internal/composer/proposal); the helpers
// that read them keep parsing the server's English. English is today's wording, character for character.

export const m = defineMessages(
  {
    // --- the page
    askTitle: 'What do you want to send?',
    newCampaign: 'New campaign',
    campaign: 'Campaign',
    draftTag: 'draft',
    stepsLabel: 'Campaign steps',
    steps: {
      draft: '1 Draft',
      review: '2 Review',
      approve: '3 Approve',
      send: '4 Send',
    },
    loading: 'Loading the campaign…',
    you: 'You',
    scripted: 'scripted',
    announce: (people: string) =>
      `Proposal ready and validated. ${people} people match.`,
    askAgain: {
      sms: (limit: number) =>
        `Please make the SMS shorter: it must fit in ${limit} characters for the longest first name.`,
      subject: (limit: number) =>
        `Please make the email subject shorter: it must fit in ${limit} characters for the longest first name.`,
      other: 'Please fix what was wrong with the last draft.',
    },
    // The name of the one writing: the type's values are keys, these are what is read.
    who: { claude: 'Claude', mock: 'Mock LLM', assistant: 'The assistant' },

    // --- the brief
    brief: {
      yours: 'Your brief',
      drafting: 'Drafting…',
      draftIt: 'Draft it',
      changeToRetry: 'Change the brief to try again.',
      examples: 'Start from an example',
      empty: 'Write one sentence about who should hear from you and why.',
      tooLong: (n: string, max: string) =>
        `The brief is ${n} characters; the limit is ${max}.`,
    },
    starters: {
      cart: 'Cart reminder · the example brief',
      loyal: 'Thank loyal shoppers',
      birthday: 'Birthday gift voucher',
    },
    stopFailed: (why: string) => `The run could not be stopped: ${why}`,

    // --- the conversation
    convo: {
      title: 'Conversation',
      tag: 'tool loop',
      asks: 'asks',
      mockNote:
        'A scripted stand-in is drafting; the tools, the audience count and the validation are real.',
      slipFoot: 'every call validated and logged · the backend runs the tools',
      ownSummary: (who: string) =>
        `${who}’s own summary. The numbers in the panels are counted by the backend.`,
      stop: 'Stop',
      lostQuestion: (who: string) =>
        `${who} asked you something before this page was reloaded, and is waiting for the answer. Answer it here to go on.`,
      answer: 'Your answer',
      answerTooLong: (max: string) =>
        `The answer is more than ${max} characters.`,
      sendAnswer: 'Send answer',
      ask: (who: string) =>
        `Ask ${who === 'Claude' ? 'Claude' : who === 'Mock LLM' ? 'the Mock LLM' : 'the assistant'} to change something`,
      placeholder: 'For example: make the SMS shorter',
      requestTooLong: (max: string) =>
        `The request is more than ${max} characters.`,
      send: 'Send',
      refineHelp:
        'Refinements run through the same tool loop and checks as the first draft.',
    },

    // --- the routing slip
    slip: {
      title: (who: string) =>
        who === 'The assistant' ? 'Routing slip' : `${who} · routing slip`,
      aside: (calls: number, turn: number, max: number) =>
        `${calls} ${calls === 1 ? 'call' : 'calls'} · turn ${turn} of max ${max}`,
      counted: (label: string, people: string) => `${label} · ${people} people`,
      // The label of a tool call by tool; a tool this build does not know keeps the server's label.
      tools: {} as Record<string, string>,
      stamps: {} as Record<string, string>,
    },
    status: {
      stopping: 'Stopping…',
      starting: 'Starting…',
      count: 'Counting the audience.',
      sample: 'Sampling the audience.',
      find: 'Looking up a customer.',
      ask: 'Putting a question to you.',
      writing: (who: string, what: 'email' | 'sms' | 'proposal') =>
        `${who} is writing ${{ email: 'the email', sms: 'the SMS', proposal: 'the proposal' }[what]}.`,
      reading: (who: string) => `${who} is reading your request.`,
      repairing: (who: string) => `${who} is repairing the draft.`,
      next: (who: string) => `${who} is working on the next step.`,
    },

    // --- the audience
    aud: {
      title: 'Audience',
      crm: (n: string) => `crm · ${n} customers`,
      inWords: 'In words: ',
      narrowError: 'Where the audience narrows could not be counted just now.',
      narrowLoading: 'Counting where the audience narrows…',
      ruleHead: 'Segment rule · remove a rule to edit it in review',
      ruleLabel: 'Segment rule',
      lockedDefault:
        'Consent is added by the system and checked again right before each send.',
      locked: (who: string) =>
        `Consent is added by the system, not by ${who}, and checked again right before each send. It cannot be removed.`,
      without: (n: string) => `Without this: ${n}`,
      cantCount: "can't count right now",
      nothingCounted: 'Nothing was counted.',
      counts: (who: string) =>
        `${who} counts the audience before it writes a word.`,
      reach: 'Reachable by channel',
      consentHelp:
        'Per-channel consent. Nobody gets a channel they did not agree to.',
      languages: 'Languages',
      languagesHelp:
        'Everyone is sent copy in their own language, within the consent they gave.',
      bySms: (n: string) => `${n} by SMS`,
      byEmail: (n: string) => `${n} by email`,
      tipOf: (i: number, n: number | undefined) => `sample ${i} of ${n}`,
      tip: (i: number) => `Sample ${i}`,
      checked: (who: string) =>
        `Rule checked: allow-listed fields only, compiled to parameterised SQL. ${who}’s rule never runs as SQL.`,
      json: 'Rule JSON · validated by the backend',
      jsonNote: 'The rule after validation: the one the backend counts with',
      sampleError: 'A sample of the audience could not be drawn just now.',
    },
    funnel: {
      head: 'Where the audience narrows',
      everyone: 'All customers',
      narrowestPre: 'Narrowest step: ',
      narrowestTail: (before: string, after: string) =>
        ` (${before} → ${after})`,
      consentPre: 'Reach narrows again by consent: ',
      sms: (n: string) => `SMS ${n}`,
      email: (n: string) => `Email ${n}`,
      consentTail: (total: string) => ` of the ${total} people who match.`,
    },
    sample: {
      caption: (shown: number, total: string) =>
        `Sample · ${shown} of ${total} · masked`,
      customer: 'Customer',
      district: 'District',
      phone: 'Phone',
      email: 'Email',
      consent: 'Consent',
      noConsent: ' (no consent)',
    },

    // --- the messages
    msg: {
      title: 'Messages',
      saved: 'saved draft',
      streamed: (who: string) => `streamed as ${who} writes`,
      forWhom: (name: string) => `for ${name}`,
      sampleCustomer: 'a sample customer',
      repaired: '· the backend turned a draft down and it was rewritten:',
      mainCopy: 'Main copy',
      mainCopyOf: (lang: string) => `${lang} · main copy`,
      secondLanguage: 'Second language',
      forPeople: (lang: string, n: string, count: number) =>
        `${lang} · for ${n} ${count === 1 ? 'person' : 'people'}`,
      smsHead: (label: string) => `SMS · ${label}`,
      emailHead: (label: string) => `Email · ${label}`,
      subject: 'Subject',
      body: 'Body',
      rejected: 'rejected',
      worstCase: 'Worst case',
      worst: (n: number, limit: number, letters: number | undefined) =>
        `${n} / ${limit} · the longest first name (${letters} letters)`,
      later: 'counted by the backend once the proposal is complete',
      encoding: 'Encoding',
      encodingValue: (enc: string, letters: string, parts: number) =>
        `${enc}${letters} · ${parts} SMS ${parts === 1 ? 'part' : 'parts'}`,
      noSms: 'No SMS in this campaign.',
      noEmail: 'No email in this campaign.',
      subjectWorst: 'Subject, worst case',
      variables: 'Variables',
      allowListed: ' · allow-listed',
      noneYet: 'none yet',
      altRejected:
        'The backend turned this draft down; the copy is being rewritten.',
      streamPre: 'Streamed from the ',
      streamPost:
        ' call as it is written; the whole proposal is validated in the backend once it is complete.',
    },

    // --- the proposal bar
    bar: {
      region: 'Proposal checks',
      checks: 'Checks on the proposal',
      upTo: (n: string) => `Up to ${n} messages`,
      wait: 'Wait for the draft to finish',
      review: 'Review proposal',
    },
    check: {
      schemaOk: 'Schema valid',
      problems: (n: number) =>
        `Draft has ${n} ${n === 1 ? 'problem' : 'problems'}`,
      ruleOk: 'Rule allow-listed',
      noSms: 'No SMS in this campaign',
      noEmail: 'No email in this campaign',
      notRechecked: (what: 'sms' | 'subject') =>
        `${what === 'sms' ? 'SMS' : 'Subject'} length not re-checked`,
      limit: (what: 'sms' | 'subject', limit: number, worst: number) =>
        `${what === 'sms' ? 'SMS' : 'Subject'} ≤ ${limit}${what === 'sms' ? ' for every name' : ''} · worst ${worst}`,
      varsOk: 'Variables known',
      unknownVars: (names: string) => `Unknown variable: ${names}`,
      consent: 'Consent filter on',
      consentChip: 'consent: SMS / email',
    },
    warn: {
      titles: {
        brief_city_not_in_rule: 'The rule may be wider than you asked',
        tiny_audience: 'A very small audience',
        sms_ucs2: 'The SMS goes out as UCS-2',
        sms_multipart: 'The SMS takes several parts',
        no_sms_audience: 'Nobody can get the SMS',
        no_email_audience: 'Nobody can get the email',
        missing_language_copy: 'Some people get the main copy',
        no_rule: 'No audience yet',
        no_copy: 'No message yet',
      } as Record<string, string>,
      fallbackTitle: 'Worth a look',
    },

    // --- issues and failures
    fields: {
      sms_body: 'SMS',
      email_subject: 'Email subject',
      email_body: 'Email body',
      alt_sms_body: 'Alternate SMS',
      alt_email_subject: 'Alternate email subject',
      alt_email_body: 'Alternate email body',
      name: 'Campaign name',
      audience_summary: 'Summary',
      channels: 'Channels',
      language: 'Language',
      rule: 'Audience rule',
    } as Record<string, string>,
    languageRepairs: {
      missing_language_copy:
        'Copy: some of the audience speak a language the copy did not cover',
      primary_language:
        'Copy: the main copy was not in the language most of the audience speaks',
    } as Record<string, string>,
    issue: {
      length: (
        label: string,
        chars: number,
        limit: number,
        longest: number | null,
      ) =>
        `${label} ${chars}/${limit}${longest === null ? '' : ` for the longest first name (${longest} letters)`}`,
      other: (label: string, message: string) => `${label}: ${message}`,
      repairNote: (n: number, why: string, who: string, max: number) =>
        `Draft ${n} didn't pass: ${why}. ${n <= max ? `${who} is repairing it (${n} of ${max}).` : 'No repairs left.'}`,
      repaired: (n: number) =>
        n === 1
          ? 'Repaired once'
          : n === 2
            ? 'Repaired twice'
            : `Repaired ${n} times`,
      draftRung: 'draft 1',
      repairRung: (i: number) => `repair ${i}`,
      cannotFix: 'The proposal could not be made valid.',
      cause: (
        label: string,
        chars: number,
        limit: number,
        longest: number | null,
      ) =>
        `The ${label.toLowerCase().replace(/\bsms\b/, 'SMS')} is ${chars} characters${longest === null ? '' : ` for the longest first name (${longest} letters)`}; the limit is ${limit}.`,
      ladder: (limit: number | undefined, max: number) =>
        `limit ${limit} · worst case, the longest first name · repairs stop at ${max}`,
    },
    tape: {
      draft: (n: number) => `draft ${n}`,
      saved: (v: number) => `saved v${v}`,
      version: (v: number) => `v${v}`,
    },
    notice: {
      keptBrief: 'Your brief is kept. Nothing was saved.',
      draftUnchanged: 'Your draft is unchanged.',
      nothingSaved: 'Nothing was saved.',
      nothingDrafted:
        'Nothing was drafted, nothing was saved, nothing was sent.',
      keptInvalid: (hasSaved: boolean, counted: string | null) =>
        `Nothing was approved or sent${hasSaved ? ', and your saved draft is unchanged' : ''}. Your brief is kept${counted === null ? '.' : `, and so is the audience that was counted: ${counted} people.`}`,
      notSavedBrief: 'Nothing was saved. Your brief is kept.',
      actions: {
        retry: 'Try again',
        editBrief: 'Edit the brief',
        askAgain: 'Ask again',
        retryNow: 'Retry now',
        health: 'Health',
        reload: 'Reload',
        stopIt: 'Stop it',
        newCampaign: 'New campaign',
        edit: {
          sms_body: 'Edit the SMS',
          email_subject: 'Edit the subject',
          email_body: 'Edit the email',
          alt_sms_body: 'Edit the alternate SMS',
          alt_email_subject: 'Edit the alternate subject',
          alt_email_body: 'Edit the alternate email',
        } as Record<string, string>,
      },
      declinedTitle: (who: string, what: 'brief' | 'change' | 'answer') =>
        `${who} declined this ${what}`,
      canceled: 'You stopped it',
      canceledText: (hasSaved: boolean) =>
        `Stopped. Your brief is kept; nothing was saved.${hasSaved ? ' The draft stays at its previous version.' : ''}`,
      invalidTitle: (max: number) =>
        `Proposal still invalid after ${max} repairs`,
      crmTitle: "crm isn't answering",
      crmText: (who: string) =>
        `${who} won't write copy for people it can't count.`,
      crmChecking: 'Checking crm…',
      crmBack: "crm is back. Retry when you're ready.",
      crmDown: 'Checking crm every 5 s. It is still down.',
      llmDown: "The AI service isn't answering",
      llmAuth: 'The AI service rejected our credentials',
      llmAuthText: (message: string) =>
        `${message} The key is ANTHROPIC_API_KEY in .env: check it, restart the api, then try again.`,
      llmRejected: 'The AI service rejected the request',
      limitTitles: {
        timeout: 'That took too long',
        token_budget: 'That needed more AI capacity than one campaign may use',
        turn_budget: "It couldn't finish within its step limit",
        output_limit: 'The answer was cut off',
      } as Record<string, string>,
      limitFallback: 'It hit a limit',
      unclearTitles: {
        no_proposal: 'No proposal came back',
        unexpected_stop: 'It stopped unexpectedly',
        invalid_json: 'The proposal could not be read',
        internal: 'Something went wrong on our side',
      } as Record<string, string>,
      unclearFallback: 'No usable proposal came back',
      notSaved: 'Finished, but not saved',
      replacedLease: 'This run was replaced by a newer one',
      replacedOther: 'The campaign changed while it was working',
      failed: "That didn't work",
      problem: {
        composingTitle: (who: string) =>
          `${who} is already drafting this campaign`,
        composingText:
          'Another tab or run is working on it. Stop it, or wait: this page checks every few seconds and shows the result when it is done.',
        runLimitTitle: 'This campaign has used all its compose runs',
        notDraftTitle: 'This campaign is no longer a draft',
        busyTitle: 'The server is busy drafting for others',
        busyWait: (n: number) => ` Try again in ${n} s.`,
        busyRetry: '',
        conversationExistsTitle: 'This campaign already has a conversation',
        conversationExistsText: (who: string) =>
          `Tell ${who} what to change in the box below.`,
        questionPendingTitle: (who: string) =>
          `${who} is waiting for your answer`,
        questionPendingText: 'Answer its question below to go on.',
        noQuestionTitle: 'There is no question to answer',
        noQuestionText: 'Send a message to change the draft instead.',
        noConversationTitle: 'There is nothing to refine yet',
        noConversationText: 'Write the brief first, then press Draft it.',
        networkTitle: "We couldn't reach the server",
        networkText: 'Check your connection and try again.',
        droppedTitle: 'The connection dropped',
        droppedText:
          'The draft may still finish. This page checks every few seconds; you can also reload it.',
        notFoundTitle: 'This campaign no longer exists',
        notFoundText:
          'It may have been removed. Start a new campaign from your brief.',
        fallbackTitle: "That didn't start",
      },
    },
  },
  {
    askTitle: 'Ne göndermek istiyorsunuz?',
    newCampaign: 'Yeni kampanya',
    campaign: 'Kampanya',
    draftTag: 'taslak',
    stepsLabel: 'Kampanya adımları',
    steps: {
      draft: '1 Oluştur',
      review: '2 İncele',
      approve: '3 Onayla',
      send: '4 Gönder',
    },
    loading: 'Kampanya yükleniyor…',
    you: 'Siz',
    scripted: 'senaryolu',
    announce: (people: string) =>
      `Öneri hazır ve doğrulandı. ${people} kişi eşleşiyor.`,
    askAgain: {
      sms: (limit: number) =>
        `Lütfen SMS metnini kısaltın: en uzun ilk ad için ${limit} karaktere sığmalı.`,
      subject: (limit: number) =>
        `Lütfen e-posta konusunu kısaltın: en uzun ilk ad için ${limit} karaktere sığmalı.`,
      other: 'Lütfen son taslakta yanlış olanı düzeltin.',
    },
    who: { claude: 'Claude', mock: 'Mock LLM', assistant: 'Asistan' },

    brief: {
      yours: "Brief'iniz",
      drafting: 'Taslak hazırlanıyor…',
      draftIt: 'Taslağı hazırla',
      changeToRetry: "Tekrar denemek için brief'i değiştirin.",
      examples: 'Örnekle başlayın',
      empty: 'Kime ve neden ulaşmak istediğinizi tek cümleyle yazın.',
      tooLong: (n: string, max: string) => `Brief ${n} karakter; sınır ${max}.`,
    },
    starters: {
      cart: "Sepet hatırlatma · vaka brief'i",
      loyal: 'Sadık müşterilere teşekkür',
      birthday: 'Doğum günü hediye çeki',
    },
    stopFailed: (why: string) => `Çalışma durdurulamadı: ${why}`,

    convo: {
      title: 'Konuşma',
      tag: 'araç döngüsü',
      asks: 'soruyor',
      mockNote:
        'Taslağı senaryolu bir yedek yazıyor; araçlar, kitle sayımı ve doğrulama gerçektir.',
      slipFoot:
        'her çağrı doğrulanır ve kaydedilir · araçları sunucu çalıştırır',
      ownSummary: (who: string) =>
        `${who} tarafından yazılan özet. Panellerdeki sayıları sunucu sayar.`,
      stop: 'Durdur',
      lostQuestion: (who: string) =>
        `Sayfa yenilenmeden önce ${who} size bir şey sordu ve yanıtı bekliyor. Devam etmek için buradan yanıtlayın.`,
      answer: 'Yanıtınız',
      answerTooLong: (max: string) => `Yanıt ${max} karakterden uzun.`,
      sendAnswer: 'Yanıtı gönder',
      ask: (who: string) => `Değişiklik isteyin · ${who}`,
      placeholder: "Örneğin: SMS'i kısalt",
      requestTooLong: (max: string) => `İstek ${max} karakterden uzun.`,
      send: 'Gönder',
      refineHelp:
        'Değişiklik istekleri ilk taslakla aynı araç döngüsü ve kontrollerden geçer.',
    },

    slip: {
      title: (who: string) =>
        who === 'Asistan' ? 'Yönlendirme fişi' : `${who} · yönlendirme fişi`,
      aside: (calls: number, turn: number, max: number) =>
        `${calls} çağrı · tur ${turn} / en fazla ${max}`,
      counted: (label: string, people: string) => `${label} · ${people} kişi`,
      tools: {
        count_audience: 'Kitleyi say',
        sample_audience: 'Kitleden örnek al',
        find_customer: 'Müşteri ara',
        ask_marketer: 'Pazarlamacıya sor',
        propose_campaign: 'Kampanya öner',
      },
      stamps: {
        valid: 'geçerli',
        rejected: 'reddedildi',
        asked: 'soruldu',
        failed: 'başarısız',
      },
    },
    status: {
      stopping: 'Durduruluyor…',
      starting: 'Başlıyor…',
      count: 'Kitle sayılıyor.',
      sample: 'Kitleden örnek alınıyor.',
      find: 'Bir müşteri aranıyor.',
      ask: 'Size bir soru soruluyor.',
      writing: (who: string, what: 'email' | 'sms' | 'proposal') =>
        `${who} ${{ email: 'e-postayı', sms: "SMS'i", proposal: 'öneriyi' }[what]} yazıyor.`,
      reading: (who: string) => `${who} isteğinizi okuyor.`,
      repairing: (who: string) => `${who} taslağı onarıyor.`,
      next: (who: string) => `${who} sıradaki adım üzerinde çalışıyor.`,
    },

    aud: {
      title: 'Hedef kitle',
      crm: (n: string) => `crm · ${n} müşteri`,
      inWords: 'Kelimelerle: ',
      narrowError: 'Kitlenin nerede daraldığı şu anda sayılamadı.',
      narrowLoading: 'Kitlenin nerede daraldığı sayılıyor…',
      ruleHead:
        'Segment kuralı · düzenlemek için bir koşulu kaldırın, inceleme ekranında açılır',
      ruleLabel: 'Segment kuralı',
      lockedDefault:
        'İzin koşulunu sistem ekler ve her gönderimden hemen önce yeniden kontrol eder.',
      locked: (who: string) =>
        `İzin koşulunu ${who} değil sistem ekler ve her gönderimden hemen önce yeniden kontrol eder. Kaldırılamaz.`,
      without: (n: string) => `Bu koşul olmadan: ${n}`,
      cantCount: 'şu anda sayılamıyor',
      nothingCounted: 'Sayım yapılmadı.',
      counts: (who: string) => `${who} tek kelime yazmadan önce kitleyi sayar.`,
      reach: 'Kanala göre ulaşılabilir',
      consentHelp:
        'Kanal bazında izin. Kimse onay vermediği kanaldan mesaj almaz.',
      languages: 'Diller',
      languagesHelp:
        'Herkese, verdiği izin kapsamında kendi dilinde metin gönderilir.',
      bySms: (n: string) => `${n} SMS ile`,
      byEmail: (n: string) => `${n} e-posta ile`,
      tipOf: (i: number, n: number | undefined) => `örnek ${i} / ${n}`,
      tip: (i: number) => `Örnek ${i}`,
      checked: (who: string) =>
        `Kural kontrol edildi: yalnızca izin verilen alanlar, parametreli SQL'e derlenir. ${who} tarafından yazılan kural hiçbir zaman doğrudan SQL olarak çalışmaz.`,
      json: 'Kural JSON · sunucu tarafından doğrulandı',
      jsonNote: 'Doğrulamadan sonraki kural: sunucunun saydığı kural',
      sampleError: 'Kitleden örnek şu anda çekilemedi.',
    },
    funnel: {
      head: 'Kitle nerede daralıyor',
      everyone: 'Tüm müşteriler',
      narrowestPre: 'En dar adım: ',
      narrowestTail: (before: string, after: string) =>
        ` (${before} → ${after})`,
      consentPre: 'İzinle erişim yeniden daralır: ',
      sms: (n: string) => `SMS ${n}`,
      email: (n: string) => `E-posta ${n}`,
      consentTail: (total: string) => ` · eşleşen ${total} kişi içinde.`,
    },
    sample: {
      caption: (shown: number, total: string) =>
        `Örnek · ${shown} / ${total} · maskeli`,
      customer: 'Müşteri',
      district: 'İlçe',
      phone: 'Telefon',
      email: 'E-posta',
      consent: 'İzin',
      noConsent: ' (izin yok)',
    },

    msg: {
      title: 'Mesajlar',
      saved: 'kayıtlı taslak',
      streamed: (who: string) => `${who} yazdıkça akıyor`,
      forWhom: (name: string) => `${name} için`,
      sampleCustomer: 'örnek bir müşteri',
      repaired: '· sunucu bir taslağı reddetti ve yeniden yazıldı:',
      mainCopy: 'Ana metin',
      mainCopyOf: (lang: string) => `${lang} · ana metin`,
      secondLanguage: 'İkinci dil',
      forPeople: (lang: string, n: string) => `${lang} · ${n} kişi için`,
      smsHead: (label: string) => `SMS · ${label}`,
      emailHead: (label: string) => `E-posta · ${label}`,
      subject: 'Konu',
      body: 'İçerik',
      rejected: 'reddedildi',
      worstCase: 'En kötü durum',
      worst: (n: number, limit: number, letters: number | undefined) =>
        `${n} / ${limit} · en uzun ilk ad (${letters} harf)`,
      later: 'öneri tamamlanınca sunucu sayar',
      encoding: 'Kodlama',
      encodingValue: (enc: string, letters: string, parts: number) =>
        `${enc}${letters} · ${parts} SMS parçası`,
      noSms: 'Bu kampanyada SMS yok.',
      noEmail: 'Bu kampanyada e-posta yok.',
      subjectWorst: 'Konu, en kötü durum',
      variables: 'Değişkenler',
      allowListed: ' · izin verilen listeden',
      noneYet: 'henüz yok',
      altRejected: 'Sunucu bu taslağı reddetti; metin yeniden yazılıyor.',
      streamPre: '',
      streamPost:
        ' çağrısından yazıldıkça akıtılır; öneri tamamlanınca tamamı sunucuda doğrulanır.',
    },

    bar: {
      region: 'Öneri kontrolleri',
      checks: 'Önerinin kontrolleri',
      upTo: (n: string) => `En fazla ${n} mesaj`,
      wait: 'Taslağın bitmesini bekleyin',
      review: 'Öneriyi incele',
    },
    check: {
      schemaOk: 'Şema geçerli',
      problems: (n: number) => `Taslakta ${n} sorun var`,
      ruleOk: 'Kural izin verilen listede',
      noSms: 'Bu kampanyada SMS yok',
      noEmail: 'Bu kampanyada e-posta yok',
      notRechecked: (what: 'sms' | 'subject') =>
        `${what === 'sms' ? 'SMS' : 'Konu'} uzunluğu yeniden kontrol edilmedi`,
      limit: (what: 'sms' | 'subject', limit: number, worst: number) =>
        `${what === 'sms' ? 'SMS' : 'Konu'} ≤ ${limit}${what === 'sms' ? ' her ad için' : ''} · en kötü ${worst}`,
      varsOk: 'Değişkenler tanınıyor',
      unknownVars: (names: string) => `Bilinmeyen değişken: ${names}`,
      consent: 'İzin filtresi açık',
      consentChip: 'izin: SMS / e-posta',
    },
    warn: {
      titles: {
        brief_city_not_in_rule: 'Kural istediğinizden geniş olabilir',
        tiny_audience: 'Çok küçük bir kitle',
        sms_ucs2: 'SMS, UCS-2 olarak gider',
        sms_multipart: 'SMS birkaç parça tutar',
        no_sms_audience: 'Kimse SMS alamaz',
        no_email_audience: 'Kimse e-posta alamaz',
        missing_language_copy: 'Bazı kişilere ana metin gider',
        no_rule: 'Henüz kitle yok',
        no_copy: 'Henüz mesaj yok',
      },
      fallbackTitle: 'Bakmaya değer',
    },

    fields: {
      sms_body: 'SMS',
      email_subject: 'E-posta konusu',
      email_body: 'E-posta içeriği',
      alt_sms_body: 'Alternatif SMS',
      alt_email_subject: 'Alternatif e-posta konusu',
      alt_email_body: 'Alternatif e-posta içeriği',
      name: 'Kampanya adı',
      audience_summary: 'Özet',
      channels: 'Kanallar',
      language: 'Dil',
      rule: 'Kitle kuralı',
    },
    languageRepairs: {
      missing_language_copy:
        'Metin: kitlenin bir kısmı, metnin kapsamadığı bir dil konuşuyor',
      primary_language:
        'Metin: ana metin, kitlenin çoğunluğunun konuştuğu dilde değildi',
    },
    issue: {
      length: (
        label: string,
        chars: number,
        limit: number,
        longest: number | null,
      ) =>
        `${label} ${chars}/${limit}${longest === null ? '' : ` (en uzun ilk ad: ${longest} harf)`}`,
      other: (label: string, message: string) => `${label}: ${message}`,
      repairNote: (n: number, why: string, who: string, max: number) =>
        `${n}. taslak geçmedi: ${why}. ${n <= max ? `${who} onarıyor (${n} / ${max}).` : 'Onarım hakkı kalmadı.'}`,
      repaired: (n: number) =>
        n === 1
          ? 'Bir kez onarıldı'
          : n === 2
            ? 'İki kez onarıldı'
            : `${n} kez onarıldı`,
      draftRung: 'taslak 1',
      repairRung: (i: number) => `onarım ${i}`,
      cannotFix: 'Öneri geçerli hale getirilemedi.',
      cause: (
        label: string,
        chars: number,
        limit: number,
        longest: number | null,
      ) =>
        `${label}: ${chars} karakter${longest === null ? '' : ` (en uzun ilk ad: ${longest} harf)`}; sınır ${limit}.`,
      ladder: (limit: number | undefined, max: number) =>
        `sınır ${limit} · en kötü durum, en uzun ilk ad · en fazla ${max} onarım yapılır`,
    },
    tape: {
      draft: (n: number) => `taslak ${n}`,
      saved: (v: number) => `kayıtlı v${v}`,
      version: (v: number) => `v${v}`,
    },
    notice: {
      keptBrief: "Brief'iniz korundu. Hiçbir şey kaydedilmedi.",
      draftUnchanged: 'Taslağınız değişmedi.',
      nothingSaved: 'Hiçbir şey kaydedilmedi.',
      nothingDrafted:
        'Taslak hazırlanmadı, hiçbir şey kaydedilmedi, hiçbir şey gönderilmedi.',
      keptInvalid: (hasSaved: boolean, counted: string | null) =>
        `Hiçbir şey onaylanmadı veya gönderilmedi${hasSaved ? ', kayıtlı taslağınız da değişmedi' : ''}. Brief'iniz korundu${counted === null ? '.' : `, sayılan kitle de öyle: ${counted} kişi.`}`,
      notSavedBrief: "Hiçbir şey kaydedilmedi. Brief'iniz korundu.",
      actions: {
        retry: 'Tekrar dene',
        editBrief: "Brief'i düzenle",
        askAgain: 'Yeniden iste',
        retryNow: 'Şimdi dene',
        health: 'Sistem durumu',
        reload: 'Yeniden yükle',
        stopIt: 'Durdur',
        newCampaign: 'Yeni kampanya',
        edit: {
          sms_body: "SMS'i düzenle",
          email_subject: 'Konuyu düzenle',
          email_body: 'E-postayı düzenle',
          alt_sms_body: "Alternatif SMS'i düzenle",
          alt_email_subject: 'Alternatif konuyu düzenle',
          alt_email_body: 'Alternatif e-postayı düzenle',
        },
      },
      declinedTitle: (who: string, what: 'brief' | 'change' | 'answer') =>
        `${who} ${{ brief: "bu brief'i", change: 'bu değişikliği', answer: 'bu yanıtı' }[what]} reddetti`,
      canceled: 'Durdurdunuz',
      canceledText: (hasSaved: boolean) =>
        `Durduruldu. Brief'iniz korundu; hiçbir şey kaydedilmedi.${hasSaved ? ' Taslak önceki sürümünde kalır.' : ''}`,
      invalidTitle: (max: number) =>
        `Öneri ${max} onarımdan sonra hâlâ geçersiz`,
      crmTitle: 'crm yanıt vermiyor',
      crmText: (who: string) => `${who}, sayamadığı kişiler için metin yazmaz.`,
      crmChecking: 'crm kontrol ediliyor…',
      crmBack: 'crm geri geldi. Hazır olduğunuzda tekrar deneyin.',
      crmDown: 'crm her 5 saniyede bir kontrol ediliyor. Hâlâ kapalı.',
      llmDown: 'Yapay zekâ hizmeti yanıt vermiyor',
      llmAuth: 'Yapay zekâ hizmeti kimlik bilgilerimizi reddetti',
      llmAuthText: (message: string) =>
        `${message} Anahtar, .env içindeki ANTHROPIC_API_KEY: kontrol edin, api'yi yeniden başlatın ve tekrar deneyin.`,
      llmRejected: 'Yapay zekâ hizmeti isteği reddetti',
      limitTitles: {
        timeout: 'Bu çok uzun sürdü',
        token_budget:
          'Bu, bir kampanyanın kullanabileceğinden fazla yapay zekâ kapasitesi gerektirdi',
        turn_budget: 'Adım sınırı içinde bitiremedi',
        output_limit: 'Yanıt yarıda kesildi',
      },
      limitFallback: 'Bir sınıra takıldı',
      unclearTitles: {
        no_proposal: 'Öneri gelmedi',
        unexpected_stop: 'Beklenmedik biçimde durdu',
        invalid_json: 'Öneri okunamadı',
        internal: 'Bizim tarafta bir şeyler ters gitti',
      },
      unclearFallback: 'Kullanılabilir bir öneri gelmedi',
      notSaved: 'Bitti ama kaydedilmedi',
      replacedLease: 'Bu çalışmanın yerini daha yeni biri aldı',
      replacedOther: 'Kampanya, çalışırken değişti',
      failed: 'Olmadı',
      problem: {
        composingTitle: (who: string) =>
          `${who} bu kampanyayı zaten hazırlıyor`,
        composingText:
          'Başka bir sekme veya çalışma üzerinde çalışıyor. Durdurun ya da bekleyin: bu sayfa birkaç saniyede bir kontrol eder ve bitince sonucu gösterir.',
        runLimitTitle: 'Bu kampanya tüm oluşturma çalıştırmalarını kullandı',
        notDraftTitle: 'Bu kampanya artık taslak değil',
        busyTitle: 'Sunucu başkaları için taslak hazırlamakla meşgul',
        busyWait: (n: number) => ` ${n} sn sonra tekrar deneyin.`,
        busyRetry: ' Birazdan tekrar deneyin.',
        conversationExistsTitle: 'Bu kampanyanın zaten bir konuşması var',
        conversationExistsText: () =>
          'Neyin değişeceğini aşağıdaki kutuya yazın.',
        questionPendingTitle: (who: string) => `${who} yanıtınızı bekliyor`,
        questionPendingText: 'Devam etmek için sorusunu aşağıda yanıtlayın.',
        noQuestionTitle: 'Yanıtlanacak soru yok',
        noQuestionText:
          'Bunun yerine taslağı değiştirmek için bir mesaj gönderin.',
        noConversationTitle: 'Henüz iyileştirilecek bir şey yok',
        noConversationText:
          "Önce brief'i yazın, sonra Taslağı hazırla'ya basın.",
        networkTitle: 'Sunucuya ulaşamadık',
        networkText: 'Bağlantınızı kontrol edip tekrar deneyin.',
        droppedTitle: 'Bağlantı koptu',
        droppedText:
          'Taslak yine de bitebilir. Bu sayfa birkaç saniyede bir kontrol eder; sayfayı yeniden de yükleyebilirsiniz.',
        notFoundTitle: 'Bu kampanya artık yok',
        notFoundText:
          "Kaldırılmış olabilir. Brief'inizden yeni bir kampanya başlatın.",
        fallbackTitle: 'Başlamadı',
      },
    },
  },
)

/** The sentence of a failed run in Turkish, chosen by its code; null when the code or the wording is not known (the server's text is then shown). */
export function serverRunMessage(
  code: string,
  message: string,
  who: string,
): string | null {
  if (locale() !== 'tr') return null
  const llm: Record<string, string> = {
    'The AI service is not reachable right now. Try again in a moment.':
      'Yapay zekâ hizmetine şu anda ulaşılamıyor. Birazdan tekrar deneyin.',
    'The AI service is overloaded right now. Try again in a minute.':
      'Yapay zekâ hizmeti şu anda aşırı yüklü. Bir dakika sonra tekrar deneyin.',
    'The AI service is rate limited right now. Try again in a minute.':
      'Yapay zekâ hizmeti şu anda hız sınırına takıldı. Bir dakika sonra tekrar deneyin.',
    'The AI service returned an error. Try again.':
      'Yapay zekâ hizmeti bir hata döndürdü. Tekrar deneyin.',
  }
  switch (code) {
    case 'declined': {
      const detail = /^Claude declined this request \((.*)\)\.$/s.exec(
        message,
      )?.[1]
      return detail === undefined
        ? `${who} bu isteği reddetti.`
        : `${who} bu isteği reddetti (${detail}).`
    }
    case 'timeout':
      return "Bu çok uzun sürdüğü için durduruldu. Tekrar deneyin veya brief'i kısaltın."
    case 'token_budget':
      return 'Bu istek, bir kampanyanın kullanabileceğinden fazla yapay zekâ kapasitesi gerektirdi. Daha kısa ve basit bir brief deneyin.'
    case 'turn_budget':
      return `${who} adım sınırı içinde bitiremedi. Daha net bir brief ile tekrar deneyin.`
    case 'no_proposal':
      return `${who} bir öneriyle dönmedi. Brief'i başka sözcüklerle yazmayı deneyin.`
    case 'output_limit':
      return `${who} yanıtı iki kez yarıda kesildi. Daha kısa bir brief deneyin.`
    case 'unexpected_stop':
      return `${who} beklenmedik biçimde durdu. Tekrar deneyin.`
    case 'invalid_json':
      return 'Öneri okunamadı. Tekrar deneyin.'
    case 'llm_unavailable':
      return llm[message] ?? null
    case 'llm_auth':
      return 'Yapay zekâ hizmeti kimlik bilgilerimizi reddetti. Bir yöneticiden API anahtarını kontrol etmesini isteyin.'
    case 'llm_invalid_request':
      return 'Yapay zekâ hizmeti isteği reddetti. Bu bizim tarafımızda bir hata; lütfen bildirin.'
    case 'input_too_long':
      return 'Metin 1000 karakterden uzun. Kısaltın.'
    case 'internal':
      return 'Bizim tarafta bir şeyler ters gitti. Tekrar deneyin.'
    case 'persist_failed':
      return `${who} bitirdi ama sonuç kaydedilemedi. Tekrar deneyin.`
    case 'lease_lost':
      return 'Bu çalışmanın yerini daha yeni bir çalışma aldı; sonucu atıldı.'
    case 'not_draft':
      return 'Kampanya çalışma sırasında değiştiği için öneri kaydedilmedi.'
  }
  return null
}

const UCS2_TAIL =
  ": (\\d+) characters per part instead of 160, and it takes (\\d+) part\\(s\\)\\.$"
const WARNING_PATTERNS: ReadonlyArray<
  [code: string, pattern: RegExp, say: (g: string[]) => string]
> = [
  [
    'brief_city_not_in_rule',
    /^The brief mentions (.+), but the audience rule has no city condition, so it reaches customers in every city\.$/,
    ([cities]) =>
      `Brief'te ${cities} geçiyor ama kitle kuralında şehir koşulu yok; bu yüzden her şehirdeki müşterilere ulaşır.`,
  ],
  [
    'tiny_audience',
    /^Only (\d+) people can be reached on the selected channels\.$/,
    ([n]) => `Seçili kanallarda ulaşılabilecek kişi sayısı yalnızca ${n}.`,
  ],
  [
    'sms_ucs2',
    new RegExp(
      `^(\\d+) of the people reached by SMS have a first name with characters outside GSM-7, so their SMS is sent as UCS-2${UCS2_TAIL}`,
    ),
    ([n, per, parts]) =>
      `SMS ile ulaşılan kişilerden ${n} kişinin adında GSM-7 dışı karakterler var; bu kişilerin SMS'i UCS-2 olarak gönderilir: parça başına 160 yerine ${per} karakter, ${parts} parça tutar.`,
  ],
  [
    'sms_ucs2',
    new RegExp(
      `^This audience's first names were not checked for characters outside GSM-7, so the SMS is assumed to go out as UCS-2${UCS2_TAIL}`,
    ),
    ([per, parts]) =>
      `Bu kitlenin ilk adları GSM-7 dışı karakterler için kontrol edilmedi; bu yüzden SMS'in UCS-2 olarak gideceği varsayılıyor: parça başına 160 yerine ${per} karakter, ${parts} parça tutar.`,
  ],
  [
    'sms_ucs2',
    new RegExp(
      `^The SMS has characters outside GSM-7 \\((.*)\\), so it is sent as UCS-2${UCS2_TAIL}`,
    ),
    ([letters, per, parts]) =>
      `SMS metninde GSM-7 dışı karakterler var (${letters}); bu yüzden UCS-2 olarak gönderilir: parça başına 160 yerine ${per} karakter, ${parts} parça tutar.`,
  ],
  [
    'no_sms_audience',
    /^Nobody in this audience has consented to SMS, so the SMS would reach no one\.$/,
    () => 'Bu kitlede kimse SMS iznini vermedi; SMS kimseye ulaşmaz.',
  ],
  [
    'no_email_audience',
    /^Nobody in this audience has consented to email, so the email would reach no one\.$/,
    () => 'Bu kitlede kimse e-posta iznini vermedi; e-posta kimseye ulaşmaz.',
  ],
  [
    'sms_multipart',
    /^This SMS needs (\d+) parts for the recipients with the longest names, and each part is billed\.$/,
    ([n]) =>
      `Bu SMS, en uzun adlı alıcılar için ${n} parça gerektirir ve her parça ücretlendirilir.`,
  ],
  [
    'alt_language_unused',
    /^The copy in "(.+)" is not used: nobody on the selected channels speaks it\.$/,
    ([code]) =>
      `${languageName(code!)} dilindeki metin kullanılmıyor: seçili kanallarda bunu konuşan kimse yok.`,
  ],
  [
    'missing_language_copy',
    /^Customers who speak (.+) have no copy in their language and will get the main copy\.$/,
    ([names]) =>
      `${names!.replace(/Turkish/g, languageName('tr')).replace(/English/g, languageName('en'))} konuşan müşterilerin kendi dilinde metni yok; ana metni alacaklar.`,
  ],
]

/** A warning's sentence in Turkish, chosen by its code with the server's numbers read out of the English; null when the wording is not one this build knows. */
export function serverWarningText(
  code: string,
  message: string,
): string | null {
  if (locale() !== 'tr') return null
  for (const [c, pattern, say] of WARNING_PATTERNS) {
    if (c !== code) continue
    const found = pattern.exec(message)
    if (found) return say(found.slice(1))
  }
  return null
}

/** The sentence of a refused compose in Turkish, chosen by its code; null in English, where the server's detail is shown. */
export function serverProblemText(code: string): string | null {
  if (locale() !== 'tr') return null
  switch (code) {
    case 'run_limit':
      return 'Bu kampanya oluşturma çalıştırma sınırına ulaştı; yeni bir kampanya başlatın.'
    case 'not_draft':
      return 'Yalnızca taslak olan bir kampanya için metin oluşturulabilir.'
    case 'busy':
      return 'Bu sunucuda çok sayıda taslak hazırlanıyor.'
    case 'shutting_down':
      return 'Sunucu kapanıyor.'
  }
  return null
}
