package queue

import (
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
)

func TestOptions_Defaults(t *testing.T) {
	o := Options{Role: RoleAPI}.withDefaults()

	if o.JobTimeout != 45*time.Second || o.RescueAfter != 60*time.Second {
		t.Errorf("JobTimeout/RescueAfter = %s/%s, want 45s/60s", o.JobTimeout, o.RescueAfter)
	}
}

func TestOptions_ExplicitValuesSurviveDefaulting(t *testing.T) {
	o := Options{JobTimeout: 10 * time.Second, RescueAfter: 20 * time.Second}.withDefaults()

	if o.JobTimeout != 10*time.Second || o.RescueAfter != 20*time.Second {
		t.Errorf("JobTimeout/RescueAfter = %s/%s, want 10s/20s", o.JobTimeout, o.RescueAfter)
	}
}

func TestOptions_DefaultCompletedJobRetentionIsOneMinute(t *testing.T) {
	// River keeps completed jobs for a day. The completion sweep enqueues a job
	// every two seconds, which would leave about 43,000 finished rows a day.
	o := Options{Role: RoleAPI}.withDefaults()

	if o.CompletedJobRetention != time.Minute {
		t.Errorf("CompletedJobRetention = %s, want 1m", o.CompletedJobRetention)
	}
	if got := o.riverConfig(nil).CompletedJobRetentionPeriod; got != time.Minute {
		t.Errorf("River's CompletedJobRetentionPeriod = %s, want 1m", got)
	}
}

func TestOptions_ExplicitRetentionAndPeriodicJobsReachRiversConfig(t *testing.T) {
	periodic := []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(time.Hour), func() (river.JobArgs, *river.InsertOpts) { return noopArgs{}, nil }, nil),
	}
	o := Options{Role: RoleWorker, CompletedJobRetention: 5 * time.Minute, PeriodicJobs: periodic}.withDefaults()

	cfg := o.riverConfig(nil)

	if cfg.CompletedJobRetentionPeriod != 5*time.Minute {
		t.Errorf("CompletedJobRetentionPeriod = %s, want 5m", cfg.CompletedJobRetentionPeriod)
	}
	if len(cfg.PeriodicJobs) != 1 || cfg.PeriodicJobs[0] != periodic[0] {
		t.Errorf("PeriodicJobs = %v, want the one passed in", cfg.PeriodicJobs)
	}
}

func TestOptions_NegativeRetentionIsRejected(t *testing.T) {
	// River reads -1 as "keep completed jobs for ever", which would grow the
	// table without bound.
	o := Options{Role: RoleAPI, CompletedJobRetention: -time.Second}.withDefaults()

	if err := o.validate(); err == nil || !strings.Contains(err.Error(), "CompletedJobRetention") {
		t.Errorf("validate = %v, want an error naming CompletedJobRetention", err)
	}
}
