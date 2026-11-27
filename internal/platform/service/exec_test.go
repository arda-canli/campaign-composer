package service_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/service"
)

func TestExec_ExitCodes(t *testing.T) {
	boom := errors.New("database is on fire")
	tests := []struct {
		name       string
		run        service.RunFunc
		wantCode   int
		wantStderr string
	}{
		{"success", func(context.Context, []string, func(string) string, io.Writer) error { return nil }, 0, ""},
		{"failure", func(context.Context, []string, func(string) string, io.Writer) error { return boom }, 1, "mysvc: database is on fire"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			code := service.Exec(t.Context(), "mysvc", tc.run, []string{"serve"}, func(string) string { return "" }, io.Discard, &stderr)

			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d", code, tc.wantCode)
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

func TestExec_PassesArgumentsAndEnvironment(t *testing.T) {
	var gotArgs []string
	var gotEnv string
	run := func(_ context.Context, args []string, getenv func(string) string, _ io.Writer) error {
		gotArgs, gotEnv = args, getenv("X")
		return nil
	}

	service.Exec(t.Context(), "svc", run, []string{"healthcheck"}, func(k string) string { return "val-" + k }, io.Discard, io.Discard)

	if len(gotArgs) != 1 || gotArgs[0] != "healthcheck" || gotEnv != "val-X" {
		t.Errorf("got args %v env %q", gotArgs, gotEnv)
	}
}
