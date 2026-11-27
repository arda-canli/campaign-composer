package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

var (
	key1 = []byte("key-one-0123456789-0123456789-1111")
	key2 = []byte("key-two-0123456789-0123456789-2222")
)

var sample = claims{V: tokenVersion, User: "elif", Exp: 1_800_000_000}

func TestToken_FormatIsPayloadDotMAC(t *testing.T) {
	token := sealToken(key1, sample)

	p, s, ok := strings.Cut(token, ".")
	if !ok || strings.Contains(s, ".") {
		t.Fatalf("token %q is not <payload>.<signature>", token)
	}
	payload, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		t.Fatalf("payload is not unpadded base64url: %v", err)
	}
	var got claims
	if err := json.Unmarshal(payload, &got); err != nil || got != sample {
		t.Errorf("payload = %s (err %v), want the claims %+v", payload, err, sample)
	}
	mac := hmac.New(sha256.New, key1)
	mac.Write(payload)
	if want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil)); s != want {
		t.Errorf("signature = %s, want HMAC-SHA256 of the payload %s", s, want)
	}
}

func TestToken_OpensWithAnyOfTheKeys(t *testing.T) {
	token := sealToken(key2, sample)

	got, err := openToken([][]byte{key1, key2}, token)

	if err != nil || got != sample {
		t.Errorf("openToken = %+v, %v; want %+v, nil", got, err, sample)
	}
}

func TestToken_RefusedBeyondTheSignature(t *testing.T) {
	good := sealToken(key1, sample)
	pEnc, sEnc, ok := strings.Cut(good, ".")
	if !ok {
		t.Fatalf("token %q is not <payload>.<signature>", good)
	}
	sig, err := base64.RawURLEncoding.DecodeString(sEnc)
	if err != nil {
		t.Fatal(err)
	}

	// The last of 43 characters carries 4 bits of the MAC and 2 spare ones.
	// A lenient decoder maps four spellings to the same bytes, so the same
	// cookie would have several valid forms.
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := strings.IndexByte(alphabet, sEnc[len(sEnc)-1])
	respelled := sEnc[:len(sEnc)-1] + string(alphabet[last^1])
	if raw, err := base64.RawURLEncoding.DecodeString(respelled); err != nil || string(raw) != string(sig) {
		t.Fatalf("test setup: the respelled signature should decode to the same bytes (err %v)", err)
	}

	cases := map[string]struct {
		keys  [][]byte
		token string
	}{
		"another key":                {[][]byte{key2}, good},
		"no keys":                    {nil, good},
		"an empty key never matches": {[][]byte{{}}, sealToken(nil, sample)},
		"a respelled signature":      {[][]byte{key1}, pEnc + "." + respelled},
		"a version we do not issue":  {[][]byte{key1}, sealToken(key1, claims{V: tokenVersion + 1, User: "elif", Exp: 1})},
		"version zero":               {[][]byte{key1}, sealToken(key1, claims{User: "elif", Exp: 1})},
		"empty":                      {[][]byte{key1}, ""},
		"no dot":                     {[][]byte{key1}, pEnc},
		"extra dot":                  {[][]byte{key1}, good + ".x"},
		"oversized":                  {[][]byte{key1}, strings.Repeat("A", maxTokenLen+1)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got, err := openToken(c.keys, c.token); err == nil {
				t.Errorf("openToken accepted it: %+v", got)
			}
		})
	}
}

func TestToken_ASignedPayloadThatIsNotJSONIsRefused(t *testing.T) {
	payload := []byte("not json")
	mac := hmac.New(sha256.New, key1)
	mac.Write(payload)
	token := base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	if _, err := openToken([][]byte{key1}, token); err == nil {
		t.Error("openToken accepted a correctly signed payload that is not JSON")
	}
}
