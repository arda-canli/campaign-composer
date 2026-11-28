package approval_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	messaging "github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	sms   = domain.ChannelSMS
	email = domain.ChannelEmail
)

// idsOf is the set of message ids the recipients of ch must get in campaign.
func idsOf(campaign uuid.UUID, ch domain.Channel, rs []crmclient.Recipient) map[uuid.UUID]crmclient.Recipient {
	out := make(map[uuid.UUID]crmclient.Recipient, len(rs))
	for _, r := range rs {
		out[domain.MessageID(campaign, r.ID, ch)] = r
	}
	return out
}

// Acceptance 4: the whole path, with real River running the chain.
func TestMaterialize_EndToEndWritesEveryRecipientOnceAndStartsSending(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 2500)
	f.crm.recipients[email] = recipients(email, 1, 2000)
	f.crm.count = crmclient.Count{Total: 2500, SMS: 2500, Email: 2000, MaxFirstNameLen: crmclient.ChannelInts{SMS: 10, Email: 10}}
	draft := f.draft(t, 1, draftSpec{})
	listener := campaigntest.Listen(t, f.Pool)
	approved := f.approve(t, draft)
	// Materialisation happens later than approval, so the two timestamps differ.
	f.Clock.Advance(time.Minute)
	materializedAt := f.Clock.Now()

	run := f.runWorker(t, f.worker(t))
	run.untilCompleted(t, 5)

	// The campaign.
	got := f.campaign(t, draft.ID)
	if got.Status != domain.StatusSending || got.MaterializedAt == nil || !got.MaterializedAt.Equal(materializedAt) || got.CompletedAt != nil {
		t.Errorf("campaign = %s, materialized_at %v, completed_at %v; want sending, materialized at %s", got.Status, got.MaterializedAt, got.CompletedAt, materializedAt)
	}
	if got.ApprovedAt == nil || !got.ApprovedAt.Equal(*approved.ApprovedAt) || got.Version != approved.Version+1 {
		t.Errorf("approval fields changed: approved_at %v version %d, want %v and %d", got.ApprovedAt, got.Version, approved.ApprovedAt, approved.Version+1)
	}
	var cursor map[string]map[string]bool
	if err := json.Unmarshal(got.MaterializeCursor, &cursor); err != nil {
		t.Fatalf("cursor %s: %v", got.MaterializeCursor, err)
	}
	if want := map[string]map[string]bool{"sms": {"done": true}, "email": {"done": true}}; !cmp.Equal(cursor, want) {
		t.Errorf("cursor = %s, want both channels done", got.MaterializeCursor)
	}
	if diff := cmp.Diff([]string{draft.ID.String(), draft.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications, approving then sending (-want +got):\n%s", diff)
	}

	// The messages: 4,500 rows, each recipient once, with the right identity.
	msgs := f.messages(t, draft.ID)
	if len(msgs) != 4500 {
		t.Fatalf("messages = %d, want 4500", len(msgs))
	}
	for _, ch := range []domain.Channel{sms, email} {
		for id, r := range idsOf(draft.ID, ch, f.crm.recipients[ch]) {
			m, ok := msgs[id]
			if !ok {
				t.Fatalf("no message %s for %s recipient %s", id, ch, r.ID)
			}
			if m.Channel != ch || m.CustomerID != r.ID || m.CampaignID != draft.ID || m.State != domain.StateQueued ||
				m.Address != r.Address || m.Language != "tr" || m.Vars["first_name"] != "Elif" || len(m.Vars) != 1 || m.Attempts != 0 {
				t.Fatalf("message %s = %+v, want a queued %s message for %+v", id, m, ch, r)
			}
		}
	}

	// The page jobs: 3 for SMS (1000, 1000, 500) and 2 for email, chained by cursor.
	pages := map[domain.Channel][]*uuid.UUID{}
	for _, j := range f.riverJobs(t, "campaign.materialize") {
		a := materializeArgs(t, j)
		pages[a.Channel] = append(pages[a.Channel], a.After)
		if j.State != "completed" {
			t.Errorf("page job %d is %s, want completed", j.ID, j.State)
		}
	}
	smsIDs, emailIDs := f.crm.recipients[sms], f.crm.recipients[email]
	if want := []*uuid.UUID{nil, &smsIDs[999].ID, &smsIDs[1999].ID}; !cmp.Equal(pages[sms], want) {
		t.Errorf("sms page cursors = %v, want first page, after #1000, after #2000", pages[sms])
	}
	if want := []*uuid.UUID{nil, &emailIDs[999].ID}; !cmp.Equal(pages[email], want) {
		t.Errorf("email page cursors = %v, want first page, after #1000", pages[email])
	}
	for _, c := range f.crm.exportCalls() {
		if c.Limit != 1000 {
			t.Errorf("export limit = %d, want 1000", c.Limit)
		}
	}

	// The send jobs: one per message, on its channel's queue.
	if got := f.sendJobsByQueue(t); got["send_sms"] != 2500 || got["send_email"] != 2000 || len(got) != 2 {
		t.Errorf("send jobs by queue = %v, want 2500 on send_sms and 2000 on send_email", got)
	}
	var jobs, distinct, matched int
	err := f.Pool.QueryRow(t.Context(), `
		SELECT count(*), count(DISTINCT j.args->>'message_id'), count(m.id)
		  FROM river_job j LEFT JOIN messages m ON m.id::text = j.args->>'message_id' AND j.queue = 'send_' || m.channel
		 WHERE j.kind = 'message.send'`).Scan(&jobs, &distinct, &matched)
	if err != nil {
		t.Fatal(err)
	}
	if jobs != 4500 || distinct != 4500 || matched != 4500 {
		t.Errorf("send jobs = %d, distinct messages = %d, matching a message on the right queue = %d; want 4500 each", jobs, distinct, matched)
	}

	// Nothing a person would not want in a log.
	if logs := f.logs.String(); strings.Contains(logs, "+9055500") || strings.Contains(logs, "@example.com") || strings.Contains(logs, "Elif") {
		t.Errorf("an address or name reached the logs:\n%.600s", logs)
	}
}

