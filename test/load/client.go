//go:build load

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/viewer"
)

// api is a client of the campaign API through nginx on the published port, the
// way the browser and the smoke test use it. It signs in once and shares the
// cookie (the sign-in throttle counts attempts per client).
type api struct {
	base   string
	origin string
	hc     *http.Client
}

func newAPI(base string) (*api, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("cookie jar: %w", err)
	}
	tr := &http.Transport{MaxIdleConnsPerHost: 64}
	return &api{base: base, origin: base, hc: &http.Client{Jar: jar, Transport: tr}}, nil
}

func (a *api) login(ctx context.Context, user, pass string) error {
	status, body, err := a.call(ctx, http.MethodPost, "/v1/session", map[string]string{"username": user, "password": pass}, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("sign in = %d: %s", status, body)
	}
	return nil
}

// cookie is the session cookie as a request header value.
func (a *api) cookie() (string, error) {
	u, err := url.Parse(a.base)
	if err != nil {
		return "", fmt.Errorf("parse %q: %w", a.base, err)
	}
	cs := a.hc.Jar.Cookies(u)
	if len(cs) == 0 {
		return "", fmt.Errorf("no session cookie: sign in first")
	}
	return cs[0].Name + "=" + cs[0].Value, nil
}

// call performs one request; out, if not nil, receives a 2xx JSON answer.
func (a *api) call(ctx context.Context, method, path string, body, out any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("encode %s %s: %w", method, path, err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, rd)
	if err != nil {
		return 0, nil, fmt.Errorf("build %s %s: %w", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", a.origin)
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, b, fmt.Errorf("read %s %s: %w", method, path, err)
	}
	if out != nil && resp.StatusCode/100 == 2 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, b, fmt.Errorf("decode %s %s: %w: %.200s", method, path, err, b)
		}
	}
	return resp.StatusCode, b, nil
}

// campaignView is the part of a campaign the harness reads.
type campaignView struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Version  int    `json:"version"`
	Audience *struct {
		Total int `json:"total"`
		SMS   int `json:"sms"`
		Email int `json:"email"`
	} `json:"audience"`
	FailureReason *string `json:"failure_reason"`
}

// The copy every load campaign uses. It has the personalisation variable (C2)
// and stays far under the C1 limits even for the longest name.
const (
	loadSMS     = "Merhaba {{first_name}}, sepetindeki ürünlerde %30 indirim seni bekliyor. Bu hafta geçerli."
	loadSubject = "{{first_name}}, sepetin seni bekliyor: %30 indirim"
	loadBody    = "Merhaba {{first_name}},\n\nSepetine eklediğin ürünler için %30 indirim hakkın hazır. Bu hafta sonuna kadar geçerli.\n\nİyi alışverişler!"
)

func citiesRule(cities []string) map[string]any {
	vals := make([]any, len(cities))
	for i, c := range cities {
		vals[i] = c
	}
	return map[string]any{"conditions": []any{map[string]any{"type": "attribute", "field": "city", "op": "in", "values": vals}}}
}

// newDraft creates a campaign and saves the rule and the copy on it.
func (a *api) newDraft(ctx context.Context, name string, cities []string) (campaignView, error) {
	var c campaignView
	if status, body, err := a.call(ctx, http.MethodPost, "/v1/campaigns", map[string]string{"brief": name}, &c); err != nil || status != http.StatusCreated {
		return c, problem(err, "create campaign: status %d: %s", status, body)
	}
	patch := map[string]any{
		"version": c.Version, "rule": citiesRule(cities),
		"sms_body": loadSMS, "email_subject": loadSubject, "email_body": loadBody,
	}
	if status, body, err := a.call(ctx, http.MethodPatch, "/v1/campaigns/"+c.ID, patch, &c); err != nil || status != http.StatusOK {
		return c, problem(err, "save the draft: status %d: %s", status, body)
	}
	return c, nil
}

func (a *api) approve(ctx context.Context, c campaignView) error {
	status, body, err := a.call(ctx, http.MethodPost, "/v1/campaigns/"+c.ID+"/approve", map[string]int{"version": c.Version}, nil)
	if err != nil {
		return err
	}
	if status != http.StatusAccepted {
		return fmt.Errorf("approve = %d: %s", status, body)
	}
	return nil
}

func (a *api) campaign(ctx context.Context, id string) (campaignView, error) {
	var c campaignView
	status, body, err := a.call(ctx, http.MethodGet, "/v1/campaigns/"+id, nil, &c)
	if err != nil {
		return c, err
	}
	if status != http.StatusOK {
		return c, fmt.Errorf("get campaign = %d: %s", status, body)
	}
	return c, nil
}

// liveConfig is a viewer's configuration for a campaign's stream.
func (a *api) liveConfig(id string) (viewer.Config, error) {
	ck, err := a.cookie()
	if err != nil {
		return viewer.Config{}, err
	}
	return viewer.Config{URL: a.base + "/v1/campaigns/" + id + "/live", Cookie: ck, Client: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 4}}}, nil
}

// waitStatus polls until the campaign reaches one of the statuses, or the
// deadline passes.
func (a *api) waitStatus(ctx context.Context, id string, deadline time.Duration, statuses ...string) (campaignView, error) {
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	for {
		c, err := a.campaign(ctx, id)
		if err == nil {
			for _, s := range statuses {
				if c.Status == s {
					return c, nil
				}
			}
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return c, fmt.Errorf("campaign %s: still %q after %s", id, c.Status, deadline)
		}
	}
}
