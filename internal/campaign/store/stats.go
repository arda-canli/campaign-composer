package store

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// Reason is how many messages ended in a state with one error code. Code is ""
// for a message that ended without one.
type Reason struct {
	State domain.MessageState
	Code  string
	Count int
}

// AttemptCount is how many messages used exactly Attempts provider attempts.
type AttemptCount struct {
	Attempts int
	Count    int
}

// Latency is the distribution of one interval over N messages, in whole
// milliseconds. The percentiles and the maximum are nil when N is 0.
type Latency struct {
	N             int
	P50, P95, Max *int64
}

// RatePoint is the number of messages accepted in the bucket that starts at T.
type RatePoint struct {
	T time.Time
	N int
}

// Rate is the acceptance rate over time: Series holds one point per bucket of
// BucketSeconds from the first acceptance to the last, empty buckets included,
// so that a chart's x-axis is true time. PeakPerSecond is the most messages
// accepted in one calendar second, whatever the buckets are.
type Rate struct {
	BucketSeconds int
	PeakPerSecond int
	Series        []RatePoint
}

// RetriesByCause counts the provider attempts that did not settle their message
// because another attempt followed, by what went wrong with them. Replays are
// counted apart: a replay is a success (the service had already accepted the
// key), and it is how a lost acknowledgement ends.
type RetriesByCause struct {
	RateLimited, Unavailable, Timeout, Network, Replays int
}

// Reports counts the delivery reports received for a channel's messages: the
// ones that moved a message (Applied) and the ones that arrived after it had
// finished (Stale).
type Reports struct{ Applied, Stale int }

// Timing is when a channel's run started and ended, for the time to drain. A
// value is nil until it has happened.
type Timing struct {
	// FirstQueued is when the first message was queued; FirstAccepted and
	// LastAccepted bound the acceptances; LastFinished is the last time a
	// message reached a final state.
	FirstQueued, FirstAccepted, LastAccepted, LastFinished *time.Time
}

// LanguageStats is one language's share of a channel's messages by state.
// Language "" is the messages with no recorded language.
type LanguageStats struct {
	Language string
	Total    int
	// States has every message state, zero when empty.
	States map[domain.MessageState]int
}

// ChannelStats is how one channel's run went.
type ChannelStats struct {
	Total int
	// States has every message state, zero when empty.
	States map[domain.MessageState]int
	// Reasons are the failed, undelivered and skipped messages by (state,
	// code), the most frequent first.
	Reasons []Reason
	// Attempts counts the messages that used at least one attempt, by how many
	// they used; Retries is the attempts beyond each message's first.
	Attempts []AttemptCount
	Retries  int
	// QueueToAccept is the time from queued to accepted by the provider, over
	// the messages that were accepted; AcceptToDelivered the time from accepted
	// to the delivery report, over the delivered ones.
	QueueToAccept, AcceptToDelivered Latency
	Rate                             Rate
	// RetriesByCause, Reports and Timing are the attempt record (D-020), the
	// delivery reports and the run's own clock.
	RetriesByCause RetriesByCause
	Reports        Reports
	Timing         Timing
	// Languages splits the channel by the recipient's language (D-024), in
	// language order; the splits add up to Total and States.
	Languages []LanguageStats
}

// People counts customers, not messages: a person with an SMS and an email is
// one. Sent is those with at least one message a provider accepted (accepted,
// delivered or undelivered, the same "sent" the screens use); Delivered those
// with at least one delivered message.
type People struct{ Targeted, Sent, Delivered int }

// CampaignStats is how a campaign's run went, per channel that has messages.
// A channel with none is absent.
type CampaignStats struct {
	Channels map[domain.Channel]*ChannelStats
	People   People
}

const (
	// maxSeriesPoints bounds Rate.Series, so a day-long run is as cheap to
	// send and to draw as a minute-long one.
	maxSeriesPoints = 900
	// bucketEpoch aligns the buckets to the Unix epoch: a width that divides a
	// minute then starts on the same instants whichever campaign is asked, and
	// two reads of one run show the same buckets.
	bucketEpoch = `TIMESTAMPTZ '1970-01-01 00:00:00+00'`
)

// bucketLadder is the widths tried in turn, in seconds. Past a minute the width
// grows in whole minutes (see bucketWidth).
var bucketLadder = []int64{1, 2, 5, 10, 30, 60}

