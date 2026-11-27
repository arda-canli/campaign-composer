package content

import (
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Encoding is how an SMS body is encoded on the wire.
type Encoding string

const (
	// EncodingGSM7 is the 7-bit GSM 03.38 alphabet.
	EncodingGSM7 Encoding = "GSM-7"
	// EncodingUCS2 is 16-bit Unicode; a single character outside GSM-7
	// switches the whole message to it.
	EncodingUCS2 Encoding = "UCS-2"
)

// The GSM 03.38 alphabet, as read-only constants (there is no mutable
// package state here). The basic set has 127 characters: the 128 code
// positions minus 0x1B, the escape into the extension table. Greek letters
// are written as escapes because several look like Latin ones.
const (
	gsmBasic = "@£$¥èéùìòÇ\nØø\rÅå" + // 0x00-0x0F
		"Δ_ΦΓΛΩΠΨΣΘΞ" + "ÆæßÉ" + // 0x10-0x1F, minus ESC
		" !\"#¤%&'()*+,-./" + // 0x20-0x2F
		"0123456789:;<=>?" + // 0x30-0x3F
		"¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§" + // 0x40-0x5F
		"¿abcdefghijklmnopqrstuvwxyzäöñüà" // 0x60-0x7F

	// gsmExtension characters are sent as ESC plus a code: two septets each.
	gsmExtension = "^{}\\[~]|€\f"
)

// GSMChars returns every character of the GSM 03.38 alphabet, the basic set and
// the extension table, once each. It is the one source of the alphabet for
// whoever has to decide, outside this package, whether a text is GSM-7: the CRM
// builds its count of names with other letters from it, so that its answer and
// AnalyzeSMS's cannot drift apart.
func GSMChars() string { return gsmBasic + gsmExtension }

const (
	gsmSinglePart = 160 // septets in a one-part GSM-7 message
	gsmMultiPart  = 153 // septets per part once concatenated (UDH takes 7)
	ucsSinglePart = 70  // UTF-16 units in a one-part UCS-2 message
	ucsMultiPart  = 67  // units per part once concatenated

	maxNonGSM = 10
)

// SMSInfo describes how a message will be encoded and split.
type SMSInfo struct {
	// Encoding is GSM-7 when every character fits, otherwise UCS-2.
	Encoding Encoding `json:"encoding"`
	// Units is the message size in the encoding's own unit: septets for
	// GSM-7 (extension characters count 2), UTF-16 code units for UCS-2.
	Units int `json:"units"`
	// Parts is how many SMS a handset bills for the message: 0 for empty text,
	// 1 up to the single-part capacity, otherwise the parts of a greedy packing
	// that never splits an escape pair or a surrogate pair.
	Parts int `json:"parts"`
	// PerPart is the capacity of each part for this message: the single-part
	// capacity (160 or 70) when Parts is 0 or 1, the concatenated capacity
	// (153 or 67) otherwise.
	PerPart int `json:"per_part"`
	// NonGSM lists the distinct characters that forced UCS-2, in the order
	// first seen, at most ten. It is empty (never nil) for GSM-7.
	NonGSM []string `json:"non_gsm"`
}

// AnalyzeSMS reports the encoding, size and part count of text. The text is
// NFC-normalised first, so a decomposed "u" + diaeresis counts as the single
// GSM character ü.
//
// Parts is what a handset bills. Up to the single-part capacity the message is
// one SMS (none when it is empty). Beyond it the parts hold 153 septets or 67
// units each, filled greedily, and a character that does not fit moves whole to
// the next part: an escape pair (two septets) or a surrogate pair (two units) is
// never split. So a text can need one part more than ceil(units / per-part).
func AnalyzeSMS(text string) SMSInfo {
	text = norm.NFC.String(text)

	var (
		septets, utf16Units int
		gsm                 = true
		nonGSM              = []string{}
	)
	for _, r := range text {
		if r >= 0x10000 {
			utf16Units += 2 // surrogate pair
		} else {
			utf16Units++
		}
		switch {
		case strings.ContainsRune(gsmBasic, r):
			septets++
		case strings.ContainsRune(gsmExtension, r):
			septets += 2
		default:
			gsm = false
			if s := string(r); len(nonGSM) < maxNonGSM && !slices.Contains(nonGSM, s) {
				nonGSM = append(nonGSM, s)
			}
		}
	}

	info := SMSInfo{NonGSM: nonGSM}
	var single, multi int
	if gsm {
		info.Encoding, info.Units, single, multi = EncodingGSM7, septets, gsmSinglePart, gsmMultiPart
	} else {
		info.Encoding, info.Units, single, multi = EncodingUCS2, utf16Units, ucsSinglePart, ucsMultiPart
	}
	switch {
	case info.Units == 0:
		info.Parts, info.PerPart = 0, single
	case info.Units <= single:
		info.Parts, info.PerPart = 1, single
	default:
		info.Parts, info.PerPart = countParts(text, gsm, multi), multi
	}
	return info
}

// countParts packs the characters of text into parts of at most perPart units,
// in order, and returns how many parts that takes. A character is never split,
// so one that does not fit in the room left starts the next part.
func countParts(text string, gsm bool, perPart int) int {
	parts, used := 1, 0
	for _, r := range text {
		w := 1
		switch {
		case gsm && strings.ContainsRune(gsmExtension, r):
			w = 2
		case !gsm && r >= 0x10000:
			w = 2
		}
		if used+w > perPart {
			parts++
			used = 0
		}
		used += w
	}
	return parts
}
