package composer_test

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
)

func TestRun_RejectsBadInputBeforeAnyModelCall(t *testing.T) {
	// A finished conversation to build the follow-up inputs from.
	base := newEnv(t, llm.NewScript(llm.Reply(tools(proposeCall("toolu_1")))))
	first := base.run(briefInput(exampleBrief))
	if first.End != composer.EndProposed {
		t.Fatalf("End = %q", first.End)
	}
	filled := append([]composer.Owed(nil), first.Owed...)
	filled[0].Content = "saved as draft v1, 1,284 people"

	tests := []struct {
		name string
		in   composer.RunInput
		code string
	}{
		{"a brief of 1001 characters", briefInput(strings.Repeat("ş", 1001)), composer.CodeInputTooLong},
		{"a brief of nothing", briefInput("  \n "), composer.CodeInvalidInput},
		{"a brief with a history", func() composer.RunInput { in := briefInput(exampleBrief); in.History = first.Appended; return in }(), composer.CodeInvalidInput},
		{"a brief with results owed", func() composer.RunInput { in := briefInput(exampleBrief); in.Owed = filled; return in }(), composer.CodeInvalidInput},
		{"a message without a history", composer.RunInput{Kind: composer.KindMessage, Text: "x", Today: day(2026, 11, 27)}, composer.CodeInvalidInput},
		{"a message of 1001 characters", composer.RunInput{History: first.Appended, Owed: filled, Kind: composer.KindMessage, Text: strings.Repeat("ş", 1001)}, composer.CodeInputTooLong},
		{"an unknown kind", composer.RunInput{Kind: 0, Text: "x"}, composer.CodeInvalidInput},
		{"a propose result nobody filled", composer.RunInput{History: first.Appended, Owed: first.Owed, Kind: composer.KindMessage, Text: "x"}, composer.CodeOwedUnfilled},
		{"fewer results than tool calls", composer.RunInput{History: first.Appended, Kind: composer.KindMessage, Text: "x"}, composer.CodeInvalidInput},
		{"results for other calls", composer.RunInput{History: first.Appended, Kind: composer.KindMessage, Text: "x",
			Owed: []composer.Owed{{ToolUseID: "toolu_other", ToolName: "propose_campaign", Content: "saved"}}}, composer.CodeInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := llm.NewScript(llm.Reply(tools(proposeCall("toolu_x"))))
			e := newEnv(t, script)

			res := e.run(tt.in)

			if res.End != composer.EndFailed || failure(res).Code != tt.code {
				t.Fatalf("End = %q, Failure = %+v; want failed %s", res.End, res.Failure, tt.code)
			}
			if n := len(script.Requests()); n != 0 {
				t.Errorf("%d model calls, want none", n)
			}
			if res.Turns != 0 || len(res.Appended) != 0 {
				t.Errorf("Turns = %d, Appended = %d", res.Turns, len(res.Appended))
			}
		})
	}
}

func TestRun_AcceptsABriefOfExactlyTheLimit(t *testing.T) {
	text := strings.Repeat("ş", 1000)
	e := newEnv(t, llm.NewScript(llm.Reply(tools(proposeCall("toolu_1")))))

	res := e.run(briefInput(text))

	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}
}

func TestRun_TheBriefDefaultsToTheText(t *testing.T) {
	// The brief's city is missing from the rule: only a warning that reads
	// the brief can notice, so the default must be in effect.
	only := func(in *proposal.Input) {
		in.Rule.Conditions = in.Rule.Conditions[1:]
	}
	e := newEnv(t, llm.NewScript(llm.Reply(tools(proposeCall("toolu_1", only)))))
	in := briefInput(exampleBrief)
	in.Brief = ""

	res := e.run(in)

	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}
	found := false
	for _, w := range proposalOf(t, res).Warnings {
		found = found || w.Code == proposal.WarnBriefCityNotInRule
	}
	if !found {
		t.Errorf("Warnings = %+v, want %s", res.Proposal.Warnings, proposal.WarnBriefCityNotInRule)
	}
}

func TestNewEngine(t *testing.T) {
	ok := func() composer.Options {
		return composer.Options{LLM: llm.NewScript(), CRM: &fakeCRM{}, Catalog: catalog(), Registerer: prometheus.NewRegistry(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	}
	tests := []struct {
		name string
		mod  func(*composer.Options)
	}{
		{"no LLM", func(o *composer.Options) { o.LLM = nil }},
		{"no CRM", func(o *composer.Options) { o.CRM = nil }},
		{"a negative budget", func(o *composer.Options) { o.Budgets.MaxTurns = -1 }},
		{"a negative timeout", func(o *composer.Options) { o.Budgets.ToolTimeout = -1 }},
		{"a token cap below the budget", func(o *composer.Options) { o.Budgets.MaxTokens = 20000; o.Budgets.MaxTokensCap = 10000 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := ok()
			tt.mod(&o)
			if _, err := composer.NewEngine(o); err == nil {
				t.Error("NewEngine accepted it")
			}
		})
	}

	t.Run("a complete configuration works with defaults for the rest", func(t *testing.T) {
		if _, err := composer.NewEngine(ok()); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("registering twice on one registry is an error, not a panic", func(t *testing.T) {
		o := ok()
		if _, err := composer.NewEngine(o); err != nil {
			t.Fatal(err)
		}
		if _, err := composer.NewEngine(o); err == nil {
			t.Error("a second engine on the same registry was accepted")
		}
	})
}