// The stats are seven statements of one read-only snapshot (see CampaignStats):
// five passes over the campaign's messages (how many are in which state with
// which code and attempts; the latencies, the span of the acceptances and the
// run's timing; the acceptances per bucket; the busiest second; and the people
// reached), and two
// over what hangs off them, the attempts and the delivery reports.
const (
	statsGroupsSQL = `
	SELECT channel, state, error_code, attempts, count(*)
	  FROM messages
	 WHERE campaign_id = $1
	 GROUP BY channel, state, error_code, attempts`

	// The language split reads the same snapshot as everything else, in a query
	// of its own: grouping the main query by language too would multiply its
	// rows for every reader of it.
	statsLanguagesSQL = `
	SELECT channel, COALESCE(language, ''), state, count(*)
	  FROM messages
	 WHERE campaign_id = $1
	 GROUP BY channel, language, state`

	// A negative interval (a provider whose clock is behind ours) is read as no
	// wait: percentiles of negative durations would only mislead. q and d are
	// NULL where the message has not got that far, and aggregates skip NULLs, so
	// count(q) and count(d) are the number of messages each interval is over.
	// The CASEs are needed: GREATEST ignores a NULL argument, so GREATEST(0,
	// NULL) is 0 and would count every message that was never accepted as
	// instant.
	//
	// Both percentiles of an interval come from one array-valued aggregate, which
	// sorts the values once; two separate ones sort them twice, and the sorts are
	// what the statement costs (measured at 100,000 messages: 350 ms with four,
	// half of it saved with two).
	statsLatencySQL = `
	SELECT channel,
	       count(q), percentile_cont(ARRAY[0.5, 0.95]) WITHIN GROUP (ORDER BY q), max(q),
	       count(d), percentile_cont(ARRAY[0.5, 0.95]) WITHIN GROUP (ORDER BY d), max(d),
	       min(accepted_at), max(accepted_at), min(queued_at), max(finished_at)
	  FROM (SELECT channel, queued_at, accepted_at, finished_at,
	               CASE WHEN accepted_at IS NOT NULL
	                    THEN GREATEST(0, date_part('epoch', accepted_at - queued_at) * 1000) END AS q,
	               CASE WHEN state = 'delivered' AND accepted_at IS NOT NULL AND finished_at IS NOT NULL
	                    THEN GREATEST(0, date_part('epoch', finished_at - accepted_at) * 1000) END AS d
	          FROM messages
	         WHERE campaign_id = $1) m
	 GROUP BY channel`

	// date_bin on whole microseconds keeps a boundary exact where a division of
	// epoch seconds as floating point would not.
	statsSeriesSQL = `
	SELECT channel,
	       date_bin(make_interval(secs => CASE channel WHEN 'sms' THEN $2::float8 ELSE $3::float8 END), accepted_at, ` + bucketEpoch + `) AS bucket,
	       count(*)
	  FROM messages
	 WHERE campaign_id = $1 AND accepted_at IS NOT NULL
	 GROUP BY channel, bucket`

	// A retry is an attempt that another attempt of the same message followed:
	// the last attempt settles the message (accepted, replayed, rejected, or the
	// one that gave up) and an attempt whose retry has not happened yet is still
	// to be counted when it does. Counting the attempts that have a later one is
	// what makes the causes add up to the messages' attempts beyond the first
	// (ChannelStats.Retries), whatever the cause. The later attempt is a point
	// lookup on the primary key (message_id, attempt). A replay is a success, and
	// is counted wherever it is.
	statsAttemptsSQL = `
	SELECT a.channel, a.outcome, count(*)
	  FROM message_attempts a
	 WHERE a.campaign_id = $1
	   AND a.outcome IN ('replayed', 'rate_limited', 'unavailable', 'timeout', 'network')
	   AND (a.outcome = 'replayed'
	        OR EXISTS (SELECT 1 FROM message_attempts later WHERE later.message_id = a.message_id AND later.attempt > a.attempt))
	 GROUP BY a.channel, a.outcome`

	// Delivery reports carry no campaign, only the message they are about, so
	// they are reached through the campaign's messages. delivery_events has an
	// index on message_id for exactly this join.
	statsReportsSQL = `
	SELECT m.channel, e.outcome, count(*)
	  FROM messages m
	  JOIN delivery_events e ON e.message_id = m.id
	 WHERE m.campaign_id = $1
	 GROUP BY m.channel, e.outcome`

	// People, not messages: a customer with two channels is one. The same
	// states as the screens' "sent" (a provider accepted the message).
	statsPeopleSQL = `
	SELECT count(DISTINCT customer_id),
	       count(DISTINCT customer_id) FILTER (WHERE state IN ('accepted', 'delivered', 'undelivered')),
	       count(DISTINCT customer_id) FILTER (WHERE state = 'delivered')
	  FROM messages
	 WHERE campaign_id = $1`

	statsPeakSQL = `
	SELECT channel, max(n)
	  FROM (SELECT channel, count(*) AS n
	          FROM messages
	         WHERE campaign_id = $1 AND accepted_at IS NOT NULL
	         GROUP BY channel, date_bin(INTERVAL '1 second', accepted_at, ` + bucketEpoch + `)) per_second
	 GROUP BY channel`
)

