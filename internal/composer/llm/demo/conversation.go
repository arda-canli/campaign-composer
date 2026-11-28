package demo

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The tools of the composer (T9a-2, "Tools"). The demo only ever calls three.
const (
	toolCount   = "count_audience"
	toolSample  = "sample_audience"
	toolPropose = "propose_campaign"
)

// The texts the engine wraps marketer input in, and the context line the demo
// reads (T9a-2, "Building the conversation"). The engine's nudge after an
// end_turn needs no reading: a demo that ended its turn is stuck, and says so
// again.
const (
	briefPrefix  = "The marketer's brief:"
	saysPrefix   = "The marketer says:"
	answerPrefix = "The marketer answers your question:"
	citiesPrefix = "Cities with customers:"
)

// errNoBrief means the request holds nothing the marketer said.
var errNoBrief = errors.New("the conversation has no marketer text to work from")

type inputKind int

const (
	inputNone inputKind = iota
	inputBrief
	inputRefine // a chat message or an answer
)

type toolResult struct {
	tool    string
	content string
	isError bool
}

// tail is what the conversation holds since the last assistant message: the
// part the next turn answers.
type tail struct {
	input   inputKind
	results []toolResult
}

// conversation is what the demo knows after reading a request. The demo is
// stateless: every turn rebuilds its position from the messages, which is
// also why a re-issued request gets the very same answer.
type conversation struct {
	plan       *plan
	calls      map[string]string // tool_use ID → tool name
	assistants int
	tail       tail
}

// read walks the messages once, in order.
func read(msgs []llm.Message) (*conversation, error) {
	cities := cityList(msgs)
	c := &conversation{calls: make(map[string]string)}
	for _, m := range msgs {
		switch m.Role {
		case llm.RoleAssistant:
			c.assistant(m)
		case llm.RoleUser:
			for _, b := range m.Blocks {
				switch b.Type {
				case llm.BlockToolResult:
					c.result(b)
				case llm.BlockText:
					c.text(b.Text, cities)
				}
			}
		}
	}
	if c.plan == nil {
		return nil, errNoBrief
	}
	return c, nil
}

// cityList reads the catalog's cities out of the context message.
func cityList(msgs []llm.Message) []string {
	for _, m := range msgs {
		if m.Role != llm.RoleSystem {
			continue
		}
		for _, b := range m.Blocks {
			for _, line := range strings.Split(b.Text, "\n") {
				rest, ok := strings.CutPrefix(line, citiesPrefix)
				if !ok {
					continue
				}
				var out []string
				for _, city := range strings.Split(strings.TrimSuffix(strings.TrimSpace(rest), "."), ",") {
					if city = strings.TrimSpace(city); city != "" {
						out = append(out, city)
					}
				}
				return out
			}
		}
	}
	return nil
}

// assistant records the tool calls of an assistant message, so that the
// results that follow can be told apart by tool.
func (c *conversation) assistant(m llm.Message) {
	c.assistants++
	c.tail = tail{}

	var blocks []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(m.Raw, &blocks); err == nil {
		for _, b := range blocks {
			if b.Type == "tool_use" {
				c.calls[b.ID] = b.Name
			}
		}
		return
	}
	for _, b := range m.Blocks {
		if b.Type == llm.BlockToolUse {
			c.calls[b.ToolUseID] = b.ToolName
		}
	}
}

func (c *conversation) result(b llm.Block) {
	r := toolResult{tool: c.calls[b.ToolUseID], content: b.Content, isError: b.IsError}
	c.tail.results = append(c.tail.results, r)
	if r.tool == toolCount && !r.isError && c.plan != nil {
		p := c.plan.withLanguages(r.content)
		c.plan = &p
	}
	if r.tool == toolPropose && r.isError && c.plan != nil {
		var body struct {
			Issues []proposal.Issue `json:"issues"`
		}
		_ = json.Unmarshal([]byte(r.content), &body) // unparsable: compared as text
		p := c.plan.repair(body.Issues, r.content)
		c.plan = &p
	}
}

