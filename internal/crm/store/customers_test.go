package store_test

import (
	"testing"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
)

func TestCustomerCount(t *testing.T) {
	t.Run("counts every customer, consented or not", func(t *testing.T) {
		s, _ := standard(t)

		got, err := s.CustomerCount(t.Context())

		if err != nil || got != len(crmtest.Standard()) {
			t.Errorf("CustomerCount = %d, %v; want %d", got, err, len(crmtest.Standard()))
		}
	})

	t.Run("an empty database has none", func(t *testing.T) {
		got, err := store.New(crmtest.NewPool(t)).CustomerCount(t.Context())

		if err != nil || got != 0 {
			t.Errorf("CustomerCount = %d, %v; want 0", got, err)
		}
	})
}