// Acceptance 11 (materialise half).
func TestMaterialize_SMSOnlyCampaignWritesOnlySMSMessagesAndStartsSending(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 30)
	// An email audience exists in the CRM; the campaign has no email copy, so
	// it must never be exported.
	f.crm.recipients[email] = recipients(email, 1, 30)
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)

	run := f.runWorker(t, f.worker(t))
	run.untilCompleted(t, 1)

	if got := f.campaign(t, draft.ID); got.Status != domain.StatusSending {
		t.Errorf("status = %s, want sending (email is not part of this campaign)", got.Status)
	}
	if n := f.messageCount(t, draft.ID, sms, domain.StateQueued); n != 30 {
		t.Errorf("queued sms = %d, want 30", n)
	}
	var emails int
	if err := f.Pool.QueryRow(t.Context(), `SELECT count(*) FROM messages WHERE campaign_id = $1 AND channel = 'email'`, draft.ID).Scan(&emails); err != nil || emails != 0 {
		t.Errorf("email messages = %d (err %v), want none", emails, err)
	}
	if got := f.sendJobsByQueue(t); !cmp.Equal(got, map[string]int{"send_sms": 30}) {
		t.Errorf("send jobs = %v, want 30 on send_sms only", got)
	}
	for _, c := range f.crm.exportCalls() {
		if c.Channel != "sms" {
			t.Errorf("the crm was asked to export %s", c.Channel)
		}
	}
	if jobs := f.riverJobs(t, "campaign.materialize"); len(jobs) != 1 {
		t.Errorf("materialise jobs = %d, want 1", len(jobs))
	}
}

// The real CRM answers a page of exactly the limit with a next cursor even
// when nothing follows; the chain must end on the empty page that follows.
func TestMaterialize_AFullLastPageEndsOnTheEmptyPageAfterIt(t *testing.T) {
	f := newFixture(t)
	f.crm.nextOnFullPage = true
	f.crm.recipients[sms] = recipients(sms, 1, 1000)
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)

	run := f.runWorker(t, f.worker(t))
	run.untilCompleted(t, 2)

	if got := f.campaign(t, draft.ID); got.Status != domain.StatusSending {
		t.Errorf("status = %s, want sending", got.Status)
	}
	if n := f.messageCount(t, draft.ID, sms, domain.StateQueued); n != 1000 {
		t.Errorf("queued = %d, want 1000", n)
	}
	if calls := f.crm.exportCalls(); len(calls) != 2 || calls[1].After == nil {
		t.Errorf("export calls = %+v, want the full page and then the empty one", calls)
	}
}

// A page job for a campaign that is no longer approving is a no-op, whatever
// state it is in: a job retried after the campaign finished or failed must not
// do anything.
func TestMaterialize_ACampaignThatIsNotApprovingIsLeftAlone(t *testing.T) {
	for _, status := range []domain.CampaignStatus{domain.StatusDraft, domain.StatusSending, domain.StatusCompleted, domain.StatusFailed} {
		t.Run(string(status), func(t *testing.T) {
			f := newFixture(t)
			f.crm.recipients[sms] = recipients(sms, 1, 5)
			draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
			if _, err := f.Pool.Exec(t.Context(), `UPDATE campaigns SET status = $2 WHERE id = $1`, draft.ID, string(status)); err != nil {
				t.Fatal(err)
			}
			before := f.campaign(t, draft.ID)
			w := f.worker(t)

			err := w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}, 1))

			if err != nil {
				t.Fatalf("Work: %v", err)
			}
			if calls := f.crm.exportCalls(); len(calls) != 0 {
				t.Errorf("the crm was called: %+v", calls)
			}
			if got := f.messages(t, draft.ID); len(got) != 0 {
				t.Errorf("messages = %d, want none", len(got))
			}
			if diff := cmp.Diff(before, f.campaign(t, draft.ID)); diff != "" {
				t.Errorf("campaign changed (-before +after):\n%s", diff)
			}
		})
	}
}

// snapshot is everything materialisation writes, for "nothing changed" checks.
type snapshot struct {
	Campaign domain.Campaign
	Messages map[uuid.UUID]domain.Message
	Jobs     map[string]int
}

func (f *fixture) snapshot(t *testing.T, campaignID uuid.UUID) snapshot {
	t.Helper()
	s := snapshot{Campaign: f.campaign(t, campaignID), Messages: f.messages(t, campaignID), Jobs: map[string]int{}}
	for _, j := range f.riverJobs(t, "") {
		s.Jobs[j.Kind+"/"+j.Queue]++
	}
	return s
}

// Acceptance 5: a page that runs twice (a retry after a commit whose
// acknowledgement was lost, or two workers picking up one job) writes nothing
// new and queues no second send.
func TestMaterialize_RunningAPageTwiceWritesNothingNew(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 5)
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	w := f.worker(t, func(o *approval.WorkerOptions) { o.PageSize = 2 })
	first := queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}
	if err := w.Work(t.Context(), job(first, 1)); err != nil {
		t.Fatalf("first run: %v", err)
	}
	before := f.snapshot(t, draft.ID)
	if len(before.Messages) != 2 || before.Jobs["message.send/send_sms"] != 2 || before.Jobs["campaign.materialize/default"] != 2 {
		t.Fatalf("after the first page: %d messages, jobs %v; want 2 messages, 2 sends and 2 materialise jobs", len(before.Messages), before.Jobs)
	}

	if err := w.Work(t.Context(), job(first, 2)); err != nil {
		t.Fatalf("second run: %v", err)
	}

	if diff := cmp.Diff(before, f.snapshot(t, draft.ID)); diff != "" {
		t.Errorf("running the page again changed something (-before +after):\n%s", diff)
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusApproving {
		t.Errorf("status = %s, want still approving: one page of three is not the end", got.Status)
	}
}

