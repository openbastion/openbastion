package infrastructure_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/services/vault/target-discovery/internal/application"
	"github.com/openbastion/openbastion/services/vault/target-discovery/internal/infrastructure"
)

const token = "eyJhbGciOiJSUzI1NiJ9.e30.c2ln"

func write(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func clusterThat(t *testing.T, answer http.HandlerFunc) infrastructure.Cluster {
	t.Helper()
	s := httptest.NewTLSServer(answer)
	t.Cleanup(s.Close)
	s.Config.ErrorLog = nil
	authority := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	return infrastructure.Cluster{URL: s.URL, TokenFile: write(t, "token", token+"\n"), AuthorityFile: write(t, "ca.crt", string(authority))}
}

func list(items ...string) string {
	return `{"apiVersion":"openbastion.com/v1alpha1","kind":"OpenBastionTargetList","metadata":{"resourceVersion":"7","continue":""},"items":[` + strings.Join(items, ",") + `]}`
}

func item(namespace, name, spec string) string {
	return fmt.Sprintf(`{"metadata":{"name":%q,"namespace":%q,"uid":"u","managedFields":[{}]},"spec":%s}`, name, namespace, spec)
}

func TestCluster_AsksOneListAndTakesOnlyNamesAndSpecs(t *testing.T) {
	asked := ""
	c := clusterThat(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.RequestURI + " " + r.Header.Get("Authorization")
		_, _ = io.WriteString(w, list(item("billing", "web", `{"protocol":"ssh","unknown":1}`), `{"metadata":{"name":"bare","namespace":"billing"}}`))
	})
	got, err := c.Declarations(context.Background(), "billing")
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(got); string(raw) != `[{"name":"web","spec":{"protocol":"ssh","unknown":1}},{"name":"bare","spec":null}]` {
		t.Fatalf("%s", raw)
	}
	if want := "GET /apis/openbastion.com/v1alpha1/namespaces/billing/openbastiontargets?limit=201 Bearer " + token; asked != want {
		t.Fatalf("asked %s, want %s", asked, want)
	}
	// The cluster renews the token in place.
	if err := os.WriteFile(c.TokenFile, []byte("renewed-"+token), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Declarations(context.Background(), "billing"); err != nil || !strings.HasSuffix(asked, "Bearer renewed-"+token) {
		t.Fatalf("%v, asked %s", err, asked)
	}
}

func TestCluster_WhatIsNotTheWholeListIsAFailure(t *testing.T) {
	many := func(n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = item("billing", fmt.Sprintf("t%d", i), "{}")
		}
		return list(items...)
	}
	large := strings.Repeat("x", 13<<10)
	heavy := make([]string, 199)
	for i := range heavy {
		heavy[i] = item("billing", fmt.Sprintf("t%d", i), `{"description":"`+large+`"}`)
	}
	for name, tc := range map[string]struct {
		status  int
		body    string
		tooMany bool
	}{
		"201":                      {200, many(201), true},
		"more to ask for":          {200, strings.Replace(many(3), `"continue":""`, `"continue":"abc"`, 1), true},
		"more than is read":        {200, list(item("billing", "a", `"`+strings.Repeat("x", 7<<20)+`"`)), true},
		"more than the Vault does": {200, list(heavy...), true},
		"no token":                 {401, "", false},
		"no right":                 {403, "", false},
		"no such type":             {404, "", false},
		"an outage":                {503, list(), false},
		"a redirect":               {307, "", false},
		"another kind":             {200, strings.Replace(list(), "OpenBastionTargetList", "Status", 1), false},
		"another version":          {200, strings.Replace(list(), "v1alpha1", "v2", 1), false},
		"no items":                 {200, `{"apiVersion":"openbastion.com/v1alpha1","kind":"OpenBastionTargetList"}`, false},
		"cut short":                {200, list(item("billing", "a", "{}"))[:90], false},
		"another namespace":        {200, list(item("shop", "a", "{}")), false},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			c := clusterThat(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls > 1 { // a redirect was followed: it ends here
					_, _ = io.WriteString(w, list())
					return
				}
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			got, err := c.Declarations(context.Background(), "billing")
			if err == nil || got != nil || errors.Is(err, application.ErrTooMany) != tc.tooMany || calls != 1 {
				t.Fatalf("%d declarations, %v, %d calls", len(got), err, calls)
			}
		})
	}
	c := clusterThat(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, many(200)) })
	if got, err := c.Declarations(context.Background(), "billing"); err != nil || len(got) != 200 {
		t.Fatalf("200: %d, %v", len(got), err)
	}
	c = clusterThat(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, list()) })
	if got, err := c.Declarations(context.Background(), "billing"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("none: %v, %v", got, err)
	}
}

func TestCluster_TheTokenGoesToTheClusterOnly(t *testing.T) {
	calls := 0
	count := func(http.ResponseWriter, *http.Request) { calls++ }
	real, other := clusterThat(t, count), clusterThat(t, count)
	for name, c := range map[string]infrastructure.Cluster{
		"another server":  {URL: other.URL, TokenFile: real.TokenFile, AuthorityFile: write(t, "ca.crt", "none")},
		"no authority":    {URL: real.URL, TokenFile: real.TokenFile, AuthorityFile: real.AuthorityFile + ".absent"},
		"no token":        {URL: real.URL, TokenFile: real.TokenFile + ".absent", AuthorityFile: real.AuthorityFile},
		"an empty token":  {URL: real.URL, TokenFile: write(t, "token", "\n"), AuthorityFile: real.AuthorityFile},
		"a broken token":  {URL: real.URL, TokenFile: write(t, "token", token+"\nX-Other: 1"), AuthorityFile: real.AuthorityFile},
		"an unknown name": {URL: strings.Replace(real.URL, "127.0.0.1", "localhost", 1), TokenFile: real.TokenFile, AuthorityFile: real.AuthorityFile},
	} {
		if _, err := c.Declarations(context.Background(), "billing"); err == nil || strings.Contains(err.Error(), token) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if calls != 0 {
		t.Fatalf("%d requests reached a server", calls)
	}
	for _, bad := range []string{"", "http://k:443", "https://", "k:443", "https://k/path", "https://u:p@k", "https://k?x=1", "https://k#x"} {
		if (infrastructure.Cluster{URL: bad}).CheckURL() == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := (infrastructure.Cluster{URL: "https://kubernetes.default.svc"}).CheckURL(); err != nil {
		t.Error(err)
	}
}

func TestVaultClient_SaysAStateOrAProblem(t *testing.T) {
	var got string
	status := http.StatusNoContent
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + string(raw)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "an answer nobody repeats")
	}))
	defer s.Close()
	v := &infrastructure.VaultClient{BaseURL: s.URL, Client: s.Client()}
	const route = "PUT /vault/v1/declared-targets "
	if err := v.Report(context.Background(), "billing", []application.Declaration{}); err != nil || got != route+`{"namespace":"billing","declarations":[]}` {
		t.Fatalf("%v %s", err, got)
	}
	if err := v.ReportUnread(context.Background(), "billing", kubetarget.NamespaceUnreadable); err != nil || got != route+`{"namespace":"billing","problem":"unreadable","declarations":null}` {
		t.Fatalf("%v %s", err, got)
	}
	got = ""
	if err := v.Report(context.Background(), "billing", nil); err == nil || got != "" {
		t.Fatalf("no state passed for an empty one: %v %s", err, got)
	}
	status = http.StatusServiceUnavailable
	if err := v.Report(context.Background(), "billing", []application.Declaration{}); err == nil || err.Error() != "HTTP 503" {
		t.Fatal(err)
	}
}
