package auth_test

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/auth"
)

func TestLogs_NeverCarryPasswordsCookiesOrSecrets(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.SecretNext = secretB })
	const (
		wrongUser = "wrong-user-xyz"
		wrongPass = "wrong-pass-xyz"
	)

	var cookies []string
	issued := f.signIn()
	cookies = append(cookies, issued)
	f.login(wrongUser, wrongPass)
	f.login(username, wrongPass)
	f.do(http.MethodPost, "/v1/session", withJSONBody(`{"username":"`+username+`","password":"`+password+`"`)) // truncated JSON
	for range 5 {
		f.login(username, wrongPass, withRemote(clientA))
	}
	f.login(username, password, withRemote(clientA)) // throttled
	f.do(http.MethodGet, "/protected", withCookie(issued+"x"))
	f.do(http.MethodGet, "/protected")
	f.do(http.MethodPost, "/protected", withCookie(issued), withHeader("Sec-Fetch-Site", "cross-site"))
	f.do(http.MethodDelete, "/v1/session", withCookie(issued))
	foreign := issuedBy(t, secretB, username)
	cookies = append(cookies, foreign)
	f.do(http.MethodGet, "/protected", withCookie(foreign)) // accepted through SecretNext
	f.clock.Advance(13 * time.Hour)
	f.do(http.MethodGet, "/protected", withCookie(issued)) // expired

	logs := f.logs.String()
	if logs == "" {
		t.Fatal("nothing was logged; the scenario should have produced records")
	}
	forbidden := []string{password, wrongPass, wrongUser, secretA, secretB}
	for _, c := range cookies {
		payload, sig, _ := strings.Cut(c, ".")
		forbidden = append(forbidden, c, payload, sig)
	}
	for _, s := range forbidden {
		if strings.Contains(logs, s) {
			t.Errorf("the logs contain %q:\n%s", s, logs)
		}
	}
}

// A failed login is an Info record with the category of the failure and
// nothing that identifies what was typed.
func TestLogs_AFailedLoginLogsOnlyTheReasonCategory(t *testing.T) {
	f := newFixture(t)
	f.login("mallory", "guess")
	for range 4 {
		f.login(username, "guess", withRemote(clientA))
	}
	f.login(username, "guess", withRemote(clientA)) // the fifth failure
	f.login(username, "guess", withRemote(clientA)) // throttled

	var reasons []string
	sc := bufio.NewScanner(strings.NewReader(f.logs.String()))
	for sc.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatalf("log line is not JSON: %v: %s", err, sc.Text())
		}
		reason, ok := rec["reason"].(string)
		if !ok || (reason != "bad_credentials" && reason != "throttled") {
			continue
		}
		if rec["level"] != "INFO" {
			t.Errorf("%s record has level %v, want INFO", reason, rec["level"])
		}
		for k := range rec {
			switch k {
			case "time", "level", "msg", "reason":
			default:
				t.Errorf("%s record has an extra attribute %q: %s", reason, k, sc.Text())
			}
		}
		reasons = append(reasons, reason)
	}

	want := []string{"bad_credentials", "bad_credentials", "bad_credentials", "bad_credentials", "bad_credentials", "bad_credentials", "throttled"}
	if len(reasons) != len(want) {
		t.Fatalf("reasons = %v, want %v", reasons, want)
	}
	for i := range want {
		if reasons[i] != want[i] {
			t.Errorf("reasons = %v, want %v", reasons, want)
			break
		}
	}
}
