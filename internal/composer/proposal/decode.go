package proposal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// fieldNames are the properties of propose_campaign, in schema order.
var fieldNames = []string{
	"name", "rule", "audience_summary", "channels", "language", "sms_body", "email_subject", "email_body",
	"alt_language", "alt_sms_body", "alt_email_subject", "alt_email_body",
}

// decode reads raw strictly, in two passes so that every problem is
// reported, not just the first, as encoding/json's own strict mode would: it
// reads the object's keys, then decodes each field into its own type.
//
// An absent field decodes as its zero value, and the bound checks then call
// it empty. A missing copy field for a channel that is not selected is
// therefore fine, which suits a model that leaves out what it was told is "".
func decode(raw []byte) (in Input, bad map[string]bool, issues []Issue, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var top map[string]json.RawMessage
	if err := dec.Decode(&top); err != nil {
		return in, nil, nil, &ErrInvalidJSON{Err: describeDecodeError(err)}
	}
	if top == nil {
		return in, nil, nil, &ErrInvalidJSON{Err: errors.New("the input is JSON null")}
	}

	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		issues = append(issues, Issue{
			Field: "input", Code: CodeInvalid,
			Message: "the input has data after the JSON object; send exactly one object and nothing after it",
		})
	}

	bad = make(map[string]bool)
	add := func(field, code, format string, args ...any) {
		bad[field] = true
		issues = append(issues, Issue{Field: field, Code: code, Message: fmt.Sprintf(format, args...)})
	}

	unknown := make([]string, 0, len(top))
	for k := range top {
		if !slices.Contains(fieldNames, k) {
			unknown = append(unknown, k)
		}
	}
	slices.Sort(unknown)
	for _, k := range unknown {
		issues = append(issues, Issue{
			Field: k, Code: CodeUnknownField,
			Message: fmt.Sprintf("unknown field %q; the input has exactly these fields: %s", k, strings.Join(fieldNames, ", ")),
		})
	}

	str := func(name string, dst *string) {
		raw, ok := top[name]
		if !ok {
			return
		}
		if kind := jsonKind(raw); kind != "string" {
			add(name, CodeInvalidJSONField, "%s must be a string, got %s", name, kind)
			return
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			add(name, CodeInvalidJSONField, "%s must be a string: %v", name, err)
		}
	}
	str("name", &in.Name)
	str("audience_summary", &in.AudienceSummary)
	str("language", &in.Language)
	str("sms_body", &in.SMSBody)
	str("email_subject", &in.EmailSubject)
	str("email_body", &in.EmailBody)
	str("alt_language", &in.AltLanguage)
	str("alt_sms_body", &in.AltSMSBody)
	str("alt_email_subject", &in.AltEmailSubject)
	str("alt_email_body", &in.AltEmailBody)

	if raw, ok := top["channels"]; ok {
		if err := json.Unmarshal(raw, &in.Channels); err != nil || in.Channels == nil {
			add("channels", CodeInvalidJSONField, `channels must be an array of strings ("sms", "email"), got %s`, jsonKind(raw))
		}
	}

	if raw, ok := top["rule"]; ok {
		if kind := jsonKind(raw); kind != "object" {
			add("rule", CodeInvalidJSONField, "rule must be an object with a conditions array, got %s", kind)
		} else if rule, err := segment.DecodeRule(raw); err != nil {
			field, code, msg := describeRuleError(err)
			add(field, code, "%s", msg)
			bad["rule"] = true
		} else {
			in.Rule = rule
		}
	}
	return in, bad, issues, nil
}

// describeDecodeError turns what the decoder says about a non-object into a
// sentence for the log.
func describeDecodeError(err error) error {
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return errors.New("the input is empty")
	case errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("the input ends before the object is complete")
	case errors.As(err, &typeErr):
		return fmt.Errorf("the input is a JSON %s, not an object", typeErr.Value)
	}
	return err
}

// jsonKind names the JSON type of a raw value, for messages.
func jsonKind(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "nothing"
	}
	switch raw[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

var arrayIndexRE = regexp.MustCompile(`\.(\d+)`)

var unknownFieldRE = regexp.MustCompile(`unknown field "([^"]*)"`)

// describeRuleError maps an error of segment.DecodeRule to an issue. A rule
// that decodes only checks the shape: the content is Validate's, later.
func describeRuleError(err error) (field, code, msg string) {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		field = "rule"
		if typeErr.Field != "" {
			// encoding/json writes array positions as ".0"; the validator's
			// paths write "[0]", and the two should look alike to Claude.
			field += "." + arrayIndexRE.ReplaceAllString(typeErr.Field, "[$1]")
		}
		return field, CodeInvalidJSONField, fmt.Sprintf("%s must be %s, got %s", field, goKindWord(typeErr.Type), strings.TrimPrefix(typeErr.Value, "number "))
	}
	if m := unknownFieldRE.FindStringSubmatch(err.Error()); m != nil {
		return "rule", CodeUnknownField, fmt.Sprintf(
			"the rule has an unknown field %q; a rule has only conditions, and each condition only the properties of the schema", m[1])
	}
	return "rule", CodeInvalidJSONField, "the rule is malformed: " + strings.TrimPrefix(err.Error(), "decode segment rule: ")
}

// goKindWord says in JSON terms what a Go type expects.
func goKindWord(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "a boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "an array"
	}
	return "an object"
}
