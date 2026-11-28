package approval_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const marketer = "marketer@example.com"

// Acceptance 1.
func TestApprove_MovesTheDraftToApprovingAndQueuesOneMaterialiseJobPerChannel(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})
	listener := campaigntest.Listen(t, f.Pool)
	f.Clock.Advance(time.Hour)
	approvedAt := f.Clock.Now()

	got, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	both := 75
	wantAudience := &domain.Audience{
		Total: 100, SMS: 80, Email: 90, Both: &both, MaxFirstNameLen: domain.ChannelInts{SMS: 10, Email: 12},
		NonGSMNames: &domain.ChannelInts{SMS: 4, Email: 1},
	}
	want := draft
	want.Status, want.Version, want.UpdatedAt = domain.StatusApproving, draft.Version+1, approvedAt
	want.ApprovedBy, want.ApprovedAt, want.Audience = marketer, &approvedAt, wantAudience
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("returned campaign (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(got, f.campaign(t, draft.ID)); diff != "" {
		t.Errorf("stored campaign differs from the returned one (-returned +stored):\n%s", diff)
	}

	jobs := f.riverJobs(t, "campaign.materialize")
	var channels []domain.Channel
	for _, j := range jobs {
		a := materializeArgs(t, j)
		if a.CampaignID != draft.ID || a.After != nil {
			t.Errorf("job args = %+v, want the first page of campaign %s", a, draft.ID)
		}
		if j.State != "available" || j.Queue != "default" {
			t.Errorf("job %d is %s on queue %s, want available on default", j.ID, j.State, j.Queue)
		}
		channels = append(channels, a.Channel)
	}
	slices.Sort(channels)
	if want := []domain.Channel{domain.ChannelEmail, domain.ChannelSMS}; !slices.Equal(channels, want) {
		t.Errorf("materialise jobs for %v, want %v", channels, want)
	}
	if diff := cmp.Diff([]string{draft.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
	if calls := f.crm.rules; len(calls) != 1 || !cmp.Equal(calls[0], *draft.Rule) {
		t.Errorf("crm was asked to count %v, want the campaign's rule once", calls)
	}
}

// Acceptance 11 (approval half): a campaign with only an SMS body is a campaign
// for one channel, not an invalid one.
func TestApprove_SMSOnlyCampaignQueuesOneJobAndIgnoresTheEmailFields(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	// The email audience is bigger than any name that fits, but the campaign
	// has no email: only SMS counts.
	f.crm.count = crmclient.Count{Total: 50, SMS: 40, Email: 45, MaxFirstNameLen: crmclient.ChannelInts{SMS: 8, Email: 200}}
	draft := f.draft(t, 1, draftSpec{emailSubject: ptr(""), emailBody: ptr("")})

	got, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if got.Status != domain.StatusApproving {
		t.Errorf("status = %s, want approving", got.Status)
	}
	jobs := f.riverJobs(t, "campaign.materialize")
	if len(jobs) != 1 || materializeArgs(t, jobs[0]).Channel != domain.ChannelSMS {
		t.Errorf("materialise jobs = %+v, want exactly one, for sms", jobs)
	}
}

// Each channel is sized with its own audience's longest first name: an SMS that
// fits the people who receive it is not refused because the email audience
// has a longer name. The composer validates the same way, so it never proposes
// copy that approval then refuses.
func TestApprove_AnSMSThatFitsItsOwnAudienceIsApprovedWhateverTheEmailNames(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	// 151 literal characters: 158 with the fallback name, 156 with the SMS
	// audience's longest (5, so the fallback's 7 counts), 163 with the email
	// audience's 12.
	f.crm.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 5, Email: 12}
	draft := f.draft(t, 1, draftSpec{smsBody: ptr(padded(151))})

	got, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if got.Status != domain.StatusApproving {
		t.Errorf("status = %s, want approving", got.Status)
	}
}

func TestApprove_EmailOnlyCampaignQueuesOneEmailJob(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{smsBody: ptr("")})

	if _, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil); err != nil {
		t.Fatalf("Approve: %v", err)
	}

	jobs := f.riverJobs(t, "campaign.materialize")
	if len(jobs) != 1 || materializeArgs(t, jobs[0]).Channel != domain.ChannelEmail {
		t.Errorf("materialise jobs = %+v, want exactly one, for email", jobs)
	}
}

