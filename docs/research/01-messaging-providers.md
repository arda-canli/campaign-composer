# 01 — SMS & email providers: demo, UAT and scale

*Date: 2026-11-22.*

**Status:** decided on 2026-11-22. See `DECISIONS.md` D-002…D-004. Where the decisions differ from this document, the decisions win:
- **No separate fake-provider server.** The SMS and email services are our own, and each runs in mock or prod mode. Mock mode imitates Twilio and Resend.
- **UAT SMS stays mock.**
- **UAT email uses Resend without a domain.**

The rest of this document is the research as it was written.

**Method:** three Sonnet research agents (email providers, SMS providers, mock/dev tooling) worked from vendor pages fetched on 2026-11-22. Every numeric claim had to cite a source. The orchestrator re-checked the claims the recommendation depends on (§8).

---

## 1. Recommendation

| | **Demo & tests**<br>(`docker compose up`, `make test`) | **UAT**<br>(real sending, free, opt-in, allowlisted recipients only) | **Scale backup** |
|---|---|---|---|
| **SMS** | Our own `mock-provider` with a **Twilio-compatible** API | **SMS Gateway for Android**: your phone and SIM. Backup: **iletiMerkezi** | **Turkey:** two local licensed aggregators (Netgsm + iletiMerkezi or Verimor). **Elsewhere:** Infobip or Twilio |
| **Email** | Our own `mock-provider` with a **Resend-compatible** API, plus **Mailpit** to view the rendered emails | **Resend** free tier. Backup: **Gmail SMTP** | **Amazon SES**, plus a second email provider for failover |

Why:
1. **The case needs a custom mock.** It requires a mock we write ourselves that "sometimes returns errors, latency and 429". No existing tool combines 429 + `Retry-After`, random faults and stateful delivery callbacks (§3).
2. **Copy real APIs.** Making the mock copy Twilio's and Resend's APIs gives it real, documented behaviour: 429 handling and signed delivery webhooks. The adapters we write for the demo are then real adapters. For email, the same adapter reaches real Resend in UAT by changing the base URL and key.
3. **Turkey closes the cheap global SMS route.** International routes to +90 need an alphanumeric sender ID pre-registered with company documents. Twilio's Turkey guideline blocks unregistered sender IDs from **2026-11-18**. For an individual, the only free way to get *our own text* onto a +90 phone is your own SIM.
4. **Resend fits UAT email best.** It has the best free tier for UAT and is the only free provider with a proper `Idempotency-Key`. It also works without a domain, though only to your own inbox.

---

## 2. Constraints that drive the choice

- **Case:**
  - Nothing real is sent in demo or test, and the mock provider is ours.
  - At most 100 messages/second per channel.
  - No duplicate sends.
  - Live status, which means delivery results must come back to us asynchronously (webhooks or polling).
- **User:**
  - The SMS and email engines are separate services with pluggable provider adapters.
  - UAT sends for real; demo never does.
  - Free first, with a path to scale.
- **Turkey (UAT recipients are likely +90 numbers):**
  - Sender-ID registration is mandatory: 3–11 characters, not digits-only since 2026-04-01.
  - Since 2026-04-01, BTK rules stop foreign-origin bulk (A2P) SMS that contains URLs.
  - Commercial messages need İYS consent (§6.2).
- **Email deliverability:** Gmail, Yahoo and Outlook.com enforce SPF/DKIM/DMARC and one-click unsubscribe for bulk senders (§6.3).

---

## 3. Demo & tests: our own `mock-provider`

### 3.1 Why we build it

| Tool | 429 + Retry-After | Random faults / latency | Async delivery callbacks | Verdict |
|---|---|---|---|---|
| Prism + Twilio OpenAPI spec | ✗ (spec declares only 201) | ✗ | ✗ (stateless) | ✗ |
| WireMock 3.13 (Java, ~90–127 MB image) | static stub; random only via scripted Scenarios | delays (incl. lognormal), connection faults | ✓ webhooks | partial |
| Mockoon | random responses per route | random latency | ✓ callbacks | partial |
| Toxiproxy | ✗ (TCP-level) | latency, timeouts, resets | ✗ | complement only |
| MessagePit / vercel-labs `emulate` | ✗ | partial | ✓ (Twilio, Resend shapes) | tiny or experimental |
| LocalStack (SES/SNS) | ✗ | ✗ | ✗ | ✗ needs an account auth token since release 2026.03.0 |
| Mailpit 1.34 (Go, MIT, ~15 MB) | ✗ (SMTP error codes only) | ✗ | webhook on receipt (1/s by default) | inbox UI only |