// CampaignStats reads how a campaign's run went, per channel that has messages.
// All the statements run in one read-only, repeatable-read transaction, so the
// totals, the latencies and the series describe the same instant even while
// the campaign is being written. An unknown campaign has no channels.
func (s *Store) CampaignStats(ctx context.Context, campaignID uuid.UUID) (CampaignStats, error) {
	out, err := s.campaignStats(ctx, campaignID)
	if err != nil {
		return CampaignStats{}, fmt.Errorf("campaign stats of %s: %w", campaignID, err)
	}
	return out, nil
}

func (s *Store) campaignStats(ctx context.Context, campaignID uuid.UUID) (CampaignStats, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return CampaignStats{}, fmt.Errorf("begin: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(ctx)
	}()

	stats := CampaignStats{Channels: map[domain.Channel]*ChannelStats{}}
	if err := readGroups(ctx, tx, campaignID, stats.Channels); err != nil {
		return CampaignStats{}, err
	}
	if len(stats.Channels) == 0 {
		return stats, nil
	}
	if err := readLanguages(ctx, tx, campaignID, stats.Channels); err != nil {
		return CampaignStats{}, err
	}
	spans, err := readLatencies(ctx, tx, campaignID, stats.Channels)
	if err != nil {
		return CampaignStats{}, err
	}
	if err := readRate(ctx, tx, campaignID, stats.Channels, spans); err != nil {
		return CampaignStats{}, err
	}
	if err := readRetries(ctx, tx, campaignID, stats.Channels); err != nil {
		return CampaignStats{}, err
	}
	if err := readReports(ctx, tx, campaignID, stats.Channels); err != nil {
		return CampaignStats{}, err
	}
	if err := tx.QueryRow(ctx, statsPeopleSQL, campaignID).Scan(&stats.People.Targeted, &stats.People.Sent, &stats.People.Delivered); err != nil {
		return CampaignStats{}, fmt.Errorf("count people: %w", err)
	}
	return stats, nil
}

// readGroups fills the totals, states, reasons and attempts of every channel
// that has messages.
func readGroups(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID, channels map[domain.Channel]*ChannelStats) error {
	rows, err := tx.Query(ctx, statsGroupsSQL, campaignID)
	if err != nil {
		return fmt.Errorf("count messages: %w", err)
	}
	defer rows.Close()

	type reasonKey struct {
		channel domain.Channel
		state   domain.MessageState
		code    string
	}
	type attemptKey struct {
		channel  domain.Channel
		attempts int
	}
	reasons := map[reasonKey]int{}
	attempts := map[attemptKey]int{}
	for rows.Next() {
		var channel, state string
		var code *string
		var tries, n int
		if err := rows.Scan(&channel, &state, &code, &tries, &n); err != nil {
			return fmt.Errorf("count messages: %w", err)
		}
		ch := domain.Channel(channel)
		cs := channels[ch]
		if cs == nil {
			cs = &ChannelStats{States: make(map[domain.MessageState]int, len(domain.AllMessageStates()))}
			for _, st := range domain.AllMessageStates() {
				cs.States[st] = 0
			}
			channels[ch] = cs
		}
		st := domain.MessageState(state)
		cs.Total += n
		cs.States[st] += n
		if st == domain.StateFailed || st == domain.StateUndelivered || st == domain.StateSkipped {
			reasons[reasonKey{ch, st, orEmpty(code)}] += n
		}
		if tries >= 1 {
			attempts[attemptKey{ch, tries}] += n
			cs.Retries += (tries - 1) * n
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("count messages: %w", err)
	}

	for k, n := range reasons {
		channels[k.channel].Reasons = append(channels[k.channel].Reasons, Reason{State: k.state, Code: k.code, Count: n})
	}
	for k, n := range attempts {
		channels[k.channel].Attempts = append(channels[k.channel].Attempts, AttemptCount{Attempts: k.attempts, Count: n})
	}
	for _, cs := range channels {
		// Most frequent first; the code and then the state only make the order
		// total, so a read always lists equal counts the same way.
		slices.SortFunc(cs.Reasons, func(a, b Reason) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Code, b.Code), cmp.Compare(a.State, b.State))
		})
		slices.SortFunc(cs.Attempts, func(a, b AttemptCount) int { return cmp.Compare(a.Attempts, b.Attempts) })
	}
	return nil
}

