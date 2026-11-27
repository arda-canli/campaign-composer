package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/platform/logging"
)

// decode parses one JSON log line per non-empty output line.
func decode(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestNewWritesJSONWithServiceAttribute(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Level: slog.LevelInfo, Format: "json", Service: "crm"})

	log.Info("hello", "k", "v")

	recs := decode(t, &buf)
	if len(recs) != 1 {
		t.Fatalf("got %d records, want 1", len(recs))
	}
	r := recs[0]
	if r["service"] != "crm" || r["msg"] != "hello" || r["level"] != "INFO" || r["k"] != "v" {
		t.Errorf("record = %v", r)
	}
	if _, ok := r["time"]; !ok {
		t.Errorf("record lacks time: %v", r)
	}
}

func TestNewOmitsServiceWhenEmpty(t *testing.T) {
	var buf bytes.Buffer
	logging.New(&buf, logging.Options{Format: "json"}).Info("x")
	if _, ok := decode(t, &buf)[0]["service"]; ok {
		t.Error("service attribute should be absent when Options.Service is empty")
	}
}

func TestNewTextFormat(t *testing.T) {
	var buf bytes.Buffer
	logging.New(&buf, logging.Options{Format: "text", Service: "app"}).Info("hello")
	out := buf.String()
	if !strings.Contains(out, "service=app") || !strings.Contains(out, "msg=hello") {
		t.Errorf("text output = %q", out)
	}
	if strings.HasPrefix(out, "{") {
		t.Errorf("text format produced JSON: %q", out)
	}
}

func TestNewHonoursLevel(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Level: slog.LevelWarn, Format: "json"})
	log.Info("dropped")
	log.Warn("kept")
	recs := decode(t, &buf)
	if len(recs) != 1 || recs[0]["msg"] != "kept" {
		t.Errorf("records = %v, want only the warning", recs)
	}
}

func TestContextAttributesAppearOnRecordsLoggedWithThatContext(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Format: "json", Service: "app"})

	ctx := logging.WithAttrs(context.Background(), slog.String("request_id", "req-1"))
	log.InfoContext(ctx, "with ctx")
	log.InfoContext(context.Background(), "without ctx")

	recs := decode(t, &buf)
	if recs[0]["request_id"] != "req-1" {
		t.Errorf("record with ctx = %v, want request_id", recs[0])
	}
	if _, ok := recs[1]["request_id"]; ok {
		t.Errorf("record without ctx leaked request_id: %v", recs[1])
	}
}

func TestWithAttrsAccumulatesWithoutMutatingParent(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Format: "json"})

	parent := logging.WithAttrs(context.Background(), slog.String("request_id", "r1"))
	child := logging.WithAttrs(parent, slog.String("campaign_id", "c1"))

	log.InfoContext(child, "child")
	log.InfoContext(parent, "parent")

	recs := decode(t, &buf)
	if recs[0]["request_id"] != "r1" || recs[0]["campaign_id"] != "c1" {
		t.Errorf("child record = %v, want both attributes", recs[0])
	}
	if _, ok := recs[1]["campaign_id"]; ok {
		t.Errorf("parent record gained the child's attribute: %v", recs[1])
	}
}

func TestWithAttrsReplacesAttributeWithSameKey(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Format: "json"})

	ctx := logging.WithAttrs(context.Background(), slog.String("campaign_id", "old"))
	ctx = logging.WithAttrs(ctx, slog.String("campaign_id", "new"))
	log.InfoContext(ctx, "x")

	// A duplicate key would make the JSON line ambiguous for log processors.
	if got := strings.Count(buf.String(), "campaign_id"); got != 1 {
		t.Errorf("campaign_id appears %d times in %s, want once", got, buf.String())
	}
	if decode(t, &buf)[0]["campaign_id"] != "new" {
		t.Errorf("output = %s, want the newest value", buf.String())
	}
}

func TestSiblingContextsDoNotShareBackingArray(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Format: "json"})

	base := logging.WithAttrs(context.Background(), slog.String("a", "1"), slog.String("b", "2"))
	left := logging.WithAttrs(base, slog.String("side", "left"))
	right := logging.WithAttrs(base, slog.String("side", "right"))

	log.InfoContext(left, "l")
	log.InfoContext(right, "r")

	recs := decode(t, &buf)
	if recs[0]["side"] != "left" || recs[1]["side"] != "right" {
		t.Errorf("sibling contexts interfered: %v", recs)
	}
}

