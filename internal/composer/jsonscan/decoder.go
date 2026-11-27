package jsonscan

import (
	"fmt"
	"unicode/utf16"
	"unicode/utf8"
)

type escape int

const (
	escNone      escape = iota
	escBackslash        // after "\"
	escHex              // inside the four digits of "\uXXXX"
)

// decoder decodes the body of one JSON string a byte at a time. out only ever
// holds whole characters: a partial escape, a half of a surrogate pair and the
// leading bytes of a multi-byte character wait in their own fields until the
// rest arrives. That is what lets the UI be shown out at any moment.
//
// Invalid input decodes the way encoding/json decodes it, so the stream and
// the final strict decode agree: a lone surrogate half and each stray byte of
// bad UTF-8 become U+FFFD.
type decoder struct {
	out []byte

	esc  escape
	hex  rune // digits read so far
	nhex int

	hi rune // a high surrogate waiting for its low half, or 0

	pend  [utf8.UTFMax]byte // the start of a multi-byte character
	npend int
}

func (d *decoder) reset() { *d = decoder{out: d.out[:0]} }

// feed consumes one byte of the string body and reports whether it was the
// closing quote.
func (d *decoder) feed(b byte) (closed bool, err error) {
	switch d.esc {
	case escHex:
		v, ok := hexValue(b)
		if !ok {
			return false, fmt.Errorf("invalid digit %q in a \\u escape", b)
		}
		d.hex = d.hex<<4 | v
		if d.nhex++; d.nhex == 4 {
			d.esc = escNone
			d.codeUnit(d.hex)
		}
		return false, nil

	case escBackslash:
		d.esc = escNone
		if b == 'u' {
			d.esc, d.hex, d.nhex = escHex, 0, 0
			return false, nil
		}
		r, ok := simpleEscape(b)
		if !ok {
			return false, fmt.Errorf("invalid escape \\%c", b)
		}
		d.flushHigh()
		d.out = append(d.out, r)
		return false, nil
	}

	if b == '\\' {
		// A pending high surrogate stays: its low half may follow as \uXXXX.
		d.flushPartial()
		d.esc = escBackslash
		return false, nil
	}

	d.flushHigh()
	switch {
	case b == '"':
		d.flushPartial()
		return true, nil
	case b < utf8.RuneSelf:
		d.flushPartial()
		d.out = append(d.out, b)
	default:
		d.pend[d.npend] = b
		d.npend++
		d.drain()
	}
	return false, nil
}

// drain moves every complete (or already invalid) character from pend to out.
func (d *decoder) drain() {
	for d.npend > 0 && utf8.FullRune(d.pend[:d.npend]) {
		r, size := utf8.DecodeRune(d.pend[:d.npend])
		d.out = utf8.AppendRune(d.out, r)
		d.npend = copy(d.pend[:], d.pend[size:d.npend])
	}
}

// flushPartial turns an unfinished multi-byte character into U+FFFD: it is
// followed by something that cannot continue it.
func (d *decoder) flushPartial() {
	for d.npend > 0 {
		_, size := utf8.DecodeRune(d.pend[:d.npend])
		d.out = utf8.AppendRune(d.out, utf8.RuneError)
		d.npend = copy(d.pend[:], d.pend[size:d.npend])
	}
}

func (d *decoder) flushHigh() {
	if d.hi != 0 {
		d.out = utf8.AppendRune(d.out, utf8.RuneError)
		d.hi = 0
	}
}

// codeUnit handles a finished \uXXXX.
func (d *decoder) codeUnit(u rune) {
	if d.hi != 0 {
		if r := utf16.DecodeRune(d.hi, u); r != utf8.RuneError {
			d.out = utf8.AppendRune(d.out, r)
			d.hi = 0
			return
		}
		d.flushHigh()
	}
	switch {
	case 0xD800 <= u && u < 0xDC00:
		d.hi = u
	case 0xDC00 <= u && u < 0xE000:
		d.out = utf8.AppendRune(d.out, utf8.RuneError) // a low half with no high half
	default:
		d.out = utf8.AppendRune(d.out, u)
	}
}

func hexValue(b byte) (rune, bool) {
	switch {
	case b >= '0' && b <= '9':
		return rune(b - '0'), true
	case b >= 'a' && b <= 'f':
		return rune(b-'a') + 10, true
	case b >= 'A' && b <= 'F':
		return rune(b-'A') + 10, true
	}
	return 0, false
}

func simpleEscape(b byte) (byte, bool) {
	switch b {
	case '"', '\\', '/':
		return b, true
	case 'b':
		return '\b', true
	case 'f':
		return '\f', true
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	}
	return 0, false
}
