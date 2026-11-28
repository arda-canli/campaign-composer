package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// MaxComposeRuns is the most runs ever started on one campaign.
const MaxComposeRuns = 30

// endProposed is the end state of a run that proposed (composer_runs.end_state).
// Only such a run writes the conversation's last_proposed.
const endProposed = "proposed"

// The reasons a run's lease is refused or lost (LeaseError.Reason).
const (
	// LeaseComposing: another run holds the campaign, or a manual edit was
	// attempted while one does.
	LeaseComposing = "composing"
	// LeaseScheduled: the campaign is waiting for its send time and cannot be
	// composed until it is unscheduled.
	LeaseScheduled = "scheduled"
	// LeaseNotDraft: only a draft is composed, and the campaign is not one.
	LeaseNotDraft = "not_draft"
	// LeaseRunLimit: MaxComposeRuns runs have already started on the campaign.
	LeaseRunLimit = "run_limit"
	// LeaseLost: the run finished after another run took its lease.
	LeaseLost = "lease_lost"
)

// LeaseError says why a run could not take, or keep, a campaign's lease. It
// is an ErrConflict, so an API answers it with a 409 and the reason.
type LeaseError struct{ Reason string }

func (e *LeaseError) Error() string { return "lease: " + e.Reason }

// Unwrap makes every lease refusal an ErrConflict.
func (e *LeaseError) Unwrap() error { return ErrConflict }

// ProposalSnapshot is the draft as Claude last saw it, kept to tell the
// marketer's manual edits from what Claude wrote, and to give it back as
// "Claude's draft". Rule and RuleDescription are not read for the edits; they
// make the snapshot a whole proposal. A snapshot stored before they were
// kept has neither.
type ProposalSnapshot struct {
	Name         string `json:"name"`
	SMSBody      string `json:"sms_body"`
	EmailSubject string `json:"email_subject"`
	EmailBody    string `json:"email_body"`
	// Language is the language of the copy above. It is not compared for the
	// marketer's edits; "" for a snapshot stored before it was kept.
	Language string `json:"language,omitempty"`
	// The alternate-language copy (D-024), empty when there is none. Kept so
	// that a hand edit to it reaches Claude like an edit to the primary copy.
	AltLanguage     string        `json:"alt_language,omitempty"`
	AltSMSBody      string        `json:"alt_sms_body,omitempty"`
	AltEmailSubject string        `json:"alt_email_subject,omitempty"`
	AltEmailBody    string        `json:"alt_email_body,omitempty"`
	Rule            *segment.Rule `json:"rule,omitempty"`
	RuleDescription string        `json:"rule_description,omitempty"`
}

// Conversation is a campaign's conversation with Claude, as stored.
type Conversation struct {
	// Fingerprint is what the conversation was built with: model, prompt,
	// effort and tools. A conversation is replayed only under the same one.
	Fingerprint string
	// LastDay is the marketer's date of the last run (midnight UTC of that
	// date), to tell a run on a later day.
	LastDay time.Time
	// Owed is the results the last assistant message still waits for, as the
	// JSON the writer gave: the store does not interpret it.
	Owed json.RawMessage
	// LastProposal is the copy as Claude last saw it.
	LastProposal *ProposalSnapshot
	// Messages are the turns in order. An assistant message's Raw is exactly
	// what was stored.
	Messages []llm.Message
}

// ConversationWrite is what a finished run leaves in the conversation.
type ConversationWrite struct {
	Fingerprint  string
	LastDay      time.Time
	Owed         json.RawMessage
	LastProposal ProposalSnapshot
	// PendingQuestion is the question the run ended with and the marketer has
	// not answered yet; "" when the run proposed.
	PendingQuestion string
	// Appended are the messages this run added, stored after the existing
	// turns.
	Appended []llm.Message
	// Replace deletes the existing conversation first: the fingerprint
	// changed, so the old turns are never replayed and this run's turns start
	// a fresh conversation.
	Replace bool
}

// FinishRun is everything a finished run persists, in one transaction.
type FinishRun struct {
	// RunID is the run that holds the campaign's lease, and the id of its
	// record.
	CampaignID, RunID uuid.UUID
	// Kind is what started the run (brief, message or answer) and EndState
	// how it ended (proposed, question, failed or canceled).
	Kind, EndState string
	FailureCode    string
	Turns, Repairs int
	Usage          llm.Usage
	StartedAt      time.Time
	FinishedAt     time.Time
	UserName       string
	// Conversation is set when the run appended to the conversation: only a
	// run that proposed or asked does. A failed or canceled run appends
	// nothing.
	Conversation *ConversationWrite
	// Draft is set when the run proposed: it is saved as the campaign's draft.
	Draft *domain.Draft
}

