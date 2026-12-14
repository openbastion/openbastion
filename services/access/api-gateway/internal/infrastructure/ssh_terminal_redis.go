package infrastructure

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	sshTerminalRedisDialTimeout              = 3 * time.Second
	sshTerminalRedisReadTimeout              = 2 * time.Second
	sshTerminalRedisWriteTimeout             = 2 * time.Second
	sshTerminalRedisPoolTimeout              = 2 * time.Second
	SSHTerminalRedisDefaultActiveLease       = 30 * time.Second
	SSHTerminalRedisDefaultReconcileInterval = 5 * time.Second
	sshTerminalRedisMinActiveLease           = 15 * time.Second
	sshTerminalRedisMaxActiveLease           = 2 * time.Minute
	sshTerminalRedisMinReconcileInterval     = time.Second
	sshTerminalRedisMaxReconcileInterval     = 30 * time.Second
)

// SSHTerminalRedisConfig contains only validated Redis connection material.
// The encryption key is independent from Redis and must come from a deployment secret.
type SSHTerminalRedisConfig struct {
	Address           string
	Username          string
	Password          string
	Namespace         string
	EncryptionKey     [32]byte
	ActiveLease       time.Duration
	ReconcileInterval time.Duration
	TLS               *tls.Config
}

// LoadSSHTerminalRedisConfig reads strict, non-defaulting configuration. Redis
// credentials, TLS client identity and the AES-256 key are all mandatory.
func LoadSSHTerminalRedisConfig(lookup func(string) string) (SSHTerminalRedisConfig, error) {
	if lookup == nil {
		return SSHTerminalRedisConfig{}, errors.New("SSH terminal Redis configuration lookup is required")
	}
	get := func(name string) string { return strings.TrimSpace(lookup(name)) }
	address, username, password := get("SSH_TERMINAL_REDIS_ADDR"), get("SSH_TERMINAL_REDIS_USERNAME"), lookup("SSH_TERMINAL_REDIS_PASSWORD")
	namespace, serverName := get("SSH_TERMINAL_REDIS_NAMESPACE"), get("SSH_TERMINAL_REDIS_TLS_SERVER_NAME")
	if address == "" || username == "" || strings.TrimSpace(password) == "" || namespace == "" || serverName == "" {
		return SSHTerminalRedisConfig{}, errors.New("SSH terminal Redis address, ACL credentials, namespace and TLS server name are required")
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" {
		return SSHTerminalRedisConfig{}, errors.New("SSH_TERMINAL_REDIS_ADDR must be a host:port address")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return SSHTerminalRedisConfig{}, errors.New("SSH_TERMINAL_REDIS_ADDR has an invalid port")
	}
	if !validSSHTerminalRedisNamespace(namespace) {
		return SSHTerminalRedisConfig{}, errors.New("SSH_TERMINAL_REDIS_NAMESPACE is invalid")
	}

	caPEM, err := os.ReadFile(get("SSH_TERMINAL_REDIS_TLS_CA_FILE"))
	if err != nil {
		return SSHTerminalRedisConfig{}, errors.New("cannot read SSH terminal Redis TLS CA file")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return SSHTerminalRedisConfig{}, errors.New("SSH terminal Redis TLS CA file contains no certificates")
	}
	certFile, keyFile := get("SSH_TERMINAL_REDIS_TLS_CERT_FILE"), get("SSH_TERMINAL_REDIS_TLS_KEY_FILE")
	if certFile == "" || keyFile == "" {
		return SSHTerminalRedisConfig{}, errors.New("SSH terminal Redis mutual TLS client certificate and key are required")
	}
	if _, err := tls.LoadX509KeyPair(certFile, keyFile); err != nil {
		return SSHTerminalRedisConfig{}, errors.New("cannot load SSH terminal Redis mutual TLS client identity")
	}
	keyBytes, err := base64.StdEncoding.DecodeString(get("SSH_TERMINAL_REDIS_ENCRYPTION_KEY"))
	if err != nil || len(keyBytes) != 32 {
		return SSHTerminalRedisConfig{}, errors.New("SSH_TERMINAL_REDIS_ENCRYPTION_KEY must be base64-encoded 32-byte AES-256 key material")
	}
	var encryptionKey [32]byte
	copy(encryptionKey[:], keyBytes)
	var zeroKey [32]byte
	if encryptionKey == zeroKey {
		return SSHTerminalRedisConfig{}, errors.New("SSH_TERMINAL_REDIS_ENCRYPTION_KEY must not be all zeroes")
	}
	activeLease, err := boundedRedisDuration(get("SSH_TERMINAL_REDIS_ACTIVE_LEASE"), SSHTerminalRedisDefaultActiveLease, sshTerminalRedisMinActiveLease, sshTerminalRedisMaxActiveLease)
	if err != nil {
		return SSHTerminalRedisConfig{}, errors.New("SSH_TERMINAL_REDIS_ACTIVE_LEASE must be between 15s and 2m")
	}
	reconcileInterval, err := boundedRedisDuration(get("SSH_TERMINAL_REDIS_RECONCILIATION_INTERVAL"), SSHTerminalRedisDefaultReconcileInterval, sshTerminalRedisMinReconcileInterval, sshTerminalRedisMaxReconcileInterval)
	if err != nil {
		return SSHTerminalRedisConfig{}, errors.New("SSH_TERMINAL_REDIS_RECONCILIATION_INTERVAL must be between 1s and 30s")
	}
	if reconcileInterval > activeLease/3 {
		return SSHTerminalRedisConfig{}, errors.New("SSH terminal Redis reconciliation interval must not exceed one third of the active lease")
	}

	return SSHTerminalRedisConfig{
		Address: address, Username: username, Password: password, Namespace: namespace,
		EncryptionKey: encryptionKey, ActiveLease: activeLease, ReconcileInterval: reconcileInterval,
		TLS: &tls.Config{
			MinVersion: tls.VersionTLS13, ServerName: serverName, RootCAs: roots,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				cert, err := tls.LoadX509KeyPair(certFile, keyFile)
				if err != nil {
					return nil, errors.New("SSH terminal Redis client identity could not be reloaded")
				}
				return &cert, nil
			},
		},
	}, nil
}

