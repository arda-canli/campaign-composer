# 02 — A business-first UI for Composer: research and audit

Status: research + audit for task UX2, 2026-11-28. The mocks live in `docs/design/v2/` (hub: `index.html`).

Why this exists: the product owner said the built app reads like an engineering console (endpoints, p95, retries by cause, pacer state). Its daily users are marketers and campaign managers. The developer evidence must stay, because reviewers grade reliability and how AI output is verified, but it should not be the first thing a marketer reads.

Method: vendor help pages and NN/g articles, fetched on 2026-11-28. Each claim carries its URL. Claims I only saw in a search-result summary, without opening the page, are marked **UNVERIFIED**. No vendor branding, names or look is used in the mocks. the platform's own product pages were not used, on purpose, so nothing in the mocks borrows from any vendor.

---

## Part 1 — Research

### 1.1 Audience size and composition

- **The count sits next to the send settings, with the people who will be left out and why.** HubSpot's send screen says: "In the *Audience* section, you'll see how many contacts set as recipients will receive this email". You can "review each category of contacts who won't be sent the email" and "review the *Recommended actions* column". By default it also skips unengaged contacts (those who "haven't opened your last 11 marketing emails").
  Source: https://knowledge.hubspot.com/marketing-email/create-and-send-marketing-emails
- **The count is a snapshot, and the tool says when it is taken.** Klaviyo either snapshots the segment when you click Schedule or, with "Determine recipients at send time", "takes a fresh snapshot of your target list or segment as close to send time as possible". Without that option, "later list or segment membership changes will not be reflected in the send list".
  Source: https://help.klaviyo.com/hc/en-us/articles/360050216012
