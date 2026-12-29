// Package kubetarget is what an account of a Kubernetes cluster says of its target (ADR-0238): the
// cluster to recognise, and the one container a shell opens in. The Vault stores it; the Kubernetes
// Proxy obeys it.
package kubetarget

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"net"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrInvalid is wrapped by every refusal of a target; its text says what is wrong, and never what was given.
var ErrInvalid = errors.New("invalid Kubernetes target")

// ErrInvalidToken: the secret of a Kubernetes account is the token of a service account, and nothing else.
var ErrInvalidToken = errors.New("the secret of a Kubernetes account is one service account token, without spaces nor line breaks: not a kubeconfig, a certificate nor a password")

const (
	maxAuthorities    = 8
	maxAuthorityBytes = 64 << 10
	maxCommandWords   = 16
	maxWordBytes      = 256
	maxTokenBytes     = 16 << 10
	minTokenBytes     = 16
	maxLabels         = 8
)

// Target is the target of one account. The operator chooses none of it.
type Target struct {
	// Authority is the PEM of the cluster's certificate authority, and ServerName the exact name its
	// server proves: both are pinned, and the system's authorities are never used.
	Authority  string `json:"certificateAuthority"`
	ServerName string `json:"serverName"`
	Namespace  string `json:"namespace"`
	// Pod is the exact name of one pod, or PodSelector the labels of those the operator chooses among
	// ("app=web,tier=front", every one required): one of the two, never both.
	Pod         string `json:"pod,omitempty"`
	PodSelector string `json:"podSelector,omitempty"`
	Container   string `json:"container"`
	// Command is the shell and its arguments.
	Command []string `json:"command"`
	// NodeAccess permits a container that reaches the node it runs on.
	NodeAccess bool `json:"nodeAccessAllowed"`
}

var (
	label = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	// The name, or the value, of a label.
	labelWord = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)
	token     = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)
)

func isName(s string) bool {
	if len(s) > 253 {
		return false
	}
	for part := range strings.SplitSeq(s, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}

// Normalized checks a target and returns the form to store: /bin/sh when no command is given.
func (t Target) Normalized() (Target, error) {
	refuse := func(what string) (Target, error) { return Target{}, fmt.Errorf("%w: %s", ErrInvalid, what) }
	authorities, err := parseAuthorities(t.Authority)
	if err != nil {
		return Target{}, err
	}
	var canonical bytes.Buffer
	for _, c := range authorities {
		if err := pem.Encode(&canonical, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}); err != nil {
			return Target{}, err
		}
	}
	t.Authority = canonical.String()
	t.ServerName = strings.ToLower(strings.TrimSpace(t.ServerName))
	if ip := net.ParseIP(t.ServerName); ip != nil {
		t.ServerName = ip.String()
	} else if !isName(t.ServerName) {
		return refuse("serverName is the exact DNS name or IP address of the API server's certificate")
	}
	if !label.MatchString(t.Namespace) {
		return refuse("namespace is the name of one namespace")
	}
	switch {
	case (t.Pod == "") == (strings.TrimSpace(t.PodSelector) == ""):
		return refuse("either pod, the exact name of one pod, or podSelector, the labels of several")
	case t.Pod != "" && !isName(t.Pod):
		return refuse("pod is the exact name of one pod")
	case t.Pod == "":
		labels, err := parseSelector(t.PodSelector)
		if err != nil {
			return Target{}, err
		}
		words := make([]string, 0, len(labels))
		for _, key := range slices.Sorted(maps.Keys(labels)) {
			words = append(words, key+"="+labels[key])
		}
		t.PodSelector = strings.Join(words, ",")
	default:
		t.PodSelector = ""
	}
	if !label.MatchString(t.Container) {
		return refuse("container is the name of one container of the pod")
	}
	if len(t.Command) == 0 {
		t.Command = []string{"/bin/sh"}
	}
	if len(t.Command) > maxCommandWords {
		return refuse("command has at most 16 words")
	}
	for i, word := range t.Command {
		if (i == 0 && strings.TrimSpace(word) == "") || len(word) > maxWordBytes || !utf8.ValidString(word) || strings.ContainsFunc(word, unicode.IsControl) {
			return refuse("command is a shell and its arguments, each of at most 256 bytes and without control characters")
		}
	}
	t.Command = slices.Clone(t.Command)
	return t, nil
}