// text classifies a text block of a user message. Other text, such as the
// list of edits the marketer made by hand, is ignored: the demo regenerates
// its copy from its templates and cannot build on edits.
func (c *conversation) text(s string, cities []string) {
	switch {
	case strings.HasPrefix(s, briefPrefix):
		p := newPlan(strings.TrimSpace(strings.TrimPrefix(s, briefPrefix)), cities)
		c.plan, c.tail.input = &p, inputBrief
	case strings.HasPrefix(s, saysPrefix), strings.HasPrefix(s, answerPrefix):
		c.tail.input = inputRefine
		if c.plan != nil {
			p := c.plan.refine(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, saysPrefix), answerPrefix)))
			c.plan = &p
		}
	}
}

// step is what the demo does next: call a tool, or end the turn with text.
type step struct {
	tool  string
	input any
	text  string
}

type ruleInput struct {
	Rule segment.Rule `json:"rule"`
}

type sampleInput struct {
	Rule  segment.Rule `json:"rule"`
	Limit int          `json:"limit"`
}

// sampleLimit is how many customers the demo asks to see: a few names are
// enough to look believable.
const sampleLimit = 3

func (c *conversation) next() step {
	p := *c.plan
	switch {
	case c.tail.input == inputBrief:
		return step{tool: toolCount, input: ruleInput{Rule: p.rule()}}
	case c.tail.input != inputNone:
		return propose(p)
	case p.stuck:
		return step{text: stuckText(p.in.lang)}
	}
	if n := len(c.tail.results); n > 0 && c.tail.results[n-1].tool == toolCount {
		last := c.tail.results[n-1]
		if last.isError || emptyAudience(last.content, p.in.channels) {
			// Nobody to sample: propose anyway. Validation says what is wrong,
			// and the repair widens the rule.
			return propose(p)
		}
		return step{tool: toolSample, input: sampleInput{Rule: p.rule(), Limit: sampleLimit}}
	}
	return propose(p)
}

func propose(p plan) step { return step{tool: toolPropose, input: p.proposal()} }

// emptyAudience reads a count_audience result: nobody is reached when every
// selected channel has nobody. A result that cannot be read is not "empty".
func emptyAudience(content string, channels []string) bool {
	var r struct {
		Total *int `json:"total"`
		SMS   *int `json:"sms"`
		Email *int `json:"email"`
	}
	if json.Unmarshal([]byte(content), &r) != nil {
		return false
	}
	reach := func(channel string) *int {
		switch {
		case channel == channelSMS && r.SMS != nil:
			return r.SMS
		case channel == channelEmail && r.Email != nil:
			return r.Email
		}
		return r.Total
	}
	for _, ch := range channels {
		if n := reach(ch); n == nil || *n > 0 {
			return false
		}
	}
	return len(channels) > 0
}

// stuckText is the turn the demo ends with when it cannot fix its proposal.
// It says what it is: this is the demo, with fixed templates.
func stuckText(l language) string {
	if l == langEN {
		return "I could not get this proposal past validation: the same issue came back. In demo mode I only have fixed templates to work with."
	}
	return "Teklifi doğrulamadan geçiremedim: aynı sorun yeniden çıktı. Demo modunda yalnızca hazır şablonlarla çalışabiliyorum."
}

// withLanguages reads the language split out of a count_audience result. A
// result without one leaves the plan unaware of languages, which is also how
// an old CRM looks.
func (p plan) withLanguages(content string) plan {
	var r struct {
		Languages []struct {
			Language string `json:"language"`
			SMS      int    `json:"sms"`
			Email    int    `json:"email"`
		} `json:"languages"`
	}
	p.langs = nil
	if json.Unmarshal([]byte(content), &r) != nil {
		return p
	}
	for _, l := range r.Languages {
		p.langs = append(p.langs, langReach{language: language(l.Language), sms: l.SMS, email: l.Email})
	}
	return p
}