func boundedRedisDuration(value string, fallback, minimum, maximum time.Duration) (time.Duration, error) {
	if value == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration < minimum || duration > maximum {
		return 0, errors.New("duration is outside the permitted range")
	}
	return duration, nil
}

func validSSHTerminalRedisTiming(activeLease, reconcileInterval time.Duration) bool {
	if activeLease == 0 {
		activeLease = SSHTerminalRedisDefaultActiveLease
	}
	if reconcileInterval == 0 {
		reconcileInterval = SSHTerminalRedisDefaultReconcileInterval
	}
	return activeLease >= sshTerminalRedisMinActiveLease && activeLease <= sshTerminalRedisMaxActiveLease && reconcileInterval >= sshTerminalRedisMinReconcileInterval && reconcileInterval <= sshTerminalRedisMaxReconcileInterval && reconcileInterval <= activeLease/3
}

// NewSSHTerminalRedisClient creates and verifies the TLS-protected Redis connection.
// It never logs configuration values or Redis error strings that might contain them.
func validSSHTerminalRedisNamespace(value string) bool {
	if len(value) == 0 || len(value) > 128 || strings.HasPrefix(value, ":") || strings.HasSuffix(value, ":") || strings.Contains(value, "::") {
		return false
	}
	for i, r := range value {
		valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || (i > 0 && (r == ':' || r == '_' || r == '-'))
		if !valid {
			return false
		}
	}
	return true
}

func NewSSHTerminalRedisClient(ctx context.Context, cfg SSHTerminalRedisConfig) (*redis.Client, error) {
	var zeroKey [32]byte
	_, port, addressErr := net.SplitHostPort(cfg.Address)
	portNumber, portErr := strconv.Atoi(port)
	if ctx == nil || addressErr != nil || portErr != nil || portNumber < 1 || portNumber > 65535 || cfg.Username == "" || strings.TrimSpace(cfg.Password) == "" || !validSSHTerminalRedisNamespace(cfg.Namespace) || cfg.EncryptionKey == zeroKey || cfg.TLS == nil || cfg.TLS.MinVersion < tls.VersionTLS13 || cfg.TLS.ServerName == "" || cfg.TLS.RootCAs == nil || cfg.TLS.InsecureSkipVerify || cfg.TLS.GetClientCertificate == nil && len(cfg.TLS.Certificates) == 0 || !validSSHTerminalRedisTiming(cfg.ActiveLease, cfg.ReconcileInterval) {
		return nil, errors.New("SSH terminal Redis configuration is incomplete or insecure")
	}
	client := redis.NewClient(&redis.Options{
		Addr: cfg.Address, Username: cfg.Username, Password: cfg.Password,
		DialTimeout: sshTerminalRedisDialTimeout, ReadTimeout: sshTerminalRedisReadTimeout,
		WriteTimeout: sshTerminalRedisWriteTimeout, PoolTimeout: sshTerminalRedisPoolTimeout,
		PoolSize: 16, MinIdleConns: 2, MaxRetries: 1, ContextTimeoutEnabled: true,
		MinRetryBackoff: 50 * time.Millisecond, MaxRetryBackoff: 250 * time.Millisecond,
		ConnMaxIdleTime: 5 * time.Minute, ConnMaxLifetime: 30 * time.Minute,
		TLSConfig: cfg.TLS.Clone(),
	})
	pingCtx, cancel := context.WithTimeout(ctx, sshTerminalRedisDialTimeout)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("SSH terminal Redis connectivity or TLS verification failed")
	}
	return client, nil
}

// NewSSHTerminalOwner creates a process-unique lease identity. The instance
// label aids operations, while the random suffix prevents a restarted Pod from
// inheriting an old process owner's still-live lease during split-brain windows.
func NewSSHTerminalOwner(instance string) (string, error) {
	instance = strings.TrimSpace(instance)
	if instance == "" || len(instance) > 128 || strings.ContainsAny(instance, "\x00\r\n") {
		return "", errors.New("SSH terminal Gateway instance identity is invalid")
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", errors.New("SSH terminal Gateway owner identity could not be generated")
	}
	return instance + ":" + hex.EncodeToString(random), nil
}