### 3.2 What it looks like

One small Go service with two API surfaces, each copying the best-known API in its channel.

**SMS: Twilio subset**
- **Send:** `POST /2010-04-01/Accounts/{sid}/Messages.json`. The body is form-encoded (`To`, `From`, `Body`, `StatusCallback`). It returns `201 {sid, status:"queued", …}`.
- **Errors:** `{code, message, more_info, status}`. A 429 carries code `20429`.
- **Status callbacks:** form POSTs moving `queued → sent → delivered | undelivered | failed`, signed with `X-Twilio-Signature` (HMAC-SHA1).

**Email: Resend subset**
- **Send:** `POST /emails` and `POST /emails/batch` (≤ 100 per call). Both take `Idempotency-Key`.
- **Throttling:** 429 with `retry-after` and `ratelimit-*` headers.
- **Webhooks:** `email.sent`, `email.delivered`, `email.delivery_delayed`, `email.bounced`, `email.complained`, `email.opened`, `email.clicked`, signed the way Svix signs them (`svix-id` / `svix-timestamp` / `svix-signature`).

**Fault injection**
- Configured by environment variables and changeable at runtime through an API.
- Latency distribution.
- Errors: 500/503, timeouts, connection resets.
- Random 429 bursts *and* a real token-bucket limit.
- The mix of delivery outcomes.
- Delayed, duplicated and out-of-order callbacks. Real providers do this: iletiMerkezi and Netgsm webhooks can repeat.
- Seeded randomness so test runs are reproducible.

**Deterministic "magic" recipients for tests**, e.g. a number that always fails as invalid, or `bounced@…`. This follows Twilio's test numbers and Resend's `delivered@` / `bounced@resend.dev` test inboxes.

**Inspection:** list and reset the messages it accepted, through an API (for test assertions) and a tiny UI (for the demo).

**Optional Mailpit:** the mock forwards accepted emails to Mailpit, so reviewers can open the real rendered, personalized emails at `localhost:8025`.
- Raise `MP_MAX_MESSAGES` (default 500).
- Set `MP_WEBHOOK_LIMIT=0` if we use its webhook.
- **Never** configure its SMTP relay.

**References worth copying from:**
- GoAlert `devtools/mocktwilio` (Go): in-memory state and signed callbacks.
- Netgsm's official MIT `sms-mock`: injects 429/500/503/504.
- vercel-labs/emulate: emulates exactly Twilio and Resend, which suggests these two are the APIs worth copying.

**Alternative for the SMS surface:** a **Netgsm REST v3** copy.
- It's Turkey's largest licensed aggregator, it returns 429 + `Retry-After` natively, and a vendor mock exists.
- It's the closest match to a Turkish production path, but it's far less known outside Turkey than Twilio.

---

## 4. UAT: real sending for free

### 4.1 SMS

| Option | Cost | Reaches +90 | Our own text? | Delivery status | Verdict |
|---|---|---|---|---|---|
| **SMS Gateway for Android** (capcom6, Apache-2.0, v1.79.0 from 2026-11-17, Go client `android-sms-gateway/client-go`) | free; uses your SIM plan | ✓ | ✓ | webhooks `sms:sent/delivered/failed` (HMAC-signed; HTTPS required except to 127.0.0.1), or poll message state | **recommended** |
| **iletiMerkezi** | 100 free SMS | ✓ | ✗ with the free `APITEST` sender: a *fixed test text*, only to the account's registered phone. Our text needs an approved sender: individuals get a name-surname sender for personal content only, after KYC (ID photo, e-Devlet residence document, own KEP address) in 1–2 business days | DLR webhook (unsigned, may repeat) | **backup**: proves a real Turkish provider integration end to end |
| httpSMS | 200/month hosted free | ✓ | ✓ | webhooks | works, but AGPL and fewer options than #1 |
| Twilio / Vonage / Plivo / Sinch / Telnyx / AWS trials | credits | ✗ needs a company-registered sender; Twilio blocks unregistered senders to Turkey since 2026-11-18 | trial template text only | ✓ | ✗ |
| Textbelt | 1 free/day | unverified | ✓ | polling | ✗ |

