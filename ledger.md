# ledger.md — proje bilgi ve deneyim kaydı

Bu dosya projenin çalışma belleğidir: ne bildiğimiz, ne öğrendiğimiz ve neyin hâlâ açık olduğu. Her oturumun başında okunur, her görevin sonunda güncellenir.

Kurallar:
- Her kayıt tarihlidir (YYYY-MM-DD).
- Dış kaynaklı bilgiler kaynağıyla birlikte verilir.
- Günlük kayıtları en yeniden eskiye sıralanır.
- Onaylanmış kararlar `DECISIONS.md` dosyasında tutulur. Bu dosya yalnızca onlara atıf yapar.

---

## Durum

| | |
|---|---|
| **Aşama** | 2: entegrasyon + frontend. Backend çekirdeği tamamlandı; planlar `docs/plan/backend-plan.md` ve `docs/plan/frontend-plan.md` içinde |
| **Tamamlanan** | T1, T2, T3a, T3b, T4a, T4c, T5a, T4b, T5b, T6a, T6c, T6d, T7a, T7b, T8a, T8b, T8c, T3c, T6b-1, T9a-1, T9a-2, T9a-3, T9a-4, T7c, T6b-2, FE1, T10a, FE2a, T10b, T13, FE2b, T9b, FE2c, FE3b, T14, T15, FE4, FE5, T16, T17, FE6, FE8, FE7, T12a-harness, T18, T12a-2, T12a-3, T12b, FE3a (birleştirildi; tüm test paketi + lint yeşil, 2026-11-28) |
| **Devam eden** | Türkçe arayüz (D-027) tamamlandı. 2 numaralı dağıtım testi. Ardından: README'nin son hâli, ai-sessions (kullanıcının `/export` çıktıları + temizleme), `make smoke-clean`, push (kullanıcının onayı gerekir) |
| **Kapılar** | B: D-015 composer, D-016 müşteri koşulu, D-017 demo girişi, D-019 frontend yığını, D-020 deneme kaydı, D-021 UAT ertelendi, D-022 S1 koruması + devre kesici. A: D-018 mock'lar eklemelerle onaylandı. Tümü 2026-11-27 |
| **Beklenen** | Şu an kullanıcıdan beklenen bir şey yok |
| **Sıradaki** | T10a → T10b (çalıştırılabilir demo) · FE1 → FE2 → FE3…FE8 · T13 içgörüler · T9b Anthropic · T11 UAT · en son T12 yük/stres/kaos |

---

## Gereksinim durumu

Kimlikler ve tam ifadeler `rules.md` §1'dedir; tek doğruluk kaynağı odur. Bir maddeyi ancak bir test kanıtladığında işaretleyin.

| Grup | Kimlikler | Durum |
|---|---|---|
| Kullanıcı akışı | F1 F2 F3 F4 F5 F6 | başlanmadı |
| İşlevsel | A1 A2 C1 C2 S1 S2 T1 | başlanmadı |
| Yapay zekâ | AI1 AI2 | başlanmadı |
| Kaynaklar | RS1 RS2 RS3 | başlanmadı |
| Teslim kalemleri | DL1 DL2 DL3 DL4 DL5 DL6 | DL5 başladı (`DECISIONS.md`) |
| Ek özellikler | B1 B2 B3 B4 | başlanmadı (yalnızca çekirdekten sonra) |
| Kullanıcının kendi gereksinimleri | U1–U9 | U2, U3, U9 yerinde (kurallar, araştırma) |

**Örnek brief:** "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

Yani: son 30 günde sepetine ürün ekleyip satın alma yapmayan İstanbul'daki kullanıcılar; %30 indirim hatırlatması gönderilecek; samimi ama kısa. Dolayısıyla seed verisinde şunlar gerekir:
- her kullanıcı için bir şehir
- zaman damgalı olaylar: `cart_add`, `purchase`
- kanal bazında izin bayrakları

---

## Ortam

Kontrol tarihi 2026-11-22.

- **Ana makine:** Apple Silicon (arm64) üzerinde macOS 26.6.2, Homebrew 6.0.21.
- **Docker:**
  - Docker Desktop kurulu, ancak **daemon çalışmıyordu**.
  - CLI 20.10.23 ve Compose v2.15.1, ikisi de 2023 başından. Bu Compose sürümünde daha yeni özellikler (ör. `include`, `develop.watch`) yok.
  - Ya Docker Desktop yükseltilmeli ya da v2.15 özellikleriyle sınırlı kalınmalı. Projeyi çalıştıran biri büyük olasılıkla güncel bir Docker kullanacaktır.
- **Go:** 1.27.4, 2026-11-25'te brew ile kuruldu. golangci-lint 2.15.0 da kurulu (brew).
- **Node:** 22.14.0, npm 10.9.2.
- **Git:** `git init` 2026-11-25'te yapıldı. **Yerel commit'lere 2026-11-27'de izin verildi (ayrı bir onay olmadan asla push yapılmaz).** Başlangıç commit'i `377ee14`, T8c'ye kadar gözden geçirilen her şeyi içerir. GitHub CLI `arda-canli` olarak oturum açmış durumda.
  - Bundan sonra her görev, scratchpad altında `task/<id>` dalındaki kendi git worktree'sinde çalışır. Orkestratör `git diff main...task/<id>` çıktısını inceler, kapı kontrollerini yeniden çalıştırır ve `main`'e birleştirir (fast-forward olmadan); her birleştirmede gözden geçirilmiş tek bir görev.
- **Docker:** 2026-11-25'te başlatıldı; motor hâlâ 20.10.23 / Compose v2.15.1 (healthcheck'lerde `start_interval` yok). 2026-11-27'de `docker pull` yeniden çalıştı (node, nginx).
- **Go modül önbelleği tuzağı (2026-11-25):** `GOPATH` `~/Documents/goworkspace` ve `~/Documents` iCloud Drive ile eşitleniyor (bir file-provider alanı). Araçlar aralıklı olarak takılıyor: `go list`, `golangci-lint` ve `go test -cover` okuma sistem çağrılarında bloklanıyor.
  - Geçici çözüm: her oturum ve alt ajan `GOMODCACHE`'i oturumun scratchpad'ine (`<scratchpad>/gomodcache`) export eder. Bu şekilde lint yaklaşık 4 sn'de çalışır.
  - Kalıcı çözüm: kullanıcının kararı, ör. `go env -w GOMODCACHE=$HOME/.cache/go-mod`.

---

## Alan bilgisi

Her bilgi bir tarih ve kaynak taşır.

Tam karşılaştırma ve kaynakları `docs/research/01-messaging-providers.md` içindedir (2026-11-22). İleride en çok işe yarayacak bilgiler:

**Türkiye SMS**
- +90'a giden uluslararası rotalar yalnızca önceden kayıtlı alfanümerik gönderici kimliklerini taşır ve kayıt için şirket belgeleri gerekir.
- Twilio'nun TR kılavuzu, kayıtsız göndericileri 2026-11-18'den itibaren engeller.
- 2026-04-01'den beri (BTK) gönderici kimlikleri 3–11 karakterdir ve yalnızca rakamdan oluşamaz; URL içeren yurt dışı kaynaklı A2P SMS'ler taşınmaz.
- Bir bireyin kendi metnimizi bir +90 telefona ücretsiz ulaştırmasının tek yolu, bir Android gateway uygulaması üzerinden kendi SIM kartını kullanmaktır.
- **iletiMerkezi'nin ücretsiz `APITEST` göndericisi sabit bir test metni gönderir**; bizim içeriğimizi değil ve yalnızca hesabın kendi telefonuna.

**SMS kodlaması**
- GSM-7'de bir SMS'e 160 karakter sığar (parça başına 153). UCS-2'de 70 (parça başına 67).
- ç, ğ, Ğ, ı, İ, ş, Ş GSM-7'de yoktur. Bunlardan herhangi biri tüm SMS'i UCS-2 yapar.
- Türk operatörleri 5 karakteri ayırır; bu yüzden etkin sınırlar 155 (GSM-7) ve 65'tir (UCS-2).
- Bunu yapan bakımı süren bir Go kütüphanesi yok (`warthog618/sms` arşivlenmiş). Gerekirse kendi küçük sayacımızı yazarız.

**İYS** (6563 sayılı Kanun ve yönetmeliği)
- Ticari iletiler, İYS'ye kaydedilmiş önceden alınmış izin gerektirir ve bir platform gönderime başlamadan önce izni kontrol etmelidir.
- Her iletide aynı kanaldan ücretsiz bir izin geri çekme (ret) imkânı bulunmalı ve bu talep 3 iş günü içinde uygulanmalıdır.
- Yalnızca işlemsel bildirimler muaftır.
- Tasarıma etkisi: izin yalnızca onay anında değil, gönderimden hemen önce de yeniden kontrol edilir.

**Toplu e-posta gönderici kuralları**
- Gmail (≈5 bin/gün): SPF, DKIM ve hizalı DMARC; RFC 8058 tek tıkla abonelikten çıkma; spam oranı %0,10'un altında.
- Outlook.com (> 5 bin/gün): 2025-05-05'ten beri SPF/DKIM/DMARC'ın geçmesi zorunlu.
- `List-Unsubscribe` ve `List-Unsubscribe-Post` başlıkları ilk günden eklenmeli.

**Sağlayıcılar kısıtlamayı (throttling) farklı biçimlerde bildirir**

| Sağlayıcı | Sinyal |
|---|---|
| Resend, Netgsm, Bird | 429 + `Retry-After` |
| Twilio | `20429` koduyla 429; `Retry-After` yalnızca "varsa" |
| Mailgun | Unix milisaniyesi cinsinden `X-RateLimit-Reset` |
| Vonage SMS API | gövde içinde durum `"1"` |
| AWS | HTTP **400** `ThrottlingException` |

Adaptörler bunları normalleştirmelidir; mock'umuz da bunlardan birkaçını sınamalıdır.

**Idempotency**
- Yalnızca Resend (`Idempotency-Key`, 24 sa), Telnyx ve Bird gerçek bir idempotency anahtarına sahip; Brevo'da gövdede kısa TTL'li bir anahtar var.
- Diğer herkes için kendi tekilleştirmemiz (dedupe) gerekir.
- Gelen teslim raporlarının doğru mesajla eşleştirilebilmesi için gönderim anında sağlayıcının mesaj kimliği saklanmalıdır.

**Araçlar**
- Mailpit'in webhook'u varsayılan olarak saniyede 1 çağrıya izin verir (fazlası düşürülür); `MP_WEBHOOK_LIMIT=0` ayarlanmalı.
- Mailpit varsayılan olarak 500 mesaj tutar (`MP_MAX_MESSAGES`) ve kaos özelliği yalnızca SMTP hataları enjekte eder.
- LocalStack 2026.03.0'dan beri bir auth token istiyor; bu yüzden çevrimdışı bir compose için uygun değil.

