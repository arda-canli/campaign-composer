// Package store answers the CRM's audience and consent queries.
//
// Every query runs in its own transaction with a statement timeout. Reads are
// read-only transactions, so even a bug in the rule compiler could not change
// data. Rules are compiled to parameterised SQL by internal/crm/segmentsql;
// nothing in this package builds SQL from a value.
package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crm/segmentsql"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

var (
	// ErrNotFound means the customer does not exist.
	ErrNotFound = errors.New("store: not found")
	// ErrInvalidArgument means a parameter is outside its allowed range.
	ErrInvalidArgument = errors.New("store: invalid argument")
	// ErrTimeout means a query ran longer than its time limit.
	ErrTimeout = errors.New("store: query timed out")
)

// Limits on what one call may ask for. They bound both the work a query does
// and how much personal data one answer carries.
const (
	maxSample       = 10
	maxFind         = 5
	maxExport       = 1000
	maxConsentedIDs = 100
	maxQueryRunes   = 100
	maxSeedBytes    = 200

	// defaultStatementTimeout bounds every query.
	defaultStatementTimeout = 5 * time.Second
	// timeoutGrace is how much longer the client waits than the server's
	// statement_timeout, so the server's clean error normally wins and the
	// context deadline only catches a stalled connection.
	timeoutGrace = 2 * time.Second
	// rollbackTimeout bounds the cleanup after a failed query.
	rollbackTimeout = 2 * time.Second
)

// Store runs the CRM's queries.
type Store struct {
	pool    *pgxpool.Pool
	timeout time.Duration
}

// Option customises New.
type Option func(*Store)

// WithStatementTimeout sets the time limit of every query; the default is 5 s.
func WithStatementTimeout(d time.Duration) Option {
	return func(s *Store) { s.timeout = d }
}

// New returns a Store on pool.
func New(pool *pgxpool.Pool, opts ...Option) *Store {
	s := &Store{pool: pool, timeout: defaultStatementTimeout}
	for _, o := range opts {
		o(s)
	}
	return s
}

// AudienceCount is the size of an audience, and how much of it has consented
// to each channel. Both is how many consented to both: the overlap cannot be
// worked out from the other numbers, because the audience also holds people
// who consented to neither. MaxFirstNameLen is the longest first name, in
// characters, among the customers consented on that channel: the worst case
// the content limits (C1) must hold for. NonGSMNames is how many of those
// customers have a first name with a character outside GSM-7: an SMS to them is
// UCS-2, at 70 characters per part, which a worst case sized with plain letters
// would miss.
type AudienceCount struct {
	Total, SMS, Email, Both int
	MaxFirstNameLen         struct{ SMS, Email int }
	NonGSMNames             struct{ SMS, Email int }
	// Languages splits the audience by language: only the languages present,
	// the largest first, then by language. Never nil.
	Languages []LanguageCount
}

// LanguageCount is how many of the audience speak Language, and how many of
// those have consented to each channel.
type LanguageCount struct {
	Language          string
	Total, SMS, Email int
}

// nonGSMName is the SQL test that a first name has a character outside GSM-7:
// the NFC-normalised name (as AnalyzeSMS judges it, so a letter written
// decomposed counts as the letter it composes to) has a character that is not
// in the alphabet. patternParam is the placeholder of nonGSMPattern().
func nonGSMName(name, patternParam string) string {
	return `normalize(` + name + `, NFC) ~ ` + patternParam + `::text`
}

// nonGSMPattern is the regular expression behind nonGSMName: a negated class
// of the characters of content.GSMChars(). The alphabet comes from that one
// table in Go, not from a second copy here, and a test asks the database and
// AnalyzeSMS about every character of a large table. Each character is a \u
// escape, so none needs quoting inside the class (], ^, - and \ are all in the
// alphabet), and the class does not depend on the database's locale. It is a
// regular expression and not translate(), which scans the whole alphabet for
// every character of every name: 233 ms against 75 ms over 100,000 names.
func nonGSMPattern() string {
	var b strings.Builder
	b.WriteString("[^")
	for _, r := range content.GSMChars() {
		fmt.Fprintf(&b, `\u%04x`, r)
	}
	b.WriteString("]")
	return b.String()
}

// SampleCustomer is a customer as Claude may see them: the email and phone
// are masked and only the last name's initial is given.
type SampleCustomer struct {
	ID                                     uuid.UUID
	FirstName, LastInitial, City, District string
	Email, Phone                           string // masked
	SMSConsent, EmailConsent               bool
	// Language is the customer's language, "" when unknown.
	Language                  string
	LastCartAdd, LastPurchase *time.Time
}

