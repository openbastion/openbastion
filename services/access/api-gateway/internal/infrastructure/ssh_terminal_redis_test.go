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

	"github.com/redis/go-redis/v9"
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
	if cfg.Address != "redis.internal:6380" || cfg.Namespace != "openbastion:gateway:ssh-terminal:v1" || cfg.TLS.MinVersion != tls.VersionTLS13 || cfg.TLS.ServerName != "redis.internal" || cfg.TLS.RootCAs == nil || cfg.TLS.InsecureSkipVerify || cfg.TLS.GetClientCertificate == nil || cfg.ActiveLease != SSHTerminalRedisDefaultActiveLease || cfg.ReconcileInterval != SSHTerminalRedisDefaultReconcileInterval {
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
		{"active lease too short", "SSH_TERMINAL_REDIS_ACTIVE_LEASE", "5s"},
		{"active lease too long", "SSH_TERMINAL_REDIS_ACTIVE_LEASE", "3m"},
		{"reconciliation too short", "SSH_TERMINAL_REDIS_RECONCILIATION_INTERVAL", "500ms"},
		{"reconciliation too long", "SSH_TERMINAL_REDIS_RECONCILIATION_INTERVAL", "31s"},
		{"reconciliation too slow for lease", "SSH_TERMINAL_REDIS_RECONCILIATION_INTERVAL", "11s"},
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

func TestNewSSHTerminalRedisStoreRequiresVerifiedMutualTLS(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	defer client.Close()
	if store, err := NewSSHTerminalRedisStore(client, SSHTerminalRedisConfig{Namespace: "openbastion:test", EncryptionKey: [32]byte{1}}); err == nil {
		if store != nil {
			t.Fatal("store was created over a plaintext Redis client")
		}
		t.Fatal("plaintext Redis client was accepted")
	}
}

func TestNewSSHTerminalRedisStoreAcceptsVerifiedMutualTLS(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	cfg, err := LoadSSHTerminalRedisConfig(validRedisLookup(ca, cert, key))
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: cfg.Address, Username: cfg.Username, Password: cfg.Password, TLSConfig: cfg.TLS})
	defer client.Close()
	store, err := NewSSHTerminalRedisStore(client, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if store == nil {
		t.Fatal("verified mutual-TLS Redis store was not created")
	}
}

func TestNewSSHTerminalRedisStoreRejectsTLSClientWithoutConfiguredACL(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	cfg, err := LoadSSHTerminalRedisConfig(validRedisLookup(ca, cert, key))
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: cfg.Address, TLSConfig: cfg.TLS})
	defer client.Close()
	if _, err := NewSSHTerminalRedisStore(client, cfg); err == nil {
		t.Fatal("mTLS client without the configured Redis ACL identity was accepted")
	}
}

func TestNewSSHTerminalRedisStoreRejectsMismatchedACLIdentity(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	cfg, err := LoadSSHTerminalRedisConfig(validRedisLookup(ca, cert, key))
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: cfg.Address, Username: "other-user", Password: cfg.Password, TLSConfig: cfg.TLS})
	defer client.Close()
	if _, err := NewSSHTerminalRedisStore(client, cfg); err == nil {
		t.Fatal("Redis client with a mismatched ACL identity was accepted")
	}
}

func TestNewSSHTerminalOwnerIsProcessUnique(t *testing.T) {
	first, err := NewSSHTerminalOwner("gateway-pod-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewSSHTerminalOwner("gateway-pod-1")
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !strings.HasPrefix(first, "gateway-pod-1:") || len(strings.TrimPrefix(first, "gateway-pod-1:")) != 32 {
		t.Fatal("Gateway owner identity is not unique and well-formed")
	}
}

func TestNewSSHTerminalOwnerRejectsInvalidInstanceLabel(t *testing.T) {
	for _, value := range []string{"", "  ", strings.Repeat("x", 129), "gateway\nattacker"} {
		if _, err := NewSSHTerminalOwner(value); err == nil {
			t.Fatalf("invalid instance label %q accepted", value)
		}
	}
}

func TestLoadSSHTerminalRedisConfigAcceptsBoundedLeaseTuning(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	base := validRedisLookup(ca, cert, key)
	lookup := func(name string) string {
		switch name {
		case "SSH_TERMINAL_REDIS_ACTIVE_LEASE":
			return "60s"
		case "SSH_TERMINAL_REDIS_RECONCILIATION_INTERVAL":
			return "10s"
		default:
			return base(name)
		}
	}
	cfg, err := LoadSSHTerminalRedisConfig(lookup)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ActiveLease != time.Minute || cfg.ReconcileInterval != 10*time.Second {
		t.Fatalf("unexpected lease tuning: %s / %s", cfg.ActiveLease, cfg.ReconcileInterval)
	}
}

// ADR-0206: the registry of takeover tickets shares neither identity, namespace nor key with the
// observation's or the SSH terminal's: whoever reads one of those writes in no one's session.
func TestLoadTakeoverAttachRedisConfig_SharesNothing(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	ssh := validRedisLookup(ca, cert, key)
	settings := map[string]string{}
	for _, name := range []string{"ADDR", "USERNAME", "PASSWORD", "NAMESPACE", "TLS_SERVER_NAME", "TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE", "ENCRYPTION_KEY"} {
		for _, prefix := range []string{"SSH_TERMINAL", "SHADOW_ATTACH", "TAKEOVER_ATTACH"} {
			settings[prefix+"_REDIS_"+name] = ssh("SSH_TERMINAL_REDIS_" + name)
		}
	}
	for prefix, letter := range map[string]string{"SHADOW_ATTACH": "s", "TAKEOVER_ATTACH": "t"} {
		settings[prefix+"_REDIS_USERNAME"] = "user-" + letter
		settings[prefix+"_REDIS_PASSWORD"] = "password-" + letter
		settings[prefix+"_REDIS_NAMESPACE"] = "openbastion:gateway:" + letter
		settings[prefix+"_REDIS_ENCRYPTION_KEY"] = base64.StdEncoding.EncodeToString([]byte(strings.Repeat(letter, 32)))
	}
	load := func(name, value string) (SSHTerminalRedisConfig, error) {
		return LoadTakeoverAttachRedisConfig(func(asked string) string {
			if asked == name {
				return value
			}
			return settings[asked]
		})
	}
	cfg, err := load("", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Username != "user-t" || cfg.Password != "password-t" || cfg.Namespace != "openbastion:gateway:t" || string(cfg.EncryptionKey[:]) != strings.Repeat("t", 32) {
		t.Fatalf("the takeover's store reads another's settings: %s %s", cfg.Username, cfg.Namespace)
	}
	for _, prefix := range []string{"SSH_TERMINAL", "SHADOW_ATTACH"} {
		for _, name := range []string{"USERNAME", "PASSWORD", "NAMESPACE", "ENCRYPTION_KEY"} {
			shared := settings[prefix+"_REDIS_"+name]
			_, err := load("TAKEOVER_ATTACH_REDIS_"+name, shared)
			if err == nil {
				t.Errorf("the takeover may share %s of %s", name, prefix)
			} else if strings.Contains(err.Error(), shared) {
				t.Errorf("the refusal repeats a setting: %v", err)
			}
		}
	}
	// An installation whose secrets were never drawn (init-redis.sh): refused, not opened without them.
	for _, name := range []string{"PASSWORD", "ENCRYPTION_KEY", "TLS_CERT_FILE"} {
		if _, err := load("TAKEOVER_ATTACH_REDIS_"+name, ""); err == nil {
			t.Errorf("a store without its %s was accepted", name)
		}
	}
}