func TestMaterialize_RunningTheWholeChainTwiceChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 5)
	f.crm.recipients[email] = recipients(email, 1, 3)
	draft := f.draft(t, 1, draftSpec{})
	f.approve(t, draft)
	w := f.worker(t, func(o *approval.WorkerOptions) { o.PageSize = 2 })
	if ran := f.runInline(t, w); ran != 5 { // sms: 3 pages, email: 2 pages
		t.Fatalf("ran %d page jobs, want 5", ran)
	}
	before := f.snapshot(t, draft.ID)
	if before.Campaign.Status != domain.StatusSending || len(before.Messages) != 8 || before.Jobs["message.send/send_sms"] != 5 || before.Jobs["message.send/send_email"] != 3 {
		t.Fatalf("after the chain: %s, %d messages, jobs %v", before.Campaign.Status, len(before.Messages), before.Jobs)
	}

	// Every page job, again, in reverse order.
	pages := f.riverJobs(t, "campaign.materialize")
	slices.Reverse(pages)
	for _, j := range pages {
		if err := w.Work(t.Context(), job(materializeArgs(t, j), 1)); err != nil {
			t.Fatalf("rerun of %s: %v", j.Args, err)
		}
	}

	if diff := cmp.Diff(before, f.snapshot(t, draft.ID)); diff != "" {
		t.Errorf("running the chain again changed something (-before +after):\n%s", diff)
	}
}

// Acceptance 6: the name changed since approval, so this recipient's text no
// longer fits. They are recorded as failed and never sent; everyone else is
// unaffected.
func TestMaterialize_ARecipientWhoseTextRendersTooLongIsFailedNotSent(t *testing.T) {
	longName := strings.Repeat("ş", 40) // 40 characters, 80 bytes: lengths count characters
	tests := []struct {
		name       string
		ch         domain.Channel
		spec       draftSpec
		wantDetail string
	}{
		{"sms of 170 characters", sms, draftSpec{smsBody: ptr(padded(130)), emailSubject: ptr(""), emailBody: ptr("")}, "sms body is 170 characters, over the limit of 160"},
		{"email subject of 110 characters", email, draftSpec{smsBody: ptr(""), emailSubject: ptr(padded(70))}, "email subject is 110 characters, over the limit of 80"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			// Approval saw names of up to 10 characters: 140 and 80, within limits.
			f.crm.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 10, Email: 10}
			rs := recipients(tc.ch, 1, 5)
			rs[2].FirstName = longName
			f.crm.recipients[tc.ch] = rs
			draft := f.draft(t, 1, tc.spec)
			f.approve(t, draft)
			f.Clock.Advance(time.Minute)
			now := f.Clock.Now()
			reg := prometheus.NewRegistry()

			f.runInline(t, f.worker(t, func(o *approval.WorkerOptions) { o.Registerer = reg }))

			msgs := f.messages(t, draft.ID)
			if len(msgs) != 5 {
				t.Fatalf("messages = %d, want 5", len(msgs))
			}
			long := msgs[domain.MessageID(draft.ID, rs[2].ID, tc.ch)]
			if long.State != domain.StateFailed || long.ErrorCode != "too_long_after_render" || long.ErrorDetail != tc.wantDetail ||
				long.FinishedAt == nil || !long.FinishedAt.Equal(now) || long.Attempts != 0 {
				t.Errorf("the long-named recipient's message = %+v, want failed/too_long_after_render %q finished at %s", long, tc.wantDetail, now)
			}
			if long.Vars["first_name"] != longName {
				t.Errorf("vars = %v: the name should be kept so the failure can be explained", long.Vars)
			}
			for id, m := range msgs {
				if id != long.ID && (m.State != domain.StateQueued || m.ErrorCode != "") {
					t.Errorf("message %s = %s/%q, want queued", id, m.State, m.ErrorCode)
				}
			}
			queue := "send_" + string(tc.ch)
			if got := f.sendJobsByQueue(t); !cmp.Equal(got, map[string]int{queue: 4}) {
				t.Errorf("send jobs = %v, want 4 on %s: none for the failed message", got, queue)
			}
			for _, j := range f.riverJobs(t, "message.send") {
				if strings.Contains(string(j.Args), long.ID.String()) {
					t.Errorf("a send job exists for the failed message: %s", j.Args)
				}
			}
			if got := f.campaign(t, draft.ID); got.Status != domain.StatusSending {
				t.Errorf("status = %s, want sending (four messages can still be sent)", got.Status)
			}
			ch := string(tc.ch)
			if q, fl := campaigntest.Metric(t, reg, "materialize_messages_total", map[string]string{"channel": ch, "state": "queued"}),
				campaigntest.Metric(t, reg, "materialize_messages_total", map[string]string{"channel": ch, "state": "failed"}); q != 4 || fl != 1 {
				t.Errorf("materialize_messages_total queued/failed = %v/%v, want 4/1", q, fl)
			}
		})
	}
}

// A campaign none of whose messages can be sent has no send job, and nothing
// to complete it later: materialisation completes it.
func TestMaterialize_ACampaignWithNothingSendableCompletesInsteadOfSending(t *testing.T) {
	longName := strings.Repeat("ş", 40)
	tests := []struct {
		name  string
		setup func(f *fixture)
		spec  draftSpec
		want  map[domain.MessageState]int
	}{
		{
			name: "everyone opted out since approval",
			setup: func(f *fixture) {
				f.crm.recipients[sms], f.crm.recipients[email] = nil, nil
			},
			spec: draftSpec{},
			want: map[domain.MessageState]int{},
		},
		{
			name: "every recipient fails the render guard",
			setup: func(f *fixture) {
				rs := recipients(sms, 1, 3)
				for i := range rs {
					rs[i].FirstName = longName
				}
				f.crm.recipients[sms] = rs
			},
			spec: draftSpec{smsBody: ptr(padded(130)), emailSubject: ptr(""), emailBody: ptr("")},
			want: map[domain.MessageState]int{domain.StateFailed: 3},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 10, Email: 10}
			tc.setup(f)
			draft := f.draft(t, 1, tc.spec)
			f.approve(t, draft)
			listener := campaigntest.Listen(t, f.Pool)
			f.Clock.Advance(time.Minute)
			now := f.Clock.Now()

			f.runInline(t, f.worker(t))

			got := f.campaign(t, draft.ID)
			if got.Status != domain.StatusCompleted || got.CompletedAt == nil || !got.CompletedAt.Equal(now) || got.MaterializedAt == nil || !got.MaterializedAt.Equal(now) {
				t.Errorf("campaign = %s, completed_at %v, materialized_at %v; want completed at %s", got.Status, got.CompletedAt, got.MaterializedAt, now)
			}
			counts := map[domain.MessageState]int{}
			for _, m := range f.messages(t, draft.ID) {
				counts[m.State]++
			}
			if !cmp.Equal(counts, tc.want) {
				t.Errorf("messages by state = %v, want %v", counts, tc.want)
			}
			if jobs := f.riverJobs(t, "message.send"); len(jobs) != 0 {
				t.Errorf("send jobs = %d, want none", len(jobs))
			}
			if diff := cmp.Diff([]string{draft.ID.String()}, listener.Drain(t)); diff != "" {
				t.Errorf("notifications, the completion only (-want +got):\n%s", diff)
			}
		})
	}
}

