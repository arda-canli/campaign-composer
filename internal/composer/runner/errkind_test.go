package runner_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
)

// A log line names the kind of an error and never quotes it: a database error
// can carry the row it refused, which holds the copy.
func TestErrKindNamesTheKindAndNeverTheText(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"nothing", nil, ""},
		{"a lost lease", fmt.Errorf("finish: %w", &store.LeaseError{Reason: store.LeaseLost}), "lease_lease_lost"},
		{"a postgres error", fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23505", Message: "Failing row contains (Sepet hatırlatma)"}), "pg_23505"},
		{"a deadline", fmt.Errorf("query: %w", context.DeadlineExceeded), "deadline_exceeded"},
		{"a cancellation", fmt.Errorf("query: %w", context.Canceled), "canceled"},
		{"anything else, by the type at the bottom", fmt.Errorf("a: %w", fmt.Errorf("b: %w", errors.New("Sepet hatırlatma"))), "*errors.errorString"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := runner.ErrKind(tc.err); got != tc.want {
				t.Errorf("ErrKind = %q, want %q", got, tc.want)
			}
		})
	}
}