// readLanguages fills each channel's split by recipient language and state.
func readLanguages(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID, channels map[domain.Channel]*ChannelStats) error {
	rows, err := tx.Query(ctx, statsLanguagesSQL, campaignID)
	if err != nil {
		return fmt.Errorf("count messages by language: %w", err)
	}
	defer rows.Close()

	type key struct {
		channel  domain.Channel
		language string
	}
	byKey := map[key]*LanguageStats{}
	for rows.Next() {
		var channel, language, state string
		var n int
		if err := rows.Scan(&channel, &language, &state, &n); err != nil {
			return fmt.Errorf("count messages by language: %w", err)
		}
		k := key{domain.Channel(channel), language}
		ls := byKey[k]
		if ls == nil {
			ls = &LanguageStats{Language: language, States: make(map[domain.MessageState]int, len(domain.AllMessageStates()))}
			for _, st := range domain.AllMessageStates() {
				ls.States[st] = 0
			}
			byKey[k] = ls
		}
		ls.Total += n
		ls.States[domain.MessageState(state)] += n
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("count messages by language: %w", err)
	}
	for k, ls := range byKey {
		// A channel read here but not by readGroups cannot happen in one
		// snapshot; skipping it keeps a bug from becoming a nil dereference.
		if cs := channels[k.channel]; cs != nil {
			cs.Languages = append(cs.Languages, *ls)
		}
	}
	for _, cs := range channels {
		slices.SortFunc(cs.Languages, func(a, b LanguageStats) int { return cmp.Compare(a.Language, b.Language) })
	}
	return nil
}

// span is the first and last moment a channel's messages were accepted.
type span struct{ first, last time.Time }

