//go:build load

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// stack drives the demo stack through the docker CLI: only `docker compose`
// commands against this repository's two compose files, `docker compose exec`
// into this project's containers, `docker run --rm` of a throwaway container on
// this project's networks, and read-only `docker stats`. Nothing here names, lists
// or touches any other project's containers.
type stack struct {
	dir   string
	files []string
	log   *log.Logger
}

func newStack(dir string, logger *log.Logger) *stack {
	return &stack{dir: dir, files: []string{"docker-compose.yml", "compose.load.yml"}, log: logger}
}

// newScalingStack is the stack of the scaling runs (R1, R4): the load proof's
// two compose files and compose.scaling.yml, which makes the worker's and
// Postgres's sizing variables.
func newScalingStack(dir string, logger *log.Logger) *stack {
	s := newStack(dir, logger)
	s.files = append(s.files, "compose.scaling.yml")
	return s
}

func (s *stack) composeArgs(args ...string) []string {
	out := []string{"compose"}
	for _, f := range s.files {
		out = append(out, "-f", f)
	}
	return append(out, args...)
}

// compose runs `docker compose <args>` with extra environment variables (the
// run's mock and pacer settings) added to this process's.
func (s *stack) compose(ctx context.Context, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", s.composeArgs(args...)...) //nolint:gosec // fixed binary; the arguments are the harness's own
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("docker compose %s: %w\n%s", strings.Join(args, " "), err, tail(out.String(), 1500))
	}
	return out.Bytes(), nil
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// resetWith wipes the stack's data and brings it up again with env, then waits
// for every service to be healthy (the seed runs as part of `up`, crm-seed). up
// names the services to start when it is not the whole demo (with what they
// depend on), and scale is extra `up` flags such as "--scale", "worker=2".
func (s *stack) resetWith(ctx context.Context, env []string, up, scale []string) error {
	s.log.Printf("reset: down -v, up -d --wait %v %v (env %v)", scale, up, env)
	if _, err := s.compose(ctx, env, "down", "-v", "--remove-orphans"); err != nil {
		return err
	}
	began := time.Now()
	args := append([]string{"up", "-d", "--wait"}, scale...)
	if _, err := s.compose(ctx, env, append(args, up...)...); err != nil {
		return err
	}
	s.log.Printf("reset: up in %s", time.Since(began).Round(time.Second))
	return nil
}

// exec runs a command in a container of the project.
func (s *stack) exec(ctx context.Context, stdin io.Reader, service string, argv ...string) ([]byte, []byte, error) {
	args := append(s.composeArgs("exec", "-T", service), argv...)
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // fixed binary; harness-built arguments
	cmd.Dir = s.dir
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// The helper container for everything that has to be reached on the internal
// network (the providers, the metrics, the databases) is postgres: the image
// has psql and busybox wget, and sits on the backend network. Nothing is
// published for the harness's sake.
const toolbox = "postgres"

// query runs one SQL statement as the superuser and returns its rows as raw
// lines (psql's unaligned, tuples-only format, fields separated by a tab).
func (s *stack) query(ctx context.Context, db, sql string) ([]string, error) {
	out, errOut, err := s.exec(ctx, strings.NewReader(sql+";\n"), toolbox, "psql", "-U", "postgres", "-d", db, "-X", "-A", "-t", "-F", "\t", "-v", "ON_ERROR_STOP=1")
	if err != nil {
		return nil, fmt.Errorf("psql %s: %w: %s", db, err, strings.TrimSpace(string(errOut)))
	}
	text := strings.TrimRight(string(out), "\n")
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

// copyCSV returns the rows of sql through COPY ... TO STDOUT, parsed as CSV.
func (s *stack) copyCSV(ctx context.Context, db, sql string) ([][]string, error) {
	stmt := "COPY (" + sql + ") TO STDOUT WITH (FORMAT csv)"
	out, errOut, err := s.exec(ctx, strings.NewReader(stmt+";\n"), toolbox, "psql", "-U", "postgres", "-d", db, "-X", "-q", "-v", "ON_ERROR_STOP=1")
	if err != nil {
		return nil, fmt.Errorf("psql copy %s: %w: %s", db, err, strings.TrimSpace(string(errOut)))
	}
	r := csv.NewReader(bytes.NewReader(out))
	r.FieldsPerRecord = -1
	r.ReuseRecord = false
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse copy output of %s: %w", db, err)
	}
	return rows, nil
}

// httpGet fetches a URL on the internal network from inside the toolbox.
func (s *stack) httpGet(ctx context.Context, url, bearer string) ([]byte, error) {
	argv := []string{"wget", "-qO-"}
	if bearer != "" {
		argv = append(argv, "--header", "Authorization: Bearer "+bearer)
	}
	out, errOut, err := s.exec(ctx, nil, toolbox, append(argv, url)...)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w: %s", url, err, strings.TrimSpace(string(errOut)))
	}
	return out, nil
}

