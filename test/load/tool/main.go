//go:build load

// Command tool is the part of the load harness that runs inside a throwaway
// container on the compose networks (docker run --rm, cross-compiled for
// linux): there it shares the Docker VM's clock with the servers, so the
// latency of a live snapshot is not smeared by the host's clock, and it
// reaches the internal CRM without anything being published.
//
//	tool viewers  hold many live-status streams open on one campaign
//	tool consents withdraw consent through the CRM's real API
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/measure"
	"github.com/arda-canli/campaign-composer/test/load/viewer"
)

func main() { os.Exit(run()) }

func run() int {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: tool viewers|consents [flags]")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch os.Args[1] {
	case "viewers":
		err = viewersCmd(ctx, os.Args[2:], os.Stdout)
	case "consents":
		err = consentsCmd(ctx, os.Args[2:], os.Stdin, os.Stdout)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tool:", err)
		return 1
	}
	return 0
}

type latencySummary struct {
	N   int     `json:"n"`
	P50 float64 `json:"p50_ms"`
	P95 float64 `json:"p95_ms"`
	P99 float64 `json:"p99_ms"`
	Max float64 `json:"max_ms"`
}

func summarise(ms []float64) latencySummary {
	if len(ms) == 0 {
		return latencySummary{}
	}
	s := measure.Summarize(ms)
	return latencySummary{N: len(ms), P50: measure.Percentile(ms, 50), P95: measure.Percentile(ms, 95), P99: measure.Percentile(ms, 99), Max: s.Max}
}

type viewersReport struct {
	Viewers         int            `json:"viewers"`
	GotFinal        int            `json:"got_final"`
	FinalStatus     map[string]int `json:"final_status"`
	NeverFinal      int            `json:"never_final"`
	PeakEstablished int64          `json:"peak_established"`
	Connects        int            `json:"connect_attempts"`
	Refusals        map[string]int `json:"refusals"`
	ViewersRefused  int            `json:"viewers_refused_at_least_once"`
	Snapshots       int            `json:"snapshots_received"`
	Latency         latencySummary `json:"snapshot_latency_server_at_to_receipt"`
	Breaks          int            `json:"stream_breaks"`
	RampSeconds     float64        `json:"ramp_seconds"`
	RunSeconds      float64        `json:"run_seconds"`
	StartedVM       float64        `json:"started_epoch_seconds"`
	EndedVM         float64        `json:"ended_epoch_seconds"`
}

