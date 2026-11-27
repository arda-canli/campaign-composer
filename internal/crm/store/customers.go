package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// CustomerCount returns how many customers the CRM holds, whatever they have
// consented to. The audience schema reports it so Claude knows the scale it is
// segmenting.
func (s *Store) CustomerCount(ctx context.Context) (int, error) {
	var n int
	err := s.read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM customers`).Scan(&n)
	})
	if err != nil {
		return 0, fmt.Errorf("store: count customers: %w", err)
	}
	return n, nil
}
