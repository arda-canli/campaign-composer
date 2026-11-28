package queue_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
)

func TestSendArgs_KindAndQueueFollowTheChannel(t *testing.T) {
	tests := []struct {
		channel   domain.Channel
		wantQueue string
	}{
		{domain.ChannelSMS, "send_sms"},
		{domain.ChannelEmail, "send_email"},
		{"push", river.QueueDefault}, // not a channel: it must not land on a send queue
	}
	for _, tc := range tests {
		args := queue.SendArgs{MessageID: uuid.New(), Channel: tc.channel}

		if args.Kind() != "message.send" {
			t.Errorf("Kind = %q, want message.send", args.Kind())
		}
		if got := args.InsertOpts().Queue; got != tc.wantQueue {
			t.Errorf("%s: queue = %q, want %q", tc.channel, got, tc.wantQueue)
		}
	}
}

func TestSendArgs_AllowsSixAttempts(t *testing.T) {
	// River's default is 25 attempts; the retry design (backend-plan 3.5) is
	// six, so a message the provider keeps failing is given up on after about
	// half a minute of backoff instead of hours.
	got := queue.SendArgs{MessageID: uuid.New(), Channel: domain.ChannelSMS}.InsertOpts().MaxAttempts

	if got != 6 {
		t.Errorf("MaxAttempts = %d, want 6", got)
	}
}

func TestQueueNames(t *testing.T) {
	if queue.QueueSMS != "send_sms" || queue.QueueEmail != "send_email" || queue.QueueDefault != river.QueueDefault {
		t.Errorf("queue names = %q, %q, %q", queue.QueueSMS, queue.QueueEmail, queue.QueueDefault)
	}
}

func TestSendArgs_JSONShape(t *testing.T) {
	id := uuid.MustParse("a5a76d14-da74-51f5-a5a8-674b08b14d50")

	got, err := json.Marshal(queue.SendArgs{MessageID: id, Channel: domain.ChannelSMS})

	if err != nil {
		t.Fatal(err)
	}
	if want := `{"message_id":"a5a76d14-da74-51f5-a5a8-674b08b14d50","channel":"sms"}`; string(got) != want {
		t.Errorf("JSON = %s, want %s", got, want)
	}
}

func TestMaterializeArgs_KindAndUniqueness(t *testing.T) {
	args := queue.MaterializeArgs{CampaignID: uuid.New(), Channel: domain.ChannelSMS}

	if args.Kind() != "campaign.materialize" {
		t.Errorf("Kind = %q, want campaign.materialize", args.Kind())
	}
	opts := args.InsertOpts()
	if !opts.UniqueOpts.ByArgs {
		t.Error("MaterializeArgs must be unique by args")
	}
	if opts.Queue != "" {
		t.Errorf("queue = %q, want the default queue", opts.Queue)
	}
}

func TestMaterializeArgs_AllowsTwelveAttempts(t *testing.T) {
	// A page waits out a CRM outage by retrying with backoff (1 s doubling to
	// 60 s); twelve attempts cover about five minutes, where River's default
	// of 25 would hold a stuck campaign for hours.
	got := queue.MaterializeArgs{CampaignID: uuid.New(), Channel: domain.ChannelSMS}.InsertOpts().MaxAttempts

	if got != 12 {
		t.Errorf("MaxAttempts = %d, want 12", got)
	}
}

func TestMaterializeArgs_JSONShape(t *testing.T) {
	campaign := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	after := uuid.MustParse("01900000-0000-7000-8000-0000000000aa")

	first, err := json.Marshal(queue.MaterializeArgs{CampaignID: campaign, Channel: domain.ChannelEmail})
	if err != nil {
		t.Fatal(err)
	}
	next, err := json.Marshal(queue.MaterializeArgs{CampaignID: campaign, Channel: domain.ChannelEmail, After: &after})
	if err != nil {
		t.Fatal(err)
	}

	if want := `{"campaign_id":"01900000-0000-7000-8000-000000000001","channel":"email"}`; string(first) != want {
		t.Errorf("first page JSON = %s, want %s", first, want)
	}
	if want := `{"campaign_id":"01900000-0000-7000-8000-000000000001","channel":"email","after":"01900000-0000-7000-8000-0000000000aa"}`; string(next) != want {
		t.Errorf("next page JSON = %s, want %s", next, want)
	}
}

// D-023: a send-now campaign's jobs have no schedule id, and the key is
// absent, so their args (and River's unique key over them) are what they were
// before scheduling existed.
func TestMaterializeArgs_ScheduleIDIsOmittedWhenNilAndDistinguishesJobs(t *testing.T) {
	campaignID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	schedule := uuid.MustParse("01900000-0000-7000-8000-0000000000aa")

	now, err := json.Marshal(queue.MaterializeArgs{CampaignID: campaignID, Channel: domain.ChannelSMS})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"campaign_id":"01900000-0000-7000-8000-000000000001","channel":"sms"}`; string(now) != want {
		t.Errorf("send-now JSON = %s, want %s", now, want)
	}
	later, err := json.Marshal(queue.MaterializeArgs{CampaignID: campaignID, Channel: domain.ChannelSMS, ScheduleID: &schedule})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"campaign_id":"01900000-0000-7000-8000-000000000001","channel":"sms","schedule_id":"01900000-0000-7000-8000-0000000000aa"}`; string(later) != want {
		t.Errorf("scheduled JSON = %s, want %s", later, want)
	}
}