func viewersCmd(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("viewers", flag.ContinueOnError)
	base := fs.String("base", "http://web", "base URL of the web container")
	campaign := fs.String("campaign", "", "campaign id")
	cookie := fs.String("cookie", "", "session cookie as name=value")
	n := fs.Int("n", 990, "viewers")
	ramp := fs.Int("ramp", 100, "new viewers per second")
	timeout := fs.Duration("timeout", 45*time.Minute, "give up after")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("flags: %w", err)
	}
	if *campaign == "" || *cookie == "" {
		return fmt.Errorf("-campaign and -cookie are required")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	// One transport for all: each viewer holds its own connection anyway.
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 4, MaxConnsPerHost: 0}}
	url := strings.TrimRight(*base, "/") + "/v1/campaigns/" + *campaign + "/live"

	var established, peak atomic.Int64
	results := make([]viewer.Result, *n)
	var wg sync.WaitGroup
	began := time.Now()
	startedVM := float64(began.UnixNano()) / 1e9
	var rampDone time.Time
	interval := time.Second / time.Duration(max(*ramp, 1))
	for i := range *n {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg := viewer.Config{URL: url, Cookie: *cookie, Client: client}
			cfg.OnFirstSnapshot = func() {
				cur := established.Add(1)
				for {
					old := peak.Load()
					if cur <= old || peak.CompareAndSwap(old, cur) {
						break
					}
				}
			}
			results[i] = viewer.Run(ctx, cfg)
			if results[i].Snapshots > 0 {
				established.Add(-1)
			}
		}()
		time.Sleep(interval)
	}
	rampDone = time.Now()
	fmt.Fprintf(os.Stderr, "all %d viewers started after %s\n", *n, rampDone.Sub(began).Round(time.Millisecond))
	// A progress line every 15 s, so a long run shows it is alive.
	stopProgress := make(chan struct{})
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				fmt.Fprintf(os.Stderr, "%s established %d\n", time.Since(began).Round(time.Second), established.Load())
			case <-stopProgress:
				return
			}
		}
	}()
	wg.Wait()
	close(stopProgress)

	rep := viewersReport{
		Viewers: *n, FinalStatus: map[string]int{}, Refusals: map[string]int{}, PeakEstablished: peak.Load(),
		RampSeconds: rampDone.Sub(began).Seconds(), RunSeconds: time.Since(began).Seconds(),
		StartedVM: startedVM, EndedVM: float64(time.Now().UnixNano()) / 1e9,
	}
	var lat []float64
	for _, r := range results {
		if r.GotFinal {
			rep.GotFinal++
			rep.FinalStatus[r.FinalStatus]++
		} else {
			rep.NeverFinal++
		}
		rep.Connects += r.Connects
		refused := 0
		for k, v := range r.Refusals {
			rep.Refusals[k] += v
			refused += v
		}
		if refused > 0 {
			rep.ViewersRefused++
		}
		rep.Snapshots += r.Snapshots
		rep.Breaks += len(r.Breaks)
		lat = append(lat, r.LatenciesMS...)
	}
	rep.Latency = summarise(lat)
	enc := json.NewEncoder(out)
	enc.SetIndent("", " ")
	return enc.Encode(rep)
}

type consentsReport struct {
	Patched    int            `json:"patched"`
	Failed     int            `json:"failed"`
	Statuses   map[string]int `json:"statuses"`
	FirstStart float64        `json:"first_start_epoch_seconds"`
	LastEnd    float64        `json:"last_end_epoch_seconds"`
}

// consentsCmd withdraws consent on both channels for every customer id read
// from stdin (one per line), through PATCH /v1/customers/{id}/consents on the
// CRM, a few at a time.
func consentsCmd(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("consents", flag.ContinueOnError)
	crm := fs.String("crm", "http://crm:8070", "CRM base URL")
	token := fs.String("token", "", "CRM bearer token")
	workers := fs.Int("workers", 16, "parallel requests")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("flags: %w", err)
	}
	var ids []string
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		if id := strings.TrimSpace(sc.Text()); id != "" {
			ids = append(ids, id)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read ids: %w", err)
	}

	rep := consentsReport{Statuses: map[string]int{}}
	var mu sync.Mutex
	jobs := make(chan string)
	var wg sync.WaitGroup
	client := &http.Client{Timeout: 30 * time.Second}
	body := []byte(`{"sms":false,"email":false}`)
	for range *workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				started := float64(time.Now().UnixNano()) / 1e9
				status := patchConsent(ctx, client, strings.TrimRight(*crm, "/"), *token, id, body)
				ended := float64(time.Now().UnixNano()) / 1e9
				mu.Lock()
				rep.Statuses[fmt.Sprint(status)]++
				if status == http.StatusOK {
					rep.Patched++
				} else {
					rep.Failed++
				}
				if rep.FirstStart == 0 || started < rep.FirstStart {
					rep.FirstStart = started
				}
				rep.LastEnd = max(rep.LastEnd, ended)
				mu.Unlock()
			}
		}()
	}
	for _, id := range ids {
		jobs <- id
	}
	close(jobs)
	wg.Wait()
	enc := json.NewEncoder(out)
	enc.SetIndent("", " ")
	return enc.Encode(rep)
}

func patchConsent(ctx context.Context, c *http.Client, crm, token, id string, body []byte) int {
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, crm+"/v1/customers/"+id+"/consents", bytes.NewReader(body))
	if err != nil {
		return 0
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return 0
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}