// Recipient is one send target. Address is the unmasked phone number (sms) or
// email address (email): only the approval path may ask for it.
type Recipient struct {
	ID                           uuid.UUID
	FirstName, Address, Language string
}

// Count returns the size of the audience r selects as of now, and how many of
// them have consented to SMS and to email, in one query.
func (s *Store) Count(ctx context.Context, r segment.Rule, now time.Time) (AudienceCount, error) {
	q, a, err := countQuery(r, now)
	if err != nil {
		return AudienceCount{}, err
	}

	out := AudienceCount{Languages: []LanguageCount{}}
	err = s.read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, q, a...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				perLanguage bool
				l           LanguageCount
				c           AudienceCount
			)
			if err := rows.Scan(&perLanguage, &l.Language, &c.Total, &c.SMS, &c.Email, &c.Both,
				&c.MaxFirstNameLen.SMS, &c.MaxFirstNameLen.Email, &c.NonGSMNames.SMS, &c.NonGSMNames.Email); err != nil {
				return err
			}
			if perLanguage {
				l.Total, l.SMS, l.Email = c.Total, c.SMS, c.Email
				out.Languages = append(out.Languages, l)
				continue
			}
			langs := out.Languages
			out, out.Languages = c, langs
		}
		return rows.Err()
	})
	if err != nil {
		return AudienceCount{}, fmt.Errorf("store: count audience: %w", err)
	}
	return out, nil
}

// countQuery builds the one query behind [Store.Count].
func countQuery(r segment.Rule, now time.Time) (string, args, error) {
	var a args
	where, err := a.rule(r, now)
	if err != nil {
		return "", nil, err
	}
	sms, err := a.consent("sms")
	if err != nil {
		return "", nil, err
	}
	email, err := a.consent("email")
	if err != nil {
		return "", nil, err
	}

	pattern := a.add(nonGSMPattern())

	// MATERIALIZED makes Postgres evaluate the two consent predicates once
	// per audience row. Without it the planner folds them into every FILTER
	// below and runs each subquery two or three times over.
	//
	// GROUPING SETS gives the audience's totals (one row, even for an empty
	// audience) and one row per language present from the same pass, so the
	// per-language numbers always add up to the totals.
	return `WITH audience AS MATERIALIZED (
	          SELECT c.language, char_length(c.first_name) AS name_len, ` + nonGSMName("c.first_name", pattern) + ` AS non_gsm,
	                 ` + sms + ` AS sms, ` + email + ` AS email
	          FROM customers c WHERE ` + where + `)
	        SELECT grouping(language) = 0, COALESCE(language, ''), count(*),
	               count(*) FILTER (WHERE sms),
	               count(*) FILTER (WHERE email),
	               count(*) FILTER (WHERE sms AND email),
	               COALESCE(max(name_len) FILTER (WHERE sms), 0),
	               COALESCE(max(name_len) FILTER (WHERE email), 0),
	               count(*) FILTER (WHERE sms AND non_gsm),
	               count(*) FILTER (WHERE email AND non_gsm)
	        FROM audience
	        GROUP BY GROUPING SETS ((), (language))
	        ORDER BY grouping(language) DESC, count(*) DESC, language`, a, nil
}

// Sample returns up to limit (1..10) customers of the audience, for Claude to
// look at. The same seed gives the same customers in the same order, ordered
// by md5(id || seed), so a repeated tool call sees a stable sample while a
// different seed shows different people.
func (s *Store) Sample(ctx context.Context, r segment.Rule, now time.Time, limit int, seed string) ([]SampleCustomer, error) {
	if limit < 1 || limit > maxSample {
		return nil, fmt.Errorf("%w: sample limit must be between 1 and %d, got %d", ErrInvalidArgument, maxSample, limit)
	}
	if len(seed) > maxSeedBytes || strings.ContainsRune(seed, 0) {
		return nil, fmt.Errorf("%w: sample seed must be text of at most %d bytes", ErrInvalidArgument, maxSeedBytes)
	}

	var a args
	where, err := a.rule(r, now)
	if err != nil {
		return nil, err
	}
	cols, err := a.sampleColumns()
	if err != nil {
		return nil, err
	}
	seedP, limitP := a.add(seed), a.add(limit)

	// Pick the customers first and describe only those: the per-customer
	// subqueries in the column list must not run for the whole audience.
	order := `md5(c.id::text || ` + seedP + `::text), c.id`
	q := `SELECT ` + cols + ` FROM (SELECT c.* FROM customers c WHERE ` + where +
		` ORDER BY ` + order + ` LIMIT ` + limitP + `) c ORDER BY ` + order

	out, err := s.querySamples(ctx, q, a)
	if err != nil {
		return nil, fmt.Errorf("store: sample audience: %w", err)
	}
	return out, nil
}

