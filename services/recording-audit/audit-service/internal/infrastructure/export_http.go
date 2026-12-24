package infrastructure

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/webhook"
)

// exportTimeout bounds one batch: a receiver that acknowledges only what it has written is slower
// than one that takes an alert.
const exportTimeout = 30 * time.Second

const (
	minExportTokenBytes = 16
	maxExportTokenBytes = 4096
)

// ExportConfig is where the chain is exported and how this service proves who it is there.
type ExportConfig struct {
	URL       string
	CAFile    string // empty: the system's authorities
	CertFile  string
	KeyFile   string
	TokenFile string
}

// HTTPExport is application.ExportSink over HTTPS (ADR-0227 §2 and §10).
type HTTPExport struct{ endpoint *webhook.Endpoint }

// NewHTTPExport refuses a receiver to which this service would not prove who it is, and reads every
// file once: what cannot be used is known at start.
func NewHTTPExport(c ExportConfig) (*HTTPExport, error) {
	endpoint, err := webhook.New(c.URL)
	if err != nil {
		return nil, fmt.Errorf("AUDIT_EXPORT_URL: %w", err)
	}
	if len(endpoint.Where()) > 256 {
		return nil, errors.New("AUDIT_EXPORT_URL: the host is too long")
	}
	if (c.CertFile == "") != (c.KeyFile == "") {
		return nil, errors.New("AUDIT_EXPORT_CERT_FILE and AUDIT_EXPORT_KEY_FILE go together")
	}
	if c.CertFile == "" && c.TokenFile == "" {
		return nil, errors.New("AUDIT_EXPORT_CERT_FILE with AUDIT_EXPORT_KEY_FILE, or AUDIT_EXPORT_TOKEN_FILE, is required: otherwise anyone could write to the receiver in this service's place")
	}
	if c.CertFile != "" && !strings.HasPrefix(endpoint.Where(), "https:") && c.TokenFile == "" {
		return nil, errors.New("AUDIT_EXPORT_CERT_FILE proves nothing over http; use https or AUDIT_EXPORT_TOKEN_FILE")
	}
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return nil, fmt.Errorf("AUDIT_EXPORT_CA_FILE: %w", err)
		}
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.New("AUDIT_EXPORT_CA_FILE holds no certificate")
		}
	}
	if c.CertFile != "" {
		load := func() (*tls.Certificate, error) {
			cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
			if err != nil {
				return nil, fmt.Errorf("AUDIT_EXPORT_CERT_FILE, AUDIT_EXPORT_KEY_FILE: %w", err)
			}
			return &cert, nil
		}
		if _, err := load(); err != nil {
			return nil, err
		}
		// Read at each connection: a renewed certificate is taken without a restart.
		config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return load() }
	}
	endpoint.WithTLS(config).WithTimeout(exportTimeout).WithContentType("application/x-ndjson")
	if c.TokenFile != "" {
		read := func() (string, error) { return readExportToken(c.TokenFile) }
		if _, err := read(); err != nil {
			return nil, err
		}
		endpoint.WithBearer(read)
	}
	return &HTTPExport{endpoint: endpoint}, nil
}

// readExportToken never repeats what the file holds.
func readExportToken(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("AUDIT_EXPORT_TOKEN_FILE: %w", err)
	}
	token := strings.TrimRight(string(raw), "\r\n")
	if len(token) < minExportTokenBytes || len(token) > maxExportTokenBytes {
		return "", fmt.Errorf("AUDIT_EXPORT_TOKEN_FILE must hold a token of %d to %d bytes", minExportTokenBytes, maxExportTokenBytes)
	}
	for _, c := range []byte(token) {
		if c <= ' ' || c > '~' {
			return "", errors.New("AUDIT_EXPORT_TOKEN_FILE holds a space, a control or a non-ASCII character")
		}
	}
	return token, nil
}

func (h *HTTPExport) Send(ctx context.Context, lines []byte) (int, error) {
	return h.endpoint.Post(ctx, "OpenBastion-Audit-Service", lines)
}

func (h *HTTPExport) Where() string { return h.endpoint.Where() }