Notes on the Android gateway:
- **Modes:**
  - *Local*: the phone serves a REST API on the LAN at `:8080` with Basic auth, and no third party is involved.
  - *Cloud*: uses the `api.sms-gate.app` relay.
  - *Private*: you host the server yourself, but push notifications still go through `api.sms-gate.app`.
- **Status on a laptop setup:** polling avoids needing HTTPS or a tunnel for the webhooks.
- **Limits:**
  - Android's built-in SMS rate check allows about 30 SMS a minute.
  - The README discourages bulk sending.
  - Turkish SIM packages are for personal use ("Paketlerdeki SMS'ler sadece kişisel kullanım içindir"), so a few messages to our own phones only.
  - The engine's rate limit must therefore be configurable per provider: 100/s is the spec's ceiling, not a provider's.
- **Needs:** a spare Android phone with a SIM.

### 4.2 Email

| Option | Free tier | No domain? | Webhooks | Idempotency | Verdict |
|---|---|---|---|---|---|
| **Resend** | 100/day, 3,000/month | sends from `onboarding@resend.dev` **only to your own account address** (and Resend's test inboxes); a domain with SPF/DKIM unlocks any recipient | ✓ (1 endpoint) | `Idempotency-Key`, 24 h, single + batch | **recommended**: same adapter as the mock |
| **Gmail SMTP** (app password) | 500/day | ✓ any recipient | ✗ (status stops at "accepted") | n/a | **backup**: the SMTP adapter also drives Mailpit |
| Brevo | 300/day, forever | needs a validated sender; a free-mail From is rewritten; Brevo logo in mails | ✓ | body-level key, short TTL | viable alternative |
| Mailjet | 200/day, 6,000/month | per-address sender activation works | ✓ (unsigned) | ✗ | viable alternative |
| Mailtrap Sending | 150/day, 4,000/month | demo domain sends only to your own address | ✓ | ✗ | ok |
| SES | no free tier; sandbox: verified recipients, 200/day, 1/s | verified identities only | via SNS/EventBridge | ✗ | better as the scale option |
| SendGrid | free plan **retired May 2025**; 60-day trial | single sender | trial only | ✗ | ✗ |
| Postmark (100/mo), MailerSend (500/mo, card), Mailgun (sandbox ≤ 5 recipients), SMTP2GO (refuses Gmail sign-ups), ZeptoMail (no promotional mail) | | | | | ✗ for us |

**Domain:** any cheap domain where we can add DNS records turns Resend from "my inbox only" into "any allowlisted inbox". The adapter code is identical either way.

---

## 5. Scale backup

### 5.1 Email
- **Primary: Amazon SES.** About **$100–160 per 1M** emails ($0.10/1k pay-as-you-go, or $0.16/1k on the Essentials plan, which is the default for new accounts since 2026-07-21). Other providers charge $520–999 per 1M.
  - Production access needs a review that takes up to 96 h.
  - Delivery events come through SNS or EventBridge.
- **Secondary for failover:** Resend, Mailgun, SendGrid or Postmark, chosen on price and features at the time.
- **Required with any provider:**
  - Our own domain with SPF, DKIM and aligned DMARC.
  - RFC 8058 one-click unsubscribe on marketing mail.
  - A Gmail spam-complaint rate under 0.10%, never 0.30% or higher.
  - Suppression lists, plus processing of bounces and complaints.
  - Dedicated IPs with warm-up at high volume.
- **Not researched here:** running our own sending infrastructure (MTAs) at large-platform volume.

### 5.2 SMS
- **Turkey:** two BTK-licensed local aggregators, for failover.
  - **The options:**
    - **Netgsm:** REST v3, 429 + `Retry-After`, an `iysFilter` option.
    - **iletiMerkezi:** 100 SMS/s per account, an `iys` flag, an official Go client.
    - **Verimor.**
  - **Cost:** packs of 1M SMS cost 55k–81k TL (taxes included). International list prices are about $27k–32k per 1M (e.g. Twilio $0.0305/segment), an order of magnitude more at recent exchange rates (rate not fetched).
  - **Requirements:** a company, a registered sender ID, İYS brand registration, and a consent check before every commercial send.
- **Elsewhere:**
  - **Infobip:** the only global provider with Turkish character-set and İYS fields in its API.
  - **Twilio, Sinch, Vonage.**
  - **Telnyx:** published volume tiers and an `Idempotency-Key`.
  - **AWS End User Messaging.**
- **Very high volume:** SMPP connections to aggregators or operators. Not researched in depth.
- **What this means for the engines:**
  - **Routing:** route per country, with primary/secondary failover behind circuit breakers.
  - **Throttling** is signalled differently by each provider, and the adapters must handle each one:

    | Provider | Throttling signal |
    |---|---|
    | Resend, Netgsm, Bird | 429 + `Retry-After` |
    | Twilio | 429 with error `20429`; `Retry-After` is documented as "if present" |
    | Vonage SMS API | in-body status `"1"` |
    | AWS | HTTP **400** `ThrottlingException` |
  - **Deduplication is ours to do.** Most providers have no idempotency key. Store each provider's message ID at send time so incoming delivery reports can be matched to the right message.
  - **Webhooks:** verify their signatures, and tolerate duplicate or out-of-order delivery reports.

---

## 6. Domain notes that affect the design

### 6.1 SMS length and encoding
- **Segment sizes:**
  - GSM-7 (the standard SMS character set): 160 characters for one SMS, 153 per part when split.
  - UCS-2 (Unicode): 70 for one SMS, 67 per part.
  - `^ { } \ [ ~ ] | €` each cost two GSM-7 characters.
- **Turkish letters:** **ç, ğ, Ğ, ı, İ, ş, Ş are not in GSM-7** (Ç, Ö, Ü, ö, ü are).
  - One of them switches the whole message to UCS-2, cutting a single SMS from 160 to 70 characters.
  - Turkish providers avoid that by transliterating or by using the Turkish "single shift" table, which allows about 155 characters.
  - Turkish operators also reserve 5 characters, so the effective single-SMS limit is **155 in GSM-7 and 65 in UCS-2** (Twilio's Turkey guideline).
- **Consequences:**
  - The example rule is "≤ 160 characters". We enforce it *after* personalization.
  - As a extra, the UI can show the encoding and segment count; a 160-character Turkish SMS is 3 UCS-2 segments.
  - There's no maintained Go library for this (`warthog618/sms` is archived), so we'd write a small counter with table tests.

### 6.2 İYS: commercial messages in Turkey

Summary of the law (Law 6563) and its regulation, not legal advice.
- **Consent:**
  - Commercial SMS, calls and email need prior consent recorded in **İYS**.
  - Senders must check İYS before sending.
  - A platform that sends on a brand's behalf must check consent before starting the send.
- **Exempt:** purely transactional notices with no promotion, such as order, delivery or debt reminders.
- **Opt-out:** every commercial message needs a free opt-out on the same channel, honoured within 3 business days.
- **Fines:** per violation in 2026, 2,859–14,309 TL for a message sent without consent, up to 10× for bulk sends.
- **Design consequences:**
  - The CRM's per-channel consent flags stand in for İYS.
  - The engines re-check consent right before sending, because it can change between approval and send.
  - Leave room in the SMS text for an opt-out line.

### 6.3 Email bulk-sender rules
- **Gmail** (≈5,000+ messages a day):
  - SPF, DKIM and DMARC (`p=none` is enough), with the From domain aligned.
  - Spam-complaint rate under 0.10%.
  - RFC 8058 one-click unsubscribe (`List-Unsubscribe-Post: List-Unsubscribe=One-Click` plus an HTTPS `List-Unsubscribe`) on marketing mail.
  - Enforcement tightened from November 2025.
- **Yahoo:** similar rules, no published volume threshold.
- **Outlook.com** (> 5,000/day): SPF, DKIM and DMARC must pass, enforced since 2025-05-05. Failures go to Junk first, then are rejected with `550 5.7.515`.
- **For our templates:** add the unsubscribe headers and a visible unsubscribe link from day one. It costs nothing and shows awareness.

---

## 7. Rejected or parked

- **LocalStack:** needs an account auth token since 2026.03.0, which breaks an offline `docker compose up`.
- **Twilio Dev Phone:** needs a paid account and number, and has no offline mode.
- **Prism with Twilio's OpenAPI spec:** stateless, can't return 429, no callbacks.
- **MailHog:** unmaintained (last release 2020). Mailpit replaces it.
- **Global SMS trials for +90 numbers:** sender registration needs company documents.
- **SendGrid free:** retired.

---

## 8. Verification log

These are the claims the recommendation rests on, re-checked by the orchestrator.

| Claim | Checked against | Result |
|---|---|---|
| Twilio blocks unregistered sender IDs to Turkey from 2026-11-18 | twilio.com/en-us/guidelines/tr/sms | ✓ on the en-US page. Other copies say "best effort", and actual enforcement isn't independently confirmed |
| iletiMerkezi's free `APITEST` sender | iletimerkezi.com/en/docs/api/test-mode | ✓, with a correction: it delivers a **fixed test text**, not ours, and only to the account's registered phone. The research agent missed this |
| SMS Gateway for Android modes and webhooks | docs.sms-gate.app/features/webhooks | ✓. Webhooks need HTTPS except to 127.0.0.1 |
| LocalStack needs an auth token | blog.localstack.cloud (release 2026.03.0) | ✓ |
| Resend free 100/day and 3,000/month; no domain means own inbox only | resend.com/docs/knowledge-base/account-quotas-and-limits, resend.com/pricing | ✓. A third-party page says 2,000/month; Resend's own docs say 3,000 |
| SendGrid free plan retired, replaced by a 60-day trial | twilio.com/en-us/changelog/sendgrid-free-plan, support.sendgrid.com/hc/en-us/articles/35270136965403 | ✓ |

**Not independently re-checked:** prices other than those above, the İYS fine amounts, and the effective segment lengths. They come from the agents' cited primary sources and don't change the recommendation.

---

## 9. Key sources

- **Turkey SMS:**
  - https://www.twilio.com/en-us/guidelines/tr/sms
  - https://www.iletimerkezi.com/en/docs/api/test-mode
  - https://www.iletimerkezi.com/en/docs/guides/sms-basligi-nasil-alinir
  - https://api-docs.netgsm.com.tr/sms/sending/send-sms.md
  - https://github.com/netgsm/skills
- **Android gateway:**
  - https://github.com/capcom6/android-sms-gateway
  - https://docs.sms-gate.app/features/webhooks/
  - https://github.com/android-sms-gateway/client-go
- **Twilio API:**
  - https://www.twilio.com/docs/messaging/api/message-resource
  - https://www.twilio.com/docs/api/errors/20429
  - https://www.twilio.com/docs/iam/test-credentials
  - https://www.twilio.com/docs/usage/webhooks/webhooks-security
- **Resend:**
  - https://resend.com/docs/api-reference/emails/send-email
  - https://resend.com/docs/api-reference/rate-limit
  - https://resend.com/docs/webhooks/event-types
  - https://resend.com/docs/knowledge-base/account-quotas-and-limits
  - https://pkg.go.dev/github.com/resend/resend-go/v4
- **Other email providers:**
  - https://www.twilio.com/en-us/changelog/sendgrid-free-plan
  - https://aws.amazon.com/ses/pricing/
  - https://docs.aws.amazon.com/ses/latest/dg/request-production-access.html
  - https://www.brevo.com/pricing/
  - https://www.mailjet.com/pricing/
  - https://support.google.com/accounts/answer/185833
- **Bulk-sender rules:**
  - https://support.google.com/mail/answer/81126
  - https://senders.yahooinc.com/best-practices/
  - https://techcommunity.microsoft.com/blog/outlook/strengthening-email-ecosystem-outlook%E2%80%99s-new-requirements-for-high%E2%80%90volume-senders/4399730
  - https://www.rfc-editor.org/rfc/rfc8058.html
- **Mocks and tooling:**
  - https://mailpit.axllent.org/docs/configuration/runtime-options/
  - https://mailpit.axllent.org/docs/integration/chaos/
  - https://github.com/target/goalert/tree/master/devtools/mocktwilio
  - https://github.com/vercel-labs/emulate
  - https://wiremock.org/docs/simulating-faults/
  - https://github.com/Shopify/toxiproxy
  - https://blog.localstack.cloud/localstack-for-aws-release-2026-03-0/
  - https://github.com/wneessen/go-mail
- **Encoding:** https://www.etsi.org/deliver/etsi_ts/123000_123099/123038/19.00.00_60/ts_123038v190000p.pdf
- **İYS:**
  - https://www.mevzuat.gov.tr/MevzuatMetin/1.5.6563.pdf
  - https://www.mevzuat.gov.tr/MevzuatMetin/yonetmelik/7.5.20914.doc
