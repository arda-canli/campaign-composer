package service

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

// RunFunc is the shape of every binary's testable entry point.
type RunFunc func(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error

// Main is the whole of a binary's main function: it turns SIGINT and SIGTERM
// into context cancellation (which starts the graceful shutdown), runs run
// with the real process environment, and exits non-zero on error.
func Main(name string, run RunFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := Exec(ctx, name, run, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// Exec runs run and maps its result to a process exit code: 0 for success, 1
// for any error, which it prints to stderr prefixed with name. Splitting this
// from Main keeps the exit-code contract (which the container healthcheck
// relies on) testable without exiting the test process.
func Exec(ctx context.Context, name string, run RunFunc, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if err := run(ctx, args, getenv, stdout); err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return 1
	}
	return 0
}