// Acceptance 2: every refusal says what is wrong, and writes nothing.
func TestApprove_Refusals(t *testing.T) {
	type want struct {
		is      error
		invalid func(t *testing.T, ve *approval.ValidationError)
		depends bool
	}
	tests := []struct {
		name  string
		spec  draftSpec
		setup func(f *fixture, c domain.Campaign) (id uuid.UUID, version int)
		want  want
	}{
		{
			name:  "unknown campaign",
			setup: func(*fixture, domain.Campaign) (uuid.UUID, int) { return uuid.New(), 1 },
			want:  want{is: store.ErrNotFound},
		},
		{
			name:  "stale version",
			setup: func(_ *fixture, c domain.Campaign) (uuid.UUID, int) { return c.ID, c.Version + 4 },
			want:  want{is: store.ErrConflict},
		},
		{
			name: "no audience rule",
			spec: draftSpec{noRule: true},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if !strings.Contains(ve.Reason, "rule") {
					t.Errorf("reason = %q, want it to say the rule is missing", ve.Reason)
				}
			}},
		},
		{
			name: "no content on either channel",
			spec: draftSpec{smsBody: ptr(""), emailSubject: ptr(""), emailBody: ptr("  ")},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if !strings.Contains(ve.Reason, "content") {
					t.Errorf("reason = %q, want it to say there is no content", ve.Reason)
				}
			}},
		},
		{
			name: "email with a subject but no body is unfinished, not absent",
			spec: draftSpec{smsBody: ptr(""), emailBody: ptr("")},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if len(ve.Content) != 1 || ve.Content[0].Field != content.FieldEmailBody || ve.Content[0].Code != content.CodeEmpty {
					t.Errorf("content issues = %+v, want one empty email_body", ve.Content)
				}
			}},
		},
		{
			name: "empty audience on every enabled channel",
			setup: func(f *fixture, c domain.Campaign) (uuid.UUID, int) {
				f.crm.count = crmclient.Count{Total: 30, SMS: 0, Email: 0}
				return c.ID, c.Version
			},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if ve.Reason != "audience is empty" {
					t.Errorf("reason = %q, want %q", ve.Reason, "audience is empty")
				}
			}},
		},
		{
			name: "audience only on the channel the campaign does not use",
			spec: draftSpec{emailSubject: ptr(""), emailBody: ptr("")},
			setup: func(f *fixture, c domain.Campaign) (uuid.UUID, int) {
				f.crm.count = crmclient.Count{Total: 30, SMS: 0, Email: 30}
				return c.ID, c.Version
			},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if ve.Reason != "audience is empty" {
					t.Errorf("reason = %q, want %q", ve.Reason, "audience is empty")
				}
			}},
		},
		{
			name: "an SMS that is 161 characters for the longest name",
			// 151 literal characters fit with the fallback name (158), but not
			// with the longest real one (10).
			spec: draftSpec{smsBody: ptr(padded(151))},
			setup: func(f *fixture, c domain.Campaign) (uuid.UUID, int) {
				f.crm.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 10, Email: 10}
				return c.ID, c.Version
			},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if len(ve.Content) != 1 {
					t.Fatalf("content issues = %+v, want exactly one", ve.Content)
				}
				if got := ve.Content[0]; got.Field != content.FieldSMSBody || got.Code != content.CodeTooLongWorstCase || got.Limit != 160 || got.Actual != 161 {
					t.Errorf("issue = %+v, want sms_body too_long_worst_case 161 > 160", got)
				}
			}},
		},
		{
			name: "the email subject is sized with the email audience's longest name",
			// The SMS audience's longest name is 5 and the email audience's is
			// 12: 69 + 1 literal characters and the name is 82 for email.
			spec: draftSpec{emailSubject: ptr(padded(70))},
			setup: func(f *fixture, c domain.Campaign) (uuid.UUID, int) {
				f.crm.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 5, Email: 12}
				return c.ID, c.Version
			},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if len(ve.Content) != 1 {
					t.Fatalf("content issues = %+v, want exactly one", ve.Content)
				}
				if got := ve.Content[0]; got.Field != content.FieldEmailSubject || got.Code != content.CodeTooLongWorstCase || got.Limit != 80 || got.Actual != 82 {
					t.Errorf("issue = %+v, want email_subject too_long_worst_case 82 > 80", got)
				}
			}},
		},
		{
			name: "an unknown variable",
			spec: draftSpec{smsBody: ptr("Selam {{last_name}}")},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if len(ve.Content) != 1 || ve.Content[0].Code != content.CodeUnknownVariable {
					t.Errorf("content issues = %+v, want one unknown_variable", ve.Content)
				}
			}},
		},
		{
			name: "the crm rejects the rule",
			setup: func(f *fixture, c domain.Campaign) (uuid.UUID, int) {
				f.crm.countErr = &crmclient.InvalidRuleError{Errors: []segment.FieldError{{Path: "conditions[0].values[0]", Code: "unknown_value", Message: "no such city"}}}
				return c.ID, c.Version
			},
			want: want{invalid: func(t *testing.T, ve *approval.ValidationError) {
				if len(ve.Rule) != 1 || ve.Rule[0].Path != "conditions[0].values[0]" || ve.Rule[0].Code != "unknown_value" {
					t.Errorf("rule errors = %+v, want the crm's field error", ve.Rule)
				}
			}},
		},
		{
			name: "the crm is unavailable",
			setup: func(f *fixture, c domain.Campaign) (uuid.UUID, int) {
				f.crm.countErr = &crmclient.UnavailableError{Status: 503}
				return c.ID, c.Version
			},
			want: want{depends: true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			svc := f.service(t)
			draft := f.draft(t, 1, tc.spec)
			id, version := draft.ID, draft.Version
			if tc.setup != nil {
				id, version = tc.setup(f, draft)
			}
			listener := campaigntest.Listen(t, f.Pool)

			got, err := svc.Approve(t.Context(), id, marketer, version, nil)

			if err == nil {
				t.Fatalf("Approve succeeded: %+v", got)
			}
			switch {
			case tc.want.is != nil:
				if !errors.Is(err, tc.want.is) {
					t.Errorf("err = %v, want %v", err, tc.want.is)
				}
			case tc.want.invalid != nil:
				var ve *approval.ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("err = %v (%T), want a *ValidationError", err, err)
				}
				tc.want.invalid(t, ve)
			case tc.want.depends:
				var de *approval.DependencyError
				if !errors.As(err, &de) {
					t.Fatalf("err = %v (%T), want a *DependencyError", err, err)
				}
				var unavailable *crmclient.UnavailableError
				if !errors.As(err, &unavailable) {
					t.Errorf("err = %v, want the crm's error reachable through Unwrap", err)
				}
			}

			// Nothing was written.
			after := f.campaign(t, draft.ID)
			if diff := cmp.Diff(draft, after); diff != "" {
				t.Errorf("the campaign changed (-before +after):\n%s", diff)
			}
			if jobs := f.riverJobs(t, ""); len(jobs) != 0 {
				t.Errorf("jobs = %+v, want none", jobs)
			}
			if n := listener.Drain(t); len(n) != 0 {
				t.Errorf("notifications = %v, want none", n)
			}
		})
	}
}

