package infrastructure

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/transit"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/restore"
)

func TestTransitKeyAvailabilityProvesHistoricalDEKWithOriginalAAD(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}

	const token = "s.restore-test-token"
	sessionID := "restore-session-42"
	keyID := "transit:transit/video-dek"
	aad := domain.DEKAssociatedData(keyID, sessionID)
	dek := make([]byte, 32)
	if _, err := rand.Read(dek); err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	sealed := gcm.Seal(nonce, nonce, dek, aad)
	ciphertext := "vault:v4:" + base64.StdEncoding.EncodeToString(sealed)

	decryptCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != token {
			t.Errorf("unexpected Transit token")
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/transit/keys/video-dek":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"latest_version": 4, "min_decryption_version": 2,
				"keys": map[string]any{"2": map[string]any{}, "3": map[string]any{}, "4": map[string]any{}},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/transit/decrypt/video-dek":
			decryptCalls++
			var input map[string]string
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Errorf("decode decrypt request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			gotAAD, err := base64.StdEncoding.DecodeString(input["associated_data"])
			if err != nil {
				t.Errorf("decode AAD: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(input["ciphertext"], "vault:v4:"))
			if err != nil || len(raw) < gcm.NonceSize() {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			plaintext, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], gotAAD)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"errors": []string{"authentication failed"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"plaintext": base64.StdEncoding.EncodeToString(plaintext)}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := transit.New(transit.Config{Addr: server.URL, Key: "video-dek", TokenFile: tokenPath})
	if err != nil {
		t.Fatal(err)
	}
	verifier := TransitKeyAvailability{Client: client}
	version := restore.KeyVersion{Provider: "transit", KeyID: client.KeyID(), Version: "4"}
	wrapped := restore.WrappedKey{SessionID: sessionID, KeyID: keyID, Ciphertext: []byte(ciphertext)}

	if err := verifier.VerifyWrappedKey(context.Background(), version, wrapped); err != nil {
		t.Fatalf("valid historical wrapped DEK was rejected: %v", err)
	}
	if decryptCalls != 1 {
		t.Fatalf("decrypt calls = %d, want 1", decryptCalls)
	}

	wrongSession := wrapped
	wrongSession.SessionID = "another-session"
	if err := verifier.VerifyWrappedKey(context.Background(), version, wrongSession); err == nil {
		t.Fatal("wrapped DEK was accepted with a different session AAD")
	}

	wrongVersion := version
	wrongVersion.Version = "3"
	before := decryptCalls
	if err := verifier.VerifyWrappedKey(context.Background(), wrongVersion, wrapped); err == nil {
		t.Fatal("wrapped DEK was accepted against a different manifest key version")
	}
	if decryptCalls != before {
		t.Fatal("version mismatch reached the Transit decrypt endpoint")
	}

	wrongKey := wrapped
	wrongKey.KeyID = "transit:transit/another-key"
	if err := verifier.VerifyWrappedKey(context.Background(), version, wrongKey); err == nil {
		t.Fatal("wrapped DEK was accepted under a different key identity")
	}
}

func TestTransitKeyAvailabilityRejectsNon256BitDEK(t *testing.T) {
	key := make([]byte, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	sessionID := "short-dek-session"
	keyID := "transit:transit/video-dek"
	aad := domain.DEKAssociatedData(keyID, sessionID)
	nonce := make([]byte, gcm.NonceSize())
	sealed := gcm.Seal(nonce, nonce, make([]byte, 16), aad)
	ciphertext := "vault:v4:" + base64.StdEncoding.EncodeToString(sealed)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"latest_version": 4, "min_decryption_version": 1, "keys": map[string]any{"4": map[string]any{}},
			}})
			return
		}
		var input map[string]string
		_ = json.NewDecoder(r.Body).Decode(&input)
		plain, _ := base64.StdEncoding.DecodeString(input["associated_data"])
		_ = plain
		raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(input["ciphertext"], "vault:v4:"))
		decoded, openErr := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], aad)
		if openErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"plaintext": base64.StdEncoding.EncodeToString(decoded)}})
	}))
	defer server.Close()

	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte("s.test"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := transit.New(transit.Config{Addr: server.URL, Key: "video-dek", TokenFile: tokenPath})
	if err != nil {
		t.Fatal(err)
	}
	err = (TransitKeyAvailability{Client: client}).VerifyWrappedKey(context.Background(),
		restore.KeyVersion{Provider: "transit", KeyID: keyID, Version: "4"},
		restore.WrappedKey{SessionID: sessionID, KeyID: keyID, Ciphertext: []byte(ciphertext)})
	if err == nil || !strings.Contains(err.Error(), "invalid length") {
		t.Fatalf("16-byte DEK error = %v, want invalid length", err)
	}
}
