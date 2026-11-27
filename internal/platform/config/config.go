// Package config loads typed settings from environment variables and reports
// every problem at once, so a misconfigured deployment is fixed in one pass
// instead of one startup failure at a time.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

const redacted = "[redacted]"

// Secret is a string that must never reach logs, error messages or JSON.
// Every formatting path returns a placeholder; the raw value is only
// available through Value, which makes each use deliberate and greppable.
type Secret string

// Value returns the raw secret.
func (s Secret) Value() string { return string(s) }

// String returns "[redacted]" for a non-empty secret and "" for an empty one,
// so an unset secret is still visibly unset.
func (s Secret) String() string {
	if s == "" {
		return ""
	}
	return redacted
}

// GoString covers the %#v verb, which would otherwise print the raw string.
func (s Secret) GoString() string { return s.String() }

// LogValue implements slog.LogValuer.
func (s Secret) LogValue() slog.Value { return slog.StringValue(s.String()) }

// MarshalText keeps a Secret out of JSON, e.g. when a config struct is dumped
// for debugging.
func (s Secret) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Loader reads settings through an injected getenv function and accumulates
// problems instead of failing on the first one. Typical use: call the typed
// getters for every setting, then check Err once.
type Loader struct {
	getenv func(string) string
	errs   []error
}

// New returns a Loader reading from getenv (usually os.Getenv). Values are
// trimmed of surrounding whitespace; an empty value counts as unset.
func New(getenv func(string) string) *Loader {
	return &Loader{getenv: getenv}
}

func (l *Loader) lookup(key string) string {
	return strings.TrimSpace(l.getenv(key))
}

func (l *Loader) fail(format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf(format, args...))
}

// String returns the value of key, or def when it is unset.
func (l *Loader) String(key, def string) string {
	if v := l.lookup(key); v != "" {
		return v
	}
	return def
}

// Required returns the value of key and records a problem when it is unset.
func (l *Loader) Required(key string) string {
	v := l.lookup(key)
	if v == "" {
		l.fail("%s is required", key)
	}
	return v
}

// Secret returns the value of key as a Secret. If required is true, an unset
// key records a problem.
func (l *Loader) Secret(key string, required bool) Secret {
	v := l.lookup(key)
	if v == "" && required {
		l.fail("%s is required", key)
	}
	return Secret(v)
}

// Int returns key parsed as an integer, or def when unset. A malformed value
// records a problem and yields def.
func (l *Loader) Int(key string, def int) int {
	v := l.lookup(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.fail("%s: not an integer: %q", key, v)
		return def
	}
	return n
}

// Float returns key parsed as a float, or def when unset. A malformed value
// records a problem and yields def.
func (l *Loader) Float(key string, def float64) float64 {
	v := l.lookup(key)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		l.fail("%s: not a number: %q", key, v)
		return def
	}
	return f
}

// Bool returns key parsed with strconv.ParseBool, or def when unset. A
// malformed value records a problem and yields def.
func (l *Loader) Bool(key string, def bool) bool {
	v := l.lookup(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		l.fail("%s: not a boolean: %q", key, v)
		return def
	}
	return b
}

// Duration returns key parsed with time.ParseDuration, or def when unset. A
// malformed value records a problem and yields def.
func (l *Loader) Duration(key string, def time.Duration) time.Duration {
	v := l.lookup(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		l.fail("%s: not a duration: %q", key, v)
		return def
	}
	return d
}

// OneOf returns the value of key if it is one of allowed, or def when unset.
// A value outside the set records a problem and yields def.
func (l *Loader) OneOf(key, def string, allowed ...string) string {
	v := l.lookup(key)
	if v == "" {
		return def
	}
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	l.fail("%s: must be one of %s (got %q)", key, strings.Join(allowed, ", "), v)
	return def
}

// Err returns every recorded problem joined in call order, or nil if there
// were none.
func (l *Loader) Err() error {
	return errors.Join(l.errs...)
}
