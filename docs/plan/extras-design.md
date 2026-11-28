# Extras design draft: B1 scheduled sending, B3 copy per recipient language

Status: draft for advisor review, then the user (Gate B). The user already chose the direction (2026-11-28):
- B1: "Schedule at approve": sign-off offers Send now / Schedule with send_at 1 min to 30 days ahead; a `scheduled` state, cancellable; the audience and consent are evaluated at send time.
- B3: "Copy per recipient language": when the audience has tr and en customers, Claude writes tr and en copy (C1 checked per language); each message rendered in the customer's CRM language, falling back to the primary copy; UI shows both and the split.
- B2 (A/B) skipped.

## Current system (facts)
- Campaign states: draft → approving → sending → completed | failed (CHECK constraint, `domain.CampaignStatus`). `version` int for optimistic concurrency on drafts.
- `approval.Service.Approve(ctx, id, approver, version)`: fresh CRM count, C1 via `content.ValidateChannels` with the audience's longest first name per channel; then in one tx under `GetCampaignForUpdate` (FOR NO KEY UPDATE): re-check draft@version and no compose lease, transition draft→approving with approved_by/at/audience, insert one `queue.MaterializeArgs{CampaignID, Channel}` River job per enabled channel.
- The materialise worker: a chain of one-page jobs per channel (CRM export page → message rows + send jobs in one tx, plus the next page's job). Zero-send completion; failure on last attempt fails the campaign and `FailQueuedMessages`.
- Send worker re-checks consent right before sending (A2), renders templates parsed per campaign (`templateCache` keyed by campaign id, `parseTemplates(c.SMSBody, c.EmailSubject, c.EmailBody, vars)`), re-checks C1 after render.
- `messages.language` column exists and materialise already fills it from the CRM export's `Recipient.Language` (tr/en). Seed: customers are tr, some fraction en.
- CRM `Count` returns total/sms/email/both, max_first_name_len per channel, non_gsm_names per channel. No language split.
- `propose_campaign` is the only strict tool (the API's "compiled grammar is too large" 400 hit when the rule schema appeared in 3 strict tools; propose alone fits). Its Input: name, rule, audience_summary, channels, language (tr|en, the brief's language), sms_body, email_subject, email_body. Property order is pinned (audience streams before copy). Prompt v1 and the tool list are golden-tested. A demo LLM (deterministic, TR/EN templates) produces valid proposals.

## B1 — Scheduled sending (proposed D-023)

**Data.** Migration 00009: status CHECK adds `scheduled`; columns `send_at timestamptz`, `schedule_id uuid` (both null unless scheduled or promoted from a schedule).

**States.** draft → scheduled (approve with send_at) → approving (promotion at send_at) → sending → …; scheduled → draft (cancel). While scheduled: PATCH, compose, approve answer 409 `scheduled` (unschedule first).

**Approve API.** `POST /v1/campaigns/{id}/approve {version, send_at?}`. send_at RFC 3339 with offset; must be ≥ now+60 s and ≤ now+30 d (422 `send_at_out_of_range`). With send_at: run the same checks as today (count + C1, an estimate shown to the marketer), then in the tx: draft@version → scheduled with approved_by/at, audience (as estimate), send_at, schedule_id = new UUID; insert one MaterializeArgs per channel with `ScheduleID` and `river.InsertOpts{ScheduledAt: send_at}`. Without send_at: unchanged.

**Promotion (in the materialise worker, first page of a channel).** Load the campaign under the row lock:
- status `scheduled` and `schedule_id == args.ScheduleID` → re-validate now (fresh count; C1 with the fresh longest name; non-empty audience) → transition scheduled → approving with the fresh audience, then continue as today. Re-validation failure → campaign `failed` with failure_reason (`schedule_audience_empty` / `schedule_content_invalid`), the job completes. CRM unavailable → job error → River retry (campaign stays scheduled); last attempt → failed as today.
- status `approving`/`sending` and `schedule_id == args.ScheduleID` → the other channel's job promoted it; continue as today.
- otherwise (draft after a cancel, a different schedule_id after re-scheduling, or failed) → `river.JobCancel` (stale schedule), count a metric.
The re-validation runs once per campaign (the first job to promote); the second channel's job sees approving.

**Cancel.** `POST /v1/campaigns/{id}/unschedule {version}` → scheduled@version → draft, clear send_at, schedule_id, approved_by/at; version bump. The River jobs stay and cancel themselves when they fire (stale). Optional: also `JobCancelTx` them for a tidy queue — not required for correctness.

**Lateness.** River's scheduler promotes due jobs about once a second. If the worker is down at send_at, the campaign starts when it comes back; the UI shows "started N min late". No max-lateness cut-off (documented).

**Other surfaces.** List summary and campaign view expose `send_at`; live hub doesn't heartbeat scheduled campaigns; `/v1/campaigns?status=scheduled` works; metrics `campaigns_scheduled_total`, `schedule_stale_jobs_total`.

## B3 — Copy per recipient language (proposed D-024)

**CRM.** Count gains `languages: [{language, total, sms, email}]` (only languages present; ordered by total desc). Also included in the composer's count-tool result and in the stored `audience`.

**Proposal schema.** propose_campaign adds one property after `email_body`: `alternate: {language: enum["", "tr", "en"], sms_body, email_subject, email_body}` (all required, empty strings when unused — strict schemas need every property required; this matches how unused channels already work). Primary copy = the existing fields in `language`.
Validation (AI1, repair loop):
- alternate.language "" → the other three fields must be empty.
- alternate.language set → ≠ language; its copy matches the channels exactly like the primary (copy_mismatch rules); C1/C2 via `content.ValidateChannels` with the same audience-wide longest names (conservative).
- The audience (fresh count) has ≥1 consented customer on an enabled channel whose language ≠ primary language, and no alternate in that language → issue `missing_language_copy` (sent back to Claude).
- Alternate given for a language with nobody in the audience → warning only (marketer sees it), not an issue.
Prompt v2 states: write the primary copy in the brief's language; if the count shows customers in the other language, also write `alternate` in that language with the same offer and tone; same limits apply.
Grammar risk: the extra object may push propose_campaign over the API's strict-grammar limit. Probe with a live request first (a 400 costs nothing); fallback is flattening to four top-level strings (`alt_language`, `alt_sms_body`, …).

**Campaign storage.** Migration 00010: `campaigns.language text NOT NULL DEFAULT 'tr'` (primary) and `alt_copy jsonb` (null or `{language, sms_body, email_subject, email_body}`). PATCH and `check` accept both; the marketer can clear alt_copy (then everyone gets the primary copy; the review shows a warning with the count affected). Approval validates both copies.

**Send path.** The send worker picks per message: if `alt_copy` exists, `message.language == alt_copy.language` and alt has text for the channel → alt, else primary. Template cache keyed by (campaign, language). Post-render C1 check unchanged. The attempt log / message detail record which language was sent.

**Report.** Stats gain counts by (channel, language, state) so the UI can show the split.

**Demo LLM.** Produces an `alternate` in the other language when the count shows one.

**Eval.** Re-run `make eval` on Haiku 5.5 after the change (a few cents) with a case whose audience is mixed tr/en.

## Task plan (sequential where files overlap)
- T20 (B1 backend): migration 00009, domain, approval (schedule + promotion + cancel), API, list/view fields, metrics.
- T21a (B3 CRM): count languages in crm + contract + crmclient. Parallel with T20 (disjoint).
- T22 (B3 composer): schema + validation + prompt v2 + demo LLM + goldens + live grammar probe + eval. After T21a; parallel with T20.
- T21b (B3 campaign side): migration 00010, storage, PATCH/check/approve validation, sender selection, stats. After T20 (shared files).
- FE9/FE10: UI for both, after Gate A on the new mocks.