// FindCustomers looks up to limit (1..5) customers by exact email, exact phone
// number, or a case-insensitive prefix of the first and last name ("Ayşe",
// "Yılm", "Ayşe Yılmaz"). Results are masked like [Store.Sample]'s.
func (s *Store) FindCustomers(ctx context.Context, query string, limit int) ([]SampleCustomer, error) {
	if limit < 1 || limit > maxFind {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d, got %d", ErrInvalidArgument, maxFind, limit)
	}
	query = strings.TrimSpace(query)
	switch {
	case query == "":
		return nil, fmt.Errorf("%w: query is empty", ErrInvalidArgument)
	case len([]rune(query)) > maxQueryRunes:
		return nil, fmt.Errorf("%w: query is longer than %d characters", ErrInvalidArgument, maxQueryRunes)
	case strings.ContainsRune(query, 0):
		return nil, fmt.Errorf("%w: query contains a NUL character", ErrInvalidArgument)
	}

	var a args
	cols, err := a.sampleColumns()
	if err != nil {
		return nil, err
	}
	cond := lookupCondition(&a, query)
	limitP := a.add(limit)
	// COLLATE "C" so the order does not depend on how the database was created.
	q := `SELECT ` + cols + ` FROM customers c WHERE ` + cond +
		` ORDER BY c.last_name COLLATE "C", c.first_name COLLATE "C", c.id LIMIT ` + limitP

	out, err := s.querySamples(ctx, q, a)
	if err != nil {
		return nil, fmt.Errorf("store: find customers: %w", err)
	}
	return out, nil
}

// Export returns up to limit (1..1000) recipients of the audience who have
// consented to channel, ordered by id and starting after the id given (use
// uuid.Nil for the first page). The next page is asked for with the last id
// of this one, so pages stay stable while customers are added or opt out.
func (s *Store) Export(ctx context.Context, r segment.Rule, now time.Time, channel string, after uuid.UUID, limit int) ([]Recipient, error) {
	if limit < 1 || limit > maxExport {
		return nil, fmt.Errorf("%w: export limit must be between 1 and %d, got %d", ErrInvalidArgument, maxExport, limit)
	}
	address, err := addressColumn(channel)
	if err != nil {
		return nil, err
	}

	var a args
	where, err := a.rule(r, now)
	if err != nil {
		return nil, err
	}
	consent, err := a.consent(channel)
	if err != nil {
		return nil, err
	}
	afterP, limitP := a.add(after), a.add(limit)
	q := `SELECT c.id, c.first_name, ` + address + `, c.language FROM customers c WHERE ` + where +
		` AND ` + consent + ` AND c.id > ` + afterP + ` ORDER BY c.id LIMIT ` + limitP

	var out []Recipient
	err = s.read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, q, a...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var rc Recipient
			if err := rows.Scan(&rc.ID, &rc.FirstName, &rc.Address, &rc.Language); err != nil {
				return err
			}
			out = append(out, rc)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("store: export audience: %w", err)
	}
	return out, nil
}

// ConsentedIDs returns those of ids (at most 100) that have consent granted
// on channel right now, in the order asked and without repeats. Unknown ids
// and customers with no consent row are simply absent: consent is opt-in.
func (s *Store) ConsentedIDs(ctx context.Context, channel string, ids []uuid.UUID) ([]uuid.UUID, error) {
	if len(ids) > maxConsentedIDs {
		return nil, fmt.Errorf("%w: at most %d ids per call, got %d", ErrInvalidArgument, maxConsentedIDs, len(ids))
	}
	if err := checkChannel(channel); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	granted := make(map[uuid.UUID]bool, len(ids))
	err := s.read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT customer_id FROM consents WHERE channel = $1 AND granted AND customer_id = ANY($2::uuid[])`,
			channel, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return err
			}
			granted[id] = true
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("store: check consents: %w", err)
	}

	var out []uuid.UUID
	for _, id := range ids {
		if granted[id] {
			out = append(out, id)
			delete(granted, id) // a repeated id is answered once
		}
	}
	return out, nil
}

// SetConsent records that customer id granted or withdrew consent on channel,
// replacing any earlier answer for that channel. It returns ErrNotFound for a
// customer that does not exist.
func (s *Store) SetConsent(ctx context.Context, id uuid.UUID, channel string, granted bool, source string, now time.Time) error {
	if err := checkChannel(channel); err != nil {
		return err
	}
	switch source {
	case "signup", "iys", "preference_center", "api":
	default:
		return fmt.Errorf("%w: unknown consent source %q", ErrInvalidArgument, source)
	}

	err := s.write(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO consents (customer_id, channel, granted, source, updated_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (customer_id, channel) DO UPDATE
			SET granted = EXCLUDED.granted, source = EXCLUDED.source, updated_at = EXCLUDED.updated_at`,
			id, channel, granted, source, now)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgerrForeignKeyViolation {
		return fmt.Errorf("store: set consent: %w: customer %s", ErrNotFound, id)
	}
	if err != nil {
		return fmt.Errorf("store: set consent: %w", err)
	}
	return nil
}

