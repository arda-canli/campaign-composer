# Composer

Composer, yapay zekâ destekli bir pazarlama ajanıdır. Pazarlamacı kampanyada ne istediğini tek bir cümleyle yazar; Claude, Messages API üzerinden bir araç döngüsü (tool loop) çalıştırarak hedef kitleyi (doğrulanmış bir segment kuralı) ve SMS ile e-posta metinlerini önerir. Son kararı her zaman bir insan verir: metni inceler, gerekirse düzenler ve onaylar. Mesajlar hız sınırlı, idempotent bir kuyruk üzerinden kendi SMS ve e-posta servislerimize gider ve teslim durumu canlı izlenir.

Temel akış:
- **Brief:** pazarlamacı isteğini doğal dille yazar.
- **Hedef kitle:** Claude brief'i bir segment kuralına çevirir; arayüz bu kuralın kaç kişiye ulaştığını gösterir.
- **Metin:** SMS ve e-posta metni yazılırken ekrana akar; karakter sınırları sunucuda denetlenir.
- **Onay:** pazarlamacı önizler, düzenler ve onaylar.
- **Canlı gönderim:** mesajlar kuyruktan, kanal başına hız sınırıyla gönderilir; durum canlı izlenir ve sonunda bir rapor çıkar.

> **Durum (2026-11-28): temel akış uçtan uca çalışıyor ve gönderim yolu üst sınırda yük testinden geçti.**
> - **Yapılanlar:**
>   - **Backend, brief'ten teslime kadar:** CRM, composer (Claude'un doğrulama ve onarım içeren araç döngüsü), kampanya API'si, onay, deneme başına kayıt tutan hız sınırlı ve idempotent gönderim worker'ı, mock sağlayıcılar, teslim geri çağrıları (callback), uzlaştırıcı (reconciler) ve canlı durum.
>   - **Vue uygulaması:** tanıtım sayfası, giriş, kampanyalar, oluşturma, inceleme ve düzenleme, onay, canlı gönderim, mesaj inceleyici, kampanya raporu ve sistem durumu.
>   - `docker compose up` hepsini çalıştırır; `make smoke` bir kampanyayı baştan sona ön kapıdan (nginx) geçirir.
> - **Yük kanıtı:** gerçek compose yığını üzerinden, çökme ve hatalar enjekte edilerek 15 tam boyutlu koşu (yaklaşık 1,5 milyon mesaj); bkz. [Yük altında](#yük-altında).
> - **Gerçek Claude istemcisi** `ANTHROPIC_API_KEY` tanımlıyken çalışır ve canlı API'ye karşı doğrulanmıştır (`make eval`: Haiku 5.5 üzerinde 5 brief'in 5'i, tüm hijyen denetimleri yeşil). Anahtar yoksa composer senaryolu bir demo LLM kullanır ve arayüz bunu açıkça belirtir.
>
> Bkz. [Henüz yapılmayanlar](#henüz-yapılmayanlar).

---

## Çalıştırma

```sh
docker compose up --build      # then open http://localhost:3000
# or in the background, waiting until every service is healthy:
docker compose up --build -d --wait
```

Bu komut her şeyi derler ve başlatır:
- Postgres
- CRM: ilk açılışta 5.000 sahte müşteriyle bir kez doldurulur, sonraki açılışlarda dokunulmaz
- SMS ve e-posta mock servisleri
- kampanya API'si ve worker
- nginx arkasındaki web uygulaması

Başka bir şey gerekmez. `cp .env.example .env` isteğe bağlıdır, çünkü her değerin bir demo varsayılanı vardır. 3000 portu doluysa `.env` içinde `WEB_PORT` değerini ayarlayın.

**Docker'ın derleme için yaklaşık 3 GB belleğe ihtiyacı vardır.** Anthropic Go SDK tek ve çok büyük bir pakettir; Dockerfile'daki sınırlarla bile derlenmesi yaklaşık 1,5 GB'ta tepe yapar. 3 GB'ın altındaki bir Docker VM derleyiciyi sonlandırabilir; bu durumda Docker Desktop'ın Resources ayarlarından belleği artırın.

- **Hiçbir mesaj gerçek bir kişiye ulaşmaz.** Tüm servisler mock modda çalışır, alıcılar üretilmiş sahte müşterilerdir ve e-postalar ayrılmış `example.com` alan adını kullanır (F6).
- **API anahtarı gerekmez.** `ANTHROPIC_API_KEY` yoksa composer senaryolu bir demo LLM kullanır ve arayüz bunu bir bantla belirtir (D-010).
- **Anahtarla:** `.env` içinde `ANTHROPIC_API_KEY` değerini ayarlayın; composer Claude'u çağırır. Modeli `LLM_MODEL` seçer: varsayılan `claude-opus-5-5`'tir, denemek için ucuz bir seçenek `claude-haiku-5-5`'tir.
- **Giriş:** http://localhost:3000/app adresini açın ve aşağıdaki demo hesabını kullanın.

```sh
make smoke        # starts the stack and runs one campaign from brief to delivered through nginx; leaves the stack running
make down         # stops it (make smoke-clean also deletes its data)
```

`make smoke` her adımı denetler: akış, sayılar, maskeleme, sağlık ve istemci başına giriş kısıtlaması. Son olarak mock sağlayıcıların **hiçbir alıcıyı iki kez görmediğini** doğrular. Bir koşu dizüstü bilgisayarda yaklaşık 25 sn sürer: oluşturma ≈ 4 sn, ardından iki kanalda 90/s hızla yaklaşık 1.150 alıcı.

| Ne | Nerede | Kimlik bilgileri |
|---|---|---|
| Uygulama (nginx; yayımlanan tek port, yalnızca loopback) | http://localhost:3000 | kullanıcı `zeynep`, şifre `demo-password` (`DEMO_USERNAME`, `DEMO_PASSWORD`); demoda giriş formu önceden doldurulmuş gelir (`DEMO_SIGNIN_PREFILL`) |
| API | uygulama üzerinden, `/v1/...` altında | girişte alınan oturum çerezi |
| `api` :8080, `worker` :8081, `crm` :8070, `sms-service` / `email-service` :8090, Postgres | yalnızca iç ağlar | `.env.example` içindeki demo token'ları (yalnızca demo) |
| `make test` için test veritabanı | localhost:55432 | `postgres` / `postgres` |

Her servisin `/healthz`, `/readyz` ve `/metrics` uç noktası vardır, ancak yalnızca kendi iç portunda. nginx sadece `/v1/` yolunu yönlendirir; `/metrics`, `/readyz` ve `/internal/` teslim geri çağrıları http://localhost:3000 üzerinde 404 döner. Çalışan bir yığında api'nin metriklerini okumak için aynı ağdaki web konteyneri üzerinden gidin (diğerleri için `api:8080` yerine `worker:8081`, `crm:8070`, `sms-service:8090` veya `email-service:8090` yazın):

```sh
docker compose exec -T web wget -qO- http://api:8080/metrics | head
```

## Kullanım

Uygulamada:
1. http://localhost:3000/app adresini açın. Demoda giriş formu `zeynep` / `demo-password` ile zaten doludur: **Giriş yap** düğmesine basın.
2. Yeni bir kampanya başlatın ve örnek brief'i yapıştırın: *Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.*
3. Claude'un adımlarını izleyin. Önce hedef kitle kuralı ve müşteri sayısı görünür, ardından SMS ve e-posta metni akarak gelir.
4. Metni ve kuralı inceleyin. İstediğiniz yeri düzenleyin; sunucu siz yazarken sınırları yeniden denetler.
5. İmzalayıp onaylayın. Kampanya kuyruğa alınır.
6. Canlı gönderim ekranında izleyin, ardından kampanya raporunu ve mesaj inceleyicide herhangi bir mesajı açın.

Arayüz **varsayılan olarak Türkçedir**. Üst çubuktaki **TR | EN** düğmesi (giriş sayfasında ve tanıtım sayfasının başlığında da vardır) sayfayı yeniden yüklemeden tüm ekranları bir anda İngilizceye çevirir; seçim tarayıcıda saklanır (`localStorage`, anahtar `composer.locale`). Yalnızca arayüzün kendi sözcükleri değişir: brief, Claude'un önerisi, metinler ve müşteri verileri yazıldığı gibi kalır.

Aynı akış API üzerinden. Durum değiştiren çağrılar, uygulamanın adresiyle eşleşen bir `Origin` başlığı ister:

```sh
B=http://localhost:3000; H='Content-Type: application/json'
BRIEF="Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

# sign in (the cookie goes to the jar), then create a draft
curl -s -c jar -H "Origin: $B" -H "$H" -d '{"username":"zeynep","password":"demo-password"}' $B/v1/session
ID=$(curl -s -b jar -H "Origin: $B" -H "$H" -d "{\"brief\":\"$BRIEF\"}" $B/v1/campaigns | jq -r .id)

# compose: an SSE stream (audience, draft, validation, proposal, done)
curl -sN -b jar -H "Origin: $B" -H "$H" -d "{\"brief\":\"$BRIEF\"}" $B/v1/campaigns/$ID/compose

# approve the version you reviewed, then poll until "completed"
V=$(curl -s -b jar $B/v1/campaigns/$ID | jq .version)
curl -s -b jar -H "Origin: $B" -H "$H" -d "{\"version\":$V}" $B/v1/campaigns/$ID/approve
curl -s -b jar $B/v1/campaigns/$ID | jq '{status, counts}'
```

`GET /v1/campaigns/$ID/live` durumu değiştikçe akış olarak gönderir. Eski bir sürümü onaylamak 409 döner; böylece incelemenizden sonra yapılmış bir düzenleme yanlışlıkla gönderilmez.

Hemen göndermek yerine zamanlamak için onay gövdesine bir gönderim zamanı ekleyin (1 dakika ile 30 gün sonrası arası); başlamadan önce `POST /v1/campaigns/$ID/unschedule {"version": N}` ile iptal edebilirsiniz:

```sh
AT=2026-12-01T09:00:00+03:00   # any RFC 3339 time from 1 minute to 30 days from now
curl -s -b jar -H "Origin: $B" -H "$H" -d "{\"version\":$V,\"send_at\":\"$AT\"}" $B/v1/campaigns/$ID/approve
```

Her dildeki metin kampanyanın üzerindedir (`language`, `alt_copy`), hedef kitlenin dil dağılımı `audience.languages` alanındadır; gönderimden sonra `GET /v1/campaigns/$ID/stats` yanıtında `people` ve kanal başına `languages` dağılımı bulunur.


## Test

```sh
make test       # starts a test Postgres in Docker, runs every Go test with the race detector, and the web app's tests
make test-unit  # the same without Docker: the tests that need Postgres skip
make lint       # golangci-lint, eslint and the TypeScript type check
```

Makinede gerekenler:
- **Docker:** `make test` (test Postgres'i) için ve makinede Node 22 yoksa web testleri için.
- **Go 1.27.4** (`go.mod` içindeki `go` satırı).
- **Node 22.12 veya üzeri** web testleri için; ya da hiçbir şey: `make web-test` gerekirse bir `node:22-alpine` konteynerine düşer.
- **golangci-lint 2.15**, `make lint` için.

Test Postgres'i localhost:55432 üzerinde dinler. Bu port başka bir şey tarafından kullanılıyorsa `make test TEST_DB_PORT=55433` çalıştırın. Tek bir test veritabanı vardır (compose projesi `campaign-composer-test`); yeni bir port ikinci bir veritabanı başlatmaz, mevcut olanı taşır.

CI (`.github/workflows/ci.yml`) her push ve pull request'te çalışır: test Postgres'ine karşı Go lint ve testleri; web lint, tip denetimi, testler ve derleme; ve tüm yığını `docker compose` ile derleyip bir kampanyayı nginx üzerinden geçiren `make smoke`.

`make test` hiçbir API anahtarı istemez ve localhost dışında ağ çağrısı yapmaz. Testler gerçek Postgres, gerçek River, `httptest` sunucuları, enjekte edilmiş saatler ve tohumlanmış (seeded) rastgelelik kullanır. Hiçbir test uyumaz (sleep); tek istisna olan SSE yazma süresi (write deadline) testi, gerekçesini içinde belgeler.

---

## Mimari

```
 browser ──REST/SSE──▶ api ──────────────┐            ┌──▶ sms-service  ──(mock: simulated delivery)──┐
                        │  approve: 1 tx │            │                                               │
                        ▼                ▼            │                                               │
                   Postgres (campaign db + River queue) ◀── worker ──paced, idempotent sends──▶ email-service
                        ▲                             │   (consent re-check via crm)                  │
                        └──── signed delivery callbacks ◀─────────────────────────────────────────────┘
                   crm (own database) ◀── audience count / export / consent check
```

- **Üç binary:** `app` (`api` ve `worker` rolleri), `crm` ve `provider` (tek imaj; sms-service ve email-service olarak çalışır). Bkz. D-005.
- **Kuyruk, Postgres üzerinde River'dır** (D-006). Satırlar ve onlar üzerinde çalışan işler tek bir transaction içinde commit edilir.
- **Kendi SMS ve e-posta servislerimizin** her birinin, tek bir sözleşme arkasında bir `mock` ve bir `prod` modu vardır (D-002, D-007). Prod sürücüleri yol haritasındadır: UAT e-postası için Resend ve ince bir Twilio sürücüsü.
- **CRM, kendi veritabanı olan ayrı bir servistir** (U4). Uygulama onu harici bir sistem gibi çağırır: hedef kitle DSL'i, sayımlar, maskelenmiş bir örneklem, dışa aktarım, izin denetimleri.

## Gereksinimler nasıl karşılanıyor

| Gereksinim | Nasıl | Nerede kanıtlanıyor |
|---|---|---|
| **A1** — kural asla SQL olarak çalıştırılmaz | Claude'un kuralı düz, izin listesine dayalı bir DSL'dir (katalog enum'larıyla tipli koşul varyantları). Go'da doğrulanır, ardından CRM tarafından parametreli SQL'e derlenir. Her zaman kanal izni filtresiyle VE'lenir. | `internal/segment`, `internal/crm/segmentsql` testleri |
| **A2** — kanal başına izin | Hedef kitle oluşturulurken filtrelenir **ve worker gönderim slotunu beklemeden önce yeniden denetlenir**; denetimler ≤100 ID veya 20 ms'lik mikro gruplar halinde yapılır. Denetim yapılamazsa mesaj gönderilmez. Böylece izin geri çekme en kötü durumda yaklaşık 1,5 sn içinde etkili olur (ölçülen: 9 tam boyutlu koşuda en fazla 0,53 sn, bir koşuda daha 0,91 sn); İYS 3 iş günü tanır. | `internal/campaign/sender` (izin gruplayıcı, worker testleri) |
| **C1** — SMS ≤160, konu ≤80, *kişiselleştirmeden sonra* | Onay, metni hedef kitledeki **en uzun gerçek ada** göre denetler. Her alıcının işlenmiş metni, kuyruk satırları oluşturulurken (materialise) ve göndermeden önce yeniden denetlenir. En kötü durum, GSM şablonunun UCS-2 olarak gitmesine yol açan **GSM-7 dışı harfler içeren adları** (ş, ğ, ı, İ) da hesaba katar. SMS parçaları bir telefonun faturaladığı şekilde sayılır. Go'nun yazdığı bir golden dosya tarayıcının sayacıyla da denetlenir; böylece ikisi her zaman uyuşur. | `internal/content`, `approval`, `sender` testleri |
| **C2** — değişkenler | Bir izin listesi (`{{first_name}}`, yedek değerli). Bilinmeyen değişkenler konumlarıyla birlikte reddedilir. | `internal/content` |
| **S1** — kanal başına ≤100 mesaj/sn | Kanal başına tek bir Postgres satırı üzerinde çalışan bir GCRA hız ayarlayıcı (pacer); bu sayede worker sayısı ne olursa olsun geçerlidir. 100/s üst sınır için 90/s hedefler. **Gönderim anı koruması** (D-022): HTTP çağrısından hemen önce gönderici, sorgu yapmadan kendi monoton saatiyle slotuna göre ne kadar geciktiğini denetler ve 30 ms'den eski bir slotu bırakır. Böylece yapı gereği, veritabanı ya da zamanlayıcı ne yaparsa yapsın, **herhangi bir kayan saniyede kanal başına en fazla 94 istek başlar**. **Kesinti devre kesicisi:** 300 ms içinde başarısız olan bir bağlantı kanalı duraklatır (1 sn'den başlayıp 10 sn'ye kadar ikiye katlanarak, ardından tek bir deneme isteği); böylece geri dönen bir sağlayıcı ani bir yükle karşılaşmaz ve yeniden denemeler deneme hakkı harcamaz. Bir 429 tüm kanalı `Retry-After` süresince duraklatır. | `internal/campaign/pacer` (sınır sabitlenmiş ve özellik tabanlı test edilmiş), `sender` (koruma ve devre kesici testleri), River üzerinden uçtan uca bir test. **Uçtan uca ölçüldü** ([Yük altında](#yük-altında)): 15 tam boyutlu koşuda sağlayıcıda 100'ü aşan kayan saniye sayısı 0; en yoğun 97. Son kodda göndericinin en yoğun saniyesi, 6 koşunun hepsinde 94 sınırına karşı 93 oldu. |
| **S2** — asla iki kez | **Mesaj ID'si** = uuid5(kampanya, müşteri, kanal); aynı zamanda `Idempotency-Key` olarak kullanılır. Sağlayıcı gönderimleri anahtara göre saklar ve tekrarlanan bir isteğe özgün yanıtla karşılık verir. **Yeniden denemeler:** jitter'lı geri çekilme (backoff). 4xx kesindir, 429 erteler, kaybolan bir onay (ack) güvenle yeniden oynatılır. **Geri çağrılar:** tam olarak bir kez uygulanır. **Her deneme kaydedilir** (D-020), mesajın durum değişikliğiyle aynı ifadede: sonucu, durumu, zamanlaması ve sağlayıcının onu yeniden oynatıp oynatmadığı. Bu kayıt, inceleyicideki makbuzları ve nedene göre yeniden denemeleri sağlar. | `sender` (kaybolan ack, çökme sonrası kurtarma testleri), `provider` (yeniden oynatmalar), `callbacks` (bir olayın 50 eşzamanlı kopyası, bir kez uygulanır). Mock, her *alıcının* gerçekte ne aldığını sayar. |
| **T1** — durum, metrikler, sağlık | Teslim geri çağrıları imzalıdır (HMAC) ve yalnızca ileri yönde uygulanır. Bir Postgres NOTIFY, kampanya başına 4/s'ye seyreltilmiş (debounce) bir SSE akışını besler. Yalnızca lider düğümde çalışan bir uzlaştırıcı, geri çağrısı hiç gelmeyen mesajları sağlayıcıya sorar; 24 saat sonra hâlâ durumu belirsiz olan bir mesaj `undelivered` / `status_unknown` olarak biter, böylece kampanyası tamamlanabilir. Her servis Prometheus metrikleri ve sağlık/hazırlık uç noktaları sunar. | `internal/campaign/callbacks`, `internal/campaign/live`, `internal/campaign/reconciler` |
| **RS3** — gerçekçi bir mock | Kendi hız sınırı (120/s), tohumlanmış gecikme, 5xx hataları, rastgele 429'lar, "kabul edildi ama ack kayboldu", sihirli alıcılar (`+90500…0000` reddedilir, `+90500…0001` teslim edilemez, `invalid@` / `bounce@`) ve alıcı başına teslim sayaçları (`GET /v1/stats`). | `internal/provider` |
| **AI1** — yapılandırılmış, doğrulanmış çıktı | Claude yalnızca katı (strict) bir `propose_campaign` aracıyla öneride bulunur. Go, girdiyi katı biçimde çözer ve kuralı kataloğa göre doğrular, ardından hedef kitleyi baştan yeniden sayar. Her kanalın metnini, işlendikten sonra, o kanalın en uzun gerçek adına göre denetler. Geçersiz öneriler tüm sorunlar listelenerek Claude'a geri gönderilir; en fazla 2 onarım yapılır, geçersiz JSON'un da kendi 1'lik bütçesi vardır. Her durma nedeni (`max_tokens`, `refusal`, …) ve her bütçe (tur, süre, token) koşuyu açık bir gerekçeyle sonlandırır. | `internal/composer/proposal`, `internal/composer` (motor testleri: onarım, reddetme, kesilmiş girdi, bütçeler) |
| **AI2** — anahtarsız testler | Döngü tek ve küçük bir `llm.LLM` arayüzüyle konuşur. Senaryolu bir mock hazır turları oynatır ve her isteği kaydeder; testler gerçek API'nin uyguladığı kuralları denetler: her araç çağrısı sırayla yanıtlanır, sistem istemi ve araçlar sabit kalır, geçmiş yalnızca sona eklenir ve bayt bayt aynı yeniden gönderilir, sistem mesajının konumu doğrudur. Durumsuz bir demo LLM, `docker compose up`'ın anahtar olmadan da metin oluşturmasını sağlar. | `internal/composer/llm` (`CheckInvariants`), `internal/composer/llm/demo` |
| **F2** — akan metin | Oluşturma uç noktası SSE'dir. Önerinin metin alanları, Claude araç girdisini yazarken artımlı bir JSON tarayıcıyla okunarak akar. Doğrulama, nihai ve tam girdi üzerinde çalışır. | `internal/composer/jsonscan` (fuzz testli), `internal/composer/runner`, `test/smoke` |
| **F1, F2, F3** — arayüzde hedef kitle, akan metin, önizleme ve onay | **Oluştur:** yönlendirme fişi (routing slip), herhangi bir metinden önce sayılan hedef kitle, yazılırken basılan metin ve doğrulanmış öneri. **İncele:** her sayaç sunucunun denetimidir (debounce'lu), düzenlemeler sürüme göre kaydedilir. **Onay:** onay, giriş yapmış kullanıcı adına kaydedilir. Ekrandaki her sayı sunucudan gelir; birkaç tahmin açıkça etiketlenmiştir. | `web/src/views/{Compose,Review,Approve}.vue` ve testleri (Vitest); her görevin raporunda gerçek yığından ekran görüntüleri |
| **F4, F5** — arayüzde kuyruk ve canlı durum | **Canlı gönderim:** kampanya başına bir SSE akışı; sunucunun bildirdiğinden fazla gönderim göstermeyen kanal başına konveyörler (her karede doğrulanır); üst sınıra karşı gönderim hızı; yalnızca gözlenen değişikliklerden oluşan bir olay günlüğü. **İnceleyici:** tek bir mesajın, aynı anahtarla, deneme deneme makbuzu. | `web/src/views/{Live,MessageInspector}.vue`, `web/src/motion/conveyor.ts` |
| **DL2** — tek komut | `docker compose up --build`: bir kez çalışan seed, sağlık denetimleri ve bağımlılık sırası, yayımlanan tek port olarak nginx. | `test/smoke` (brief → teslim, nginx üzerinden; `make smoke` ile çalışır) |
| **B1** (ek özellik) — zamanlanmış gönderim | Onay isteğe bağlı bir `send_at` alır (1 dakika ile 30 gün sonrası arası). Kampanya, o zamana kurulmuş River işleriyle ve henüz hiçbir şey oluşturulmadan `scheduled` olarak bekler. **Zamanı geldiğinde hedef kitle yeniden sayılır ve izin o anda değerlendirilir (A2)**, onay anında değil. Bir zamanlama başlayana kadar iptal edilebilir. Başlayamayan bir zamanlama (ulaşılabilir kimse yok ya da CRM tüm denemeler boyunca kapalı) gerekçesiyle birlikte taslağa döner, böylece emek kaybolmaz. İptal ve başlatma tek bir satır kilidi ve tek bir sürüm üzerinde yarışır; tam olarak biri kazanır (D-023). | `internal/campaign/approval/schedule_test.go` (çok sayfalı başlatma, zamanlama ile başlatma arasında değişen hedef kitle, tutulan kilit altında iptal ve başlatma, yeniden zamanlamadan sonra eski işler), `api/schedule_test.go`; arayüz `web/src/views/approve`, `campaigns`, `live` içinde |
| **B3** (ek özellik) — kullanıcının dilinde içerik | Seed'deki her müşterinin bir dili vardır (tr/en). Sayım aracı Claude'a hedef kitlenin dil dağılımını gösterir ve `propose_campaign` alternatif bir metin taşır (`alt_*`). **Metin dilleri hedef kitleyi izler:** Türkçe konuşanlara ulaşılıyorsa birincil metin Türkçedir, İngilizce alternatiftir. Hedef kitlenin konuştuğu bir dilin metni yoksa ya da birincil dil yanlışsa doğrulayıcı öneriyi Claude'a geri gönderir. Her mesaj alıcısının dilinde işlenir, yoksa birincil metne düşer; iki metin de kişiselleştirmeden sonra sınırlara göre denetlenir (D-024). | `internal/composer/proposal/alt_test.go`; gönderim yolunun `internal/campaign/sender` içindeki alıcı başına testi; canlı değerlendirme 5/5 (`docs/evals/2026-11-28-haiku-5-5-languages.txt`) |
| **B4** (ek özellik) — CI | `.github/workflows/ci.yml`: test Postgres'ine karşı Go lint ve testleri; web lint, tip denetimi, testler ve derleme; ve `make smoke` (tüm yığın `docker compose` ile derlenir, bir kampanya nginx üzerinden geçirilir). | iş akışının kendisi |

Kimlikleriyle birlikte tam liste `rules.md` §1'dedir. Kararlar ve gerekçeleri [`DECISIONS.md`](DECISIONS.md) dosyasındadır.

## Yük altında

[`docs/load-testing.md`](docs/load-testing.md) yük kanıtıdır. Test düzeneği `test/load`'dur (`make load-*`; `make test`'in parçası değildir). Gerçek `docker compose` yığınını nginx üzerinden, 100.000 müşterilik bir seed ile, üst sınırda kampanya başına yaklaşık 110.000 mesajla sürer. Her doğrulama sıfırdan farklı bir çıkış koduyla sonlanan koddur ve her dedektörün kasıtlı bir ihlalde, elle gönderilmiş bir mükerrer mesajda ve yanlış bir kampanya kimliğinde tetiklendiği gösterilmiştir.

- **İlk koşuların bulduğu:**
  - Kısa, tüm sistemi etkileyen duraklamalar, 3 temiz koşunun 2'sinde **tek bir saniyeye 101–102 gönderim** yığdı.
  - 10 sn'lik bir SMS servisi kesintisi, servis geri döndüğünde **tek saniyede 141** gönderim saldı.
- **Düzeltme (T18, D-022):** yukarıdaki gönderim anı koruması ve kesinti devre kesicisi.
- **Yeniden koşunun ardından bulunan:** koruma, gecikmeyi veritabanının *yanıt verdiği* andan ölçüyordu; bu yüzden CPU bulamayan bir worker yine de bir saniyede 98 istek başlatabiliyordu (F1). Artık *sorduğu* andan ölçüyor; böylece tahmin yalnızca geç tarafa yanılabilir.
- **Düzeltilmiş kodda:**
  - **Üst sınır:** hiçbir koşuda sağlayıcıda 100'ü aşan kayan saniye yok (en yoğun 97); göndericinin en yoğun saniyesi 94 sınırına karşı 93.
  - **Mükerrer ve başarısız mesajlar:** her koşuda 0 mükerrer ve 0 başarısız mesaj. Buna gönderim ortasında worker'ın, SMS servisinin ve api'nin SIGKILL ile öldürülmesi de dahildir. SMS kesintisinden sonra sağlayıcının en yoğun saniyesi 93'tü; e-posta bu sırada hızını korudu.
  - **İzin:** gönderim ortasında hedef kitlenin %1'i için geri çekildi ve 0 ihlalle uygulandı.
  - **Canlı izleyiciler:** 990 kişi tek bir kampanyayı izledi ve hepsi son durumu aldı (p95 85 ms).
- **Maliyetler:**
  - Koruma her koşuda birkaç yüz gecikmiş slotu bırakır; bu, gönderim hızının yaklaşık %2–3'üdür.
  - Deneme kaydı (D-020) mesaj başına yaklaşık 0,08 ms ekler.
- **Sınırlar:** her şey tek bir dizüstü bilgisayarın Docker VM'inde, 9–22 yük ortalamasında çalıştı ve temiz koşu sayısı 5'tir; yani sonuç "asla" değil, "N pencerenin 0'ı"dır.

**Üst sınırın ötesi** (aynı belgenin C bölümü; yalnızca fikir vermek içindir, paylaşılan 4 vCPU üzerinde). Üst sınır yapılandırılabilir olduğundan, tasarımın nerede ölçeklenmeyi bıraktığını da ölçtük:
- **SMS servisi tek başına** p99 84 ms ile saniyede 2.000 isteği kaldırır; bu, üst sınırın 20 katıdır. k6 ile açık döngü (open-loop) olarak, yeniden oynatılan anahtarlar da karıştırılarak ölçüldü.
- **Gönderim yolunun ilk sınırı, kanal başına tek satırlık hız ayarlayıcıdır;** kanal başına yaklaşık **135 mesaj/sn** civarında. Bunun üzerinde gönderim hızı düzleşmek yerine çöker: reddedilen ve gecikmiş slotlar aynı satır kilidinde sıraya girer.
- **S1 ve S2 her adımda korundu,** çöken adımlar da dahil.
- **Düzeltecek olan:** grup halinde slot ayırmanın atılabilir bir prototipi, 300/s'lik bir üst sınırı hedefin %8'inden %89'una çıkardı. Bunun arkasında olay başına NOTIFY ve Postgres'in commit yolu bekliyor: bugün mesaj başına yaklaşık 18 commit var ve bunların yaklaşık 7'si WAL'ı diske yazar.
- **10 ve 50 katında:** sonraki adımların ne olacağı belgededir. 50 kat, gönderim yolunun bölümlenmesini ve bir iş aracısını (job broker) gerektirir; daha fazla worker kopyası işe yaramadı.

## Yapay zekâ nasıl kullanıldı ve çıktısı nasıl doğrulandı

- **Roller:**
  - Bir planlama modeli her spesifikasyonu yazdı ve her diff'i inceledi.
  - Uygulayıcı modeller her biri tek bir görevi test-önce (test-first) yöntemiyle geliştirdi. Kod yazmadan önce başarısız olan bir testi göstermeleri gerekiyordu ve riskli davranışları mutasyon testiyle denetlediler.
  - Bir danışman model planları, riskli tasarımları ve API kullanımını belgelere göre gözden geçirdi.
- **İncelemeler.** İnceleyen model her görevde, birleştirilmiş kod ağacında tüm test takımını yeniden çalıştırdı. Raporlar kanıt değil, iddia olarak ele alındı.
- **Bu yolla bulunan hatalar:**
  - hız ayarlayıcının SQL'inde eski bir anlık görüntüyü (snapshot) okuyan bir hata
  - bir mesajı ortada bırakabilecek bir River kapanma durumu
  - seed ile sihirli numaralar arasında bir çakışma
  - göndermeye devam eden başarısız bir kampanya
  - River'ın bir ertelemede (snooze) deneme numarasını geri alması; bu, deneme satırlarının düşmesine yol açacaktı
  - Go ile tarayıcı arasında farklı çıkan SMS parça sayıları
  - sayı olarak gösterilen ama aslında bir alt sınır olan hedef kitle kesişimi
  - Docker derlemesinde belleği tüketen bir derleme
  - yük altında 100/s üst sınırının iki kez aşılması ve ardından yalnızca worker CPU'suz kalmadığında geçerli olan bir sınır (yük kanıtı)
- **Danışmanın incelemeleri, daha hiç kod yazılmadan tasarımları değiştirdi:**
  - **Korunan düşünme (preserved thinking):** düşünme imzaları istemi bağladığında bir iyileştirme (refine) isteği 400 dönecekti.
  - **SDK davranışı:** SDK JSON'u yeniden kaçışlıyor (escape) ve biriktiricisi (accumulator) kesilmiş araç girdisini sessizce yeniden yazıyordu; ikisi de bayt bayt aynı yeniden gönderimi bozacaktı.
  - **Yük testi doğrulamaları:** birkaçı, sınadıkları özellik ihlal edilirken bile geçebilirdi. Artık negatif kontrolleri var.
- **İlk canlı koşu, çevrimdışı testlerin bulamayacağını buldu.** Beş aracın hepsi katı (strict) iken API, her modelde her isteği reddetti ("the compiled grammar is too large"). Canlı denemeler hangi araçların sığdığını gösterdi. Yalnızca öneri aracı (ve iki küçük araç) katı kaldı; her kural yine Go'da doğrulanıyor. Ardından değerlendirme 5'te 5 geçti; saklanan geçmiş bayt bayt aynıydı ve sonraki her turda önbellekten okuma yapıldı. Gerçek bir 3 turluk akış, çözücünün üzerinde test edildiği bir kaset olarak kaydedildi (`make record-cassette`).
- **Kapılar (gate) çıkış koduna göre değerlendirilir.** Bir kez tarayıcı testleri geçti ama test çalıştırıcı sıfırdan farklı bir kodla çıktı. Bu yakalandı ve düzeltildi; kural artık yürürlükte.

## Yapay zekâ oturumları

`ai-sessions/` klasörü, projeyi geliştirmek için kullanılan Claude Code oturumlarının dışa aktarımlarını içerir (DL6). API anahtarları ve kişisel veriler bu dışa aktarımlardan çıkarılmıştır.

## Henüz yapılmayanlar

- **A/B varyantları (ek özellik B2), bilinçli olarak yapılmadı (D-025).** Mock sağlayıcıda açılma ve tıklama yoktur; bu yüzden bir varyant bölmesi yalnızca teslimi karşılaştırabilirdi, bu da hangi metnin daha iyi çalıştığı hakkında hiçbir şey söylemez.
- **Kanal başına ~135 mesaj/sn'nin ötesine ölçeklemek,** hız ayarlayıcıda grup halinde slot ayırmayı (prototiplendi ve ölçüldü, birleştirilmedi) ve mesaj başına daha az commit'i gerektirir. Bkz. [Yük altında](#yük-altında).
- **Canlı değerlendirme yalnızca Haiku 5.5 üzerinde koşuldu**, test harcamasını düşük tutmak için (`docs/evals/2026-11-28-haiku-5-5.txt`: 5 brief'in 5'i, $0.007; dil özelliğinden sonra `docs/evals/2026-11-28-haiku-5-5-languages.txt`: 5'te 5). Ürünün varsayılanı `claude-opus-5-5`'tir (`LLM_MODEL`) ve kapsamlı biçimde değerlendirilmedi.
- **UAT modu, bilinçli olarak ertelendi (D-021):** izin listesindeki bir gelen kutusuna Resend üzerinden gerçek e-posta, SMS ise yine mock. Plan:
  - aynı mesajlaşma sözleşmesi arkasında bir Resend sürücüsü (her serviste bir `prod` modu yeri zaten var)
  - yalnızca `email-service`'e dışarıya bir yol açan bir `compose.uat.yml` katmanı
  - izin listesinin servisin içinde uygulanması
  - Resend'in imzalı webhook'larının bizim teslim geri çağrılarımıza eşlenmesi
- **Tek tıkla abonelikten çıkma** (RFC 8058 `List-Unsubscribe` başlıkları ve bir izin geri çekme yolu): Gmail'in ve Outlook'un toplu gönderici kuralları bunu ister, İYS de aynı kanalda izin geri çekme imkânı şart koşar. Henüz yapılmadı.
- **Sunucunun yazdığı birkaç cümle Türkçe arayüzde İngilizce kalır.** Arayüz, sunucunun mesajlarını değişmeyen kodlarına göre çevirir (problem kodları, öneri sorunları ve uyarıları, teslim hatası nedenleri). Türkçesi olmayan cümleler sunucunun yazdığı gibi gösterilir: segment kuralı doğrulama hataları, başarısız bir kampanyanın `failure_reason` alanı ve her yeni kod. Go API'sinin kendisi yalnızca İngilizcedir. Yalnızca geliştirmede kullanılan bileşen galerisi İngilizcedir.
- **Bir oluşturma koşusunu durdurmak** yalnızca onu çalıştıran api sürecinde işe yarar. Compose'daki tek api süreci için bu geçerlidir, ancak çok süreçli bir dağıtımda iptal isteğinin kilidi (lease) tutan sürece yönlendirilmesi gerekir.
- **Bilinen sınırlar (ölçüldükçe belgelenecek):**
  - **Nadir durum uyuşmazlığı.** Kaybolan bir ack'in ardından, yeniden denemeden önce izin geri çekilirse mesaj atlandı (skipped) olarak kaydedilir; oysa sağlayıcı onu çoktan teslim etmiş olabilir. Kimse iki kez mesaj almaz.
  - **Worker'ın sert bir çöküşünden** sonra gönderim hızı, öldürülmesinden yaklaşık 13 sn sonra geri gelir. Öldüğü anda çalışan birkaç iş (tam boyutta 10) bir kurtarma penceresi (`RESCUE_STUCK_AFTER`, 60 sn) bekler, sonra mükerrer olmadan tamamlanır. Düzgün bir yeniden başlatmanın maliyeti yoktur.
  - **Bir sağlayıcı kesintisinden etkilenen mesaj, birikmiş işlerin arkasında yeniden denenir:** ertelenen bir iş, zaten bekleyen her şeyin arkasına sıralanır (tam boyutta yaklaşık 400 sn). Bir kampanya için sorun değildir, ama gecikmeye duyarlı trafik için olurdu.
  - **Süregelen veritabanı aşırı yükü yeniden deneme haklarını tüketir.** Postgres doygun kalırsa hız ayarlayıcının durum okuması zaman aşımına uğrar ve mesaj bir deneme hakkı harcanarak yeniden denenir. 6 denemeden sonra beklemek yerine `failed` (`pacer_unavailable`) olarak biter. Bu yalnızca üst sınır 100/s'nin çok üzerine çıkarıldığında görüldü; 100/s'lik üst sınırda veritabanı doygunluktan çok uzaktır.
  - **Mock'un kendi hız sınırlayıcısı,** saatin 100 ms veya daha fazla geri atlamasından sonra bir isteği reddeder. Bir yük koşusunda bir kez, kanal başına bir 429 olarak görüldü; ürün bunu normal bir 429 gibi ele aldı.
  - **`delivery_events` için bir saklama süresi (retention) işi yoktur.**