// httpPostJSON posts JSON on the internal network and returns the HTTP status
// line's code and the body. busybox wget prints the response headers to stderr
// with -S.
func (s *stack) httpPostJSON(ctx context.Context, url, bearer string, headers map[string]string, body string) (int, []byte, error) {
	argv := []string{"wget", "-S", "-O-", "--header", "Content-Type: application/json", "--post-data", body}
	if bearer != "" {
		argv = append(argv, "--header", "Authorization: Bearer "+bearer)
	}
	for k, v := range headers {
		argv = append(argv, "--header", k+": "+v)
	}
	out, errOut, err := s.exec(ctx, nil, toolbox, append(argv, url)...)
	status := 0
	for _, line := range strings.Split(string(errOut), "\n") {
		if i := strings.Index(line, "HTTP/1."); i >= 0 {
			if _, scanErr := fmt.Sscanf(strings.TrimSpace(line[i:]), "HTTP/1.1 %d", &status); scanErr != nil {
				_, _ = fmt.Sscanf(strings.TrimSpace(line[i:]), "HTTP/1.0 %d", &status)
			}
		}
	}
	if status == 0 && err != nil {
		return 0, nil, fmt.Errorf("POST %s: %w: %s", url, err, strings.TrimSpace(string(errOut)))
	}
	return status, out, nil
}

// session is one long-lived psql process, so a sampler can ask a question every
// second without starting a process each time.
type session struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	errBuf *lockedBuf
	n      int
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.b.String()
	l.b.Reset()
	return s
}

func (s *stack) openSession(ctx context.Context, db string) (*session, error) {
	args := append(s.composeArgs("exec", "-T", toolbox), "psql", "-U", "postgres", "-d", db, "-X", "-A", "-t", "-F", "\t")
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // fixed binary; harness-built arguments
	cmd.Dir = s.dir
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("psql session stdin: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("psql session stdout: %w", err)
	}
	eb := &lockedBuf{}
	cmd.Stderr = eb
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start psql session: %w", err)
	}
	return &session{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<20), errBuf: eb}, nil
}

// query sends one statement and reads its rows up to a sentinel line.
func (p *session) query(ctx context.Context, sql string) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	sentinel := fmt.Sprintf("__END_%d__", p.n)
	if _, err := io.WriteString(p.in, sql+";\n\\echo "+sentinel+"\n"); err != nil {
		return nil, fmt.Errorf("write to psql session: %w", err)
	}
	type result struct {
		rows []string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		var rows []string
		for {
			line, err := p.out.ReadString('\n')
			if err != nil {
				done <- result{nil, fmt.Errorf("read from psql session: %w", err)}
				return
			}
			line = strings.TrimRight(line, "\n")
			if line == sentinel {
				done <- result{rows, nil}
				return
			}
			rows = append(rows, line)
		}
	}()
	select {
	case r := <-done:
		if msg := p.errBuf.take(); msg != "" {
			return r.rows, fmt.Errorf("psql: %s", strings.TrimSpace(msg))
		}
		return r.rows, r.err
	case <-ctx.Done():
		return nil, fmt.Errorf("psql session: %w", ctx.Err())
	}
}

func (p *session) close() {
	_ = p.in.Close()
	_ = p.cmd.Wait()
}

// problem describes a failure that may or may not carry an underlying error.
func problem(err error, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if err == nil {
		return errors.New(msg)
	}
	return fmt.Errorf("%s: %w", msg, err)
}