func TestApprove_AnApprovedCampaignIsAConflict(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})
	if _, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil); err != nil {
		t.Fatal(err)
	}

	_, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second approve: err = %v, want ErrConflict", err)
	}
	if jobs := f.riverJobs(t, "campaign.materialize"); len(jobs) != 2 {
		t.Errorf("jobs = %d, want the first approval's two and no more", len(jobs))
	}
}

// What was counted and validated is the draft at one version. If the marketer
// edits it while the audience is being counted, approving the new text on the
// old numbers would skip the check this whole step exists for.
func TestApprove_ADraftEditedWhileCountingIsRefused(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})
	f.crm.onCount = func() {
		_, err := f.Store.UpdateDraft(t.Context(), draft.ID, draft.Version, domain.Draft{
			Name: draft.Name, Rule: draft.Rule, RuleDescription: draft.RuleDescription,
			SMSBody: padded(155), EmailSubject: draft.EmailSubject, EmailBody: draft.EmailBody,
		})
		if err != nil {
			t.Errorf("concurrent edit: %v", err)
		}
	}

	_, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	got := f.campaign(t, draft.ID)
	if got.Status != domain.StatusDraft || got.SMSBody != padded(155) {
		t.Errorf("campaign = %s with sms %.20q, want the edited draft, still a draft", got.Status, got.SMSBody)
	}
	if jobs := f.riverJobs(t, ""); len(jobs) != 0 {
		t.Errorf("jobs = %+v, want none", jobs)
	}
}