// AcquireComposeLease gives run runID the campaign until the given moment, so
// that one run composes a campaign at a time. It is one guarded UPDATE, which
// is what makes it safe: of several concurrent runs exactly one changes the
// row. The campaign must be a draft, no live lease may hold it (a lease is
// live up to and including its deadline) and fewer than MaxComposeRuns runs
// may have started on it. A refusal is ErrNotFound for an unknown campaign
// and otherwise a *LeaseError, which is an ErrConflict, naming the reason.
//
// The lease is not a draft edit: the version and updated_at stay as they were.
func (s *Store) AcquireComposeLease(ctx context.Context, id, runID uuid.UUID, until time.Time) error {
	now := s.clock.Now()
	tag, err := s.pool.Exec(ctx, `
		UPDATE campaigns
		   SET compose_run_id = $2, compose_lease_until = $3, compose_runs = compose_runs + 1
		 WHERE id = $1 AND status = 'draft'
		   AND (compose_lease_until IS NULL OR compose_lease_until < $4)
		   AND compose_runs < $5`,
		id, runID, until, now, MaxComposeRuns)
	if err != nil {
		return fmt.Errorf("acquire compose lease on campaign %s: %w", id, err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}

	// The UPDATE changed nothing; a second read says why. It is only for the
	// caller's message: the decision was already made atomically above.
	var (
		status string
		lease  *time.Time
		runs   int
	)
	err = s.pool.QueryRow(ctx, `SELECT status, compose_lease_until, compose_runs FROM campaigns WHERE id = $1`, id).Scan(&status, &lease, &runs)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("campaign %s: %w", id, ErrNotFound)
	case err != nil:
		return fmt.Errorf("acquire compose lease on campaign %s: %w", id, err)
	case status == string(domain.StatusScheduled):
		return fmt.Errorf("campaign %s is %s: %w", id, status, &LeaseError{Reason: LeaseScheduled})
	case status != string(domain.StatusDraft):
		return fmt.Errorf("campaign %s is %s: %w", id, status, &LeaseError{Reason: LeaseNotDraft})
	case lease != nil && !lease.Before(now):
		return fmt.Errorf("campaign %s is being composed: %w", id, &LeaseError{Reason: LeaseComposing})
	case runs >= MaxComposeRuns:
		return fmt.Errorf("campaign %s has had %d runs: %w", id, runs, &LeaseError{Reason: LeaseRunLimit})
	}
	// The lease lapsed or was freed between the two statements: the caller may
	// simply ask again.
	return fmt.Errorf("campaign %s was being composed a moment ago: %w", id, &LeaseError{Reason: LeaseComposing})
}

// RenewComposeLease moves run runID's deadline, and says whether the run
// still holds the lease: false means another run took it (or it was freed),
// and the run should stop. An unknown campaign is false too.
func (s *Store) RenewComposeLease(ctx context.Context, id, runID uuid.UUID, until time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE campaigns SET compose_lease_until = $3 WHERE id = $1 AND compose_run_id = $2`, id, runID, until)
	if err != nil {
		return false, fmt.Errorf("renew compose lease on campaign %s: %w", id, err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseComposeLease gives the campaign back for a run that never began (its
// request was refused after the lease was taken), so the run does not count
// against MaxComposeRuns. It does nothing when runID does not hold the lease.
func (s *Store) ReleaseComposeLease(ctx context.Context, id, runID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE campaigns
		   SET compose_run_id = NULL, compose_lease_until = NULL, compose_runs = compose_runs - 1
		 WHERE id = $1 AND compose_run_id = $2`, id, runID)
	if err != nil {
		return fmt.Errorf("release compose lease on campaign %s: %w", id, err)
	}
	return nil
}