// Sending starts after the first page, so by the time the last page lands,
// everything written before it may already be finished. The check "is anything
// left to send?" is on the whole campaign, not on the last page.
func TestMaterialize_AnEarlierPageThatIsAlreadyFinishedDoesNotKeepTheCampaignSending(t *testing.T) {
	f := newFixture(t)
	f.crm.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 10, Email: 10}
	rs := recipients(sms, 1, 4)
	rs[2].FirstName, rs[3].FirstName = strings.Repeat("ş", 40), strings.Repeat("ş", 40)
	f.crm.recipients[sms] = rs
	draft := f.draft(t, 1, draftSpec{smsBody: ptr(padded(130)), emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	w := f.worker(t, func(o *approval.WorkerOptions) { o.PageSize = 2 })
	if err := w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}, 1)); err != nil {
		t.Fatal(err)
	}
	// Page 1's two messages are sent and delivered before page 2 arrives.
	if _, err := f.Pool.Exec(t.Context(), `UPDATE messages SET state = 'delivered', finished_at = now()`); err != nil {
		t.Fatal(err)
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusApproving {
		t.Fatalf("status after page 1 = %s, want approving", got.Status)
	}

	// Page 2, the last, holds only recipients who fail the render guard.
	f.runInline(t, w)

	if got := f.campaign(t, draft.ID); got.Status != domain.StatusCompleted {
		t.Errorf("status = %s, want completed: no message is left that could change", got.Status)
	}
}

// quickRetries makes River retry a failed page within milliseconds. The worker's
// clock has to be the real one here: River compares the retry time the worker
// returns with its own, and a fake clock in the past would be ignored.
func quickRetries(o *approval.WorkerOptions) {
	o.Clock = clock.Real{}
	o.Retry = retry.Policy{Base: time.Millisecond, Multiplier: 2, Max: 5 * time.Millisecond, Jitter: retry.FullJitter, Rand: func() float64 { return 0.5 }}
}

// Acceptance 7: the crm blinks on page 2. The job fails, River retries it, and
// the retry resumes at page 2: no recipient is skipped or written twice.
func TestMaterialize_ACrmOutageOnALaterPageIsRetriedAtThatPage(t *testing.T) {
	f := newFixture(t)
	rs := recipients(sms, 1, 5)
	f.crm.recipients[sms] = rs
	f.crm.exportErr = func(call int, _ string, _ *uuid.UUID) error {
		if call == 2 {
			return &crmclient.UnavailableError{Status: 503}
		}
		return nil
	}
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	reg := prometheus.NewRegistry()
	w := f.worker(t, quickRetries, func(o *approval.WorkerOptions) { o.PageSize = 2; o.Registerer = reg })

	run := f.runWorker(t, w)
	run.untilCompleted(t, 3)

	if run.retried != 1 || run.cancelled != 0 || run.discarded != 0 {
		t.Errorf("job events: %d retried, %d cancelled, %d discarded; want exactly one failed run", run.retried, run.cancelled, run.discarded)
	}
	// Page 1, page 2 (fails), page 2 again, page 3: the retry asks for the same
	// cursor.
	after1, after2 := rs[1].ID, rs[3].ID
	var cursors []*uuid.UUID
	for _, c := range f.crm.exportCalls() {
		cursors = append(cursors, c.After)
	}
	if want := []*uuid.UUID{nil, &after1, &after1, &after2}; !cmp.Equal(cursors, want) {
		t.Errorf("export cursors = %v, want first page, then page 2 twice, then page 3", cursors)
	}
	got := f.campaign(t, draft.ID)
	if got.Status != domain.StatusSending {
		t.Errorf("status = %s, want sending", got.Status)
	}
	msgs := f.messages(t, draft.ID)
	if want := idsOf(draft.ID, sms, rs); len(msgs) != 5 || len(want) != 5 {
		t.Errorf("messages = %d, want exactly the 5 recipients once each", len(msgs))
	} else {
		for id := range want {
			if _, ok := msgs[id]; !ok {
				t.Errorf("message %s is missing", id)
			}
		}
	}
	if got := f.sendJobsByQueue(t); !cmp.Equal(got, map[string]int{"send_sms": 5}) {
		t.Errorf("send jobs = %v, want 5 on send_sms", got)
	}
	if n := campaigntest.Metric(t, reg, "materialize_pages_total", map[string]string{"channel": "sms", "outcome": "retry"}); n != 1 {
		t.Errorf("pages retried = %v, want 1", n)
	}
	if n := campaigntest.Metric(t, reg, "materialize_pages_total", map[string]string{"channel": "sms", "outcome": "written"}); n != 3 {
		t.Errorf("pages written = %v, want 3", n)
	}
}

