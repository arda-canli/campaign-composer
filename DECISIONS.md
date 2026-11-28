# DECISIONS.md

Bu dosya, projedeki önemli kararları ve bu kararların gerekçelerini kayıt altına alır.

Her kayıt aynı yapıyı izler: bağlam → seçenekler → karar → neden → sonuçlar. Kayıtlar alındıkları sıraya göre numaralandırılmıştır (D-001, D-002, …). Sonradan yapılan değişiklikler, ilgili kararın altına tarihiyle birlikte "Değişiklik" başlığıyla eklenir; özgün karar silinmez. Kod tanımlayıcıları, ortam değişkenleri, dosya yolları, komutlar, kütüphane ve sağlayıcı adları ile gereksinim kimlikleri (F1, A1, S1, U5 …) özgün biçimleriyle bırakılmıştır. "Ürün sahibi", kararları onaylayan kişiyi ifade eder.

---

## D-001 — Çalışma biçimimiz: bir orkestratör, uygulayıcılar ve TDD (2026-11-22)

**Bağlam.** Proje yapay zekâ araçlarıyla geliştiriliyor; asıl önemli olan, bu araçların ürettiği çıktının nasıl doğrulandığıdır.

**Karar.**
- Bir planlama modeli (Claude Opus) karar verir, görev tanımlarını yazar ve yapılan işi inceler.
- Daha ucuz modeller (Claude Sonnet) her seferinde kapsamı belirli tek bir görevi, önce testi yazarak uygular.
- Daha güçlü bir model (Claude Fable) danışman olarak görüşüne başvurulur ve hiçbir zaman kod yazmaz.
- Tasarımların önce maketi hazırlanır; mimari tercihler herhangi bir uygulamaya geçilmeden önce ürün sahibi tarafından onaylanır.

Sürecin tamamı `rules.md` §2–§5'te yer alır.

**Neden.**
- Karar vermeyi uygulamaktan ayırmak, her görevi incelenebilecek kadar küçük tutar.
- Testi önce yazmak, her iddiayı doğrulanabilir bir şeye dönüştürür.

**Sonuçlar.**
- Her görev iki inceleme turundan geçer: biri görev tanımına uygunluk, diğeri kod kalitesi için.
- Orkestratör bir rapora güvenmek yerine testleri kendisi yeniden çalıştırır.

---

## D-002 — SMS ve e-posta, `mock` ve `prod` kipleri olan kendi servislerimizdir (2026-11-22)

**Bağlam.**
- Gereksinimler, kendi yazdığımız bir mock SMS/e-posta sağlayıcısı ister (RS3). Bu sağlayıcı gerçek bir servisi taklit etmeli ve zaman zaman hata, gecikme ve 429 döndürmelidir.
- Ürün sahibi, SMS ve e-postanın uygulamanın çağırdığı modüler servisler olmasını istiyor (U5).

**Seçenekler.**
1. Twilio'nun ve Resend'in HTTP API'lerini kopyalayan ayrı bir sahte sağlayıcı sunucusu; motorlarımız bu sunucuyu bağdaştırıcılar (adapter) üzerinden çağırır.
2. Hazır mock araçları: WireMock, Mockoon, Prism veya LocalStack.
3. Her biri hem mock hem prod kipinde çalışabilen kendi SMS servisimiz ve kendi e-posta servisimiz.

**Karar: 3. seçenek.** Uygulama sms-service ve email-service servislerimizi tek bir dahili sözleşme üzerinden çağırır.
- **Mock kipi** gönderimi simüle eder. Kaydı loglar, gerçekçi bir yanıt döndürür (gecikme, 5xx, `Retry-After` ile 429) ve teslim durumunu gerçek sağlayıcının yapacağı biçimde bildirir.
- **Prod kipi** gönderimi gerçek sağlayıcı üzerinden yapar.

**Neden.**
- Mevcut araçların hiçbiri 429 + `Retry-After`, rastgele hatalar ve eşzamansız teslim geri çağrılarını (callback) bir arada sunmuyor (`docs/research/01-messaging-providers.md` §3). LocalStack ayrıca artık bir hesap belirteci (token) da gerektiriyor.
- Tek bir sözleşme sayesinde uygulama, bir servisin hangi kipte çalıştığını hiçbir zaman bilmez.
- Gerçek entegrasyon, mock ile aynı kod tabanında yaşar.

**Sonuçlar.**
- Mock kipi, yeniden deneme ve hız sınırı mantığımızı sınayacak kadar gerçek sağlayıcı davranışına yakın olmalıdır.
- Aynı sözleşme testleri her iki kipte de çalışır. Prod kipi, sağlayıcının HTTP API'sinin sahte bir kopyasına karşı, ağ kullanılmadan test edilir.

---

## D-003 — Gerçek sağlayıcılar: SMS için Twilio, e-posta için Resend (2026-11-22)

**Bağlam.**
- 12 e-posta ve 10 SMS sağlayıcısını, ücretsiz ve kendi sunucumuzda barındırılabilen seçeneklerle birlikte karşılaştırdık.
- Araştırma `docs/research/01-messaging-providers.md` dosyasındadır; bu dosya ayrıca ikinci kez doğruladığımız iddiaları da kaydeder.

**Karar.**
- Prod kipi SMS için **Twilio**, e-posta için **Resend** kullanır.
- Mock kipleri bu sağlayıcıların durum yaşam döngülerini, hata kodlarını ve hız sınırı sinyallerini taklit eder.

**Neden.**
- Bunlar her kanalda en bilinen API'lerdir.
- Her ikisi de 429 davranışlarını belgeler ve webhook'larını imzalar.
- Resend'in kullanılabilir bir ücretsiz katmanı (günde 100, ayda 3.000 e-posta) ve gerçek bir `Idempotency-Key` desteği vardır.

**Sonuçlar.**
- Twilio, şirket belgeleriyle kaydedilmiş bir gönderici kimliği (sender ID) olmadan Türk numaralarına ulaşamaz. 2026-11-18'den beri Türk şebekelerinde kayıtsız gönderici kimliklerini engellemektedir. Türkiye'de canlıya geçiş, Netgsm gibi yerel bir SMS sağlayıcısı için bir sürücü eklemeyi gerektirir.
- Alan adı (domain) olmadan Resend yalnızca hesap sahibinin kendi gelen kutusuna teslim eder.

---

## D-004 — Ortamlar (2026-11-22)

**Karar.**

| Ortam | SMS | E-posta | Gerçek mesajlar |
|---|---|---|---|
| **demo** (`docker compose up`) | mock | mock | yok |
| **UAT** | mock | prod (Resend, alan adı yok) | yalnızca hesap sahibinin gelen kutusuna |
| **test** (`make test`) | mock | mock | yok; mock LLM kullanılır; ağ yok, API anahtarı yok |

Prod kipinde servisler, izin listesinde (allowlist) olmayan her alıcıyı reddeder.

**Neden.**
- F6 gereksinimi, teslim edilen kurulumda gerçek hiçbir şeyin gönderilmemesini şart koşar.
- Ürün sahibi, gerçek SMS'in maliyeti ve evrak yükü olmadan gerçek gönderim yapan bir UAT kurulumu istiyor.

