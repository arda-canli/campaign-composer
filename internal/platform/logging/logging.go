// Package logging builds the service logger: structured slog output, request
// scoped attributes carried through context, and masking of personal data.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"unicode/utf8"
)

// Options configures New.
type Options struct {
	// Level is the minimum level that is logged.
	Level slog.Level
	// Format is "json" (default) or "text".
	Format string
	// Service is added to every record as service=<Service> when non-empty.
	Service string
}

// New returns a logger writing to w. Records logged with a context built by
// WithAttrs carry that context's attributes.
func New(w io.Writer, o Options) *slog.Logger {
	hopts := &slog.HandlerOptions{Level: o.Level}
	var h slog.Handler
	if o.Format == "text" {
		h = slog.NewTextHandler(w, hopts)
	} else {
		h = slog.NewJSONHandler(w, hopts)
	}
	log := slog.New(contextHandler{Handler: h})
	if o.Service != "" {
		log = log.With(slog.String("service", o.Service))
	}
	return log
}

// ParseLevel converts "debug", "info", "warn" or "error" (any case) to a
// slog.Level.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("unknown log level %q (want debug, info, warn or error)", s)
	}
}

type ctxKey struct{}

// WithAttrs returns a context whose attributes are added to every record
// logged with it (via the *Context logger methods). An attribute whose key is
// already present replaces the earlier one, so a log line never carries
// duplicate keys.
func WithAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	if len(attrs) == 0 {
		return ctx
	}
	prev, _ := ctx.Value(ctxKey{}).([]slog.Attr)

	// Always build a fresh slice: contexts are shared between goroutines and
	// sibling contexts must never alias one backing array.
	merged := make([]slog.Attr, 0, len(prev)+len(attrs))
	for _, p := range prev {
		if !hasKey(attrs, p.Key) {
			merged = append(merged, p)
		}
	}
	merged = append(merged, attrs...)
	return context.WithValue(ctx, ctxKey{}, merged)
}

func hasKey(attrs []slog.Attr, key string) bool {
	for _, a := range attrs {
		if a.Key == key {
			return true
		}
	}
	return false
}

// contextHandler decorates a handler so attributes stored in the context
// reach the output without every call site repeating them.
type contextHandler struct{ slog.Handler }

func (h contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if attrs, ok := ctx.Value(ctxKey{}).([]slog.Attr); ok && len(attrs) > 0 {
		// Clone before adding: Record values may share their backing storage.
		r = r.Clone()
		r.AddAttrs(attrs...)
	}
	return h.Handler.Handle(ctx, r)
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{Handler: h.Handler.WithAttrs(attrs)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{Handler: h.Handler.WithGroup(name)}
}

// Phone is a phone number that logs masked.
type Phone string

// LogValue implements slog.LogValuer.
func (p Phone) LogValue() slog.Value { return slog.StringValue(MaskPhone(string(p))) }

// String returns the masked number, so an accidental %v in an error message
// does not leak it either. Use string(p) for the raw value.
func (p Phone) String() string { return MaskPhone(string(p)) }

// Email is an email address that logs masked.
type Email string

// LogValue implements slog.LogValuer.
func (e Email) LogValue() slog.Value { return slog.StringValue(MaskEmail(string(e))) }

// String returns the masked address. Use string(e) for the raw value.
func (e Email) String() string { return MaskEmail(string(e)) }

const maskedAll = "***"

// MaskPhone keeps the first six and last two runes of s and replaces the
// rest with '*': "+905551234567" becomes "+90555*****67". Anything shorter
// than nine runes is fully masked, because keeping eight of them would reveal
// most of the number.
func MaskPhone(s string) string {
	runes := []rune(s)
	const keepHead, keepTail = 6, 2
	if len(runes) < keepHead+keepTail+1 {
		return maskedAll
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(string(runes[:keepHead]))
	b.WriteString(strings.Repeat("*", len(runes)-keepHead-keepTail))
	b.WriteString(string(runes[len(runes)-keepTail:]))
	return b.String()
}

// MaskEmail keeps the first rune of the local part and the whole domain:
// "elif.kaya@example.com" becomes "e***@example.com". Input without an '@' or
// with an empty local part is fully masked. The last '@' separates the
// domain, so a local part containing '@' is still hidden entirely.
func MaskEmail(s string) string {
	at := strings.LastIndexByte(s, '@')
	if at <= 0 {
		return maskedAll
	}
	first, _ := utf8.DecodeRuneInString(s)
	return string(first) + maskedAll + s[at:]
}
