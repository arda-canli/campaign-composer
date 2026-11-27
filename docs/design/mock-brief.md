# Design-language mocks: shared brief

Gate A (rules §3). We build three static mocks so the user can pick a design language before any Vue code exists. Each mock is one self-contained HTML file. All three show **the same content** in a different design language, so the comparison is fair.

Each mock has two parts:
1. **A landing page driven by scroll** (the user's reference: digitalpanda.com, where the page changes as you scroll). A pinned stage plays the product story in scenes as the reader scrolls.
2. **"Inside the app"**: static previews of the two main app screens plus a small token sheet, in the same design language.

## The product

**Composer** (the spec calls it "Composer"). Marketers at a large e-commerce brand send millions of SMS and emails a day. In Composer:
1. The marketer writes one sentence describing what they want.
2. Claude proposes the audience, the SMS and the email.
3. The marketer reviews, edits and approves.
4. Messages go out through a paced, reliable queue, and the marketer watches delivery live.

Don't use the Composer name, logo or branding anywhere. The product is just "Composer".

## Real content (use these exact strings)

**Brief:** "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
- English gloss (smaller, secondary): "Remind İstanbul shoppers who added to cart in the last 30 days but didn't buy: 30% off. Friendly but short."

**Claude's steps** (tool calls, in order):
1. Read the audience schema
2. Count audience: 1,284
3. Sample 5 customers
4. Propose campaign

**Segment rule** (chips): `city = İstanbul` · `cart_add in last 30 days` · `no purchase in last 30 days` · `consent: SMS / email`

**Audience:**
- 1,284 people match, out of 5,000 customers.
- 1,102 consented to SMS.
- 968 consented to email.

**SMS:** "Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor."
- Counter, rendered for "Elif": **116 / 160**.
- Encoding note: "UCS-2 (contains ı) · 2 SMS parts". This is a real detail: Turkish ı, ş and ğ aren't in the GSM-7 alphabet.
- Highlight `{{first_name}}` as a variable token.

**Email:**
- Subject: "{{first_name}}, sepetin seni bekliyor: %30 indirim içeride". Counter: **48 / 80** (rendered for "Elif").
- Body: "Merhaba {{first_name}}, sepetine eklediğin ürünleri unutmadık. Bugün gece yarısına kadar SEPET30 koduyla %30 indirimli tamamlayabilirsin. Keyifli alışverişler!"

**Sending** (live dashboard numbers):
- SMS: 1,102 messages, paced at 100 messages/s, about 11 s.
- Email: 968 messages.
- Final SMS states: delivered 1,079 · undelivered 14 · failed 9 (invalid number) · retried 37 (429 / 5xx) · duplicates **0**.
- Event log lines, newest first:
  - `14:02:11 sms · 429 Too Many Requests · channel paused 1 s`
  - `14:02:12 sms · resumed`
  - `14:02:09 email · 503 · retry 2/5 in 0.8 s`
  - `14:02:05 campaign approved by Elif K. · 2,070 messages queued`
- Service health pills: `crm ● up` · `sms-service ● mock` · `email-service ● mock` · `queue ● 0 lag`

**Proof points** for the landing page (reliability is what the reviewers care about):
- At most 100 messages a second per channel.
- One message per person per channel, even across retries (idempotency key).
- A 429 pauses the whole channel until Retry-After.
- Consent is re-checked right before each send.
- Claude's audience rule is validated; it never runs as SQL.

## Landing scroll story

A pinned stage, about 5 scenes, driven by scroll progress:
1. **Brief.** Hero headline plus the brief being typed. Suggested headline: "Write what you want. Composer drafts the rest." You may write a better one in the language's voice.
2. **Audience.** Phrases in the brief light up and turn into rule chips; the audience count climbs to 1,284.
3. **Copy.** The SMS and email stream in. Counters tick, and the `{{first_name}}` token is highlighted.
4. **Approve.** A human approves. Make it a clear human moment.
5. **Send.** Messages leave in an even, paced stream. The 429 moment happens: the SMS stream pauses about 1 s, then resumes. Counters reach their final numbers with duplicates 0.

After the stage: the proof points, then "Inside the app", then a small footer.

## "Inside the app" (static, no scroll animation needed)

1. **Composer screen:**
   - The conversation with Claude: the brief, then the tool steps as compact rows.
   - An audience card: rule chips, count, channel split.
   - An SMS editor with counter and encoding note.
   - An email subject and body with a counter.
   - A primary "Approve and send" button.
   - Optionally one inline validation example, e.g. `{{last_name}}` flagged as an unknown variable.
2. **Live send dashboard:**
   - Per-channel progress (queued → sending → accepted → delivered / undelivered / failed).
   - A throughput line flat at 100/s with a dip at the 429 pause.
   - The event log.
   - The health pills.
3. **Token sheet:** palette swatches with names, a type specimen, buttons (primary, secondary, destructive), a text input, chips, and status pills.

## Technical rules for every mock file

- **Light only (U10, user rule since 2026-11-25).** No dark theme, no theme toggle, no dark design direction. Each mock is a deliberate single light look: `color-scheme: light` on `:root`, every color set explicitly, and an explicit `body` background.

- **A complete HTML document:**
  - `<!doctype html>`, `<html lang="en">`
  - `<meta charset="utf-8">`
  - `<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">`
  - a `<title>`
  - its own base styles (margin reset, box-sizing)
- **One file**, everything inline. Aim for under 150 KB.
- **Fonts:** only from Google Fonts (`https://fonts.googleapis.com/css2?...&display=swap`), with real fallback stacks.
- **Scripts:** only from cdnjs, pinned:
  - `https://cdnjs.cloudflare.com/ajax/libs/gsap/3.12.5/gsap.min.js`
  - `https://cdnjs.cloudflare.com/ajax/libs/gsap/3.12.5/ScrollTrigger.min.js`

  Nothing else external. No images from other hosts; draw with CSS, inline SVG or canvas.
- **Complete at rest.** The first frame (no scrolling) must show the hero and the brief fully readable. Nothing meant to be read may sit at `opacity: 0` waiting for scroll.
- **`prefers-reduced-motion: reduce`:** no pinning or scrubbing. Show the scenes stacked as static sections with their final states.
- **Phone width (~400 px)** must work: no horizontal page scroll and at least a 16 px side gutter. Pinning may simplify or stack on small screens.
- **Accessibility:** visible keyboard focus, real buttons and links, sufficient contrast, `aria-hidden` on purely decorative canvases.
- **Avoid generic AI looks:**
  - warm cream with a serif and terracotta
  - near-black with one acid-green pop
  - purple-to-blue gradient heroes
  - Inter or Space Grotesk
  - emoji as icons
  - everything centred
  - the same rounded card everywhere
- **No lorem ipsum.** Write the copy plainly, in English (the brief and the messages stay Turkish).
- **Footer line:** "Design mock <letter> · <language name> · static mock, not the working app".
- **Before finishing:**
  1. Extract every inline `<script>` into a temp file under the scratchpad and run `node --check` on it.
  2. Fix any syntax errors.
  3. Re-read the file once, looking for unclosed tags and overflow at narrow widths.