// LoadConversation returns the campaign's conversation, or false when it has
// none. The messages come back in order, an assistant message's Raw
// byte-identical to what was stored. It is read while the caller holds the
// campaign's lease, so nobody writes to the conversation meanwhile.
func (s *Store) LoadConversation(ctx context.Context, id uuid.UUID) (Conversation, bool, error) {
	var (
		c        Conversation
		owed     []byte
		proposal []byte
	)
	err := s.pool.QueryRow(ctx, `SELECT fingerprint, last_day, owed, last_proposal FROM composer_conversations WHERE campaign_id = $1`, id).
		Scan(&c.Fingerprint, &c.LastDay, &owed, &proposal)
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, false, nil
	}
	if err != nil {
		return Conversation{}, false, fmt.Errorf("load conversation of campaign %s: %w", id, err)
	}
	c.LastDay = utc(c.LastDay)
	c.Owed = owed
	if proposal != nil {
		c.LastProposal = new(ProposalSnapshot)
		if err := json.Unmarshal(proposal, c.LastProposal); err != nil {
			return Conversation{}, false, fmt.Errorf("load conversation of campaign %s: last proposal: %w", id, err)
		}
	}

	rows, err := s.pool.Query(ctx, `SELECT role, content FROM composer_turns WHERE campaign_id = $1 ORDER BY seq`, id)
	if err != nil {
		return Conversation{}, false, fmt.Errorf("load conversation of campaign %s: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var role string
		var content []byte
		if err := rows.Scan(&role, &content); err != nil {
			return Conversation{}, false, fmt.Errorf("load conversation of campaign %s: %w", id, err)
		}
		m, err := decodeMessage(role, content)
		if err != nil {
			return Conversation{}, false, fmt.Errorf("load conversation of campaign %s: turn %d: %w", id, len(c.Messages), err)
		}
		c.Messages = append(c.Messages, m)
	}
	if err := rows.Err(); err != nil {
		return Conversation{}, false, fmt.Errorf("load conversation of campaign %s: %w", id, err)
	}
	return c, true, nil
}

