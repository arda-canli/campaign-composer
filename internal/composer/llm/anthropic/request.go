package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/packages/param"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// thinkingBindingBeta carries thinking.block_binding. Without the header the
// field is a 400 ("Extra inputs are not permitted"), and the response would
// not report what the API dropped from the history.
const thinkingBindingBeta = sdk.AnthropicBetaThinkingBindingControls2026_08_01

// cacheOneHour is the TTL of both cache breakpoints. Refines arrive minutes
// apart, which a 5-minute entry would not survive, and a longer TTL must come
// before a shorter one in a request, so both are 1h.
var cacheOneHour = sdk.BetaCacheControlEphemeralParam{TTL: sdk.BetaCacheControlEphemeralTTLTTL1h}

// params turns one turn's request into the SDK's request. It never sets
// tool_choice (a forced choice is a 400 on Opus 5.5), the sampling parameters
// (removed on Opus 5.5) or an assistant prefill: none of them can be asked
// for, so none can be sent by mistake.
func (c *Client) params(req llm.TurnRequest) (sdk.BetaMessageNewParams, error) {
	effort, err := effortOf(req.Effort)
	if err != nil {
		return sdk.BetaMessageNewParams{}, err
	}
	if req.MaxTokens <= 0 {
		return sdk.BetaMessageNewParams{}, invalid("MaxTokens must be positive, got %d", req.MaxTokens)
	}
	msgs, err := messages(req.Messages)
	if err != nil {
		return sdk.BetaMessageNewParams{}, err
	}
	tools, err := toolParams(req.Tools)
	if err != nil {
		return sdk.BetaMessageNewParams{}, err
	}

	p := sdk.BetaMessageNewParams{
		Model:     c.opts.Model,
		MaxTokens: int64(req.MaxTokens),
		Betas:     []sdk.AnthropicBeta{thinkingBindingBeta},
		// Adaptive is the only thinking mode Opus 5.5 accepts, and drop_block
		// (or error, in the eval) is set explicitly: the default depends on
		// how old the account is.
		Thinking: sdk.BetaThinkingConfigParamUnion{OfAdaptive: &sdk.BetaThinkingConfigAdaptiveParam{
			BlockBinding: sdk.BetaThinkingBlockBindingParam{PrefixMismatchBehavior: sdk.BetaThinkingPrefixMismatchBehavior(c.opts.MismatchBehavior)},
		}},
		OutputConfig: sdk.BetaOutputConfigParam{Effort: effort},
		// The breakpoint on the last system block caches tools and system
		// together; the top-level one follows the conversation as it grows.
		CacheControl: cacheOneHour,
		Messages:     msgs,
		Tools:        tools,
	}
	if req.System != "" {
		p.System = []sdk.BetaTextBlockParam{{Text: req.System, CacheControl: cacheOneHour}}
	}
	return p, nil
}

func effortOf(s string) (sdk.BetaOutputConfigEffort, error) {
	if !slices.Contains(Efforts(), s) {
		return "", invalid("effort %q is not one of %v", s, Efforts())
	}
	return sdk.BetaOutputConfigEffort(s), nil
}

func toolParams(tools []llm.Tool) ([]sdk.BetaToolUnionParam, error) {
	out := make([]sdk.BetaToolUnionParam, len(tools))
	for i, t := range tools {
		if t.Name == "" || t.Schema == nil {
			return nil, invalid("tool %d needs a name and a schema", i)
		}
		tp := sdk.BetaToolParam{
			Name: t.Name,
			// BetaToolInputSchemaParam types only Properties, Required and
			// Type. The schema is passed whole instead, so that nothing the
			// composer wrote (additionalProperties, the order of the
			// properties) is dropped or reordered on the way out.
			InputSchema: param.Override[sdk.BetaToolInputSchemaParam](t.Schema),
		}
		if t.Description != "" {
			tp.Description = sdk.String(t.Description)
		}
		if t.Strict {
			tp.Strict = sdk.Bool(true)
		}
		if t.EagerInputStreaming {
			tp.EagerInputStreaming = sdk.Bool(true)
		}
		out[i] = sdk.BetaToolUnionParam{OfTool: &tp}
	}
	return out, nil
}

