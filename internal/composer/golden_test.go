package composer_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// golden compares got with a file in testdata. With -update it writes the
// file instead, and the diff shows up in review like code.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := "testdata/" + name
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil { //nolint:gosec // a checked-in test fixture, not a secret
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path) //nolint:gosec // a fixed path under testdata
	if err != nil {
		t.Fatalf("%v (run the test with -update to create it)", err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("%s differs from what the engine produces (-want +got); review it and run with -update if it is intended:\n%s",
			name, cmp.Diff(string(want), string(got)))
	}
}

func engine(t *testing.T, mods ...func(*composer.Options)) *composer.Engine {
	t.Helper()
	return newEnv(t, llm.NewScript(), mods...).eng
}

// Row 12.
func TestPrompt_Golden(t *testing.T) {
	e := engine(t)

	golden(t, "system.v2.golden.md", []byte(e.System()))

	if e.PromptVersion() != "v2" {
		t.Errorf("PromptVersion = %q, want v2", e.PromptVersion())
	}
	first := e.System()
	if first == "" || e.System() != first {
		t.Error("System must be non-empty and byte-identical on every call")
	}
}

func TestTools_Golden(t *testing.T) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(engine(t).Tools()); err != nil {
		t.Fatal(err)
	}

	golden(t, "tools.golden.json", buf.Bytes())
}

// The descriptions are prompt surface, so they are pinned here in full, as
// the spec words them, apart from the golden file that pins whatever the
// engine produces.
func TestTools_VerbatimDescriptions(t *testing.T) {
	type want struct {
		desc  string
		props map[string]string // property descriptions; "" means "not pinned here"
	}
	wants := map[string]want{
		"count_audience": {desc: "Count who a rule reaches. Call it before proposing and again after changing the rule. It returns the normalised rule, a plain-language description, the reach per channel (only customers who consented to that channel count) and the longest first name the copy must fit."},
		"sample_audience": {
			desc:  "Show up to 5 customers the rule reaches, masked: first name, last initial, district, consents, last cart add and last purchase. Call it when you are unsure the rule matches what the marketer meant.",
			props: map[string]string{"limit": "How many customers to show, 1 to 5."},
		},
		"find_customer": {
			desc:  "Look up customers by a name fragment, an exact email address or a phone number. Returns up to 5 matches with their ids. Call it when the brief names a specific person, then use the returned id in a customer condition.",
			props: map[string]string{"query": "2 to 100 characters."},
		},
		"ask_marketer": {
			desc:  "Ask the marketer one short question and end your turn; their answer arrives in their next message. Use it only when different readings of the brief would lead to materially different campaigns, never to confirm an assumption you can state in audience_summary.",
			props: map[string]string{"question": "One question, at most 300 characters, in the brief's language."},
		},
		"propose_campaign": {
			desc: "Submit the complete campaign proposal. Call it once per turn. The system validates it after personalisation and returns issues when something breaks a rule; fix them all and call it again.",
			props: map[string]string{
				"name":              "A short campaign title in the brief's language, at most 80 characters.",
				"audience_summary":  "One to three sentences, at most 400 characters, naming every assumption you made.",
				"channels":          "sms, email or both. Both unless the brief names one.",
				"language":          "tr or en: the language of the main copy. Turkish when consented Turkish speakers are on a chosen channel, English when only English speakers are; the brief's language when the count shows no languages.",
				"sms_body":          "The SMS text, at most 160 characters with {{first_name}} at its longest; the empty string when sms is not a channel.",
				"email_subject":     "At most 80 characters with {{first_name}} at its longest; the empty string when email is not a channel.",
				"email_body":        "Plain text; the empty string when email is not a channel.",
				"alt_language":      "tr or en: the language of the alt_ texts, the one the count's languages show besides language; the empty string when no consented customer needs it.",
				"alt_sms_body":      "The SMS text in alt_language, same limits as sms_body; the empty string when alt_language is empty or sms is not a channel.",
				"alt_email_subject": "The email subject in alt_language, same limits as email_subject; the empty string when alt_language is empty or email is not a channel.",
				"alt_email_body":    "The plain-text email body in alt_language; the empty string when alt_language is empty or email is not a channel.",
			},
		},
	}

	got := engine(t).Tools()

	var names []string
	for _, tool := range got {
		names = append(names, tool.Name)
	}
	if diff := cmp.Diff([]string{"count_audience", "sample_audience", "find_customer", "ask_marketer", "propose_campaign"}, names); diff != "" {
		t.Fatalf("the tools and their order (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"", "tr", "en"}, decodeProps(t, proposeTool(t, got))["alt_language"].Enum); diff != "" {
		t.Errorf("alt_language enum (-want +got):\n%s", diff)
	}
	for _, tool := range got {
		w := wants[tool.Name]
		if tool.Description != w.desc {
			t.Errorf("%s: description (-want +got):\n%s", tool.Name, cmp.Diff(w.desc, tool.Description))
		}
		props := decodeProps(t, tool)
		for name, desc := range w.props {
			if got := props[name].Description; got != desc {
				t.Errorf("%s.%s: description (-want +got):\n%s", tool.Name, name, cmp.Diff(desc, got))
			}
		}
	}
}

type propSchema struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum"`
	Items       struct {
		Enum []string `json:"enum"`
	} `json:"items"`
}

