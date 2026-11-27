package anthropictest

import (
	"bytes"
	"errors"
	"regexp"
)

// The values that identify a request, an account or a message at Anthropic.
// They are of no use to a decoder and have no place in a repository. Only the
// value goes: the field names stay, so the stream decodes as before.
var (
	scrubMessageID = regexp.MustCompile(`"id":"msg_[A-Za-z0-9_]+"`)
	scrubRequestID = regexp.MustCompile(`req_[A-Za-z0-9]{8,}`)
	scrubAccountID = regexp.MustCompile(`"(organization_id|workspace_id|org_id)":"[^"]*"`)
	scrubOrgValue  = regexp.MustCompile(`\b(org|wrkspc)_[A-Za-z0-9]{8,}`)
)

// credential spots what must never be in a committed file: an Anthropic key, a
// bearer token, an authorization header.
var credential = regexp.MustCompile(`(?i)sk-ant-|bearer\s+\S|x-api-key|authorization:`)

// ScrubCassette makes a recorded response stream fit to commit as a test
// fixture: message, request, organisation and workspace ids replaced by
// neutral values. It refuses, with an error that does not repeat what it
// found, a stream that holds a credential or any of the given secrets, and a
// stream that is not a whole response (no message_stop): a cassette is what
// the decoder is proven on, so it must be complete.
func ScrubCassette(body []byte, secrets ...string) ([]byte, error) {
	for _, s := range secrets {
		if s != "" && bytes.Contains(body, []byte(s)) {
			return nil, errors.New("the recorded stream contains a configured secret; nothing was written")
		}
	}
	if credential.Match(body) {
		return nil, errors.New("the recorded stream contains something that looks like a credential; nothing was written")
	}
	if !bytes.Contains(body, []byte("event: message_stop")) {
		return nil, errors.New("the recorded stream has no message_stop: it is not a whole response")
	}

	out := scrubMessageID.ReplaceAll(body, []byte(`"id":"msg_cassette"`))
	out = scrubAccountID.ReplaceAll(out, []byte(`"$1":"scrubbed"`))
	out = scrubRequestID.ReplaceAll(out, []byte("req_scrubbed"))
	out = scrubOrgValue.ReplaceAll(out, []byte("$1_scrubbed"))
	return out, nil
}