// parseSelector reads "key=value,key=value". Every pair is an equality: a selector that says what a pod
// is not would select the pods nobody thought of.
func parseSelector(selector string) (map[string]string, error) {
	invalid := fmt.Errorf("%w: podSelector is 1 to 8 labels, key=value, separated by commas", ErrInvalid)
	labels := map[string]string{}
	for pair := range strings.SplitSeq(selector, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		name := key
		if prefix, rest, prefixed := strings.Cut(key, "/"); prefixed {
			if !isName(prefix) {
				return nil, invalid
			}
			name = rest
		}
		if _, twice := labels[key]; !ok || twice || len(labels) == maxLabels || !labelWord.MatchString(name) || !labelWord.MatchString(value) {
			return nil, invalid
		}
		labels[key] = value
	}
	return labels, nil
}

// Selects says whether a pod with these labels is one of the account's: always, for an account that
// names its pod.
func (t Target) Selects(labels map[string]string) bool {
	if t.PodSelector == "" {
		return true
	}
	wanted, err := parseSelector(t.PodSelector)
	if err != nil {
		return false
	}
	for key, value := range wanted {
		if got, ok := labels[key]; !ok || got != value {
			return false
		}
	}
	return true
}

// Clone is a copy that shares nothing with t.
func (t *Target) Clone() *Target {
	if t == nil {
		return nil
	}
	c := *t
	c.Command = slices.Clone(t.Command)
	return &c
}

func parseAuthorities(text string) ([]*x509.Certificate, error) {
	invalid := fmt.Errorf("%w: certificateAuthority is 1 to 8 PEM certificates of authorities, and nothing else", ErrInvalid)
	if len(text) > maxAuthorityBytes {
		return nil, invalid
	}
	var out []*x509.Certificate
	for rest := []byte(text); len(bytes.TrimSpace(rest)) > 0; {
		rest = bytes.TrimSpace(rest)
		// A text between two blocks is skipped by pem.Decode: refused, or a key pasted wrong would be.
		if !bytes.HasPrefix(rest, []byte("-----BEGIN CERTIFICATE-----")) {
			return nil, invalid
		}
		block, after := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" || len(out) == maxAuthorities {
			return nil, invalid
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !c.BasicConstraintsValid || !c.IsCA {
			return nil, invalid
		}
		out, rest = append(out, c), after
	}
	if len(out) == 0 {
		return nil, invalid
	}
	return out, nil
}

// ErrNotTheCluster: the server did not prove to be the pinned one. No byte of the token was sent.
var ErrNotTheCluster = errors.New("the server is not the pinned cluster")

// TLS is the configuration of every connection to the cluster: the pinned authority and name, a
// certificate made for a server, TLS 1.2 at least.
func (t Target) TLS() (*tls.Config, error) {
	authorities, err := parseAuthorities(t.Authority)
	if err != nil {
		return nil, err
	}
	if t.ServerName == "" {
		return nil, fmt.Errorf("%w: no serverName", ErrInvalid)
	}
	roots := x509.NewCertPool()
	for _, c := range authorities {
		roots.AddCert(c)
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    roots,
		ServerName: t.ServerName,
		VerifyConnection: func(s tls.ConnectionState) error {
			// crypto/x509 takes a certificate that names no usage as one for every usage.
			if len(s.PeerCertificates) == 0 || !slices.Contains(s.PeerCertificates[0].ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
				return fmt.Errorf("%w: its certificate is not one of a server", ErrNotTheCluster)
			}
			return nil
		},
	}, nil
}

// CheckToken refuses what cannot be the token of a service account.
func CheckToken(secret []byte) error {
	if len(secret) < minTokenBytes || len(secret) > maxTokenBytes || !token.Match(secret) {
		return ErrInvalidToken
	}
	return nil
}