// readLatencies fills the two latencies of every channel and returns the span
// of its acceptances, which decides the series' bucket width.
func readLatencies(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID, channels map[domain.Channel]*ChannelStats) (map[domain.Channel]span, error) {
	rows, err := tx.Query(ctx, statsLatencySQL, campaignID)
	if err != nil {
		return nil, fmt.Errorf("measure latencies: %w", err)
	}
	defer rows.Close()

	spans := map[domain.Channel]span{}
	for rows.Next() {
		var channel string
		var qn, dn int
		var qpct, dpct []float64 // [p50, p95]; NULL (nil) when the interval is over no message
		var qmax, dmax *float64
		var first, last, queued, finished *time.Time
		if err := rows.Scan(&channel, &qn, &qpct, &qmax, &dn, &dpct, &dmax, &first, &last, &queued, &finished); err != nil {
			return nil, fmt.Errorf("measure latencies: %w", err)
		}
		cs := channels[domain.Channel(channel)]
		if cs == nil {
			continue
		}
		cs.QueueToAccept = latency(qn, qpct, qmax)
		cs.AcceptToDelivered = latency(dn, dpct, dmax)
		cs.Timing = Timing{FirstQueued: utcPtr(queued), FirstAccepted: utcPtr(first), LastAccepted: utcPtr(last), LastFinished: utcPtr(finished)}
		if first != nil && last != nil {
			spans[domain.Channel(channel)] = span{first.UTC(), last.UTC()}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("measure latencies: %w", err)
	}
	return spans, nil
}

// latency rounds to whole milliseconds; with no messages there is nothing to
// report, which is nil rather than a zero that would read as "instant".
func latency(n int, percentiles []float64, maxMS *float64) Latency {
	if n == 0 || len(percentiles) != 2 || maxMS == nil {
		return Latency{}
	}
	round := func(v float64) *int64 {
		r := int64(math.Round(v))
		return &r
	}
	return Latency{N: n, P50: round(percentiles[0]), P95: round(percentiles[1]), Max: round(*maxMS)}
}

// bucketWidth is the narrowest width, in seconds, at which the acceptances from
// first to last fit in at most maxSeriesPoints buckets aligned to the epoch.
// Past a minute it grows in whole minutes, which only a run of many hours
// needs.
func bucketWidth(first, last time.Time) int64 {
	points := func(w int64) int64 { return last.Unix()/w - first.Unix()/w + 1 }
	for _, w := range bucketLadder {
		if points(w) <= maxSeriesPoints {
			return w
		}
	}
	for w := int64(120); ; w += 60 {
		if points(w) <= maxSeriesPoints {
			return w
		}
	}
}

// readRate fills the rate of every channel that has acceptances.
func readRate(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID, channels map[domain.Channel]*ChannelStats, spans map[domain.Channel]span) error {
	widths := map[domain.Channel]int64{}
	for ch, cs := range channels {
		cs.Rate = Rate{BucketSeconds: 1}
		if sp, ok := spans[ch]; ok {
			widths[ch] = bucketWidth(sp.first, sp.last)
			cs.Rate.BucketSeconds = int(widths[ch])
		}
	}
	if len(widths) == 0 {
		return nil
	}

	counts := map[domain.Channel]map[int64]int{}
	rows, err := tx.Query(ctx, statsSeriesSQL, campaignID, float64(widths[domain.ChannelSMS]), float64(widths[domain.ChannelEmail]))
	if err != nil {
		return fmt.Errorf("bucket acceptances: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var channel string
		var bucket time.Time
		var n int
		if err := rows.Scan(&channel, &bucket, &n); err != nil {
			return fmt.Errorf("bucket acceptances: %w", err)
		}
		ch := domain.Channel(channel)
		if counts[ch] == nil {
			counts[ch] = map[int64]int{}
		}
		counts[ch][bucket.Unix()] = n
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("bucket acceptances: %w", err)
	}
	rows.Close()

	for ch, w := range widths {
		sp := spans[ch]
		start, end := sp.first.Unix()/w*w, sp.last.Unix()/w*w
		series := make([]RatePoint, 0, (end-start)/w+1)
		for t := start; t <= end; t += w {
			series = append(series, RatePoint{T: time.Unix(t, 0).UTC(), N: counts[ch][t]})
		}
		channels[ch].Rate.Series = series
	}

	peaks, err := tx.Query(ctx, statsPeakSQL, campaignID)
	if err != nil {
		return fmt.Errorf("find the busiest second: %w", err)
	}
	defer peaks.Close()
	for peaks.Next() {
		var channel string
		var peak int
		if err := peaks.Scan(&channel, &peak); err != nil {
			return fmt.Errorf("find the busiest second: %w", err)
		}
		if cs := channels[domain.Channel(channel)]; cs != nil {
			cs.Rate.PeakPerSecond = peak
		}
	}
	if err := peaks.Err(); err != nil {
		return fmt.Errorf("find the busiest second: %w", err)
	}
	return nil
}

// readRetries fills the retries by cause and the replays of every channel that
// has any.
func readRetries(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID, channels map[domain.Channel]*ChannelStats) error {
	rows, err := tx.Query(ctx, statsAttemptsSQL, campaignID)
	if err != nil {
		return fmt.Errorf("count retries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var channel, outcome string
		var n int
		if err := rows.Scan(&channel, &outcome, &n); err != nil {
			return fmt.Errorf("count retries: %w", err)
		}
		cs := channels[domain.Channel(channel)]
		if cs == nil {
			continue
		}
		switch domain.AttemptOutcome(outcome) {
		case domain.AttemptReplayed:
			cs.RetriesByCause.Replays = n
		case domain.AttemptRateLimited:
			cs.RetriesByCause.RateLimited = n
		case domain.AttemptUnavailable:
			cs.RetriesByCause.Unavailable = n
		case domain.AttemptTimeout:
			cs.RetriesByCause.Timeout = n
		case domain.AttemptNetwork:
			cs.RetriesByCause.Network = n
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("count retries: %w", err)
	}
	return nil
}

// readReports fills the delivery report counts of every channel that has any.
func readReports(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID, channels map[domain.Channel]*ChannelStats) error {
	rows, err := tx.Query(ctx, statsReportsSQL, campaignID)
	if err != nil {
		return fmt.Errorf("count delivery reports: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var channel, outcome string
		var n int
		if err := rows.Scan(&channel, &outcome, &n); err != nil {
			return fmt.Errorf("count delivery reports: %w", err)
		}
		cs := channels[domain.Channel(channel)]
		if cs == nil {
			continue
		}
		switch outcome {
		case "applied":
			cs.Reports.Applied = n
		case "stale":
			cs.Reports.Stale = n
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("count delivery reports: %w", err)
	}
	return nil
}