**Sonuçlar.**
- İleride bir prod ortamı eklenmedikçe Twilio sürücüsü testler dışında hiç çalışmaz.
- UAT'de teslim durumu için ya Resend webhook'larına bir tünel ya da yoklama (polling) gerekir (bekleyen işler listesine bakınız).

---

## D-005 — Mimari onaylandı: üç ikili dosya, altı konteyner (2026-11-25)

**Bağlam.** Öneri `docs/architecture/architecture.html` dosyasındadır. Fable danışmanı öneriyi ürün sahibinden önce inceledi. Ürün sahibi 2026-11-25'te öneriyi güncellenmiş hâliyle onayladı ("güncellenmiş mimariyi kullanacağız").

**Seçenekler.**
1. Her kutu için bir ikili dosya, yani beş ayrı kod tabanı.
2. Servis sınırları olmayan modüler bir monolit.
3. Üç ikili dosya.

**Karar: 3. seçenek.**
- `app` iki rolde çalışır: `api` ve `worker`.
- `provider` iki kez çalışır: bir kez sms-service, bir kez email-service olarak.
- `crm` kendi başına bir ikili dosyadır.
- Web arayüzü ve tek bir Postgres ile birlikte toplam altı konteyner eder.

**Neden.**
- Gereksinimlerin önem verdiği her sınır görünür kalır: CRM, SMS, e-posta, kuyruk ve API.
- Tek Go modülü, tek CI ve tek imaj tarifi.

**Sonuçlar.**
- api ve worker birbirinden bağımsız ölçeklenir; çünkü ikisi de farklı rollerle başlatılan aynı imajdır.
- Hiçbir servis başka bir servisin veritabanını okumaz.

---

## D-006 — Kuyruk: Postgres üzerinde River (2026-11-25)

**Seçenekler.**
1. River: Postgres içinde yaşayan bir iş (job) kuyruğu.
2. NATS JetStream.
3. RabbitMQ.
4. Bir Postgres outbox'ı artı ayrı bir mesaj aracısı (broker).

**Karar: River.**
- Mesaj satırları ve bunlara ait işler **tek bir transaction** içinde eklenir; böylece onay ile kuyruğa alma birbirinden kopamaz ve bir outbox aktarıcısına gerek kalmaz.
- River bize gecikmeli yeniden denemeler, benzersiz işler, erteleme (snooze) ve bir "discarded" durumu (bizim ölü mektup kuyruğumuz) sağlar.

**Neden.**
- Üst sınır kanal başına saniyede 100, toplamda saniyede 200 mesajdır. Bu, Postgres için hafif bir yüktür.
- Diğer tüm seçenekler çalıştırılması, yedeklenmesi ve izlenmesi gereken ikinci bir durum tutan (stateful) sistem ekler.

**Sonuçlar.**
- Gönderim hızı Postgres ile sınırlıdır. Yük testleri (`docs/plan/backend-plan.md` içinde planlanmıştır) hattın saniyede 200'ün ne kadar ötesine geçebildiğini ölçer.
- Postgres yetersiz kalırsa, kuyruk kendi arayüzlerimizin arkasında durduğu için değiştirilebilir.

---

## D-007 — Uygulama ↔ servis sözleşmesi (2026-11-25)

**Karar.**
- **Gönderim.** Kalıcı (keep-alive) bağlantılar üzerinden, istek başına tek mesaj, `POST /v1/messages` adresine.
  - Her istek bir `Idempotency-Key` taşır: kampanya × alıcı × kanal üçlüsünün uuid5 değeri; bu değer aynı zamanda mesaj kimliğidir.
  - Servis hemen `202` yanıtı verir. Tekrarlanan bir anahtar özgün `202` yanıtını geri alır ve hiçbir şey yeniden gönderilmez.
  - Diğer yanıtlar: `Retry-After` ile `429`, `5xx` veya zaman aşımı (bunların hepsi yeniden denenir) ve `422` (yeniden denenmeden başarısız olur).
- **Durum.** Teslim durumu, `POST /internal/delivery-events` adresine imzalı geri çağrılar olarak döner.
  - İmza: `X-Signature: t=<unix>,v1=<HMAC-SHA256(secret, t + "." + body)>`.
  - 5 dakikadan eski veya imzası hatalı geri çağrılar reddedilir.
  - Her `event_id` bir kez uygulanır. Mesaj durumları yalnızca ileri gider.
- **Kimlik doğrulama.** Bir servise yapılan çağrılar o servisin bearer token'ını taşır. Üretim için yükseltme yolu mTLS'tir.
- **Ağ.** Yalnızca Web arayüzü ve api port yayımlar.

**Neden.**
- Twilio'da toplu gönderim yoktur.
- İdempotency'yi ve 429'u mesaj başına ele almak daha basit ve daha kolay test edilir.
- Kalıcı bağlantılar üzerinden saniyede 100 istek ucuzdur.

**Sonuçlar.**
- Bir 429, `Retry-After` süresi dolana kadar tüm kanalı duraklatır; işler tek tek yeniden denenmez.
- worker izni, 100'e kadar mesajlık gruplar hâlinde yeniden kontrol eder.

---

## D-008 — Veri: tek Postgres sunucusu, her sahip için bir veritabanı (2026-11-25)

**Karar.** Üç veritabanlı tek bir Postgres sunucusu:
- `campaign`: uygulama ve River
- `crm`
- `messaging`: iki sağlayıcı servisi

**Neden.**
- Çalıştırılacak tek konteyner.
- Sahiplik zorunlu kalır: her servis yalnızca kendi veritabanına, kendi rolüyle bağlanır.

**Sonuçlar.** İleride ayrı sunuculara bölmek yalnızca bağlantı dizelerini değiştirir.

---

## D-009 — Twilio sürücüsü: ince, temel akış çalıştıktan sonra (2026-11-25)

**Bağlam.** UAT, SMS'i mock kipinde tutar (D-004); bu nedenle Twilio sürücüsü yalnızca testlerde sahte bir Twilio'ya karşı çalışır. Danışman bir taslak (stub) önerdi.

**Karar.** Twilio sürücüsü temel akış çalıştıktan sonra, ince biçimde yazılır.
- Gönderim çağrısını, Twilio durumlarının bizim durumlarımıza eşlenmesini ve webhook'larındaki `X-Twilio-Signature` doğrulamasını kapsar.
- Sözleşme testleri sürücüyü sahte bir Twilio'ya karşı çalıştırır.

**Neden.**
- Ürün sahibi, Twilio'yu gerçekten çağıran bir prod kipi istedi.
- Temel akıştan sonra yazılması onu kritik yolun dışında tutar.

---

## D-010 — API anahtarı olmayan demo, mock LLM'e geri düşer (2026-11-25)

**Karar.**
- `ANTHROPIC_API_KEY` boşsa uygulama betiklenmiş mock LLM'i kullanır ve arayüz görünür bir "mock LLM" uyarı bandı gösterir.
- Anahtar varsa Claude Messages API'yi kullanır.

**Neden.** `docker compose up`, anahtarı olsun ya da olmasın, sistemi deneyen herkes için çalışmalıdır (DL2).

---

## D-011 — UAT e-posta durumu Resend'in yoklanmasıyla alınır (2026-11-25)

**Karar.** Prod kipinde email-service, webhook beklemek yerine her mesajın durumunu Resend'den yoklar. Ardından değişiklikleri aynı imzalı geri çağrı ile uygulamaya iletir.

