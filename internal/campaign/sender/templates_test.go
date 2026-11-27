package sender

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/content"
)

// loads counts calls of a loader and lets a test hold them open.
type loads struct {
	n       atomic.Int64
	release chan struct{} // nil: never hold
	fail    atomic.Bool
}

func (l *loads) load(ctx context.Context, id uuid.UUID) (templateSet, error) {
	l.n.Add(1)
	if l.release != nil {
		select {
		case <-l.release:
		case <-ctx.Done():
			return templateSet{}, ctx.Err()
		}
	}
	if l.fail.Load() {
		return templateSet{}, errors.New("database is down")
	}
	set, err := parseTemplates("Selam {{first_name}}", "Konu", "Gövde", content.DefaultVars())
	return set, err
}

// waiters is how many callers are attached to id's entry.
func (c *templateCache) waitersOf(id uuid.UUID) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[id]; e != nil {
		return e.waiters
	}
	return 0
}

func (c *templateCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func (c *templateCache) has(id uuid.UUID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[id] != nil
}

func TestTemplateCache_LoadsOnceForRepeatedGets(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	l := &loads{}
	c := newTemplateCache(8, l.load)
	id := uuid.New()

	for range 5 {
		set, err := c.get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if got := set.sms.Render(map[string]string{"first_name": "Elif"}); got != "Selam Elif" {
			t.Fatalf("rendered %q", got)
		}
	}

	if n := l.n.Load(); n != 1 {
		t.Errorf("loads = %d, want 1", n)
	}
}

func TestTemplateCache_ConcurrentMissesShareOneLoad(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	l := &loads{release: make(chan struct{})}
	c := newTemplateCache(8, l.load)
	id := uuid.New()

	const n = 50
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.get(t.Context(), id); err != nil {
				t.Error(err)
			}
		}()
	}
	// Hold the load open until every caller is attached to it, so the test
	// really exercises the shared wait and not the cache hit afterwards.
	for c.waitersOf(id) < n {
		if t.Context().Err() != nil {
			t.Fatal("callers never attached")
		}
		runtime.Gosched()
	}
	close(l.release)
	wg.Wait()

	if got := l.n.Load(); got != 1 {
		t.Errorf("loads = %d, want 1 for %d concurrent callers", got, n)
	}
}

func TestTemplateCache_ACallerThatGivesUpDoesNotCancelTheLoadForOthers(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	l := &loads{release: make(chan struct{})}
	c := newTemplateCache(8, l.load)
	id := uuid.New()

	ctx, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() { _, err := c.get(ctx, id); first <- err }()
	second := make(chan error, 1)
	go func() { _, err := c.get(t.Context(), id); second <- err }()
	for c.waitersOf(id) < 2 {
		runtime.Gosched()
	}

	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("the caller that left got %v, want context.Canceled", err)
	}
	close(l.release)

	if err := <-second; err != nil {
		t.Errorf("the other caller got %v: the load must not run under a caller's context", err)
	}
}

func TestTemplateCache_AFailedLoadIsNotCached(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	l := &loads{}
	l.fail.Store(true)
	c := newTemplateCache(8, l.load)
	id := uuid.New()

	if _, err := c.get(t.Context(), id); err == nil {
		t.Fatal("the failure was swallowed")
	}
	l.fail.Store(false)
	_, err := c.get(t.Context(), id)

	if err != nil {
		t.Errorf("second get = %v, want a fresh, successful load", err)
	}
	if n := l.n.Load(); n != 2 {
		t.Errorf("loads = %d, want 2", n)
	}
}

func TestTemplateCache_IsBoundedAndEvictsTheLeastRecentlyUsed(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	l := &loads{}
	c := newTemplateCache(2, l.load)
	a, b, d := uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := c.get(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := c.get(t.Context(), a); err != nil { // a is now more recent than b
		t.Fatal(err)
	}
	if _, err := c.get(t.Context(), d); err != nil {
		t.Fatal(err)
	}

	if c.size() != 2 {
		t.Errorf("size = %d, want 2", c.size())
	}
	if !c.has(a) || !c.has(d) || c.has(b) {
		t.Errorf("kept a=%v b=%v d=%v; want b evicted", c.has(a), c.has(b), c.has(d))
	}
}

func TestParseTemplates_NamesTheFieldThatDoesNotParse(t *testing.T) {
	_, err := parseTemplates("ok", "{{nope}}", "ok", content.DefaultVars())

	if !errors.Is(err, errInvalidTemplate) {
		t.Fatalf("err = %v, want errInvalidTemplate", err)
	}
	if want := content.FieldEmailSubject; !strings.Contains(err.Error(), want) {
		t.Errorf("err = %q, want it to name %s", err, want)
	}
}