func TestApprove_NeedsAnApprover(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})

	_, err := svc.Approve(t.Context(), draft.ID, "  ", draft.Version, nil)

	if err == nil {
		t.Fatal("approved without saying who approved")
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusDraft {
		t.Errorf("status = %s, want draft", got.Status)
	}
}

func TestApprove_DoesNotLogTheApprover(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})

	if _, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil); err != nil {
		t.Fatal(err)
	}

	if logs := f.logs.String(); strings.Contains(logs, marketer) || !strings.Contains(logs, draft.ID.String()) {
		t.Errorf("logs should name the campaign and never the approver's address:\n%s", logs)
	}
}

// Acceptance 3.
func TestApprove_ConcurrentApprovalsExactlyOneWins(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})

	const approvers = 5
	errs := make([]error, approvers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range approvers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)
		}()
	}
	close(start)
	wg.Wait()

	var won, conflicts int
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, store.ErrConflict):
			conflicts++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if won != 1 || conflicts != approvers-1 {
		t.Errorf("won = %d, conflicts = %d; want 1 and %d", won, conflicts, approvers-1)
	}
	if jobs := f.riverJobs(t, "campaign.materialize"); len(jobs) != 2 {
		t.Errorf("materialise jobs = %d, want exactly one set of two", len(jobs))
	}
	if got := f.campaign(t, draft.ID); got.Version != draft.Version+1 {
		t.Errorf("version = %d, want it bumped once to %d", got.Version, draft.Version+1)
	}
}

func TestNewService_RequiresItsDependencies(t *testing.T) {
	f := newFixture(t)
	for name, mutate := range map[string]func(*approval.Options){
		"store": func(o *approval.Options) { o.Store = nil },
		"jobs":  func(o *approval.Options) { o.Jobs = nil },
		"crm":   func(o *approval.Options) { o.CRM = nil },
	} {
		o := f.options()
		mutate(&o)

		svc, err := approval.NewService(o)

		if err == nil || svc != nil {
			t.Errorf("without %s: got %v, %v; want an error and no service", name, svc, err)
		}
	}
}

// Row 4 (approval half): while Claude composes the draft, approving it would
// send a version the marketer has not seen, so the approval is refused as a
// conflict that says why.
func TestApprove_RefusesAWhileAComposeRunHoldsTheDraft(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})
	if err := f.Store.AcquireComposeLease(t.Context(), draft.ID, uuid.New(), f.Clock.Now().Add(45*time.Second)); err != nil {
		t.Fatal(err)
	}

	_, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

	var le *store.LeaseError
	if !errors.As(err, &le) || le.Reason != store.LeaseComposing {
		t.Fatalf("err = %v, want a *store.LeaseError with reason %q", err, store.LeaseComposing)
	}
	if !errors.Is(err, store.ErrConflict) {
		t.Errorf("err = %v, want it to be an ErrConflict so the API answers 409", err)
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusDraft || got.Version != draft.Version {
		t.Errorf("campaign = %s at version %d, want the untouched draft at %d", got.Status, got.Version, draft.Version)
	}
	if jobs := f.riverJobs(t, ""); len(jobs) != 0 {
		t.Errorf("jobs = %+v, want none", jobs)
	}
}

