//go:build load

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// statsStream is `docker stats` left running: one reading of every container
// about a second apart, where hostMonitor's `--no-stream` calls take two seconds
// each and cannot see a send that lasts ten. It is read-only, like the other.
// The first reading of a container is dropped: Docker computes a CPU share
// between two readings and the first has nothing to compare with.
type statsStream struct {
	mu      sync.Mutex
	samples []hostSample
	cmd     *exec.Cmd
	done    chan struct{}
}

// docker stats clears the screen before every refresh, even into a pipe.
const clearScreen = "\x1b[2J\x1b[H"

type statsLine struct {
	Name     string `json:"Name"`
	CPUPerc  string `json:"CPUPerc"`
	MemUsage string `json:"MemUsage"`
}

func startStatsStream(ctx context.Context) (*statsStream, error) {
	cmd := exec.CommandContext(ctx, "docker", "stats", "--format", "{{json .}}") //nolint:gosec // fixed, read-only command
	// Its own process group: `docker` can start the real client as a child, and
	// killing only the parent leaves the child holding the pipe open.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &statsStream{cmd: cmd, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 0, 1<<16), 1<<20)
		var cur *hostSample
		var loadAt time.Time
		flush := func() {
			if cur != nil && len(cur.CPU) > 0 {
				s.mu.Lock()
				s.samples = append(s.samples, *cur)
				s.mu.Unlock()
			}
		}
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, clearScreen) {
				flush()
				cur = &hostSample{At: time.Now(), CPU: map[string]float64{}, MemMiB: map[string]float64{}}
				line = strings.TrimPrefix(line, clearScreen)
				// The load average is read about every five seconds: it is a
				// context number, and a fork per second is not free.
				if time.Since(loadAt) > 5*time.Second {
					cur.Load1, cur.Load5 = readLoad(ctx)
					loadAt = time.Now()
				}
			}
			if cur == nil || line == "" {
				continue
			}
			var l statsLine
			if json.Unmarshal([]byte(line), &l) != nil {
				continue
			}
			cpu, _ := strconv.ParseFloat(strings.TrimSuffix(l.CPUPerc, "%"), 64)
			if name, ok := strings.CutPrefix(l.Name, "campaign-composer-"); ok && !strings.HasPrefix(l.Name, "campaign-composer-test-") {
				cur.CPU[strings.TrimSuffix(name, "-1")] = cpu
				if f := strings.Fields(l.MemUsage); len(f) > 0 {
					cur.MemMiB[strings.TrimSuffix(name, "-1")] = parseMiB(f[0])
				}
			} else {
				cur.OtherCPU += cpu
			}
		}
		flush()
	}()
	return s, nil
}

// finish stops the stream and returns what it read, without the first reading.
func (s *statsStream) finish() []hostSample {
	if s.cmd.Process != nil {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	}
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
	}
	_ = s.cmd.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.samples) > 1 {
		return append([]hostSample(nil), s.samples[1:]...)
	}
	return nil
}
