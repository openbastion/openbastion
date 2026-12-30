// Package infrastructure holds the only two calls of target-discovery: a list asked of the cluster it runs
// in, and a report to the Vault.
package infrastructure

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/services/vault/target-discovery/internal/application"
)

const (
	apiVersion = "openbastion.com/v1alpha1"
	resource   = "openbastiontargets"
	// maxAnswer holds MaxDeclarations declarations with what the cluster keeps beside each.
	maxAnswer = 2 * kubetarget.MaxDeclarations * kubetarget.MaxDeclarationBytes
)

// Cluster asks the API server of the cluster this pod runs in. The token and the authority are read again
// each time: the cluster renews both.
type Cluster struct {
	// URL is https://host[:port], and nothing else.
	URL, TokenFile, AuthorityFile string
}

// CheckURL refuses an address the token must not go to.
func (c Cluster) CheckURL() error {
	u, err := url.Parse(c.URL)
	if err != nil || u.Hostname() == "" || c.URL != "https://"+u.Host {
		return errors.New("the address of the cluster is https://host:port, and nothing else")
	}
	return nil
}

type targetList struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Continue string `json:"continue"`
	} `json:"metadata"`
	Items []struct {
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Spec json.RawMessage `json:"spec"`
	} `json:"items"`
}

// Declarations implements application.Cluster.
func (c Cluster) Declarations(ctx context.Context, namespace string) ([]application.Declaration, error) {
	client, token, err := c.open()
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	// One more than may be read tells a namespace that has too many. No resourceVersion: the cluster answers
	// with its last state, never with one it kept.
	path := fmt.Sprintf("%s/apis/%s/namespaces/%s/%s?limit=%d", c.URL, apiVersion, url.PathEscape(namespace), resource, kubetarget.MaxDeclarations+1)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "openbastion-target-discovery")
	resp, err := client.Do(req)
	if err != nil {
		return nil, unreachable(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, errors.New("the cluster does not take the token of this pod (401)")
	case http.StatusForbidden:
		return nil, errors.New("this pod may not read the declarations of the namespace, or the namespace is gone (403)")
	case http.StatusNotFound:
		return nil, errors.New("the cluster does not know the type OpenBastionTarget (404)")
	default:
		return nil, fmt.Errorf("the cluster answers HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, unreachable(err)
	}
	if len(raw) > maxAnswer {
		return nil, application.ErrTooMany
	}
	var list targetList
	if json.Unmarshal(raw, &list) != nil || list.APIVersion != apiVersion || list.Kind != "OpenBastionTargetList" || list.Items == nil {
		return nil, errors.New("the answer is not a list of OpenBastionTarget")
	}
	if len(list.Items) > kubetarget.MaxDeclarations || list.Metadata.Continue != "" {
		return nil, application.ErrTooMany
	}
	out, size := make([]application.Declaration, 0, len(list.Items)), 0
	for _, item := range list.Items {
		if item.Metadata.Namespace != namespace {
			return nil, errors.New("the answer holds the declarations of another namespace")
		}
		spec := item.Spec
		if len(spec) == 0 {
			spec = json.RawMessage("null")
		}
		size += len(spec)
		out = append(out, application.Declaration{Name: item.Metadata.Name, Spec: spec})
	}
	if size > kubetarget.MaxDeclarations*kubetarget.MaxDeclarationBytes*3/4 { // what the Vault reads, names included
		return nil, application.ErrTooMany
	}
	return out, nil
}

func (c Cluster) open() (*http.Client, string, error) {
	token, err := os.ReadFile(c.TokenFile)
	if err != nil {
		return nil, "", fmt.Errorf("the token of this pod: %w", err)
	}
	token = bytes.TrimSpace(token)
	if kubetarget.CheckToken(token) != nil {
		return nil, "", errors.New("the token of this pod is not one of a service account")
	}
	authority, err := os.ReadFile(c.AuthorityFile)
	if err != nil {
		return nil, "", fmt.Errorf("the authority of the cluster: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(authority) {
		return nil, "", errors.New("the authority of the cluster holds no certificate")
	}
	return &http.Client{
		// A redirect would carry the token to where the answer says.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, TLSHandshakeTimeout: 5 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second, MaxResponseHeaderBytes: 64 << 10},
	}, string(token), nil
}

// unreachable says why no answer came, without the text of the error: it changes with each attempt, and one
// line is written each time what is said changes.
func unreachable(err error) error {
	var certificate *tls.CertificateVerificationError
	switch {
	case errors.As(err, &certificate):
		return errors.New("the server is not the cluster this pod runs in: its certificate does not verify")
	case errors.Is(err, context.DeadlineExceeded), os.IsTimeout(err):
		return errors.New("the cluster does not answer in time")
	}
	return errors.New("the cluster cannot be reached")
}