// Cities returns the distinct cities customers live in, in Turkish
// alphabetical order. They feed the segment catalog, so Claude is offered
// exactly the cities that exist.
func (s *Store) Cities(ctx context.Context) ([]string, error) {
	var cities []string
	err := s.read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT city FROM customers`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				return err
			}
			cities = append(cities, c)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("store: list cities: %w", err)
	}
	// Sorted here, not by the database: its collation depends on how the
	// cluster was created, and Turkish order (Ç after C, ı before İ) is what
	// a person reading the list expects.
	collate.New(language.Turkish).SortStrings(cities)
	return cities, nil
}

// checkChannel rejects a channel the CRM has no consents for.
func checkChannel(channel string) error {
	_, err := addressColumn(channel)
	return err
}

// addressColumn maps a channel to the column its messages are sent to. It is
// also the allow-list of channels.
func addressColumn(channel string) (string, error) {
	switch channel {
	case "sms":
		return "c.phone", nil
	case "email":
		return "c.email", nil
	}
	return "", fmt.Errorf("%w: unknown channel %q", ErrInvalidArgument, channel)
}

// querySamples runs a query built on [args.sampleColumns] and maps its rows.
func (s *Store) querySamples(ctx context.Context, q string, a args) ([]SampleCustomer, error) {
	var out []SampleCustomer
	err := s.read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, q, a...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c SampleCustomer
			var lastName string
			if err := rows.Scan(&c.ID, &c.FirstName, &lastName, &c.City, &c.District, &c.Email, &c.Phone,
				&c.SMSConsent, &c.EmailConsent, &c.LastCartAdd, &c.LastPurchase, &c.Language); err != nil {
				return err
			}
			c.LastInitial = initial(lastName)
			c.Email, c.Phone = logging.MaskEmail(c.Email), logging.MaskPhone(c.Phone)
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

// initial returns the first character of a name.
func initial(name string) string {
	for _, r := range name {
		return string(r)
	}
	return ""
}

// args collects the arguments of one query and numbers its placeholders.
type args []any

// add appends v and returns its placeholder.
func (a *args) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

// rule compiles r, continuing the placeholder numbering.
func (a *args) rule(r segment.Rule, now time.Time) (string, error) {
	where, rargs, err := segmentsql.Compile(r, now, len(*a))
	if err != nil {
		return "", fmt.Errorf("store: %w", err)
	}
	*a = append(*a, rargs...)
	return where, nil
}

// consent returns the "has granted channel" predicate, continuing the numbering.
func (a *args) consent(channel string) (string, error) {
	pred, cargs, err := segmentsql.ConsentPredicate(channel, len(*a))
	if err != nil {
		return "", fmt.Errorf("store: %w", err)
	}
	*a = append(*a, cargs...)
	return pred, nil
}

// sampleColumns returns the select list that [Store.querySamples] scans: the
// customer's identity, both consents, and the time of their latest cart_add
// and purchase.
func (a *args) sampleColumns() (string, error) {
	sms, err := a.consent("sms")
	if err != nil {
		return "", err
	}
	email, err := a.consent("email")
	if err != nil {
		return "", err
	}
	last := func(eventType string) string {
		return `(SELECT max(e.occurred_at) FROM customer_events e WHERE e.customer_id = c.id AND e.type = ` + a.add(eventType) + `)`
	}
	return `c.id, c.first_name, c.last_name, c.city, COALESCE(c.district, ''), c.email, c.phone, ` +
		sms + `, ` + email + `, ` + last("cart_add") + `, ` + last("purchase") + `, COALESCE(c.language, '')`, nil
}