**Neden.** Resend'in webhook'ları bir tünel olmadan dizüstü bilgisayara ulaşamaz.

**Sonuçlar.**
- Webhook doğrulaması (Svix imzaları), canlıya alınmış bir prod ortamı için yine de yazılır ve test edilir.
- Yoklama, Resend'in hız sınırının içinde kalır.

---

## D-012 — Mailpit kullanılmaz (2026-11-25)

**Karar.** Mailpit dışarıda kalır. Mock e-postalar email-service'in logunda ve panodaki önizlemede görünür.

**Neden.** Bir konteyner eksik; ayrıca kendi mock'umuz, Mailpit'in yapamadığı teslim yaşam döngüsünü zaten canlandırıyor.

---

## D-013 — Go kütüphaneleri (2026-11-25; D-005–D-012 kapsamında seçildi, ürün sahibinin veto hakkı saklıdır)

| İhtiyaç | Seçim | Neden |
|---|---|---|
| HTTP yönlendirme | standart kütüphane `net/http` (Go 1.22+ metot desenleri) | Önce standart kütüphane; bir çatıya (framework) gerek yok |
| Postgres | `jackc/pgx/v5` + `pgxpool` | Standart sürücü; River da bunu gerektirir |
| Kuyruk | `riverqueue/river` + `riverpgxv5` | D-006 |
| Migration'lar | `pressly/goose/v3`, ikili dosyaya gömülü SQL dosyaları | Düz SQL, başlangıçta çalışır, ek araç gerekmez |
| Metrikler | `prometheus/client_golang` | Fiilî standart `/metrics` biçimi |
| Kimlikler | `google/uuid` | idempotency anahtarları için uuid5, sıralanabilir kimlikler için uuid7 |
| Claude | `anthropics/anthropic-sdk-go` | rules §7 |
| Testler | standart `testing` + `google/go-cmp`; `compose.test.yml`'den gerçek bir Postgres | Öğrenilecek bir assertion çatısı yok; entegrasyon testleri gerçek Postgres'e gider |
| Lint | `golangci-lint` v2 | rules §8 |
| Yük testleri | k6 (Docker imajından çalıştırılır) artı uçtan uca koşular için bir Go test düzeneği | Tekrarlanabilir betikler ve HTML'e hazır özetler |

Loglama `log/slog` (JSON) ile yapılır; yapılandırma, küçük ve tipli bir yükleyici tarafından ortam değişkenlerinden okunur. İkisi de bir bağımlılık gerektirmez.

---

## D-014 — Tasarım dili: "Daylight Press" (2026-11-25)

