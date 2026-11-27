package main

import (
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/completer"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/reconciler"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// buildWorkers builds everything the worker role works with: one client for
// the crm (audience export, counts and the consent re-check), one for each
// messaging service, the consent batcher that sits between the send jobs and
// the crm, and the job workers: materialise, send, the completion sweep and the
// reconciler.
//
// insert is the insert-only queue client the materialise worker enqueues
// through (see approval.Inserter). The returned batcher serves the send jobs,
// so the caller closes it after the queue has stopped.
func (c appConfig) buildWorkers(rt *service.Runtime, insert approval.Inserter) (*river.Workers, *sender.ConsentBatcher, error) {
	crm, err := crmclient.New(crmclient.Options{BaseURL: c.CRMURL, Token: c.CRMToken})
	if err != nil {
		return nil, nil, fmt.Errorf("crm client: %w", err)
	}
	sms, err := providerclient.New(providerclient.Options{BaseURL: c.SMSServiceURL, Token: c.SMSServiceToken})
	if err != nil {
		return nil, nil, fmt.Errorf("sms service client: %w", err)
	}
	email, err := providerclient.New(providerclient.Options{BaseURL: c.EmailServiceURL, Token: c.EmailServiceToken})
	if err != nil {
		return nil, nil, fmt.Errorf("email service client: %w", err)
	}

	st := store.New(rt.Pool, clock.Real{})
	consent := sender.NewConsentBatcher(crm, sender.BatchOptions{}, rt.Log, rt.Registry)
	// The reconciler asks the same services, through the same clients, that the
	// send jobs sent through.
	workers, err := c.registerWorkers(rt, st, insert, crm, consent, map[domain.Channel]sender.Sender{
		domain.ChannelSMS: sms, domain.ChannelEmail: email,
	}, map[domain.Channel]reconciler.Provider{
		domain.ChannelSMS: sms, domain.ChannelEmail: email,
	})
	if err != nil {
		consent.Close()
		return nil, nil, err
	}
	return workers, consent, nil
}

func (c appConfig) registerWorkers(rt *service.Runtime, st *store.Store, insert approval.Inserter, crm approval.CRM,
	consent *sender.ConsentBatcher, senders map[domain.Channel]sender.Sender, providers map[domain.Channel]reconciler.Provider) (*river.Workers, error) {
	materialize, err := approval.NewWorker(approval.WorkerOptions{
		Options:    approval.Options{Store: st, Jobs: insert, CRM: crm, Log: rt.Log},
		Registerer: rt.Registry,
	})
	if err != nil {
		return nil, fmt.Errorf("materialise worker: %w", err)
	}
	// One pacer for both channels, in Postgres, so the caps hold however many
	// workers run (S1).
	// The pacer times the slot handles it returns and the sender judges them
	// against its own clock (the send-time guard): one clock, or the lateness
	// would be a difference of two unrelated readings.
	clk := clock.Real{}
	po := c.pacerOptions(rt.Pool, rt.Log, rt.Registry)
	po.Clock = clk
	pc, err := pacer.New(po)
	if err != nil {
		return nil, err
	}
	send, err := sender.NewWorker(sender.Options{Store: st, Senders: senders, Consent: consent, Pacer: pc, Clock: clk, Log: rt.Log, Registerer: rt.Registry})
	if err != nil {
		return nil, fmt.Errorf("send worker: %w", err)
	}
	sweep, err := completer.NewWorker(st, rt.Log, rt.Registry)
	if err != nil {
		return nil, fmt.Errorf("completion worker: %w", err)
	}

	reconcile, err := reconciler.NewWorker(reconciler.Options{
		Store: st, Providers: providers, StuckAfter: c.ReconcileStuckAfter, GiveUpAfter: c.ReconcileGiveUpAfter,
		Log: rt.Log, Registerer: rt.Registry,
	})
	if err != nil {
		return nil, fmt.Errorf("reconcile worker: %w", err)
	}

	workers := queue.NewWorkers()
	river.AddWorker(workers, materialize)
	river.AddWorker(workers, send)
	river.AddWorker(workers, sweep)
	river.AddWorker(workers, reconcile)
	return workers, nil
}

// pacerOptions maps the config to the pacer's options. Zero headroom and
// horizon are the pacer's own defaults.
func (c appConfig) pacerOptions(pool *pgxpool.Pool, log *slog.Logger, reg prometheus.Registerer) pacer.Options {
	return pacer.Options{
		Pool: pool,
		RatePerSec: map[domain.Channel]int{
			domain.ChannelSMS: c.SMSRatePerSec, domain.ChannelEmail: c.EmailRatePerSec,
		},
		Headroom:   c.PacerHeadroom,
		Horizon:    c.PacerHorizon,
		Log:        log,
		Registerer: reg,
	}
}
