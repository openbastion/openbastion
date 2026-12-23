package transit_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSign_ReturnsTheSignatureAndTheVersionOfTheKey(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	message := []byte("a checkpoint\x00 of the chain")
	var path, answer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.Path
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		input, _ := base64.StdEncoding.DecodeString(in["input"])
		sig := answer
		if sig == "" {
			sig = "vault:v3:" + base64.StdEncoding.EncodeToString(ed25519.Sign(private, input))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"signature": sig}})
	}))
	t.Cleanup(srv.Close)
	c := client(t, srv.URL)

	sig, version, err := c.Sign(context.Background(), message)
	if err != nil || version != 3 || !ed25519.Verify(public, message, sig) {
		t.Fatalf("Sign: version %d, %v; the signature must verify under the public key", version, err)
	}
	if path != "POST /v1/transit/sign/k1" {
		t.Errorf("asked %q", path)
	}

	b64 := base64.StdEncoding.EncodeToString
	for name, a := range map[string]string{
		"no version":           b64(sig),
		"version 0":            "vault:v0:" + b64(sig),
		"not base64":           "vault:v1:***",
		"another kind of key":  "vault:v1:" + b64(bytes.Repeat([]byte{1}, 71)),
		"a truncated Ed25519":  "vault:v1:" + b64(sig[:63]),
		"a version and no end": "vault:v1:",
	} {
		answer = a
		if got, v, err := c.Sign(context.Background(), message); err == nil || got != nil || v != 0 {
			t.Errorf("%s: accepted as (%x, %d)", name, got, v)
		}
	}
	path = ""
	if _, _, err := c.Sign(context.Background(), nil); err == nil || path != "" {
		t.Errorf("an empty message: %v, asked %q — want a refusal before any request", err, path)
	}
}

func TestSign_ARefusalDoesNotRepeatTheToken(t *testing.T) {
	f := newFake(t)
	f.status = http.StatusForbidden
	_, _, err := client(t, f.srv.URL).Sign(context.Background(), []byte("m"))
	if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), token) {
		t.Fatalf("Sign refused by Transit: %v", err)
	}
}