**Bağlam.**
- Gate A, 1. tur: üç açık renkli tasarım dili maketi (`docs/design/mocks/`, https://claude.ai/artifact/R8VxXdKGwLADGP6J1pMd47 adresinde yayımlandı).
  - A, "Work Order" (neo-brütalist)
  - B, "Instrument" (İsviçre minimalizmi)
  - C, "Daylight Signal" (sinematik, mekânsal)
- Ürün sahibi ayrıca kalıcı bir kural koydu: yalnızca açık tema (U10).

**Karar (ürün sahibi).**
- Görünüm **C**'den gelir: gün ışığı paleti, dar (condensed) başlık yazı tipi, pazarlamacının sesi için italik bir serif, buzlu cam paneller, nokta alanı.
- Hareket ve görselleştirme **A**'dan gelir: kesik (die-cut) çipler, split-flap sayaçlar, fiş rulosu baskısı, yönlendirme fişi, ıslak imza mührü, 429 sıkışmalı bilet konveyörü, yuvarlak içine alınmış sıfır.
- Nihai maketler yalnızca açılış sayfasını değil, **uygulamanın tamamını uçtan uca** kapsar.

**Neden.** Ürün sahibinin ifadesiyle C "temiz görünüyor", A ise "daha iyi animasyonlara ve görselleştirmelere sahip".

**Sonuçlar.**
- Sistem eylemleri mekanik, insan eylemleri akıcı biçimde canlandırılır. Bu karşıtlık ürünün fikrini taşır: makine taslağı hazırlar ve gönderir, kararı bir insan verir.
- Nihai maketler (`docs/design/final/`) onaylandıktan sonra Vue geliştirmesinin spesifikasyonu olur.

---

## D-015 — Composer: Claude'un araç döngüsü, araçları ve akışı (2026-11-27)

**Bağlam.** Gereksinimler, Claude'un çıktısının güvenilir kılınmasını (AI1), anahtar olmadan test edilmesini (AI2) ve akış (streaming) ile iletilmesini (F2) ister. Danışmanın incelemesinden sonra gözden geçirilmiş tasarımın tamamı (v2) `docs/plan/composer-design.md` dosyasındadır.

**Karar (ürün sahibi; §11'deki dört maddenin tümü önerildiği gibi; danışman her birine katıldı).**
1. **`get_audience_schema` aracı yok.** Katalog özeti, bugünün tarihi ve müşteri sayısı konuşmanın ilk kullanıcı mesajına konur. Üst düzey `system` istemi (prompt), her istem sürümü için sabit kalır.
2. **Bir `ask_marketer` aracı.** Claude yalnızca makul bir varsayımda bulunamadığında soru sorar. Pazarlamacının yanıtı o çağrının `tool_result` değeri olarak geri gelir.
3. **`POST /v1/campaigns/{id}/compose` yanıtı doğrudan SSE akışının kendisidir**; fetch streaming ile okunur. Sayfa yeniden yüklendiğinde yoklama ile toparlanır.
4. **`effort: medium`** (sabitlendi), şu bütçelerle: 120 sn, 8 model turu, 2 onarım, 1 dürtme (nudge), token üst sınırları, süreç başına en fazla 8 eşzamanlı koşu. Hepsi yapılandırılabilir.

**Neden.**
- Sabit bir önek, yalnızca eklenen (append-only) bir geçmiş ve bayt bayt yeniden oynatılan thinking blokları, Opus 5.5'in korunan thinking özelliğinin gerektirdiği şeylerdir. Bunlardan herhangi birini düzenlemek yeni hesaplarda 400 hatası verir.
- Koşu başına bir gidiş-dönüş eksik.
- Bir soru, unutulmuş bir öneriden ayırt edilebilir.
- Akış isteğin kendisiyle taşındığı için herhangi bir api kopyası (replica) işi görebilir.

**Sonuçlar.**
- Öneri, `eager_input_streaming` ile katı (strict) bir `propose_campaign` aracı üzerinden gelir.
- Doğrulama:
  - Her şeyi Go doğrular: katı bir çözümleme (decode), kural (A1), taze bir sayım ve kişiselleştirme sonrası içerik (C1/C2).
  - En fazla 2 onarım.
  - Geçersiz akış JSON'ı geçmişe eklenmez, istek yeniden gönderilir.
- Koşular bir Postgres kirası (lease) tutar; kira sürerken taslak düzenlemeleri reddedilir.
- Testler:
  - Betiklenmiş bir mock istekleri kaydeder; böylece API'nin değişmezleri (invariant) test edilir.
  - Kaydedilmiş bir kaset (cassette) ve `live` etiketli bir mini değerlendirme (eval) gerçek çıktıyı ölçer.

**Değişiklik (2026-11-27, danışmanın istem incelemesinden sonra; claude-api skill'inde doğrulandı).** 2. kararın ve §7'nin iki iletim ayrıntısı değişti. Pazarlamacı aynı davranışı görür.
- **Pazarlamacının yanıtı.** Artık araç sonucunun içinde değil, **nötr bir `ask_marketer` sonucundan** (`{"status":"answered"}`) **sonra gelen bir kullanıcı metin bloğu** olarak iletilir. Geçiş kılavuzu, `tool_result` içindeki kullanıcı metninin güvenilmeyen içerik olarak okunabileceğini belirtir (Sonnet/Haiku 5.5 için belirtilmiş; Opus 5.5 için doğrulanmadı; uymanın bir maliyeti yok).
- **Bağlam ve tarih.** Koşunun bağlamı (tarih, müşteri sayısı, katalog özeti) ve sonraki bir günün "Bugün …" bilgisi, kullanıcı mesajından **sonra** yerleştirilen `role: system` mesajlarıdır. API, konuşma ortasındaki bir system mesajının bir kullanıcı mesajını izlemesini ve ya en sonda olmasını ya da ardından bir assistant turunun gelmesini şart koşar.

**Değişiklik (2026-11-28, ürün sahibi; ilk canlı değerlendirmede bulundu).**
- **Sorun:** beş aracın tümü `strict: true` iken API, Opus, Sonnet ve Haiku 5.5'te aynı biçimde her isteği reddetti: "The compiled grammar is too large … reduce the number of strict tools". Hedef kitle kuralının şeması üç araçta yer alıyor.
- **Canlı denemelerin bulduğu:** `find_customer` ve `ask_marketer` ile birlikte katı `propose_campaign` sığıyor. Katı `count_audience` + `sample_audience` sığıyor. Öneri aracı artı kural araçlarından herhangi biri sığmıyor.
- **Karar:** yalnızca `propose_campaign`, `find_customer` ve `ask_marketer` katıdır.
- **Neden:** sistemin üzerine işlem yaptığı öneri, dilbilgisi (grammar) garantili JSON'unu korur. Sayım veya örnekleme araçlarına gönderilen bir kural zaten Go'da doğrulanıyordu ve geçersiz bir kural Claude'a araç hatası olarak geri döner; dolayısıyla A1 değişmez.
- **Nasıl sabitlendi:** `TestTools_StrictOnlyWhereTheGrammarFits`.
- **Düzeltmeden sonra:** Haiku 5.5 üzerinde `make eval`, her hijyen kontrolü yeşil olmak üzere 5 brief'in 5'ini geçti (`docs/evals/2026-11-28-haiku-5-5.txt`).
- **Test modeli (ürün sahibi):** canlı testler `claude-haiku-5-5` kullanır; Sonnet 5.5 yalnızca anlamsal değerlendirme gereken yerlerde kullanılır. Ürünün varsayılanı `claude-opus-5-5` olarak kalır (`LLM_MODEL`).

---

## D-016 — Segment DSL'inde bir `customer` koşulu (2026-11-27)

**Bağlam.** `find_customer`, Claude'un bir kişiyi bulmasını sağlar ("Ayşe'ye gönder"); ancak kural dilinde tek bir müşteriye ulaşan bir koşul yoktu. Araç bir çıkmaz sokaktı (danışmanın bulgusu).

**Seçenekler.**
- (a) Bir kimlik koşulu eklemek.
- (b) `find_customer` aracını kaldırıp yalnızca hedef kitleleri desteklemek.

**Karar (ürün sahibi): (a).** 1 ile 10 arasında müşteri kimliği alan, katalog sınırlarına göre doğrulanan ve crm tarafından parametreli SQL'e derlenen bir `customer` koşulu. Her kural gibi izin filtresiyle AND bağlacıyla birleştirilir.

**Neden.** Ürün sahibinin tek müşterili örneğini uçtan uca çalışır tutar; maliyeti küçük bir görevdir (T3c).

**Sonuçlar.**
- Katı araç şeması bir varyant kazanır.
- crm `id = ANY($n)` ifadesini derler.
- İzin yine geçerlidir: bir kanalda izin vermemiş bir müşteriye o kanaldan ulaşılmaz.

---

## D-017 — Tarayıcı kimlik doğrulaması: basit bir demo girişi (2026-11-27)

**Bağlam.** Kampanya API'si için bir kimlik doğrulama kararı yoktu. Maketler "Elif K. olarak giriş yapıldı" ifadesini gösteriyor ve onay işlemi bir onaylayan kaydediyor.

**Seçenekler.**
1. Giriş yok, yalnızca localhost.
2. Basit bir demo girişi.
3. Sabit bir API token'ı.

**Karar (ürün sahibi): basit bir demo girişi.**
- `.env`'den gelen tek bir demo kullanıcısı: kullanıcı adı, şifre ve görünen ad; demo varsayılanlarıyla.
- `POST /v1/session` şifreyi sabit zamanda kontrol eder ve başarısız denemelere küçük bir hız sınırı uygular.
- **İmzalı, HttpOnly, SameSite=Strict bir oturum çerezi** ayarlar (`SESSION_SECRET` ile HMAC, son kullanma süresiyle); `DELETE /v1/session` oturumu kapatır.
- Durum değiştiren istekler ayrıca aynı köken (same-origin) şartı taşır.
- Onaylayan, giriş yapmış kullanıcının görünen adıdır.

**Neden.**
- Giriş olmamasına kıyasla gerçek bir ürüne daha yakındır ve maliyeti düşüktür.
- Çerezler SSE ve fetch akışlarında otomatik olarak gönderilir; `EventSource` üzerinde bir bearer başlığı bunu yapamaz.

**Sonuçlar.**
- Üretim düzeyinde bir kimlik doğrulama değildir: kullanıcı deposu, şifre özetleme servisi veya SSO yoktur. README bunu belirtir.
- Geri çağrı rotası kendi HMAC kimlik doğrulamasını korur ve oturumun arkasında değildir.
- Sağlık (health) ve metrik uç noktaları dahili ağda açık kalır.

---

## D-018 — Gate A: nihai maketler eklerle birlikte onaylandı (2026-11-27)

**Bağlam.** Uçtan uca nihai maketler ("Daylight Press", D-014) incelenmek üzere yayımlandı: https://claude.ai/artifact/2j814SoH4MKU6rkkYuoF8N, kaynaklar `docs/design/final/` altında.

**Karar (ürün sahibi).** Vue geliştirmesinin temeli olarak şu notla onaylandı: *"fena değiller, ama biraz içgörü sağlayan içerik ve karakterden yoksunlar; o yüzden bazı eklerle uygulamaya devam edebilirsin."*

**Eklerin uygulanış biçimi.**
- Ekler **onaylanmış ekranların ve onaylanmış tasarım dilinin içinde** kalır; maketi olmayan yeni bir ekran ortaya çıkmaz.
- **İçgörü:** süs değil, bir kararı açıklayan sayılar:
  - her koşulun erişimi nasıl daralttığını gösteren bir hedef kitle hunisi
  - bir kanalın neden daha az kişiye ulaştığı (izin)
  - metnin en kötü durumu ve kodlaması
  - canlı tahmini bitiş süresi (ETA) ve üst sınıra göre hız
  - teslim gecikmesi yüzdelikleri
  - başarısızlık nedenleri ve izin yeniden kontrolünün atladıkları (A2)
  - sağlayıcıda ölçülen mükerrer gönderimler (S2)
- **Karakter:**
  - mikro metinlerde tutarlı bir üslup
  - bundan sonra ne olacağını söyleyen boş ve uç durum ekranları
  - akış boyunca sürdürülen baskı/mühür metaforu

**Sonuçlar.**
- Bazı içgörüler, hedef kitle hunisi ve kampanya teslim istatistikleri gibi küçük backend eklemeleri gerektirir. Bunlar olağan görev döngüsünden geçer.
- Gerçekten yeni bir ekran yine önce maketten geçer.

---

## D-019 — Frontend yığını, sunum ve açılış sahnesi (2026-11-27)

**Bağlam.** rules §8, Composition API ile Vue 3'ü sabitler ve frontend yığınının geri kalanını Gate B'ye tabi kılar. Onaylanmış tasarım D-014/D-018'dir.

**Karar (ürün sahibi).**
1. **Yığın:**
   - Vite, TypeScript, Vue Router, Pinia
   - bileşen ve store testleri için Vitest + @vue/test-utils
   - onaylanmış `system.css` düz CSS olarak, `motion.js` ise tipli bir modüle aktarılmış olarak
   - Tailwind yok, GSAP yok
2. **Sunum:** ayrı bir **nginx `web` konteyneri** derlenmiş SPA'yı sunar; `/v1` ve SSE akışlarını ters vekil (reverse proxy) olarak `api`'ye iletir.
3. **Açılış sayfası:** kaydırma hikâyesi için, maketin 2D canvas'ının yerine, hedef kitleyi 3B bir nokta bulutu olarak gösteren bir **three.js** sahnesi.

**Neden.** Tipli API şekilleri sözleşme kaymasını erkenden yakalar. nginx, bir SPA sunmanın bilinen yoludur. Açılış sayfası etkileyici olmalıdır ve ürün sahibi ilk tasarım brief'inde three.js istemişti.

**Sonuçlar.**
- **SSE için nginx:** `proxy_buffering off`, HTTP/1.1, uzun okuma zaman aşımları.
- **Portlar:** `web` yayımlanan tek porttur; `api` yalnızca dahili hâle gelir.
- **Giriş hız sınırlayıcısı** her tarayıcı için nginx'in adresini görür; bu nedenle `internal/auth`, `X-Real-IP` başlığına yalnızca istek yapılandırılmış bir vekil adresinden (`TRUSTED_PROXIES`) geldiğinde güvenir.
- **Test:** `make test` frontend birim testlerini de bir Node konteynerinde çalıştırır; yerel Node gerekmez.
- **three.js:**
  - Açılış sayfası onu tembel (lazy) yükler; uygulama ekranları yüklemez.
  - Azaltılmış hareket (reduced motion) tercihine uymalıdır.
  - WebGL yoksa 2D canvas'a geri düşer.

## D-020: Her gönderim denemesinin kaydı (2026-11-27)

**Bağlam.**
- Onaylanmış canlı gönderim, mesaj inceleyici ve rapor maketleri her gönderim denemesini ("503 → 0,8 sn sonra yeniden deneme → aynı anahtarla 202", "onay (ack) kayboldu, yeniden oynatıldı") ve kampanya başına nedene göre yeniden denemeleri gösteriyor.
- Backend, mesaj başına yalnızca bir deneme **sayısı** ile sağlayıcının kampanya başına değil süreç genelinde tutulan kendi sayaçlarını saklıyordu.
- Bu nedenle S2'nin hikâyesi (yeniden denemeler, idempotency) mesaj veya kampanya başına gösterilemiyordu.

**Seçenekler.**
1. Bir `message_attempts` tablosu: deneme başına bir satır, worker tarafından yazılır.
2. Yeni tablo yok: yalnızca bir özet (kullanılan denemeler, nihai sonuç) ve sağlayıcının süreç genelindeki sayaçları gösterilir.

**Karar (ürün sahibi).** 1. seçenek: bir `message_attempts` tablosu eklenir.

**Neden.**
- Güvenilirlik çalışmasını görünür ve denetlenebilir kılar: her yeniden deneme, nedeni, yeniden kullandığı anahtar ve kaybolan bir onaydan sonraki yeniden oynatmalar.
- Maliyeti, denemenin durum değişikliğiyle aynı transaction içinde deneme başına küçük bir eklemedir.

**Sonuçlar.**
- **Satır:** `(campaign_id, message_id, channel, attempt, outcome, http_status, replayed, error_code, started_at, duration_ms)`.
  - `outcome` kapalı bir kümedir: accepted, replayed, rate_limited, unavailable, timeout, rejected, network.
  - Kampanyayla birlikte zincirleme (cascade) silinir.
- **worker** satırı mesajın durum değişikliğiyle birlikte yazar; böylece kayıt ile durum hiçbir zaman çelişmez.
- **İstatistikler** kanal başına nedene göre yeniden denemeleri kazanır. Mesaj ayrıntısı deneme zaman çizelgesini kazanır.
- **T12**, gönderim yolundaki ek yazmayı ölçer.

## D-021: Gerçek e-postalı UAT ertelendi (2026-11-27)

**Bağlam.** U8, bir UAT kurulumu istiyordu: SMS mock kalırken, Resend üzerinden izin listesindeki bir gelen kutusuna gerçek e-posta. Bu kurulum bir Resend API anahtarı gerektirir ve gönderen alan adı olmadan yalnızca Resend hesap sahibinin gelen kutusuna teslim edebilir (D-003). Temel akış, ekranlar ve yük kanıtı henüz tamamlanmamıştı ve öncelikleri daha yüksekti.

**Seçenekler.**
1. Resend sürücüsünü ve `compose.uat.yml` dosyasını şimdi yazmak; sahte bir Resend API'sine karşı çevrimdışı test etmek ve bir anahtar sağlandığında tek bir gerçek gönderim yapmak.
2. UAT'yi şimdilik atlamak ve planı belgelemek.

**Karar (ürün sahibi).** 2. seçenek: UAT atlanır ve belgelenir.

**Neden.** Kalan zaman, backend güvenilirliğinin en güçlü kanıtı olan yük, stres ve kaos kanıtına ve son rötuşlara ayrılır. Her servisin aynı sözleşmenin arkasında zaten bir `prod` kipi yuvası vardır (D-002, D-007); dolayısıyla UAT yeniden tasarım değil, eklenecek bir sürücüdür.

**Sonuçlar.**
- **Demo tamamen mock olarak kalır.** `PROVIDER_MODE=prod` hâlâ bir uyarıyla başlar ve mock gibi davranır.
- **README**, UAT'yi "Henüz yapılmayanlar" bölümünde şu planla listeler: mesajlaşma sözleşmesinin arkasında bir Resend sürücüsü, `email-service`'e dış ağ erişimi (egress) veren bir `compose.uat.yml` katmanı, serviste uygulanan bir izin listesi ve bizim geri çağrılarımıza eşlenen imzalı Resend webhook'ları.

## D-022: Gönderim anı koruması ve kesinti devre kesicisi (2026-11-28)

**Bağlam.** Yük kanıtı (T12a), `docs/load-testing.md` içinde belgelenen iki S1 ihlali buldu.
- **D1:** 3 temiz koşunun 2'sinde, her iki kanal da hız ayarlayıcının (pacer) geç kalan slot kontrolünden sonra (mark-sending commit'i sırasında) aynı anda ~130 ms takıldı, ardından bir patlama hâlinde gönderim yaptı. Sağlayıcının en yoğun penceresi 101–102 idi.
- **D2:** 10 sn'lik bir SMS servisi kesintisi sırasında istekler `connect` aşamasında bekledi (5 sn bağlantı zaman aşımı) ve servis geri döndüğünde hep birlikte ulaştı: bir saniyede 141.

**Seçenekler.**
1. Gönderim anında bir koruma, artı bir kesinti devre kesicisi (danışman tarafından iyileştirildi).
2. Yalnızca daha fazla güvenlik payı (saniyede 80 hızında gönderim).

**Karar (ürün sahibi).** 1. seçenek.

1. **Gönderim anı koruması.**
   - `pacer.Wait`, uyku sonrası yeniden okumada ölçülen gecikmeyi ve o yeniden okumanın yerel zamanını taşıyan bir slot tutamacı döndürür.
   - HTTP çağrısından hemen önce (mark-sending commit'inden sonra) gönderici, enjekte edilmiş monoton saat ile gecikmeyi hesaplar. Ek sorgu yoktur, saat kayması (clock skew) sorunu da yoktur.
   - 30 ms'den fazla gecikme → yeniden `Wait` (sınırlı sayıda). Bu da ertelemeye düşerse → `queued` durumuna geri dönülür ve `JobSnooze` yapılır.
   - Sonuç, yapısı gereği: her istek, 11,1 ms'lik bir ızgara üzerindeki bir slotun 30 ms yakınında başlar; dolayısıyla herhangi bir kayan saniyede kanal başına en fazla 94 başlangıç olur (yerel zamanın nerede okunduğu için aşağıdaki 2026-11-28 değişikliğine bakınız).
2. **Kesinti devre kesicisi.**
   - Bağlantı (dial) zaman aşımı 300 ms.
   - Bir bağlantı hatası (hiçbir şey yazılmamışsa) **gönderilmedi** olarak sınıflandırılır: kanal, paylaşılan hız ayarlayıcı duraklatması ile duraklatılır (1 sn'den başlayıp 10 sn'ye kadar ikiye katlanır, ilk başarıda sıfırlanır), mesaj `queued` durumuna döner ve `JobSnooze` yapılır. Hiçbir River denemesi harcanmaz.
   - Yarı açık (half-open) bir yoklama (süreç içi tek bir bayrak), diğerleri beklerken tek bir isteğin toparlanmayı sınamasına izin verir.
   - Baytlar yazıldıktan sonra oluşan hatalar, sonucu bilinmeyen yeniden deneme yolunda kalır (S2).
3. **Düzeltme değil, hijyen:** compose Postgres'i için `max_wal_size=4GB`, `checkpoint_timeout=15min`. Güvenlik payı 0.10 olarak kalır. Yanlış etiketlenmiş `paused` erteleme nedeni düzeltilir.

**Neden.** Bir marjı test geçene kadar ayarlamak yerine, sistemimizin denetlediği şeyi aritmetikle sınırlar. Devre kesici ayrıca kesinti sırasındaki yeniden denemelerin deneme hakkı tüketmesini engeller.

**Sonuçlar.**
- **Dürüst S1 iddiası:** gönderici sınırı, yapısı gereği kanal başına kayan saniye başına ≤ 94'tür. Ağ veya sağlayıcı gecikmesi bir saniye içinde ~110 ms'den fazla değişmedikçe sağlayıcıya varış da bununla örtüşür; %10'luk güvenlik payı bunu karşılar.
- **2026-11-28'de yük testi tekrarından sonra değiştirildi (T12a-2, F1):**
  - **Kusur:** ilk yazıldığı hâliyle tutamacın yerel zamanı, yeniden okumanın yanıtı geldiğinde okunuyordu. Veritabanı saatini okuduktan sonraki worker zamanlama gecikmesi hesaba katılmıyordu ve kaynak bulamayan (starved) bir worker bir saniyede 98 başlangıca ulaştı.
  - **Düzeltme:** yerel zaman artık sorgu gönderilmeden önce okunuyor. Veritabanının okuması bu ikisinin arasında kaldığından tahmin yalnızca geç yönde hata yapabilir ve sınırda gidiş-dönüş terimi yoktur: `ceil((1 s + 30 ms) / step) + 1` = 94.
  - **Yeniden ölçüldü (T12a-3):** 6 koşunun tamamında en yoğun pencere 93.
  - **Kalan risk:** korumanın kontrolü ile isteğin ilk baytı arasındaki, hiç G/Ç yapmayan kod.
- **Devre kesici duraklatmalarının kendi metriği vardır:** `sender_breaker_pauses_total`. `sender_channel_paused_total` yalnızca 429 duraklatmalarını sayar.
- **Deneme sayacı:** geç kalan bir slot, sayılan ama gönderilmeyen bir deneme ekler.
- **Yük testi tekrarı (T12a, tam matris) şunları doğrular:**
  - gönderici penceresi ≤ türetilen sınır
  - takılmalar olduğunda koruma sayaçları > 0
  - R5'in sağlayıcı penceresi 0 başarısız mesajla ≤ 100

## D-023: Zamanlanmış gönderim (ek özellik B1) (2026-11-28)

**Bağlam.** Zamanlanmış gönderim isteğe bağlı bir ek özelliktir. Temel akış tamamlandığından ürün sahibi, maliyeti düşük ek özelliklerin yapılmasını istedi.

**Seçenekler.**
1. Onay anında zamanlama: hedef kitle gönderim anında oluşturulur.
2. Hedef kitleyi onay anında oluşturup gönderimleri zamanı gelene kadar bekletmek.
3. Atlamak.

**Karar (ürün sahibi).** 1. seçenek. 2. seçenek, eskimiş bir hedef kitleye eskimiş izinlerle gönderim yapar; bu da A2'nin amacına aykırıdır. Ayrıntılı tasarım danışmanın incelemesinden sonra değiştirildi.
- **Yeni durum: `scheduled`.** Migration 00009, `send_at` ve `schedule_id` alanlarını ekler.
- **Zamanlama.** Onay (approve), isteğe bağlı bir `send_at` alır; 60 sn (yapılandırılabilir bir alt sınır) ile 30 gün ilerisi arasında. Bugünkü kontrolleri bir tahmin olarak çalıştırır, ardından taze bir `schedule_id` ile draft → scheduled geçişini yapar, compose kirasını temizler ve materialise işlerini `ScheduledAt` ve `ScheduleID` ile ekler.
- **`ScheduleID`** her sayfanın argümanlarında taşınır. Yeniden zamanlamanın River'ın argümanlara göre benzersizlik (unique-by-args) kuralı tarafından yutulmasını önler. Hemen gönderilen bir kampanyanın `ScheduleID` değeri yoktur.
- **Terfi (promotion)**, materialise worker'ının ilk sayfasında, satır kilidi altında gerçekleşir:
  - `scheduled` durumu, aynı `schedule_id` ve değişmemiş bir sürüm gerektirir.
  - Hedef kitleyi yeniden sayar; onu yalnızca boş bir hedef kitle durdurur. Metin zamanlanmış durumdayken değişemez ve alıcı başına render koruması yeni uzun adları zaten kapsar.
  - Ardından scheduled → approving.
  - Diğer kanalların işleri yalnızca aynı kimlikle `approving` durumunda devam eder. Geri kalan her şey eskimiş iştir: iptal edilir ve sayılır.
- **Başlayamayan bir zamanlama** (boş bir hedef kitle veya her denemede erişilemeyen CRM) nihai `failed` durumuna değil, bir nedenle birlikte `draft` durumuna döner. Pazarlamacı yaptığı işi kaybetmez ve yeniden zamanlayabilir.
- **Zamanlamayı kaldırma (unschedule)**, kendi korumalı UPDATE ifadesidir (`status='scheduled' AND version=$v`). `send_at`, `schedule_id` ve onayı temizler; eskimiş işler tetiklendiklerinde kendilerini iptal eder.

**Neden.**
- Hedef kitle ve izin, mesajın çıktığı anda değerlendirilir.
- İptal ile terfi arasındaki yarış tek bir satır kilidi ve tek bir sürümle belirlenir.
- Zamanlanmış bir kampanyanın tuttuğu hiçbir şey, gönderim anındaki geçici bir CRM aksaklığı yüzünden kaybolmaz.

**Sonuçlar.**
- Bir kampanya `send_at` zamanından yaklaşık 6 sn sonrasına kadar (River'ın zamanlayıcısı 5 sn'de bir çalışır) veya o anda worker kapalıysa daha geç başlar.
- Zamanlanmış işler tetiklenene kadar kuyruk derinliğinde görünür; bunlar etiketlenir.
- Zamanlama anındaki sayım bir tahmindir ve gönderim anında yenilenir.

## D-024: Her alıcının dilinde metin (ek özellik B3) (2026-11-28)

**Bağlam.** CRM zaten her müşteriye bir `language` (tr/en) değeri veriyor ve materialise bu değeri zaten her mesajda saklıyor. Şimdiye kadar Claude, brief'in dilinde tek bir metin yazıyordu.

**Seçenekler.**
1. Alıcı diline göre metin.
2. Tek metni korumak ve ek özelliği kısmen karşılanmış saymak.

**Karar (ürün sahibi).** 1. seçenek; danışmanın incelemesinden sonra değiştirildi.
- **CRM sayımı** `languages: [{language, total, sms, email}]` alanını kazanır; her kanalda yalnızca izin vermiş müşterileri sayar. Bu alan sayım aracının sonucunda ve saklanan hedef kitlede görünür.
- **`propose_campaign` dört düz alan kazanır** (düz, çünkü hem akış tarayıcısı hem de katı dilbilgisi üst düzey alanları tercih eder):
  - `language` alanının hemen ardından `alt_language`: `""`, `tr` veya `en`
  - `email_body` alanından sonra `alt_sms_body`, `alt_email_subject` ve `alt_email_body`
  - Kullanılmadıklarında boş kalırlar.
- **Doğrulama:**
  - Alternatif metin, birincil metin gibi kontrol edilir (copy-mismatch, C1, C2).
  - Etkin bir kanalda, dili birincil dil olmayan ve izin vermiş müşterileri bulunan bir hedef kitle için o dilde alternatif metin yoksa → `missing_language_copy` sorunu üretilir ve onarım döngüsünde Claude'a geri gönderilir.
  - PATCH ve onay aşamasında bu yalnızca bir uyarıdır. Pazarlamacı alternatif metni silebilir; bu durumda herkes birincil metni alır.
- **Depolama.** Migration 00010, `campaigns.language` (null olabilir; eski satırlar için bilinmiyor anlamına gelir) ve `alt_copy` jsonb alanlarını ekler.
- **Seçim.** Tek bir saf fonksiyon, `CopyFor(campaign, messageLanguage, channel)`, kanal metninin tamamını seçer (hiçbir zaman alanların karışımını değil). Hem materialise render koruması hem de gönderici tarafından kullanılır. `EnabledChannels` yalnızca birincil metne göre kalır.
- **Rapor**, sayıları kanala, dile ve duruma göre gösterir.
- **Dilbilgisi sınırı.** Canlı katı dilbilgisi denemesi, composer değişikliği için bir birleştirme (merge) kapısıdır; kaset ve değerlendirme Haiku 5.5 üzerinde yeniden çalıştırılır.

**Neden.** Zaten var olan veriyi kullanır, her mesajı bütün ve sınır kontrolünden geçmiş tutar; AI1'in onarım döngüsü de Claude'un hedef kitlenin içerdiği her dili kapsamasını sağlar.

**Sonuçlar.**
- Araç ve istem değişikliği saklanan konuşmaları sıfırlar (D-015'teki parmak izi).
- C1, her iki dil için de hedef kitle genelindeki en uzun adları kullanır; bu ihtiyatlı bir yaklaşımdır.

## D-025: Ek özellik B2 (A/B varyantları) yapılmadı (2026-11-28)

**Karar (ürün sahibi).** Atlanır. Mock sağlayıcıda açılma veya tıklama verisi yoktur; bu yüzden bir varyant bölünmesi yalnızca teslimi raporlayabilirdi. README'de "Henüz yapılmayanlar" bölümünde listelenir.
- **2026-11-28'de T22'nin ilk canlı değerlendirmesinden sonra değiştirildi.**
  - **Değerlendirmenin gösterdiği:** İngilizce brief'lerde Claude (Haiku 5.5), hedef kitle yaklaşık %90 Türkçe olduğu için Türkçe metni birincil, İngilizce metni alternatif olarak yazdı. Bu, ürün sahibinin belirttiği geri düşme kuralına ("tr'ye geri düşerek") taslaktaki kuraldan (birincil = brief'in dili) daha iyi uyuyor.
  - **Artık geçerli kural:** metin dilleri hedef kitleyi izler.
    - Seçilen bir kanalda Türkçe konuşanlar varsa → `language` değeri `tr` olur ve İngilizce konuşanlar `en` dilinde `alt_*` metnini alır.
    - Yalnızca İngilizce konuşanlar varsa → `en`, alternatif metin olmadan.
    - Dağılım bilinmiyorsa → brief'in dili.
  - Kampanya adı ve özeti brief'in dilinde kalır.
  - Kural yeni bir öneri sorunu olan `primary_language` ile (onarım döngüsü) uygulanır; böylece sonuç modele bağlı olmaz.

## D-026: İş odaklı yeniden tasarım için Gate A: mevcut arayüz korunur (2026-11-28)

**Bağlam.**
- Ürün sahibi, iş kullanıcılarına daha uygun bir arayüz üzerine araştırma istedi.
- UX2, kaynak gösterilmiş bir araştırma notu ve 10 uygulama maketi üretti (`docs/design/v2/`, `docs/research/02-business-ui.md`). Önerdikleri yön: önce sade bir yanıt, mesajlardan önce insanlar, geliştiriciye yönelik kanıtlar ise "How we know" bölümünün ve bir "Technical details" anahtarının arkasında.

**Karar (ürün sahibi).**
- Mevcut (D-018) arayüz korunur. Zamanlama (D-023) ve dile göre metin (D-024) mevcut ekranlara eklenir; v2 maketlerinin bileşenleri yalnızca davranışsal referans olarak kullanılır.
- Gezinmede "System" adı "Health" olarak değiştirilir.
- Maketlerin gerektirdiği backend eklemelerinden yalnızca "ulaşılan kişi sayısı" ve zamanlanmış kampanyalar için "tahmini ve gerçek hedef kitle" yapılır.

**Sonuçlar.**
- v2 maketleri bir kayıt olarak depoda kalır ve benimsenmedi olarak işaretlenir.
- Yapılmayanlar: teslim edilemeyenler için CSV, mesaj filtreleri, duraklatma nedeni, giriş ekranında DEMO rozeti, SMS maliyeti.

## D-027: Varsayılan olarak Türkçe arayüz, anahtarla İngilizce (2026-11-28)

**Bağlam.**
- Ürün sahibi, 2026-11-28: arayüz Türkçe olmalı. Arayüz İngilizce olarak yazılmıştı; bu nedenle bir dil seçeneği eklenecek: varsayılan Türkçe, bir anahtarla İngilizce.

**Seçenekler.**
1. `vue-i18n`: standart kütüphane; dize anahtarları, çalışma zamanında arama, bir bağımlılık daha.
2. Kendimize ait küçük, tipli bir sözlük modülü: alan başına `defineMessages(en, tr)` dosyaları.
3. İngilizceyi doğrudan Türkçeyle değiştirmek: anahtar yok; ürün sahibi bunu istemedi.

**Karar (orkestratör, ürün sahibinin doğrudan isteği kapsamında).** 2. seçenek.
- `web/src/i18n/`: tek bir reaktif dil ayarı (varsayılan `tr`, `localStorage` içinde saklanır, `<html lang>` özniteliğine yansıtılır), `defineMessages`, dile duyarlı `formatNumber`/`formatPercent`; tarihler `utils/time.ts` içinde.
- Kabuğun üst çubuğunda, giriş sayfasında ve açılış sayfasının başlığında bir `TR | EN` anahtarı.

**Neden.**
- Tip denetleyicisi, her Türkçe sözlüğün İngilizce sözlükle aynı anahtarlara ve argüman listelerine sahip olduğunu kanıtlar; dize anahtarlı aramalar bunu yapamaz.
- Yeni bağımlılık yok (rules §6, D-019'un yığını değişmez) ve dizeler dışında paket boyutu artmaz.
- Sözlükler kendi ekranlarının yanında durur; böylece altı ekran alanı ortak bir dosya olmadan paralel olarak çevrildi.

**Sonuçlar.**
- İçerik çevrilmez: brief, Claude'un çıktısı, metinler ve müşteri verileri.
- Sunucunun yazdığı cümleler arayüzde kararlı `code` değerleriyle çevrilir; bilinmeyen kodlar, kural doğrulama hataları ve `failure_reason` sunucunun İngilizce metnini gösterir (README, "Henüz yapılmayanlar").
- Daha önce var olan her web testi İngilizce çalışır (`src/test/setup.ts`) ve değiştirilmeden geçti. Türkçenin kendi testleri vardır; bunlar arasında Türkçe ekranlarda kalmış İngilizceyi bulan bir dedektör de bulunur. Her ekranın iki dilde de headless Chrome ile gezilmesi, testlerin göremediklerini (CSS ile çizilen etiketler, yerleşim) kontrol etti.
- Sayılar ve tarihler dile uyar (`1.284`, `%30`, `23 Kas`).


## D-028: Tipografi: Newsreader + Hanken Grotesk, italik yok; açılış sayfasında gerçek adlar (2026-11-28, Gate A)

**Bağlam.**
- Ürün sahibi: italik serif ve başlık yazı tipi "AI slop" (yapay zekâ işi özensiz tasarım) gibi duruyor; daha özgün, zarif bir tipografi seçilmeli ve tutarlı biçimde uygulanmalı.
- Açılış sayfası `{{first_name}}` şablon çiplerini gösteriyordu; bunlar bir ziyaretçi için anlamsız. Ürün sahibi adların dinamik olduğunun anlatılmasını istiyor, ama bu şekilde değil.

**Seçenekler (maket `docs/design/type-v3/index.html`, artifact https://claude.ai/artifact/3Unk2J7N6FBoRCUZSN4wFd).**
- A: Newsreader (başlık, optik boyutlar, dik) + Hanken Grotesk (metin) + IBM Plex Mono (veri).
- B: IBM Plex Serif + Plex Sans + Plex Mono.
- C: Bodoni Moda + Albert Sans + Plex Mono.
- Adlar: değişen tek kelime olarak işaretlenmiş ve sayaçla birlikte dönen gerçek adlar; ya da işaretlenmiş tek bir sabit ad.

**Karar (ürün sahibi).** A ve açılış sayfasında işaretlenmiş tek bir sabit ad.

**Sonuçlar.**
- Bricolage Grotesque, Instrument Sans ve Instrument Serif kaldırılır; arayüzde hiçbir şey italik dizilmez. Pazarlamacının kendi sözleri, eğiklikle değil, dik serif ve sinyal renkli bir çizgiyle ayırt edici bir ses taşımaya devam eder.
- Başlık yazı tipinin genişlik ekseni yoktur; bu nedenle dar (condensed) `font-stretch` biçimlendirmesi kaldırılır; başlıklar karakterlerini bunun yerine optik seriften alır.
- Uygulamanın içinde `{{first_name}}` çipleri kalır: pazarlamacılar orada şablon düzenler.

## D-029: Demo hesabı Zeynep'tir ve demo girişi önceden doldurulur (2026-11-28)

**Bağlam.** Ürün sahibi: demo ve açılış sayfasındaki adlar Elif'ten Zeynep'e değiştirilsin (imza da); demo Docker kurulumunda giriş ekranı demo hesabı doldurulmuş olarak açılsın.

**Karar (orkestratör, ürün sahibinin doğrudan isteği kapsamında).**
- `DEMO_USERNAME` varsayılanı `zeynep`, `DEMO_DISPLAY_NAME` varsayılanı `Zeynep K.` olur; açılış sayfasındaki örnek pazarlamacı ve alıcı Zeynep'tir. Onay ekranındaki imza oturumun görünen adını kullandığından bu değişikliği kendiliğinden izler.
- Herkese açık bir `GET /v1/session/demo`, demo kullanıcı adını ve şifresini yalnızca `DEMO_SIGNIN_PREFILL=true` olduğunda (compose'un demo varsayılanı) döndürür; aksi hâlde rota hiç yoktur (404). Bayrak açıkken ve `APP_ENV=uat` iken api başlamayı reddeder.
- Giriş ekranı bir kez sorar ve iki alanı yalnızca boş oldukları sürece doldurur.

**Neden.** Giriş sayfası bir oturum oluşmadan ortamı bilemez (`/v1/app` bir oturum gerektirir) ve kimlik bilgilerini statik pakete gömmek onları her ortama göndermek anlamına gelir. Bir çalışma zamanı bayrağı, web imajını her yerde aynı tutar.

**Sonuçlar.** Demoda sayfaya erişebilen herkes demo şifresini okuyabilir; README bu şifreyi zaten yayımlıyor. Uç nokta yalnızca orada vardır.