func TestContextAttributesSurviveWithAndWithGroup(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Format: "json"}).With("component", "sender")
	ctx := logging.WithAttrs(context.Background(), slog.String("request_id", "r9"))

	log.InfoContext(ctx, "plain")
	log.WithGroup("g").InfoContext(ctx, "grouped", "k", "v")

	recs := decode(t, &buf)
	if recs[0]["request_id"] != "r9" || recs[0]["component"] != "sender" {
		t.Errorf("With record = %v", recs[0])
	}
	g, ok := recs[1]["g"].(map[string]any)
	if !ok || g["k"] != "v" {
		t.Fatalf("grouped record = %v", recs[1])
	}
	// Context attributes land inside the open group: that is how slog scopes
	// every attribute added after WithGroup, and it keeps the handler simple.
	if g["request_id"] != "r9" {
		t.Errorf("grouped record = %v, want request_id present", recs[1])
	}
}

func TestPhoneAndEmailAreMaskedInOutput(t *testing.T) {
	const (
		phone = "+905551234567"
		email = "elif.kaya@example.com"
	)
	for _, format := range []string{"json", "text"} {
		var buf bytes.Buffer
		log := logging.New(&buf, logging.Options{Format: format})
		log.Info("sending", "to", logging.Phone(phone), "email", logging.Email(email),
			slog.Group("recipient", slog.Any("phone", logging.Phone(phone))))
		out := buf.String()
		if strings.Contains(out, phone) || strings.Contains(out, "elif.kaya") {
			t.Errorf("%s output leaked PII: %s", format, out)
		}
		if !strings.Contains(out, "+90555*****67") || !strings.Contains(out, "e***@example.com") {
			t.Errorf("%s output lacks masked values: %s", format, out)
		}
	}
}

func TestPhoneAndEmailStringIsMasked(t *testing.T) {
	// An accidental fmt.Errorf("%v", phone) must not leak either.
	if got := fmt.Sprint(logging.Phone("+905551234567")); got != "+90555*****67" {
		t.Errorf("Phone = %q", got)
	}
	if got := fmt.Sprint(logging.Email("elif.kaya@example.com")); got != "e***@example.com" {
		t.Errorf("Email = %q", got)
	}
}

func TestMaskPhone(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"turkish mobile", "+905551234567", "+90555*****67"},
		{"empty", "", "***"},
		{"one rune", "1", "***"},
		{"eight runes is too short", "12345678", "***"},
		{"nine runes keeps first six and last two", "123456789", "123456*89"},
		{"ten runes", "1234567890", "123456**90"},
		{"non-ascii digits are counted as runes", "٠١٢٣٤٥٦٧٨٩", "٠١٢٣٤٥**٨٩"},
		{"formatting characters are masked too", "+90 555 123 45 67", "+90 55*********67"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := logging.MaskPhone(tc.in); got != tc.want {
				t.Errorf("MaskPhone(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestMaskEmail(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "elif.kaya@example.com", "e***@example.com"},
		{"turkish lowercase first letter", "çağla@example.com", "ç***@example.com"},
		{"turkish dotted capital", "İlker@example.com", "İ***@example.com"},
		{"cjk local part", "田中@example.jp", "田***@example.jp"},
		{"single rune local part", "a@b.c", "a***@b.c"},
		{"empty", "", "***"},
		{"no at sign", "not-an-email", "***"},
		{"empty local part", "@example.com", "***"},
		{"multiple at signs mask the whole local part", "x@secret@example.com", "x***@example.com"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := logging.MaskEmail(tc.in); got != tc.want {
				t.Errorf("MaskEmail(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseLevel(t *testing.T) {
	tests := []struct {
		in      string
		want    slog.Level
		wantErr bool
	}{
		{"debug", slog.LevelDebug, false},
		{"INFO", slog.LevelInfo, false},
		{"Warn", slog.LevelWarn, false},
		{"warning", slog.LevelInfo, true},
		{"error", slog.LevelError, false},
		{" info ", slog.LevelInfo, false},
		{"", slog.LevelInfo, true},
		{"trace", slog.LevelInfo, true},
	}
	for _, tc := range tests {
		got, err := logging.ParseLevel(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseLevel(%q) err = %v, wantErr %v", tc.in, err, tc.wantErr)
		}
		if err == nil && got != tc.want {
			t.Errorf("ParseLevel(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestConcurrentLoggingWithContextIsRaceFree(t *testing.T) {
	var mu sync.Mutex
	var buf bytes.Buffer
	log := logging.New(lockedWriter{&mu, &buf}, logging.Options{Format: "json"})

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := logging.WithAttrs(context.Background(), slog.Int("worker", i))
			for range 20 {
				log.InfoContext(ctx, "tick")
			}
		}()
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if got := len(decode(t, &buf)); got != 160 {
		t.Errorf("got %d records, want 160", got)
	}
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func TestOptionsZeroValueIsUsable(t *testing.T) {
	var buf bytes.Buffer
	logging.New(&buf, logging.Options{}).Info("zero")
	if diff := cmp.Diff("zero", decode(t, &buf)[0]["msg"]); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}
