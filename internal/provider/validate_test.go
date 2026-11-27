package provider_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// wantReject asserts err is a *provider.RejectError with the given code and
// exactly the given field errors (field and code only; messages are prose).
func wantReject(t *testing.T, err error, code string, fields ...httpx.FieldError) {
	t.Helper()
	var rej *provider.RejectError
	if !errors.As(err, &rej) {
		t.Fatalf("err = %v, want a *RejectError with code %q", err, code)
	}
	if rej.Code != code {
		t.Errorf("code = %q, want %q (detail %q)", rej.Code, code, rej.Detail)
	}
	got := make([]httpx.FieldError, len(rej.Fields))
	for i, f := range rej.Fields {
		got[i] = httpx.FieldError{Field: f.Field, Code: f.Code}
	}
	if len(fields) > 0 || len(got) > 0 {
		if diff := cmp.Diff(fields, got); diff != "" {
			t.Errorf("field errors (-want +got):\n%s", diff)
		}
	}
}

func wantNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func runes(n int, r string) string { return strings.Repeat(r, n) }

func TestValidateKey(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string // "" = valid
	}{
		{"uuid", "0b9f6f2e-8c2a-5f1e-9a58-0e8c3c4a1d11", ""},
		{"all allowed punctuation", "a.b_c:d-e", ""},
		{"one character", "k", ""},
		{"255 characters", runes(255, "a"), ""},
		{"empty", "", contract.CodeKeyRequired},
		{"256 characters", runes(256, "a"), contract.CodeKeyInvalid},
		{"space", "a b", contract.CodeKeyInvalid},
		{"slash", "a/b", contract.CodeKeyInvalid},
		{"newline", "a\nb", contract.CodeKeyInvalid},
		{"non ascii", "anahtar-ş", contract.CodeKeyInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := provider.ValidateKey(tc.key)
			if tc.want == "" {
				wantNoError(t, err)
				return
			}
			wantReject(t, err, tc.want)
		})
	}
}

func TestValidateSMS(t *testing.T) {
	sms := func(to, body string) contract.SendRequest { return contract.SendRequest{To: to, Body: body} }

	tests := []struct {
		name       string
		req        contract.SendRequest
		wantCode   string // "" = valid
		wantFields []httpx.FieldError
	}{
		{name: "valid", req: sms("+905551234567", "Merhaba")},
		{name: "shortest E.164 (8 digits)", req: sms("+12345678", "x")},
		{name: "longest E.164 (15 digits)", req: sms("+123456789012345", "x")},
		{name: "1600 Turkish runes (3200 bytes) is within the limit", req: sms("+905551234567", runes(1600, "ş"))},

		{name: "local format", req: sms("05551234567", "x"), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "invalid"}}},
		{name: "country code starts with 0", req: sms("+0555123456", "x"), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "invalid"}}},
		{name: "16 digits", req: sms("+1234567890123456", "x"), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "invalid"}}},
		{name: "7 digits", req: sms("+1234567", "x"), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "invalid"}}},
		{name: "letters", req: sms("+90555abc4567", "x"), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "invalid"}}},
		{name: "spaces", req: sms("+90 555 123 45 67", "x"), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "invalid"}}},
		{name: "trailing newline", req: sms("+905551234567\n", "x"), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "invalid"}}},
		{name: "missing to", req: sms("", "x"), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "required"}}},

		{name: "1601 runes", req: sms("+905551234567", runes(1601, "ş")), wantCode: contract.CodeContentTooLong, wantFields: []httpx.FieldError{{Field: "body", Code: "too_long"}}},
		{name: "missing body", req: sms("+905551234567", ""), wantCode: contract.CodeInvalidRequest, wantFields: []httpx.FieldError{{Field: "body", Code: "required"}}},
		{name: "NUL in body", req: sms("+905551234567", "a\x00b"), wantCode: contract.CodeInvalidRequest, wantFields: []httpx.FieldError{{Field: "body", Code: "invalid_character"}}},

		{
			name:     "email fields are not allowed on sms",
			req:      contract.SendRequest{To: "+905551234567", Body: "x", Subject: "s", Text: "t", HTML: "<p>h</p>"},
			wantCode: contract.CodeInvalidRequest,
			wantFields: []httpx.FieldError{
				{Field: "subject", Code: "not_allowed"}, {Field: "text", Code: "not_allowed"}, {Field: "html", Code: "not_allowed"},
			},
		},
		{
			name:     "wrong fields win over a bad recipient (structure is checked first)",
			req:      contract.SendRequest{To: "nope", Body: "x", Subject: "s"},
			wantCode: contract.CodeInvalidRequest, wantFields: []httpx.FieldError{{Field: "subject", Code: "not_allowed"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := provider.Validate(contract.ChannelSMS, tc.req)
			if tc.wantCode == "" {
				wantNoError(t, err)
				return
			}
			wantReject(t, err, tc.wantCode, tc.wantFields...)
		})
	}
}

