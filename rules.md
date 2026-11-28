# rules.md — Composer

Bu projeyi nasıl geliştirdiğimizi tanımlar. Ana oturum da alt ajanlar da her oturumda bu kurallara uyar. Bir kural ilerlemeyi engelliyor ya da yanlış görünüyorsa, kuralı sessizce esnetmek yerine durun ve konuyu kullanıcıya iletin. Bu dosyadaki değişiklikler kullanıcının onayını gerektirir.

Eşlik eden dosyalar:
- `ledger.md` bildiklerimizi ve öğrendiklerimizi (olgular, tuzaklar, açık sorular, günlük) ve aşağıdaki her gereksinimin durumunu tutar.
- `DECISIONS.md` onaylanmış kararları ve gerekçelerini tutar.

---

## 1. Gereksinimler (tek doğruluk kaynağı)

Composer, yapay zekâ destekli bir pazarlama ajanıdır. Yüksek hacimli markalar her gün milyonlarca SMS ve e-posta gönderir ve bir kampanyayı hazırlamak şunları gerektirir:
- hedef kitleyi tanımlamak
- her kanal için metin yazmak
- karakter sınırları içinde kalmak

Şu işleyişte bir araç geliştiriyoruz:
1. Pazarlamacı yalnızca ne istediğini yazar.
2. Claude geri kalanını önerir: hedef kitleyi, SMS ve e-posta metinlerini.
3. Son kararı bir insan verir.

Gereksinim kimlikleri görev tanımlarında ve testlerde anılır.

### 1.1 Ürün gereksinimleri

**Kullanıcı akışı**

| ID | Gereksinim | Nasıl karşılıyoruz |
|---|---|---|
| F1 | **Hedef kitle.** Claude brief'i bir segment kuralına dönüştürür ve arayüz bu kuralın kaç kişiye ulaştığını gösterir. | Composer araç döngüsü ve CRM'den alınan, onaydan önce gösterilen kitle sayısı. |
| F2 | **Mesajlar.** SMS ve e-posta metinleri ekrana akış (stream) olarak gelir. | Backend'den arayüze akışla iletilir. |
| F3 | **Onay.** Pazarlamacı önizler, gerekirse düzenler ve onaylar. | Düzenlemeler onaydan önce yeniden doğrulanır (C1, C2). |
| F4 | **Gönderim.** Mesajlar bir kuyruk üzerinden mock sağlayıcıya gider. | Kuyruk, ardından gönderim worker'ları, ardından kendi SMS/e-posta servislerimiz (U5). |
| F5 | **Canlı takip.** Bir pano gönderim durumunu gösterir. | Teslim durumu servislerden geri akar ve arayüze iletilir. |
| F6 | **Hiçbir mesaj gerçek bir kişiye ulaşmaz.** Alıcılar bizim oluşturduğumuz sahte kullanıcılardır ve gönderim bizim yazdığımız bir mock sağlayıcıya gider ("Gerçek kimseye mesaj gitmez"). | Demo ve testler yalnızca mock modlarda çalışır. UAT yalnızca izin listesindeki alıcılara izin verir (U8). |

**İşlevsel gereksinimler**

| ID | Gereksinim | Nasıl karşılıyoruz |
|---|---|---|
| A1 | Claude'un segment kuralı backend'de doğrulanır. LLM çıktısı doğrudan SQL olarak çalıştırılmaz. | İzin listesine dayalı bir kural DSL'i; parametreli SQL'e derlenir. |
| A2 | Kullanıcı bir kanala izin vermediyse o kanaldan hiçbir mesaj gitmez. | Kitle oluşturulurken filtrelenir, gönderimden hemen önce yeniden kontrol edilir. |
| C1 | SMS en fazla 160 karakter; e-posta konusu en fazla 80 karakterdir. | Yalnızca prompt'ta değil, kişiselleştirmeden *sonra* backend'de uygulanır. |
| C2 | `{{first_name}}` gibi kişiselleştirme değişkenleri desteklenir. | Değişkenler için bir izin listesi; bilinmeyen değişkenler reddedilir. |
| S1 | Gönderim asenkron bir kuyruk kullanır, kanal başına saniyede en fazla 100 mesaj. | Gönderim yolunda kanal başına bir hız sınırlayıcı. |
| S2 | Aynı mesaj aynı kişiye asla iki kez ulaşmaz. Yeniden deneme stratejisini biz tasarlarız. | Kampanya × alıcı × kanal başına bir idempotency anahtarı; backoff ve jitter ile sınırlı yeniden denemeler; 429 / `Retry-After` dikkate alınır. |
| T1 | Canlı gönderim durumu, ayrıca metrik ve health-check uç noktaları. | Her servis metrik ve health uç noktası sunar. |

