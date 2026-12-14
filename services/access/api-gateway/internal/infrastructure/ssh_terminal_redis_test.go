package infrastructure

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func redisTLSFixture(t *testing.T) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caT := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Redis test CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	caDER, err := x509.CreateCertificate(rand.Reader, caT, caT, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(dir, "ca.pem")
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0600); err != nil {
		t.Fatal(err)
	}
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientT := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "api-gateway"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientT, caT, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, key := filepath.Join(dir, "client.pem"), filepath.Join(dir, "client-key.pem")
	if err = os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER}), 0600); err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	return ca, cert, key
}

func validRedisLookup(ca, cert, key string) func(string) string {
	values := map[string]string{
		"SSH_TERMINAL_REDIS_ADDR":            "redis.internal:6380",
		"SSH_TERMINAL_REDIS_USERNAME":        "gateway-user",
		"SSH_TERMINAL_REDIS_PASSWORD":        "redis-test-secret",
		"SSH_TERMINAL_REDIS_NAMESPACE":       "openbastion:gateway:ssh-terminal:v1",
		"SSH_TERMINAL_REDIS_TLS_SERVER_NAME": "redis.internal",
		"SSH_TERMINAL_REDIS_TLS_CA_FILE":     ca,
		"SSH_TERMINAL_REDIS_TLS_CERT_FILE":   cert,
		"SSH_TERMINAL_REDIS_TLS_KEY_FILE":    key,
		"SSH_TERMINAL_REDIS_ENCRYPTION_KEY":  base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
	}
	return func(name string) string { return values[name] }
}

func TestLoadSSHTerminalRedisConfig(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	cfg, err := LoadSSHTerminalRedisConfig(validRedisLookup(ca, cert, key))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != "redis.internal:6380" || cfg.Namespace != "openbastion:gateway:ssh-terminal:v1" || cfg.TLS.MinVersion != tls.VersionTLS13 || cfg.TLS.ServerName != "redis.internal" || cfg.TLS.RootCAs == nil || cfg.TLS.InsecureSkipVerify || cfg.TLS.GetClientCertificate == nil {
		t.Fatalf("unexpected TLS/Redis config: %#v", cfg)
	}
	if cert, err := cfg.TLS.GetClientCertificate(&tls.CertificateRequestInfo{}); err != nil || cert == nil || cert.PrivateKey == nil {
		t.Fatalf("client certificate callback failed: %v", err)
	}
	if string(cfg.EncryptionKey[:]) != strings.Repeat("k", 32) {
		t.Fatal("encryption key was not loaded")
	}
}

func TestLoadSSHTerminalRedisConfigRejectsInvalidInputs(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	base := validRedisLookup(ca, cert, key)
	cases := []struct{ name, field, value string }{
		{"missing password", "SSH_TERMINAL_REDIS_PASSWORD", ""},
		{"URL address", "SSH_TERMINAL_REDIS_ADDR", "rediss://redis.internal:6380"},
		{"invalid port", "SSH_TERMINAL_REDIS_ADDR", "redis.internal:70000"},
		{"invalid namespace", "SSH_TERMINAL_REDIS_NAMESPACE", "bad namespace"},
		{"missing server name", "SSH_TERMINAL_REDIS_TLS_SERVER_NAME", ""},
		{"missing client key", "SSH_TERMINAL_REDIS_TLS_KEY_FILE", ""},
		{"invalid encryption key", "SSH_TERMINAL_REDIS_ENCRYPTION_KEY", "not-base64"},
		{"short encryption key", "SSH_TERMINAL_REDIS_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("short"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(name string) string {
				if name == tc.field {
					return tc.value
				}
				return base(name)
			}
			if _, err := LoadSSHTerminalRedisConfig(lookup); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}

func TestNewSSHTerminalRedisClientRejectsIncompleteConfiguration(t *testing.T) {
	if client, err := NewSSHTerminalRedisClient(context.Background(), SSHTerminalRedisConfig{}); err == nil {
		if client != nil {
			_ = client.Close()
		}
		t.Fatal("incomplete config accepted")
	}
}

func TestNewSSHTerminalRedisClientHonorsCancelledContext(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	cfg, err := LoadSSHTerminalRedisConfig(validRedisLookup(ca, cert, key))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if client, err := NewSSHTerminalRedisClient(ctx, cfg); err == nil {
		if client != nil {
			_ = client.Close()
		}
		t.Fatal("cancelled context accepted")
	}
}
