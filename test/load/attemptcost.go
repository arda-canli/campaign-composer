//go:build load

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/arda-canli/campaign-composer/test/load/measure"
)

// The statement the send path runs to settle an attempt (store.transitionMessageSQL,
// D-020), written with literals so it can be run under EXPLAIN ANALYZE, and the
// same statement without its attempt CTE. Both run inside a transaction that is
// rolled back, on messages that already finished, so the data is untouched. The
// guard lets the update through by naming the message's own state.
const costWith = `WITH target AS (SELECT campaign_id, channel FROM messages WHERE id = '%[1]s'),
att AS (INSERT INTO message_attempts (campaign_id, message_id, channel, attempt, outcome, http_status, error_code, started_at, duration_ms)
        SELECT campaign_id, '%[1]s', channel, %[2]d, 'accepted', 202, NULL, now(), 12 FROM target
        ON CONFLICT (message_id, attempt) DO NOTHING RETURNING 1),
upd AS (UPDATE messages SET state = 'delivered', provider_message_id = COALESCE('p', provider_message_id), updated_at = now()
        WHERE id = '%[1]s' AND state = ANY(ARRAY['delivered']) RETURNING 1)
SELECT (SELECT count(*) FROM target), (SELECT count(*) FROM upd)`

const costWithout = `WITH target AS (SELECT campaign_id, channel FROM messages WHERE id = '%[1]s'),
upd AS (UPDATE messages SET state = 'delivered', provider_message_id = COALESCE('p', provider_message_id), updated_at = now()
        WHERE id = '%[1]s' AND state = ANY(ARRAY['delivered']) RETURNING 1)
SELECT (SELECT count(*) FROM target), (SELECT count(*) FROM upd)`

type planTimes struct {
	Execution   float64
	AttemptNode float64
	MessageNode float64
	FKTrigger   float64
}

func parsePlan(rows []string) (planTimes, error) {
	var out planTimes
	var doc []struct {
		Plan  planNode `json:"Plan"`
		Exec  float64  `json:"Execution Time"`
		Trigs []struct {
			Relation string  `json:"Relation"`
			Time     float64 `json:"Time"`
		} `json:"Triggers"`
	}
	if err := json.Unmarshal([]byte(strings.Join(rows, "\n")), &doc); err != nil || len(doc) != 1 {
		return out, fmt.Errorf("decode the plan: %w", err)
	}
	out.Execution = doc[0].Exec
	var walk func(n planNode)
	walk = func(n planNode) {
		if n.NodeType == "ModifyTable" {
			switch n.Relation {
			case "message_attempts":
				out.AttemptNode += n.ActualTotalTime
			case "messages":
				out.MessageNode += n.ActualTotalTime
			}
		}
		for _, c := range n.Plans {
			walk(c)
		}
	}
	walk(doc[0].Plan)
	for _, t := range doc[0].Trigs {
		if t.Relation == "message_attempts" {
			out.FKTrigger += t.Time
		}
	}
	return out, nil
}

type planNode struct {
	NodeType        string     `json:"Node Type"`
	Relation        string     `json:"Relation Name"`
	ActualTotalTime float64    `json:"Actual Total Time"`
	Plans           []planNode `json:"Plans"`
}