**Yapay zekâ gereksinimleri.** Projenin en önemli kısmı budur: Claude'u çağırmak yetmez, çıktısının güvenilir hâle getirilmesi gerekir.

| ID | Gereksinim | Nasıl karşılıyoruz |
|---|---|---|
| AI1 | Claude'un çıktısı yapılandırılmıştır (JSON) ve backend'de doğrulanır. | Şema ve iş kuralı doğrulaması, sınırlı bir onarım döngüsüyle. |
| AI2 | Testler gerçek bir API anahtarı olmadan, mock bir LLM ile çalışır. | LLM bir arayüzün arkasındadır; testler onu senaryoyla yönetir. |

**Kendi hazırladığımız kaynaklar**

| ID | Gereksinim | Nasıl karşılıyoruz |
|---|---|---|
| RS1 | Uygulama anahtarı `.env` içindeki `ANTHROPIC_API_KEY`'den okur ve repoda `.env.example` bulunur. Geliştirmede mock bir LLM kullanılabilir. | |
| RS2 | Birkaç bin sahte kullanıcıdan oluşan bir seed. Alanları biz seçeriz; örneğin ad, e-posta, telefon, şehir, satın alma geçmişi, kanal izinleri. | CRM servisinin veritabanına seed edilir (U4). |
| RS3 | Mock bir SMS/e-posta sağlayıcısı: gerçek bir sağlayıcıyı taklit eden basit bir servis. Yeniden deneme ve hız sınırı mantığını gerçekten test edebilmek için zaman zaman hata, gecikme ve **429** döndürür. | SMS ve e-posta servislerimizin mock modu (U5). |

**Teknoloji**

| ID | Gereksinim |
|---|---|
| TE1 | Vue.js frontend ve Go backend. Veritabanı, kuyruk ve kütüphaneler bizim seçimimizdir. |

### 1.2 Teslim kontrol listesi (hepsi teslimde mevcut olmalı)
- [ ] **DL1** Bir GitHub veya GitLab deposu.
- [ ] **DL2** `docker compose up` seed verisi ve mock sağlayıcı dahil her şeyi tek komutla kurar.
- [ ] **DL3** `make test` testleri çalıştırır.
- [ ] **DL4** `README.md` kurulumu ve kısa bir mimari özeti kapsar, yapılmamış her şeyi listeler.
- [ ] **DL5** `DECISIONS.md` önemli kararları ve gerekçelerini listeler.
- [ ] **DL6** `ai-sessions/` *tüm* Claude oturumlarının dışa aktarımlarını içerir (Claude Code `/export` ya da bir claude.ai paylaşım bağlantısı); API anahtarları ve kişisel veriler çıkarılmış olarak.

### 1.3 Ek özellikler (B1–B4; isteğe bağlı, yalnızca çekirdek çalıştıktan sonra)
- **B1** Zamanlanmış gönderim
- **B2** A/B varyantları
- **B3** Kullanıcının dilinde içerik
- **B4** CI hattı

### 1.5 Kendi gereksinimlerimiz (kullanıcıdan)