// Acceptance 7, second half: a rule the crm rejects cannot be fixed by trying
// again, so the campaign fails with a reason and the job is cancelled.
func TestMaterialize_ARuleTheCrmRejectsFailsTheCampaignAndCancelsTheJob(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 5)
	f.crm.exportErr = func(int, string, *uuid.UUID) error {
		return &crmclient.InvalidRuleError{Errors: []segment.FieldError{{Path: "conditions[0].field", Code: "unknown_field", Message: "Selam Elif"}}}
	}
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	listener := campaigntest.Listen(t, f.Pool)

	run := f.runWorker(t, f.worker(t))
	run.until(t, "the job to be cancelled", func(r *workerRun) bool { return r.cancelled >= 1 })

	got := f.campaign(t, draft.ID)
	if got.Status != domain.StatusFailed {
		t.Fatalf("status = %s, want failed", got.Status)
	}
	// Which part of the rule was rejected and why, and none of the crm's free
	// text (which may quote what a marketer typed).
	if want := "the audience rule was rejected: conditions[0].field unknown_field"; got.FailureReason != want {
		t.Errorf("failure reason = %q, want %q", got.FailureReason, want)
	}
	if run.completed != 0 || run.retried != 0 {
		t.Errorf("job events: %d completed, %d retried; want the one cancellation only", run.completed, run.retried)
	}
	jobs := f.riverJobs(t, "campaign.materialize")
	if len(jobs) != 1 || jobs[0].State != "cancelled" || jobs[0].Attempt != 1 {
		t.Errorf("materialise jobs = %+v, want one cancelled after one attempt", jobs)
	}
	if msgs := f.messages(t, draft.ID); len(msgs) != 0 {
		t.Errorf("messages = %d, want none", len(msgs))
	}
	if diff := cmp.Diff([]string{draft.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications, the failure only (-want +got):\n%s", diff)
	}
}

func isCancel(err error) bool {
	var ce *river.JobCancelError
	return errors.As(err, &ce)
}

// The last attempt is the end of the road: River would discard the job and the
// campaign would sit in approving for ever. So the campaign fails instead, with
// a reason, and the job is cancelled.
func TestMaterialize_AnOutageOnTheLastAttemptFailsTheCampaign(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 5)
	f.crm.exportErr = func(int, string, *uuid.UUID) error { return &crmclient.UnavailableError{Status: 503} }
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	w := f.worker(t)
	args := queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}

	// Earlier attempts just fail, for River to retry.
	for _, attempt := range []int{1, 11} {
		err := w.Work(t.Context(), job(args, attempt))
		if err == nil || isCancel(err) {
			t.Fatalf("attempt %d: err = %v, want a plain error so River retries", attempt, err)
		}
		var unavailable *crmclient.UnavailableError
		if !errors.As(err, &unavailable) {
			t.Errorf("attempt %d: err = %v, want the crm's error reachable", attempt, err)
		}
		if got := f.campaign(t, draft.ID); got.Status != domain.StatusApproving {
			t.Fatalf("attempt %d: status = %s, want approving", attempt, got.Status)
		}
	}

	err := w.Work(t.Context(), job(args, 12))

	if !isCancel(err) {
		t.Errorf("last attempt: err = %v, want a cancellation", err)
	}
	got := f.campaign(t, draft.ID)
	if got.Status != domain.StatusFailed || !strings.Contains(got.FailureReason, "after 12 attempts") {
		t.Errorf("campaign = %s with reason %q, want failed after 12 attempts", got.Status, got.FailureReason)
	}
}

// Whatever else the crm says (a rejected token, a bad request) is not the
// marketer's to fix and not a reason to give up at once: the page is retried.
func TestMaterialize_OtherCrmErrorsAreRetried(t *testing.T) {
	f := newFixture(t)
	f.crm.exportErr = func(int, string, *uuid.UUID) error {
		return &crmclient.RequestError{Status: 401, Code: "unauthorized", Detail: "bad token"}
	}
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)

	err := f.worker(t).Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}, 1))

	var rejected *crmclient.RequestError
	if !errors.As(err, &rejected) || isCancel(err) {
		t.Errorf("err = %v, want the crm's error, not a cancellation", err)
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusApproving {
		t.Errorf("status = %s, want approving", got.Status)
	}
}

// Approval validated the copy, so copy that no longer parses was changed
// behind its back; nothing can be rendered, so the campaign fails.
func TestMaterialize_CopyThatDoesNotParseFailsTheCampaign(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 5)
	draft := f.draft(t, 1, draftSpec{smsBody: ptr("Selam {{last_name}}"), emailSubject: ptr(""), emailBody: ptr("")})
	if _, err := f.Pool.Exec(t.Context(), `UPDATE campaigns SET status = 'approving' WHERE id = $1`, draft.ID); err != nil {
		t.Fatal(err)
	}

	err := f.worker(t).Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}, 1))

	if !isCancel(err) {
		t.Errorf("err = %v, want a cancellation", err)
	}
	got := f.campaign(t, draft.ID)
	if got.Status != domain.StatusFailed || !strings.Contains(got.FailureReason, "sms_body") || !strings.Contains(got.FailureReason, "unknown_variable") {
		t.Errorf("campaign = %s with reason %q, want failed, naming sms_body and unknown_variable", got.Status, got.FailureReason)
	}
	if calls := f.crm.exportCalls(); len(calls) != 0 {
		t.Errorf("the crm was called: %+v", calls)
	}
}

// A job for a channel the campaign has no copy for cannot be materialised.
func TestMaterialize_AJobForAChannelTheCampaignDoesNotUseFailsTheCampaign(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)

	err := f.worker(t).Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: email}, 1))

	if !isCancel(err) {
		t.Errorf("err = %v, want a cancellation", err)
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusFailed {
		t.Errorf("status = %s, want failed", got.Status)
	}
}

func TestMaterialize_AJobForAnUnknownCampaignIsCancelled(t *testing.T) {
	f := newFixture(t)

	err := f.worker(t).Work(t.Context(), job(queue.MaterializeArgs{CampaignID: uuid.New(), Channel: sms}, 1))

	if !isCancel(err) || !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want a cancellation wrapping ErrNotFound", err)
	}
}