// A run that begins while the audience is being counted is caught too: the
// decision is made under the row lock, not on the early read.
func TestApprove_RefusesAComposeRunThatBeganWhileCounting(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})
	f.crm.onCount = func() {
		if err := f.Store.AcquireComposeLease(t.Context(), draft.ID, uuid.New(), f.Clock.Now().Add(45*time.Second)); err != nil {
			t.Errorf("a run beginning meanwhile: %v", err)
		}
	}

	_, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

	var le *store.LeaseError
	if !errors.As(err, &le) || le.Reason != store.LeaseComposing {
		t.Fatalf("err = %v, want a *store.LeaseError with reason %q", err, store.LeaseComposing)
	}
	if got := f.campaign(t, draft.ID); got.Status != domain.StatusDraft {
		t.Errorf("campaign = %s, want it still a draft", got.Status)
	}
}

// The lease is live up to and including its deadline, as everywhere else; a
// lapsed one (a crashed run) must not block the marketer for ever.
func TestApprove_ALapsedComposeLeaseDoesNotBlock(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{})
	until := f.Clock.Now().Add(45 * time.Second)
	if err := f.Store.AcquireComposeLease(t.Context(), draft.ID, uuid.New(), until); err != nil {
		t.Fatal(err)
	}

	f.Clock.Set(until)
	_, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)
	var le *store.LeaseError
	if !errors.As(err, &le) {
		t.Fatalf("at the deadline: err = %v, want the lease to still hold", err)
	}

	f.Clock.Set(until.Add(time.Nanosecond))
	if _, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil); err != nil {
		t.Fatalf("a nanosecond after the deadline: %v", err)
	}
}

// A first compose run starts from a draft with no rule and no copy. Telling
// the marketer who presses approve meanwhile that "the campaign has no
// audience rule" would be wrong: Claude is writing it. The refusal that says so
// takes priority over the validation of the half-empty draft.
func TestApprove_AnEmptyDraftBeingComposedIsAConflictNotAValidationError(t *testing.T) {
	f := newFixture(t)
	svc := f.service(t)
	draft := f.draft(t, 1, draftSpec{noRule: true, smsBody: ptr(""), emailSubject: ptr(""), emailBody: ptr("")})
	if err := f.Store.AcquireComposeLease(t.Context(), draft.ID, uuid.New(), f.Clock.Now().Add(45*time.Second)); err != nil {
		t.Fatal(err)
	}

	_, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

	var le *store.LeaseError
	if !errors.As(err, &le) || le.Reason != store.LeaseComposing {
		t.Fatalf("err = %v, want a *store.LeaseError with reason %q (not a ValidationError)", err, store.LeaseComposing)
	}
	if calls := f.crm.rules; len(calls) != 0 {
		t.Errorf("the crm was asked to count %d times for a draft that is being written", len(calls))
	}
}

// The audience that is stored is the one that was counted at approval, names
// with letters outside GSM-7 included; a CRM that does not report them leaves
// them unknown (null) and does not turn them into zeros.
func TestApprove_StoresTheNonGSMNamesAsCounted(t *testing.T) {
	for _, tt := range []struct {
		name string
		got  *crmclient.ChannelInts
		want *domain.ChannelInts
	}{
		{"counted", &crmclient.ChannelInts{SMS: 7, Email: 0}, &domain.ChannelInts{SMS: 7}},
		{"unknown", nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.count.NonGSMNames = tt.got
			svc := f.service(t)
			draft := f.draft(t, 1, draftSpec{})

			got, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

			if err != nil {
				t.Fatalf("Approve: %v", err)
			}
			if diff := cmp.Diff(tt.want, got.Audience.NonGSMNames); diff != "" {
				t.Errorf("returned audience.NonGSMNames (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.want, f.campaign(t, draft.ID).Audience.NonGSMNames); diff != "" {
				t.Errorf("stored audience.NonGSMNames (-want +got):\n%s", diff)
			}
		})
	}
}

