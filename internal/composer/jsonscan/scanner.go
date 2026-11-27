// Package jsonscan turns the streamed fragments of one JSON object, the input
// of Claude's propose_campaign tool, into the text of chosen string fields as
// the fragments arrive, so the UI can print the copy while it is written.
//
// It is a reader and never a validator. The final input is decoded strictly
// elsewhere; the scanner only has to be right about the fields it reports,
// and to never show a character that is not yet whole.
package jsonscan

import (
	"encoding/json"
	"fmt"
)

// Update is the state of one field after a fragment. Text is the whole
// decoded value so far, not just what is new, so applying an update twice is
// harmless.
type Update struct {
	Field string
	Text  string
	// Done is true once, when the closing quote has arrived.
	Done bool
}

type state int

const (
	sObject   state = iota // before the opening brace
	sKeyOrEnd              // after "{"
	sKey                   // inside a key
	sColon                 // after a key
	sValue                 // before a value
	sField                 // inside a value we report
	sString                // inside a string we skip
	sNested                // inside an object or array we skip
	sLiteral               // inside a number, true, false or null
	sAfter                 // after a value
	sNextKey               // after a comma
	sEnd                   // after the closing brace
)

// maxKeyBytes bounds a key: no real field name comes near it, and an endless
// one would only grow memory.
const maxKeyBytes = 256

// maxLiteralBytes bounds a skipped number, true, false or null.
const maxLiteralBytes = 64

// Scanner reads one JSON object from fragments fed in order. It is not safe
// for concurrent use.
type Scanner struct {
	want map[string]bool
	done map[string]bool
	err  error
	pos  int // bytes consumed, for error messages

	st  state
	dec decoder
	key string

	field   string // the reported field being decoded
	emitted int    // length of dec.out at the last update, to skip no-op ones

	// Skipping state, for sString and sNested.
	depth    int
	inStr    bool
	escaping bool
	lit      []byte // a number, true, false or null being skipped

	updates []Update // collected by the current Feed
}

// New returns a Scanner that reports the given top-level string fields.
// Everything else, nested objects and arrays included, is skipped.
func New(fields ...string) *Scanner {
	want := make(map[string]bool, len(fields))
	for _, f := range fields {
		want[f] = true
	}
	return &Scanner{want: want, done: make(map[string]bool)}
}

// Feed consumes the next fragment and returns what changed: at most one
// Update per field. A fragment may end anywhere, inside an escape, between
// the halves of a surrogate pair or inside a multi-byte character; the
// incomplete part is held back until the rest arrives. After a syntax error
// (see Err) Feed returns nothing.
func (s *Scanner) Feed(fragment string) []Update {
	if s.err != nil {
		return nil
	}
	s.updates = nil
	for i := 0; i < len(fragment) && s.err == nil; i++ {
		s.pos++
		s.step(fragment[i])
	}
	if s.st == sField && len(s.dec.out) != s.emitted {
		s.updates = append(s.updates, Update{Field: s.field, Text: string(s.dec.out)})
		s.emitted = len(s.dec.out)
	}
	return s.updates
}

// Err returns the first syntax error, or nil. Input that merely ends early is
// not an error: more may follow.
func (s *Scanner) Err() error { return s.err }

func (s *Scanner) fail(format string, args ...any) {
	s.err = fmt.Errorf("jsonscan: byte %d: %s", s.pos, fmt.Sprintf(format, args...))
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// step consumes one byte.
func (s *Scanner) step(b byte) {
	switch s.st {
	case sObject:
		switch {
		case isSpace(b):
		case b == '{':
			s.st = sKeyOrEnd
		default:
			s.fail("expected an object, found %q", b)
		}

	case sKeyOrEnd, sNextKey:
		switch {
		case isSpace(b):
		case b == '"':
			s.dec.reset()
			s.st = sKey
		case b == '}' && s.st == sKeyOrEnd:
			s.st = sEnd
		default:
			s.fail("expected a key, found %q", b)
		}

	case sKey:
		closed, err := s.dec.feed(b)
		switch {
		case err != nil:
			s.fail("%v", err)
		case len(s.dec.out) > maxKeyBytes:
			s.fail("key longer than %d bytes", maxKeyBytes)
		case closed:
			s.key = string(s.dec.out)
			s.st = sColon
		}

	case sColon:
		switch {
		case isSpace(b):
		case b == ':':
			s.st = sValue
		default:
			s.fail("expected ':', found %q", b)
		}

	case sValue:
		s.value(b)

	case sField:
		closed, err := s.dec.feed(b)
		switch {
		case err != nil:
			s.fail("%v", err)
		case closed:
			s.done[s.field] = true
			s.updates = append(s.updates, Update{Field: s.field, Text: string(s.dec.out), Done: true})
			s.emitted = 0
			s.st = sAfter
		}

	case sString:
		if s.skipStringByte(b) {
			s.st = sAfter
		}

	case sNested:
		s.skipNestedByte(b)

	case sLiteral:
		if isLiteralByte(b) {
			if s.lit = append(s.lit, b); len(s.lit) > maxLiteralBytes {
				s.fail("literal longer than %d bytes", maxLiteralBytes)
			}
			return
		}
		if !json.Valid(s.lit) {
			s.fail("invalid literal %q", s.lit)
			return
		}
		s.st = sAfter
		s.step(b)

	case sAfter:
		switch {
		case isSpace(b):
		case b == ',':
			s.st = sNextKey
		case b == '}':
			s.st = sEnd
		default:
			s.fail("expected ',' or '}', found %q", b)
		}

	case sEnd:
		if !isSpace(b) {
			s.fail("data after the object")
		}
	}
}

// value starts a value, choosing between decoding it and skipping it.
func (s *Scanner) value(b byte) {
	switch {
	case isSpace(b):
	case b == '"':
		if s.want[s.key] && !s.done[s.key] {
			// A repeated key is skipped, so a field is Done only once.
			s.field = s.key
			s.dec.reset()
			s.emitted = 0
			s.st = sField
			return
		}
		s.inStr, s.escaping = true, false
		s.st = sString
	case b == '{' || b == '[':
		s.depth, s.inStr, s.escaping = 1, false, false
		s.st = sNested
	case b == '-' || (b >= '0' && b <= '9') || b == 't' || b == 'f' || b == 'n':
		s.lit = append(s.lit[:0], b)
		s.st = sLiteral
	default:
		s.fail("expected a value, found %q", b)
	}
}

// skipStringByte consumes a byte of a string being skipped and reports whether
// the string ended. Bytes of a multi-byte character never equal a quote or a
// backslash, so no decoding is needed.
func (s *Scanner) skipStringByte(b byte) (ended bool) {
	switch {
	case s.escaping:
		s.escaping = false
	case b == '\\':
		s.escaping = true
	case b == '"':
		return true
	}
	return false
}

// skipNestedByte consumes a byte of an object or array being skipped. It only
// counts brackets outside strings, which is all it takes to find the end.
func (s *Scanner) skipNestedByte(b byte) {
	if s.inStr {
		if s.skipStringByte(b) {
			s.inStr = false
		}
		return
	}
	switch b {
	case '"':
		s.inStr, s.escaping = true, false
	case '{', '[':
		s.depth++
	case '}', ']':
		s.depth--
		if s.depth == 0 {
			s.st = sAfter
		}
	}
}

func isLiteralByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '+' || b == '-' || b == '.'
}