**Ücretsiz katmanlar** (2026-11-22'de doğrulandı)
- Resend: günde 100 ve ayda 3.000; alan adı olmadan yalnızca kendi hesabınızın gelen kutusuna gönderir.
- SendGrid: ücretsiz plan Mayıs 2025'te kaldırıldı (artık 60 günlük deneme).
- SES: ücretsiz katman yok. Sandbox yalnızca doğrulanmış alıcılara gönderir, günde 200.

---

## Claude API notları

Kaynak: `claude-api` skill'i, model tablosu 2026-10-06'da önbelleğe alınmış. Kod yazmadan önce skill'e karşı yeniden kontrol edin (kurallar §7).

- **Go SDK:** `github.com/anthropics/anthropic-sdk-go`. Go'da beta bir Tool Runner da var (`client.Beta.Messages.NewToolRunner`), ancak döngü bizim (kurallar §7).
- **Varsayılan model `claude-opus-5-5`** (MTok başına $4 / $20):
  - Thinking kapatılamaz.
  - Effort varsayılanı **`medium`**; bu yüzden açıkça ayarlanmalı.
  - Zorunlu `tool_choice` (`any`/`tool`) **400** döndürür. `auto` ile `strict: true` araçlar ya da structured outputs kullanılmalı.
  - Assistant prefill desteklenmiyor.
  - `stop_reason: "refusal"` (`stop_details` ile) ele alınmalı. Sunucu tarafında `fallbacks` seçeneği var (beta).
- **Structured outputs:** `output_config.format` kullanılmalı; eski `output_format` kullanımdan kaldırıldı. Strict araçlar `strict: true` ile birlikte şemada `additionalProperties: false` ve `required` ister.
- **İstemci araçlarıyla streaming:** her araçta `eager_input_streaming: true` ayarlanmalı. Kısmi ve nihai araç girdisi bizim tarafımızda doğrulanmalı.
- **SDK yeniden denemeleri:** 408/409/429/5xx varsayılan olarak iki kez yeniden denenir. Zaman aşımları `option.WithRequestTimeout` ile yapılandırılır.

---

## Açık sorular

- **Q2 (tasarım):** Yapılandırılmış içeriği arayüze nasıl stream edip yine de doğrularız? Danışmanın önerisi: `eager_input_streaming: true` ile strict bir `propose_campaign` aracı; girdisi arayüze stream edilir, ardından nihai JSON Go'da doğrulanır. Geliştirmeden önce `claude-api` skill'ine karşı doğrulanmalı.
- **Q3 (tasarım):** "SMS ≤ 160 karakter" karakter olarak mı, GSM-7 septet olarak mı sayılır? Türkçe ş, ğ ve ı harfleri GSM-7'de yok. Mevcut plan: gereksinimdeki gibi 160 karakteri zorunlu tutmak; kodlamayı ve segment sayısını ek bilgi olarak göstermek.
- **Q4 (kullanıcı, sonra):** UAT allowlist'ine hangi gelen kutusu girecek? Alan adı olmadan Resend zaten yalnızca Resend hesap sahibinin adresine teslim edebilir.
- **Çözüldü (2026-11-22):**
  - Alan adı: şimdilik yok (Resend'in kendi gelen kutusu modu).
  - UAT SMS: mock olarak kalıyor; bu yüzden Android gateway gerekmiyor.

---

## Dersler ve deneyimler

- **2026-11-22: Araştırma ajanları titiz ama yavaş.** Üç geniş araştırma istemi 64, 72 ve 109 dakika ve toplamda yaklaşık 1,27M alt ajan token'ı sürdü.
  - Bir dahaki sefere: daha dar kapsamlar (ajan başına daha az sağlayıcı) ve bölüm başına kelime sınırı.
- **2026-11-22: Nokta kontrolleri işe yarıyor.** Karar açısından kritik altı iddianın tamamı doğru çıktı, ancak önemli bir nokta gözden kaçmıştı: iletiMerkezi'nin ücretsiz göndericisi bizim metnimizi değil, *sabit* bir test metnini teslim ediyor.
  - Ders: bir önerinin dayandığı her şey için ajana yalnızca özelliğin adını değil, son kullanıcının gerçekte *ne aldığını veya gördüğünü* sorun.
- **2026-11-22: Tasarlamadan önce kullanıcının zihinsel modelini doğrulayın.** Twilio ve Resend API'lerini kopyalayan ayrı bir sahte sağlayıcı sunucusu önermiştim. Kullanıcı başka bir şey kastediyordu: her biri bir mock modu ve bir prod modu olan kendi SMS ve e-posta servislerimiz.
  - Ders: bir seçenek etiketi bir sağlayıcının adını taşıdığında ("Twilio + Resend"), onu *kullanacak* mıyız yoksa *taklit* mi edeceğiz, açıkça yazın.
- **2026-11-22: Danışman topolojide hakkını veriyor.** Fable incelemesi 2 dakika sürdü ve tasarımı değiştirdi: ayrı bir broker ile outbox relay yerine River, beş yerine üç binary ve batch endpoint'i yok.
  - Önerilerinden ikisi kullanıcının açık gereksinimleriyle çelişiyordu (müşteri arama aracını kaldırmak, Twilio sürücüsünü kaldırmak). Bunlar sessizce benimsenmek yerine kullanıcıya götürüldü.
- **2026-11-25: Danışmanın ikinci geçişi plandaki zevk meselelerini değil, gerçek kusurları yakaladı.** 5,5 dakika sürdü. Bulgular:
  - Pacer, daha sonra izin nedeniyle atlanacak mesajlar için slot harcayacaktı.
  - Bir 429'dan önce ayrılmış slotlar, duraklatılmış bir sağlayıcıya ateşlenecekti.
  - Mutlak bir DB zaman damgasına kadar uyumak, saat kayması altında bozulacaktı.
  - River tabanlı mock yaşam döngüsü job'ları, test edilen sistemin yazma yükünü ikiye katlayacaktı.
  - Rastgele 429'larla "100/sn'de ±%2" tutturulamayacak bir doğrulamaydı.
  - "Benzersiz bir index mükerrer olmadığını kanıtlar" ifadesi gönderici hakkında hiçbir şey kanıtlamaz.

  Tümü benimsendi (plan 2026-11-25'te revize edildi). Ders: danışmana özellikle *şüpheci bir değerlendiricinin neyi reddedeceğini* sorun.
- **2026-11-22: Kural yerinde kalıyor.** Araştırma, her bilgi için zorunlu bir kaynak URL'si ve geri kalanlar için UNVERIFIED işaretiyle Sonnet alt ajanlarına verilir. Orkestratör, bir kararın dayandığı bilgileri yeniden kontrol eder ve kontrolleri bir doğrulama kaydına yazar.

---

## Günlük

- **2026-11-28 — Demo hesabı Zeynep; demo girişi önceden doldurulmuş geliyor (D-029).**
  - **DM1a (Go):** `DEMO_SIGNIN_PREFILL` arkasında `GET /v1/session/demo` (compose varsayılanı true; kapalıyken 404; `no-store`; log satırı yok; `APP_ENV=uat` ile reddedilir). Compose ve `.env.example` içinde varsayılanlar `zeynep` / `Zeynep K.`; smoke testi endpoint'i nginx üzerinden doğruluyor. Yerel `.env`'deki iki demo adı satırı da güncellendi.
  - **DM1b (web):** giriş sayfası bir kez sorar, iki alanı yalnızca boşken doldurur, "Demo hesabı sizin için dolduruldu." gösterir ve odağı butona verir; landing'deki örnek pazarlamacı ve alıcı Zeynep (SMS 116→118, konu 48→50; en kötü durum 121 değişmedi).
  - **Ana checkout'ta bulunan marka öğeleri** (BrandMark, favicon'lar, OG görseli, manifest; bu oturumun işi değil): kullanıcının isteği üzerine bulunduğu hâliyle commit'lendi (`b9175e3`), birleştirmeler bunun üzerine yapıldı. Kapı kontrolleri bununla yeşil.
  - **Olay (benim hatam):** DM1a'nın brief'i "`make test` çalıştır" diyordu; bir worktree'de `make test` → `web/scripts/npm.sh` → `node_modules` symlink'i üzerinden `npm ci` çalıştı ve bu, main'deki kurulumu boşalttı. `npm ci` ile geri yüklendi; **`npm.sh` artık `node_modules` bir symlink olduğunda kurulumu atlıyor** (daha yeni bir lockfile ile test edildi). Ders: bir bağımlılık ağacını symlink ile paylaşan bir worktree, onu yeniden kuran bir hedefi asla çalıştırmamalı; bunu her brief'te belirtin ve aracın reddetmesini sağlayın.
  - **main üzerinde doğrulandı (çıkış kodları):** `make test` 0 (Go `-race` + 3.308 web), `make lint` 0, smoke vet 0, compose config 0. Gerçek yığın: endpoint `no-store` ile zeynep döndürüyor; yeni bir tarayıcı girişi dolu açıyor, tek tıkla Zeynep K. olarak oturum açılıyor; Onay sayfası "Zeynep K." olarak imzalıyor; hiçbir landing sahnesinde "Elif" yok.

- **2026-11-28 — Tipografi ve landing'deki adlar (D-028, Gate A).** Kullanıcı: italik serif ve display yazı tipi "AI slop" gibi duruyor; landing'deki `{{first_name}}` çipleri bir ziyaretçiye anlamsız geliyor.
  - **Gate A:** üç yön içeren bir örnek (specimen) mock (`docs/design/type-v3/`, artifact https://claude.ai/artifact/3Unk2J7N6FBoRCUZSN4wFd). Kullanıcı A'yı (Newsreader + Hanken Grotesk, Plex Mono korundu) ve tek bir **statik** işaretli adı seçti.
  - **TY1:** yeni yazı tipleri alt küme bazında kendi sunucumuzda barındırılıyor (`styles/faces.css`, latin + latin-ext); tüm italikler ve `font-stretch` kaldırıldı; pazarlamacının sesi, bir sinyal çizgisiyle dik serif. Bricolage, Instrument Sans ve Instrument Serif kaldırıldı.
  - **LN1:** `DpTape` üzerinde isteğe bağlı bir `names` prop'u (değer `<mark class="dp-name">` içinde; uygulama kendi token'larını korur); landing'in giriş paragrafı, kontrol listesi, onay satırı ve bir alt yazı bunu kelimelerle ifade ediyor.
  - **Ekran görüntülerinden orkestratör düzeltmeleri:** landing hero'su beş satırdı (sıkıştırılmış yazı tipine göre boyutlanmıştı) → üç; mono bir üst başlık ile noktalı İ içeren serif bir başlık arasına boşluk; Canlı durum çipleri ("teslim edilemedi") kesilmek yerine satır kaydırıyor; ilk ad için tek bir Türkçe kelime ("ad").
  - **main üzerinde doğrulandı (çıkış kodları):** web-test 0 (3.295), lint 0, tip kontrolü 0, build 0; landing sahnelerinin ve her uygulama ekranının ekran görüntüleri.

- **2026-11-28 — Arayüz varsayılan olarak Türkçe, İngilizce bir anahtarla (D-027).** Kullanıcı isteği: "make the UI in Turkish… a language option, default Turkish, English with a switch. Implement, validate and commit."
  - **Plan:** `docs/plan/i18n-plan.md` (çekirdek API, Türkçe kuralları, bir sözlük, dosya sahipliği); spec'ler `docs/plan/tasks/I18N-1-foundation.md`, `I18N-areas.md`.
  - **I18N-1 (temel):** yeni bağımlılık olmadan tipli bir `defineMessages(en, tr)` çekirdeği, `TR | EN` anahtarı (kabuk, giriş, landing), yerel ayara duyarlı sayılar ve tarihler, Türkçe kabuk, ds bileşenleri ve sunucu problem kodları. `src/test/setup.ts` mevcut her testi `en` ile çalıştırır; `englishLeftovers`, render edilmiş Türkçe içindeki İngilizceyi işaretler.
  - **Paralel worktree'lerde I18N-2…7:** Kampanyalar+Sağlık, Oluştur, İncele+Onayla, Canlı+Mesaj+Rapor, Landing, motion modülü etiketleri. Sunucu cümleleri `code` üzerinden çevrilir; yedek olarak sunucunun metni kullanılır.
  - **Orkestratör inceleme düzeltmeleri (önce test):**
    - yönlendirme fişi için tek bir kelime ("Yönlendirme fişi")
    - kaydedilmiş bir taslağın UCS-2 uyarısı (draft.go'nun cümlesi) Oluştur ekranında İngilizce kalıyordu; artık İncele'nin çevirmenine düşüyor
    - bant yuvası `email` diyordu → "E-posta"
    - CSS ile çizilen "stamp" alt yazısı → "mühür"
    - "İmzalar imzalamaz" → "İmzalanır imzalanmaz"
    - landing'deki garantiler log satırı İngilizce'de kaymıştı; geri yüklendi
  - **Doğrulama:**
    - Web testleri 2.886 → 3.282, önceden var olan her doğrulama değişmeden; lint, tip kontrolü ve build 0 ile çıkıyor.
    - 12 ekranın headless Chrome CDP ile gezilmesi (oturum açık): `tr`'de İngilizce taraması yüzlerce satırdan yalnızca veriye indi (İngilizce alternatif metin, bir SQL örneği, bir kabuk komutu); `en`'de her ekranın metni, anahtar ve zamanlama verisi dışında i18n öncesi arayüzle aynı. Yeni bir profil Türkçe açılıyor.
  - **Dersler:**
    - CSS `attr()` ile çizilen etiketler metin tabanlı testlere ve taramalara görünmez: `data-label=` için grep yapın ve ekran görüntülerine bakın.
    - İngilizce metnin özgün arayüzle gerçek tarayıcıda karşılaştırılması, hiçbir birim testinin doğrulamadığı bir kaymayı yakaladı.
    - İki sunucu "aynı" uyarıyı farklı kelimelerle yazıyordu (composer ve kampanya api'si); yalnızca bir cümle kalıbına bağlanan bir çeviri diğerini kaçırdı.
  - **Yapılmadı (README):** kural doğrulama hataları, `failure_reason` ve bilinmeyen kodlar İngilizce kalıyor; geliştirici galerisi İngilizce.

- **2026-11-28 — Bir okuyucu simülasyonu ve gereksinim denetimi; ek özellikler B1, B3 ve B4 onaylandı, B2 atlandı; iş odaklı bir arayüz yeniden tasarımı başladı.**
  - **Gereksinim denetimi** (Sonnet, statik, yüzeysel: 6 araç çağrısı): tüm çekirdek gereksinimler karşılanıyor. Engelleyici maddeler: git remote yok (DL1); `ai-sessions/` yok (DL6); demo verisi sıfırlanmamış; README ek özellikler hakkında hiçbir şey söylemiyor.
  - **Temiz bir klondan, `.env` olmadan dağıtım testi** (Sonnet, yalnızca README ve compose, ayrı bir compose projesiyle):
    - Soğuk build OOM olmadan 2dk16sn sürdü ve yığın 25 sn sonra tamamen sağlıklıydı.
    - Örnek brief API üzerinden tamamlandı durumuna kadar ilerledi: 1.148 kitle, 0 mükerrer, en yoğun saniye 95.
    - Yeniden başlatmada seed idempotent kaldı.
    - Bulgular:
      1. test DB portu 55432 sabit kodlanmış (bizimkiyle çakıştı, bu yüzden klondan `make test` çalıştırılmadı)
      2. `make test-unit` DB olmadan 2 ile çıkıyor
      3. README, `make test`'in ana makinede neye ihtiyaç duyduğunu listelemiyor
      4. `localhost:3000/metrics` SPA'yı 200 ile döndürüyor
      5. API veya arayüz için adım adım bir anlatım yok
  - **Süreç notu:** dağıtım testi için demo yığınının durdurulması gerekti (sabit proje adı, port ve alt ağ). Volume'u korundu ve yığın sonrasında yeniden başlatıldı.
  - **Kullanıcı, ek özellikler için Gate B:**
    - B1 "onay anında zamanla" (gönderim anında güncel kitle ve izin)
    - B3 "alıcı diline göre metin" (tr + en, birincil dile geri düşme)
    - B2 atlandı
    - B4 CI, T19 ile birlikte
  - **Devam eden:**
    - T19: beş düzeltme + `.github/workflows/ci.yml`
    - UX2 (Opus): iş odaklı arayüz araştırması + yeni uygulama mock'ları (Gate A), landing sayfası hariç
    - danışmanın B1/B3 tasarım taslağını incelemesi
  - **Düzeltmelerden sonra:** temiz bir klondan ikinci bir dağıtım testi.
  - **Aynı gün birleştirilenler:**
    - **T19:** beş düzeltme + CI (B4). `make test`, DB olmadan `make test-unit` ve lint'in hepsi 0 ile çıkıyor. Smoke doğrulaması ve CI çalıştırması doğrulanmadı: `make smoke` demo yığınını yeniden oluştururdu ve remote yok.
    - **T21a:** CRM sayımı `GROUPING SETS` ile `languages` alanını kazanıyor; böylece dil satırlarının toplamı genel toplamlara eşit. 5 bin için süre değişmedi; **100 bin ölçülmedi** (yük 30'da statement timeout'a takıldı); sakin bir ana makinede yeniden ölçülmeli.
    - **T20 (B1 backend):**
      - Danışman taslağımda 9 gerçek kusur buldu (kodda ve River kaynağında doğrulandı). Hepsi D-023'te.
      - Benim incelemem bir tane daha buldu, önce test yazılarak düzeltildi: diğer kanal terfi ettikten sonra sayımı kalıcı olarak başarısız olan bir kanal, kampanyayı sonsuza dek `approving` durumunda bırakacaktı.
  - **Bir yük kaynaklı kararsız test düzeltildi (orkestratör, yalnızca test):** `TestRun_WorkerRoleMaterialisesAndSendsThroughItsServices` tam olarak 1 SMS pacer slotu bekliyordu. D-022 koruması geç kalmış bir slotu meşru olarak yeniden alıyor; bu yüzden artık ≥1 doğruluyor.
  - **Ana makine:** yük ortalaması boştayken bile ~30'da kalıyor (Docker VM, StorageManagement, Chrome); bu yüzden demo yığınının 3 sn'lik healthcheck'leri zaman aşımına uğruyor (hizmet verirken "unhealthy").
  - **UX2 mock'ları:** UX2 worktree'sinde, `docs/design/v2/` + `docs/research/02-business-ui.md`. Gate A bekleniyor.
  - **Devam eden:** T21b-1 (dil depolama + yardımcılar). Sıradaki: T22 (composer) ∥ T21b-2 (PATCH/approve/materialise/sender/stats).
  - **B3 backend birleştirildi:**
    - T21b-1: depolama + `CopyFor`/`UncoveredLanguages`/`ValidateAlt`.
    - T21b-2: PATCH'te üç durumlu alternatif metin, onay, materialise koruması, dile göre gönderici, dile göre istatistikler, dile göre örnek önizleme. Orkestratör önizleme testini mutasyonla kontrol etti.
    - T22: dört düz `alt_*` alanı, prompt v2, demo LLM, refine bağlamında alternatif düzenlemeler.
  - **Canlı değerlendirme bir kuralı belirledi.** İlk çalıştırma 3/5'ti: İngilizce brief'lerde Haiku birincil metni Türkçe yaptı; bu da kullanıcının "tr'ye geri düşer" ifadesiyle örtüşüyor. D-024 değiştirildi (metin dilleri kitleyi izler; `primary_language` sorunu). Yeniden çalıştırma **5/5** oldu, her hijyen kontrolü tamam (`docs/evals/2026-11-28-haiku-5-5-languages.txt`).
  - **Strict grammar:** 4 ek alanla propose hâlâ sığıyor.
  - **Cassette** yeniden kaydedildi (2 tur). Eski bir `cassette-turn-3.sse` elle silinmek zorunda kalındı, çünkü kaydedici eski turları kaldırmıyor (küçük bir takip işi).
  - **Yük altında bir kez görüldü:** `TestWalkingSkeleton` ("the reconciler had to recover messages"). Callback'ler reconciler'dan sonra geldi; yeniden çalıştırmada hem dalda hem main'de 2/2.
  - **Açık:** `GET …/proposal` (Claude'un taslağına sıfırla) henüz alternatif alanları döndürmüyor; FE görevine gidiyor.
  - **Gate A (D-026):** kullanıcı mevcut arayüzü korudu. v2 mock'ları ve araştırma kayıt olarak saklanıyor. "System" adı "Health" olarak değiştirildi. Eklemeler: yalnızca ulaşılan kişi sayısı + tahmini ve gerçekleşen.
  - **T23 birleştirildi:**
    - istatistiklerde `people` (farklı hedeflenen/gönderilen/teslim edilen; 100 bin üzerinde 65 ms)
    - `scheduled_audience`
    - `/proposal` alternatif alanları döndürüyor (yukarıdaki açık maddeyi kapatır)
    - kaydedici eski cassette turlarını kaldırıyor
  - **FE9 birleştirildi (zamanlama arayüzü + Health):**
    - 2.766 web testi; 33 elle üretilmiş mutanttan 28'i öldürüldü, geri kalanı eşdeğer veya gereksiz
    - gerçek yığın: bir zamanlama kendiliğinden başladı ve 0 mükerrerle tamamlandı; bir iptal taslağa döndürdü
    - liste özetinde `version` yok; bu yüzden iptal önce kampanyayı okuyor (iki istek; kabul edildi)
  - **FE10 birleştirildi (dil arayüzü + kişiler + tahmin):**
    - 2.886 web testi; 23/23 mutant öldürüldü
    - Haiku ile gerçek yığın: dağılım 1.041 tr / 105 en; İngilizce konuşan kişi İngilizce metni önizledi; rapor 1.045 kişi ve toplamı kanal toplamlarına eşit bir dil dağılımı gösterdi
    - Küçük not: ana SMS sayacı, İngilizce metni alsa bile önizlenen kişiyi sayıyor.
  - **main üzerinde doğrulandı (çıkış kodları):** `make test` 0 (Go `-race` + 2.886 web), `make lint` 0. main'deki `web/node_modules` boşaltılmıştı (FE worktree'leri symlink kullanıyordu); `make web-install` geri yükledi.
  - **Devam eden:** `ef3fe69`'un temiz bir klonundan 2 numaralı dağıtım testi (demo yığını durduruldu, volume'u korundu).

- **2026-11-28 — FE3a birleştirildi (giriş); Claude Haiku 5.5 ile yığın üzerinden gerçek bir kampanya.**
  - **FE3a:**
    - `safeNext` (open redirect yok; 28 vaka artı tarayıcı kontrolleri)
    - 401, 429 geri sayımı (son tarihe dayalı), erişilemeyen sunucu ve `reason=expired` durumları
    - zaten oturum açıksa → yönlendirme; gönderim başına bir POST; boş alanlar deneme sayılmaz
    - elle üretilmiş 25 mutant; hayatta kalanlar öldürüldü ya da gerekçelendirildi
    - gerçek bir 429 dahil gerçek tarayıcıda çalıştırma
  - **main üzerinde doğrulandı (çıkış kodları):** web-test 0 (2.623 test), web-lint 0, web-build 0.
  - **Açık, not edildi:** DEMO etiketi `/signin` üzerinde gösterilemiyor, çünkü `/v1/app` oturum gerektiriyor. Yardım satırı `.env` anahtarlarını adlandırıyor (onaylandığı gibi korundu; kullanıcı stilini yeniden düzenleyecek).
  - **`.env` ile gerçek yığın (`LLM_MODE=anthropic`, Haiku):**
    - örnek brief 9,0 sn'de oluşturuldu (4 adım, stream edilen 92 taslak olayı); doğru 3 koşullu kural ve `{{first_name}}` içeren Türkçe metinle
    - kitle 1.148 (980 SMS / 878 e-posta / 811 ikisi birden)
    - onaylandı → tamamlandı; 0 mükerrer; sağlayıcının en yoğun saniyesi 93/93
  - Yığın, kullanıcının denemesi için açık bırakıldı.

- **2026-11-28 — Canlı Claude değerlendirmesi çalıştı: ilk çalıştırma gerçek bir kusur buldu, düzeltildi; Haiku 5.5'te 5/5. FE3a başladı.**
  - **Kullanıcı:**
    - anahtarı `.env.example` içine koydu (izlenen dosya). Anahtar `.env`'e taşındı (gitignore'da, 600) ve `.env.example` geri yüklendi; anahtar hiçbir zaman commit'lenmedi ya da yazdırılmadı.
    - Testler `claude-haiku-5-5` kullanıyor, Sonnet 5.5 yalnızca anlamsal veya akıl yürütme kontrolleri için. `.env` yerelde `LLM_MODEL=claude-haiku-5-5` ayarlıyor; ürün varsayılanı Opus olarak kalıyor.
    - Giriş mock'u onaylandı ("I will change it later").
  - **Kusur:** 5 aracın hepsi strict iken her istek Opus, Sonnet ve Haiku'da aynı şekilde 400 aldı: "The compiled grammar is too large". Kural şeması 3 araçta yer alıyor.
    - Yoklamalar (400'ler ücretsiz): propose (+ find, ask) strict sığıyor; count+sample sığıyor; propose+count sığmıyor.
    - Kullanıcı "yalnızca propose'da strict" seçeneğini seçti. Önce test yazıldı, `TestTools_StrictOnlyWhereTheGrammarFits` ile sabitlendi, araç golden dosyası güncellendi. D-015 değiştirildi.
  - **`make eval` (Haiku 5.5, `LLM_THINKING_MISMATCH=error`):**
    - 5/5 brief, toplamda 1 onarım.
    - Hijyenin tamamı tamam: girdi dönüşümü yok, 2. turdan itibaren önbellek okumaları, saklanan geçmiş bayt bayt aynı.
    - $0,007. `docs/evals/2026-11-28-haiku-5-5.txt` içine kaydedildi.
  - **`make record-cassette` (Haiku):** bir öneriyle biten 3 turluk gerçek bir stream. Temizlendi (anahtar yok; mesaj kimlikleri değiştirildi). Cassette testi geçiyor.
  - **Doğrulandı (çıkış kodları):** Go paketi `-race` 0, lint 0.
  - **T9b'nin "doğrulanmadı" listesinden çözülenler:** dizi olarak system içeriği; strict + eager + effort birlikte; 1 saatlik önbellek. Hepsi canlı API tarafından kabul edildi (sıfır argümanlı araç girdisi sınanmadı).
  - **Ders:** strict araçlar için API'nin grammar sınırı skill belgelerinde yok. Onu yalnızca canlı bir istek buldu; bu yüzden birkaç sente mal olsa bile canlı yolu erken çalıştırın.

- **2026-11-28 — T12b birleştirildi (yük kanıtı Bölüm C: üst sınırın ötesi). Yalnızca harness ve belgeler.**
  - **R1:** k6 0.58.0, açık döngü, compose ağı üzerinde. SMS servisi tek başına 2.000 istek/sn'yi sürdürdü (p99 84 ms; 40'lık havuzla 3.000). Sınır, servisin 10 bağlantılık havuzu. Tekrarlar (replay) ilk gönderimlerden daha fazla SQL ifadesine mal oluyor (G9).
  - **R4:**
    - İlk sınır, kanal başına ~135 mesaj/sn'de pacer'ın sıcak satırı. Gönderim hızı hedefin %74–79'una (üst sınır 200), %8–10'una (300) ve <%1'ine (1.000 ve 5.000) düştü. Bu bir çöküş: mesaj başına yaklaşık 2,5 reddedilen rezervasyon ve kilit kuyruğu altında bayat saatler (G1, G2).
    - S1, S2, A2 ve F4 tamamlanan 12 çalıştırmanın hepsinde korundu.
  - **Prototip (atılacak, birleştirilmedi):** grup halinde slot rezervasyonu + bir NOTIFY kapısı. Üst sınır 300, hedefin %8'inden %89'una çıktı.
  - **Sonraki sınırlar:** commit anında veritabanı genelinde kilit alan bir NOTIFY (G3) ve commit yolu. Mesaj başına 18 commit; planın "~3" tahminini çürütüyor (G7).
  - **Replikalar bu VM'de durumu kötüleştirdi** (G8).
  - **Aşırı yük River denemelerini tüketiyor** (G4: 6 denemeden sonra `pacer_unavailable`). DB doyduğunda api yanıt vermez hâle geliyor (G5). Bir River rescuer kilitlenmesi (deadlock) bir kez görüldü (G6).
  - **Kesilenler:** 5.000/sn, replika kazanımları ve 100/sn üzerinde 50 binlik kitle. Hepsi C8'de listelendi.
  - **İncelemede orkestratör düzeltmesi:** C0 ve C7'deki tutarsız mesaj başına commit rakamları.
  - **Doğrulandı (çıkış kodları):** harness testleri 0, lint 0, compose config 0; ürün koduna dokunulmadı.
  - **Kullanıcı, 2026-11-28: "the current architecture is fine, no need to overengineer it."** Ölçekleme düzeltmeleri yapılmıyor; 10×/50×'e giden yol olarak Bölüm C7'de ve README'de belgelenmiş olarak kalıyor. Adaylar:
    - grup halinde slot rezervasyonu + rezervasyon içinde `clock_timestamp()`
    - bir NOTIFY kapısı
    - G4: aşırı yük denemeleri tüketmemeli
    - mesajlaşma havuzu 40'ta

- **2026-11-28 — T12a-3 birleştirildi: F1 düzeltildi ve yeniden ölçüldü; yük kanıtı üst sınırda tamamlandı.**
  - **F1 düzeltmesi:** `rereadAt` artık yeniden okuma sorgusundan önce alınıyor. `MaxStartsPerWindow`'da rtt terimi yok (varsayılanlarda 94, sabitlendi). Kırmızı bir test, yeniden okuma sırasında saati ileri alıyor.
  - **F4:** `sender_breaker_pauses_total{channel}`.
  - **Yeniden çalıştırma** (R3 ×2, R5 sms-service + api, R2 ×2): göndericinin en yoğun penceresi 6 çalıştırmanın hepsinde 94'e karşı 93, sağlayıcınınki en fazla 95. 0 mükerrer, 0 başarısız. Yoklamanın en kötü yeniden okuma rtt'si 135 ms'ye ulaştı; eski formül bunun için 106'lık bir sınır gerektirirdi.
  - **F6 (ürün değil, mock):** 100 ms veya daha fazla geriye doğru bir saat adımından sonra mock'un sınırlayıcısı bir isteği reddediyor. R2'nin 1. çalıştırmasında kanal başına bir 429'a neden oldu ve `R2.clean`'i başarısız kıldı; ikinci bir R2 çalıştırması temizdi. İsteğe bağlı düzeltme: geriye doğru bir adımı dolu bir kova olarak ele almak.
  - **İzin kuyruğu:** bir SMS, bir izin geri çekilmesinden 906 ms sonra damgalandı (1,5 sn sınırı içinde). Hem README'deki A2 satırı hem de yük belgesi artık bu sınırı belirtiyor.
  - **main üzerinde doğrulandı (çıkış kodları):** Go paketi `-race` 0, lint (load, smoke, live etiketleri) 0.
  - **Belgeler:** README durumu, S1 ve A2 satırları, yeni bir "Under load" bölümü ve sınırlar. D-022 değiştirildi (yerel saatin nerede okunduğu; devre kesici metriği).
  - **Son pacer üzerinde yeniden çalıştırılmayanlar (belgede "F1'den önce" olarak işaretli):** R2 3. çalıştırma, R5 worker, R6. Bunlar değişen satırı farklı bir şekilde çalıştırmıyor.

- **2026-11-28 — T12a-2 tamamlandı (D-022'nin kodu üzerinde tam matris, `task/T12a2` üzerinde commit'lendi); bir iddia tutmadı; T12a-3 başladı.**
  - **9 tam boyutlu çalıştırma, ~906 bin mesaj:** kanal başına 100'ü aşan 0 sağlayıcı penceresi (en yoğun 97). 0 mükerrer, 0 başarısız, 0 `status_unknown`; her çalıştırma tamamlandı.
  - **Devre kesici çalışıyor:** 10 sn'lik bir SMS servisi kesintisi 5 gönderilmemiş çağrı ve duraklatılmış bir kanal üretti. Hiçbir River job'u 1. denemeyi geçmedi ve sağlayıcının en yoğun saniyesi 93'tü (öncesinde 141).
  - **Koruma çalışıyor:** 3 temiz çalıştırmada 7.359 geç slottan vazgeçildi ve 4.009 bayat gönderim yeniden alındı. Maliyet: gönderim hızında %2–3.
  - **F1, tutmayan iddia:** CPU açlığı altında gönderici sınırı 95'i aştı (R3'te 98, R5-api'de 97). `rereadAt` yeniden okumanın yanıtından sonra damgalanıyordu; bu yüzden worker zamanlama gecikmesi hesaba katılmıyordu. Düzeltme (orkestratör, D-022 kapsamında): sorgudan önce damgalamak. Tahmin bu durumda yalnızca geç tarafta hata yapabilir ve sınır, gidiş-dönüş süresi ne olursa olsun 94'tür.
  - **F2:** izin, slot beklemesinden önce yeniden kontrol ediliyor; bu yüzden gecikme ≤ ~1,5 sn (tam boyutta 0,53 sn; T18'den önce de aynı). Doğrulamanın tolerans süresi artık 1.500 ms. README sınırı belirtecek; İYS 3 iş günü tanıyor.
  - **F3:** yük 11–21'de 0,3–0,5 sn'lik tüm sistemi kapsayan sessizlikler oluyor. Checkpointer değil; koruma tarafından absorbe ediliyor.
  - **F4:** devre kesici duraklamalarının metriği yoktu; T12a-3 bir tane ekliyor.
  - **F5:** bir kesintiden etkilenen mesaj birikmiş işin arkasında yeniden deneniyor (~400 sn sonra). Belgelendi.
  - **Ders:** "yapı gereği" bir sınır, ancak her saat okumasının alındığı yer kadar iyidir. Yerel okumayı uzaktaki okumadan önce damgalayın ki hata güvenli tarafa düşsün.

- **2026-11-28 — T18 birleştirildi (D-022: gönderim anı koruması + kesinti devre kesicisi); tam yük yeniden çalıştırması başladı.**
  - **T18:**
    - `pacer.Wait` bir `Slot` döndürür (yeniden okumanın gecikmesi + yerel saat). Gönderici, mark-sending commit'inden sonra, istekten hemen önce onu yeniden değerlendirir: >30 ms geç → yeni bir slot ya da geri alma + snooze.
    - Varsayılanlarda `MaxStartsPerWindow` = 94 (rtt 3 ms), sabitlendi ve özellik tabanlı test edildi; en kötü desen 93.
    - Bağlantı (dial) hataları için `NotSentError` (300 ms dial zaman aşımı; yalnızca bizim ctx'imiz canlıyken; `GotConn`'dan sonraki hatalar sonucu bilinmeyen olarak kalır).
    - Devre kesici: 1 sn'den başlayıp iki katına çıkarak 10 sn'ye kadar duraklama; birlikte kabul edilen hatalar bir kez sayılır (bir nesil sayacı); yarı açık bir yoklama; sıfırlama yalnızca accepted/replayed durumunda; hiçbir River denemesi kullanılmaz.
    - Postgres `max_wal_size=4GB`, `checkpoint_timeout=15min`.
    - Paused etiketi düzeltmesi.
  - **main üzerinde doğrulandı (çıkış kodları):** Go paketi 0, lint (load, smoke, live etiketleri) 0, web-test 0.
  - **Not edilen maliyet:** başarısız bir yoklama ya da geç koruma kaynaklı bir geri alma, her biri mesajın 30 denemesinden birini sayıyor. Sınırlı ve `breaker.go` içinde belgelendi.
  - **T12a-2 devam ediyor** (yeni doğrulamalarla tam matris, belgede öncesi/sonrası).

- **2026-11-28 — S1 düzeltmesi onaylandı (D-022); T18 gönderildi.**
  - **Danışmanın tasarım incelemesi adayımı düzeltti:**
    - **Koruma, yeniden okumanın gecikmesini monoton saat üzerinde ileri taşıyor** (ek DB sorgusu yok, saat kayması yok); bu da kanal başına ≤ 94 başlangıç/sn şeklinde kanıtlanabilir bir gönderici sınırı veriyor.
    - **Yalnızca kısa bir dial zaman aşımı, bir kesinti sırasında daha fazla River denemesi yakardı.** Bu yüzden bir dial hatası "gönderilmedi" olarak sınıflandırılıyor ve hiçbir deneme kullanmayan bir kanal duraklamasına, artı yarı açık bir yoklamaya dönüşüyor.
    - **Postgres WAL ayarları düzeltme değil, hijyen.**
    - **Pay (headroom) 0,10'da kalıyor.**
  - **Doğrulandı:** dial zaman aşımı 5 sn ve istek zaman aşımı 10 sn (yük belgesi "5 s client timeout" diyordu; T18 düzeltiyor).
  - **Kullanıcı önerilen tasarımı onayladı.**
  - **T18'den sonra:** düzeltilmiş kod üzerinde tam T12a matrisinin yeniden çalıştırılması, ardından T12b.

- **2026-11-28 — T12a birleştirildi: yük kanıtı harness'i iki S1 kusuru buldu.**
  - **Yapılanlar:**
    - `test/load` (`load` etiketi), `make load-*`, `compose.load.yml` (100 binlik bir seed)
    - `docs/load-testing.md` + ham veri
  - **Negatif kontrollerin hepsi tetiklendi:** 130/sn'lik bir ihlal, elle gönderilmiş bir mükerrer, etiketsiz bir satır, yanlış bir kampanya kimliği.
  - **R2 ×3 (her biri ~110 bin mesaj):** S2, F4 ve A2 korundu. 0 mükerrer; her sağlayıcı satırı uzlaştırıldı; mesaj başına bir deneme satırı; çalıştırma ortasında ~610 müşterinin izin geri çekmesi, 0 ihlal.
  - **D1 (3 temiz çalıştırmanın 2'sinde S1 ihlal edildi):**
    - Sağlayıcıdaki en yoğun pencere 101–102'ydi; göndericinin deneme serisiyle doğrulandı.
    - Mekanizma: pacer'ın geç slot kontrolünden sonra her iki kanalda aynı anda ~130 ms'lik takılmalar (büyük olasılıkla "too frequently" olarak loglanan Postgres WAL checkpoint'leri). `s` sürelik bir takılma bir pencereye ≈ 90·s gönderim ekliyor.
    - 0,20 headroom (bir çalıştırma) 13'lük bir pay verdi.
  - **D2 (küçük yoklama):** SMS servisinin 10 sn'lik SIGKILL'i, istekleri 5 sn'lik zaman aşımına kadar connect'te asılı bıraktı. Servis döndüğünde birlikte teslim edildiler: sağlayıcıda bir saniyede 141. Hiçbir mesaj başarısız olmadı (yeniden deneme bütçesi ~30 sn'yi kapsıyor).
  - **Maliyetler:**
    - D-020'nin deneme yazması, geçiş ifadesi başına +0,107 ms (kanal başına 90/sn'de bir çekirdeğin yaklaşık %1'i), satır başına 179 B.
    - Pacer mesaj başına ~1,7 River snooze'una mal oluyor (T12b için).
  - **Gözlem:** `pacer_snoozes_total{reason="paused"}` yanlış etiketlenmiş (`PausedUntil` now'a kırpılıyor).
  - **R6 (küçük kampanya, 990 izleyici):** hepsi tamamlandı; snapshot gecikmesi p95 35 ms; nginx'te hepsi 2xx.
  - **Henüz tam boyutta değil:** R3 ve R5. Düzeltmeyi bekliyorlar.
  - **Sıradaki:** düzeltme tasarımı. Danışman adayımı inceliyor:
    - mark-sending commit'inden sonra yeniden kontrol
    - Postgres WAL yapılandırması
    - kısa bir dial zaman aşımı
    - paylaşılan duraklama üzerinden kanal başına bir devre kesici
    - ardından kullanıcının kararı, bir uygulayıcı ve tam matrisin yeniden çalıştırılması.

- **2026-11-27 — Kullanıcının yanıtları: UAT atlandı (D-021); oturum dışa aktarımları `/export` ile; T12a çalışıyor.**
  - **UAT:** "Skip UAT, document it". D-021 olarak kaydedildi; README'deki "Henüz yapılmayanlar" planı içeriyor. T11 düşürüldü.
  - **ai-sessions (DL6):** kullanıcı sonunda `/export`'u (bu oturum ve diğerleri) `ai-sessions/` içine çalıştırıyor. Orkestratör anahtarları, e-postaları ve telefonları tarayıp temizliyor ve commit'ten önce değişiklikleri gösteriyor.
  - **T12a** makineyi tek başına kullanıyor. Ana makinenin taban yükü: Docker VM ~%96 CPU'da (diğer projenin container'ları + test Postgres'i) ve macOS StorageManagement ~%80'de. Bu her çalıştırma için kaydediliyor.

- **2026-11-27 — FE7 birleştirildi (kampanya raporu); giriş dışındaki her ekran yapıldı.**
  - **FE7:**
    - her biri sayısı ve kaynağıyla altı iddia (sağlayıcıda kanal başına üst sınır, tek bir nihai durum, yeniden denemeler arasında mükerrerler, gönderim anında izin, uygulanan raporlar)
    - başlık kutucukları; kanal başına bir baskı akışı; paylaşılan gönderim hızı grafiği (`views/shared/`'e taşındı); bir çekmeceyle nedene göre teslim edilmeyenler; taslak oluşturma çalıştırmaları
  - **Gerçek çalıştırmalar:** varsayılan hatalar, ardından %5 429 ve 5xx + %2 kayıp onay (ack) (251 yeniden deneme, 129 × 429, 8 replay, 0 mükerrer). Tüm iddialar yeşil; en yoğun saniye 84/sn.
  - **%5 429 çalıştırmasının gösterdiği:** her 429 kanalı Retry-After süresince (≥1 sn) duraklatıyor; bu yüzden gönderim hızı ortalama ~14/sn'ye düşüyor. Bu doğru sağlayıcı semantiği ve yük raporunda bir satırı hak ediyor.
  - **FE7'nin gerçek yığında bulduğu ve önce test yazılarak düzeltilenler:**
    - aynı milisaniyedeki bir eşitlik "accepted"ı kayıp yanıttan sonraya koyuyordu
    - `approving` durumundaki bir kampanya "Nothing was queued" diyordu
  - **Kararlar (orkestratör):**
    1. **"gönderildi" = bir sağlayıcı tarafından kabul edildi** (accepted + delivered + undelivered). `views/shared/counts.ts` içinde tek bir paylaşılan `sentOf`, Canlı, Kampanyalar ve rapor genelinde sabitlendi.
    2. **Raporlar iddiası "uygulandı" diyor** (imzalı callback'ler + reconciler), "doğrulandı" değil.
  - **Orkestratörün takibi, önce test:** inceleyici, uzlaştırılmış raporları "signature verified" olarak etiketliyordu. Artık "found by the reconciler" diyorlar.
  - **Bekleyen iş:** mesaj listesinde bir `code` filtresi ve bir minimum deneme filtresi (raporun neden çekmecesi istemci tarafında sayfalıyor; henüz "yeniden denenmiş bir mesajı incele" bağlantısı yok).
  - **main üzerinde kapılar (çıkış kodları):** web-test 0 (2.343 test), web-lint 0, web-build 0.
  - **Sıradaki:** makinede tek başına T12a (sakin), ardından T12b.

- **2026-11-27 — FE8 birleştirildi (tembel yüklenen three.js kitlesiyle landing).**
  - **Hikâye:** örnek veriyle onaylanmış kaydırma hikâyesi (tutarlı olduğu doğrulandı). 5.000 müşteri, kanala göre aydınlatılan bir three.js nokta bulutu; ayrıca onayda halka/parlama ve gönderimde ayrılma.
  - **three 0.187.0** tam sürümle sabitlendi ve yalnızca tembel yüklenen `sceneKit` parçasında (129,6 KB gzip). Build'deki `check-lazy-three` bunu zorunlu kılıyor.
  - **Yedekler:** azaltılmış hareket, WebGL yokluğu, bir import hatası ve telefonların hepsi 2D takımyıldıza geri düşüyor.
  - **Ölçüldü:** betiklenmiş 8 sn'lik bir kaydırmada 60 fps (p95 16,7 ms).
  - **Landing'in ilk JS'i** 83,7 KB gzip (giriş 43,1 + landing ve paylaşılan tasarım sistemi parçaları 40,5). Bu, "kabuk + 30 KB" bütçemin ~10 KB üzerinde; aşım, uygulama ekranlarının yeniden kullandığı paylaşılan tasarım sistemi kodu. **Kabul edildi.**
  - **FE8'in `make up`'ı FE7'nin yığınıyla bir container adı çakışmasına girdi** (yine paylaşılan Compose projesi). FE8 bunun yerine 3100 portundaki kendi nginx container'ına karşı doğrulandı.
  - **Orkestratörün metin düzeltmesi:** landing "100 messages a second per channel" diyordu. Artık "at most 100" diyor; pacer üst sınırın altını hedefliyor.
  - **main üzerinde kapılar (çıkış kodları):** web-test 0, web-lint 0, web-build 0 (iki bundle kontrolü de tamam).

- **2026-11-27 — T17 ve FE6 birleştirildi; main'de kırmızı bir `make test` bulundu ve düzeltildi; FE7 başladı.**
  - **Süreç kusuru (benim):** `make web-test` FE5'ten beri main'de sıfırdan farklı kodla çıkıyordu. Her test geçiyordu, ancak vitest 7 işlenmemiş reddi (unhandled rejection) sayıyordu: `AppShell.test.ts`, `/v1/campaigns/{id}` isteğini liste biçimiyle yanıtlıyordu; bu yüzden gerçek Review/Approve görünümleri hata fırlatıyordu.
    - Birleştirme kapılarım geçen test sayısını grep'liyordu ve çıkış koduna hiç bakmıyordu. T17 bunu raporladı.
    - main'de düzeltildi (tekil kampanya rotaları için bir 404); FE6 da aynı düzeltmeyi yapmıştı ve birleştirmede onunki korundu.
    - **Ders: her kapı çıkış koduna göre değerlendirilir.** Tüm kapı komutları artık `exit $?` yazdırıyor.
  - **Süreç olayı:** T17'nin `make smoke`'u FE6'nın çalışan demo yığınını yeniden oluşturdu, çünkü tüm worktree'ler `campaign-composer` Compose projesini paylaşıyor (sabit ad, alt ağ ve port).
    - Önlem: uygulayıcılar `make up`'tan önce projenin `working_dir` etiketini kontrol eder ve yığını kapatmak yerine bekler.
    - Worktree başına bir proje adı ayrıca ayrı bir `WEB_PORT` ve `PUBLIC_SUBNET` gerektirir.
  - **T17:**
    - CRM'den `non_gsm_names`; SQL koşulu `content.GSMChars()`'tan oluşturuluyor ve üretilmiş ~19,5 bin ad üzerinde `AnalyzeSMS` ile uyuşuyor (NFC normalleştirilmiş regex: `translate` ile 233 ms'ye karşı 75 ms).
    - Bu tür adlar varsa en kötü durum `ş` yer tutucusunu kullanıyor; bilinmiyorsa UCS-2 varsayılıyor.
    - Çok uzun mesajı, büyük olan ölçüyü raporluyor.
    - PATCH/approve'da 409 `composing`.
    - Örnek seed'i id + normalleştirilmiş kuralın bir hash'i.
    - **`GetCampaignForUpdate` → `FOR NO KEY UPDATE`**, bir `lock_timeout` testiyle kanıtlandı (kilitleyenler yine sırayla çalışıyor).
  - **FE6:**
    - Canlı: stream, yalnızca hareket varken ve görünürken polling, yalnızca sunucudan gelen sayımlar, gerçek `pacing` üzerinde taşıma bantları, duruma göre bir çekmece, üst sınır/hedef içeren bir gönderim hızı grafiği, yalnızca gözlenen değişikliklerden bir olay günlüğü.
    - İnceleyici: deneme kaydı makbuzu (503 → aynı anahtar → "replayed", 0 sağlayıcı gönderimi).
    - 2.140 web testi; 160+ mutant.
    - Gerçek çalıştırma: 6 × 429 duraklaması, ~35 × 5xx yeniden denemesi, 2–3 replay, mükerrer 0, sağlayıcının en yoğun saniyesi 92–93/sn.
  - **main üzerinde doğrulandı (çıkış kodları):** Go paketi 0 (yük 44), lint 0, web-test 0, web-lint 0, web-build 0.
  - **FE7'ye taşınanlar:** inceleyici zaman çizelgesi kesin zaman sırasında (kayıp ack durumunda `accepted_at`, sağlayıcının 1. deneme sırasındaki özgün kabulü); `unavailable` nedeni "5xx or unreadable answer" olarak etiketlendi.

- **2026-11-27 — T16 birleştirildi (deneme kaydı, D-020); T17 ve FE6 başladı.**
  - **T16:**
    - `message_attempts`, `TransitionMessage` tarafından durum değişikliğiyle **aynı SQL ifadesinde** (bir CTE) yazılıyor ve geçiş reddedildiğinde bile kaydediliyor.
    - Mesajın kendi deneme sayacıyla numaralandırılıyor. **River'ın `JobSnooze`'u deneme numarasını geri koyuyor** (v0.51.2 `job_executor.go:453`); bu yüzden River numaralandırması bir 429'dan sonra kabul satırını düşürürdü. Uçtan uca test bunu kanıtlıyor.
    - Mesaj detayında `attempt_log` olarak sunuluyor (`attempts` tamsayı olarak kalıyor); `retries_by_cause`/`replays`/`reports`/`timing` istatistikleri tek bir snapshot'ta.
    - `last_proposed` (kalıcı), `pending_question` (değiştirilene kadar tutulur; oluşturma sırasında gizli), bir konuşma oluşana kadar düzenlenebilir brief.
  - **Gerçek yığın:** 1.853 mesaj / 1.894 deneme satırı, her yerde satırlar == `messages.attempts`; istatistik nedenleri eşleşiyor.
  - **main üzerinde doğrulandı:** tam paket (`-race`), lint 0, 1.895 web testi.
  - **Maliyet:** 100 binde istatistikler 152 ms'den ~255 ms'ye çıktı. Smoke'un ılık çalıştırmaları öncekiyle aynı, 22,7–23,7 sn (T12 düzgün ölçer).
  - **T16'nın bulduğu:** deneme FK'si kampanya satırında `FOR KEY SHARE` alıyor; bu, materialise sayfaları boyunca tutulan `GetCampaignForUpdate`'in `FOR UPDATE`'iyle çakışıyor. T17'ye eklendi: `FOR NO KEY UPDATE` (kilitleyenler arasında aynı serileştirme, FK'nin key-share'iyle çakışma yok), bir `lock_timeout` testiyle kanıtlandı.
  - **Gözlendi, hata değil:** bir mesaj yalnızca başarısız bir deneme kaydıyla `delivered` olarak bitebiliyor (ack kayboldu ve rapor, yeniden deneme çalışmadan önce geldi; yeniden deneme de mesajı bitmiş buldu).
  - **Devam eden:** T17 (backend doğruluğu) ve FE6 (Canlı + inceleyici).

- **2026-11-27 — FE5 birleştirildi (incele/düzenle + onayla); FE5'in bulgularından T17 spec'i.**
  - **FE5:**
    - sunucu kontrolü sayaçları (debounce'lu, en son kazanır, iptal eder)
    - örnek alıcılar olarak önizleme
    - check + sürümlü PATCH ile kural çipleri
    - Claude'un önerisine karşı kelime bazlı diff; kaydetmeyen bir sıfırlama
    - bir Devam kapısı (ok + kaydedildi + `no_rule`/`no_copy` yok)
    - API'den onay sayfası; etiketlenmiş bir pacing tahmini
    - canlı stream'den beslenen mühür ve baskı
    - ~90 mutant; 1.895 web testi; ekran görüntüleriyle gerçek yığında uçtan uca test (sunucunun yakaladığı limit aşan bir SMS, düzeltildi, kaydedildi, imzalandı, gönderildi, baskı günlüğünde bir 429 duraklaması)
  - **FE5 kendi hatasını buldu:** mühür, imza çizimi bitmeden, 202 anında basılıyordu.
  - **FE5'in backend bulguları → T17:**
    1. **En kötü durum render'ı bir `x` yer tutucusu kullanıyor.** ş/ğ/ı/İ içeren adlara gönderilen bir GSM şablonu aslında UCS-2'dir; bu yüzden parçalar ve segmentler eksik sayılıyor. C1 karakterleri etkilenmiyor. Düzeltme: CRM GSM dışı adları sayar ve bu durumda en kötü durum bir `ş` yer tutucusu kullanır.
    2. **Çok uzun mesajı yedek render'ı saydı** (204), sayaçlar ise en kötü durumu gösterdi (206). Büyük olanı raporla.
    3. **PATCH/approve canlı bir compose lease'i için `conflict` yanıtı veriyor.** Gerçek `composing` kodunu ekle.
    4. **Örnek seed'i sürümü içeriyordu,** bu yüzden her kayıt önizleme kişilerini yeniden karıştırıyordu. Kurala göre anahtarla.
  - **Uygulanmadı ve not edildi:** RFC 8058 tek tıkla List-Unsubscribe başlığı ve bir izin geri çekme rotası (2026-11-22 alan adı notları "ilk günden" diyordu; İYS aynı kanaldan izin geri çekmeyi zorunlu tutuyor). FE5 sayfası artık bunu iddia etmiyor. Bir T18 adayı ya da README'deki "Henüz yapılmayanlar" bölümü.

- **2026-11-27 — FE6, FE7, T12a ve T12b spec'leri yazıldı; danışman T12'yi inceledi ve yük kanıtını çürük hâle getirecek kusurlar buldu.** Orkestratör tarafından kodda doğrulandı.
  - **Sağlayıcı `accepted_at`'ı mock'un gecikme uykusundan sonra damgalıyor.** Hatalar açıkken S1 penceresi varışları değil, titreşimli (jitter) damgaları ölçüyor. R3 sabit bir gecikme kullanıyor ve `message_attempts.started_at` varış tarafındaki seri.
  - **Boşuna geçişler:** yanlış bir `campaign_id` sıfırlar döndürür ve her doğrulama geçer.
    - Düzeltme: sağlayıcıda accepted == uygulamadaki mesajlar doğrulanır.
    - Kasıtlı bir ihlal (100 doğrulamasına karşı 130 hız) ve elle gönderilmiş bir mükerrer eklenir. İkisi de harness'i tetiklemelidir.
  - **"Temiz" çalıştırma temiz değildi:** 120/sn'lik sınırlayıcı (burst 12) kümelenmiş slotlara 429 dönebilir. R2 `MOCK_RATE_LIMIT`'i yükseltir ve `limiter == 0` doğrular.
  - **İzin (d) ölçülemezdi:** CRM geçmiş tutmuyor. Artık gerçek bir test: çalıştırma ortasında %1'lik bir alt kümenin izni geri çekilir ve T_rev + G'den sonra hiçbir gönderim olmadığı doğrulanır.
  - **Muhtemel gerçek zayıflık (varsayılmayacak, ölçülecek):** 1 sn tabanlı tam jitter ile 6 denemeye karşı 10 sn'lik bir sağlayıcı kesintisi. Bir kanalı yalnızca 429 duraklatıyor; bu yüzden mesajlar `provider_unavailable` ile başarısız olabilir.
    - R5 0 doğrular; sıfırdan farklı bir sayı, durup raporlanacak bir kusurdur.
    - Aday düzeltme: ardışık bağlantı hatalarında kanalı duraklatmak (bir devre kesici).
  - **Tam olarak hub üst sınırında (1.000) R6** → 990 izleyici. Önce nginx `worker_connections` sınırlayabilir.
  - **T12b:** daha yüksek hızlarda ilk "sınır" kendi yapılandırmamız olurdu (64 worker × 500 ms ufuk ≈ 115/sn; bağlantı bütçesi). Yapılandırma artık tutarlı biçimde değiştiriliyor, R4 sağlayıcının doyum noktasının %70'iyle sınırlı ve maliyetler `pg_stat_statements` ve bir `synchronous_commit=off` varyantıyla ayrıştırılıyor.
  - **Ders (üçüncü kez):** danışmana "özellik ihlal edilirken hangi doğrulama geçebilir" diye sorun. Test planları da kod kadar şüphecilik gerektirir.

- **2026-11-27 — T15 ve FE4 birleştirildi; D-020 onaylandı (her gönderim denemesinin kaydı); FE5 ve T16 başladı.**
  - **T15:** CRM `both`'u (gerçek SMS∩e-posta kesişimi) sayıyor; bu değer istemci, composer olayları, Claude'un gördüğü count aracı sonucu, saklanan kitle (eski satırlar için null), huni adımları ve web tipleri boyunca taşınıyor.
    - Lejant, gerçek bir `both` ile İkisi de/Yalnızca SMS/Yalnızca e-posta/Yalnızca izin yok gösteriyor.
    - Demo yığınında ölçüldü: gerçek kesişim 809, eski alt sınır 708.
    - `GET …/proposal` ve `GET …/runs` (runs'ta metin yok).
    - Prompt ve araç golden dosyaları bayt bayt aynı.
  - **FE4 (Oluştur):** olaylardan duruma saf bir reducer; `seq`'e göre fiş; metinden önce kitle; alan başına bantlar; onarım notu ve merdiveni; yalnızca sunucunun sayılarından bir öneri paneli; en dar adım ve sayımsız durumlarıyla huni; örnek; refine/yanıt; Durdur; her hata çerçevesi.
    - crm kapalı: her 5 sn'de izleniyor, yeniden deneme öneriliyor, asla otomatik değil. Gerçekte doğrulandı: crm geri geldiğinde 6 sn, 0 ek compose isteği.
    - Demo modunda hiçbir şey Claude olarak etiketlenmiyor. `DescribeCondition`'ın bir TS portu Go'nun tablosuna karşı test ediliyor.
    - Birleştirmeden sonra 1.618 → 1.644 web testi.
  - **Orkestratörün takibi (önce test):** CRM'in `both` değerini takımyıldıza iletmek. Fixture'larda `both` varsayılanı 900 (sınır olan 786 değil); böylece testler gerçek ile türetilmişi ayırt edebiliyor. Ayrıca FE4'ün fixture'ları T15'in zorunlu alanı için düzeltildi.
  - **main üzerinde doğrulandı:** tam Go paketi, lint, 1.644 web testi, build, smoke PASS.
  - **FE4'ün demo LLM ile üretemedikleri:** refusal, tükenen onarımlar, 409 ve kesik bir stream. Bunlar betiklenmiş bir stream ile gerçek arayüz üzerinden render ediliyor (ekran görüntüleri `shot-20-*`).
  - **D-020 (kullanıcı, Gate B):** denemenin durum değişikliğiyle aynı transaction'da yazılan bir `message_attempts` tablosu. Mesaj başına makbuzları ve kampanya başına nedene göre yeniden denemeleri gerçek kılıyor.
  - **T16 (devam ediyor):**
    - D-020, artı `retries_by_cause`/`replays`/`reports`/`timing` istatistikleri
    - kalıcı bir `last_proposed` (Claude'un taslağına sıfırla, bir soru çalıştırmasından sonra da korunur)
    - kampanya görünümünde `pending_question` (sayfa yenilemesinden sonra da korunur)
    - bir konuşma oluşana kadar düzenlenebilir brief
  - **FE5 (devam ediyor):** incele/düzenle ve onayla.

- **2026-11-27 — T14 birleştirildi (arayüz sözleşmesi eklemeleri + compose iptali); T15 ve FE4 başladı; FE5 spec'i yazıldı.**
  - **T14:**
    - liste özeti `failure_reason`/`channels`/`has_rule` kazanıyor; metin olmadan SQL'de hesaplanıyor
    - `step.seq`: çalıştırma başına yoğun bir sıra numarası, başlangıç ve bitiş tarafından paylaşılıyor
    - snapshot `pacing`: etkin kanal başına, yalnızca approving/sending; okuma hatası → null + `live_pacing_read_errors_total`
    - `/v1/app` `customers`
    - `POST …/compose/cancel`: 202 + `done{end: canceled}`; taslak değişmiyor; lease serbest bırakılıyor; boştayken veya persist penceresinde 409
    - `domain.EnabledChannels` (api'den taşındı)
  - **main üzerinde doğrulandı:** tam Go paketi (`-race`), lint 0, 1.268 web testi.
  - **Bilinen sınır:** iptal yalnızca çalıştırmayı tutan süreçte çalışıyor (compose'da tek bir api süreci). Yoruma ve rapora yazıldı.
  - **FE2c'nin lejant hatası, orkestratör tarafından bulundu:** "Both" `sms + email − total` idi, yani bir alt sınır; çünkü CRM'in toplamı hiç izni olmayan kişileri de içeriyor. T15'te CRM gerçek kesişimi sayıyor.
  - **T15 ayrıca şunları ekliyor:** `GET …/proposal` (`composer_conversations.last_proposal`'dan: Claude'un taslağına sıfırla + diff) ve `GET …/runs` (çalıştırma başına turlar, onarımlar, token'lar, hata kodu; metin yok).
  - **FE5 spec'i:** sunucunun `check`'iyle incele/düzenle (debounce'lu, en son kazanır), sürümlü PATCH, diff/sıfırla, `/v1/app`'ten bir pacing tahminiyle onay, onayla ve mühürle, canlı stream'den beslenen göstergeler.
    - `{{city}}` dışarıda bırakıldı: yalnızca `first_name`'e izin var.
    - B1/B2 dışarıda bırakıldı.

- **2026-11-27 — FE2c ve FE3b birleştirildi; kullanıcının yanıtları; T14 başladı.**
  - **Kullanıcı:**
    - Giriş mock'u: "Not yet, I'll review it later". FE3a bekliyor.
    - Canlı değerlendirme: "I will put the llm key later on". `make eval` / `make record-cassette` `.env`'deki anahtarı bekliyor.
  - **FE2c:** takip modları, dokunulmamış replay kodunun yanına eklendi (yalnızca iki import satırı değişti).
    - Taşıma bandı hiçbir zaman sunucunun bildirdiğinden fazlasını göstermiyor; bu, 100 tohumlanmış rastgele dizi dahil her karede doğrulanıyor.
    - Bant gecikmesi ≤ 1,5 sn; bir onarımda yırt-ve-yeniden-bas.
    - Geliştirici galerisinde bir Streams bölümü; SMS sayacı düz sayılar okuyor.
    - ~80 mutant kontrol edildi.
  - **FE3b:** Kampanyalar ana ekranı ve Sistem ekranı.
    - Başlık kutucukları yalnızca API verisinden; API'si olmayan mock kutucukları dışarıda bırakıldı ve listelendi.
    - Canlı satırlar (≤3 stream); görünürken her 3 sn'de Sistem polling'i; mod uyuşmazlığı uyarısıyla salt okunur bir ortam göstergesi (F6 güvenliği).
    - Ekran görüntüleri mock'larla eşleşiyor; biri e-postada gerçek bir 429 duraklamasını yakaladı.
    - 38 mutant öldürüldü.
  - **main üzerinde doğrulandı:** 1.259 web testi, lint, build (galeri yok).
  - **FE3b spec'imi düzeltti:** `approving` "imzanızı bekliyor" değil, imzalanmış ve kuyruğa alınıyor demek. "Sizi bekliyor" = kitlesi olan ve compose lease'i olmayan bir taslak (`rows.ts` içinde tek bir koşul).
  - **T14 (devam ediyor)** uygulayıcıların raporladığı sözleşme boşluklarını kapatıyor:
    - liste özeti `failure_reason`/`channels`/`has_rule`
    - bir compose `step.seq` (aynı aracın paralel çağrıları çakışıyordu)
    - canlı snapshot `pacing` (taşıma bandı sıkışması gerçek bir duraklama sinyali gerektiriyor)
    - `/v1/app` `customers` (bir kural oluşmadan önceki takımyıldız nüfusu)
  - **Yayımlamadan önce:** demo verisini sıfırla (`make smoke-clean`). Ekran görüntüsü çalıştırmaları test kampanyaları ekledi (biri "x" adında).

- **2026-11-27 — T9b birleştirildi (Anthropic istemcisi); bir Docker build OOM'u bulundu ve düzeltildi; FE3b başladı.**
  - **T9b:** `anthropic-sdk-go` v1.84.0 üzerinde `internal/composer/llm/anthropic` (beta ad alanı). Danışmanın tüm değişiklik önerileri uygulandı:
    - hatalar önce türe göre sınıflandırılıyor
    - `Raw` indekse göre, stdlib kaçışlamasıyla oluşturuluyor; böylece SDK'nın yeniden kodlaması etkisiz (`<`, `&`, U+2028 ile kanıtlandı)
    - ortam değişkeni otomatik yüklemesi yok, artı `WithoutOpenTelemetry` (global bir tracer varsa SDK trace başlıkları gönderiyor; uygulayıcı tarafından bulundu)
    - çağıranın ctx'i ile SDK zaman aşımı
    - `LLM_TIMEOUT`, `LLM_THINKING_MISMATCH`
    - `make eval` / `make record-cassette` anahtar olmadan başlamayı reddediyor; çalıştırılmadı
  - **Skill ile SDK arasında bulunan farklar:**
    - `role: system` içeriği SDK'da metin bloklarından oluşan bir dizi (belgeler bir string gösteriyor)
    - `NewBetaToolResultBlock` her zaman `is_error` ayarlıyor
    - `WithoutEnvironmentDefaults` ve `WithoutOpenTelemetry` skill'in Go belgelerinde yok
  - **İlk canlı çalıştırmaya kadar doğrulanmayanlar:**
    - API'nin system mesajı içeriğini dizi olarak kabul etmesi
    - `strict` + `eager` + `effort` birlikte
    - 1 saatlik işaretçiyle 1 saatlik üst düzey önbellek
    - sıfır argümanlı araç girdisi
  - **Birleştirme:** `cmd/app/api.go` ve `go.mod` içinde T13 ile çakıştı; elle çözüldü. Tam paket (`-race`), lint ve `-tags live` vet/lint yeşil.
  - **Docker build OOM'u (orkestratörün smoke yeniden çalıştırmasıyla bulundu):**
    - SDK'nın ana paketi (~150 bin satır) derlenirken **2,1 GB**'a çıkıyor.
    - Her imaj üç binary'nin hepsini paralel derliyordu; bu yüzden 3,8 GB'lık bir Docker VM derleyiciyi öldürdü.
    - **Düzeltme:**
      - binary başına build aşamaları (SDK'yı yalnızca `app` derliyor)
      - kilitli bir BuildKit Go önbellek mount'u (aynı anda tek derleme)
      - SDK için `GOMEMLIMIT=1200MiB` + `-gcflags=<sdk>=-c=1` (ölçülen **1,48 GB**, +20 sn)
      - README, Docker'ın ~3 GB'a ihtiyaç duyduğunu belirtiyor
    - Düzeltmeden sonra smoke PASS.
  - **Ders:** bir bağımlılık ekledikten sonra tam Docker yolunu yeniden çalıştırın. Birim kapıları derleme zamanı belleğini göremez.
  - **FE3b devam ediyor:** Kampanyalar ana ekranı ve Sistem ekranı; "API'nin vermediği bir sayıyı asla gösterme" kuralıyla.

- **2026-11-27 — T13 ve FE2b birleştirildi; FE2c başladı.**
  - **T13 (içgörü endpoint'leri):**
    - huni: önek + birini dışarıda bırak, eşzamanlı en fazla 4 CRM sayımı, `narrowest` = bir koşul indeksi (0 tabanlı; arayüz `steps[narrowest+1]`'i gösterir)
    - örnek `{rule_version, customers}`, `campaign:version` ile tohumlanmış
    - tek bir repeatable-read snapshot'ta istatistikler: etiketli nedenler, denemeler/yeniden denemeler, gecikme yüzdelikleri, saniye başına bir seri ve 1 sn'lik zirvesi
    - sağlayıcının `max_in_any_second` değeri (kayan pencere)
    - `/v1/system` + postgres/worker yoklamaları, River kuyruk derinliği, pacer durumu
  - **T13'ün yakaladıkları:**
    - `GREATEST(0, NULL)` = 0, hiç kabul edilmemiş mesajları anında kabul edilmiş gibi sayıyordu.
    - Sayısal `extract(epoch)` yerine `date_part` (327 → 83 ms).
  - **T13, 100 bin mesajda:** istatistikler 152 ms, sistem 20 ms, sağlayıcı istatistikleri 210 ms; index gerekmiyor. `latencies` 1M satırda 5,5 MB'lık bir sıralamayı diske taşırıyor: T12 yeniden ölçer.
  - **İncelemede orkestratör düzeltmesi (önce test):** CRM'in reddettiği kaydedilmiş bir kural → 503 değil, 409 "kuralı düzenleyin". Compose `WORKER_URL` kazandı.
  - **T13'ten sonra main'de smoke:** PASS; 6 servisin hepsi ayakta. Sağlayıcının `max_in_any_second` değeri 93 SMS / 96 e-postaydı (üst sınır 100; hizalanmış zirve 89/91).
    - Nedenler etiketlendi (`30005` "Unknown or inactive phone number" ×9, …).
    - Huni: 5.000 → İstanbul 1.685 → son 30 günde sepet 1.398 → satın alma yok 1.147.
  - **FE2b:**
    - galeri işaretlemesine sahip 22 bileşen; build'de olmadığı kontrol edilen, yalnızca geliştirmeye özel bir galeri rotası
    - hareket düzeltmeleri: `ms` olmadan fiş; `destroy`'dan sonra taşıma bandı
    - 821 web testi; 54 mutant öldürüldü; etkileşimlerin headless Chrome kontrolü
  - **Go `AnalyzeSMS` artık parçaları açgözlü biçimde paketliyor (cihazın faturalandırması gibi) ve boş = 0 parça.** Bu, T3a'daki "boş metin için Parts=1 kabul edildi" notunun yerini alıyor. Go'nun yazdığı golden dosya (83 vaka) her şeyde tarayıcı sayacıyla uyuşuyor.
  - **FE3 bölündü:** FE3a giriş (`app-signin.html` için Gate A onayından sonra) ve FE3b kampanyalar + sistem.

- **2026-11-27 — T10b birleştirildi: tek bir `docker compose up`, nginx `web`, smoke testi (DL2). FE2b eşlik (parity) tuzağı tetiklendi.**
  - **T10b:**
    - tek seferlik `crm-seed` servisi olarak `crm seed --if-empty` (crm `service_completed_successfully`'yi bekliyor)
    - yayımlanan tek port `web` (nginx): `127.0.0.1:${WEB_PORT:-3000}`
    - api yayımlanmıyor; `TRUSTED_PROXIES` = sabit `public` alt ağı (`PUBLIC_SUBNET`, varsayılan 172.28.0.0/24)
    - durdurma süresi: api 40 sn, worker 20 sn
    - `make up/down/smoke/smoke-clean`; `test/smoke` (`smoke` etiketi, `.golangci.yml` build-tags ile lint'leniyor)
  - **Orkestratör main'de `make smoke`'u yeniden çalıştırdı:** PASS.
    - 979 SMS / 877 e-posta kabul edildi, 0 mükerrer; rastgele 429'lar ve kayıp ack replay'leri absorbe edildi.
    - Onaydan 17,9 sn sonra tamamlandı; test 22,9 sn; build dahil 56 sn.
    - Throttle testi nginx üzerinden istemci başına sayımı kanıtlıyor; `TRUSTED_PROXIES=""` ile mutasyon kontrolü yapıldı.
  - **Yeniden başlatma gözlemleri:**
    - gönderim ortasında `restart api worker` hiçbir şeye mal olmuyor.
    - Gönderim ortasında SIGKILL yaklaşık bir `RESCUE_STUCK_AFTER` penceresine (60 sn) mal oluyor, ardından 0 mükerrerle tamamlanıyor. README'de; T12 daha fazlasını ölçüyor.
  - **Spec'in 6. satırı ("api logu istemci IP'sini gösterir") yanlıştı:** api tasarım gereği istemci adreslerini hiç loglamıyor. Bunun yerine davranışla kanıtlanıyor.
  - **Compose v2.15.1 tuhaflığı:** tekrarlanan bir `up --build` bazen servisleri yeniden oluşturuyor. Zararsız.
  - **README güncellendi:** çalıştırma bölümü, port tablosu, AI1/AI2/F2/DL2 satırları, durum, yapılmayanlar.
  - **FE2b eşlik tuzağı (Go `AnalyzeSMS` ile tarayıcı `counterGSM`):**
    - 83 vakanın hepsinde karakterler, kodlama ve birimler uyuştu; `parts` 5 vakada farklıydı.
    - Go `ceil(units/perPart)` kullanıyordu. Bir cihaz bir GSM kaçış çiftini veya bir surrogate çiftini asla bölmez; bu yüzden gerçek sayım açgözlü paketlemedir. Go ayrıca boş metne 1 parça veriyordu.
    - **Karar (orkestratör, uygulama ayrıntısı):** Go, cihaz ve onaylanmış `motion.js` gibi açgözlü paketliyor; boş = 0 parça. C1 etkilenmiyor (karakterler ve birimler uyuştu).
    - Go değişikliğini FE2b uygulayıcısı önce test yazarak yapıyor.
  - **Ders:** diller arası bir golden dosya ucuzdur ve her iki tarafın kendi testlerinin geçtiği gerçek bir faturalama sayım hatasını yakaladı.

- **2026-11-27 — Danışmanın T9b spec'i incelemesi SDK düzeyindeki kusurları yakaladı; T9b gönderildi.**
  - **Fable, `anthropic-sdk-go` v1.84.0'ın kaynağını okudu; orkestratör alıntılanan satırları nokta kontrolüyle doğruladı.** Spec'imdeki gerçek kusurlar:
    1. **Stream ortasındaki SSE `error` olayları 200 durum kodu taşır.** Önce `err.Type()`'a, ardından duruma göre sınıflandırın.
    2. **SDK, `param.Override` JSON'unu HTML kaçışlaması açık olarak sıkıştırılmış biçimde yeniden kodluyor** (`EscapeHTMLByDefault = true`). `Raw` stdlib varsayılanlarıyla oluşturuluyor; böylece yeniden kodlama etkisiz ve bayt bayt aynı replay korunuyor.
    3. **`Accumulate`, kesik araç girdisini sessizce `{}` olarak yeniden yazıyor.** `Raw` ve girdiler, asla accumulator'dan değil, olaylardan blok indeksine göre oluşturuluyor.
    4. **`input_transformations` `message_start` üzerinde geliyor** (bir fallback'ten sonra ayrıca `message_delta`).
    5. **`NewClient`, `ANTHROPIC_*` ortam değişkenlerini otomatik yüklüyor** (base URL ve auth token dahil). `WithoutEnvironmentDefaults` + açık bir anahtar kullanın.
    6. SDK'nın deneme başına zaman aşımı ile çağıranın ctx'i.
    7. 402/408/409 satırları.
    8. Gerçek zamanlı SDK backoff'u: fixture'lar `Retry-After-Ms: 0` gönderiyor.
    9. **Değerlendirme `prefix_mismatch_behavior: error` ile çalışıyor,** boş dönüşümleri ve tur başına önbellek okumalarını doğruluyor ve Postgres'ten yeniden yüklenen bir refine içeriyor.
  - **Ayrıca doğrulandı:** `role: "system"` SDK'da tipli (`BetaMessageParamRoleSystem`); bu yüzden ham bir override gerekmiyor.
  - **Onaylandığı gibi korundu:** 1h/1h önbellekleme. Danışmanın daha ucuz olduğunu tahmin ettiği 5 dakikalık bir kuyruğun önerilip önerilmeyeceğine canlı değerlendirmenin sayıları karar verecek.
  - **README için kaydedildi:** sunucu tarafında refusal fallback'i yok (bir fallback modeli Opus 5.5 thinking bloklarını okuyamaz; parmak izi modeli sabitliyor).
  - **Ders (yine):** SDK davranışı API kuralları kadar önemlidir. Danışmana yalnızca belgeleri değil, bir spec'in dayandığı SDK kaynağını da okutun.

- **2026-11-27 — FE2a birleştirildi (tipli hareket kütüphanesi); T13, FE2b başladı; T9b spec'i danışman incelemesinde.**
  - **FE2a:** `web/src/motion/`, onaylanmış `motion.js`'i aynı zamanlamalar, easing'ler, nihai durumlar, iptal ve azaltılmış hareketle port ediyor; enjekte edilebilir bir kare saati.
    - Diferansiyel testler özgün kaynağı port'un yanında aynı sahte saatle çalıştırıyor ve DOM'u her karede karşılaştırıyor.
    - counterGSM sınırlarda, 1.280'in altındaki her kod noktasında ve 600 tohumlanmış metinde karşılaştırılıyor.
    - 346 test; elle yapılmış ~59 mutasyonun hepsi öldürüldü.
  - **main üzerinde doğrulandı:** `make web-test` (462), `make web-lint`.
  - **Kabul edilen sapmalar:**
    - ikinci bir modül durumu parçası (kare saati dikişi)
    - `upgrade()` artık otomatik çalışmıyor
    - expando'lar yerine Symbol anahtarlı eleman durumu
    - bağlamsız bir takımyıldız hata fırlatmıyor
    - bir koruma testiyle 73 KB'lık bayt bayt aynı bir kaynak fixture'ı (web container'ı yalnızca `web/`'i mount ediyor)
  - **FE2b'ye:** `SlipStep.ms` isteğe bağlı; taşıma bandı `destroy()`'dan sonra `finish()`/`run()`'ı yok sayıyor.
  - **FE2b:** Vue bileşen seti (işaretleme = galerininki), yalnızca geliştirmeye özel bir galeri rotası ve bir **Go ↔ tarayıcı SMS sayacı eşliği** golden dosyası (Go yazıyor, TS kontrol ediyor; bir uyuşmazlık görevi durdurur).
  - **FE2c (sıradaki):** canlı ekranların ilerlemeyi asla simüle etmemesi için stream güdümlü modlar:
    - taşıma bandı gerçek snapshot sayımlarını izler
    - yönlendirme fişi compose `step` olaylarını izler
    - bant, stream edilen metni geldikçe basar
    - takımyıldız sayımlardan aydınlanır
  - **T13 devam ediyor:** huni (önek + birini dışarıda bırak), örnek, istatistikler (etiketli nedenler, denemeler, gecikme yüzdelikleri, saniye başına bir seri), sağlayıcının ölçtüğü `max_in_any_second` (kayan pencere) ve sistem uzantısı (postgres ve worker yoklamaları, River kuyruk derinliği, pacer durumu).
  - **T9b spec'i yazıldı** (`llm.LLM` arkasında Anthropic istemcisi; kaydedici ve canlı değerlendirme yapıldı ama kullanıcının anahtarı olmadan çalıştırılmadı). Fable danışmanı onu gönderimden önce inceliyor.
  - **Henüz `.env` yok,** dolayısıyla anahtar yok. Cassette ve canlı değerlendirme kullanıcının anahtarını ve onayını bekliyor.

- **2026-11-27 — T10a birleştirildi (api kablolaması + süreç içi walking skeleton); T10b başladı.**
  - **T10a:** `cmd/app`'in api rolü, ürün API'sinin ihtiyaç duyduğu her şeyi oluşturuyor:
    - crm istemcisi + katalog önbelleği (60 sn içinde başlangıç yeniden denemeleri; 4xx hemen başarısız olur; bir yenileme hatası eski snapshot'ı korur)
    - `TRUSTED_PROXIES` ile kimlik doğrulama (yalnızca CIDR'ler; iki kez gelen `X-Real-IP` eşe geri düşer)
    - onay, kampanya API'si, composer motoru (demo LLM; `LLM_MODE=anthropic` T9b'ye kadar reddediliyor), runner, canlı hub, imzalı callback'ler
    - bağımlılık sırasına göre kapanış (runner → hub → catalog), goleak temiz
  - **Yeni API yüzeyi:**
    - `GET /v1/app` (ortam, LLM, kullanıcı, hedef hızlarla `pacing`)
    - kampanyalarda `composing`; bir compose lease'i canlıyken approve ve PATCH 409 döndürür
    - `GET /v1/campaigns/{id}/provider-stats` (başarısız bir kanal `null`)
  - **Walking skeleton testi** (`cmd/app/skeleton_test.go`, ~5 sn): giriş → oluştur → SSE üzerinden compose → onayla → gerçek servis handler'ları üzerinden hızı ayarlanmış gönderimler → imzalı callback'ler → tamamlandı; `duplicate_recipients: 0`.
    - Mutasyon kontrolü, yanlış secret ile doğrulanan callback'lerin reconciler tarafından maskelendiğini buldu. Test artık kanal başına `callbacks_total{result="applied"}` ve hiçbir reconcile etkinliği olmadığını doğruluyor.
  - **main üzerinde doğrulandı:** `-race` ile tam Go paketi, lint 0, `docker compose config -q`.
  - **Notlar:**
    - Motorun araç şeması başlangıçta katalogdan oluşturuluyor; yeni bir şehir yeniden başlatma gerektiriyor (kabul edildi).
    - api/worker üzerindeki `stop_grace_period` T10b'ye gidiyor.
    - `provider.Stats` ve `contract.Stats` bir eşlik testiyle iki ayrı tip; ileride alias yapılmalı.
    - Distroless imajda zoneinfo olmadığı için `import _ "time/tzdata"`.
  - **T10b gönderildi:** `crm seed --if-empty`, yayımlanan tek port olarak `web` servisi, `make up/down/smoke`, nginx üzerinden bir smoke testi, artı gönderim ortasında yeniden başlatma gözlemi.
  - **Ana makine notu:** bu Docker ana makinesi başka bir projenin container'larını da çalıştırıyor (`supabase_*`). Uygulayıcılara bunlara asla dokunmamaları söylendi.

- **2026-11-27 — FE1 birleştirildi (Vue iskeleti); FE2a başladı.**
  - **FE1:** `web/` içinde:
    - Vite + Vue 3 + TS + Pinia + Router + Vitest, tam sürümle sabitlenmiş, kendi sunucumuzda barındırılan yazı tipleri
    - tüm sözleşme için tipli bir istemci; bir WHATWG SSE ayrıştırıcısı (parça sınırları her yerde olabilir)
    - `composeStream` (fetch ile stream edilen POST) ve `liveStream` (EventSource)
    - oturum store'u + guard; ortam/LLM rozetleri ve mock LLM bandıyla onaylanmış kabuk
    - nginx (SSE için güvenli, `X-Real-IP`'yi üzerine yazar, `/internal` proxy'lenmez)
    - 116 test, elle yapılmış 24 mutasyon öldürüldü
  - **main üzerinde doğrulandı:** `make web-test` (116), `make web-lint`, Go lint 0.
  - **Ortam güncellemesi:** bugün `node:22-alpine` ve `nginx:1.27-alpine` için `docker pull` çalıştı; web imajı build edildi ve sağlıklı çalıştı.
  - **Kabul edilen sapmalar:**
    - TS 6.0.3 (typescript-eslint peer aralığı)
    - jsdom 29 (ana makinede Node 22.14)
    - kök `./...`'nin `node_modules`'u atlaması için iç içe bir `web/go.mod` (bir npm paketi Go kodu içeriyor)
    - `liveStream`'in isteğe bağlı `onState`'i
  - **Açık maddeler:**
    - FE3'ün girişi yalnızca aynı uygulamaya ait `next` yollarına izin vermeli (`//` yok, open redirect yok).
    - Yalnızca geliştirmeye ait 5 orta düzey `npm audit` bulgusu (@vue/test-utils üzerinden).
    - Ana makinedeki Node 22.14'te EBADENGINE uyarıları (container'daki Node daha yeni).
  - **T10a'dan Onay ETA'sı için `/v1/app`'e `pacing` hızlarını eklemesi istendi.**
  - **FE2a:** `motion.js`'i tipli modüllere port etmek; özgün kaynağa karşı counterGSM eşliğiyle.

- **2026-11-27 — T6b-2 (kampanya API'si) ve T9a-3 (compose çalıştırıcısı) birleştirildi; Gate A eklemelerle onaylandı (D-018); frontend yığınına karar verildi (D-019); T10a ve FE1 başladı.**
  - **T6b-2:** arayüz sözleşmesi.
    - oluşturma, listeleme (toplamlar tek sorguda), getirme, doğrulamalı PATCH, bir dry-run kontrolü, onay (onaylayan, oturumdaki kullanıcı)
    - mesajlar ve zaman çizelgeleri, `/v1/system` yoklamaları
    - bir `delivery_events(message_id)` index'i dahil 00006 migration'ı
  - **T9a-3:** compose çalıştırmaları.
    - bir lease; `bytea` olarak bayt bayt konuşma depolama; bir parmak izi sıfırlaması
    - SSE ile ayrık (detached) çalıştırma; tek transaction'da bitiş; başarısız çalıştırmalar yalnızca kendi kayıtlarını yazar
    - `CheckInvariants` 5. kural (system yerleşimi)
  - **Yüke duyarlı iki test yarışı orkestratör tarafından düzeltildi** (yalnızca test):
    - Pacer'ın `FabricateNowAfterSleep` dikişi, gerçek DB saatine yükseltilmiş bir duraklamayı uydurulmuş bir now ile karşılaştırıyordu.
    - İzin metrikleri testi, sayaçları SMS batch'i yanıt vermeden önce okuyordu.
    - Yük 18–22'de 60×/300× zorlandı; tam paket yeşil.
  - **Gate A (D-018):** mock'lar onaylandı; kullanıcı "daha içgörülü içerik ve karakter" istiyor. Eklemeler onaylanmış ekranların içinde kalıyor (`docs/plan/frontend-plan.md` §3).
  - **Gate B (D-019):** Vite + TS + Pinia; ayrı bir nginx `web` container'ı (giriş throttle'ı ve SSE için güvenli proxy'leme için `TRUSTED_PROXIES` gerektirir); three.js ile bir landing.
  - **Bir giriş ekranı** (D-017'den sonra yeni) mock'landı ve yayımlandı (`app-signin.html`, artifact v2), onay bekliyor. FE3 geliştiricisi onu bekliyor.
  - **Devam eden:**
    - T10a: api kablolaması + `/v1/app`, `composing` bayrağı, lease sırasında approve 409, provider-stats, güvenilir proxy'ler
    - FE1: Vue iskeleti, tipli istemci, stream okuyucuları, kabuk, nginx, Makefile
  - **Sıradaki:**
    - T10b: `web` servisiyle compose, tek seferlik bir `crm seed --if-empty`, smoke testi
    - FE2: tasarım sistemi
    - T13: içgörü endpoint'leri
    - T9b: Anthropic
  - **Sonrası için notlar:**
    - `crm seed` boş olmayan bir DB'de `ErrAlreadySeeded` döndürüyor; bu yüzden tek seferlik servis `--if-empty` gerektiriyor.
    - Composing sırasında approve 409 döndürmeli (T10a'da).
    - Ölçekte filtrelenmiş mesaj listeleri için `(campaign_id, state, id)` index'i: T12'de ölçülecek.

- **2026-11-27 — T7c birleştirildi (geç slot koruması); hız testindeki kararsızlık çözüldü.**
  - **Koruma:** slotuna kadar uyuduktan sonra pacer, DB saatini slotla karşılaştırıyor. 30 ms'den fazla geç → slottan vazgeç ve yeniden al (en fazla 3 kez), ardından kısa bir snooze.
  - **Ölçüldü, yanında üç paket döngüde çalışırken `-count=10`:**
    - önce: en yoğun saniye 94–106, 2 ihlalle
    - sonra: 88–100, ihlal yok (100 = üst sınırda, yük 27'de)
  - **Maliyet**, CPU açlığı altında gönderim hızı (~64/sn'ye kadar). Orkestratör uçtan uca testin tabanını 80'den 70/sn'ye düşürdü, ölçümler bir yorumda: gereksinim üst sınırdır, taban yalnızca pacer'ın aşırı kısmadığını kontrol eder. Üç sakin yeniden çalıştırma: en yoğun saniye 93, 84–90/sn.
  - **Kalan korumasız gecikme** mark-sending yazması + HTTP. Bunu kapatmak `Wait` sözleşmesini değiştirirdi; ölçmesi T12'ye bırakıldı.
  - README'nin S1 satırı koruma ve sayılarla güncellendi.

- **2026-11-27 — T9a-2 (composer döngüsü) ve T9a-4 (demo LLM) birleştirildi; T9a-3 başladı.**
  - **T9a-2:**
    - motor, beş araç, birebir araç açıklamaları, sıralı propose özellikleri, prompt v1 (golden testli)
    - her stop reason ve bütçe ele alındı
    - başarısız bir çalıştırma hiçbir şey eklemez (kabul edildi: kısmi bir geçmiş yeniden oynatılamaz hâle gelebilirdi)
    - 44 mutant öldürüldü
    - her test `CheckInvariants`'ı, system mesajı yerleşimini ve olay protokolünü kontrol ediyor
  - **T9a-4:**
    - durumsuz, deterministik bir demo LLM (TR/EN sezgiselleri, sepet/genel × kısa/standart/samimi şablonlar)
    - her öneri `proposal.Validate`'ten geçiyor; özet "Demo modu: … Claude değil" diyor
    - bir refine, metni elle yapılan düzenlemelerin üzerine yeniden üretiyor (README notu)
  - **`main`'de kararsız test:** `sender/TestRate_TheCapHoldsEndToEndThroughRiver`, T9a-4 birleştirmesinden sonra bir kez başarısız oldu (yük ~28'de, dört paket çalışırken e-postada 101 varış) ve T9a-2 birleştirmesinden sonra geçti. Düzeltme T7c (devam ediyor). O gelene kadar `main` "bilinen, yüke duyarlı bir kararsız test dışında yeşil".
  - **T9a-3 spec eklemeleri:**
    - başarısız bir çalıştırma → yalnızca çalıştırma kaydı + lease serbest bırakma
    - system mesajı yerleşim kontrolü `llm.CheckInvariants`'a taşındı
  - **Devam eden:** T6b-2 (kampanya API'si), T7c (pacer koruması), T9a-3 (runner).

- **2026-11-27 — T9a-1 birleştirildi (composer temelleri); T9a-2 başladı; danışman prompt'u inceledi.**
  - **T9a-1:**
    - `composer/llm`: nötr tipler; her isteği kaydeden betiklenmiş bir mock; `CheckInvariants`.
    - `composer/jsonscan`: yaklaşık 2,3M çalıştırma boyunca fuzz edilmiş, stream eden bir alan tarayıcısı.
    - `composer/proposal`: AI1 hattı.
    - **Takip:** `content.ValidateChannels` her kanalı kendi kitlesinin en uzun adıyla boyutlandırıyor ve **hem composer hem onay onu çağırıyor**. Bir eşlik testi ikisini 11 vaka üzerinde çalıştırıyor. `segment.FoldKey` dışa aktarıldı; böylece tek bir Türkçe katlama (fold) var.
  - **Danışmanın T9a-2 ve prompt v1 incelemesi, skill'de doğrulanmış gerçek API kuralı kusurları yakaladı:**
    - Konuşma ortasındaki bir `role: system` mesajı bir user mesajını izlemeli ve sonda olmalı. Spec'im onu tool_result'lardan önce koyuyordu; bu 400 olurdu.
    - Kullanıcı metni bir `tool_result` içine girmemeli. Pazarlamacının yanıtı artık nötr bir sonuçtan sonra kullanıcı metni olarak gidiyor (D-015 değiştirildi).
    - Prompt artık Claude'un çıkaramayacağı sınırları belirtiyor (ad ≤80, özet ≤400, kullanılmayan bir kanal için boş alanlar), UCS-2 bilgisini ve "imza/izin geri çekme/uydurma bağlantı yok" kuralını.
    - Araç açıklamaları birebir, `propose_campaign`'in özellikleri sıralı ve geçersiz JSON'un kendi bütçesi var.
    - Danışmanı da düzelttim: ö ve ü GSM-7'de **var**. Yalnızca ç ğ ı İ ş UCS-2'yi zorunlu kılıyor.
  - **Ders:** API yerleşim kuralları yalnızca tool-use belgelerinde değil, `prompt-caching.md` ve `model-migration.md` içinde de yer alıyor. Her istek biçimi kararını danışmana bunlara karşı kontrol ettirin.

- **2026-11-27 — T3c ve T6b-1 birleştirildi (git worktree'leri üzerinden ilk birleştirmeler); T7c başladı.**
  - **T3c (müşteri koşulu, D-016):**
    - doğrulayıcı ve derleyici tarafından paylaşılan tek bir katı UUID yazımı (`segment.ParseCustomerID`)
    - kimlikler tekilleştiriliyor ve koşullar arasında kesiştiriliyor
    - `MaxCustomerIDs` 0 olduğunda araç şeması varyantı çıkarılıyor
    - `c.id = ANY($n::uuid[])`
    - 14 mutant öldürüldü; fuzzer'lar genişletildi
  - **T6b-1 (demo girişi, D-017):**
    - `internal/auth`: katı base64 bir HMAC çerezi; erken çıkış olmadan mevcut ve rotasyon secret'ına karşı doğrulanıyor
    - `net/http.CrossOriginProtection` üzerinden aynı köken kontrolleri
    - denemeleri başladıkları anda sayan bir throttle (paralel tahminlerde kesin), sınırlı bir LRU'da (10 bin) tutuluyor
    - %99 kapsam; 24 mutant öldürüldü
  - **Kablolama ve frontend için not:** throttle `RemoteAddr`'a göre anahtarlanıyor. Bir reverse proxy arkasında her tarayıcı tek bir bütçeyi paylaşır. Tek kullanıcılı demo için kabul edilebilir; README.
  - **Uygulayıcıların iki kez gördüğü kararsız test:** `sender/TestRate_TheCapHoldsEndToEndThroughRiver`, yük ortalaması ~20'de (paralel ajanlar) bir saniyede 102 ve 104 varışa ulaştı. Geç bir gönderim (CPU veya havuz çekişmesi nedeniyle geç uyandırılmış), sonraki bir saniyeye, zamanında yapılan gönderimlerin yanına düşüyor.
    - T7c: pacer, slotunun 30 ms'den fazla gerisindeyse göndermek yerine yeniden alıyor; ayrıca kanıt olarak bir `pacer_late_seconds` histogramı.

- **2026-11-27 — Gate B yanıtlandı; yerel commit'lere izin verildi; başlangıç commit'i yapıldı.**
  - **Kullanıcının yanıtları:**
    - composer tasarımı v2 önerildiği gibi onaylandı (D-015)
    - `customer` koşulunu ekle (D-016)
    - tarayıcı kimlik doğrulaması = imzalı bir HttpOnly çerezle basit demo girişi (D-017)
    - yerel commit'ler evet, asla push yok
  - **Başlangıç commit'i `377ee14`** (T1–T8c, belgeler). Onaylanmamış nihai mockup'lar (`docs/design/final/`) Gate A'ya kadar izlenmeyen dosyalar olarak kalıyor.
  - **Sıradaki, paralel worktree'lerde:**
    - T3c: müşteri koşulu
    - T6b-1: demo girişi (`internal/auth`)
    - T9a-1: composer temelleri (LLM arayüzü + betiklenmiş mock, JSON tarayıcı, öneri doğrulama)
  - **Composer üç göreve bölündü:**
    - T9a-1: temeller
    - T9a-2: araç döngüsü, araçlar, prompt ve metrikler
    - T9a-3: kalıcılık + lease + SSE endpoint'i + demo mock'u
  - **Ardından:**
    - T6b-2: kampanya API'si + mount etme
    - T9b: Anthropic uygulaması
    - T10: walking skeleton

- **2026-11-27 — T8c birleştirildi (kayıp callback reconciler'ı).** Tam paket (`-race`), vet, lint ve compose temizdi.
  - **Ne yapıyor:**
    - Yalnızca lider üzerinde çalışan periyodik bir job (30 sn), `accepted` durumunda takılı kalan mesajları (2 dk'dan fazla, kısmi index) sağlayıcıya soruyor ve yanıtı `reconcile:<id>:<status>` olay kimlikleriyle `ApplyDeliveryEvent` üzerinden uyguluyor.
    - **Düzeltme döngüsü:**
      - `messages.reconcile_checked_at` ile rotasyon; böylece kalıcı olarak takılı mesajlar daha yenilerini aç bırakamıyor
      - 24 sa sonra vazgeçme (`RECONCILE_GIVE_UP_AFTER`) → `undelivered` / `status_unknown`; böylece bir kampanya her zaman tamamlanabiliyor; erişilemeyen bir sağlayıcıda asla
      - 401/403 kanalı tek bir ERROR ile durduruyor, çünkü bir yapılandırma sorunu anlamına geliyorlar
  - **Backend'in gönderim tarafı tamamlandı:** CRM, onay/materialise, hızı ayarlanmış idempotent gönderim worker'ı, mock sağlayıcılar, callback'ler, tamamlama, reconciler, canlı akış.
  - **Hâlâ yapılacak:** kampanya HTTP API'si (T6b), composer (T9a/T9b), canlı hub ve callback'lerin `cmd/app`'te mount edilmesi, Vue frontend'i, walking skeleton (T10), UAT (T11), yük testleri (T12). T12 dışındakilerin hepsi Gate A/B yanıtlarını bekliyor.

- **2026-11-27 — README taslağı yazıldı; T8c (kayıp callback reconciler'ı) başladı.**
  - `README.md` çalıştırma, test, mimari, bir gereksinim → mekanizma → kanıt tablosu, yapay zekâ çıktısının nasıl doğrulandığı ve "Henüz yapılmayanlar" bölümlerini kapsıyor. Yalnızca bugün doğru olanı söylüyor ve her parça geldikçe güncelleniyor (DL4).
  - **T8c:** yalnızca lider üzerinde çalışan periyodik bir job, `accepted` durumunda takılı kalan mesajlar için sağlayıcıyı yokluyor ve yanıtı `reconcile:<id>:<status>` sentetik olay kimlikleriyle tam olarak bir kez uyguluyor. Bu olmadan kaybolan tek bir callback, bir kampanyayı sonsuza dek `sending` durumunda tutar.

- **2026-11-27 — T8b birleştirildi (canlı durum hub'ı + SSE).** Birleştirilmiş ağaçta tam paket (`-race`, `goleak`) ve lint yeşildi.
  - **Ne yapıyor:**
    - api süreci başına bir LISTEN bağlantısı. Kaybedildiğinde kapatılıp backoff ile değiştiriliyor ve izlenen her kampanya yeniden okunuyor.
    - Tick başına kampanya başına tek paylaşılan okumayla 250 ms'lik bir debounce.
    - Worker'ın sessiz geçişlerini kapsayan, `approving` ve `sending` kampanyaları için 2 sn'lik bir heartbeat.
    - Abone başına en son kazanır tamponu.
    - Her yazmada yazma son tarihini uzatan bir SSE handler'ı.
  - **Testlerdeki tek gerçek zamanlı bekleme** (300 ms, `WriteTimeout`'u geçen bir SSE yazma son tarihi) kabul edildi: son tarihler duvar saati anlarıdır ve bekleme testin geçmesini yalnızca daha kesin kılabilir.
  - **T6b'ye taşınacaklar:**
    - `live.RoutePattern`'i api'nin ana sunucusuna mount et
    - `hub.Run`'ı kök ctx üzerinde çalıştır
    - tutulan LISTEN bağlantısı için `DB_MAX_CONNS` +1
    - `EventSource` `Authorization` gönderemez (kimlik doğrulama kararıyla ilgili)
    - 503'ler `Retry-After` taşır
  - **README için sonraki adımlar:** LISTEN bağlantısında ping yok; bu yüzden yarı açık bir TCP bağlantısı yalnızca işletim sistemi keepalive'ı ile tespit ediliyor (heartbeat yine de aktif kampanyaları kapsıyor). Aynı heartbeat snapshot'ları bastırılmıyor.

- **2026-11-27 — T4b birleştirildi (mock gerçekçiliği); T8b (canlı hub + SSE) başladı.** Birleştirilmiş ağaçta tam paket (`-race`) ve lint yeşildi.
  - **Mock'un artık yaptıkları:**
    - kendi GCRA hız sınırı (varsayılan 120/sn; burst = limit/10; bir replay sınırlayıcıyı atlar)
    - tohumlanmış hatalar: gecikme 20–120 ms, %0,2 rastgele 429, %1 5xx, %0,5 kayıp ack (saklanır, sonra 503)
    - temiz çalıştırmalar için `MOCK_FAULTS=off`
    - alıcı düzeyinde sayaçlar: `GET /v1/stats?campaign_id=` mükerrer alıcıları ve kayıp ack sonrası replay'leri döndürüyor, index destekli
    - bir test, uygulamanın gerçek `providerclient`'ını ona karşı çalıştırıyor
  - **Düzeltme döngüsü:** seed'in `+90555%07d` numaraları sihirli soneklerle çakışıyordu (100 bin müşteride yaklaşık 10). Sihirli SMS artık ayrılmış `+90500` önekini gerektiriyor. Bir test gerçek 100 binlik seed'i üretiyor ve hiçbirinin sihirli olmadığını kanıtlıyor.
  - **Orkestratörün yapılandırma değişikliği:** compose, `MOCK_*`'u bir `x-mock-env` anchor'u üzerinden iki sağlayıcı servisine de geçiriyor ve `.env.example` ayarları ve sihirli alıcıları belgeliyor.
  - **README'de belirtilecekler:**
    - Filtrelenmemiş `/v1/stats` doğası gereği bir tarama; yük harness'leri `campaign_id` geçiriyor.
    - Bazı sayaçlar (`rejected`, `rate_limited`, `5xx`) süreç başlangıcından beri bellekte tutuluyor ve kampanya başına değil.

- **2026-11-27 — T6d birleştirildi (başarısız bir kampanya kuyruktaki gönderimlerini durdurur; pacer bağlandı; boyutlandırma).** Tam paket (`-race`), vet, lint ve compose temizdi.
  - `store.FailQueuedMessages`, kampanyanın başarısızlığıyla aynı transaction'da çalışıyor. Gerçek bir kusur önce kırmızı olarak gösterildi: gönderici, başarısız bir kampanyanın mesajları için sağlayıcıyı iki kez çağırmıştı.
  - Worker rolü pacer'ı `SMS_RATE_PER_SEC`, `EMAIL_RATE_PER_SEC` (100), `PACER_HEADROOM` (varsayılan 0.10) ve `PACER_HORIZON` (500 ms) değerlerinden oluşturuyor. Kablolama testi, bir gönderimin bir pacer slotu aldığını doğruluyor.
  - Worker'lar varsayılan olarak kuyruk başına 64. Compose worker'ında `DB_MAX_CONNS` 160 ve `DB_MIN_CONNS` 64 (yeni; ≤ max olarak doğrulanıyor).
  - **T4b (mock gerçekçiliği)** düzeltme döngüsünde. Seed'in `+90555%07d` numaraları sihirli soneklerle çakışıyor (yaklaşık 10 binde 1); bu yüzden sihirli SMS numaraları ayrılmış bir `+90500` önekine taşınıyor.

- **2026-11-27 — T6c (onay + materialise + worker kablolaması) ve T7b (pacer) birleştirildi; T6d takibi çalışıyor.** Birleştirilmiş ağaçta tam paket (`-race`), vet, lint, `docker compose config` ve `go mod tidy` temizdi.
  - **T6c:**
    - `approval.Service.Approve`: taze bir sayım, yalnızca etkin kanallar üzerinde en kötü durum C1 ve transaction içi sürüm yeniden kontrolüyle tek bir transaction.
    - Tek sayfalık job'lardan oluşan bir materialise zinciri: satır kilidi "tüm kanallar bitti" kararını güvenli kılıyor; idempotent yeniden çalıştırmalar; render koruması; sıfır gönderimli tamamlama; son denemede başarısız bir kampanya.
    - `TransitionCampaign` NOTIFY gönderiyor.
    - Worker rolü tamamlandı: materialise, gönderim ve tamamlama taraması; kuyruğa almak için yalnızca ekleme yapan bir istemci; kapanış sırası River → batcher → havuz.
    - 5–9 numaralı satırlar stub-önce değil, mutasyonla kırmızı yapıldı. Bu açıklandı ve kabul edildi; her mutasyon kendi doğrulamalarında başarısız oldu.
  - **T7b:** varsayılan headroom 0.10 ve 429 duraklamasının 250 ms'lik bir tabanı var. Üst sınır her uçtan uca çalıştırmada korundu (en yoğun saniye 93–95).
  - **T6d (takip, aynı uygulayıcı):**
    1. Başarısız bir kampanya, hâlâ `queued` olan mesajlarını `failed`/`campaign_failed`'e taşır. Bu, T6c'nin 1. açık sorusuydu: aksi hâlde yarı yolda başarısız olan bir kampanya göndermeye devam ederdi.
    2. Pacer'ı worker rolüne bağla.
    3. Boyutlandırma: kuyruk başına 64 worker; `DB_MAX_CONNS` 160; yeni bir `DB_MIN_CONNS` (worker için 64).
- **2026-11-26 — T7b (pacer) incelendi; küçük bir düzeltme döngüsü çalışıyor.**
  - **Onaylanmış planın §3.3 SQL'inde gerçek kusur bulundu.** Veri değiştiren bir CTE içeren tek bir ifadede dıştaki `SELECT`, ifadeden *önceki* snapshot'ı okur. Bu yüzden satır kilidini bekledikten sonra reddedilen bir istek bayat bir `next_slot` bildiriyordu: yaklaşık 500 ms yerine 5 ms'lik bir snooze, yani snooze çalkantısı. Deterministik olarak yeniden üretildi ve düzeltildi: acquire `(slot, clock)` döndürüyor ve bir ret, durumu ikinci bir ifadede okuyor.
  - **Headroom.** Kuyruk başına 50 worker ile River üzerinden uçtan uca ölçüldü. %5'te (hedef 95/sn) en yoğun saniye yük altında 101–103'e ulaştı; %10'da 92–95'ti.
    - Karar: varsayılan headroom **0.10** (100/sn üst sınırı için hedef 90/sn), çünkü S1 katı bir üst sınır.
    - Ayrıca: 429 duraklamasına 250 ms taban.
  - **Kablolamaya (T6b/T10) taşınacaklar:**
    - Kuyruk başına 64 worker (≈ hız × ufuk + job süresi).
    - Havuzu ısıt ve boyutlandır: pgxpool `MinConns`, `DB_MAX_CONNS` ≈ 2 × worker + 10. Slotu için uyandırılan bir worker bağlantı için kuyrukta beklememeli.
    - Ortam değişkenleri: `SMS_RATE_PER_SEC`, `EMAIL_RATE_PER_SEC`, `PACER_HEADROOM`, `PACER_HORIZON`.
  - **Ders:** "planda onaylandı", "doğru" demek değildir. Eşzamanlılığı deterministik olarak yeniden üreten uygulayıcı testleri (bir rezervasyonu tutan açık bir transaction), SQL metninin incelenmesinin yakalayamadığını yakalar.
- **2026-11-26 — T7a tamamlandı (pacer olmadan gönderim worker'ı); T6c başladı.** İki inceleme geçişi ve bir düzeltme döngüsü. Orkestratör birleştirdi ve tam paketi (hepsi `ok`, `-race`), lint'i (0 sorun) ve `go mod tidy`'yi (temiz) yeniden çalıştırdı.
  - **Ne yapıyor:**
    - mesaj durumuna göre tekilleştirme
    - kapalı tarafta başarısız olan (fail closed), mikro batch'lenmiş bir izin yeniden kontrolü
    - bir deneme sınırı
    - render artı C1 kontrolü
    - pacer dikişi (T7b'ye kadar `NoPacer`)
    - `sending` olarak işaretle, ardından anahtar = mesaj kimliği ile gönder
    - sonuçlar: 202/replay → `accepted`; 429 → yeniden kuyruğa al + jitter'lı snooze (≥250 ms); 4xx → `failed` + `JobCancel`; 5xx → yeniden kuyruğa al + `NextRetry` backoff'u; son deneme → `failed`
  - **Uçtan uca:** enjekte edilmiş 503'ler ve kayıp ack'lerle gerçek River üzerinden 200 mesaj → her anahtar tam olarak bir kez kabul edildi. 31 mutant öldürüldü.
  - **Düzeltme döngüsü.** Kapanışta River, denemeyi yalnızca döndürülen hata `context.Canceled`'ı sarmalıyorsa geri veriyor (`isSoftStopCancelError`, River kaynağında doğrulandı). Kapanış anında, son denemede gelen bir 503 atılırdı ve hayalet bir `queued` mesajı bırakırdı; bu yüzden kampanya hiç tamamlanmazdı. Önce test yazılarak düzeltildi: worker `ctx.Err()`'i sarmalıyor.
  - **Kabul edilenler:**
    - Yeniden sıralanmış adımlar: tekilleştirme, izin, denemeler, render, pacer, sending olarak işaretleme. Gönderilmeyecek hiçbir şey slot almıyor. `backend-plan.md` §3.2/§3.3 güncellendi.
    - Son denemede `consent_unavailable` / `pacer_unavailable` başarısızlıkları.
    - Job'dan daha uzun yaşayan bir bağlamda kayıt tutma.
    - Yalnızca testlerin uyku olmadan senkronize olmak için okuduğu `waiters` sayaçları.
  - **TDD notu:** sender paketinin kırmızısı derleme düzeyindeydi; tüm testler koddan önce yazılmıştı ama tek tek değil. Mutasyon çalıştırması (31/31 öldürüldü) davranışsal kanıt yerine geçiyor. Gelecekteki spec'lerde uygulayıcılardan davranış başına doğrulama düzeyinde kırmızı isteyin.
  - **T6c eklemeleri:** worker rolünü tamamla. Yani `queue.Options` `PeriodicJobs` + tamamlanmış job saklama süresi; completer; `DB_MAX_CONNS=150`; Postgres `max_connections=300`; kapanış sırası River → batcher → havuz.
- **2026-11-26 — T8a tamamlandı (bir kez uygulanan imzalı callback'ler + tamamlama taraması).** İki inceleme geçişi de temiz; orkestratör birleştirdi ve tam paketi (hepsi `ok`, `-race`) ve lint'i (0 sorun) yeniden çalıştırdı.
  - **Neyi kanıtlıyor:**
    - Eşzamanlılık altında tam olarak bir kez: bir olayın 50 paralel kopyası 1 uygulandı, 49 mükerrer, 1 bildirim ve 1 yazma veriyor; bir audit trigger'ı ile sayıldı.
    - Yalnızca ileri: yarışan delivered ve undelivered bir kazanan ve bir bayat veriyor.
    - Sağlayıcının gerçek `Dispatcher`'ı handler ile birlikte çalışıyor.
    - Tarama, kimse job eklemeden River'ın liderinde çalışıyor.
    - Kapsamlı mutasyon kontrolleri.
  - **Kabul edilen sapmalar:**
    - Bir `campaigntest` yardımcı paketi.
    - Migration testi, sabit kodlanmış 2 yerine migration dosyalarını sayıyor.
    - Ek metrik `callback_signature_failures_total{reason}`.
    - JSON olmayan bir content type için 415.
    - Callback başına loglar Debug'da; `ignored` için Warn.
    - Completer hata durumunda başarısız olmak yerine iptal ediyor, çünkü sonraki tick yeniden denemedir.
    - Tarama aralığında 1 sn'lik bir taban (River'ın minimum benzersiz periyodu).
  - **T6b'ye (kablolama) taşınacaklar:**
    - api rolü `SMS_CALLBACK_SECRET` / `EMAIL_CALLBACK_SECRET` (+ `_NEXT`) gerektiriyor ve `callbacks.RoutePattern`'i mount ediyor.
    - Worker rolü `PeriodicJobs: [completer.PeriodicJob(COMPLETER_INTERVAL)]` gerektiriyor; bu, `queue.Options`'a `PeriodicJobs` eklemek ve workers paketinde `completer.NewWorker` demek.
    - River'ın `CompletedJobRetentionPeriod`'unu yaklaşık 1 dk'ya ayarla; böylece 2 sn'lik periyodik bir job günde ~43 bin satır bırakmaz.
  - **README için sonraki adımlar:**
    - `delivery_events` için saklama süresi job'u yok.
    - NOTIFY, kalıcı olmayan bir test Postgres'inde callback verim hızının yaklaşık %17'sine mal oluyor; T12 kalıcı bir Postgres üzerinde yeniden ölçer.
    - Callback rotası yayımlanan api portunda, HMAC ile korunuyor; T10'da iç porta taşınmalı.
- **2026-11-26 — Composer tasarımı v2 (Gate B, kullanıcıyı bekliyor): `docs/plan/composer-design.md`.**
  - **Danışmanın incelemesi** (Fable, 5,6 dk) gerçek kusurlar buldu; API iddialarını claude-api skill'inde doğruladıktan sonra hepsi benimsendi:
    1. **Taslak refine'da 400 alırdı.** Opus 5.5'te bir thinking imzası `system`'i, `tools`'u ve önceki her mesajı bağlar ve yeni hesaplarda bu zorunlu.
       - Düzeltme: system prompt'u dondur; dinamik bilgileri `messages` içine koy; assistant turlarını ham JSON olarak sakla; konuşma başına bir parmak izi tut; `drop_block` + beta `thinking-binding-controls-2026-08-01` gönder.
    2. **Ayrıştırılamayan eager araç girdisi** eklenmemeli; bunun yerine istek yeniden gönderilmeli.
    3. **Son turdaki her `tool_use` yanıtlanmalı,** `ask_marketer` dahil. Pazarlamacının yanıtı onun `tool_result`'ıdır.
    4. **`find_customer` kimseye ulaşamaz,** çünkü DSL'de kimlik koşulu yok. Bu, 5. karar olarak kullanıcıya gitti.
    5. **Çalıştırmalar için bir Postgres lease'i.** crm'in kapalı olması, Claude'a `is_error` olarak dönmek yerine çalıştırmayı başarısız kılar.
    6. **Önbellekleme:** system prompt üzerinde açık bir 1 saatlik işaretçi artı üst düzey otomatik önbellekleme.
    7. **Mock istekleri kaydeder,** böylece API'nin değişmezleri test edilebilir.
    8. **"Yapay zekâ çıktısını nasıl doğruluyoruz" sorusunun yanıtı olarak canlı bir mini değerlendirme ve kaydedilmiş bir cassette.**
  - **Ders:** danışmandan API iddialarını skill belgelerine karşı kontrol etmesini isteyin. En büyük yakalaması (korunan thinking), okumadığım bir API kuralıydı; tool-use belgelerinde değil, `model-migration.md` içinde.
- **2026-11-26 — T5b tamamlandı (crm HTTP API'si + `crmclient`); T8a başladı.**
  - **İnceleme:** iki geçiş de temiz. Orkestratör tüm üretim kodunu okudu, birleştirdi ve tam paketi (hepsi `ok`, `-race`), lint'i (0 sorun) ve `docker compose config`'i yeniden çalıştırdı.
  - **Kabul edilen sapmalar:**
    - `messaging/contract`'ı yansıtan, paylaşılan bir wire paketi olan `internal/crm/contract`.
    - Bir test sunucusu yardımcısı olan `internal/crm/apitest`.
    - `segment.Catalog` üzerinde json etiketleri.
    - Ayrık serve/seed yapılandırması: `crm seed` token gerektirmiyor.
    - `store.CustomerCount`.
    - Dışa aktarmanın `next`'i son bir boş sayfaya yol açabilir.
    - İki kanalın birden PATCH'i atomik değil, ancak geri çekmeler önce uygulanıyor; böylece kısmi bir hata müşteriyi izin vermemiş durumda bırakır (A2).
    - İstemci `*url.Error`'ı açıyor: arama URL'si arama terimini içeriyor.
  - **Gizlilik kontrolü:** erişim logu sorgu dizesini asla değil, yalnızca rota desenini kaydediyor ve gizlilik testi her rotayı tam zincir üzerinden çalıştırıyor.
  - **Açık sorularının yanıtları:**
    - `today` seed ile tutarlı olarak UTC kalıyor.
    - Sözleşme store'un sınırlarını yineliyor; sorun değil, çünkü bir test onların eşit olduğunu sabitliyor.
    - Atomik, çok kanallı bir izin güncellemesine şimdilik gerek yok.
    - `CRM_URL` / `CRM_API_TOKEN` api ve worker için zaten compose'da; T6c onları okuyor.
  - **Wire üzerindeki kural biçimi** `{"conditions":[{"type":"attribute","field":"city","op":"in","values":[…]}]}`.
  - **T8, ayrık dosyalarla T7a'nın yanında çalışabilmesi için bölündü:**
    - T8a: callback alımı + tamamlama taraması, yalnızca yeni dosyalar.
    - T8b: canlı hub + SSE.
    - T8c: kayıp callback'ler için reconciler.
    - `cmd/app` kablolaması → T6b; `TransitionCampaign` NOTIFY → T6c.
    - T6c, T7a'yı bekliyor, çünkü ikisi de `domain.go` ve `queue/args.go`'yu düzenliyor.
- **2026-11-26 — Nihai mockup'lar Gate A için yayımlandı; T4c, T5a, T6a birleştirildi; T5b ve T7a başladı.**
  - **Nihai mockup'lar** (D-014, Daylight Press): https://claude.ai/artifact/2j814SoH4MKU6rkkYuoF8N, kaynakları `docs/design/final/` içinde (onaylanana kadar stage edilmemiş).
    - Set: landing, kampanyalar, oluştur, incele, onayla, canlı, mesaj inceleyici, rapor, sistem, uç durumlar, tasarım sistemi galerisi ve akış sırasına göre bir hub sayfası.
    - Yayımlamadan önce her dosyayı baştan sona okudum. Ayrıca sistem sayfasının portlarını compose ile eşleşecek şekilde ve onay→canlı geçişini (`app-live.html#play`) düzelttim.
    - **Vue geliştirmesi için:** galerinin "rule checked" JSON'u temsilidir (iç içe `all`/`not`). Gerçek arayüz `internal/segment`'in düz AND listesini render etmeli.
  - **Birleştirilenler:** T4c (varsayılan `CALLBACK_MAX_ATTEMPTS` 8'e yükseltildi, yaklaşık 2 dk'lık yeniden deneme), T5a ve T6a.
    - Orkestratör birleştirilmiş ağaçta tüm paketi yeniden çalıştırdı: `-race` ile her paket `ok`, lint 0 sorun.
  - **T6a'nın açık noktaları ve her birinin gittiği yer:**
    - `approving → completed` kenarı, `GetCampaignForUpdate`, `MergeMaterializeCursor` ve yalnızca ekleme yapan bir istemci üzerinden ekleme → T6c spec'i ("Additions after T6a").
    - River, kayıtlı worker'ı olmayan bir job türünü eklemeyi reddediyor (`UnknownJobKindError`); bu yüzden T6c job'ları api rolünün istemcisi üzerinden ekliyor.
    - `sending → skipped`, `SendArgs.MaxAttempts` 6 ve `DB_MAX_CONNS` → T7a.
    - İki worker'ın `cmd/app` kablolaması → T6c.
  - **T7a tasarım notu:**
    - Ack'i kaybolmuş bir deneme ve ardından yeniden denemeden önce gelen bir izin geri çekmesi, sağlayıcı kabul etmiş olsa bile `skipped` veya `failed` ile biter. Kimse mesajı iki kez almaz; yalnızca raporlanan durum yanlış olabilir.
    - T8 reconciler'ı bunu kapsamalı ve README bundan bahsetmeli.
  - **Paralellik:** T5b ve T7a hiçbir paketi paylaşmıyor. T7a crm'e tüketici tarafındaki bir `ConsentSource` arayüzü üzerinden ulaşıyor; bu yüzden henüz `crmclient`'a ihtiyaç duymuyor.
- **2026-11-26 — T4a tamamlandı (sağlayıcı gönderim API'si, idempotency, sözleşme, istemci).** İncelemeden sonra kabul edildi; orkestratör `make test` ve `make lint`'i yeniden çalıştırdı.
  - **Orkestratör düzeltmesi, önce test:** istemci artık 408'i yeniden denenebilir `UnavailableError` olarak ele alıyor.
  - **Açık sorularına kararlar:**
    - `PROVIDER_MODE=prod`, T11'e kadar bir WARN ile başlamaya devam ediyor. Demo ve test asla prod kullanmıyor.
    - Uygulama `SMS_SERVICE_TOKEN` / `EMAIL_SERVICE_TOKEN`'ı (artı `*_URL`) okuyor.
    - Worker, `Retry-After: 0`'a kendi tabanını ve jitter'ını ekliyor (T7b).
  - **River v0.51.2 bilgileri, kaynağında doğrulandı:**
    - `JobSnooze` deneme olarak sayılmaz.
    - `RescueStuckJobsAfter` ≥ `JobTimeout` olmalı.
    - `InsertManyFastTx` var ve worker'lar `NextRetry` ve `Timeout`'u override edebilir.
  - **Materialisation, tek sayfalık job'lardan oluşan bir zincir olarak yeniden tasarlandı (T6c);** böylece hiçbir job uzun sürmüyor ve bir çökme yalnızca idempotent tek bir sayfaya mal oluyor.
- **2026-11-26 — T2, T3a, T3b tamamlandı ve birleştirildi.** Orkestratör `make test`'i (gerçek Postgres, tüm paketler) ve `make lint`'i (0 sorun) yeniden çalıştırdı.
  - **T2** postgres paketini, pgtest'i, üç binary'yi, Docker'ı ve compose'u getirdi; 6 servisin hepsi sağlıklı ve rol izolasyonu doğrulandı.
    - Kabul edilen sapmalar:
      - paylaşılan bir `internal/platform/service` başlatma katmanı
      - goose etrafında kendi advisory lock'u
      - `prod` modu kabul ediliyor ama T11'e kadar mock gibi davranıyor
  - **T3a** imzalama ve içeriği getirdi (mutasyonla kontrol edildi).
    - Açık soruları yanıtlandı: seçtiği ayrıştırılmış İ çifti doğru olan; `PerPart` kabul edildi. (Boş metin için `Parts=1` o zaman kabul edilmişti ve 2026-11-27'de yerini başkası aldı: boş = 0 parça.)
    - "Merhaba" yedeği tuhaf okunuyor ("Selam Merhaba"). crm'de `first_name` NOT NULL olduğu sürece önemsiz; adlar eksik olabilirse yeniden ele alınmalı.
  - **T3b** segment DSL'ini getirdi. Bir inceleme düzeltmesi, öznitelik çelişki kontrolünü mantıksal kurala çevirdi: birebir bir örtüşme yerine sonunda boş kalan izin verilmiş bir küme.
  - **Docker tuzağı:** eski Docker Desktop (20.10) `docker pull`'da takılıyor. T2 uygulayıcısı temel imajları elle indirdi ve `docker load` çalıştırdı. Kullanıcıya Docker Desktop'ı güncellemesi önerilmeli.
  - **Takipler:**
    - Yoklama rotaları Debug'da logluyor (T4a'ya eklendi).
    - `/metrics` yayımlanan api portunda sunuluyor; ops endpoint'leri T10'da iç bir yönetim portuna taşınmalı.
    - UAT bir egress ağı gerektiriyor (T11).
- **2026-11-25 — Tasarım yönü seçildi (D-014): C'nin görünümü + A'nın hareketi, uygulamanın tamamı uçtan uca.**
  - Kullanıcı, 1. tur mock'larının landing sayfasına odaklandığına dikkat çekti. Uygulama tüm gereksinim akışını (F1–F6 artı T1) kapsamalı ve animasyonlarında ve akışlarında yaratıcı olmalı.
  - Brief: `docs/design/final/brief.md`.
  - Yapım sırası:
    1. Aşama 1: paylaşılan `system.css` + `motion.js` + galeri (Opus).
    2. Aşama 2: landing, oluşturma akışı ve çalıştırma akışı sayfaları, paralel.
- **2026-11-25 — T1 tamamlandı; tasarım mock'ları yayımlandı.**
  - **T1 (platform paketleri).** İki inceleme geçişinden sonra kabul edildi; orkestratör `make test` ve `make lint`'i yeniden çalıştırdı (ikisi de yeşil, %98,4 kapsam). Uygulayıcı en riskli davranışları mutasyonla kontrol etti.
    - Kabul edilen sapmalar: `httpx.Observe`/`Observation`, `Chain` içinde rota yakalama, ek `Secret` maskeleme metotları, metot etiketi katlama.
    - Sonraki spec'lere taşınan takipler:
      - SSE handler'ları `WriteTimeout`'u uzatmalı ve kapanışı izlemeli (T8).
      - Bir `WriteDecodeError` yardımcısı ekle (T4a).
      - `Recover` panic değerini maskelemeden logluyor (kabul edildi, not edildi).
  - **Mock'lar.** A Work Order, B Instrument ve C Daylight Signal tek bir artifact olarak yayımlandı: https://claude.ai/artifact/R8VxXdKGwLADGP6J1pMd47. Kullanıcının seçimi bekleniyor (Gate A).
- **2026-11-25 — Mimari onaylandı; backend başladı; tasarım mock'ları hazırlanıyor.**
  - Kullanıcı, danışman incelemesinden sonra güncellenmiş hâliyle mimariyi onayladı. D-005…D-012 olarak kaydedildi, artı Go kütüphaneleri için D-013 (vetoya açık). Q1, D-010 ile çözüldü.
  - **Kullanıcının vurgusu:** en çok önem taşıyan konu, gönderim servisinin yük altında nasıl çalıştığı. Bu yüzden plan yük, stres ve kaos testleriyle bitiyor (`docs/plan/backend-plan.md` §6).
  - **Frontend:**
    - Üç tasarım dili mock'u (Gate A); her birinde kaydırdıkça değişen bir landing sayfası (kullanıcının referansı: digitalpanda.com). Paylaşılan brief: `docs/design/mock-brief.md`.
    - Mock'ları Opus alt ajanları yapıyor, çünkü tasarım mock'ları orkestratör düzeyinde iştir (kurallar §2).
  - **Strict araç şemaları** özyinelemeli olamaz ve min/max belirleyemez (claude-api skill'i, structured outputs). Bu yüzden segment DSL'i düz bir AND listesi ve tüm sınırlar Go'da kontrol ediliyor.
  - **Başladı:** T1 (platform paketleri), Sonnet. Paralel olarak Fable danışmanı backend planını inceliyor.
  - **Kullanıcı kuralı: yalnızca açık tema (U10).** Koyu tema yok, tema anahtarı yok, koyu tasarım yönü yok.
    - `rules.md`'ye (U10 ve Gate A) ve mock brief'ine eklendi.
    - Mock B'ye koyu temasını kaldırması söylendi.
    - Mock C (koyu "Night Signal") açık, sinematik bir yöne yönlendirildi.
    - Seçim sayfası artık yalnızca açık.

- **2026-11-22 — Sağlayıcı kararları onaylandı; mimari öneri taslağı hazırlandı.**
  - Kullanıcının seçimleri:
    - Twilio ve Resend'i taklit eden mock API'ler
    - UAT'de gerçek SMS yok
    - UAT e-postası için alan adı olmadan Resend
  - Kullanıcı, SMS ve e-postanın mock ve prod modlarına sahip kendi servislerimiz olduğunu netleştirdi. Yeni `DECISIONS.md` içinde D-002…D-004 olarak kaydedildi.
  - `rules.md` §1 artık numaralandırılmış gereksinimlerin doğruluk kaynağı (gereksinim kimlikleri F/A/C/S/T/AI/RS/TE/DL/B, artı kullanıcının U1–U9'u).
  - Fable danışmanı topolojiyi inceledi. `docs/architecture/architecture.html` yazıldı (henüz kod yok); onay bekleyen açık bir "Decide next" listesiyle.
- **2026-11-22 — Mesajlaşma araştırması tamamlandı.**
  - `docs/research/01-messaging-providers.md` yazıldı ve karar açısından kritik 6 iddia yeniden kontrol edildi.
  - **Öneri:**
    - Demo: Twilio ve Resend uyumlu API'lere sahip kendi Go `mock-provider`'ımız, artı e-postaları görüntülemek için Mailpit.
    - UAT: bir Android SMS gateway'i (yedek: iletiMerkezi) ve Resend (yedek: Gmail SMTP).
    - Ölçek: SES artı ikinci bir e-posta sağlayıcısı; iki Türk toplayıcı (aggregator), artı diğer ülkeler için Infobip veya Twilio.
  - Gate B bekleniyor.
- **2026-11-22 — Başlangıç.**
  - Proje gereksinimleri okundu.
  - `rules.md`, `ledger.md` ve `CLAUDE.md` (ikisini içe aktaran) yazıldı.
  - Mesajlaşma araştırması paralel üç Sonnet ajanıyla başlatıldı: e-posta sağlayıcıları, SMS sağlayıcıları ve mock/geliştirme araçları.
