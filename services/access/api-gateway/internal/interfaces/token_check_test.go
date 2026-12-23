package interfaces_test

// ADR-0229 §2: a token that cannot be checked is refused, and not said to be invalid: a client that
// reads 401 throws its token away.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

func TestGateway_ATokenThatCannotBeCheckedIs503_ARefusedOneIs401_AndNothingIsForwarded(t *testing.T) {
	forwarded := 0
	behind := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { forwarded++ }))
	defer behind.Close()
	ask := func(authURL string) (int, string) {
		t.Helper()
		gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: authURL}, application.NewRateLimiter(1000, time.Minute),
			application.NewRateLimiter(1000, time.Minute), authURL, behind.URL, behind.URL, behind.URL, "")
		srv := httptest.NewServer(gw.Routes())
		defer srv.Close()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/sessions", nil)
		req.Header.Set("Authorization", "Bearer t")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b := make([]byte, 200)
		n, _ := res.Body.Read(b)
		return res.StatusCode, string(b[:n])
	}
	for name, c := range map[string]struct {
		status, want int
		body         string
	}{
		"refused":            {401, 401, "invalid token"},
		"account unreadable": {503, 503, "x"},
		"a failure":          {500, 503, "x"},
		"not our caller":     {403, 503, "x"},
		"not an answer":      {200, 503, "<html>"},
	} {
		auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, c.body, c.status) }))
		got, body := ask(auth.URL)
		auth.Close()
		if got != c.want || (c.want == 503) != strings.Contains(body, "cannot be checked now") {
			t.Errorf("%s: %d %q, want %d", name, got, body, c.want)
		}
	}
	if got, body := ask("http://127.0.0.1:1"); got != 503 {
		t.Errorf("nobody answers: %d %q", got, body)
	}
	if forwarded != 0 {
		t.Errorf("%d requests forwarded", forwarded)
	}
}
