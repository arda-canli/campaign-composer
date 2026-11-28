package composer

import (
	"bytes"
	"encoding/json"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The tool names, in the fixed order Tools returns them.
const (
	toolCount   = "count_audience"
	toolSample  = "sample_audience"
	toolFind    = "find_customer"
	toolAsk     = "ask_marketer"
	toolPropose = "propose_campaign"
)

// Bounds of tool inputs that a strict schema cannot express (no min/max
// keywords), checked in Go; a violation goes back to Claude as an error.
const (
	minSampleLimit   = 1
	maxSampleLimit   = 5
	findResultLimit  = 5
	maxQuestionRunes = 300
)

// The descriptions are prompt surface: they say when to call the tool, and a
// golden test pins them with the whole tool list.
const (
	descCount = "Count who a rule reaches. Call it before proposing and again after changing the rule. " +
		"It returns the normalised rule, a plain-language description, the reach per channel " +
		"(only customers who consented to that channel count) and the longest first name the copy must fit."
	descSample = "Show up to 5 customers the rule reaches, masked: first name, last initial, district, consents, " +
		"last cart add and last purchase. Call it when you are unsure the rule matches what the marketer meant."
	descFind = "Look up customers by a name fragment, an exact email address or a phone number. " +
		"Returns up to 5 matches with their ids. " +
		"Call it when the brief names a specific person, then use the returned id in a customer condition."
	descAsk = "Ask the marketer one short question and end your turn; their answer arrives in their next message. " +
		"Use it only when different readings of the brief would lead to materially different campaigns, " +
		"never to confirm an assumption you can state in audience_summary."
	descPropose = "Submit the complete campaign proposal. Call it once per turn. " +
		"The system validates it after personalisation and returns issues when something breaks a rule; " +
		"fix them all and call it again."
)

// property is one property of an object schema. Its fields are exported so
// that cmp can compare recorded requests, which hold these.
type property struct {
	Name   string
	Schema any
}

// orderedProps is the "properties" value of an object schema. A plain map
// would serialise alphabetically, but propose_campaign's input streams to the
// UI as the model writes it, and the audience should appear before the copy
// prints. Keeping the order in a value with its own MarshalJSON keeps it all
// the way to the provider.
type orderedProps []property

// MarshalJSON writes the properties in their order.
func (o orderedProps) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, p := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		name, err := encode(p.Name)
		if err != nil {
			return nil, err
		}
		schema, err := encode(p.Schema)
		if err != nil {
			return nil, err
		}
		b.Write(name)
		b.WriteByte(':')
		b.Write(schema)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// encode is json.Marshal without HTML escaping: the caller's encoder decides
// whether to escape, and the descriptions are plain text.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// object builds a strict-mode object schema: every property is required and
// no others are allowed.
func object(props ...property) map[string]any {
	required := make([]string, len(props))
	for i, p := range props {
		required[i] = p.Name
	}
	return map[string]any{
		"type":                 "object",
		"properties":           orderedProps(props),
		"required":             required,
		"additionalProperties": false,
	}
}

func str(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func enumOf(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": description}
}

// buildTools returns the five tools in their fixed order. The rule schema is
// generated from the catalog, so Claude is only offered what the validator
// accepts; each tool gets its own copy, because ToolSchema hands out a value
// the caller may change.
func buildTools(cat segment.Catalog) []llm.Tool {
	return []llm.Tool{
		{
			// Not strict: the API compiles all strict schemas of a request into
			// one grammar, and three copies of the rule schema are too large
			// for it (a 400 on every model). The proposal keeps strict; a rule
			// sent here is validated in Go like every input, and an invalid one
			// goes back to Claude as a tool error (D-015, amended 2026-11-28).
			Name: toolCount, Description: descCount,
			Schema: object(property{"rule", segment.ToolSchema(cat)}),
		},
		{
			// Not strict, for the same reason as count_audience.
			Name: toolSample, Description: descSample,
			Schema: object(
				property{"rule", segment.ToolSchema(cat)},
				property{"limit", map[string]any{"type": "integer", "description": "How many customers to show, 1 to 5."}},
			),
		},
		{
			Name: toolFind, Description: descFind, Strict: true,
			Schema: object(property{"query", str("2 to 100 characters.")}),
		},
		{
			Name: toolAsk, Description: descAsk, Strict: true,
			Schema: object(property{"question", str("One question, at most 300 characters, in the brief's language.")}),
		},
		{
			Name: toolPropose, Description: descPropose, Strict: true,
			// The only tool that streams its input: the copy prints on the
			// screen as it is written. The provider then stops validating
			// it, which is why proposal.Validate checks every byte.
			EagerInputStreaming: true,
			Schema: object(
				property{"name", str("A short campaign title in the brief's language, at most 80 characters.")},
				property{"rule", segment.ToolSchema(cat)},
				property{"audience_summary", str("One to three sentences, at most 400 characters, naming every assumption you made.")},
				property{"channels", map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string", "enum": []string{contract.ChannelSMS, contract.ChannelEmail}},
					"description": "sms, email or both. Both unless the brief names one.",
				}},
				property{"language", enumOf("tr or en: the language of the main copy. Turkish when consented Turkish speakers are on a chosen channel, English when only English speakers are; the brief's language when the count shows no languages.", "tr", "en")},
				property{"alt_language", enumOf("tr or en: the language of the alt_ texts, the one the count's languages show besides language; the empty string when no consented customer needs it.", "", "tr", "en")},
				property{"sms_body", str("The SMS text, at most 160 characters with {{first_name}} at its longest; the empty string when sms is not a channel.")},
				property{"email_subject", str("At most 80 characters with {{first_name}} at its longest; the empty string when email is not a channel.")},
				property{"email_body", str("Plain text; the empty string when email is not a channel.")},
				property{"alt_sms_body", str("The SMS text in alt_language, same limits as sms_body; the empty string when alt_language is empty or sms is not a channel.")},
				property{"alt_email_subject", str("The email subject in alt_language, same limits as email_subject; the empty string when alt_language is empty or email is not a channel.")},
				property{"alt_email_body", str("The plain-text email body in alt_language; the empty string when alt_language is empty or email is not a channel.")},
			),
		},
	}
}

// isTool reports whether name is one of the five tools.
func isTool(name string) bool {
	switch name {
	case toolCount, toolSample, toolFind, toolAsk, toolPropose:
		return true
	}
	return false
}