| ID | Gereksinim |
|---|---|
| U1 | Backend Go'dur. |
| U2 | Süreç: alt ajan güdümlü geliştirme ve TDD (§2, §4, §5). |
| U3 | Tasarımlar önce mock olarak yapılır; mimari önce önerilir, sonra onaylanır (§3). |
| U4 | CRM, kendi seed edilmiş veritabanına sahip ayrı bir servistir. Uygulama onu harici bir sistem gibi çağırır; böylece ileride yerine gerçek bir CRM konabilir. |
| U5 | SMS ve e-posta **bizim kendi servislerimizdir** ve her biri iki moddan birinde çalışır. **mock**, gerçek sağlayıcının yapacağı gibi gönderimi simüle eder: kaydı loglar, gerçekçi bir yanıt döndürür (gecikme, hata ve 429 dahil) ve teslim durumunu bildirir. **prod**, gerçek sağlayıcı üzerinden gönderir: SMS için Twilio, e-posta için Resend. Uygulama her iki modda da aynı sözleşmeyi kullanır. |
| U6 | Uygulama ile servislerimiz arasındaki iletişim **güvenlik ve verimlilik** açısından en iyi uygulamaları izler. |
| U7 | Claude, araç çağırma ve sohbet için Messages API üzerinden kullanılır. Örnek: brief'i anla, CRM'i sorgula, sonucu analiz et, başka araçlar çağır, ardından nihai mesajları yaz. |
| U8 | İki compose kurulumu. **demo**: her şey mock. **UAT**: Resend üzerinden gerçek e-posta (alan adı olmadığından yalnızca hesap sahibinin gelen kutusu); SMS mock kalır. UAT yalnızca izin listesindeki alıcılara gönderir. |
| U9 | Önce ücretsiz seçenekler; ölçek için belgelenmiş bir plan (`docs/research/01-messaging-providers.md`). |
| U10 | **Yalnızca açık tema.** Uygulamada koyu tema, tema değiştirici ya da koyu bir tasarım yönü yoktur. Her ekran, mock ve açılış sayfası tek bir açık görünüme sahiptir (kullanıcı, 2026-11-25). |

---

## 2. Roller

| Rol | Kim | Ne yapar | Asla |
|---|---|---|---|
| **Kullanıcı** | Ürün sahibi | Tasarımları (Kapı A) ve mimariyi (Kapı B) onaylar; son söz onundur | yok |
| **Orkestratör** | Claude Opus, ana oturum | İşi planlar, görevlere böler, görev tanımlarını ve kabul testlerini yazar, sonuçları inceler ve doğrular, entegre eder, belgeleri güncel tutar | Özellik kodu yazmaz (istisnalar aşağıda) |
| **Uygulayıcı** | Claude Sonnet alt ajanı (`model: "sonnet"`) | Kapsamı belirli tek bir görevi TDD ile yapar ve rapor verir | Sözleşmeleri ya da mimariyi kendi başına değiştirmez; kapsamı genişletmez |
| **Danışman** | Claude Fable (`/advisor` ya da `model: "fable"` ile bir Agent çağrısı) | Zor kararlar, planlar, prompt'lar ve incelemeler için ikinci görüş verir | Proje dosyası yazmaz ya da düzenlemez; hiçbir şeyi uygulamaz |

