// Package cluster is all the Kubernetes Proxy says to an API server (ADR-0238 §1): what a token may do,
// what a pod is, and a shell in one of its containers. Every answer of the cluster is hostile until read.
package cluster

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

// The reasons a shell does not open. They are said to the operator and written in the audit; none
// holds a word of the cluster's.
const (
	CodeUnverified    = "pin_mismatch"       // the server is not the pinned cluster
	CodeRefusedToken  = "target_auth_failed" // the cluster does not know the token
	CodeAddress       = "target_refused"     // the policy of addresses refuses the server
	CodeUnreachable   = "cluster_unreachable"
	CodeSite          = "site_unreachable" // no agent of its remote site answers (ADR-0250)
	CodeAnswer        = "cluster_answer"   // it does not answer as an API server
	CodeForbidden     = "cluster_forbidden"
	CodeTokenTooBroad = "token_too_broad"
	CodePod           = "pod_unavailable"
	CodeReplaced      = "pod_replaced"
	CodeNotChosen     = "pod_not_chosen"
	CodeNodeAccess    = "node_access"
	CodeShell         = "shell_unavailable"
	CodeConfiguration = "configuration"
)

// Refusal is why the shell did not open. Detail is for the audit.
type Refusal struct {
	Code   string
	Detail string
	Err    error
}

func (r *Refusal) Error() string {
	text := "kubernetes: " + r.Code
	if r.Detail != "" {
		text += " (" + r.Detail + ")"
	}
	return text
}
func (r *Refusal) Unwrap() error { return r.Err }

// ScreenEndCode makes pkg/proxycore audit a server that is not the pinned one, and a refused token.
func (r *Refusal) ScreenEndCode() string { return r.Code }

// maxAnswer is above any pod: a cluster stores no object of more than about 1.5 MiB.
const maxAnswer = 4 << 20

// Client speaks to the cluster of one session. Its connections verify the pinned authority and name
// before any byte of the token.
type Client struct {
	base    string
	target  kubetarget.Target
	http    *http.Client
	token   string
	session string
	offered map[string]string // the pods of the selection the operator was offered, and their identifiers
	chosen  string            // the identifier of the one chosen
}

// DialFunc connects to an address the policy accepts.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// New makes the client of a session. address is host:port; token is copied, since HTTP headers are
// strings: Close forgets it.
func New(dial DialFunc, address string, target kubetarget.Target, token []byte, sessionID string) (*Client, error) {
	configuration := func(err error) error { return &Refusal{Code: CodeConfiguration, Err: err} }
	target, err := target.Normalized()
	if err != nil {
		return nil, configuration(err)
	}
	if err := kubetarget.CheckToken(token); err != nil {
		return nil, configuration(err)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || port == "" {
		return nil, configuration(errors.New("the address of the cluster is not host:port"))
	}
	tlsConfig, err := target.TLS()
	if err != nil {
		return nil, configuration(err)
	}
	return &Client{
		base: (&url.URL{Scheme: "https", Host: net.JoinHostPort(host, port)}).String(), target: target, token: string(token), session: sessionID,
		http: &http.Client{
			// A redirect would carry the token to where the cluster says.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				Proxy: nil, DialContext: dial, TLSClientConfig: tlsConfig, TLSHandshakeTimeout: 5 * time.Second,
				// WebSocket needs HTTP/1.1.
				TLSNextProto:           map[string]func(string, *tls.Conn) http.RoundTripper{},
				MaxResponseHeaderBytes: 64 << 10, MaxIdleConns: 1, IdleConnTimeout: 30 * time.Second, DisableCompression: true,
			},
		},
	}, nil
}

// Close forgets the token and drops the connection kept between two requests.
func (c *Client) Close() {
	c.token = ""
	c.http.CloseIdleConnections()
}

func (c *Client) header() http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+c.token)
	// The cluster's own audit names the session (ADR-0238 §13).
	h.Set("Audit-ID", c.session)
	h.Set("User-Agent", "openbastion-kubernetes-proxy/"+c.session)
	return h
}

func (c *Client) podPath() string {
	return "/api/v1/namespaces/" + url.PathEscape(c.target.Namespace) + "/pods/" + url.PathEscape(c.target.Pod)
}

// ask sends one request and reads its bounded JSON answer.
func (c *Client) ask(ctx context.Context, method, path string, body []byte, want int, into any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return &Refusal{Code: CodeConfiguration, Err: err}
	}
	req.Header = c.header()
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return transportRefusal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		return statusRefusal(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return transportRefusal(err)
	}
	if len(data) > maxAnswer {
		return &Refusal{Code: CodeAnswer, Detail: "answer too long"}
	}
	if err := json.Unmarshal(data, into); err != nil {
		return &Refusal{Code: CodeAnswer, Detail: "not the JSON of an API server"}
	}
	return nil
}

// transportRefusal says why no answer came, without the text of the error, which may quote the server.
func transportRefusal(err error) error {
	var certificate *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	switch {
	case errors.Is(err, targetdial.ErrRefused):
		return &Refusal{Code: CodeAddress, Err: err}
	case errors.Is(err, agentlink.ErrSiteUnreachable):
		return &Refusal{Code: CodeSite, Err: err}
	case errors.As(err, &certificate), errors.Is(err, kubetarget.ErrNotTheCluster):
		return &Refusal{Code: CodeUnverified, Err: err}
	case errors.As(err, &record):
		return &Refusal{Code: CodeAnswer, Detail: "not TLS", Err: err}
	}
	return &Refusal{Code: CodeUnreachable, Err: err}
}

func statusRefusal(status int) error {
	detail := fmt.Sprintf("HTTP %d", status)
	switch {
	case status == http.StatusUnauthorized:
		return &Refusal{Code: CodeRefusedToken, Detail: detail}
	case status == http.StatusForbidden:
		return &Refusal{Code: CodeForbidden, Detail: detail}
	case status == http.StatusNotFound:
		return &Refusal{Code: CodePod, Detail: detail}
	}
	return &Refusal{Code: CodeAnswer, Detail: detail}
}
