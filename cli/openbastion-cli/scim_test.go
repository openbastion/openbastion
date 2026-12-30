package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

func TestSCIM_WhatIsRefusedBeforeTheNetwork(t *testing.T) {
	t.Setenv("INTERNAL_TLS", "required")
	for args, want := range map[string]string{
		"scim":                                                "usage:",
		"scim create-token -authn https://a:1":                "needs -authn and -provider",
		"scim create-token -provider corp":                    "needs -authn and -provider",
		"scim tokens":                                         "needs -authn",
		"scim revoke-token -authn https://a:1":                "needs -authn and -id",
		"scim confirm-departures -authn https://a:1":          "needs -authn and -provider",
		"scim create-token -authn https://a:1 -provider corp": "TLS_",
	} {
		if err := run(strings.Fields(args), strings.NewReader(""), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
}

func TestSCIM_TheSecretIsShownOnce_AndTheListSaysItsState(t *testing.T) {
	dir := t.TempDir()
	ca, err := pki.InitDir(dir, "openbastion.internal", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{mtls.AdminCLI, mtls.Authentication} {
		if _, err := pki.IssueToDir(ca, dir, service, pki.IssueOptions{TTL: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{"INTERNAL_TLS": "required", "TLS_TRUST_DOMAIN": "openbastion.internal", "TLS_CA_FILE": pki.CAFile(dir),
		"TLS_CERT_FILE": pki.CertFile(dir, mtls.AdminCLI), "TLS_KEY_FILE": pki.KeyFile(dir, mtls.AdminCLI)} {
		t.Setenv(name, value)
	}
	cert, err := tls.LoadX509KeyPair(pki.CertFile(dir, mtls.Authentication), pki.KeyFile(dir, mtls.Authentication))
	if err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		switch r.Method + " " + r.URL.Path {
		case "POST /auth/v1/scim-tokens":
			if body["provider"] != "corp" || body["days"] != 365.0 {
				http.Error(w, "no such provider", http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, `{"id": "scimtoken_1", "provider": "corp", "expires_at": "2027-01-02T03:04:05Z", "secret": "obscim_x"}`)
		case "GET /auth/v1/scim-tokens":
			_, _ = io.WriteString(w, `{"tokens": [{"id": "t1", "provider": "corp", "expires_at": "`+at(day)+`"}, {"id": "t2", "provider": "corp", "expires_at": "`+at(-day)+`"}, {"id": "t3", "provider": "corp", "expires_at": "`+at(day)+`", "revoked_at": "`+at(-day)+`"}]}`)
		case "POST /auth/v1/scim-tokens/revoke":
			if body["id"] != "t1" {
				http.Error(w, "no such secret in force", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "POST /auth/v1/scim-departures/confirm":
			if body["provider"] != "corp" || body["hours"] != 2.0 && body["hours"] != 0.0 {
				http.Error(w, "refused", http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"provider": "corp", "until": "2027-01-02T03:04:05Z"}`)
		default:
			t.Errorf("%s %s", r.Method, r.URL)
		}
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	defer ts.Close()
	do := func(args string) (string, error) {
		var out bytes.Buffer
		err := run(strings.Fields(args+" -authn "+ts.URL), strings.NewReader(""), &out)
		return out.String(), err
	}
	if out, err := do("scim create-token -provider corp"); err != nil || strings.Count(out, "obscim_x") != 1 || !strings.Contains(out, "2027-01-02") {
		t.Fatalf("%q %v", out, err)
	}
	if out, err := do("scim create-token -provider nobody"); err == nil || !strings.Contains(err.Error(), "404: no such provider") || out != "" {
		t.Fatalf("%q %v", out, err)
	}
	if out, err := do("scim confirm-departures -provider corp"); err != nil || !strings.Contains(out, "until 2027-01-02T03:04:05Z") {
		t.Fatalf("%q %v", out, err)
	}
	if out, err := do("scim confirm-departures -provider corp -hours 0"); err != nil || !strings.Contains(out, "stays") || strings.Contains(out, "2027") {
		t.Fatalf("%q %v", out, err)
	}
	if out, err := do("scim confirm-departures -provider corp -hours 9"); err == nil || out != "" {
		t.Fatalf("%q %v", out, err)
	}
	out, err := do("scim tokens")
	if err != nil {
		t.Fatal(err)
	}
	for id, state := range map[string]string{"t1": "in force", "t2": "expired", "t3": "revoked"} {
		found := false
		for _, line := range strings.Split(out, "\n") {
			found = found || strings.HasPrefix(line, id+" ") && strings.HasSuffix(line, state)
		}
		if !found {
			t.Errorf("%s is not said %s:\n%s", id, state, out)
		}
	}
	if out, err := do("scim revoke-token -id t1"); err != nil || !strings.Contains(out, "t1 is revoked") {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := do("scim revoke-token -id t9"); err == nil || !strings.Contains(err.Error(), "no such secret") {
		t.Fatalf("%v", err)
	}
}