// The backoff of a failed page: 1 s doubling, capped at 60 s, with equal jitter
// (a floor of half, so a crm that is down is not asked again at once).
func TestWorker_NextRetryBacksOffFromOneSecondToACapOfSixty(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		attempt int
		rand    float64
		want    time.Duration
	}{
		{1, 0, 500 * time.Millisecond},
		{2, 0, time.Second},
		{3, 0, 2 * time.Second},
		{6, 0, 16 * time.Second},
		{7, 0, 30 * time.Second}, // 64 s, capped at 60 s, halved
		{12, 0, 30 * time.Second},
		{1, 0.999, 999*time.Millisecond + 500*time.Microsecond},
		{12, 0.999, 59*time.Second + 970*time.Millisecond},
	}
	for _, tc := range tests {
		w := f.worker(t, func(o *approval.WorkerOptions) { o.Retry = retry.Policy{Rand: func() float64 { return tc.rand }} })

		got := w.NextRetry(job(queue.MaterializeArgs{}, tc.attempt)).Sub(f.Clock.Now())

		if got != tc.want {
			t.Errorf("attempt %d, rand %v: retry in %s, want %s", tc.attempt, tc.rand, got, tc.want)
		}
	}
}

func TestNewWorker_RejectsBadOptions(t *testing.T) {
	f := newFixture(t)
	for name, mutate := range map[string]func(*approval.WorkerOptions){
		"no store":      func(o *approval.WorkerOptions) { o.Store = nil },
		"no jobs":       func(o *approval.WorkerOptions) { o.Jobs = nil },
		"no crm":        func(o *approval.WorkerOptions) { o.CRM = nil },
		"page too big":  func(o *approval.WorkerOptions) { o.PageSize = 1001 },
		"page negative": func(o *approval.WorkerOptions) { o.PageSize = -1 },
		"metrics twice": func(o *approval.WorkerOptions) { o.Registerer = alreadyRegistered(t, f) },
	} {
		o := approval.WorkerOptions{Options: f.options()}
		mutate(&o)

		w, err := approval.NewWorker(o)

		if err == nil || w != nil {
			t.Errorf("%s: got %v, %v; want an error and no worker", name, w, err)
		}
	}
}

// alreadyRegistered is a registry that already holds a worker's metrics.
func alreadyRegistered(t *testing.T, f *fixture) prometheus.Registerer {
	t.Helper()
	reg := prometheus.NewRegistry()
	f.worker(t, func(o *approval.WorkerOptions) { o.Registerer = reg })
	return reg
}

// rendezvous makes concurrent transactions overlap on purpose: each waits, up
// to timeout, in its first send-job insert for the other to get there too.
// Without the campaign row lock both arrive at once, holding the cursor they
// read before the other wrote. With it, the second is still queued on the lock
// and the first gives up waiting after the timeout, so a correct worker pays
// the timeout and a broken one is caught.
type rendezvous struct {
	approval.Inserter
	timeout time.Duration

	mu       sync.Mutex
	arrived  int
	released chan struct{}
}

func newRendezvous(inner approval.Inserter, timeout time.Duration) *rendezvous {
	return &rendezvous{Inserter: inner, timeout: timeout, released: make(chan struct{})}
}

func (r *rendezvous) InsertManyFastTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) (int, error) {
	r.mu.Lock()
	r.arrived++
	if r.arrived == 2 {
		close(r.released)
	}
	r.mu.Unlock()
	select {
	case <-r.released:
	case <-time.After(r.timeout):
	}
	return r.Inserter.InsertManyFastTx(ctx, tx, params)
}

// Acceptance 9: both channels finish their last page at the same moment. Each
// decides "is every channel done?" from the cursor it reads, so without a lock
// on the campaign both can read the other as unfinished and the campaign stays
// approving for ever.
func TestMaterialize_TwoChannelsFinishingTogetherStartSendingExactlyOnce(t *testing.T) {
	f := newFixture(t)
	f.crm.recipients[sms] = recipients(sms, 1, 3)
	f.crm.recipients[email] = recipients(email, 1, 3)
	listener := campaigntest.Listen(t, f.Pool)

	for i := range 20 {
		draft := f.draft(t, uint(i+1), draftSpec{})
		f.approve(t, draft)
		listener.Drain(t) // the approval's own notification
		w := f.worker(t, func(o *approval.WorkerOptions) { o.Jobs = newRendezvous(f.jobs, 150*time.Millisecond) })

		errs := make([]error, 2)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for n, ch := range []domain.Channel{sms, email} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[n] = w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: ch}, 1))
			}()
		}
		close(start)
		wg.Wait()

		for _, err := range errs {
			if err != nil {
				t.Fatalf("round %d: Work: %v", i, err)
			}
		}
		got := f.campaign(t, draft.ID)
		if got.Status != domain.StatusSending || got.MaterializedAt == nil || got.Version != draft.Version+2 {
			t.Fatalf("round %d: campaign = %s, materialized_at %v, version %d; want sending, materialized, version %d",
				i, got.Status, got.MaterializedAt, got.Version, draft.Version+2)
		}
		if diff := cmp.Diff([]string{draft.ID.String()}, listener.Drain(t)); diff != "" {
			t.Fatalf("round %d: notifications, the move to sending exactly once (-want +got):\n%s", i, diff)
		}
		if n := len(f.messages(t, draft.ID)); n != 6 {
			t.Fatalf("round %d: messages = %d, want 6", i, n)
		}
	}
}

// One recipient twice in a page (a crm that repeats itself) is one message and
// one send job: the id is the recipient's, and a second job for it would be a
// second send attempt racing the first.
func TestMaterialize_ARecipientRepeatedInAPageIsWrittenAndQueuedOnce(t *testing.T) {
	f := newFixture(t)
	rs := recipients(sms, 1, 3)
	f.crm.recipients[sms] = append(rs[:2:2], rs[1], rs[2]) // 1, 2, 2, 3: not sorted by id, but a page is a page
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)

	f.runInline(t, f.worker(t))

	if n := len(f.messages(t, draft.ID)); n != 3 {
		t.Errorf("messages = %d, want 3", n)
	}
	if got := f.sendJobsByQueue(t); !cmp.Equal(got, map[string]int{"send_sms": 3}) {
		t.Errorf("send jobs = %v, want 3 on send_sms", got)
	}
}