// attemptCost measures what the attempt row (D-020) costs the send path, apart
// from everything else it does, on the stack as it stands after a run. How it is
// isolated: the real statement is run under EXPLAIN ANALYZE with and without its
// attempt CTE, on the same finished messages, interleaved, in rolled-back
// transactions; the WAL each part writes is read from the LSN around a rolled-back
// batch; and the storage is read from the catalog. A system-level A/B is not
// possible without changing the product.
func (h *harness) attemptCost(ctx context.Context, campaignID string) (map[string]any, error) {
	sess, err := h.stack.openSession(ctx, "campaign")
	if err != nil {
		return nil, err
	}
	defer sess.close()

	ids, err := sess.query(ctx, fmt.Sprintf(`SELECT id FROM messages WHERE campaign_id = '%s' AND state = 'delivered' ORDER BY id LIMIT 300`, campaignID))
	if err != nil || len(ids) < 100 {
		return nil, problem(err, "pick finished messages (%d)", len(ids))
	}
	var with, without, attemptNode, messageNode, fk []float64
	const rounds = 3
	attempt := 90
	for round := range rounds {
		for _, id := range ids[:100] {
			for _, variant := range []string{"with", "without"} {
				stmt := fmt.Sprintf(costWithout, id)
				if variant == "with" {
					attempt++
					stmt = fmt.Sprintf(costWith, id, attempt)
				}
				if _, err := sess.query(ctx, "BEGIN"); err != nil {
					return nil, err
				}
				rows, qerr := sess.query(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+stmt)
				if _, err := sess.query(ctx, "ROLLBACK"); err != nil {
					return nil, err
				}
				if qerr != nil {
					return nil, qerr
				}
				pt, perr := parsePlan(rows)
				if perr != nil {
					return nil, perr
				}
				if variant == "with" {
					with = append(with, pt.Execution)
					attemptNode = append(attemptNode, pt.AttemptNode)
					fk = append(fk, pt.FKTrigger)
				} else {
					without = append(without, pt.Execution)
					messageNode = append(messageNode, pt.MessageNode)
				}
			}
		}
		_ = round
	}

	// WAL bytes of 1,000 attempt inserts and of 1,000 message updates, each in a
	// transaction that is rolled back (rolled-back changes are still logged).
	walOf := func(body string) (float64, error) {
		stmts := []string{"BEGIN", "CREATE TEMP TABLE wal_mark (b pg_lsn) ON COMMIT DROP", "INSERT INTO wal_mark SELECT pg_current_wal_insert_lsn()", body,
			"SELECT pg_wal_lsn_diff(pg_current_wal_insert_lsn(), b) FROM wal_mark"}
		var last []string
		for _, s := range stmts {
			rows, err := sess.query(ctx, s)
			if err != nil {
				_, _ = sess.query(ctx, "ROLLBACK")
				return 0, err
			}
			last = rows
		}
		if _, err := sess.query(ctx, "ROLLBACK"); err != nil {
			return 0, err
		}
		var v float64
		if len(last) == 1 {
			_, _ = fmt.Sscanf(last[0], "%g", &v)
		}
		return v, nil
	}
	walAttempts, err := walOf(fmt.Sprintf(`INSERT INTO message_attempts (campaign_id, message_id, channel, attempt, outcome, http_status, started_at, duration_ms)
		SELECT m.campaign_id, m.id, m.channel, 200, 'accepted', 202, now(), 12 FROM messages m WHERE m.campaign_id = '%s' AND m.state = 'delivered' ORDER BY m.id LIMIT 1000`, campaignID))
	if err != nil {
		return nil, err
	}
	walUpdates, err := walOf(fmt.Sprintf(`UPDATE messages SET state = 'delivered', updated_at = now() WHERE id IN (SELECT id FROM messages WHERE campaign_id = '%s' AND state = 'delivered' ORDER BY id LIMIT 1000)`, campaignID))
	if err != nil {
		return nil, err
	}

	size, err := sess.query(ctx, `SELECT 'message_attempts', pg_total_relation_size('message_attempts'), pg_relation_size('message_attempts'), pg_indexes_size('message_attempts'), (SELECT count(*) FROM message_attempts)
		UNION ALL SELECT 'messages', pg_total_relation_size('messages'), pg_relation_size('messages'), pg_indexes_size('messages'), (SELECT count(*) FROM messages)`)
	if err != nil {
		return nil, err
	}
	storage := map[string]any{}
	for _, row := range size {
		f := strings.Split(row, "\t")
		if len(f) == 5 {
			var total, heap, idx, n float64
			_, _ = fmt.Sscanf(f[1], "%g", &total)
			_, _ = fmt.Sscanf(f[2], "%g", &heap)
			_, _ = fmt.Sscanf(f[3], "%g", &idx)
			_, _ = fmt.Sscanf(f[4], "%g", &n)
			storage[f[0]] = map[string]float64{"rows": n, "table_bytes_per_row": heap / n, "index_bytes_per_row": idx / n, "total_bytes_per_row": total / n, "total_mib": total / (1 << 20)}
		}
	}

	med := func(v []float64) float64 { return measure.Summarize(v).Median }
	p95 := func(v []float64) float64 { return measure.Percentile(v, 95) }
	return map[string]any{
		"how": "the real transition statement under EXPLAIN (ANALYZE) with and without its attempt CTE, same messages, interleaved, in rolled-back transactions; idle system after the run; " +
			"WAL from the LSN around 1,000 rolled-back statements; storage from the catalog",
		"samples_per_variant":               len(with),
		"statement_ms_with_attempt":         map[string]float64{"median": med(with), "p95": p95(with)},
		"statement_ms_without_attempt":      map[string]float64{"median": med(without), "p95": p95(without)},
		"attempt_insert_node_ms":            map[string]float64{"median": med(attemptNode), "p95": p95(attemptNode)},
		"fk_check_trigger_ms":               map[string]float64{"median": med(fk), "p95": p95(fk)},
		"message_update_node_ms":            map[string]float64{"median": med(messageNode), "p95": p95(messageNode)},
		"extra_ms_per_statement_median":     med(with) - med(without),
		"extra_share_of_statement_median":   (med(with) - med(without)) / med(with),
		"wal_bytes_per_attempt_insert":      walAttempts / 1000,
		"wal_bytes_per_message_update":      walUpdates / 1000,
		"storage":                           storage,
		"messages_settled_per_message_note": "a message is settled once or more (attempt, then the delivery report); the attempt row is written with each provider call, so about one per message when nothing fails",
	}, nil
}
