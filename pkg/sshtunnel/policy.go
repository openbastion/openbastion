// Package sshtunnel defines the account-scoped SSH local-forwarding policy shared by
// Password Vault, Session Broker and SSH Proxy (ADR-0204).
package sshtunnel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
)

const MaxDestinations = 32

var ErrInvalidPolicy = errors.New("invalid SSH tunnel policy")

// Destination is one exact TCP endpoint an account may reach through local forwarding.
// Host is a canonical DNS name or IP literal; Port is an explicit TCP port.
type Destination struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Policy is intentionally an allowlist, not a set of patterns. An empty list denies all tunnels.
type Policy struct {
	Destinations []Destination `json:"destinations"`
}

// NormalizeHost canonicalizes a DNS name or IP literal. It deliberately does not perform IDNA
// conversion: administrators must enter ASCII DNS names in their canonical form.
func NormalizeHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" || len(host) > 253 || strings.ContainsAny(host, "\x00\r\n /\\@?#[]") {
		return "", fmt.Errorf("%w: host", ErrInvalidPolicy)
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), nil
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" || len(host) > 253 {
		return "", fmt.Errorf("%w: DNS name", ErrInvalidPolicy)
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("%w: DNS label", ErrInvalidPolicy)
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return "", fmt.Errorf("%w: DNS name must be ASCII", ErrInvalidPolicy)
			}
		}
	}
	return host, nil
}

// Normalize validates and canonicalizes one destination.
func (d Destination) Normalize() (Destination, error) {
	host, err := NormalizeHost(d.Host)
	if err != nil {
		return Destination{}, err
	}
	if d.Port < 1 || d.Port > 65535 {
		return Destination{}, fmt.Errorf("%w: port must be between 1 and 65535", ErrInvalidPolicy)
	}
	return Destination{Host: host, Port: d.Port}, nil
}

// Normalized validates the entire allowlist, rejects duplicates, and returns canonical entries.
func (p Policy) Normalized() (Policy, error) {
	if len(p.Destinations) > MaxDestinations {
		return Policy{}, fmt.Errorf("%w: at most %d destinations", ErrInvalidPolicy, MaxDestinations)
	}
	out := Policy{Destinations: make([]Destination, 0, len(p.Destinations))}
	seen := make(map[string]struct{}, len(p.Destinations))
	for _, raw := range p.Destinations {
		d, err := raw.Normalize()
		if err != nil {
			return Policy{}, err
		}
		key := net.JoinHostPort(d.Host, strconv.Itoa(d.Port))
		if _, ok := seen[key]; ok {
			return Policy{}, fmt.Errorf("%w: duplicate destination", ErrInvalidPolicy)
		}
		seen[key] = struct{}{}
		out.Destinations = append(out.Destinations, d)
	}
	return out, nil
}

// Allows reports whether the requested endpoint exactly matches a normalized allowlist entry.
// A malformed request is denied; the caller must never treat the request as an authorization.
func (p Policy) Allows(host string, port uint32) bool {
	if port == 0 || port > 65535 {
		return false
	}
	normalized, err := NormalizeHost(host)
	if err != nil {
		return false
	}
	for _, d := range p.Destinations {
		if normalized == d.Host && int(port) == d.Port {
			return true
		}
	}
	return false
}

// Digest returns a stable SHA-256 digest of the normalized destination set. Ordering is ignored
// because the allowlist is a set; host and port are still covered exactly.
func (p Policy) Digest() (string, error) {
	normalized, err := p.Normalized()
	if err != nil {
		return "", err
	}
	sort.Slice(normalized.Destinations, func(i, j int) bool {
		if normalized.Destinations[i].Host == normalized.Destinations[j].Host {
			return normalized.Destinations[i].Port < normalized.Destinations[j].Port
		}
		return normalized.Destinations[i].Host < normalized.Destinations[j].Host
	})
	raw, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