- *For us:* the headline should be **people**, with exclusions named in words ("101 people haven't agreed to SMS or email"), not channel-message counts. Our approved scheduling design re-evaluates audience and consent when the send starts (Klaviyo's opt-in mode), so the scheduled count must be labelled an estimate.

### 1.2 Copy review and channel limits

- **The SMS tool shows characters, encoding and segment count together.** Braze's calculator has "Message Length", "SMS Segments Count" and an encoding breakdown that tells GSM-7 from UCS-2 characters. Limits: 160/153 (GSM-7) and 70/67 (UCS-2).
  Source: https://braze.com/docs/user_guide/message_building_by_channel/sms/campaign/segments
- *For us:* segments are money. A Turkish SMS with ı/ş/ğ goes out as UCS-2, so our 101–106-character copy is **2 parts per person**, not 1. That is a business fact ("costs twice as much"), not an encoding detail, and the API already returns it (`check.sms.parts`, `encoding`).

### 1.3 Approval and sign-off

- **A pre-send checklist with three severities, and a single "ready" verdict.** Mailchimp's API: "Review the send checklist for a campaign, and resolve any issues before sending". It returns `is_ready` and items typed `success`, `warning` or `error`.
  Source: https://mailchimp.com/developer/marketing/api/campaigns/list-send-checklist/
- **Send now or schedule, on the same screen.** HubSpot: "You can send a marketing email immediately or schedule the email to send at a specific date and time" (the HubSpot URL above). Klaviyo: you pick **Send now** or **Schedule**; "Once sending begins, you cannot change the send time", and "Campaigns that have already been fully sent cannot be cancelled" (the Klaviyo URL above).
- *For us:* the sign-off sheet becomes a plain checklist (ready / warning / blocking) with one sentence that says what will happen: who, which channels, which languages, when and how long. Scheduling is cancellable until the send starts, and the page says so.

### 1.4 Live progress

- **Keep users informed so they can decide what to do next.** NN/g: communicate progress for longer processes and "backstage changes" that affect users. "Don't change the system's state in ways users can't see". "Don't blindfold your users!"
  Source: https://www.nngroup.com/articles/visibility-system-status/
- **Processing is not delivery.** Braze's observability dashboard reports Entries, Suppressions, Failures and Sent, and says "sent" "does not guarantee final delivery to the user's device".
  Source: https://www.braze.com/docs/user_guide/analytics/dashboards/dashboard_builder/messaging_observability/
- *For us:* the live page answers "is it going well, and when will it finish?" in one line. Below it: sent, delivered and not-delivered per channel, plus the events the system handled ("the SMS provider asked us to slow down; we paused 1 s"). The ticket conveyor, state tallies and rate chart stay as evidence.

### 1.5 Post-send reports

- **The summary is delivery rate, sends and bounces.** Iterable's campaign summary lists "delivery rate, total sends, unique sends, and bounce rate"; delivery rate = delivered / sends. **UNVERIFIED** (search summary).
  Source: https://support.iterable.com/hc/articles/218203223
- **Statuses are plain verbs with one-line meanings.** Customer.io defines Queued, Attempted, Sent, Delivered, Bounced, Failed and Undeliverable. For example, Failed: "This message did not leave Customer.io for the delivery provider", and Undeliverable means the message was not sent "because the intended recipient unsubscribed" (and other reasons).
  Source: https://docs.customer.io/messaging/channels/message-statuses/
- *For us:* the report leads with the outcome in people and percentages, then why some didn't arrive (in words), then what to do next. The proof claims (S1/S2/A2) stay, phrased as promises kept.

### 1.6 Where the technical diagnostics live

- **In a separate, deliberately labelled place.** Braze's Message Activity Log is under **Settings → Setup and Testing**. It logs errors "to gather insight on how to improve notification delivery or solve existing technical issues", keeping errors from the "last 60 hours".
  Source: https://braze.com/docs/user_guide/administer/global/workspace_settings/logs_and_alerts/message_activity_log/
- **Per-message drill-down.** Customer.io's Deliveries log lists recent deliveries, each with a detail page (and a Retry button). **UNVERIFIED** (search summary).
  Source: https://docs.customer.io/messaging/channels/message-activity/
- *For us:* diagnostics belong to three places: per-message detail (exists), the System page (exists), and per-card evidence (new). Our case is graded on reliability, so the evidence must be one click from the claim it supports, not buried in settings.

### 1.7 Progressive disclosure and error messages (NN/g)

- **Two levels, with a clear path between them.** "Initially, show users only a few of the most important options". More than two levels hurts usability. "It must be obvious how users progress from the primary to the secondary disclosure levels": a visible, labelled control.
  Source: https://www.nngroup.com/articles/progressive-disclosure/
- **Errors.** "Use human-readable language", minimise jargon and codes, and "Merely stating the problem is also not enough": offer the fix.
  Source: https://www.nngroup.com/articles/error-message-guidelines/

### 1.8 The direction, and why

| Option | For | Against |
|---|---|---|
| A. Separate developer app or route | Clean marketer UI | Evidence is far from the claim; two UIs to build and keep in step; reviewers must find it |
| B. Role switch (marketer / developer) that changes every page | One app | Hidden state: two people see different numbers on the same URL; more than two levels |
| **C. Business-first page + one evidence layer per card** | Two levels exactly (NN/g); evidence next to its claim; one global switch opens all of it | Every card needs both texts (more copy to write) |

**Chosen: C.**
- Every card answers in plain words.
- Its evidence (endpoint, raw codes, rates, keys) sits under the card's own **"How we know"** disclosure.
- One **Technical details** switch in the top bar opens every "How we know" on every page, and remembers the choice. It suits reviewers and developers, who want it on all the time.
- The System page stays as the operations home, but leads with a one-line verdict.
- The visual language stays Daylight Press. The research gave no reason to change the look, only the *order* of information and the words. The press metaphor (receipt, stamp, circled zero) is kept where it carries meaning and moved into evidence where it doesn't.

### 1.9 Design principles for Composer

1. **Answer first.** Every page opens with one sentence that answers the user's question on that page: Is it ready? Is it going well? Did it work? (NN/g status visibility.)
2. **People before messages.** Headline counts are people. Message counts appear where a channel matters (SMS 980, email 878).
3. **Say who is left out and why, in words.** Consent, missing channel and language are named reasons with counts, never a silent gap (HubSpot exclusions).
4. **Money and time are first-class.** SMS parts per person, total parts, and "about 11 seconds" come before encodings and rates.
5. **Plain verbs for states.** Sent, delivered, didn't arrive, skipped (consent withdrawn), waiting. Codes go to the evidence layer (Customer.io statuses; NN/g errors).
6. **Every warning carries its fix.** "Ask Claude to shorten it", "Remove the condition", "Retry". Never just a code (NN/g errors).
7. **Two levels, one switch.** The card says it; "How we know" proves it; the top-bar switch opens all proofs. No third level (NN/g progressive disclosure).
8. **Evidence lives next to its claim.** "Nobody got it twice" sits beside the provider's duplicate count and the endpoint that measured it.
9. **Things the system handled are news, not alarms.** A 429 pause or a retry is reported as "handled for you". Red is reserved for what needs a person.
10. **Snapshots are labelled.** Scheduled counts say "estimate, re-counted when it starts" (Klaviyo snapshot timing).
11. **The machine drafts, a person decides.** The signature and stamp stay. The sign-off sheet becomes a checklist with one verdict (Mailchimp `is_ready`).
12. **No number without a source.** Every figure maps to an API field, shown in its "How we know". Anything the API can't give yet is marked "needs backend".

---

## Part 2 — Audit of the built app

Grounded in the running demo (http://127.0.0.1:3000, campaign `01a2213d…`, screenshots taken 2026-11-28) and the Vue views in `web/src/views/`. "Dev-facing" = what a marketer sees that is developer-oriented. "Missing" = what a marketer needs but doesn't get.

### Sign-in (`SignIn.vue`)
- **Dev-facing:** "One demo account, a signed session cookie, no tracking"; the help line names `.env` keys (`DEMO_USERNAME`).
- **Missing:** nothing critical. It could say what the workspace is for and that it is a practice environment.

### Campaigns (`Campaigns.vue`, `campaigns/*`)
- **Dev-facing:** the service strip (`crm up`, `sms-service mock`, `queue 1 job`); "Duplicates 0 · measured at the provider" as a headline tile; "Progress per channel: 1,858 messages"; mono column headers.
- **Missing:**
  - what needs me today, with the reason ("ready for your review", "starts Monday 10:00")
  - the result in people and percentages
  - which channels and languages each campaign uses
  - scheduled campaigns and cancelling them
  - a comparison with past campaigns (computable from the list's totals)

### Compose (`Compose.vue`, `compose/*`)
- **Dev-facing:**
  - "Conversation · tool loop"; "Refinements run through the same tool loop and checks"
  - the rule chips in DSL-ish mono (`added to cart in the last 30 days`)
  - "Rule checked: allow-listed fields only, compiled to parameterised SQL"; "Rule JSON · validated by the backend"
  - "Streamed from the propose_campaign call"
  - the check bar items "Schema valid", "Rule allow-listed"
  - "counted by the backend once the proposal is complete"
  - "crm · 5,000 customers"
- **Missing:**
  - a plain answer ("1,148 people match; 1,047 can be reached")
  - who is left out and why (101 with no consent on either channel, derivable from total/sms/email/both)
  - Claude's assumptions as a readable note
  - the language split
  - what happens next

### Review (`Review.vue`, `review/*`)
- **Dev-facing:** "Encoding: UCS-2", "Parts", "Segments to send ≈ 1,960 · an estimate…", "Worst case", "checking…".
- **Missing:**
  - the money meaning of parts ("each SMS costs 2 parts because of ı, ş, ğ")
  - a plain ready / not-ready verdict
  - the tr/en versions side by side

### Approve (`Approve.vue`, `approve/*`)
- **Dev-facing:** "Proof sign-off" rows that mirror backend checks; a pacing estimate in per-second rates.
- **Missing:**
  - one sentence of what will happen
  - Send now vs Schedule (approved)
  - that consent is re-checked at send time, in plain words
  - the language split

### Live (`Live.vue`, `live/*`)
- **Dev-facing:**
  - "The press: rate gate → provider · 100/s per channel"
  - the ticket conveyor with `#0980` tickets
  - "3 × 429 · 1 replayed"
  - `Idempotency-Key = message id = uuid5(…)`
  - seven state tallies (queued, sending, accepted…)
  - the throughput chart with limit/target
  - the "Health and metrics" link
- **Missing:**
  - "is it going well / when will it finish" (the ETA is computable from pacing and remaining)
  - the handled events in words
  - sent / delivered / didn't arrive per channel in people terms

### Report (`Report.vue`, `report/*`)
- **Dev-facing:**
  - the claims strip with `../stats` and "sliding 1 s window"
  - two print-run receipts of 30 lines each
  - "Retries by cause: 429 / 5xx or unreadable answer / timeout / no connection / replayed"
  - the latency p50/p95/max
  - "How this campaign was drafted": turns, tokens, cache reads
- **Missing:**
  - the outcome in one line
  - why some didn't arrive, grouped as actionable (bad address / phone off)
  - what to do next (clean the list, follow up)
  - people reached
  - the comparison with past campaigns
  - the language split

### Message detail (`MessageInspector.vue`, `message/*`)
- **Dev-facing:** "Message #fd5dc55d"; HTTP 503 / 202; provider id; event id; "The key"; "Backoff and jitter".
- **Missing:** the story in one sentence ("Delivered to Doğan at 11:20:27 after one automatic retry; it couldn't have been sent twice"), and who the person is (first name, channel) as the title.

### System (`System.vue`, `system/*`)
- **Dev-facing:** the whole page. "The stack" with 12 numbered edges, River job queues, HMAC formulas, `/healthz`.
- **Missing:**
  - a verdict ("Everything is working; messages can go out")
  - each part in business terms ("Customer data", "SMS sending: practice mode")
  - what a problem would mean for my campaigns

### Edge states (`docs/design/final/app-states.html`; the Vue failures in `compose/failures.ts`)
- **Dev-facing:** codes such as `too_long_worst_case`, "crm unavailable", "proposal invalid after 2 repairs".
- **Missing:** for each state, what the system did, what the user can do, and whether anything was sent.
