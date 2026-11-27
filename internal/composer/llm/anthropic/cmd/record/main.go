//go:build live

// Command record runs one short compose against the real Anthropic API and
// saves every streamed response as a scrubbed cassette, which a normal test
// then replays through the client to prove the decoder on real bytes.
//
// It spends the key in ANTHROPIC_API_KEY, so it is not part of make test:
//
//	ANTHROPIC_API_KEY=... go run -tags live ./internal/composer/llm/anthropic/cmd/record
//
// The run is the real engine (real prompt, real tools) over a static CRM of
// fake customers: a handful of turns that end in a proposal, which records
// the thinking blocks, parallel tool calls and the eagerly streamed
// propose_campaign input that hand-written fixtures can only imitate. Only the
// response bodies are kept, never a header, and an id that names the request,
// the message or the account is replaced before anything is written.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const caseBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

func main() {
	out := flag.String("out", "internal/composer/llm/anthropic/testdata", "where the cassettes are written")
	model := flag.String("model", envOr("LLM_MODEL", "claude-opus-5-5"), "the model to record")
	effort := flag.String("effort", envOr("LLM_EFFORT", "medium"), "the effort level")
	flag.Parse()

	if err := run(*out, *model, *effort); err != nil {
		fmt.Fprintln(os.Stderr, "record:", err)
		os.Exit(1)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func run(outDir, model, effort string) error {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		return fmt.Errorf("ANTHROPIC_API_KEY is not set; this command calls the real API and needs the key")
	}

	tap := &recorder{base: http.DefaultTransport}
	client, err := anthropic.New(anthropic.Options{
		APIKey: config.Secret(key), Model: model, HTTPClient: &http.Client{Transport: tap},
		Log: slog.New(slog.NewTextHandler(os.Stderr, nil)),
	})
	if err != nil {
		return err
	}
	cities := []string{"Ankara", "Antalya", "Bursa", "İstanbul", "İzmir"}
	engine, err := composer.NewEngine(composer.Options{
		LLM: client, CRM: staticCRM{catalog: segment.DefaultCatalog(cities)}, Catalog: segment.DefaultCatalog(cities),
		Model: model, Effort: effort, Registerer: prometheus.NewRegistry(),
	})
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res := engine.Run(ctx, composer.RunInput{
		Kind: composer.KindBrief, Text: caseBrief, Brief: caseBrief,
		Today: time.Now(), CustomerCount: 5000,
	}, nil)
	fmt.Printf("the run ended %q after %d turns (%d input, %d output, %d cache read tokens)\n",
		res.End, res.Turns, res.Usage.InputTokens, res.Usage.OutputTokens, res.Usage.CacheReadTokens)

	streams := tap.recorded()
	if len(streams) == 0 {
		return fmt.Errorf("no response was recorded")
	}
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		return err
	}
	// Everything is scrubbed and checked before the first file is written, so
	// a stream that holds a credential leaves nothing behind.
	scrubbed := make([][]byte, len(streams))
	for i, raw := range streams {
		if scrubbed[i], err = anthropictest.ScrubCassette(raw, key); err != nil {
			return fmt.Errorf("turn %d: %w", i+1, err)
		}
	}
	for i, body := range scrubbed {
		path := filepath.Join(outDir, fmt.Sprintf("cassette-turn-%d.sse", i+1))
		if err := os.WriteFile(path, body, 0o600); err != nil {
			return err
		}
		fmt.Println("wrote", path)
	}
	return nil
}

// recorder is a transport that keeps a copy of every successful response
// body that is read to its end.
type recorder struct {
	base http.RoundTripper
	mu   sync.Mutex
	done [][]byte
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	resp.Body = &teeBody{ReadCloser: resp.Body, onClose: r.keep}
	return resp, nil
}

func (r *recorder) keep(b []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = append(r.done, b)
}

func (r *recorder) recorded() [][]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]byte(nil), r.done...)
}

type teeBody struct {
	io.ReadCloser
	buf     bytes.Buffer
	onClose func([]byte)
}

func (t *teeBody) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	t.buf.Write(p[:n])
	return n, err
}

func (t *teeBody) Close() error {
	t.onClose(t.buf.Bytes())
	return t.ReadCloser.Close()
}

// staticCRM answers every question with the same plausible, entirely
// fictional numbers and customers, so that a recorded run needs no database.
type staticCRM struct{ catalog segment.Catalog }

func (c staticCRM) Count(_ context.Context, r segment.Rule) (crmclient.Count, error) {
	return crmclient.Count{
		Rule: r, Description: segment.Describe(r, c.catalog), Total: 1284, SMS: 1100, Email: 1200, Both: 1050,
		MaxFirstNameLen: crmclient.ChannelInts{SMS: 9, Email: 9},
		NonGSMNames:     &crmclient.ChannelInts{SMS: 90, Email: 110},
	}, nil
}

func (staticCRM) Sample(context.Context, segment.Rule, int, string) ([]crmclient.Customer, error) {
	cart := time.Now().AddDate(0, 0, -6)
	return []crmclient.Customer{
		{FirstName: "Zeynep", LastInitial: "K", City: "İstanbul", District: "Kadıköy", Email: "z***@example.com", Phone: "+90*****1234", SMSConsent: true, EmailConsent: true, LastCartAdd: &cart},
		{FirstName: "Gülşahnur", LastInitial: "A", City: "İstanbul", District: "Beşiktaş", Email: "g***@example.com", Phone: "+90*****5678", EmailConsent: true},
	}, nil
}

func (staticCRM) FindCustomers(context.Context, string, int) ([]crmclient.Customer, error) {
	return nil, nil
}