// failingQueuedStore is a store whose bulk failing of queued messages breaks.
type failingQueuedStore struct{ *store.Store }

func (failingQueuedStore) FailQueuedMessages(context.Context, pgx.Tx, uuid.UUID, string) (int64, error) {
	return 0, errors.New("the bulk update broke")
}

// countingSender is a messaging service that counts the calls it gets.
type countingSender struct {
	mu    sync.Mutex
	calls int
}

func (s *countingSender) Send(context.Context, string, messaging.SendRequest) (providerclient.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return providerclient.Result{ID: "sms_1", Status: "queued"}, nil
}

func (s *countingSender) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type allConsent struct{}

func (allConsent) ConsentedIDs(_ context.Context, _ string, ids []uuid.UUID) ([]uuid.UUID, error) {
	return ids, nil
}

// sendWorker is the real send worker with a provider that counts its calls.
func (f *fixture) sendWorker(t *testing.T, provider *countingSender) *sender.Worker {
	t.Helper()
	consent := sender.NewConsentBatcher(allConsent{}, sender.BatchOptions{}, discardLog(), prometheus.NewRegistry())
	t.Cleanup(consent.Close)
	w, err := sender.NewWorker(sender.Options{
		Store:      f.Store,
		Senders:    map[domain.Channel]sender.Sender{sms: provider, email: provider},
		Consent:    consent,
		Registerer: prometheus.NewRegistry(),
	})
	if err != nil {
		t.Fatalf("sender.NewWorker: %v", err)
	}
	return w
}

// sendJobOf runs the send worker on the send job of message id.
func sendJobOf(t *testing.T, w *sender.Worker, id uuid.UUID, ch domain.Channel) error {
	t.Helper()
	return w.Work(t.Context(), &river.Job[queue.SendArgs]{
		JobRow: &rivertype.JobRow{ID: 1, Kind: "message.send", Attempt: 1, MaxAttempts: 6},
		Args:   queue.SendArgs{MessageID: id, Channel: ch},
	})
}

// pageOneThenFail materialises page 1 of 5 SMS recipients (2 per page) and then
// makes the crm reject the rule on page 2, which fails the campaign.
func (f *fixture) pageOneThenFail(t *testing.T, draft domain.Campaign, mutate ...func(*approval.WorkerOptions)) ([]crmclient.Recipient, error) {
	t.Helper()
	rs := recipients(sms, 1, 5)
	f.crm.recipients[sms] = rs
	f.crm.exportErr = func(call int, _ string, _ *uuid.UUID) error {
		if call >= 2 {
			return &crmclient.InvalidRuleError{Errors: []segment.FieldError{{Path: "conditions[0]", Code: "unknown_field"}}}
		}
		return nil
	}
	w := f.worker(t, append([]func(*approval.WorkerOptions){func(o *approval.WorkerOptions) { o.PageSize = 2 }}, mutate...)...)
	if err := w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}, 1)); err != nil {
		t.Fatalf("page 1: %v", err)
	}
	next := f.riverJobs(t, "campaign.materialize")
	args := materializeArgs(t, next[len(next)-1])
	if args.After == nil {
		t.Fatalf("no page 2 job was queued: %+v", next)
	}
	return rs, w.Work(t.Context(), job(args, 1))
}

// A campaign that failed stops sending: what page 1 queued is failed with it,
// and the send worker, handed one of those jobs, does not call the provider.
func TestMaterialize_AFailedCampaignStopsItsStillQueuedSends(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	f.Clock.Advance(time.Minute)
	now := f.Clock.Now()

	rs, err := f.pageOneThenFail(t, draft)

	if !isCancel(err) {
		t.Fatalf("page 2: err = %v, want a cancellation", err)
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusFailed {
		t.Fatalf("status = %s, want failed", got.Status)
	}
	msgs := f.messages(t, draft.ID)
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want page 1's two", len(msgs))
	}
	for id, m := range msgs {
		if m.State != domain.StateFailed || m.ErrorCode != "campaign_failed" || m.FinishedAt == nil || !m.FinishedAt.Equal(now) {
			t.Errorf("message %s = %s/%q finished %v, want failed/campaign_failed finished at %s", id, m.State, m.ErrorCode, m.FinishedAt, now)
		}
	}

	provider := &countingSender{}
	w := f.sendWorker(t, provider)
	for _, r := range rs[:2] {
		if err := sendJobOf(t, w, domain.MessageID(draft.ID, r.ID, sms), sms); err != nil {
			t.Errorf("send job: %v", err)
		}
	}
	if n := provider.callCount(); n != 0 {
		t.Errorf("the provider was called %d times for messages of a failed campaign", n)
	}
}

