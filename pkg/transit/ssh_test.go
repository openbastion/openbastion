package transit_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/transit"
)

func TestSignSSHKey_AsksForOneNameOneTerminalAndNothingElse(t *testing.T) {
	var path, token string
	var asked map[string]any
	status, answer := http.StatusOK, `{"data":{"signed_key":"the-certificate"}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, token, asked = r.Method+" "+r.URL.Path, r.Header.Get("X-Vault-Token"), nil
		_ = json.NewDecoder(r.Body).Decode(&asked)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("s.the-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := transit.New(transit.Config{Addr: server.URL, Key: "k", TokenFile: file})
	if err != nil {
		t.Fatal(err)
	}
	r := transit.SSHSignRequest{Mount: "ssh-client", Role: "openbastion", PublicKey: "ssh-ed25519 AAAA", Principal: "openbastion-acc_1", KeyID: "sess_1", TTL: 45 * time.Second}
	got, err := client.SignSSHKey(context.Background(), r)
	if err != nil || got != "the-certificate" {
		t.Fatalf("%q, %v", got, err)
	}
	want := map[string]any{"public_key": "ssh-ed25519 AAAA", "valid_principals": "openbastion-acc_1", "key_id": "sess_1", "cert_type": "user", "ttl": "45s",
		"extensions": map[string]any{"permit-pty": ""}, "critical_options": map[string]any{}}
	if path != "POST /v1/ssh-client/sign/openbastion" || token != "s.the-token" || !reflect.DeepEqual(asked, want) {
		t.Fatalf("%s %s %v", path, token, asked)
	}
	r.SourceAddress = "10.0.0.5"
	if _, err := client.SignSSHKey(context.Background(), r); err != nil || !reflect.DeepEqual(asked["critical_options"], map[string]any{"source-address": "10.0.0.5"}) {
		t.Fatalf("%v, %v", err, asked["critical_options"])
	}

	answer = `{"data":{}}`
	if _, err := client.SignSSHKey(context.Background(), r); err == nil {
		t.Fatal("an answer without a certificate was accepted")
	}
	status, answer = http.StatusBadRequest, `{"errors":["refused for s.the-token"]}`
	if _, err := client.SignSSHKey(context.Background(), r); err == nil || !strings.Contains(err.Error(), "400") || strings.Contains(err.Error(), "s.the-token") {
		t.Fatalf("a refusal: %v", err)
	}

	path = ""
	for _, bad := range [][2]string{{"", "r"}, {"../sys", "r"}, {"ssh", ""}, {"ssh", "a/b"}, {"ssh", "r?x=1"}} {
		r.Mount, r.Role = bad[0], bad[1]
		if _, err := client.SignSSHKey(context.Background(), r); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if path != "" {
		t.Errorf("a refused path was called: %s", path)
	}
}