func messages(in []llm.Message) ([]sdk.BetaMessageParam, error) {
	if len(in) == 0 {
		return nil, invalid("a request needs at least one message")
	}
	out := make([]sdk.BetaMessageParam, len(in))
	for i, m := range in {
		var err error
		switch m.Role {
		case llm.RoleUser:
			out[i], err = userMessage(m)
		case llm.RoleSystem:
			out[i], err = systemMessage(m)
		case llm.RoleAssistant:
			out[i], err = assistantMessage(m)
		default:
			err = fmt.Errorf("unknown role %q", m.Role)
		}
		if err != nil {
			return nil, invalid("messages[%d]: %v", i, err)
		}
	}
	return out, nil
}

func userMessage(m llm.Message) (sdk.BetaMessageParam, error) {
	if len(m.Blocks) == 0 {
		return sdk.BetaMessageParam{}, fmt.Errorf("a user message needs content")
	}
	blocks := make([]sdk.BetaContentBlockParamUnion, len(m.Blocks))
	for i, b := range m.Blocks {
		switch b.Type {
		case llm.BlockText:
			blocks[i] = sdk.NewBetaTextBlock(b.Text)
		case llm.BlockToolResult:
			blocks[i] = toolResult(b)
		default:
			return sdk.BetaMessageParam{}, fmt.Errorf("a user message cannot hold a %s block", b.Type)
		}
	}
	return sdk.NewBetaUserMessage(blocks...), nil
}

// toolResult is built by hand rather than with sdk.NewBetaToolResultBlock,
// which always writes is_error, false included: the API's own examples send
// it only for errors.
func toolResult(b llm.Block) sdk.BetaContentBlockParamUnion {
	r := sdk.BetaToolResultBlockParam{ToolUseID: b.ToolUseID}
	if b.Content != "" {
		r.Content = []sdk.BetaToolResultBlockParamContentUnion{{OfText: &sdk.BetaTextBlockParam{Text: b.Content}}}
	}
	if b.IsError {
		r.IsError = sdk.Bool(true)
	}
	return sdk.BetaContentBlockParamUnion{OfToolResult: &r}
}

// systemMessage is the append-only way to add context to a conversation whose
// top-level system prompt is frozen. It is the typed role "system" of the
// beta message param, with text blocks only: the API accepts nothing else in
// it. (NewBetaSystemMessage is the per-message output_config form, which is
// not this.)
func systemMessage(m llm.Message) (sdk.BetaMessageParam, error) {
	if len(m.Blocks) == 0 {
		return sdk.BetaMessageParam{}, fmt.Errorf("a system message needs content")
	}
	blocks := make([]sdk.BetaContentBlockParamUnion, len(m.Blocks))
	for i, b := range m.Blocks {
		if b.Type != llm.BlockText {
			return sdk.BetaMessageParam{}, fmt.Errorf("a system message holds text only, not a %s block", b.Type)
		}
		blocks[i] = sdk.NewBetaTextBlock(b.Text)
	}
	return sdk.BetaMessageParam{Role: sdk.BetaMessageParamRoleSystem, Content: blocks}, nil
}

// assistantMessage replays what an earlier turn returned, byte for byte: a
// thinking block's signature binds everything before it, so the content is
// not rebuilt from typed blocks. The SDK's raw override writes it as it is,
// apart from the one pass every override gets, compaction with HTML
// escaping, which is a no-op because Raw was itself written by encoding/json
// with its defaults (see [rawContent]).
func assistantMessage(m llm.Message) (sdk.BetaMessageParam, error) {
	raw := bytes.TrimSpace(m.Raw)
	if len(raw) == 0 || raw[0] != '[' || !json.Valid(raw) {
		return sdk.BetaMessageParam{}, fmt.Errorf("an assistant message needs Raw, a JSON array of content blocks")
	}
	whole := make([]byte, 0, len(raw)+40)
	whole = append(whole, `{"role":"assistant","content":`...)
	whole = append(whole, raw...)
	whole = append(whole, '}')
	return param.Override[sdk.BetaMessageParam](json.RawMessage(whole)), nil
}

func invalid(format string, args ...any) error {
	return &llm.APIError{Kind: llm.ErrInvalidRequest, Message: "request not sent: " + fmt.Sprintf(format, args...)}
}