// FinishComposeRun persists what a run produced, all in one transaction or
// not at all, and returns the campaign's version afterwards (the saved
// draft's when f.Draft is set). In order:
//
//  1. the campaign: the draft is saved when f.Draft is set and the lease is
//     cleared, in one UPDATE guarded by "this run holds the lease" and, for a
//     draft, "still a draft". That guard is what keeps a run that lost its
//     lease from writing anything: it is a *LeaseError{LeaseLost}, an
//     ErrConflict, and the rest never happens;
//  2. the conversation, when f.Conversation is set: replaced or upserted, then
//     the appended turns after the existing ones. A run that ended proposed also
//     keeps its snapshot as the conversation's last proposed draft, and every
//     run sets or clears the pending question;
//  3. the run record;
//  4. a notification that the campaign changed.
//
// A failed or canceled run appends nothing, so it sets neither Conversation
// nor Draft and only records itself and frees the lease. A lease that lapsed
// but was never taken is still the run's: nobody else wrote, so it finishes.
func (s *Store) FinishComposeRun(ctx context.Context, f FinishRun) (int, error) {
	var turns []turnRow
	if f.Conversation != nil {
		var err error
		if turns, err = encodeMessages(f.Conversation.Appended); err != nil {
			return 0, fmt.Errorf("finish compose run %s: %w", f.RunID, err)
		}
	}
	var version int
	err := s.InTx(ctx, func(tx pgx.Tx) error {
		var err error
		if version, err = s.finishCampaign(ctx, tx, f); err != nil {
			return err
		}
		if f.Conversation != nil {
			if err := s.writeConversation(ctx, tx, f.CampaignID, *f.Conversation, f.EndState == endProposed, turns); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO composer_runs (id, campaign_id, kind, end_state, failure_code, turns, repairs, input_tokens, output_tokens,
				cache_read_tokens, cache_write_tokens, started_at, finished_at, user_name)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
			f.RunID, f.CampaignID, f.Kind, f.EndState, nullable(f.FailureCode), f.Turns, f.Repairs, f.Usage.InputTokens,
			f.Usage.OutputTokens, f.Usage.CacheReadTokens, f.Usage.CacheWriteTokens, f.StartedAt, f.FinishedAt, f.UserName); err != nil {
			return fmt.Errorf("record compose run %s: %w", f.RunID, err)
		}
		if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, CampaignEventsChannel, f.CampaignID.String()); err != nil {
			return fmt.Errorf("notify campaign %s: %w", f.CampaignID, err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}

// finishCampaign is step 1 of FinishComposeRun.
func (s *Store) finishCampaign(ctx context.Context, tx pgx.Tx, f FinishRun) (int, error) {
	var version int
	var err error
	if d := f.Draft; d != nil {
		err = tx.QueryRow(ctx, `
			UPDATE campaigns
			   SET name = $3, rule = $4, rule_description = $5, sms_body = $6, email_subject = $7, email_body = $8,
			       audience = $9, language = $11, alt_copy = $12, version = version + 1, updated_at = $10, compose_run_id = NULL, compose_lease_until = NULL
			 WHERE id = $1 AND compose_run_id = $2 AND status = 'draft'
			RETURNING version`,
			f.CampaignID, f.RunID, d.Name, d.Rule, nullable(d.RuleDescription), nullable(d.SMSBody), nullable(d.EmailSubject),
			nullable(d.EmailBody), d.Audience, s.clock.Now(), nullable(d.Language), d.AltCopy).Scan(&version)
	} else {
		err = tx.QueryRow(ctx, `
			UPDATE campaigns SET compose_run_id = NULL, compose_lease_until = NULL
			 WHERE id = $1 AND compose_run_id = $2
			RETURNING version`, f.CampaignID, f.RunID).Scan(&version)
	}
	switch {
	case err == nil:
		return version, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, fmt.Errorf("finish compose run %s: %w", f.RunID, err)
	}

	var status string
	var holder *uuid.UUID
	err = tx.QueryRow(ctx, `SELECT status, compose_run_id FROM campaigns WHERE id = $1`, f.CampaignID).Scan(&status, &holder)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, fmt.Errorf("campaign %s: %w", f.CampaignID, ErrNotFound)
	case err != nil:
		return 0, fmt.Errorf("finish compose run %s: %w", f.RunID, err)
	case holder == nil || *holder != f.RunID:
		return 0, fmt.Errorf("campaign %s: run %s no longer holds the lease: %w", f.CampaignID, f.RunID, &LeaseError{Reason: LeaseLost})
	default:
		return 0, fmt.Errorf("campaign %s is %s, so the proposal was not saved: %w", f.CampaignID, status, &LeaseError{Reason: LeaseNotDraft})
	}
}

// writeConversation is step 2 of FinishComposeRun.
func (s *Store) writeConversation(ctx context.Context, tx pgx.Tx, id uuid.UUID, w ConversationWrite, proposed bool, turns []turnRow) error {
	proposal, err := json.Marshal(w.LastProposal)
	if err != nil {
		return fmt.Errorf("encode the last proposal of campaign %s: %w", id, err)
	}
	// last_proposed is Claude's own proposal: a run that proposed sets it, any
	// other leaves it alone, so a question after the marketer's edits cannot
	// turn their draft into "Claude's draft".
	var lastProposed []byte
	if proposed {
		lastProposed = proposal
	}
	if w.Replace {
		// Replacing the conversation deletes its row, and Claude's earlier
		// proposal is not part of the conversation being thrown away.
		if lastProposed == nil {
			err := tx.QueryRow(ctx, `SELECT last_proposed FROM composer_conversations WHERE campaign_id = $1`, id).Scan(&lastProposed)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read the last proposed draft of campaign %s: %w", id, err)
			}
		}
		if err := s.ResetConversation(ctx, tx, id); err != nil {
			return err
		}
	}
	owed := []byte(w.Owed)
	if len(owed) == 0 {
		owed = []byte("[]")
	}
	now := s.clock.Now()
	day := time.Date(w.LastDay.Year(), w.LastDay.Month(), w.LastDay.Day(), 0, 0, 0, 0, time.UTC)
	if _, err := tx.Exec(ctx, `
		INSERT INTO composer_conversations (campaign_id, fingerprint, last_day, owed, last_proposal, last_proposed, pending_question, created_at, updated_at)
		VALUES ($1, $2, $3, $4::jsonb, $5::jsonb, $6::jsonb, $7, $8, $8)
		ON CONFLICT (campaign_id) DO UPDATE
		   SET fingerprint = EXCLUDED.fingerprint, last_day = EXCLUDED.last_day, owed = EXCLUDED.owed,
		       last_proposal = EXCLUDED.last_proposal,
		       last_proposed = COALESCE(EXCLUDED.last_proposed, composer_conversations.last_proposed),
		       pending_question = EXCLUDED.pending_question, updated_at = EXCLUDED.updated_at`,
		id, w.Fingerprint, day, owed, proposal, lastProposed, nullable(w.PendingQuestion), now); err != nil {
		return fmt.Errorf("save the conversation of campaign %s: %w", id, err)
	}
	if len(turns) == 0 {
		return nil
	}
	roles := make([]string, len(turns))
	contents := make([][]byte, len(turns))
	for i, t := range turns {
		roles[i], contents[i] = t.role, t.content
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO composer_turns (campaign_id, seq, role, content, created_at)
		SELECT $1, (SELECT coalesce(max(seq) + 1, 0) FROM composer_turns WHERE campaign_id = $1) + t.ord::int - 1,
		       t.role, t.content, $4
		  FROM unnest($2::text[], $3::bytea[]) WITH ORDINALITY AS t(role, content, ord)`,
		id, roles, contents, now); err != nil {
		return fmt.Errorf("save the turns of campaign %s: %w", id, err)
	}
	return nil
}

// ResetConversation deletes a campaign's conversation inside tx, and with it
// every turn (the turns cascade). The run history stays. It is what a changed
// fingerprint needs before a fresh conversation starts; there being nothing to
// delete is not an error.
func (s *Store) ResetConversation(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM composer_conversations WHERE campaign_id = $1`, id); err != nil {
		return fmt.Errorf("reset the conversation of campaign %s: %w", id, err)
	}
	return nil
}

// turnRow is a message as stored.
type turnRow struct {
	role    string
	content []byte
}

// blockJSON is how a user or system block is stored. Only blocks we build
// are encoded this way; an assistant message is its raw bytes.
type blockJSON struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

func encodeMessages(msgs []llm.Message) ([]turnRow, error) {
	out := make([]turnRow, len(msgs))
	for i, m := range msgs {
		switch m.Role {
		case llm.RoleAssistant:
			// The bytes are the point: no decoding, no re-encoding. They must
			// still be JSON, or a replay would be a 400.
			if !json.Valid(m.Raw) {
				return nil, fmt.Errorf("message %d: assistant content is not valid JSON", i)
			}
			out[i] = turnRow{role: string(m.Role), content: []byte(m.Raw)}
		case llm.RoleUser, llm.RoleSystem:
			blocks := make([]blockJSON, len(m.Blocks))
			for j, b := range m.Blocks {
				if b.Type != llm.BlockText && b.Type != llm.BlockToolResult {
					return nil, fmt.Errorf("message %d: a %s message cannot hold a %q block", i, m.Role, b.Type)
				}
				blocks[j] = blockJSON{Type: string(b.Type), Text: b.Text, ToolUseID: b.ToolUseID, Content: b.Content, IsError: b.IsError}
			}
			content, err := json.Marshal(blocks)
			if err != nil {
				return nil, fmt.Errorf("message %d: %w", i, err)
			}
			out[i] = turnRow{role: string(m.Role), content: content}
		default:
			return nil, fmt.Errorf("message %d: unknown role %q", i, m.Role)
		}
	}
	return out, nil
}

func decodeMessage(role string, content []byte) (llm.Message, error) {
	switch llm.Role(role) {
	case llm.RoleAssistant:
		return llm.Message{Role: llm.RoleAssistant, Raw: json.RawMessage(content)}, nil
	case llm.RoleUser, llm.RoleSystem:
		var blocks []blockJSON
		if err := json.Unmarshal(content, &blocks); err != nil {
			return llm.Message{}, fmt.Errorf("decode %s blocks: %w", role, err)
		}
		m := llm.Message{Role: llm.Role(role), Blocks: make([]llm.Block, len(blocks))}
		for i, b := range blocks {
			m.Blocks[i] = llm.Block{Type: llm.BlockType(b.Type), Text: b.Text, ToolUseID: b.ToolUseID, Content: b.Content, IsError: b.IsError}
		}
		return m, nil
	}
	return llm.Message{}, fmt.Errorf("unknown role %q", role)
}

// LastProposal returns the draft Claude last proposed, which neither the
// marketer's own edits nor a later question move: the review screen's "Claude's
// draft" and its "what changed". It is nil while Claude has proposed nothing:
// the campaign has no conversation, or its only runs asked questions. An unknown
// campaign is ErrNotFound.
//
// It is the conversation's last_proposed, written only by a run that proposed.
// A row from before that column existed has none, and falls back to
// last_proposal (the draft as Claude last saw it) if that is a proposal: it
// has a name and something Claude wrote, copy or a rule. A name alone is not
// one, because every draft has a name from its first moment (it is derived from
// the brief), so the snapshot of a draft Claude has not touched has one too.
//
// It is read without the conversation's turns, which are large and not wanted
// here.
func (s *Store) LastProposal(ctx context.Context, id uuid.UUID) (*ProposalSnapshot, error) {
	var proposed, seen []byte
	err := s.pool.QueryRow(ctx, `
		SELECT cc.last_proposed, cc.last_proposal
		  FROM campaigns c LEFT JOIN composer_conversations cc ON cc.campaign_id = c.id
		 WHERE c.id = $1`, id).Scan(&proposed, &seen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("campaign %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("read the last proposal of campaign %s: %w", id, err)
	}
	raw := proposed
	if raw == nil {
		raw = seen
	}
	if raw == nil {
		return nil, nil
	}
	var snap ProposalSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("read the last proposal of campaign %s: %w", id, err)
	}
	if proposed == nil && !snap.isProposal() {
		return nil, nil
	}
	return &snap, nil
}

// isProposal says whether a snapshot of the draft holds anything Claude wrote.
func (p ProposalSnapshot) isProposal() bool {
	return p.Name != "" && (p.Rule != nil || p.SMSBody != "" || p.EmailSubject != "" || p.EmailBody != "")
}

// PendingQuestion returns the question Claude asked that the marketer has not
// answered, "" when there is none. It stands until a run that writes the
// conversation again (an answer, whatever the run proposes or asks next)
// replaces it; a run that fails or is cancelled writes nothing, so the question
// is still owed after one. An unknown campaign is ErrNotFound.
func (s *Store) PendingQuestion(ctx context.Context, id uuid.UUID) (string, error) {
	var question *string
	err := s.pool.QueryRow(ctx, `
		SELECT cc.pending_question
		  FROM campaigns c LEFT JOIN composer_conversations cc ON cc.campaign_id = c.id
		 WHERE c.id = $1`, id).Scan(&question)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("campaign %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("read the pending question of campaign %s: %w", id, err)
	}
	return orEmpty(question), nil
}

// ComposeRun is the record of a finished compose run: how it went and what it
// cost, never what was said. FailureCode is "" unless the run failed.
type ComposeRun struct {
	Kind, EndState, FailureCode string
	Turns, Repairs              int
	Usage                       llm.Usage
	StartedAt, FinishedAt       time.Time
	UserName                    string
}

// ComposeRuns returns up to limit of the campaign's finished compose runs,
// newest first. A campaign that never composed has none (an empty list, not
// nil); an unknown campaign is ErrNotFound.
func (s *Store) ComposeRuns(ctx context.Context, id uuid.UUID, limit int) ([]ComposeRun, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT kind, end_state, failure_code, turns, repairs, input_tokens, output_tokens, cache_read_tokens,
		       cache_write_tokens, started_at, finished_at, user_name
		  FROM composer_runs
		 WHERE campaign_id = $1
		 ORDER BY started_at DESC, finished_at DESC, id DESC
		 LIMIT $2`, id, limit)
	if err != nil {
		return nil, fmt.Errorf("list the compose runs of campaign %s: %w", id, err)
	}
	defer rows.Close()
	out := []ComposeRun{}
	for rows.Next() {
		var r ComposeRun
		var code *string
		if err := rows.Scan(&r.Kind, &r.EndState, &code, &r.Turns, &r.Repairs, &r.Usage.InputTokens, &r.Usage.OutputTokens,
			&r.Usage.CacheReadTokens, &r.Usage.CacheWriteTokens, &r.StartedAt, &r.FinishedAt, &r.UserName); err != nil {
			return nil, fmt.Errorf("list the compose runs of campaign %s: %w", id, err)
		}
		r.FailureCode = orEmpty(code)
		r.StartedAt, r.FinishedAt = utc(r.StartedAt), utc(r.FinishedAt)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the compose runs of campaign %s: %w", id, err)
	}
	if len(out) > 0 {
		return out, nil
	}
	// No runs: a campaign that never composed, or one that does not exist.
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM campaigns WHERE id = $1)`, id).Scan(&exists); err != nil {
		return nil, fmt.Errorf("list the compose runs of campaign %s: %w", id, err)
	}
	if !exists {
		return nil, fmt.Errorf("campaign %s: %w", id, ErrNotFound)
	}
	return out, nil
}

// HasConversation reports whether Claude has drafted from the campaign's brief,
// that is, whether it has a conversation. An unknown campaign has none.
func (s *Store) HasConversation(ctx context.Context, id uuid.UUID) (bool, error) {
	var has bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM composer_conversations WHERE campaign_id = $1)`, id).Scan(&has); err != nil {
		return false, fmt.Errorf("check the conversation of campaign %s: %w", id, err)
	}
	return has, nil
}