// decodeProps returns the properties of a tool's input schema, as the
// provider would receive them.
func decodeProps(t *testing.T, tool llm.Tool) map[string]propSchema {
	t.Helper()
	raw, err := json.Marshal(tool.Schema)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Properties map[string]propSchema `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s.Properties
}

// keysInOrder lists the keys of a JSON object as they are written.
func keysInOrder(t *testing.T, raw []byte) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		t.Fatalf("not an object: %v %v", tok, err)
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		key, ok := tok.(string)
		if !ok {
			t.Fatalf("object key is %T", tok)
		}
		keys = append(keys, key)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return keys
}

func TestTools_ProposeSerialisesItsPropertiesInStreamingOrder(t *testing.T) {
	// A recorded request is a deep copy of what the engine sent, which is
	// what a provider implementation sees: the order must survive that.
	script := llm.NewScript(llm.Reply(tools(proposeCall("toolu_1"))))
	e := newEnv(t, script)
	e.run(briefInput(exampleBrief))

	for name, tool := range map[string]llm.Tool{
		"Engine.Tools()":   proposeTool(t, engine(t).Tools()),
		"recorded request": proposeTool(t, requests(t, script, 1)[0].Tools),
	} {
		raw, err := json.Marshal(tool.Schema)
		if err != nil {
			t.Fatal(err)
		}
		var s struct {
			Properties json.RawMessage `json:"properties"`
			Required   []string        `json:"required"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		want := []string{
			"name", "rule", "audience_summary", "channels", "language", "alt_language",
			"sms_body", "email_subject", "email_body", "alt_sms_body", "alt_email_subject", "alt_email_body",
		}
		if diff := cmp.Diff(want, keysInOrder(t, s.Properties)); diff != "" {
			t.Errorf("%s: properties are not in the order the UI streams them (-want +got):\n%s", name, diff)
		}
		if diff := cmp.Diff(want, s.Required); diff != "" {
			t.Errorf("%s: required (-want +got):\n%s", name, diff)
		}
	}
}

// The API compiles every strict schema of a request into one grammar and
// refuses the request when it is too large (a 400 on Opus, Sonnet and Haiku 5.5
// alike, found by the first live eval, 2026-11-28). The audience rule's schema
// is the large part and appears in three tools; the live probes showed
// propose_campaign strict with the small tools fits, and propose_campaign plus
// either rule tool does not. So the proposal, which the system acts on, keeps
// strict decoding; count_audience and sample_audience do not, which costs
// nothing in safety: every rule Claude sends is validated in Go and an invalid
// one goes back to Claude as a tool error (D-015, amended).
var strictTools = map[string]bool{
	"count_audience":   false,
	"sample_audience":  false,
	"find_customer":    true,
	"ask_marketer":     true,
	"propose_campaign": true,
}

func TestTools_StrictOnlyWhereTheGrammarFits(t *testing.T) {
	all := engine(t).Tools()
	if len(all) != 5 {
		t.Fatalf("%d tools, want 5", len(all))
	}
	for _, tool := range all {
		t.Run(tool.Name, func(t *testing.T) {
			want, known := strictTools[tool.Name]
			if !known {
				t.Fatalf("tool %q is not in strictTools: decide whether its schema fits the strict grammar", tool.Name)
			}
			if tool.Strict != want {
				t.Errorf("Strict = %t, want %t", tool.Strict, want)
			}
			if want := tool.Name == "propose_campaign"; tool.EagerInputStreaming != want {
				t.Errorf("EagerInputStreaming = %t, want %t: only propose_campaign streams its input", tool.EagerInputStreaming, want)
			}
			raw, err := json.Marshal(tool.Schema)
			if err != nil {
				t.Fatal(err)
			}
			var schema any
			if err := json.Unmarshal(raw, &schema); err != nil {
				t.Fatal(err)
			}
			walkSchema(t, "$", schema, false)
		})
	}
}