// The audience that is stored is the one counted at approval, languages
// included; a CRM that does not report them leaves them unknown (null).
func TestApprove_StoresTheLanguagesAsCounted(t *testing.T) {
	for _, tt := range []struct {
		name string
		got  []crmclient.LanguageCount
		want []domain.LanguageCount
	}{
		{"counted", []crmclient.LanguageCount{{Language: "tr", Total: 80, SMS: 70, Email: 60}, {Language: "en", Total: 20, SMS: 10, Email: 30}},
			[]domain.LanguageCount{{Language: "tr", Total: 80, SMS: 70, Email: 60}, {Language: "en", Total: 20, SMS: 10, Email: 30}}},
		{"unknown", nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.count.Languages = tt.got
			svc := f.service(t)
			draft := f.draft(t, 1, draftSpec{})

			got, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

			if err != nil {
				t.Fatalf("Approve: %v", err)
			}
			if diff := cmp.Diff(tt.want, got.Audience.Languages); diff != "" {
				t.Errorf("returned audience.Languages (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.want, f.campaign(t, draft.ID).Audience.Languages); diff != "" {
				t.Errorf("stored audience.Languages (-want +got):\n%s", diff)
			}
		})
	}
}

// D-024: the alternate copy is validated at approval like the primary, against
// the same fresh count; a language nobody wrote for is only a warning, so it
// never blocks.
func TestApprove_AltCopy(t *testing.T) {
	enSMS := "Hi {{first_name}}, your cart misses you: 30% off!"
	enSubject := "{{first_name}}, 30% off your cart"
	enBody := "Hello {{first_name}},\n\n30% off the items in your cart."
	goodAlt := &domain.AltCopy{Language: "en", SMSBody: enSMS, EmailSubject: enSubject, EmailBody: enBody}

	t.Run("a valid alternate approves", func(t *testing.T) {
		f := newFixture(t)
		svc := f.service(t)
		d := f.draft(t, 1, draftSpec{language: "tr", alt: goodAlt})
		if _, err := svc.Approve(t.Context(), d.ID, marketer, d.Version, nil); err != nil {
			t.Fatalf("Approve: %v", err)
		}
	})

	t.Run("an alternate SMS too long for the longest name is refused on its own field", func(t *testing.T) {
		f := newFixture(t)
		f.crm.count.MaxFirstNameLen = crmclient.ChannelInts{SMS: 20, Email: 5}
		svc := f.service(t)
		alt := *goodAlt
		alt.SMSBody = strings.Repeat("a", 145) + "{{first_name}}" // 165 with a 20-letter name
		d := f.draft(t, 1, draftSpec{language: "tr", alt: &alt})

		_, err := svc.Approve(t.Context(), d.ID, marketer, d.Version, nil)

		var ve *approval.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("Approve error = %v, want a ValidationError", err)
		}
		var keys []string
		for _, i := range ve.Content {
			keys = append(keys, i.Field+" "+i.Code)
		}
		if diff := cmp.Diff([]string{"alt_sms_body too_long_worst_case"}, keys); diff != "" {
			t.Errorf("issues (-want +got):\n%s", diff)
		}
		if got := f.campaign(t, d.ID).Status; got != domain.StatusDraft {
			t.Errorf("status = %s, want draft", got)
		}
	})

	t.Run("an alternate with an unknown variable is refused", func(t *testing.T) {
		f := newFixture(t)
		svc := f.service(t)
		alt := *goodAlt
		alt.EmailBody = "Hello {{nope}}"
		d := f.draft(t, 1, draftSpec{language: "tr", alt: &alt})
		_, err := svc.Approve(t.Context(), d.ID, marketer, d.Version, nil)
		var ve *approval.ValidationError
		if !errors.As(err, &ve) || len(ve.Content) != 1 || ve.Content[0].Field != "alt_email_body" || ve.Content[0].Code != content.CodeUnknownVariable {
			t.Fatalf("err = %v (content %+v), want one alt_email_body unknown_variable", err, ve)
		}
	})

	t.Run("a language with no copy does not block", func(t *testing.T) {
		f := newFixture(t)
		f.crm.count.Languages = []crmclient.LanguageCount{{Language: "tr", Total: 80, SMS: 70, Email: 60}, {Language: "en", Total: 20, SMS: 10, Email: 30}}
		svc := f.service(t)
		d := f.draft(t, 1, draftSpec{language: "tr"}) // no alternate
		if _, err := svc.Approve(t.Context(), d.ID, marketer, d.Version, nil); err != nil {
			t.Fatalf("Approve: %v", err)
		}
	})
}