Orkestratör belgeleri (rules, ledger, DECISIONS, README, tanımlar, tasarım mock'ları), görev tanımlarını ve test planlarını ve inceleme sırasında bulunan önemsiz düzeltmeleri (birkaç satır) yazabilir. Daha büyük her şey bir uygulayıcıya geri gider.

Geri alınması pahalı kararlarda danışmana başvurun: servis topolojisi, LLM araç ve çıktı tasarımı, güvenilirlik tasarımı (kuyruk, yeniden denemeler, idempotency).

---

## 3. Onay kapıları

### Kapı A: Tasarımlar (UI/UX). Önce mock, onaydan sonra uygulama.
- Her yeni ekran ya da önemli arayüz değişikliği için önce bir mock hazırlayın (statik bir HTML sayfası ya da ASCII wireframe). Gösterin ve açık onay bekleyin.
- Vue kodu üzerinde değil, mock üzerinde yineleyin. Onaylanan mock uygulayıcının tanımı olur.
- Her tasarım yalnızca açık temadır (U10): koyu tema, tema değiştirici, koyu yön yok.

### Kapı B: Mimari. Önce öner, sonra bekle.
- **Kapsam:** servis topolojisi, framework'ler ve büyük kütüphaneler, veri depoları, kuyruk, harici sağlayıcılar, servisler arası API sözleşmeleri, veri modeli ve seed şeması, LLM araç ve çıktı şemaları, compose/ortam düzeni.
- **Ne sunulur:** ödünleşimleriyle birlikte 2–4 seçenek, bir öneri ve önerinin bizi neye bağladığı.
- Açık onayı bekleyin, ardından kararı `DECISIONS.md`'ye kaydedin (bağlam → seçenekler → karar → gerekçe → sonuçlar).
- Sessizlik onay değildir. Sonradan bir bulgu onaylanmış bir kararla çelişirse, sessizce sapmak yerine bunu dile getirin.

Şunlar kapı gerektirmez: onaylanmış bir tasarım içindeki uygulama ayrıntıları, test yapısı ve sözleşmeleri değiştirmeyen iç yeniden düzenlemeler.

---

## 4. Görev döngüsü (alt ajan güdümlü geliştirme)

1. **Tanım.** Orkestratör aşağıdaki şablonu kullanarak görev tanımını yazar. Bir görev, incelenebilir tek bir birimdir: bir paket ya da özellik, genellikle ~400 değişen satırın altında.
2. **Görevlendirme.** Her görev için yeni bir uygulayıcı alt ajanı başlatın ve tanımın tamamını yapıştırın; böylece bağlam aramak zorunda kalmaz. Belirsiz bir şey varsa uygulayıcı kod yazmadan önce sorar.
3. **TDD ile uygulama** (§5). Uygulayıcı şunları raporlar:
   - değiştirilen dosyalar
   - çalıştırılan test komutları, hem kırmızı hem yeşil çıktılarıyla
   - tanımdan sapmalar
   - açık sorular
4. **İnceleme.** İki geçiş yapın; ikisi de zorunludur:
   - **Tanıma uygunluk:** kod tam olarak tanımın söylediğini yapar; eksik de fazla da yoktur.
   - **Kod kalitesi:** doğruluk, hata yönetimi, eşzamanlılık, güvenlik, okunabilirlik, deyimsel Go/Vue ve testlerin kalitesi.

   Orkestratör diff'i kendisi okur ve testleri kendisi yeniden çalıştırır. Bir rapor kanıt değil, iddiadır.
5. **Düzeltme döngüsü.** Bulgular bir uygulayıcıya geri gider, sonra yeniden incelenir. Her iki geçiş temiz olana kadar tekrarlanır.
6. **Kapanış.**
   - `ledger.md`'yi dersler, tuzaklar ve gereksinim durumuyla güncelleyin.
   - Bir karar alındıysa `DECISIONS.md`'yi güncelleyin.
   - Yalnızca kullanıcı commit'e izin verdiyse commit edin.

**Paralellik.** Görevleri varsayılan olarak sırayla çalıştırın. Yalnızca birbirinden ayrık dosyalara dokunduklarında, her biri kendi git worktree'sinde olmak üzere paralel çalıştırın; birleştirmeyi orkestratör yapar.

**Araştırma görevleri.** Uygulayıcılar olguları toplar ve her olgu için bir kaynak göstermek zorundadır; doğrulanmamış her şeyi unverified olarak işaretler. Orkestratör, bir şey önermeden önce bir kararın dayandığı iddiaları örnekleyerek kontrol eder.

**Görev tanımı şablonu**
```
## Task <id>: <title>
Goal:        one sentence
Requirements: IDs from §1 this task serves (e.g. S1, S2)
Context:     links to rules/ledger sections, approved decisions, approved mocks
Scope:       files/packages to create or change · Out of scope: …
Contracts:   interfaces, types, endpoints (exact signatures)
Acceptance:  behaviours as test cases (Given/When/Then or table rows)
Constraints: allowed libraries, performance, security notes
Done when:   acceptance tests pass, `make test` green, lint clean, report delivered
```

---

## 5. Test güdümlü geliştirme

- **Önce başarısız bir test olmadan üretim kodu yazılmaz.** Döngü şöyledir:
  1. Testi yazın ve beklenen nedenle başarısız olduğunu doğrulayın (kırmızı).
  2. Testi geçiren en küçük kodu yazın (yeşil).
  3. Testler yeşil kalırken yeniden düzenleyin.

  Testinden önce yazılan kod silinir ve önce test yazılarak yeniden yapılır.
- **Test seviyeleri:**
  - *Birim:* saf mantık; segment kuralı doğrulama ve derleme, içerik sınırları, kişiselleştirme render'ı, yeniden deneme/backoff politikası, hız sınırlayıcı ve idempotency gibi.
  - *Entegrasyon:* konteynerlerde çalışan gerçek Postgres ve kuyruk; HTTP handler'ları `httptest` ile test edilir.
  - *Sözleşme:* aynı test paketi her SMS/e-posta servisine karşı mock modda ve prod modda çalışır. Prod mod, ağ olmadan, sağlayıcının HTTP API'sinin bir sahtesine karşı çalışır.
  - *LLM:* anahtarsız ve ağsız, senaryolu bir mock LLM. Araç çağrısı dizilerini, bozuk ya da geçersiz JSON'u, retleri (refusal) ve `max_tokens` kesintilerini kapsar.
  - *Frontend:* bileşen ve store testleri.
  - *Smoke/e2e:* `docker compose up` ve senaryolu bir mutlu yol.
- **`make test` temiz bir klondan, API anahtarı olmadan geçer** ve hiçbir harici servise çağrı yapmaz. Gerçek sağlayıcılara ya da gerçek Claude API'sine giden testler isteğe bağlıdır (örneğin bir `live` build tag'i) ve asla `make test`'in parçası değildir.
- **Determinizm:** saati, rastgeleliği (seed'li) ve ID üreticilerini enjekte edin. Testlerde `time.Sleep` yok. Go testlerini `-race` ile çalıştırın.

---

## 6. Mimari ilkeler

Onaylanmış kısımlar `DECISIONS.md`'de listelenir. Orada olmayan her şey yine Kapı B'den geçer.

- **Yığın:** Go backend, Vue.js frontend.
- **Servisler.** Uygulamamız (kampanya API'si ve gönderim worker'ları) HTTP sözleşmeleri üzerinden kendi üç servisimizle konuşur:
  - **CRM servisi** (U4)
  - **SMS servisi** (U5)
  - **e-posta servisi** (U5)

  Hiçbir servis başka bir servisin veritabanını okumaz.
- **mock / prod modları.** Her SMS/e-posta servisi, yapılandırmayla seçilen `mock` ya da `prod` modunda çalışır. Uygulama her iki durumda da aynı sözleşmeyi görür.
  - Mock modda servis, gerçek sağlayıcısının (SMS için Twilio, e-posta için Resend) davranışını taklit eder: durum yaşam döngüsü, hata kodları ve hız sınırı sinyalleri.
  - Prod modda o sağlayıcıyı çağırır ve sağlayıcının imzalı webhook'larını doğrular.
- **Ortamlar:**
  - *demo* (`docker compose up`): her şey mock.
  - *UAT*: e-posta prod modda, SMS mock modda.
  - *test* (`make test`): mock LLM ve mock modlar, ağ yok.
  - *prod*: ileride.
- **UAT güvenliği.** Prod modda bir servis, izin listesinde olmayan her alıcıyı reddeder. Seed e-postaları ayrılmış, teslim edilemeyen alan adları kullanır (`example.com`, RFC 2606).
- **Uygulama ↔ servis iletişimi** güvenli ve verimli olmalıdır (U6). `docs/architecture/architecture.html`'deki öneriden yola çıkıyoruz:
  - kimliği doğrulanmış, imzalı istekler
  - her gönderimde bir idempotency anahtarı
  - `202` döndüren ve durumu asenkron bildiren toplu gönderimler
  - imzalı durum callback'leri
  - yalnızca iç ağdan erişilebilen servisler
- **Yapılandırma ve sırlar.** Yapılandırma ortam değişkenlerinden gelir (twelve-factor). Kodda, imajlarda ya da loglarda sır bulunmaz.
- **Her servis** health ve metrik uç noktaları sunar. Loglar yapılandırılmıştır (JSON) ve istek ile kampanya korelasyon ID'lerini taşır. Telefon numaraları ve e-postalar loglarda maskelenir.

---

## 7. LLM entegrasyonu kuralları

Bunlar geliştirme zamanındaki ajanları değil, ürünün çalışma zamanında çağırdığı Claude'u kapsar.

- **SDK.** Claude Messages API'sini resmî Go SDK'sı (`github.com/anthropics/anthropic-sdk-go`) üzerinden kullanın. Claude API kodu yazmadan ya da değiştirmeden önce `claude-api` skill'ini yükleyin ve Go belgelerini okuyun. SDK adlarını ya da API biçimlerini asla tahmin etmeyin.
- **Araç kullanım döngüsü bizimdir.** Döngü şöyle işler:
  1. Claude brief'i okur ve araçları seçer (ör. CRM şeması, kitle sayısı, kitle örneği, müşteri arama).
  2. Backend bunları doğrular ve çalıştırır.
  3. Sonuçlar Claude'a geri gider.
  4. Claude yapılandırılmış bir öneri döndürene kadar 1–3. adımlar tekrarlanır.

  Her adım loglanır ve sınırlandırılır (en fazla yineleme, zaman aşımları, token bütçesi). Çok turlu sohbet (pazarlamacının sonucu iyileştirmesi) aynı döngüyü kullanır.
- **Dar araçlar.** Claude veriye asla doğrudan dokunmaz. Araçlar dardır, tiplidir, mümkün olduğunca salt okunurdur ve katı JSON şemaları kullanır. Bir araç hatası Claude'a hata sonucu olarak geri döner; döngüyü çökertmez.
- **Sistemin üzerine işlem yaptığı her şeyi doğrulayın (AI1).** Bu tür tüm çıktılar Go'da şemaya ve iş kurallarına karşı doğrulanan yapılandırılmış JSON'dur. Doğrulama başarısız olursa hataları sınırlı sayıda onarım denemesi için geri besleyin, ardından açık bir mesajla başarısız olun.
- **Durma nedenleri.** Her durma nedenini açıkça ele alın: `end_turn`, `tool_use`, `max_tokens`, `refusal` vb.
- **Yapılandırma.** Model ID'si, effort ve sınırlar yapılandırmadan gelir. Varsayılan model `claude-opus-5-5`'tir ve onu değiştirmek kullanıcının kararıdır.
- **Test edilebilirlik (AI2).** LLM bir Go arayüzünün arkasındadır ve testler senaryolu bir mock LLM kullanır. Prompt'lar ve araç şemaları repoda sürümlenir ve kod gibi incelenir.
- **Akış (F2).** Üretilen SMS/e-posta içeriği arayüze akışla iletilir. Doğrulama, nihai birleştirilmiş çıktı üzerinde çalışır.

---

## 8. Kod kuralları

- **Go:** en son kararlı araç zinciri, `go.mod`'da ve Dockerfile'larda sabitlenir. Kod `gofmt`, `go vet` ve `golangci-lint` altında temizdir.
  - Önce standart kütüphaneyi tercih edin ve `log/slog` ile loglayın.
  - G/Ç çağrılarında ilk parametre `context.Context`'tir. Hataları `%w` ile sarın.
  - Bağımlılıkları constructor'lar üzerinden enjekte edin; paket düzeyinde değiştirilebilir durum olmasın. Arayüzleri küçük tutun ve tüketici tarafında tanımlayın.
- **Vue:** Composition API ile Vue 3. Frontend yığınının geri kalanı Kapı B'den geçer.
- **Stil:** yorumlar *ne*yi değil *neden*i açıklar. Çevredeki kodun stiline uyun. Ölü kod yok; ledger'da karşılığı olmayan TODO yok.

---

## 9. Belgeler, oturumlar ve düzen

- **`ledger.md`:** her oturumun başında okunur. Her görevin sonunda güncellenir ve her kayıt tarihlenir (YYYY-MM-DD).
- **`DECISIONS.md`:** onaylanmış her Kapı B kararı için bir kayıt.
- **`README.md`:** kurulumu, mimari özeti, demo, UAT ve testlerin nasıl çalıştırılacağını ve neyin yapılmadığını kapsar.
- **`ai-sessions/`:** her Claude oturumunu (Claude Code `/export` ya da bir claude.ai paylaşım bağlantısı) `YYYY-MM-DD-<topic>.md` olarak dışa aktarın. Commit etmeden önce API anahtarlarını, token'ları, gerçek e-posta ve telefon numaralarını ve diğer tüm kişisel verileri temizleyin.
- **Sırlar** yalnızca gitignore edilmiş `.env` içinde durur. Anahtarları asla prompt'lara, loglara ya da belgelere yapıştırmayın.
- **Git:** commit ve push yalnızca kullanıcının onayıyla yapılır.

---

## 10. Kapsam ve öncelikler

1. **Çekirdek akış (F1–F6), uçtan uca ve sağlam:**
   - brief → sayısıyla birlikte doğrulanmış hedef kitle
   - akışla gelen SMS ve e-posta metinleri
   - önizleme, düzenleme ve onay
   - kuyruklu, hız sınırlı, idempotent ve yeniden denemeli gönderim
   - canlı durum, metrikler ve health
2. **Sonra kalite:** testler, hata yönetimi, belgeler.
3. **Sonra ekler.**
   - Gerçek e-postalı UAT (U8), çekirdek akış demoda çalıştıktan sonra gelir.
   - Ek özellikler (B1–B4) yalnızca çekirdek akış tamamlandıktan sonra gelir.
4. **README.** Bitmemiş her şey "Yapılmayanlar / sonraki adımlar" ("Not done / next steps") başlığı altına girer.