func TestValidateEmail(t *testing.T) {
	email := func(to string) contract.SendRequest {
		return contract.SendRequest{To: to, Subject: "Merhaba", Text: "Selam"}
	}
	badTo := []httpx.FieldError{{Field: "to", Code: "invalid"}}

	tests := []struct {
		name       string
		req        contract.SendRequest
		wantCode   string
		wantFields []httpx.FieldError
	}{
		{name: "valid", req: email("elif@example.com")},
		{name: "plus tag", req: email("elif+kampanya@example.com")},
		{name: "unicode local part (RFC 6532)", req: email("elif.şahin@example.com")},
		{name: "with html", req: contract.SendRequest{To: "elif@example.com", Subject: "s", Text: "t", HTML: "<p>t</p>"}},

		{name: "display name", req: email("Elif <elif@example.com>"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "angle brackets only", req: email("<elif@example.com>"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "no domain", req: email("elif@"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "no local part", req: email("@x.com"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "no at sign", req: email("elif.example.com"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "two at signs", req: email("a@b@example.com"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "leading space", req: email(" elif@example.com"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "trailing comment", req: email("elif@example.com (Elif)"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "header injection", req: email("elif@example.com\r\nBcc: x@example.com"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "two addresses", req: email("a@example.com, b@example.com"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "over 254 characters", req: email(runes(250, "a") + "@example.com"), wantCode: contract.CodeInvalidRecipient, wantFields: badTo},
		{name: "missing to", req: email(""), wantCode: contract.CodeInvalidRecipient, wantFields: []httpx.FieldError{{Field: "to", Code: "required"}}},

		{name: "subject 200 runes", req: contract.SendRequest{To: "elif@example.com", Subject: runes(200, "ş"), Text: "t"}},
		{name: "subject 201 runes", req: contract.SendRequest{To: "elif@example.com", Subject: runes(201, "ş"), Text: "t"}, wantCode: contract.CodeContentTooLong, wantFields: []httpx.FieldError{{Field: "subject", Code: "too_long"}}},
		{name: "text 100000 runes", req: contract.SendRequest{To: "elif@example.com", Subject: "s", Text: runes(100000, "ş")}},
		{name: "text 100001 runes", req: contract.SendRequest{To: "elif@example.com", Subject: "s", Text: runes(100001, "a")}, wantCode: contract.CodeContentTooLong, wantFields: []httpx.FieldError{{Field: "text", Code: "too_long"}}},
		{name: "html 500000 bytes", req: contract.SendRequest{To: "elif@example.com", Subject: "s", Text: "t", HTML: runes(500000, "a")}},
		{name: "html 500001 bytes", req: contract.SendRequest{To: "elif@example.com", Subject: "s", Text: "t", HTML: runes(500001, "a")}, wantCode: contract.CodeContentTooLong, wantFields: []httpx.FieldError{{Field: "html", Code: "too_long"}}},
		{
			name:     "several limits reported together",
			req:      contract.SendRequest{To: "elif@example.com", Subject: runes(201, "a"), Text: runes(100001, "a")},
			wantCode: contract.CodeContentTooLong,
			wantFields: []httpx.FieldError{
				{Field: "subject", Code: "too_long"}, {Field: "text", Code: "too_long"},
			},
		},

		{
			name:     "missing subject and text",
			req:      contract.SendRequest{To: "elif@example.com"},
			wantCode: contract.CodeInvalidRequest,
			wantFields: []httpx.FieldError{
				{Field: "subject", Code: "required"}, {Field: "text", Code: "required"},
			},
		},
		{name: "sms body is not allowed", req: contract.SendRequest{To: "elif@example.com", Subject: "s", Text: "t", Body: "b"}, wantCode: contract.CodeInvalidRequest, wantFields: []httpx.FieldError{{Field: "body", Code: "not_allowed"}}},
		{name: "NUL in subject", req: contract.SendRequest{To: "elif@example.com", Subject: "a\x00", Text: "t"}, wantCode: contract.CodeInvalidRequest, wantFields: []httpx.FieldError{{Field: "subject", Code: "invalid_character"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := provider.Validate(contract.ChannelEmail, tc.req)
			if tc.wantCode == "" {
				wantNoError(t, err)
				return
			}
			wantReject(t, err, tc.wantCode, tc.wantFields...)
		})
	}
}

func TestValidateTags(t *testing.T) {
	sms := func(tags map[string]string) contract.SendRequest {
		return contract.SendRequest{To: "+905551234567", Body: "x", Tags: tags}
	}
	many := func(n int) map[string]string {
		m := map[string]string{}
		for i := range n {
			m["k"+string(rune('a'+i))] = "v"
		}
		return m
	}

	tests := []struct {
		name       string
		tags       map[string]string
		wantFields []httpx.FieldError // nil = valid
	}{
		{name: "campaign id", tags: map[string]string{"campaign_id": "c-1"}},
		{name: "ten tags", tags: many(10)},
		{name: "key of 40 characters", tags: map[string]string{runes(40, "a"): "v"}},
		{name: "value of 200 runes", tags: map[string]string{"k": runes(200, "ş")}},
		{name: "eleven tags", tags: many(11), wantFields: []httpx.FieldError{{Field: "tags", Code: "too_many"}}},
		{name: "key with upper case", tags: map[string]string{"Campaign": "v"}, wantFields: []httpx.FieldError{{Field: "tags.Campaign", Code: "invalid"}}},
		{name: "key with a dash", tags: map[string]string{"a-b": "v"}, wantFields: []httpx.FieldError{{Field: "tags.a-b", Code: "invalid"}}},
		{name: "empty key", tags: map[string]string{"": "v"}, wantFields: []httpx.FieldError{{Field: "tags.", Code: "invalid"}}},
		{name: "key of 41 characters", tags: map[string]string{runes(41, "a"): "v"}, wantFields: []httpx.FieldError{{Field: "tags." + runes(41, "a"), Code: "invalid"}}},
		{name: "value of 201 runes", tags: map[string]string{"k": runes(201, "a")}, wantFields: []httpx.FieldError{{Field: "tags.k", Code: "too_long"}}},
		{name: "NUL in value", tags: map[string]string{"k": "a\x00"}, wantFields: []httpx.FieldError{{Field: "tags.k", Code: "invalid_character"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := provider.Validate(contract.ChannelSMS, sms(tc.tags))
			if tc.wantFields == nil {
				wantNoError(t, err)
				return
			}
			// Tag problems are metadata mistakes, never content_too_long.
			wantReject(t, err, contract.CodeInvalidRequest, tc.wantFields...)
		})
	}
}

func TestValidateRejectsAnUnknownChannel(t *testing.T) {
	err := provider.Validate("fax", contract.SendRequest{To: "+905551234567", Body: "x"})
	if err == nil {
		t.Fatal("an unknown channel must not validate")
	}
}

func TestRejectErrorStatus(t *testing.T) {
	tests := map[string]int{
		contract.CodeKeyRequired:      400,
		contract.CodeKeyInvalid:       400,
		contract.CodeKeyReused:        422,
		contract.CodeInvalidRequest:   422,
		contract.CodeInvalidRecipient: 422,
		contract.CodeContentTooLong:   422,
	}
	for code, want := range tests {
		if got := (&provider.RejectError{Code: code}).Status(); got != want {
			t.Errorf("Status(%s) = %d, want %d", code, got, want)
		}
	}
}
