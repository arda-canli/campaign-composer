package composer_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// Row 10.
func TestRun_TurnBudget(t *testing.T) {
	t.Run("the default is 8 and every call counts", func(t *testing.T) {
		var steps []llm.Step
		for i := range 9 {
			steps = append(steps, llm.Reply(tools(countCall(fmt.Sprintf("toolu_%d", i)))))
		}
		script := llm.NewScript(steps...)
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeTurnBudget || res.Turns != 8 {
			t.Fatalf("End = %q, Failure = %+v, Turns = %d", res.End, res.Failure, res.Turns)
		}
		if n := len(script.Requests()); n != 8 {
			t.Errorf("%d requests, want 8", n)
		}
		if len(res.Appended) != 0 {
			t.Errorf("Appended = %d messages, want none after a failure", len(res.Appended))
		}
	})

	t.Run("a re-issue uses a turn", func(t *testing.T) {
		cutOff := llm.WithStop(llm.TextTurn("x"), llm.StopMaxTokens, "")
		script := llm.NewScript(llm.Reply(cutOff), llm.Reply(tools(countCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2"))))
		e := newEnv(t, script, withBudgets(func(b *composer.Budgets) { b.MaxTurns = 2 }))

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeTurnBudget {
			t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
		}
		if n := len(script.Requests()); n != 2 {
			t.Errorf("%d requests, want 2", n)
		}
	})
}

func TestRun_TokenBudget(t *testing.T) {
	tests := []struct {
		name   string
		usage  []llm.Usage // one per turn, the last turn being a valid proposal
		failed bool
	}{
		{"input over the budget", []llm.Usage{{InputTokens: 301}}, true},
		{"cache reads and writes count as input", []llm.Usage{{InputTokens: 100, CacheReadTokens: 150, CacheWriteTokens: 51}}, true},
		{"exactly the input budget", []llm.Usage{{InputTokens: 100, CacheReadTokens: 100, CacheWriteTokens: 100}}, false},
		{"output over the budget", []llm.Usage{{OutputTokens: 41}}, true},
		{"the sum over the run", []llm.Usage{{InputTokens: 200, OutputTokens: 30}, {InputTokens: 200, OutputTokens: 5}}, true},
		{"the sum under the budget", []llm.Usage{{InputTokens: 100, OutputTokens: 20}, {InputTokens: 100, OutputTokens: 20}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var steps []llm.Step
			for i, u := range tt.usage {
				turn := tools(proposeCall(fmt.Sprintf("toolu_%d", i)))
				if i < len(tt.usage)-1 {
					turn = tools(countCall(fmt.Sprintf("toolu_%d", i)))
				}
				steps = append(steps, llm.Reply(llm.WithUsage(turn, u)))
			}
			script := llm.NewScript(steps...)
			e := newEnv(t, script, withBudgets(func(b *composer.Budgets) { b.InputTokens, b.OutputTokens = 300, 40 }))

			res := e.run(briefInput(exampleBrief))

			if tt.failed != (res.End == composer.EndFailed) {
				t.Fatalf("End = %q, Failure = %+v; failed should be %t", res.End, res.Failure, tt.failed)
			}
			if tt.failed {
				if failure(res).Code != composer.CodeTokenBudget {
					t.Errorf("Code = %q, want token_budget (a valid proposal over the budget is still refused)", failure(res).Code)
				}
				if len(e.crm.Order) != 0 && len(tt.usage) == 1 {
					t.Errorf("the budget is checked before the turn is acted on, but the CRM was called: %v", e.crm.Order)
				}
			}
		})
	}
}

// cancelOnCall cancels the parent context as the model is called, which is
// what a marketer pressing "stop" looks like to the engine, with no sleeping.
type cancelOnCall struct {
	inner  llm.LLM
	cancel context.CancelFunc
}

func (c cancelOnCall) Turn(ctx context.Context, req llm.TurnRequest, onDelta func(llm.Delta)) (llm.Turn, error) {
	c.cancel()
	return c.inner.Turn(ctx, req, onDelta)
}

func TestRun_WallClockAndCancel(t *testing.T) {
	t.Run("the wall clock ends a hanging model call", func(t *testing.T) {
		e := newEnv(t, llm.NewScript(llm.Hang()), withBudgets(func(b *composer.Budgets) { b.WallClock = 20 * time.Millisecond }))

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeTimeout {
			t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
		}
	})

	t.Run("the wall clock beats a tool's own timeout", func(t *testing.T) {
		script := llm.NewScript(llm.Reply(tools(countCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2"))))
		e := newEnv(t, script, withBudgets(func(b *composer.Budgets) { b.WallClock = 20 * time.Millisecond }))
		e.crm.CountFn = func(ctx context.Context, _ int, _ segment.Rule) (crmclient.Count, error) {
			<-ctx.Done()
			return crmclient.Count{}, ctx.Err()
		}

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeTimeout {
			t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
		}
	})

	t.Run("a cancelled parent while the model is called", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		e := newEnv(t, llm.NewScript(llm.Hang()), func(o *composer.Options) { o.LLM = cancelOnCall{inner: o.LLM, cancel: cancel} })

		res := e.runCtx(ctx, briefInput(exampleBrief))

		if res.End != composer.EndCanceled || res.Failure != nil {
			t.Fatalf("End = %q, Failure = %+v; want canceled", res.End, res.Failure)
		}
		if len(res.Appended) != 0 {
			t.Errorf("Appended = %d messages, want none", len(res.Appended))
		}
		// env.run already checked: done is emitted and there is no error event.
	})

	t.Run("a cancelled parent while a tool runs", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		script := llm.NewScript(llm.Reply(tools(countCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2"))))
		e := newEnv(t, script)
		e.crm.CountFn = func(ctx context.Context, _ int, _ segment.Rule) (crmclient.Count, error) {
			cancel()
			<-ctx.Done()
			return crmclient.Count{}, &crmclient.UnavailableError{Err: ctx.Err()}
		}

		res := e.runCtx(ctx, briefInput(exampleBrief))

		if res.End != composer.EndCanceled {
			t.Fatalf("End = %q, Failure = %+v; want canceled, not a CRM failure", res.End, res.Failure)
		}
	})

	t.Run("a parent cancelled before the first call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		script := llm.NewScript(llm.Reply(tools(proposeCall("toolu_1"))))
		e := newEnv(t, script)

		res := e.runCtx(ctx, briefInput(exampleBrief))

		if res.End != composer.EndCanceled {
			t.Fatalf("End = %q", res.End)
		}
		if n := len(script.Requests()); n != 0 {
			t.Errorf("%d requests, want none", n)
		}
	})
}

// Row 11.
func TestRun_APIErrorKinds(t *testing.T) {
	const internals = "internal-provider-detail"
	tests := []struct {
		kind llm.ErrorKind
		code string
	}{
		{llm.ErrUnavailable, composer.CodeLLMUnavailable},
		{llm.ErrOverloaded, composer.CodeLLMUnavailable},
		{llm.ErrRateLimited, composer.CodeLLMUnavailable},
		{llm.ErrOther, composer.CodeLLMUnavailable},
		{llm.ErrAuth, composer.CodeLLMAuth},
		{llm.ErrInvalidRequest, composer.CodeLLMInvalidRequest},
	}
	messages := map[string]llm.ErrorKind{}
	for _, tt := range tests {
		t.Run(tt.kind.String(), func(t *testing.T) {
			err := fmt.Errorf("turn: %w", &llm.APIError{Kind: tt.kind, Status: 500, Message: internals})
			script := llm.NewScript(llm.Fail(err))
			e := newEnv(t, script)

			res := e.run(briefInput(exampleBrief))

			if res.End != composer.EndFailed || failure(res).Code != tt.code {
				t.Fatalf("End = %q, Failure = %+v; want code %q", res.End, res.Failure, tt.code)
			}
			if got := failure(res).Message; got == "" || strings.Contains(got, internals) {
				t.Errorf("Message = %q; it is for the marketer and must not carry the provider's text", got)
			}
			if strings.Contains(e.logs.String(), internals) {
				t.Errorf("the provider's message must not be logged:\n%s", e.logs.String())
			}
			if n := len(script.Requests()); n != 1 {
				t.Errorf("%d requests, want 1: the SDK owns retries, the loop does not", n)
			}
			messages[failure(res).Message] = tt.kind
		})
	}
	// Overloaded and rate-limited say so, and neither reads like an outage.
	for _, k := range []llm.ErrorKind{llm.ErrUnavailable, llm.ErrOverloaded, llm.ErrRateLimited} {
		found := false
		for _, got := range messages {
			found = found || got == k
		}
		if !found {
			t.Errorf("no distinct message for %s: %v", k, messages)
		}
	}

	t.Run("an error that is not classified is internal", func(t *testing.T) {
		e := newEnv(t, llm.NewScript(llm.Fail(errors.New("decode stream: boom"))))

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeInternal {
			t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
		}
	})
}