// Messages the worker already started cannot be recalled, and nothing else in
// the system is touched.
func TestMaterialize_FailingACampaignLeavesStartedMessagesAndOtherCampaignsAlone(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	other := f.draft(t, 2, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, other)
	// The other campaign is materialising too: its page 1 of 2 is queued.
	f.crm.recipients[sms] = recipients(sms, 100, 3)
	w0 := f.worker(t, func(o *approval.WorkerOptions) { o.PageSize = 2 })
	if err := w0.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: other.ID, Channel: sms}, 1)); err != nil {
		t.Fatal(err)
	}
	otherBefore := f.snapshot(t, other.ID).Messages

	// Page 1 of the failing campaign, one of whose messages is already sending.
	rs := recipients(sms, 1, 5)
	f.crm.recipients[sms] = rs
	f.crm.exportErr = func(call int, _ string, after *uuid.UUID) error {
		if after != nil {
			return &crmclient.InvalidRuleError{Errors: []segment.FieldError{{Path: "conditions[0]", Code: "unknown_field"}}}
		}
		return nil
	}
	w := f.worker(t, func(o *approval.WorkerOptions) { o.PageSize = 2 })
	if err := w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}, 1)); err != nil {
		t.Fatal(err)
	}
	started := domain.MessageID(draft.ID, rs[0].ID, sms)
	if _, err := f.Pool.Exec(t.Context(), `UPDATE messages SET state = 'sending', attempts = 1 WHERE id = $1`, started); err != nil {
		t.Fatal(err)
	}
	afterPage1 := materializeArgs(t, f.riverJobs(t, "campaign.materialize")[len(f.riverJobs(t, "campaign.materialize"))-1])
	if afterPage1.CampaignID != draft.ID || afterPage1.After == nil {
		t.Fatalf("the newest materialise job is %+v, want page 2 of the failing campaign", afterPage1)
	}

	if err := w.Work(t.Context(), job(afterPage1, 1)); !isCancel(err) {
		t.Fatalf("page 2: err = %v, want a cancellation", err)
	}

	msgs := f.messages(t, draft.ID)
	if got := msgs[started]; got.State != domain.StateSending || got.ErrorCode != "" {
		t.Errorf("the started message = %s/%q, want it left sending", got.State, got.ErrorCode)
	}
	if got := msgs[domain.MessageID(draft.ID, rs[1].ID, sms)]; got.State != domain.StateFailed || got.ErrorCode != "campaign_failed" {
		t.Errorf("the queued message = %s/%q, want failed/campaign_failed", got.State, got.ErrorCode)
	}
	if diff := cmp.Diff(otherBefore, f.snapshot(t, other.ID).Messages); diff != "" {
		t.Errorf("another campaign's messages changed (-before +after):\n%s", diff)
	}
	if got := f.campaign(t, other.ID); got.Status != domain.StatusApproving {
		t.Errorf("the other campaign is %s, want approving", got.Status)
	}
}

// The last attempt fails the campaign too, and with it the queued sends.
func TestMaterialize_AnOutageOnTheLastAttemptAlsoStopsTheQueuedSends(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	f.crm.recipients[sms] = recipients(sms, 1, 5)
	f.crm.exportErr = func(call int, _ string, _ *uuid.UUID) error {
		if call >= 2 {
			return &crmclient.UnavailableError{Status: 503}
		}
		return nil
	}
	w := f.worker(t, func(o *approval.WorkerOptions) { o.PageSize = 2 })
	if err := w.Work(t.Context(), job(queue.MaterializeArgs{CampaignID: draft.ID, Channel: sms}, 1)); err != nil {
		t.Fatal(err)
	}
	jobs := f.riverJobs(t, "campaign.materialize")
	page2 := materializeArgs(t, jobs[len(jobs)-1])

	err := w.Work(t.Context(), job(page2, 12))

	if !isCancel(err) {
		t.Fatalf("err = %v, want a cancellation", err)
	}
	if n := f.messageCount(t, draft.ID, sms, domain.StateFailed); n != 2 {
		t.Errorf("failed messages = %d, want page 1's 2", n)
	}
	if n := f.messageCount(t, draft.ID, sms, domain.StateQueued); n != 0 {
		t.Errorf("queued messages = %d, want none", n)
	}
}

// The campaign and its queued messages fail together or not at all: if failing
// the messages breaks, the campaign is still approving and the job is retried.
func TestMaterialize_TheCampaignAndItsQueuedMessagesFailInOneTransaction(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})
	f.approve(t, draft)
	broken := func(o *approval.WorkerOptions) { o.Store = failingQueuedStore{f.Store} }

	_, err := f.pageOneThenFail(t, draft, broken)

	if err == nil || isCancel(err) {
		t.Fatalf("err = %v, want a plain error so River retries", err)
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusApproving || got.FailureReason != "" {
		t.Errorf("campaign = %s with reason %q, want approving: the failure must roll back as a whole", got.Status, got.FailureReason)
	}
	if n := f.messageCount(t, draft.ID, sms, domain.StateQueued); n != 2 {
		t.Errorf("queued messages = %d, want 2", n)
	}
}

// D-024: each recipient is guarded against the copy they will really get. A
// name that breaks the English SMS limit but not the Turkish one fails only for
// an English recipient.
func TestMaterialize_TheRenderGuardUsesTheRecipientsLanguageCopy(t *testing.T) {
	f := newFixture(t)
	f.crm.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 10, Email: 10} // what approval saw: 150+10 and 160, both fit
	longName := strings.Repeat("a", 20)
	rs := recipients(sms, 1, 4)
	rs[0].Language, rs[1].Language, rs[2].Language, rs[3].Language = "tr", "en", "tr", "en"
	rs[0].FirstName, rs[1].FirstName = longName, longName
	f.crm.recipients[sms] = rs
	alt := &domain.AltCopy{Language: "en", SMSBody: padded(150)}
	draft := f.draft(t, 1, draftSpec{smsBody: ptr(padded(130)), emailSubject: ptr(""), emailBody: ptr(""), language: "tr", alt: alt})
	f.approve(t, draft)

	f.runInline(t, f.worker(t))

	msgs := f.messages(t, draft.ID)
	state := func(i int) (domain.MessageState, string) {
		m := msgs[domain.MessageID(draft.ID, rs[i].ID, sms)]
		return m.State, m.ErrorCode
	}
	want := []struct {
		state domain.MessageState
		code  string
	}{
		{domain.StateQueued, ""},                      // tr, long name: 130+20 = 150 fits the tr copy
		{domain.StateFailed, "too_long_after_render"}, // en, long name: 150+20 = 170 breaks the en copy
		{domain.StateQueued, ""},                      // tr, short name
		{domain.StateQueued, ""},                      // en, short name: 150+4 = 154
	}
	for i, w := range want {
		if s, c := state(i); s != w.state || c != w.code {
			t.Errorf("recipient %d (%s) = %s/%q, want %s/%q", i, rs[i].Language, s, c, w.state, w.code)
		}
	}
}
