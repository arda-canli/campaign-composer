package sender

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/content"
)

const (
	// templateCacheSize is how many campaigns' parsed templates are kept. A
	// campaign's messages are worked together, so even a busy deployment has
	// a handful of campaigns in flight; 256 is generous, and a miss only costs
	// one read and a parse.
	templateCacheSize = 256
	// templateLoadTimeout bounds one cache fill, which no waiter's context
	// controls (see get).
	templateLoadTimeout = 5 * time.Second
)

// errInvalidTemplate marks a campaign whose copy does not parse. Approval
// validates every template, so this means data was changed behind its back;
// the worker fails the message instead of sending text it cannot trust.
var errInvalidTemplate = errors.New("campaign template does not parse")

// templateSet is a campaign's parsed copy. Content is immutable once a
// campaign is approved, which is what makes caching it safe.
type templateSet struct {
	sms, subject, body content.Template
	// alt is the parsed alternate-language copy, nil when the campaign has
	// none. It lives in the same cache entry as the primary set, so one load
	// serves both. campaign carries the texts and languages domain.CopyFor
	// selects with (D-024).
	alt      *templateSet
	campaign domain.Campaign
}

// forMessage picks the set a message in language is rendered with, by the
// same domain.CopyFor the materialise guard uses. The alternate is chosen only
// when CopyFor returns its language, which it does for a whole channel or not
// at all, so fields of the two sets are never mixed.
func (s templateSet) forMessage(language string, ch domain.Channel) templateSet {
	if s.alt != nil && domain.CopyFor(s.campaign, language, ch).Language == s.campaign.AltCopy.Language {
		return *s.alt
	}
	return s
}

// parseCampaign parses a campaign's primary copy and, when it has one, its
// alternate.
func parseCampaign(c domain.Campaign, vars map[string]content.Var) (templateSet, error) {
	set, err := parseTemplates(c.SMSBody, c.EmailSubject, c.EmailBody, vars)
	if err != nil {
		return templateSet{}, err
	}
	set.campaign = c
	if a := c.AltCopy; a != nil {
		alt, err := parseTemplates(a.SMSBody, a.EmailSubject, a.EmailBody, vars)
		if err != nil {
			return templateSet{}, fmt.Errorf("alternate copy: %w", err)
		}
		set.alt = &alt
	}
	return set, nil
}

// parseTemplates parses the three fields of a campaign against the variable
// allow-list.
func parseTemplates(sms, subject, body string, vars map[string]content.Var) (templateSet, error) {
	var set templateSet
	for _, f := range []struct {
		name string
		src  string
		dst  *content.Template
	}{
		{content.FieldSMSBody, sms, &set.sms},
		{content.FieldEmailSubject, subject, &set.subject},
		{content.FieldEmailBody, body, &set.body},
	} {
		tpl, issues := content.Parse(f.src, vars)
		if len(issues) > 0 {
			return templateSet{}, fmt.Errorf("%w: %s: %s", errInvalidTemplate, f.name, issues[0].Message)
		}
		*f.dst = tpl
	}
	return set, nil
}

// templateCache keeps parsed templates by campaign id. It is bounded, evicts
// the least recently used campaign, and loads a missing campaign once however
// many jobs ask at the same time: the first caller starts the load and the
// rest wait for it.
type templateCache struct {
	limit int
	load  func(ctx context.Context, id uuid.UUID) (templateSet, error)

	mu      sync.Mutex
	tick    uint64
	entries map[uuid.UUID]*cacheEntry
}

type cacheEntry struct {
	id       uuid.UUID
	lastUsed uint64
	// waiters counts the callers attached to the entry. Only tests read it,
	// to know that every concurrent caller is waiting on one load before they
	// let it finish; see batch.waiters.
	waiters int

	// set and err are written once, before ready is closed.
	ready chan struct{}
	set   templateSet
	err   error
}

func newTemplateCache(limit int, load func(context.Context, uuid.UUID) (templateSet, error)) *templateCache {
	return &templateCache{limit: limit, load: load, entries: make(map[uuid.UUID]*cacheEntry, limit)}
}

// get returns the templates of campaign id. A caller whose ctx ends stops
// waiting at once, but the load carries on for the others: it runs under its
// own timeout, not under any caller's context. A failed load is not cached,
// so the next caller tries again.
func (c *templateCache) get(ctx context.Context, id uuid.UUID) (templateSet, error) {
	c.mu.Lock()
	c.tick++
	e, ok := c.entries[id]
	if !ok {
		e = &cacheEntry{id: id, ready: make(chan struct{})}
		c.entries[id] = e
		c.evictOldest(e)
		go c.fill(context.WithoutCancel(ctx), e)
	}
	e.lastUsed = c.tick
	e.waiters++
	c.mu.Unlock()

	select {
	case <-e.ready:
		return e.set, e.err
	case <-ctx.Done():
		return templateSet{}, ctx.Err()
	}
}

// evictOldest drops least recently used entries until the cache fits, never
// the entry just added. A scan is fine: it runs on a miss only, over at most
// limit entries.
func (c *templateCache) evictOldest(keep *cacheEntry) {
	for len(c.entries) > c.limit {
		var oldest *cacheEntry
		for _, e := range c.entries {
			if e != keep && (oldest == nil || e.lastUsed < oldest.lastUsed) {
				oldest = e
			}
		}
		if oldest == nil {
			return
		}
		delete(c.entries, oldest.id)
	}
}

// fill loads e. base carries the first caller's values (log attributes, say)
// but not its cancellation.
func (c *templateCache) fill(base context.Context, e *cacheEntry) {
	ctx, cancel := context.WithTimeout(base, templateLoadTimeout)
	defer cancel()
	set, err := c.load(ctx, e.id)

	c.mu.Lock()
	defer c.mu.Unlock()
	e.set, e.err = set, err
	if err != nil && c.entries[e.id] == e {
		delete(c.entries, e.id)
	}
	close(e.ready)
}