// bannedKeywords are what strict schemas do not support. A property that is
// merely named min_count is not a keyword, hence the walk knows "properties".
func isBannedKeyword(k string) bool {
	return strings.HasPrefix(k, "min") || strings.HasPrefix(k, "max") || strings.HasPrefix(k, "exclusive") || k == "multipleOf"
}

func walkSchema(t *testing.T, path string, v any, propertyNames bool) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		if propertyNames {
			for name, sub := range x {
				walkSchema(t, path+"."+name, sub, false)
			}
			return
		}
		for k, sub := range x {
			if isBannedKeyword(k) {
				t.Errorf("%s: keyword %q is not supported by strict schemas", path, k)
			}
			walkSchema(t, path+"."+k, sub, k == "properties")
		}
		if x["type"] == "object" {
			props, _ := x["properties"].(map[string]any)
			if x["additionalProperties"] != false {
				t.Errorf("%s: an object must set additionalProperties to false", path)
			}
			var required []string
			if list, ok := x["required"].([]any); ok {
				for _, r := range list {
					name, _ := r.(string)
					required = append(required, name)
				}
			}
			var names []string
			for name := range props {
				names = append(names, name)
			}
			slices.Sort(names)
			slices.Sort(required)
			if diff := cmp.Diff(names, required); diff != "" {
				t.Errorf("%s: every property must be required (-properties +required):\n%s", path, diff)
			}
		}
	case []any:
		for i, sub := range x {
			walkSchema(t, fmt.Sprintf("%s[%d]", path, i), sub, false)
		}
	}
}

func TestTools_RuleSchemaIsTheCatalogs(t *testing.T) {
	want := segment.ToolSchema(catalog())
	for _, tool := range engine(t).Tools() {
		if tool.Name == "find_customer" || tool.Name == "ask_marketer" {
			continue
		}
		raw, _ := json.Marshal(tool.Schema)
		var s struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		if !jsonEqualRaw(t, want, s.Properties["rule"]) {
			t.Errorf("%s: the rule property is not segment.ToolSchema(catalog)", tool.Name)
		}
	}
}

func jsonEqualRaw(t *testing.T, a any, raw json.RawMessage) bool {
	t.Helper()
	x, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var v, w any
	if err := json.Unmarshal(x, &v); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	return cmp.Equal(v, w)
}

func TestTools_ChannelsAndLanguageAreEnums(t *testing.T) {
	props := decodeProps(t, proposeTool(t, engine(t).Tools()))

	if diff := cmp.Diff([]string{"sms", "email"}, props["channels"].Items.Enum); diff != "" {
		t.Errorf("channels items enum (-want +got):\n%s", diff)
	}
	if props["channels"].Type != "array" {
		t.Errorf("channels type = %q", props["channels"].Type)
	}
	raw, _ := json.Marshal(proposeTool(t, engine(t).Tools()).Schema)
	var s struct {
		Properties struct {
			Language struct {
				Enum []string `json:"enum"`
			} `json:"language"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"tr", "en"}, s.Properties.Language.Enum); diff != "" {
		t.Errorf("language enum (-want +got):\n%s", diff)
	}
}

func TestToolsReturnsTheSameToolsEveryTime(t *testing.T) {
	e := engine(t)
	first := e.Tools()
	if len(first) == 0 {
		t.Fatal("no tools")
	}
	first[0].Name = "tampered"

	if e.Tools()[0].Name != "count_audience" {
		t.Error("a caller changing the returned slice must not change the engine's tools")
	}
}

func TestFingerprint(t *testing.T) {
	base := engine(t)
	fp := base.Fingerprint()
	if len(fp) != 64 || strings.Trim(fp, "0123456789abcdef") != "" {
		t.Fatalf("Fingerprint = %q, want a hex SHA-256", fp)
	}
	if got := engine(t).Fingerprint(); got != fp {
		t.Errorf("the same configuration gave another fingerprint: %s and %s", fp, got)
	}

	changes := map[string]func(*composer.Options){
		"the model":  func(o *composer.Options) { o.Model = "claude-other" },
		"the effort": func(o *composer.Options) { o.Effort = "high" },
		"a tool": func(o *composer.Options) { // a new city changes the rule schema in the tools
			o.Catalog = segment.DefaultCatalog(append(cities, "Adana"))
		},
	}
	for what, mod := range changes {
		if got := engine(t, mod).Fingerprint(); got == fp {
			t.Errorf("the fingerprint does not change with %s", what)
		}
	}
}
