package sender

import "github.com/arda-canli/campaign-composer/internal/campaign/domain"

// Pending reports how many callers wait in ch's open batch and how many
// distinct customers they stand for. Tests use it to know that every caller
// has joined before they fire the window, instead of sleeping.
func (b *ConsentBatcher) Pending(ch domain.Channel) (waiters, distinct int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	open := b.open[ch]
	if open == nil {
		return 0, 0
	}
	return open.waiters, len(open.ids)
}
